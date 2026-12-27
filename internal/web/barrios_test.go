package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/web"
)

func TestBarrioPages(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	t.Cleanup(web.SetBarrioMin(1))

	// El entorno tiene avisos de Retiro, Capital Federal (en venta).
	code, body, h := c.do("GET", "/caba/retiro", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("/caba/retiro: %d", code)
	}
	for _, want := range []string{
		"<title>Precio de alquiler y venta en Retiro, CABA (",
		`<link rel="canonical" href="http://`,
		`/caba/retiro">`,
		`"@type":"Dataset"`,
		"Venta de departamentos en Retiro",
		"USD 125.000", // mediana de 2 ambientes
		`<meta name="description" content="Precios de departamentos en Retiro, CABA. Venta: USD`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/caba/retiro no tiene %q", want)
		}
	}
	if h.Get("X-Robots-Tag") != "" || !strings.Contains(h.Get("Cache-Control"), "max-age=3600") || h.Get("Vary") != "Cookie" {
		t.Errorf("headers: robots=%q cache=%q vary=%q", h.Get("X-Robots-Tag"), h.Get("Cache-Control"), h.Get("Vary"))
	}

	// Con sesión, la misma página lleva datos del usuario: no se cachea.
	ana := e.client()
	ana.login("ana@x.com")
	for _, p := range []string{"/caba/retiro", "/caba", "/barrios"} {
		if _, _, h := ana.do("GET", p, nil, nil); h.Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s con sesión: cache=%q", p, h.Get("Cache-Control"))
		}
	}

	for _, p := range []string{"/caba", "/barrios"} {
		if code, body, _ := c.do("GET", p, nil, nil); code != http.StatusOK || !strings.Contains(body, `href="/caba/retiro"`) {
			t.Errorf("%s: %d, sin link a Retiro", p, code)
		}
	}
	for _, p := range []string{"/tigre/retiro", "/caba/palermo", "/caba/retiro/x", "/caba/", "/no-existe"} {
		if code, _, _ := c.do("GET", p, nil, nil); code != http.StatusNotFound {
			t.Errorf("%s: %d, quería 404", p, code)
		}
	}

	_, body, h = c.do("GET", "/sitemap.xml", nil, nil)
	if !strings.HasPrefix(h.Get("Content-Type"), "application/xml") || !strings.Contains(body, "/caba/retiro</loc>") || !strings.Contains(body, "/caba</loc>") {
		t.Errorf("sitemap:\n%s", body)
	}
	if _, body, _ := c.do("GET", "/robots.txt", nil, nil); !strings.Contains(body, "Sitemap: http://") || !strings.Contains(body, "Disallow: /admin/") {
		t.Errorf("robots:\n%s", body)
	}

	// Bajo el umbral: la página existe pero no se indexa ni va al sitemap.
	web.SetBarrioMin(1000)
	if code, _, h := c.do("GET", "/caba/retiro", nil, nil); code != http.StatusOK || h.Get("X-Robots-Tag") != "noindex" {
		t.Errorf("bajo el umbral: %d robots=%q", code, h.Get("X-Robots-Tag"))
	}
	if _, body, _ := c.do("GET", "/sitemap.xml", nil, nil); strings.Contains(body, "retiro") {
		t.Error("el sitemap no debería listar barrios bajo el umbral")
	}
}

// Una ciudad cuyo slug coincide con una ruta de la web no tiene página: la
// ruta gana y el índice no la enlaza.
func TestBarrioCityShadowedByRoute(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	t.Cleanup(web.SetBarrioMin(1))
	l := domain.Listing{
		Source: "zonaprop", ID: "70000001", URL: "https://www.portal.test/propiedades/x-70000001.html", Title: "Depto",
		PropertyType: "Departamentos", PostingType: "PROPERTY",
		Prices:   []domain.Price{{Amount: 90_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
		Location: domain.Location{Neighborhood: "Centro", City: "Estadísticas"},
	}
	if err := e.db.Exporter(domain.OperationSale).Write(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	if _, body, _ := c.do("GET", "/barrios", nil, nil); strings.Contains(body, "/estadisticas/centro") {
		t.Error("el índice enlaza una ciudad tapada por /estadisticas")
	}
	if code, _, _ := c.do("GET", "/estadisticas/centro", nil, nil); code != http.StatusNotFound {
		t.Errorf("/estadisticas/centro: %d", code)
	}
}

func TestNoindex(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for p, want := range map[string]string{
		"/listings/zonaprop/10000001":     "noindex",
		"/explore?op=venta&barrio=Retiro": "noindex",
		"/":                               "",
		"/estadisticas":                   "",
	} {
		if _, _, h := c.do("GET", p, nil, nil); h.Get("X-Robots-Tag") != want {
			t.Errorf("%s: X-Robots-Tag=%q, quería %q", p, h.Get("X-Robots-Tag"), want)
		}
	}
}
