package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// otherSource es una segunda fuente mínima, escrita solo contra
// ports.Source: sus páginas son JSON. Si los casos de uso la pueden usar sin
// cambios, sumar una fuente real tampoco los cambia.
type otherSource struct{ base string }

func (s otherSource) Info() ports.SourceInfo {
	return ports.SourceInfo{ID: "f9", Name: "Fuente 9", BaseURL: s.base}
}
func (otherSource) Policy() ports.SourcePolicy { return ports.SourcePolicy{PageSize: 2} }
func (s otherSource) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if q.Operation == domain.OperationUnknown {
		return "", domain.ErrInvalidQuery
	}
	return fmt.Sprintf("%s/buscar?op=%s&zona=%s&p=%d", s.base, q.Operation, url.QueryEscape(q.Location), page), nil
}
func (s otherSource) DetailURL(id string) (string, error) { return s.base + "/aviso/" + id, nil }
func (s otherSource) ListingID(raw string) (string, bool) {
	id, ok := strings.CutPrefix(raw, s.base+"/aviso/")
	return id, ok && id != ""
}
func (s otherSource) Owns(raw string) bool { return strings.HasPrefix(raw, s.base) }
func (otherSource) ParseListingPage(b []byte, u string) (domain.SearchResultPage, error) {
	var ls []domain.Listing
	if err := json.Unmarshal(b, &ls); err != nil || len(ls) == 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	for i := range ls {
		ls[i].Source, ls[i].Parser = "f9", "json"
	}
	return domain.SearchResultPage{URL: u, Listings: ls, Parser: "json", Paging: domain.Paging{Total: len(ls), TotalPages: 1, CurrentPage: 1}}, nil
}

func (otherSource) ParseDetail(_ []byte, u string) (domain.Listing, error) {
	return domain.Listing{}, errors.New("sin fichas")
}

func init() {
	app.RegisterSource("f9", func(base string) (ports.Source, error) {
		if base == "" {
			base = "https://fuente9.test"
		}
		return otherSource{base: base}, nil
	})
}

func TestSecondSourceUsesTheSameUseCases(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("zona") != "centro" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]domain.Listing{
			{ID: "a1", URL: srv.URL + "/aviso/a1", Title: "Casa"},
			{ID: "a2", URL: srv.URL + "/aviso/a2", Title: "Depto"},
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Fetcher.Name, cfg.DelayMin, cfg.DelayMax = "plain", 0, 0
	cfg.SourceBaseURLs = map[domain.SourceID]string{"f9": srv.URL}
	cfg.ShareDisabled = true
	a, err := app.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	q := domain.SearchQuery{Source: "f9", Operation: domain.OperationSale, Location: "centro", Sort: domain.SortPriceAsc}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := usecase.NewSearchListings(a.Deps, nil).Execute(ctx, usecase.SearchInput{Query: q, Pages: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Listings) != 2 || out.Listings[0].Ref().String() != "f9/a1" || out.Listings[1].Source != "f9" {
		t.Fatalf("avisos: %+v", out.Listings)
	}
}

func TestCatalog(t *testing.T) {
	cat, err := app.NewCatalog(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if cat.Default().Info().ID != app.DefaultSource {
		t.Errorf("por defecto: %s", cat.Default().Info().ID)
	}
	if _, err := cat.Get("f2"); !errors.Is(err, app.ErrUnknownSource) || !strings.Contains(err.Error(), "opciones: argenprop, f9, mercadolibre, mirandabosch, zonaprop") {
		t.Errorf("fuente desconocida: %v", err)
	}
	if s, ok := cat.ByURL(cat.Default().Info().BaseURL + "/x.html"); !ok || s.Info().ID != "zonaprop" {
		t.Error("ByURL de Zonaprop")
	}
	if s, ok := cat.ByURL("https://departamento.mercadolibre.com.ar/MLA-2293165695-x-_JM"); !ok || s.Info().ID != "mercadolibre" {
		t.Error("ByURL de MercadoLibre")
	}
	if s, ok := cat.ByURL("/x.html"); !ok || s != cat.Default() {
		t.Error("una ruta relativa es de la fuente por defecto")
	}
	if _, ok := cat.ByURL("https://nadie.test/x"); ok {
		t.Error("una URL ajena no es de ninguna fuente")
	}

	// --source elige la fuente por defecto; --base-url pisa la de esa fuente.
	cfg := config.Default()
	cfg.Source, cfg.BaseURL = "f9", "https://f9.test"
	cat, err = app.NewCatalog(cfg)
	if err != nil || cat.Default().Info().ID != "f9" || cat.Default().Info().BaseURL != "https://f9.test" {
		t.Fatalf("%v %+v", err, cat)
	}
	cfg.Source = "zz"
	if _, err := app.NewCatalog(cfg); !errors.Is(err, app.ErrUnknownSource) {
		t.Errorf("fuente por defecto desconocida: %v", err)
	}

	// Dos fuentes no pueden leer el mismo sitio.
	cfg = config.Default()
	cfg.SourceBaseURLs = map[domain.SourceID]string{"zonaprop": "https://mismo.test", "f9": "https://www.mismo.test"}
	if _, err := app.NewCatalog(cfg); err == nil || !strings.Contains(err.Error(), "mismo sitio") {
		t.Errorf("hosts repetidos: %v", err)
	}
}

func TestRegisterSourceRejectsDuplicates(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("registrar zonaprop dos veces tiene que fallar")
		}
	}()
	app.RegisterSource("zonaprop", func(string) (ports.Source, error) { return nil, nil })
}
