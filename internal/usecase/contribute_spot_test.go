package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// jsonDetail interpreta el body como un domain.Listing serializado.
type jsonDetail struct{}

func (jsonDetail) ParseDetail(b []byte, _ string) (domain.Listing, error) {
	var l domain.Listing
	err := json.Unmarshal(b, &l)
	return l, err
}

func usd(v float64) []domain.Price {
	return []domain.Price{{Amount: v, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}}
}

// spotEnv arma un aporte de tres avisos y un sitio "real" que responde cada
// ficha con site(id). Con tres avisos y SpotChecks 3 se verifican todos, así
// que el resultado no depende del sorteo.
type spotEnv struct {
	searchURL string
	page      []domain.Listing // los avisos que muestra la página de evidencia
	extra     []domain.Listing // avisos subidos sin evidencia
	written   []domain.Listing // lo que se guardó en el último aporte
	limits    usecase.ContributionLimits
	fetches   int // fichas pedidas al sitio en el último aporte
}

func (e *spotEnv) ingest(t *testing.T, site func(id string) (*domain.Listing, error)) domain.ContributionReceipt {
	t.Helper()
	r, err := e.tryIngest(t, site)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// tryIngest es ingest sin exigir que el aporte se haya podido procesar.
func (e *spotEnv) tryIngest(t *testing.T, site func(id string) (*domain.Listing, error)) (domain.ContributionReceipt, error) {
	t.Helper()
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		l, err := site(idFromURL(u))
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(l)
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: b}, nil
	}}
	d := deps(f, &sleeper{})
	d.Sources = sourcetest.Catalog{newFakeSource(jsonParser{}, jsonDetail{})}
	m := newMemContrib()
	c, err := usecase.NewContributions(m, m, d, e.limits)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { e.fetches = len(f.calls) }()
	body, _ := json.Marshal(domain.SearchResultPage{Listings: e.page})
	ev := []domain.Evidence{{URL: e.searchURL, Kind: domain.EvidenceListingPage, SHA256: domain.HashBody(body), Body: body}}
	var submitted []domain.Listing
	for _, l := range e.page {
		l.SearchURL = e.searchURL
		submitted = append(submitted, l)
	}
	submitted = append(submitted, e.extra...)
	r, err := c.Ingest(context.Background(), domain.Contributor{ID: 1},
		encode(t, contribution(domain.ContributionMeta{SearchKey: "k"}, submitted, ev, true)...))
	if err != nil {
		if len(m.written) != 0 {
			t.Fatalf("falló con %v pero escribió avisos", err)
		}
		return r, err
	}
	if (r.Status == domain.ContributionAccepted) != (m.written[0] != nil) {
		t.Fatalf("estado %s pero escribió %d avisos", r.Status, len(m.written[0]))
	}
	e.written = m.written[0]
	return r, nil
}

func spotListing(id string, price float64) domain.Listing {
	return domain.Listing{Source: "zonaprop", ID: id, URL: "https://www.portal.test/propiedades/x-" + id + ".html", Prices: usd(price)}
}

