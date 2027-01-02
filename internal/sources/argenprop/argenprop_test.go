package argenprop_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/argenprop"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// base es un host ficticio: nada de esto toca la red. Los fixtures son
// páginas reales del sitio, sin sus scripts ni datos de contacto.
const base = "https://www.portal.test"

const (
	rentP2     = "argenprop/listing_alquiler_recoleta_p2_2027-01-01.html.gz"
	saleP1     = "argenprop/listing_venta_palermo_5amb_2027-01-01.html.gz"
	detailPage = "argenprop/detail_20786965_2027-01-01.html.gz"
	detailURL  = base + "/departamento-en-alquiler-en-recoleta-3-ambientes--20786965"
)

func newSource(t *testing.T) *argenprop.Source {
	t.Helper()
	src, err := argenprop.New(base)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func usd(lo, hi int64) *domain.PriceRange {
	return &domain.PriceRange{Min: lo, Max: hi, Currency: domain.CurrencyUSD}
}

// TestConformance: Argenprop cumple el contrato de ports.Source.
func TestConformance(t *testing.T) {
	sourcetest.Run(t, newSource(t), sourcetest.Fixtures{
		ListingPage:    testutil.Fixture(t, rentP2),
		ListingPageURL: base + "/departamentos/alquiler/recoleta?pagina-2",
		MinListings:    20,
		Detail:         testutil.Fixture(t, detailPage),
		DetailURL:      detailURL,
		WantDetailID:   "20786965",
		Queries: []domain.SearchQuery{
			{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "recoleta", Sort: domain.SortPriceAsc},
			{Operation: domain.OperationSale, Price: usd(100_000, 200_000)},
			{Native: "departamentos/venta/palermo?con-ascensor", Operation: domain.OperationSale},
		},
	})
}

// Las URLs son las que el sitio sirve sin redirigir (verificadas el 01/01/2027).
func TestSearchURL(t *testing.T) {
	src := newSource(t)
	exact := func(n int) *domain.RoomsRange { return &domain.RoomsRange{Min: n, Max: n} }
	cases := []struct {
		q    domain.SearchQuery
		page int
		want string
	}{
		{domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "recoleta"}, 2, "/departamentos/alquiler/recoleta?pagina-2"},
		{domain.SearchQuery{Operation: domain.OperationRent, Location: "recoleta"}, 1, "/inmuebles/alquiler/recoleta"},
		{domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "terrenos", Location: "tigre"}, 1, "/terrenos/venta/partido-de-tigre"},
		{domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "cocheras"}, 1, "/cocheras/alquiler"},
		{domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "oficinas", Location: "caba"}, 1, "/oficinas/alquiler/capital-federal"},
		{
			domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "depto", Location: "palermo", Rooms: exact(1), Price: usd(1, 400), Sort: domain.SortPriceAsc},
			2,
			"/departamentos/alquiler/palermo/monoambiente/dolares-hasta-400/orden-menorprecio?pagina-2",
		},
		{
			domain.SearchQuery{
				Operation: domain.OperationSale, PropertyType: "departamentos", Location: "palermo", Rooms: exact(3), Bedrooms: exact(2),
				Price: usd(90_000, 200_000), Garages: 1, Sort: domain.SortPriceAsc,
			},
			1,
			"/departamentos/venta/palermo/3-ambientes/2-dormitorios/dolares-90000-200000/con-cochera/orden-menorprecio",
		},
		{
			domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "ph", Location: "la-boca", Rooms: &domain.RoomsRange{Min: 5}, Sort: domain.SortNewest},
			1,
			"/ph/venta/boca/5-o-mas-ambientes/orden-masnuevos",
		},
		{
			domain.SearchQuery{Native: "departamentos/venta/palermo?con-ascensor", Sort: domain.SortPriceAsc},
			3,
			"/departamentos/venta/palermo/orden-menorprecio?con-ascensor&pagina-3",
		},
	}
	for _, c := range cases {
		if got, err := src.SearchURL(c.q, c.page); err != nil || got != base+c.want {
			t.Errorf("%+v p%d:\n got %s (%v)\nwant %s", c.q, c.page, got, err, base+c.want)
		}
	}
	age := 5
	for _, q := range []domain.SearchQuery{
		{Operation: domain.OperationRent, PropertyType: "castillos"},
		{Operation: domain.OperationRent, Rooms: &domain.RoomsRange{Min: 2, Max: 3}},
		{Operation: domain.OperationRent, Rooms: &domain.RoomsRange{Min: 3}}, // el sitio lo descarta
		{Operation: domain.OperationRent, Price: &domain.PriceRange{Min: 1, Max: 900_000, Currency: domain.CurrencyARS}},
		{Operation: domain.OperationRent, Bathrooms: 2},
		{Operation: domain.OperationRent, MaxAgeYears: &age},
	} {
		if _, err := src.SearchURL(q, 1); !errors.Is(err, domain.ErrInvalidQuery) {
			t.Errorf("%+v: quería ErrInvalidQuery, dio %v", q, err)
		}
	}
}

func TestParseSearchURL(t *testing.T) {
	src := newSource(t)
	q, err := src.ParseSearchURL(base + "/departamentos/alquiler/recoleta/2-ambientes?con-ascensor&pagina-3")
	if err != nil || q.Operation != domain.OperationRent || q.Source != argenprop.ID || q.Native != "departamentos/alquiler/recoleta/2-ambientes?con-ascensor" {
		t.Fatalf("%+v, %v", q, err)
	}
	for _, bad := range []string{detailURL, "https://otro.test/departamentos/alquiler", base + "/", base + "/blog/nota"} {
		if _, err := src.ParseSearchURL(bad); !errors.Is(err, domain.ErrInvalidQuery) {
			t.Errorf("%s: quería ErrInvalidQuery, dio %v", bad, err)
		}
	}
}

