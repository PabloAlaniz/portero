package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/checkpoint"
	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/adapters/ratelimit"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- fakes -----------------------------------------------------------------

// funcFetcher responde con una función: permite simular la fuente entero.
type funcFetcher struct {
	mu    sync.Mutex
	fn    func(url string, call int) (*ports.FetchResponse, error)
	calls []string
}

func (f *funcFetcher) Name() string { return "fake" }
func (f *funcFetcher) Close() error { return nil }
func (f *funcFetcher) Fetch(_ context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, r.URL)
	n := len(f.calls)
	f.mu.Unlock()
	return f.fn(r.URL, n)
}

// jsonParser interpreta el body como un domain.SearchResultPage serializado.
type jsonParser struct{}

func (jsonParser) Name() string { return "json" }
func (jsonParser) ParseListingPage(b []byte, u string) (domain.SearchResultPage, error) {
	var p domain.SearchResultPage
	if err := json.Unmarshal(b, &p); err != nil {
		return p, ports.ErrNoData
	}
	p.URL = u
	return p, nil
}

type detailParser struct{}

func (detailParser) Name() string { return "detail" }
func (detailParser) ParseDetail(_ []byte, u string) (domain.Listing, error) {
	return domain.Listing{Source: "zonaprop", ID: idFromURL(u), Description: "desde la ficha"}, nil
}

var listingIDRe = regexp.MustCompile(`-(\d{5,})\.html`)

func idFromURL(u string) string {
	if m := listingIDRe.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

// fakeSource es una fuente de prueba: arma las URLs como Zonaprop contra un
// host ficticio y lee las páginas con parsers falsos. Los casos de uso solo
// ven ports.Source, así que cualquier fuente se comporta igual.
type fakeSource struct {
	ports.Source
	list interface {
		ParseListingPage([]byte, string) (domain.SearchResultPage, error)
	}
	detail interface {
		ParseDetail([]byte, string) (domain.Listing, error)
	}
}

func (s fakeSource) ParseListingPage(b []byte, u string) (domain.SearchResultPage, error) {
	return s.list.ParseListingPage(b, u)
}

func (s fakeSource) ParseDetail(b []byte, u string) (domain.Listing, error) {
	return s.detail.ParseDetail(b, u)
}

func newFakeSource(list interface {
	ParseListingPage([]byte, string) (domain.SearchResultPage, error)
}, detail interface {
	ParseDetail([]byte, string) (domain.Listing, error)
},
) ports.Source {
	base, err := zonaprop.New("https://www.portal.test")
	if err != nil {
		panic(err)
	}
	return fakeSource{Source: base, list: list, detail: detail}
}

// withDetail cambia el parser de fichas de la fuente de prueba.
func withDetail(d usecase.Deps, p interface {
	ParseDetail([]byte, string) (domain.Listing, error)
},
) usecase.Deps {
	d.Sources = sourcetest.Catalog{newFakeSource(jsonParser{}, p)}
	return d
}

type sleeper struct {
	mu    sync.Mutex
	slept []time.Duration
}

func (s *sleeper) Sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.slept = append(s.slept, d)
	s.mu.Unlock()
	return ctx.Err()
}

type clock struct{}

func (clock) Now() time.Time { return time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC) }

func ok(u string, page domain.SearchResultPage) (*ports.FetchResponse, error) {
	b, _ := json.Marshal(page)
	return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: b}, nil
}

func listings(ids ...string) []domain.Listing {
	out := make([]domain.Listing, len(ids))
	for i, id := range ids {
		out[i] = domain.Listing{Source: "zonaprop", ID: id, URL: "https://www.portal.test/propiedades/x-" + id + ".html"}
	}
	return out
}

func deps(f ports.Fetcher, s *sleeper) usecase.Deps {
	return usecase.Deps{
		Fetcher: f, Sources: sourcetest.Catalog{newFakeSource(jsonParser{}, detailParser{})},
		Limiter: ratelimit.None{}, Sleeper: s, Clock: clock{},
		Retry: usecase.RetryPolicy{MaxAttempts: 3, BaseDelay: time.Second, MaxDelay: time.Minute, ChallengeDelay: 20 * time.Second},
	}
}