func TestContributionsSpotCheck(t *testing.T) {
	e := spotEnv{
		searchURL: "https://www.portal.test/departamentos-venta-palermo.html",
		page:      []domain.Listing{spotListing("10000001", 100_000), spotListing("10000002", 200_000), spotListing("10000003", 300_000)},
	}
	real := map[string]float64{"10000001": 100_000, "10000002": 200_000, "10000003": 300_000}
	notFound := func(id string) error {
		return &ports.StatusError{URL: "https://www.portal.test/propiedades/x-" + id + ".html", StatusCode: 404}
	}
	siteFrom := func(prices map[string]float64) func(string) (*domain.Listing, error) {
		return func(id string) (*domain.Listing, error) {
			p, ok := prices[id]
			if !ok {
				return nil, notFound(id)
			}
			l := spotListing(id, p)
			return &l, nil
		}
	}

	t.Run("coincide con el sitio", func(t *testing.T) {
		r := e.ingest(t, siteFrom(real))
		if r.Status != domain.ContributionAccepted || r.SpotChecked != 3 || r.SpotMismatched != 0 {
			t.Fatalf("receipt: %+v", r)
		}
	})

	t.Run("evidencia fabricada", func(t *testing.T) {
		// La página de evidencia es coherente con lo subido, pero el sitio
		// real tiene otros precios.
		r := e.ingest(t, siteFrom(map[string]float64{"10000001": 150_000, "10000002": 250_000, "10000003": 350_000}))
		if r.Status != domain.ContributionQuarantined || r.Reason != "los avisos no coinciden con el sitio" || r.SpotMismatched != 3 {
			t.Fatalf("receipt: %+v", r)
		}
	})

	t.Run("avisos que no existen", func(t *testing.T) {
		r := e.ingest(t, siteFrom(nil))
		if r.Status != domain.ContributionQuarantined || r.SpotMismatched != 3 {
			t.Fatalf("receipt: %+v", r)
		}
	})

	t.Run("una sola ficha con otro precio", func(t *testing.T) {
		r := e.ingest(t, siteFrom(map[string]float64{"10000001": 95_000, "10000002": 200_000, "10000003": 300_000}))
		if r.Status != domain.ContributionQuarantined || r.SpotMismatched != 1 {
			t.Fatalf("una diferencia alcanza para la cuarentena: %+v", r)
		}
	})

	t.Run("un aviso inventado entre reales", func(t *testing.T) {
		// Con la regla de mayoría, un inventado de cada dos o tres pasaba
		// siempre.
		e := spotEnv{
			searchURL: e.searchURL,
			page:      []domain.Listing{spotListing("10000001", 100_000)},
			extra:     []domain.Listing{spotListing("20000001", 1)},
		}
		r := e.ingest(t, siteFrom(real))
		if r.Status != domain.ContributionQuarantined || r.SpotChecked != 2 || r.SpotMismatched != 1 {
			t.Fatalf("receipt: %+v", r)
		}
	})

	t.Run("fotos de otro host", func(t *testing.T) {
		l := spotListing("10000001", 100_000)
		l.Photos = []string{
			"https://imgar.cdn.portal.test/avisos/1.jpg",
			"https://attacker.example/pixel.png?victim=1",
			"http://imgar.cdn.portal.test/avisos/2.jpg",
			"https://cdn.portal.test.attacker.example/3.jpg",
			"data:image/png;base64,AAAA",
		}
		e := spotEnv{searchURL: e.searchURL, page: []domain.Listing{l}}
		if r := e.ingest(t, siteFrom(real)); r.Status != domain.ContributionAccepted {
			t.Fatalf("receipt: %+v", r)
		}
		if got := e.written[0].Photos; len(got) != 1 || got[0] != "https://imgar.cdn.portal.test/avisos/1.jpg" {
			t.Errorf("fotos guardadas: %q", got)
		}
	})

	t.Run("el sitio no se puede leer", func(t *testing.T) {
		// Sin poder leer ninguna ficha el aporte no se acepta ni va a
		// cuarentena: el cliente lo reintenta.
		_, err := e.tryIngest(t, func(id string) (*domain.Listing, error) {
			return nil, &ports.ChallengeError{URL: id}
		})
		if !errors.Is(err, domain.ErrContributionUnverified) {
			t.Fatalf("err=%v, want ErrContributionUnverified", err)
		}
		// El sitio frenó al servidor: no insiste con esa ficha ni con las otras.
		if e.fetches != 1 {
			t.Errorf("pidió %d fichas, quería 1", e.fetches)
		}
	})

	t.Run("alcanza con leer una ficha", func(t *testing.T) {
		// Lo comparado antes de que el sitio frene al servidor vale.
		read := 0
		r := e.ingest(t, func(id string) (*domain.Listing, error) {
			if read++; read > 1 {
				return nil, &ports.ChallengeError{URL: id}
			}
			l := spotListing(id, real[id])
			return &l, nil
		})
		if r.Status != domain.ContributionAccepted || r.SpotChecked != 1 || e.fetches != 2 {
			t.Fatalf("receipt: %+v fichas pedidas: %d", r, e.fetches)
		}
	})

	t.Run("una ficha ilegible no corta la verificación", func(t *testing.T) {
		read := 0
		r := e.ingest(t, func(id string) (*domain.Listing, error) {
			if read++; read == 1 {
				return nil, &ports.StatusError{URL: id, StatusCode: 503}
			}
			l := spotListing(id, real[id])
			return &l, nil
		})
		if r.Status != domain.ContributionAccepted || r.SpotChecked != 2 || e.fetches != 3 {
			t.Fatalf("receipt: %+v fichas pedidas: %d", r, e.fetches)
		}
	})

	t.Run("la verificación tiene un tope de tiempo", func(t *testing.T) {
		e := spotEnv{searchURL: e.searchURL, page: e.page, limits: usecase.DefaultContributionLimits}
		e.limits.SpotCheckBudget = 10 * time.Millisecond
		r := e.ingest(t, func(id string) (*domain.Listing, error) {
			time.Sleep(40 * time.Millisecond) // el sitio responde lento
			l := spotListing(id, real[id])
			return &l, nil
		})
		if r.Status != domain.ContributionAccepted || r.SpotChecked != 1 || e.fetches != 1 {
			t.Fatalf("receipt: %+v fichas pedidas: %d", r, e.fetches)
		}
	})

	t.Run("URL que no es la ficha del aviso", func(t *testing.T) {
		// Evidencia coherente y avisos cuya URL no es la de su ficha. La URL
		// se muestra como enlace en la web, así que tiene que ser la ficha.
		for name, u := range map[string]string{
			"relativa":     "/propiedades/x-10000001.html",
			"otro esquema": "javascript://www.portal.test/propiedades/x-10000001.html",
			"otro id":      "https://www.portal.test/propiedades/x-10000002.html",
			"otro sitio":   "https://otro.test/propiedades/x-10000001.html",
			"id en query":  "https://www.portal.test/redir?x=-10000001.html",
			"con query":    "https://www.portal.test/propiedades/x-10000001.html?next=1",
			"con ancla":    "https://www.portal.test/propiedades/x-10000001.html#x",
			"id en ancla":  "https://www.portal.test/otra#x-10000001.html",
			"otra ruta":    "https://www.portal.test/redir/x-10000001.html",
			"ruta larga":   "https://www.portal.test/propiedades/a/b/x-10000001.html",
			"con puntos":   "https://www.portal.test/propiedades/../admin/x-10000001.html",
			"codificada":   "https://www.portal.test/propiedades/x%2F..%2Fy-10000001.html",
		} {
			bad := spotListing("10000001", 100_000)
			bad.URL = u
			e := spotEnv{searchURL: e.searchURL, page: []domain.Listing{bad}}
			if _, err := e.tryIngest(t, siteFrom(real)); !errors.Is(err, domain.ErrContributionInvalid) {
				t.Errorf("%s: err=%v, want ErrContributionInvalid", name, err)
			}
		}
	})

	t.Run("aviso demasiado grande", func(t *testing.T) {
		big := spotListing("10000001", 100_000)
		big.Description = strings.Repeat("x", 40_000)
		e := spotEnv{searchURL: e.searchURL, page: []domain.Listing{big}}
		if _, err := e.tryIngest(t, siteFrom(real)); !errors.Is(err, domain.ErrContributionInvalid) {
			t.Errorf("err=%v, want ErrContributionInvalid", err)
		}
	})

	t.Run("avisos inventados sin evidencia", func(t *testing.T) {
		// Una página real como evidencia y dos avisos inventados que no
		// dicen venir de ninguna página: la evidencia sola los dejaba pasar.
		e := spotEnv{
			searchURL: e.searchURL,
			page:      []domain.Listing{spotListing("10000001", 100_000)},
			extra:     []domain.Listing{spotListing("20000001", 1), spotListing("20000002", 1)},
		}
		r := e.ingest(t, siteFrom(real))
		if r.Status != domain.ContributionQuarantined || r.SpotChecked != 3 || r.SpotMismatched != 2 {
			t.Fatalf("receipt: %+v", r)
		}
	})
}

