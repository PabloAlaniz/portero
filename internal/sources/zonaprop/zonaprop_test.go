package zonaprop_test

import (
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// base es un host ficticio: los fixtures son páginas reales con el dominio
// reemplazado, así que nada de esto toca la red.
const base = "https://www.portal.test"

// sitemap tiene el formato que publica la fuente, con datos inventados.
const sitemap = `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://www.portal.test/propiedades/clasificado/veclapin-depto-60615045.html</loc><lastmod>2026-11-04</lastmod></url>
  <url><loc>https://www.portal.test/departamentos-venta.html</loc></url>
</urlset>`

// TestConformance: Zonaprop cumple el contrato de ports.Source.
func TestConformance(t *testing.T) {
	src, err := zonaprop.New(base)
	if err != nil {
		t.Fatal(err)
	}
	sourcetest.Run(t, src, sourcetest.Fixtures{
		ListingPage:    testutil.Fixture(t, "zonaprop/listing_palermo_p1_2026-10-18.html.gz"),
		ListingPageURL: base + "/departamentos-alquiler-palermo-orden-precio-ascendente.html",
		MinListings:    30,
		Detail:         testutil.Fixture(t, "zonaprop/detail_48845214_2026-10-18.html.gz"),
		DetailURL:      base + "/propiedades/clasificado/alclapin-2-ambientes-48845214.html",
		WantDetailID:   "48845214",
		Queries: []domain.SearchQuery{
			{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc},
			{Operation: domain.OperationSale, PropertyType: "casas", Location: "tigre", Price: &domain.PriceRange{Min: 100_000, Max: 200_000, Currency: domain.CurrencyUSD}},
			{Native: "departamentos-venta-belgrano-2-ambientes", Operation: domain.OperationSale},
		},
		Sitemap: []byte(sitemap),
	})
}

func TestInfoAndPolicy(t *testing.T) {
	real, err := zonaprop.New("")
	if err != nil {
		t.Fatal(err)
	}
	if i := real.Info(); i.ID != "zonaprop" || i.Name != "Zonaprop" || i.BaseURL != zonaprop.DefaultBaseURL {
		t.Errorf("info: %+v", i)
	}
	if real.Policy().MinWatchInterval == 0 {
		t.Error("contra el sitio real rige el intervalo mínimo de watch")
	}
	local, _ := zonaprop.New("http://127.0.0.1:8080/")
	if local.Policy().MinWatchInterval != 0 || local.Info().BaseURL != "http://127.0.0.1:8080" {
		t.Errorf("un sitio de prueba no tiene mínimo: %+v %+v", local.Policy(), local.Info())
	}
	if _, err := zonaprop.New("ftp://x"); err == nil {
		t.Error("URL base inválida")
	}
}

func TestOwnsAndSearchURL(t *testing.T) {
	src, _ := zonaprop.New(base)
	for u, want := range map[string]bool{
		base + "/x.html":                 true,
		"https://portal.test/x.html":     true, // sin www
		"/departamentos-venta.html":      true, // ruta relativa
		"https://otro.test/x.html":       false,
		"departamentos-venta.html":       false,
		"https://www.portal.test.evil/x": false,
	} {
		if got := src.Owns(u); got != want {
			t.Errorf("Owns(%q)=%v", u, got)
		}
	}
	q, err := src.ParseSearchURL(base + "/departamentos-alquiler-temporal-palermo-pagina-3.html")
	if err != nil || q.Native != "departamentos-alquiler-temporal-palermo" || q.Operation != domain.OperationTempRent || q.Source != "zonaprop" {
		t.Fatalf("%+v %v", q, err)
	}
	if _, err := src.ParseSearchURL("https://otro.test/departamentos-venta.html"); err == nil {
		t.Error("una URL de otro sitio no es una búsqueda de Zonaprop")
	}
	// Las opciones fijas del sitio se validan al armar la URL.
	bad := domain.SearchQuery{Operation: domain.OperationSale, PublishedWithinDays: 30}
	if _, err := src.SearchURL(bad, 1); err == nil || !strings.Contains(err.Error(), "opciones") {
		t.Errorf("publicado hace 30 días no existe en Zonaprop: %v", err)
	}
}

func TestSitemapIndexKeepsOnlyListings(t *testing.T) {
	src, _ := zonaprop.New(base)
	idx := `<sitemapindex><sitemap><loc>` + base + `/sitemap_core_https.xml.gz</loc></sitemap>` +
		`<sitemap><loc>` + base + `/sitemap_prop_https_1.xml.gz</loc></sitemap></sitemapindex>`
	sm, err := src.ParseSitemap([]byte(idx))
	if err != nil || len(sm.Index) != 1 || !strings.HasSuffix(sm.Index[0], "sitemap_prop_https_1.xml.gz") {
		t.Fatalf("%+v %v", sm, err)
	}
	if src.SitemapIndexURL() != base+"/sitemaps_https.xml" {
		t.Error(src.SitemapIndexURL())
	}
}