var palermo = domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc}

// --- SearchListings --------------------------------------------------------

func TestSearchDedupAndStreaming(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		paging := domain.Paging{Total: 5, TotalPages: 2}
		if strings.Contains(u, "pagina-2") {
			paging.CurrentPage = 2
			return ok(u, domain.SearchResultPage{Listings: listings("10000003", "10000004", "10000005"), Paging: paging})
		}
		paging.CurrentPage = 1
		return ok(u, domain.SearchResultPage{Listings: listings("10000001", "10000002", "10000003"), Paging: paging})
	}}
	mem := &exporter.Memory{}
	out, err := usecase.NewSearchListings(deps(f, &sleeper{}), mem).Execute(context.Background(),
		usecase.SearchInput{Query: palermo, Pages: 5, Details: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Listings) != 5 || len(mem.Listings) != 5 || out.Pages != 2 {
		t.Fatalf("avisos=%d exportados=%d páginas=%d", len(out.Listings), len(mem.Listings), out.Pages)
	}
	// 2 listados + 1 ficha; no pide la página 3 porque TotalPages=2
	if len(f.calls) != 3 {
		t.Errorf("calls=%v", f.calls)
	}
	if out.Listings[0].Description != "desde la ficha" || !out.Listings[0].DetailLoaded || out.Listings[1].DetailLoaded {
		t.Errorf("enriquecimiento: %+v", out.Listings[:2])
	}
	if out.Listings[0].SearchURL == "" || out.Listings[0].ScrapedAt.IsZero() {
		t.Error("faltan metadatos de scraping")
	}
}

func TestSearchRetriesThenSucceeds(t *testing.T) {
	s := &sleeper{}
	f := &funcFetcher{fn: func(u string, call int) (*ports.FetchResponse, error) {
		if call <= 2 {
			return nil, &ports.StatusError{URL: u, StatusCode: 503}
		}
		return ok(u, domain.SearchResultPage{Listings: listings("10000001"), Paging: domain.Paging{TotalPages: 1}})
	}}
	out, err := usecase.NewSearchListings(deps(f, s), nil).Execute(context.Background(), usecase.SearchInput{Query: palermo, Pages: 1})
	if err != nil || len(out.Listings) != 1 {
		t.Fatalf("%v %d", err, len(out.Listings))
	}
	if len(s.slept) != 2 || s.slept[1] <= s.slept[0]/2 {
		t.Errorf("backoff=%v", s.slept)
	}
}

func TestSearchDoesNotRetry404(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return nil, &ports.StatusError{URL: u, StatusCode: 404}
	}}
	_, err := usecase.NewSearchListings(deps(f, &sleeper{}), nil).Execute(context.Background(), usecase.SearchInput{Query: palermo})
	if err == nil || len(f.calls) != 1 {
		t.Errorf("err=%v calls=%d", err, len(f.calls))
	}
}

func TestSearchDetectsRedirect(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		r, _ := ok(u, domain.SearchResultPage{Listings: listings("10000001")})
		r.FinalURL = "https://www.portal.test/departamentos-alquiler.html"
		return r, nil
	}}
	_, err := usecase.NewSearchListings(deps(f, &sleeper{}), nil).Execute(context.Background(), usecase.SearchInput{Query: palermo})
	if !errors.Is(err, usecase.ErrRedirected) || len(f.calls) != 1 {
		t.Errorf("err=%v calls=%d", err, len(f.calls))
	}
}

// blockingSource es una fuente que reconoce su página de bloqueo.
type blockingSource struct{ ports.Source }

func (blockingSource) Blocked(finalURL string) (string, bool) {
	return "verificación", strings.Contains(finalURL, "/verificacion")
}

// Un pedido que termina en la página de bloqueo de la fuente es un challenge
// (se reintenta y se informa como bloqueo), no una redirección.
func TestSearchDetectsBlockPage(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		r, _ := ok(u, domain.SearchResultPage{})
		r.FinalURL = "https://www.portal.test/verificacion?go=x"
		return r, nil
	}}
	d := deps(f, &sleeper{})
	d.Sources = sourcetest.Catalog{blockingSource{newFakeSource(jsonParser{}, detailParser{})}}
	_, err := usecase.NewSearchListings(d, nil).Execute(context.Background(), usecase.SearchInput{Query: palermo})
	if !ports.IsChallenge(err) || errors.Is(err, usecase.ErrRedirected) {
		t.Errorf("err=%v", err)
	}
}

