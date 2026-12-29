package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

// seedCompareZone guarda un aviso con mapa y cuatro vecinos: tres con vistas
// y uno que bajó de precio.
func seedCompareZone(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	st := e.db.Exporter(domain.OperationSale)
	start := time.Now().Add(-20 * 24 * time.Hour)
	mk := func(id, title string, lat, price, area float64, views int, at time.Time) domain.Listing {
		rooms, days := 2, 10
		l := domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://www.portal.test/propiedades/clasificado/x-" + id + ".html", Title: title,
			PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:   []domain.Price{{Amount: price, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Expenses: &domain.Price{Amount: area * 2000, Currency: domain.CurrencyARS},
			Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms},
			Location: domain.Location{Neighborhood: "Palermo", Address: "Gorriti 4000"},
			Geo:      &domain.GeoPoint{Lat: lat, Lon: -58.42}, ScrapedAt: at,
		}
		if views > 0 {
			l.Views, l.DaysOnline = &views, &days
		}
		return l
	}
	if err := st.Write(ctx,
		mk("30000000", "Dúplex con terraza y jacuzzi", -34.58, 200_000, 80, 40, start),
		mk("30000001", "Dos ambientes al frente", -34.582, 150_000, 75, 300, start),
		mk("30000002", "Luminoso con balcón", -34.585, 170_000, 82, 200, start),
		mk("30000003", "Reciclado a nuevo", -34.59, 160_000, 78, 100, start),
	); err != nil {
		t.Fatal(err)
	}
	// El 30000001 bajó de precio hace una semana.
	if err := st.Write(ctx, mk("30000001", "Dos ambientes al frente", -34.582, 140_000, 75, 0, time.Now().Add(-7*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
}

func TestComparePages(t *testing.T) {
	// Sin fetcher: compara con lo que hay en la base (no sale a la red).
	e := newEnv(t, func(d *web.Deps) {
		src, err := zonaprop.New("https://www.portal.test")
		if err != nil {
			t.Fatal(err)
		}
		// Sin fetcher: compara con lo guardado; las fuentes resuelven ids y URLs.
		d.Compare = usecase.NewCompare(usecase.Deps{Clock: timing.System{}, Sources: sourcetest.Catalog{src}}, d.Listings.(usecase.CompareStore))
	})
	seedCompareZone(t, e)
	c := e.client()
	if code, _, h := c.do("GET", "/comparar", nil, nil); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
		t.Fatalf("sin sesión: %d", code)
	}
	c.login("ana@x.com")

	code, body, _ := c.do("GET", "/comparar?aviso=zonaprop/30000000", nil, nil)
	if code != http.StatusOK || !strings.Contains(body, `value="zonaprop/30000000"`) || !strings.Contains(body, "Todavía no comparaste") {
		t.Fatalf("formulario: %d", code)
	}
	// La ficha de un aviso enlaza a la comparación.
	if _, body, _ := c.do("GET", "/listings/zonaprop/30000000", nil, nil); !strings.Contains(body, "/comparar?aviso=zonaprop%2f30000000") {
		t.Error("la ficha no enlaza a comparar")
	}

	form := func(aviso, radio string) url.Values {
		return url.Values{"aviso": {aviso}, "radio": {radio}, "ambientes": {"1"}, "superficie": {"30"}}
	}
	if code, body, _ := c.post("/comparar", form("30000000", "50")); code != http.StatusBadRequest || !strings.Contains(body, "radio") {
		t.Errorf("radio inválido: %d", code)
	}
	if code, body, _ := c.post("/comparar", form("10000001", "2")); code != http.StatusUnprocessableEntity || !strings.Contains(body, "mapa") {
		t.Errorf("sin mapa: %d", code)
	}
	code, _, h := c.post("/comparar", form("https://www.portal.test/propiedades/clasificado/dúplex-30000000.html", "2"))
	if code != http.StatusSeeOther || !regexp.MustCompile(`^/comparar/\d+$`).MatchString(h.Get("Location")) {
		t.Fatalf("crear: %d %s", code, h.Get("Location"))
	}
	page := h.Get("Location")

	code, body, _ = c.do("GET", page, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("comparación: %d\n%s", code, body)
	}
	for _, want := range []string{
		"Dúplex con terraza y jacuzzi", "Este aviso", "Luminoso con balcón", "Conclusiones",
		"percentil", "Precio por m²", "-6,7 %", "data-chart",
	} {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("falta %q en la comparación", want)
		}
	}
	// Las vistas de los competidores son viejas: sus fichas quedan en cola.
	if !strings.Contains(body, "Leyendo los avisos de la competencia: faltan 3") || !strings.Contains(body, `hx-trigger="every 10s"`) {
		t.Error("debería avisar que se están leyendo las fichas")
	}
	if code, _, _ := c.do("GET", page+"?orden=vistas-dia", nil, nil); code != http.StatusOK {
		t.Errorf("orden: %d", code)
	}
	hx := map[string]string{"HX-Request": "true"}
	if code, body, h := c.do("GET", page+"/pendientes?habia=1", nil, hx); code != http.StatusOK || h.Get("HX-Refresh") != "" || !strings.Contains(body, "faltan 3") {
		t.Errorf("pendientes: %d %q", code, h.Get("HX-Refresh"))
	}
	// Leídas todas, el parcial pide recargar la página.
	for _, id := range []string{"zonaprop/30000001", "zonaprop/30000002", "zonaprop/30000003"} {
		if err := e.db.FinishDetail(context.Background(), id, "", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, h := c.do("GET", page+"/pendientes?habia=1", nil, hx); h.Get("HX-Refresh") != "true" {
		t.Error("vacía la cola, debería recargar")
	}
	code, body, _ = c.do("GET", page+"/export.csv", nil, nil)
	if code != http.StatusOK || !strings.HasPrefix(body, "rol,id,") || strings.Count(body, "\ncompetidor,") != 3 || !strings.Contains(body, "\naviso,zonaprop/30000000,") {
		t.Errorf("CSV: %d\n%s", code, body)
	}
	if _, body, _ := c.do("GET", "/comparar", nil, nil); !strings.Contains(body, `data-label="competidores">3</td>`) {
		t.Error("la lista no muestra la comparación")
	}

	// Otro usuario no la ve ni la puede compartir.
	b := e.client()
	b.login("beto@x.com")
	if code, _, _ := b.do("GET", page, nil, nil); code != http.StatusNotFound {
		t.Errorf("de otro usuario: %d", code)
	}
	if code, _, _ := b.post(page+"/compartir", nil); code != http.StatusNotFound {
		t.Errorf("compartir la de otro: %d", code)
	}

	// Compartir: link de solo lectura que se abre sin cuenta.
	if _, body, _ := c.do("GET", page, nil, nil); !strings.Contains(body, "Crear link para compartir") || !strings.Contains(body, "data-print") {
		t.Error("falta la sección para compartir o el botón de imprimir")
	}
	if code, _, h := c.post(page+"/compartir", nil); code != http.StatusSeeOther || h.Get("Location") != page+"#compartir" {
		t.Fatalf("compartir: %d %s", code, h.Get("Location"))
	}
	_, body, _ = c.do("GET", page, nil, nil)
	m := regexp.MustCompile(`value="(https?://[^"]+/c/([A-Za-z0-9_-]{43}))"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no aparece el link compartido")
	}
	shared := "/c/" + m[2]
	c.post(page+"/compartir", nil) // compartir de nuevo no cambia el link
	if _, body, _ := c.do("GET", page, nil, nil); !strings.Contains(body, m[1]) {
		t.Error("el link cambió al compartir de nuevo")
	}
	anon := e.client()
	code, body, h = anon.do("GET", shared, nil, nil)
	if code != http.StatusOK || !strings.Contains(body, "Dúplex con terraza y jacuzzi") || !strings.Contains(body, `name="robots" content="noindex`) ||
		h.Get("X-Robots-Tag") == "" || strings.Contains(body, "/delete") || strings.Contains(body, "compartir") || strings.Contains(body, "export.csv") {
		t.Fatalf("informe público: %d", code)
	}
	if code, _, _ := anon.do("GET", shared+"?orden=precio", nil, nil); code != http.StatusOK {
		t.Errorf("orden en el informe público: %d", code)
	}
	if code, _, _ := anon.do("GET", "/c/inventado", nil, nil); code != http.StatusNotFound {
		t.Errorf("token inventado: %d", code)
	}
	if code, _, _ := c.post(page+"/dejar-de-compartir", nil); code != http.StatusSeeOther {
		t.Errorf("dejar de compartir: %d", code)
	}
	if code, _, _ := anon.do("GET", shared, nil, nil); code != http.StatusNotFound {
		t.Errorf("revocado: %d", code)
	}
	if code, _, _ := c.post(page+"/delete", nil); code != http.StatusSeeOther {
		t.Errorf("borrar: %d", code)
	}
	if code, _, _ := c.do("GET", page, nil, nil); code != http.StatusNotFound {
		t.Errorf("borrada: %d", code)
	}
}

func TestCompareDisabledWithoutUsecase(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	c.login("ana@x.com")
	if code, _, _ := c.do("GET", "/comparar", nil, nil); code != http.StatusNotFound {
		t.Errorf("sin comparaciones: %d", code)
	}
	if _, body, _ := c.do("GET", "/listings/zonaprop/10000001", nil, nil); strings.Contains(body, "/comparar") {
		t.Error("no debería enlazar a comparar")
	}
}
