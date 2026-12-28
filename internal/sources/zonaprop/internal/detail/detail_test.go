package detail

import (
	"errors"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil"
)

func TestParseDetailFixture(t *testing.T) {
	l, err := New("https://www.portal.test").ParseDetail(testutil.Fixture(t, testutil.Detail), "https://www.portal.test/propiedades/x-48845214.html")
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != "48845214" || !l.DetailLoaded {
		t.Fatalf("id=%s", l.ID)
	}
	p, ok := l.MainPrice(domain.OperationRent)
	if !ok || p.Amount != 1_100_000 || p.Currency != domain.CurrencyARS {
		t.Errorf("precio=%+v", p)
	}
	if l.Expenses == nil || l.Expenses.Amount != 300_000 {
		t.Errorf("expensas=%+v", l.Expenses)
	}
	if l.Geo == nil || l.Geo.Lat < -34.5773 || l.Geo.Lat > -34.5772 || l.Geo.Lon < -58.4375 || l.Geo.Lon > -58.4373 {
		t.Errorf("geo=%+v", l.Geo)
	}
	if *l.Features.CoveredAreaM2 != 40 || *l.Features.TotalAreaM2 != 49 || *l.Features.Rooms != 2 {
		t.Errorf("features=%+v", l.Features)
	}
	// La ficha dice "Apartamento": se usa el nombre del listado.
	if l.PropertyType != "Departamentos" {
		t.Errorf("tipo=%q", l.PropertyType)
	}
	if l.Views == nil || *l.Views != 208 || l.DaysOnline == nil || *l.DaysOnline != 12 {
		t.Errorf("views/days: %v %v", l.Views, l.DaysOnline)
	}
	if len(l.Amenities) == 0 || len(l.Photos) < 10 || l.PublishedAt == nil || l.Publisher.ID != "17639196" {
		t.Errorf("amenities=%v fotos=%d", l.Amenities, len(l.Photos))
	}
	if strings.Contains(l.Description, "<br") || !strings.Contains(l.Description, "\n") {
		t.Errorf("descripción mal limpiada: %q", l.Description)
	}
	if l.Location.Neighborhood != "Palermo" || l.Location.Address == "" {
		t.Errorf("location=%+v", l.Location)
	}
}

func TestDecodeCoord(t *testing.T) {
	if v, ok := DecodeCoord("LTM0LjU3NzI1ODY3NTAxNDE0MA=="); !ok || v > -34.577 || v < -34.578 {
		t.Errorf("%v %v", v, ok)
	}
	if v, ok := DecodeCoord("-58.4"); !ok || v != -58.4 {
		t.Error("coordenada en claro")
	}
	if _, ok := DecodeCoord("%%%"); ok {
		t.Error("basura")
	}
}

func TestParseDaysAgo(t *testing.T) {
	cases := map[string]int{
		"Publicado hace 12 días": 12, "Publicado hace 1 mes": 30, "Publicado hoy": 0,
		"Publicado hace 2 años": 730, "Publicado hace 3 horas": 0,
	}
	for in, want := range cases {
		if got := ParseDaysAgo(in); got == nil || *got != want {
			t.Errorf("%q => %v, want %d", in, got, want)
		}
	}
}

func TestJSONLDFallback(t *testing.T) {
	body := []byte(`<html><script type="application/ld+json">{"@type":"Apartment","name":"Depto lindo - Portal","description":"desc","image":["https://x/1.jpg?x=1"]}</script></html>`)
	l, err := New("https://www.portal.test").ParseDetail(body, "https://www.portal.test/propiedades/x-12345678.html")
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != "12345678" || l.Title != "Depto lindo" || l.Description != "desc" || l.Photos[0] != "https://x/1.jpg" {
		t.Errorf("%+v", l)
	}
	if _, err := New("").ParseDetail([]byte("<html></html>"), "u"); !errors.Is(err, ports.ErrNoData) {
		t.Errorf("err=%v", err)
	}
}

func TestTrimSiteSuffix(t *testing.T) {
	const base = "https://www.portal.test"
	for in, want := range map[string]string{
		"Depto lindo - Portal":     "Depto lindo",
		"Depto lindo - portal":     "Depto lindo",
		"Depto 2 amb - Palermo":    "Depto 2 amb - Palermo",
		"Depto - Palermo - Portal": "Depto - Palermo",
		"Sin sufijo":               "Sin sufijo",
	} {
		if got := trimSiteSuffix(in, base); got != want {
			t.Errorf("%q => %q, quiero %q", in, got, want)
		}
	}
	if got := trimSiteSuffix("Depto - Portal", ""); got != "Depto - Portal" {
		t.Errorf("sin base: %q", got)
	}
}