func TestListingID(t *testing.T) {
	src := newSource(t)
	for u, want := range map[string]string{
		detailURL: "20786965",
		"/emprendimientos/emprendimiento-en-palermo--15676569": "15676569",
		base + "/aviso--20786965":                              "20786965",
		base + "/departamentos/alquiler/recoleta?pagina-2":     "",
		"https://otro.test/departamento-en-venta--20786965":    "",
	} {
		if id, ok := src.ListingID(u); id != want || ok != (want != "") {
			t.Errorf("ListingID(%s) = %q, %v", u, id, ok)
		}
	}
}

func TestParseListingPage(t *testing.T) {
	src := newSource(t)
	p, err := src.ParseListingPage(testutil.Fixture(t, rentP2), base+"/departamentos/alquiler/recoleta?pagina-2")
	if err != nil {
		t.Fatal(err)
	}
	if p.Paging != (domain.Paging{Total: 970, TotalPages: 49, CurrentPage: 2}) {
		t.Errorf("paginado: %+v", p.Paging)
	}
	l := p.Listings[0]
	f := l.Features
	if l.ID != "20649348" || l.PropertyType != "Departamentos" || l.Prices[0] != (domain.Price{Amount: 600_000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}) ||
		l.Expenses == nil || l.Expenses.Amount != 164_000 ||
		l.Location.Address != "Arenales 1800, Piso 4" || l.Location.Neighborhood != "Recoleta" || l.Location.City != "Capital Federal" ||
		f.CoveredAreaM2 == nil || *f.CoveredAreaM2 != 23 || f.Bathrooms == nil || *f.Bathrooms != 1 || f.AgeYears == nil || *f.AgeYears != 43 ||
		len(l.Photos) != 8 || l.Publisher.Name == "" {
		t.Errorf("primer aviso: %+v", l)
	}
	if p.Listings[3].Prices[0].Currency != domain.CurrencyUSD {
		t.Errorf("moneda: %+v", p.Listings[3].Prices)
	}
	for _, l := range p.Listings {
		for _, ph := range l.Photos {
			if strings.Contains(ph, "_small") || !(ports.SourceInfo{PhotoHosts: src.Info().PhotoHosts}).OwnsPhoto(ph) {
				t.Errorf("foto: %s", ph)
			}
		}
	}
}

// «Consultar precio» esconde un monto en los atributos: no se informa.
func TestHiddenPriceIsNotReported(t *testing.T) {
	p, err := newSource(t).ParseListingPage(testutil.Fixture(t, saleP1), base+"/departamentos/venta/palermo/5-o-mas-ambientes/orden-menorprecio")
	if err != nil {
		t.Fatal(err)
	}
	hidden := 0
	for _, l := range p.Listings {
		if len(l.Prices) == 0 {
			hidden++
		} else if l.Prices[0].Currency != domain.CurrencyUSD || l.Prices[0].Operation != domain.OperationSale {
			t.Errorf("%s: %+v", l.ID, l.Prices)
		}
	}
	if hidden != 3 || p.Paging.Total != 507 {
		t.Errorf("sin precio: %d, total %d", hidden, p.Paging.Total)
	}
}

func TestSuggestedListingsAreSkipped(t *testing.T) {
	html := strings.Replace(string(testutil.Fixture(t, rentP2)), `esavisosugerido="False"`, `esavisosugerido="True"`, 1)
	p, err := newSource(t).ParseListingPage([]byte(html), base+"/x")
	if err != nil || len(p.Listings) != 19 {
		t.Errorf("%d avisos, %v", len(p.Listings), err)
	}
}

func TestParseDetail(t *testing.T) {
	l, err := newSource(t).ParseDetail(testutil.Fixture(t, detailPage), base+"/aviso--20786965")
	if err != nil {
		t.Fatal(err)
	}
	f := l.Features
	if l.URL != detailURL || !l.DetailLoaded || l.Prices[0] != (domain.Price{Amount: 1_800_000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}) ||
		l.Expenses == nil || l.Expenses.Amount != 420_000 || l.Geo == nil || *l.Geo != (domain.GeoPoint{Lat: -34.59985, Lon: -58.39108}) ||
		*f.TotalAreaM2 != 100 || *f.Rooms != 3 || *f.Bedrooms != 2 || *f.Bathrooms != 2 || *f.Toilets != 1 || *f.Garages != 1 || *f.AgeYears != 45 ||
		f.Extra["Orientación"] != "Sureste" || l.Location.Neighborhood != "Recoleta" || l.Location.City != "Capital Federal" ||
		!strings.Contains(l.Description, "\n") || len(l.Photos) != 5 || l.Publisher.Name != "Quintana Propiedades" {
		t.Errorf("ficha: %+v", l)
	}
}

// Contra el sitio real se lee con Chrome y no se aporta.
func TestPolicy(t *testing.T) {
	src, err := argenprop.New("")
	if err != nil {
		t.Fatal(err)
	}
	if p := src.Policy(); p.Fetcher != "browser" || !p.Private || p.SplitCurrency != domain.CurrencyUSD || p.StableSort != domain.SortNewest || p.MinWatchInterval == 0 {
		t.Errorf("%+v", p)
	}
	if p := newSource(t).Policy(); p.Fetcher != "" {
		t.Errorf("un sitio de prueba no necesita Chrome: %+v", p)
	}
	if _, err := argenprop.New("nada"); err == nil {
		t.Error("URL base inválida")
	}
}
