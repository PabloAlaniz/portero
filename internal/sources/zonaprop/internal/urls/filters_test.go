package urls_test

import (
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

// filterCases son URLs verificadas contra el sitio el 2026-11-02: no
// redirigieron y el filtersStore del estado embebido informó el filtro
// aplicado con el valor esperado. No tienen fixture; TestGrammarLive las
// vuelve a verificar.
var filterCases = []struct {
	slug string
	q    domain.SearchQuery
}{
	{"departamentos-venta-palermo-mas-de-2-banos", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.Bathrooms = 2 }))},
	{"departamentos-venta-palermo-mas-de-2-garages", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.Garages = 2 }))},
	{"departamentos-venta-palermo-desde-1-hasta-2-habitaciones", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) {
		q.Bedrooms = &domain.RoomsRange{Min: 1, Max: 2}
	}))},
	{"departamentos-venta-palermo-50-100-m2-cubiertos", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) {
		q.Area = &domain.AreaRange{Min: 50, Max: 100, Covered: true}
	}))},
	{"departamentos-venta-palermo-50-100-m2", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) {
		q.Area = &domain.AreaRange{Min: 50, Max: 100}
	}))},
	{"departamentos-venta-palermo-50-999999-m2-cubiertos", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) {
		q.Area = &domain.AreaRange{Min: 50, Max: domain.AreaMax, Covered: true}
	}))},
	{"departamentos-venta-palermo-a-estrenar", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.MaxAgeYears = ptr(0) }))},
	{"departamentos-venta-palermo-hasta-10-anos", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.MaxAgeYears = ptr(10) }))},
	{"departamentos-venta-palermo-publicado-hace-menos-de-1-semana", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.PublishedWithinDays = 7 }))},
	{"departamentos-venta-palermo-publicado-hace-menos-de-15-dias", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.PublishedWithinDays = 15 }))},
	{"departamentos-venta-palermo-con-apto-credito", relevance(with(sale("departamentos", "palermo"), func(q *domain.SearchQuery) { q.MortgageReady = true }))},
	// Orden canónico: el sitio redirigió una URL desordenada a esta.
	{
		"departamentos-venta-palermo-mas-de-1-bano-1-habitacion-2-ambientes-mas-de-1-garage-50-100-m2-cubiertos-publicado-hace-menos-de-1-semana-hasta-10-anos-100000-300000-dolar-orden-precio-ascendente",
		with(price(rooms(sale("departamentos", "palermo"), 2, 2), 100000, 300000, domain.CurrencyUSD), func(q *domain.SearchQuery) {
			q.Bathrooms, q.Garages, q.PublishedWithinDays, q.MaxAgeYears = 1, 1, 7, ptr(10)
			q.Bedrooms = &domain.RoomsRange{Min: 1, Max: 1}
			q.Area = &domain.AreaRange{Min: 50, Max: 100, Covered: true}
		}),
	},
	{
		"departamentos-venta-palermo-con-apto-credito-2-ambientes-hasta-10-anos-100000-300000-dolar",
		relevance(with(price(rooms(sale("departamentos", "palermo"), 2, 2), 100000, 300000, domain.CurrencyUSD), func(q *domain.SearchQuery) {
			q.MortgageReady, q.MaxAgeYears = true, ptr(10)
		})),
	},
}

func with(q domain.SearchQuery, f func(*domain.SearchQuery)) domain.SearchQuery { f(&q); return q }
func ptr(n int) *int                                                            { return &n }

func TestFilterGrammar(t *testing.T) {
	b := urls.New(testBase)
	for _, c := range filterCases {
		u, err := b.SearchURL(c.q, 1)
		if err != nil {
			t.Errorf("%s: %v", c.slug, err)
			continue
		}
		if want := testBase + "/" + c.slug + ".html"; u != want {
			t.Errorf("URL\n got %s\nwant %s", u, want)
		}
	}
}

func TestFilterValidation(t *testing.T) {
	bad := []func(*domain.SearchQuery){
		func(q *domain.SearchQuery) { q.PublishedWithinDays = 30 },
		func(q *domain.SearchQuery) { q.MaxAgeYears = ptr(7) },
		func(q *domain.SearchQuery) { q.Bathrooms = -1 },
		func(q *domain.SearchQuery) { q.Area = &domain.AreaRange{Min: 100, Max: 50} },
		func(q *domain.SearchQuery) { q.Bedrooms = &domain.RoomsRange{Min: 0} },
	}
	for i, f := range bad {
		if _, err := urls.New(testBase).SearchURL(with(sale("departamentos", "palermo"), f), 1); err == nil {
			t.Errorf("caso %d: debería fallar", i)
		}
	}
}

// testBase es un host ficticio: estos tests no tocan la red.
const testBase = "https://www.portal.test"
