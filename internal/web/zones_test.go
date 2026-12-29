package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/web"
)

func withZones(d *web.Deps) { d.Freshness = d.Listings.(*pgstore.DB) }

func TestZonesPage(t *testing.T) {
	e := newEnv(t, withZones)
	db := e.db
	ctx := context.Background()
	if _, err := db.SaveSitemap(ctx, []domain.SitemapEntry{
		{Source: "zonaprop", ID: "60000001", URL: "https://www.portal.test/propiedades/x-60000001.html", LastMod: time.Now().UTC().Truncate(24 * time.Hour)},
	}, domain.SitemapResult{Source: "zonaprop", At: time.Now(), Files: 2}); err != nil {
		t.Fatal(err)
	}
	code, body, _ := e.client().do("GET", "/zonas", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("/zonas: %d", code)
	}
	for _, want := range []string{
		"Retiro", // avisos sembrados por newEnv
		"portero search --location palermo</code>",
		"Aportar esta búsqueda",
		"portero app",
		`href="/zonas" aria-current="page"`,
		"Avisos publicados por día",
		"Con ficha al día",
		`href="/zonas?orden=fichas#z-list"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q", want)
		}
	}
}

func TestZonesPageDisabled(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if code, _, _ := c.do("GET", "/zonas", nil, nil); code != http.StatusNotFound {
		t.Errorf("/zonas sin Freshness: %d", code)
	}
	if _, body, _ := c.do("GET", "/estadisticas", nil, nil); strings.Contains(body, `href="/zonas"`) {
		t.Error("el menú no debería mostrar Zonas")
	}
}

func TestZonesPageDetailsAndSort(t *testing.T) {
	e := newEnv(t, withZones)
	ctx := context.Background()
	now := time.Now().UTC()
	mk := func(id, zone string, at time.Time, detail bool) domain.Listing {
		return domain.Listing{
			Source: "zonaprop", ID: id, URL: "https://www.portal.test/propiedades/x-" + id + ".html", Title: "Depto",
			PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:    []domain.Price{{Amount: 90_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Location:  domain.Location{Neighborhood: zone, City: "Capital Federal"},
			ScrapedAt: at, DetailLoaded: detail,
		}
	}
	// Boedo: dato viejo, dos avisos sin ficha. Retiro (sembrado por newEnv,
	// sin fichas) suma uno con la ficha leída hoy.
	old := now.Add(-20 * 24 * time.Hour)
	if err := e.db.Exporter(domain.OperationSale).Write(ctx,
		mk("30000001", "Boedo", old, false), mk("30000002", "Boedo", old, false), mk("30000003", "Boedo", old, false),
		mk("30000004", "Retiro", now, true)); err != nil {
		t.Fatal(err)
	}
	c := e.client()
	order := func(path string) (retiro, boedo int, body string) {
		t.Helper()
		code, body, _ := c.do("GET", path, nil, nil)
		if code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		retiro, boedo = strings.Index(body, `<th scope="row">Retiro`), strings.Index(body, `<th scope="row">Boedo`)
		if retiro < 0 || boedo < 0 {
			t.Fatalf("%s: faltan zonas", path)
		}
		return retiro, boedo, body
	}
	retiro, boedo, body := order("/zonas")
	if retiro > boedo {
		t.Error("sin orden pedido va primero la zona de dato más reciente")
	}
	for _, want := range []string{"De 6 avisos activos", "<strong>1</strong> tienen la ficha leída", "33,3 %", "sin fichas"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q", want)
		}
	}
	for _, path := range []string{"/zonas?orden=viejas", "/zonas?orden=fichas"} {
		if retiro, boedo, _ := order(path); boedo > retiro {
			t.Errorf("%s: Boedo tiene que ir primero", path)
		}
	}
	if retiro, boedo, _ := order("/zonas?orden=cualquiera"); retiro > boedo {
		t.Error("un orden desconocido usa el de siempre")
	}
}
