// Package sourcetest es el kit de conformidad de las fuentes: toda fuente
// (internal/sources/<id>) tiene que pasar Run con sus propios fixtures. Así
// una fuente nueva demuestra que cumple el contrato de ports.Source sin que
// los casos de uso tengan que cambiar. También trae un catálogo para tests.
package sourcetest

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Fixtures son páginas reales (guardadas con `portero fetch`) y lo que se
// espera de ellas.
type Fixtures struct {
	// ListingPage es una página de resultados y ListingPageURL, de dónde salió.
	ListingPage    []byte
	ListingPageURL string
	// MinListings es la cantidad mínima de avisos que tiene que leer.
	MinListings int
	// Detail es la ficha de un aviso, DetailURL su URL y WantDetailID su id.
	Detail       []byte
	DetailURL    string
	WantDetailID string
	// Queries son búsquedas canónicas que la fuente tiene que saber armar.
	Queries []domain.SearchQuery
	// Sitemap (opcional, si la fuente implementa ports.SitemapSource) es un
	// archivo de sitemap con avisos.
	Sitemap []byte
}

// Run verifica que src cumpla el contrato de ports.Source.
func Run(t *testing.T, src ports.Source, fx Fixtures) {
	t.Helper()
	info := src.Info()
	t.Run("info", func(t *testing.T) { checkInfo(t, info) })
	t.Run("policy", func(t *testing.T) {
		if p := src.Policy(); p.PageSize <= 0 || p.MaxPagesPerSearch < 0 || p.MinWatchInterval < 0 {
			t.Errorf("política inválida: %+v", p)
		}
	})
	t.Run("search_urls", func(t *testing.T) { checkSearchURLs(t, src, fx.Queries) })
	t.Run("listing_page", func(t *testing.T) { checkListingPage(t, src, fx) })
	t.Run("detail", func(t *testing.T) { checkDetail(t, src, fx) })
	t.Run("garbage", func(t *testing.T) {
		for _, body := range [][]byte{nil, []byte("<html><body>nada</body></html>"), []byte("\x00\xff{")} {
			if _, err := src.ParseListingPage(body, info.BaseURL+"/x"); err == nil {
				t.Errorf("una página sin avisos tiene que dar error (ports.ErrNoData), no éxito: %q", body)
			}
			_, _ = src.ParseDetail(body, info.BaseURL+"/x") // no tiene que entrar en pánico
		}
	})
	if sm, ok := src.(ports.SitemapSource); ok && fx.Sitemap != nil {
		t.Run("sitemap", func(t *testing.T) { checkSitemap(t, sm, fx.Sitemap) })
	}
}

func checkInfo(t *testing.T, info ports.SourceInfo) {
	t.Helper()
	if !info.ID.Valid() {
		t.Errorf("id %q inválido (minúsculas y dígitos, p. ej. misitio)", info.ID)
	}
	if strings.TrimSpace(info.Name) == "" {
		t.Error("falta el nombre visible (el del sitio)")
	}
	u, err := url.Parse(info.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		t.Errorf("URL base inválida: %q", info.BaseURL)
	}
}

func checkSearchURLs(t *testing.T, src ports.Source, qs []domain.SearchQuery) {
	t.Helper()
	if len(qs) == 0 {
		t.Fatal("faltan búsquedas en Fixtures.Queries")
	}
	for _, q := range qs {
		p1, err := src.SearchURL(q, 1)
		if err != nil {
			t.Errorf("%+v: %v", q, err)
			continue
		}
		p2, err := src.SearchURL(q, 2)
		switch {
		case err != nil:
			t.Errorf("%+v página 2: %v", q, err)
		case p1 == p2:
			t.Errorf("la página 2 tiene que tener otra URL: %s", p1)
		}
		if !src.Owns(p1) {
			t.Errorf("la fuente no reconoce su propia URL de búsqueda: %s", p1)
		}
		if _, ok := src.ListingID(p1); ok {
			t.Errorf("una URL de búsqueda no es una ficha: %s", p1)
		}
	}
	if _, err := src.SearchURL(domain.SearchQuery{}, 1); !errors.Is(err, domain.ErrInvalidQuery) {
		t.Errorf("una búsqueda vacía tiene que dar domain.ErrInvalidQuery, dio %v", err)
	}
}