// --- Crawl -----------------------------------------------------------------

// fakeSite simula una búsqueda grande (10 páginas) que entra en 2 páginas al
// partirla por precio. Cada página trae 2 avisos propios + uno repetido.
func fakeSite(u string, _ int) (*ports.FetchResponse, error) {
	page := 1
	if i := strings.Index(u, "-pagina-"); i >= 0 {
		fmt.Sscanf(u[i+len("-pagina-"):], "%d", &page)
	}
	var prefix string
	switch {
	case strings.Contains(u, "-1-31622-pesos"):
		prefix = "1"
	case strings.Contains(u, "-31623-999999999-pesos"):
		prefix = "2"
	default:
		return ok(u, domain.SearchResultPage{Listings: listings("90000001"), Paging: domain.Paging{Total: 300, TotalPages: 10, CurrentPage: page}})
	}
	ids := []string{fmt.Sprintf("%s%07d", prefix, page*10+1), fmt.Sprintf("%s%07d", prefix, page*10+2), "99999999"}
	return ok(u, domain.SearchResultPage{Listings: listings(ids...), Paging: domain.Paging{Total: 6, TotalPages: 2, CurrentPage: page}})
}

func TestCrawlSplitsAndDedups(t *testing.T) {
	f := &funcFetcher{fn: fakeSite}
	mem := &exporter.Memory{}
	stats, err := usecase.NewCrawl(deps(f, &sleeper{}), mem, nil).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: true})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Splits != 1 || stats.NewListings != 9 || stats.Duplicates != 3 || stats.Pages != 5 || !stats.Completed {
		t.Errorf("stats=%+v", stats)
	}
	seen := map[string]bool{}
	for _, l := range mem.Listings {
		if seen[l.ID] {
			t.Errorf("duplicado exportado: %s", l.ID)
		}
		seen[l.ID] = true
	}
	if seen["90000001"] {
		t.Error("los avisos de la página que se partió no deberían exportarse")
	}
}

// OnProgress cuenta qué página se leyó, de qué rango y qué trajo.
func TestCrawlReportsSteps(t *testing.T) {
	f := &funcFetcher{fn: fakeSite}
	var steps []usecase.CrawlProgress
	_, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(context.Background(),
		usecase.CrawlInput{
			Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: true,
			OnProgress: func(p usecase.CrawlProgress) { steps = append(steps, p) },
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 5 {
		t.Fatalf("pasos: %d", len(steps))
	}
	first := steps[0].Last
	if !first.Split || len(first.Ranges) != 2 || first.Range != nil || first.Page != 1 || first.New != 0 {
		t.Errorf("primer paso: %+v", first)
	}
	second := steps[1].Last
	if second.Split || second.Range == nil || second.Range.Min != first.Ranges[0].Min || second.Found == 0 || second.New != second.Found {
		t.Errorf("segundo paso: %+v", second)
	}
	last := steps[len(steps)-1]
	if last.Listings != 9 || last.Total == 0 {
		t.Errorf("último: %+v", last)
	}
}

func TestCrawlTruncatesWithoutSplit(t *testing.T) {
	f := &funcFetcher{fn: fakeSite}
	stats, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: false})
	if err != nil || stats.Truncated != 1 || stats.Pages != 3 {
		t.Errorf("stats=%+v err=%v", stats, err)
	}
}