// Una línea más larga que cualquier página de evidencia se rechaza sin
// cargarla entera en memoria.
func TestContributionsLineTooLong(t *testing.T) {
	d := deps(&funcFetcher{}, &sleeper{})
	d.Sources = sourcetest.Catalog{newFakeSource(jsonParser{}, jsonDetail{})}
	m := newMemContrib()
	c, err := usecase.NewContributions(m, m, d, usecase.ContributionLimits{})
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(domain.ContributionLine{Type: domain.LineMeta, Meta: &domain.ContributionMeta{SearchKey: "k"}})
	body := io.MultiReader(strings.NewReader(string(meta)+"\n"), &zeros{n: 64 << 20})
	_, err = c.Ingest(context.Background(), domain.Contributor{ID: 1}, body)
	if !errors.Is(err, domain.ErrContributionInvalid) || !strings.Contains(err.Error(), "línea demasiado larga") {
		t.Fatalf("err=%v", err)
	}
}

// zeros entrega n bytes sin saltos de línea.
type zeros struct{ n int }

func (z *zeros) Read(p []byte) (int, error) {
	if z.n == 0 {
		return 0, io.EOF
	}
	n := min(len(p), z.n)
	for i := range p[:n] {
		p[i] = 'x'
	}
	z.n -= n
	return n, nil
}