func checkListingPage(t *testing.T, src ports.Source, fx Fixtures) {
	t.Helper()
	if fx.ListingPage == nil {
		t.Fatal("falta Fixtures.ListingPage")
	}
	page, err := src.ParseListingPage(fx.ListingPage, fx.ListingPageURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Listings) < max(fx.MinListings, 1) {
		t.Fatalf("leyó %d avisos, se esperaban al menos %d", len(page.Listings), max(fx.MinListings, 1))
	}
	if page.Parser == "" {
		t.Error("la página tiene que decir qué parser la leyó")
	}
	if page.Paging.TotalPages <= 0 {
		t.Error("una página con avisos tiene que informar Paging.TotalPages (sin eso no se pueden marcar bajas)")
	}
	if ps := src.Policy().PageSize; len(page.Listings) > ps {
		t.Errorf("%d avisos en una página, más que PageSize=%d", len(page.Listings), ps)
	}
	seen := map[string]bool{}
	for _, l := range page.Listings {
		checkListing(t, src, l)
		if seen[l.ID] {
			t.Errorf("id repetido en la página: %s", l.ID)
		}
		seen[l.ID] = true
	}
}

func checkListing(t *testing.T, src ports.Source, l domain.Listing) {
	t.Helper()
	id := src.Info().ID
	if l.Source != id {
		t.Errorf("aviso %s: Source=%q, tiene que ser %q", l.ID, l.Source, id)
	}
	if err := l.Validate(); err != nil {
		t.Errorf("aviso %+v: %v", l.Ref(), err)
	}
	if l.Parser == "" {
		t.Errorf("aviso %s: falta Parser", l.ID)
	}
	if !src.Owns(l.URL) {
		t.Errorf("aviso %s: la fuente no reconoce su URL %q", l.ID, l.URL)
	}
	if got, ok := src.ListingID(l.URL); !ok || got != l.ID {
		t.Errorf("aviso %s: ListingID(%q) = %q, %v", l.ID, l.URL, got, ok)
	}
	if u, err := src.DetailURL(l.ID); err != nil || !src.Owns(u) {
		t.Errorf("aviso %s: DetailURL = %q, %v", l.ID, u, err)
	}
}

func checkDetail(t *testing.T, src ports.Source, fx Fixtures) {
	t.Helper()
	if fx.Detail == nil {
		t.Fatal("falta Fixtures.Detail")
	}
	if id, ok := src.ListingID(fx.DetailURL); !ok || id != fx.WantDetailID {
		t.Errorf("ListingID(%q) = %q, %v; quería %q", fx.DetailURL, id, ok, fx.WantDetailID)
	}
	// La ficha de un aviso aportado es la única página que el servidor baja
	// por pedido de un tercero: una URL que solo menciona la ficha en la
	// query no es una ficha.
	if u, err := url.Parse(fx.DetailURL); err == nil && u.Path != "" {
		hidden := src.Info().BaseURL + "/otra-pagina?next=" + u.Path
		if id, ok := src.ListingID(hidden); ok {
			t.Errorf("ListingID(%q) = %q: la ruta de la ficha en la query no cuenta", hidden, id)
		}
	}
	l, err := src.ParseDetail(fx.Detail, fx.DetailURL)
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != fx.WantDetailID {
		t.Errorf("ficha con id %q, quería %q", l.ID, fx.WantDetailID)
	}
	checkListing(t, src, l)
}

func checkSitemap(t *testing.T, src ports.SitemapSource, body []byte) {
	t.Helper()
	if !src.Owns(src.SitemapIndexURL()) {
		t.Errorf("el índice de sitemaps %q no es de la fuente", src.SitemapIndexURL())
	}
	sm, err := src.ParseSitemap(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(sm.Entries) == 0 && len(sm.Index) == 0 {
		t.Fatal("el sitemap no tiene avisos ni archivos")
	}
	for _, e := range sm.Entries {
		if e.Source != src.Info().ID || e.ID == "" {
			t.Errorf("entrada %+v: falta la fuente o el id", e)
		}
	}
}

// Catalog es un ports.SourceCatalog en memoria para tests: la primera fuente
// es la de por defecto.
type Catalog []ports.Source

var _ ports.SourceCatalog = Catalog(nil)

// Get implementa ports.SourceCatalog.
func (c Catalog) Get(id domain.SourceID) (ports.Source, error) {
	if id == "" {
		return c.Default(), nil
	}
	for _, s := range c {
		if s.Info().ID == id {
			return s, nil
		}
	}
	return nil, fmt.Errorf("fuente desconocida %q", id)
}

// Default implementa ports.SourceCatalog.
func (c Catalog) Default() ports.Source { return c[0] }

// ByURL implementa ports.SourceCatalog.
func (c Catalog) ByURL(rawURL string) (ports.Source, bool) {
	if strings.HasPrefix(strings.TrimSpace(rawURL), "/") {
		return c.Default(), true
	}
	for _, s := range c {
		if s.Owns(rawURL) {
			return s, true
		}
	}
	return nil, false
}

// All implementa ports.SourceCatalog.
func (c Catalog) All() []ports.Source { return c }