func TestCrawlResume(t *testing.T) {
	store := &checkpoint.Memory{}
	mem := &exporter.Memory{}
	in := usecase.CrawlInput{Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: true, ResumeKey: "palermo", MaxPages: 2}
	s1, err := usecase.NewCrawl(deps(&funcFetcher{fn: fakeSite}, &sleeper{}), mem, store).Execute(context.Background(), in)
	if err != nil || s1.Completed || s1.Pages != 2 {
		t.Fatalf("primera corrida: %+v %v", s1, err)
	}
	in.MaxPages = 0
	f2 := &funcFetcher{fn: fakeSite}
	s2, err := usecase.NewCrawl(deps(f2, &sleeper{}), mem, store).Execute(context.Background(), in)
	if err != nil || !s2.Resumed || !s2.Completed {
		t.Fatalf("segunda corrida: %+v %v", s2, err)
	}
	if s1.NewListings+s2.NewListings != 9 || len(mem.Listings) != 9 {
		t.Errorf("total=%d exportados=%d", s1.NewListings+s2.NewListings, len(mem.Listings))
	}
	if s1.Pages+s2.Pages != 5 {
		t.Errorf("páginas pedidas=%d (no debería repetir)", s1.Pages+s2.Pages)
	}
	if strings.Contains(f2.calls[0], "999999999") == false && strings.Contains(f2.calls[0], "31622") == false {
		t.Errorf("la reanudación debería seguir en una sub-búsqueda: %s", f2.calls[0])
	}
	// una tercera corrida sobre un checkpoint completo arranca de cero
	st, _, _ := store.Load(context.Background(), "palermo")
	if !st.Completed {
		t.Error("el checkpoint debería quedar completo")
	}
}

func TestCrawlAbortsOnChallenges(t *testing.T) {
	s := &sleeper{}
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare", Reason: "managed challenge"}
	}}
	store := &checkpoint.Memory{}
	_, err := usecase.NewCrawl(deps(f, s), &exporter.Memory{}, store).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, ResumeKey: "k", MaxConsecutiveChallenges: 2})
	if !errors.Is(err, usecase.ErrCrawlAborted) || !ports.IsChallenge(err) {
		t.Fatalf("err=%v", err)
	}
	if len(f.calls) != 6 { // 2 páginas × 3 intentos
		t.Errorf("calls=%d", len(f.calls))
	}
	if len(s.slept) == 0 || s.slept[0] < 15*time.Second {
		t.Errorf("debería esperar más ante un challenge: %v", s.slept)
	}
	if st, ok, _ := store.Load(context.Background(), "k"); !ok || st.Completed || len(st.Frontier) != 1 {
		t.Errorf("checkpoint para reanudar: %+v", st)
	}
}

func TestCrawlSkipsRedirectedSubsearch(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		r, _ := ok(u, domain.SearchResultPage{Listings: listings("10000001")})
		r.FinalURL = "https://www.portal.test/inmuebles-alquiler.html"
		return r, nil
	}}
	stats, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(context.Background(), usecase.CrawlInput{Query: palermo})
	if err != nil || !stats.Completed || stats.NewListings != 0 || !stats.NothingRead() {
		t.Errorf("stats=%+v err=%v", stats, err)
	}
}

func TestCrawlNothingRead(t *testing.T) {
	cases := []struct {
		s    usecase.CrawlStats
		want bool
	}{
		{usecase.CrawlStats{Completed: true}, true},
		{usecase.CrawlStats{Completed: true, Pages: 1}, false}, // sin resultados, pero leída
		{usecase.CrawlStats{Completed: true, Resumed: true}, false},
		{usecase.CrawlStats{}, false}, // cortada antes de empezar
	}
	for _, c := range cases {
		if got := c.s.NothingRead(); got != c.want {
			t.Errorf("%+v: NothingRead() = %v", c.s, got)
		}
	}
}

func TestCrawlHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &funcFetcher{fn: func(u string, call int) (*ports.FetchResponse, error) {
		cancel()
		return nil, ctx.Err()
	}}
	_, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(ctx, usecase.CrawlInput{Query: palermo})
	if !errors.Is(err, context.Canceled) || len(f.calls) != 1 {
		t.Errorf("err=%v calls=%d", err, len(f.calls))
	}
}

// --- GetListingDetail ------------------------------------------------------

func TestGetListingDetail(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return &ports.FetchResponse{RequestedURL: u, FinalURL: "https://www.portal.test/propiedades/clasificado/titulo-48845214.html", StatusCode: 200}, nil
	}}
	l, err := usecase.NewGetListingDetail(deps(f, &sleeper{})).Execute(context.Background(), "48845214")
	if err != nil || l.ID != "48845214" || !l.DetailLoaded {
		t.Errorf("%+v %v", l, err)
	}
}
