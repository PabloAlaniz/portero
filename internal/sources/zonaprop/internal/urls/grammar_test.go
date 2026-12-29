package urls_test

import (
	"os"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/dom"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/preloaded"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// Cada caso es una búsqueda verificada contra el sitio real el 18/10/2026:
// la URL que arma el builder no redirigió, y el sitio informó los filtros
// aplicados (appliedFilters) esperados. El HTML quedó en testdata/zonaprop/grammar/.
type grammarCase struct {
	slug  string // nombre del fixture = path de la URL sin ".html"
	q     domain.SearchQuery
	page  int
	total int
	// expectativas sobre los avisos
	city, neighborhood string
	propertyType       string
}

func rent(t, loc string) domain.SearchQuery {
	return domain.SearchQuery{Operation: domain.OperationRent, PropertyType: t, Location: loc, Sort: domain.SortPriceAsc}
}

func sale(t, loc string) domain.SearchQuery {
	q := rent(t, loc)
	q.Operation = domain.OperationSale
	return q
}

func temp(t, loc string) domain.SearchQuery {
	q := rent(t, loc)
	q.Operation = domain.OperationTempRent
	return q
}
func relevance(q domain.SearchQuery) domain.SearchQuery { q.Sort = domain.SortRelevance; return q }
func rooms(q domain.SearchQuery, min, max int) domain.SearchQuery {
	q.Rooms = &domain.RoomsRange{Min: min, Max: max}
	return q
}

func price(q domain.SearchQuery, min, max int64, c domain.Currency) domain.SearchQuery {
	q.Price = &domain.PriceRange{Min: min, Max: max, Currency: c}
	return q
}

var grammarCases = []grammarCase{
	// barrios de CABA
	{slug: "departamentos-venta-belgrano-orden-precio-ascendente", q: sale("departamentos", "belgrano"), total: 6554, city: "Capital Federal", neighborhood: "Belgrano", propertyType: "Departamentos"},
	{slug: "ph-venta-caballito-orden-precio-ascendente", q: sale("ph", "caballito"), total: 373, city: "Capital Federal", neighborhood: "Caballito", propertyType: "PH"},
	{slug: "casas-venta-villa-urquiza-mas-de-4-ambientes-orden-precio-ascendente", q: rooms(sale("casas", "villa-urquiza"), 4, 0), total: 153, city: "Capital Federal", neighborhood: "Villa Urquiza", propertyType: "Casas"},
	{slug: "departamentos-alquiler-recoleta-desde-2-hasta-3-ambientes-orden-precio-ascendente-pagina-2", q: rooms(rent("departamentos", "recoleta"), 2, 3), page: 2, total: 923, city: "Capital Federal", neighborhood: "Recoleta"},
	{slug: "locales-comerciales-alquiler-palermo", q: relevance(rent("locales-comerciales", "palermo")), total: 759, city: "Capital Federal", neighborhood: "Palermo", propertyType: "Locales Comerciales"},
	{slug: "oficinas-comerciales-alquiler-capital-federal", q: relevance(rent("oficinas-comerciales", "capital-federal")), total: 5606, city: "Capital Federal", propertyType: "Oficinas comerciales"},
	// GBA
	{slug: "casas-venta-san-isidro-orden-precio-ascendente", q: sale("casas", "san-isidro"), total: 2949, city: "San Isidro", propertyType: "Casas"},
	{slug: "departamentos-alquiler-vicente-lopez-orden-precio-ascendente", q: rent("departamentos", "vicente-lopez"), total: 860, city: "Vicente López"},
	{slug: "casas-alquiler-temporal-tigre-orden-precio-ascendente", q: temp("casas", "tigre"), total: 1019, city: "Tigre", propertyType: "Casas"},
	{slug: "terrenos-venta-tigre-orden-precio-ascendente", q: sale("terrenos", "tigre"), total: 3541, city: "Tigre", propertyType: "Terrenos"},
	// filtros de ambientes y precio
	{slug: "departamentos-alquiler-palermo-1-ambiente", q: rooms(relevance(rent("departamentos", "palermo")), 1, 1), total: 1030, neighborhood: "Palermo"},
	{slug: "departamentos-alquiler-palermo-mas-de-3-ambientes", q: rooms(relevance(rent("departamentos", "palermo")), 3, 0), total: 986, neighborhood: "Palermo"},
	{slug: "departamentos-alquiler-palermo-desde-2-hasta-3-ambientes", q: rooms(relevance(rent("departamentos", "palermo")), 2, 3), total: 1953, neighborhood: "Palermo"},
	{slug: "departamentos-alquiler-palermo-2-ambientes-1000000-1200000-pesos", q: price(rooms(relevance(rent("departamentos", "palermo")), 2, 2), 1000000, 1200000, domain.CurrencyARS), total: 192, neighborhood: "Palermo"},
	{slug: "departamentos-venta-belgrano-2-ambientes-100000-200000-dolar-orden-precio-ascendente", q: price(rooms(sale("departamentos", "belgrano"), 2, 2), 100000, 200000, domain.CurrencyUSD), total: 877, neighborhood: "Belgrano"},
	{slug: "departamentos-alquiler-temporal-palermo-500-1500-dolar-orden-precio-ascendente", q: price(temp("departamentos", "palermo"), 500, 1500, domain.CurrencyUSD), total: 936, neighborhood: "Palermo"},
}

func TestGrammarAgainstRealPages(t *testing.T) {
	b := urls.New(testBase)
	for _, c := range grammarCases {
		t.Run(c.slug, func(t *testing.T) {
			page := c.page
			if page == 0 {
				page = 1
			}
			u, err := b.SearchURL(c.q, page)
			if err != nil {
				t.Fatal(err)
			}
			if want := testBase + "/" + c.slug + ".html"; u != want {
				t.Fatalf("URL\n got %s\nwant %s", u, want)
			}
			fixture := "zonaprop/grammar/" + c.slug + ".html.gz"
			if _, err := os.Stat(testutil.Path(fixture)); err != nil {
				t.Fatalf("falta fixture: %v", err)
			}
			body := testutil.Fixture(t, fixture)
			res, err := preloaded.New("").ParseListingPage(body, u)
			if err != nil {
				t.Fatal(err)
			}
			if res.Paging.Total != c.total || res.Paging.CurrentPage != page || len(res.Listings) != 30 {
				t.Errorf("paging=%+v avisos=%d", res.Paging, len(res.Listings))
			}
			okLoc, okType, okRooms, withRooms := 0, 0, 0, 0
			for _, l := range res.Listings {
				if (c.city == "" || l.Location.City == c.city) && (c.neighborhood == "" || l.Location.Neighborhood == c.neighborhood) {
					okLoc++
				}
				if c.propertyType == "" || strings.EqualFold(l.PropertyType, c.propertyType) {
					okType++
				}
				if c.q.Rooms != nil && l.Features.Rooms != nil {
					withRooms++
					n := *l.Features.Rooms
					if n >= c.q.Rooms.Min && (c.q.Rooms.Max == 0 || n <= c.q.Rooms.Max) {
						okRooms++
					}
				}
			}
			// el sitio mezcla algún aviso destacado de zonas vecinas: exigimos ≥ 80 %
			if okLoc < 24 {
				t.Errorf("ubicación esperada en %d/30 avisos", okLoc)
			}
			if okType < 27 {
				t.Errorf("tipo esperado en %d/30 avisos", okType)
			}
			if withRooms > 0 && okRooms < withRooms*8/10 {
				t.Errorf("ambientes en rango en %d/%d avisos", okRooms, withRooms)
			}
		})
	}
}

// El parser DOM (respaldo) tiene que ubicar los avisos igual que el JSON.
func TestDOMLocationAgreesWithPreloaded(t *testing.T) {
	var total, okNeigh, okCity int
	for _, c := range grammarCases {
		body := testutil.Fixture(t, "zonaprop/grammar/"+c.slug+".html.gz")
		js, err := preloaded.New("").ParseListingPage(body, "u")
		if err != nil {
			t.Fatal(err)
		}
		dm, err := dom.New("").ParseListingPage(body, "u")
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]domain.Location{}
		for _, l := range js.Listings {
			byID[l.ID] = l.Location
		}
		for _, l := range dm.Listings {
			want, ok := byID[l.ID]
			if !ok {
				continue
			}
			total++
			if l.Location.Neighborhood == want.Neighborhood {
				okNeigh++
			} else if testing.Verbose() {
				t.Logf("%s: DOM %q → %+v / JSON %+v", c.slug, l.Location.Raw, l.Location.Neighborhood, want.Neighborhood)
			}
			if l.Location.City == "" || l.Location.City == want.City {
				okCity++
			}
		}
	}
	if total < 400 {
		t.Fatalf("pocos avisos comparados: %d", total)
	}
	t.Logf("barrio: %d/%d, ciudad: %d/%d", okNeigh, total, okCity, total)
	if okNeigh*100 < total*90 || okCity*100 < total*95 {
		t.Errorf("concordancia DOM vs JSON baja: barrio %d/%d ciudad %d/%d", okNeigh, total, okCity, total)
	}
}

func TestRoomsSegmentAndAliases(t *testing.T) {
	if domain.NormalizePropertyType("Oficinas") != "oficinas-comerciales" || domain.NormalizePropertyType("locales") != "locales-comerciales" ||
		domain.NormalizePropertyType("PH") != "ph" || domain.NormalizePropertyType("departamentos") != "departamentos" ||
		domain.NormalizePropertyType("Quintas") != "quintas-vacacionales" {
		t.Error("alias de tipos")
	}
	for in, want := range map[string]domain.RoomsRange{"2": {Min: 2, Max: 2}, "2-3": {Min: 2, Max: 3}, "3+": {Min: 3}} {
		if got, err := domain.ParseRoomsRange(in); err != nil || got != want {
			t.Errorf("%s => %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"0", "3-2", "x", "-1"} {
		if _, err := domain.ParseRoomsRange(bad); err == nil {
			t.Errorf("%q debería fallar", bad)
		}
	}
}
