package web

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

func TestFilterRoundTrip(t *testing.T) {
	in := url.Values{
		pOp: {"venta"}, pType: {"Departamentos", "PH"}, pBarrio: {"Retiro", "Recoleta", "Retiro"},
		pRooms: {"2-3"}, pBeds: {"1+"}, pPMin: {"100.000"}, pPMax: {"250000"}, pAMin: {"40"}, pDel: {"1"},
	}
	f, err := parseFilter(in)
	if err != nil {
		t.Fatal(err)
	}
	if f.Currency != domain.CurrencyUSD || f.PriceMin != 100_000 || len(f.Neighborhoods) != 2 || f.Rooms.Max != 3 || !f.IncludeDelisted {
		t.Fatalf("filtro=%+v", f)
	}
	back, err := parseFilter(filterValues(f))
	if err != nil || !reflect.DeepEqual(back, f) {
		t.Errorf("ida y vuelta:\n%+v\n%+v (%v)", f, back, err)
	}
	if got := f.Summary(); got != "Departamentos, PH · venta · Recoleta, Retiro · 2-3 amb. · 1+ dorm. · USD 100.000 a 250.000 · desde 40 m²" {
		t.Errorf("resumen=%q", got)
	}
}

func TestFilterAmenities(t *testing.T) {
	f, err := parseFilter(url.Values{pOp: {"venta"}, pAmAll: {"Parrilla"}, pAmAny: {"Terraza", "Patio"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.AmenitiesAll, []string{"Parrilla"}) || !reflect.DeepEqual(f.AmenitiesAny, []string{"Patio", "Terraza"}) {
		t.Fatalf("filtro=%+v", f)
	}
	if back, err := parseFilter(filterValues(f)); err != nil || !reflect.DeepEqual(back, f) {
		t.Errorf("ida y vuelta: %+v (%v)", back, err)
	}
	if got := f.Summary(); got != "venta · todos los barrios · con Parrilla · con Patio o Terraza" {
		t.Errorf("resumen=%q", got)
	}
	// Uno solo en "al menos uno" pasa a "todos".
	f, _ = parseFilter(url.Values{pOp: {"venta"}, pAmAll: {"Parrilla"}, pAmAny: {"Patio"}})
	if !reflect.DeepEqual(f.AmenitiesAll, []string{"Parrilla", "Patio"}) || f.AmenitiesAny != nil {
		t.Errorf("filtro=%+v", f)
	}
	if _, err := parseFilter(url.Values{pAmAll: {"Helipuerto"}}); err == nil {
		t.Error("amenity desconocido: debería fallar")
	}
}

func TestFilterErrors(t *testing.T) {
	for _, v := range []url.Values{
		{pRooms: {"muchos"}},
		{pPMin: {"abc"}},
		{pPMin: {"500"}, pPMax: {"100"}},
		{pAMin: {"-3"}},
	} {
		if _, err := parseFilter(v); err == nil {
			t.Errorf("%v: debería fallar", v)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/searches/1": "/searches/1", "": "/", "//evil.com": "/", "https://evil.com": "/", `/\evil.com`: "/",
		// Los navegadores descartan tabs y saltos de línea: quedaría //evil.com.
		"/\t/evil.com": "/", "/\n/evil.com": "/", "/\r\n/evil.com": "/", `/a\b`: "/",
		"/explore?op=venta&next=/x": "/explore?op=venta&next=/x",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "@x": "'@x", "Depto": "Depto", "": ""} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q)=%q", in, got)
		}
	}
}

func TestTemplatesParse(t *testing.T) {
	pages, err := parsePages()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"login", "home", "explore", "search", "listing", "coverage", "jobs", "users", "error"} {
		if pages[p] == nil {
			t.Errorf("falta la página %s", p)
		}
	}
}

func TestContentSecurityPolicyPhotoHosts(t *testing.T) {
	csp := contentSecurityPolicy([]ports.SourceInfo{
		{ID: "a", PhotoHosts: []string{"cdn-a.test", " CDN-B.test "}},
		{ID: "b", PhotoHosts: []string{"malo.test; script-src *", ""}},
	}, false)
	want := "img-src 'self' data: https://cdn-a.test https://*.cdn-a.test https://cdn-b.test https://*.cdn-b.test;"
	if !strings.Contains(csp, want) {
		t.Errorf("CSP = %q, want que contenga %q", csp, want)
	}
	if strings.Contains(csp, "https: ") || strings.Contains(csp, "script-src *") {
		t.Errorf("CSP demasiado abierta: %q", csp)
	}
}

func TestOwnsPhoto(t *testing.T) {
	info := ports.SourceInfo{PhotoHosts: []string{"cdn.test"}}
	for u, want := range map[string]bool{
		"https://cdn.test/1.jpg":                true,
		"https://IMG.cdn.test/1.jpg":            true,
		"http://img.cdn.test/1.jpg":             false,
		"https://cdn.test.attacker.example/1":   false,
		"https://attackercdn.test/1.jpg":        false,
		"https://user@img.cdn.test/1.jpg":       false,
		"//img.cdn.test/1.jpg":                  false,
		"data:image/png;base64,AAAA":            false,
		"https://attacker.example/?h=cdn.test/": false,
	} {
		if got := info.OwnsPhoto(u); got != want {
			t.Errorf("OwnsPhoto(%q) = %v, want %v", u, got, want)
		}
	}
}
