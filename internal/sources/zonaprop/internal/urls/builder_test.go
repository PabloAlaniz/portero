package urls

import (
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestSearchURL(t *testing.T) {
	b := New("https://www.portal.test")
	q := domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc}
	cases := []struct {
		q    domain.SearchQuery
		page int
		want string
	}{
		{q, 1, "https://www.portal.test/departamentos-alquiler-palermo-orden-precio-ascendente.html"},
		{q, 2, "https://www.portal.test/departamentos-alquiler-palermo-orden-precio-ascendente-pagina-2.html"},
		{
			q.WithPrice(domain.PriceRange{Min: 1000000, Max: 1200000}), 2,
			"https://www.portal.test/departamentos-alquiler-palermo-1000000-1200000-pesos-orden-precio-ascendente-pagina-2.html",
		},
		{
			domain.SearchQuery{Operation: domain.OperationSale, Price: &domain.PriceRange{Min: 50000, Max: 90000}},
			1,
			"https://www.portal.test/inmuebles-venta-50000-90000-dolar.html",
		},
		{
			domain.SearchQuery{Native: "departamentos-venta-belgrano-2-ambientes"},
			3,
			"https://www.portal.test/departamentos-venta-belgrano-2-ambientes-pagina-3.html",
		},
	}
	for _, c := range cases {
		got, err := b.SearchURL(c.q, c.page)
		if err != nil || got != c.want {
			t.Errorf("SearchURL(%+v,%d)=%q,%v\nwant %q", c.q, c.page, got, err, c.want)
		}
	}
	if _, err := b.SearchURL(domain.SearchQuery{}, 1); err == nil {
		t.Error("query inválida debería fallar")
	} // Barrios cuyo nombre habitual no es el slug del sitio.
	for in, want := range map[string]string{"paternal": "la-paternal", "boca": "la-boca", "nueva-pompeya": "pompeya", "la-boca": "la-boca"} {
		q.Location = in
		got, err := b.SearchURL(q, 1)
		if wantURL := "https://www.portal.test/departamentos-alquiler-" + want + "-orden-precio-ascendente.html"; err != nil || got != wantURL {
			t.Errorf("ubicación %q: %q, %v; quiero %q", in, got, err, wantURL)
		}
	}
}

func TestDetailURL(t *testing.T) {
	b := New("https://www.portal.test/")
	cases := map[string]string{
		"48845214": "https://www.portal.test/propiedades/clasificado/-48845214.html",
		"/propiedades/clasificado/x-48845214.html?n_src=1": "https://www.portal.test/propiedades/clasificado/x-48845214.html",
		"https://www.portal.test/propiedades/x-1.html":     "https://www.portal.test/propiedades/x-1.html",
	}
	for in, want := range cases {
		if got, err := b.DetailURL(in); err != nil || got != want {
			t.Errorf("DetailURL(%q)=%q,%v want %q", in, got, err, want)
		}
	}
	if _, err := b.DetailURL(""); err == nil {
		t.Error("vacío debería fallar")
	}
}

func TestParseSearchURL(t *testing.T) {
	got, err := ParseSearchURL("https://www.portal.test/departamentos-alquiler-palermo-pagina-7.html?x=1")
	if err != nil || got != "departamentos-alquiler-palermo" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := ParseSearchURL("https://www.portal.test/propiedades/clasificado/x-1.html"); err == nil {
		t.Error("una ficha no es una búsqueda")
	}
}
