package mercadolibre_test

import (
	"errors"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// base es un host ficticio: con otra URL base la fuente lleva todas las
// URLs a ese host, así que nada de esto toca la red. Los fixtures son los de
// la librería (páginas reales del sitio).
const base = "https://inmuebles.portal.test"

const (
	listingP2    = "mercadolibre/listing_alquiler_palermo_p2_2026-12-27.html.gz"
	listingRange = "mercadolibre/listing_venta_palermo_rango_p1_2026-12-27.html.gz"
	detailPage   = "mercadolibre/detail_MLA2293165695_2026-12-27.html.gz"
	detailURL    = base + "/MLA-2293165695-departamento-en-alquiler-5-ambientes-doble-cochera-baulera-palermo-_JM"
)

func newSource(t *testing.T) *mercadolibre.Source {
	t.Helper()
	src, err := mercadolibre.New(base)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// TestConformance: MercadoLibre cumple el contrato de ports.Source.
func TestConformance(t *testing.T) {
	sourcetest.Run(t, newSource(t), sourcetest.Fixtures{
		ListingPage:    testutil.Fixture(t, listingP2),
		ListingPageURL: base + "/departamentos/alquiler/capital-federal/palermo/_Desde_49_OrderId_PRICE_NoIndex_True",
		MinListings:    48,
		Detail:         testutil.Fixture(t, detailPage),
		DetailURL:      detailURL,
		WantDetailID:   "MLA2293165695",
		Queries: []domain.SearchQuery{
			{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc},
			{Operation: domain.OperationSale, PropertyType: "casas", Location: "capital-federal", Price: &domain.PriceRange{Min: 100_000, Max: 200_000, Currency: domain.CurrencyUSD}},
			{Native: "departamentos/venta/2-ambientes/capital-federal/belgrano", Operation: domain.OperationSale},
		},
	})
}

func TestSearchURL(t *testing.T) {
	src := newSource(t)
	two, threePlus := domain.RoomsRange{Min: 2, Max: 2}, domain.RoomsRange{Min: 3}
	cases := []struct {
		q    domain.SearchQuery
		page int
		want string
	}{
		{
			domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo"},
			1,
			"/departamentos/alquiler/capital-federal/palermo/",
		},
		{
			domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc},
			2,
			"/departamentos/alquiler/capital-federal/palermo/_Desde_49_OrderId_PRICE_NoIndex_True",
		},
		{
			domain.SearchQuery{
				Operation: domain.OperationSale, PropertyType: "depto", Location: "caba", Rooms: &two,
				Price: &domain.PriceRange{Min: 100_000, Max: 120_000, Currency: domain.CurrencyUSD}, Sort: domain.SortPriceAsc,
			},
			3,
			"/departamentos/venta/2-ambientes/capital-federal/_Desde_97_OrderId_PRICE_PriceRange_100000USD-120000USD_NoIndex_True",
		},
		{
			domain.SearchQuery{Operation: domain.OperationTempRent, Rooms: &threePlus, Bedrooms: &domain.RoomsRange{Min: 1, Max: 1}},
			1,
			"/alquiler-temporario/1-dormitorio/mas-de-3-ambientes/",
		},
		{
			domain.SearchQuery{Operation: domain.OperationRent, Price: &domain.PriceRange{Min: 0, Max: 800_000}},
			1,
			"/alquiler/_PriceRange_0ARS-800000ARS_NoIndex_True",
		},
		// Fuera de Capital Federal: una ciudad, una zona y un nombre que se
		// repite en otras zonas (gana el barrio de Capital Federal).
		{domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "casas", Location: "tigre"}, 1, "/casas/venta/bsas-gba-norte/tigre/"},
		{domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "ph", Location: "cordoba"}, 1, "/ph/venta/cordoba/"},
		{domain.SearchQuery{Operation: domain.OperationSale, Location: "gba-norte"}, 1, "/venta/bsas-gba-norte/"},
		{domain.SearchQuery{Operation: domain.OperationRent, Location: "belgrano"}, 1, "/alquiler/capital-federal/belgrano/"},
		{
			domain.SearchQuery{Operation: domain.OperationTempRent, PropertyType: "quintas", Location: "gba-norte"},
			1,
			"/quintas/alquiler-temporario/bsas-gba-norte/",
		},
		{
			domain.SearchQuery{Native: "departamentos/alquiler/capital-federal/palermo/_PriceRange_0ARS-800000ARS", Sort: domain.SortPriceDesc},
			2,
			"/departamentos/alquiler/capital-federal/palermo/_Desde_49_OrderId_PRICE*DESC_PriceRange_0ARS-800000ARS_NoIndex_True",
		},
	}
	for _, c := range cases {
		got, err := src.SearchURL(c.q, c.page)
		if err != nil || got != base+c.want {
			t.Errorf("%+v p%d:\n got %s (%v)\nwant %s", c.q, c.page, got, err, base+c.want)
		}
	}
	age := 5
	for _, q := range []domain.SearchQuery{
		{Operation: domain.OperationRent, Location: "atlantida"}, // no la conoce
		{Operation: domain.OperationRent, Location: "la-plata"},  // está en dos zonas
		{Operation: domain.OperationRent, PropertyType: "cocheras"},
		{Operation: domain.OperationRent, Sort: domain.SortNewest},
		{Operation: domain.OperationRent, Rooms: &domain.RoomsRange{Min: 2, Max: 3}},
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
	q, err := src.ParseSearchURL(base + "/departamentos/alquiler/capital-federal/palermo/_Desde_97_OrderId_PRICE_PriceRange_0ARS-800000ARS_NoIndex_True#x")
	if err != nil || q.Operation != domain.OperationRent || q.Source != mercadolibre.ID ||
		q.Native != "departamentos/alquiler/capital-federal/palermo/_OrderId_PRICE_PriceRange_0ARS-800000ARS_NoIndex_True" {
		t.Fatalf("%+v, %v", q, err)
	}
	u, err := src.SearchURL(q, 2)
	if want := base + "/departamentos/alquiler/capital-federal/palermo/_Desde_49_OrderId_PRICE_PriceRange_0ARS-800000ARS_NoIndex_True"; err != nil || u != want {
		t.Errorf("ida y vuelta: %s (%v)", u, err)
	}
	for _, bad := range []string{detailURL, "https://otro.test/departamentos/alquiler/", base + "/"} {
		if _, err := src.ParseSearchURL(bad); !errors.Is(err, domain.ErrInvalidQuery) {
			t.Errorf("%s: quería ErrInvalidQuery, dio %v", bad, err)
		}
	}
}

// TestRealHosts: contra el sitio real, las búsquedas y las fichas viven en
// hosts distintos del mismo dominio.
func TestRealHosts(t *testing.T) {
	src, err := mercadolibre.New("")
	if err != nil {
		t.Fatal(err)
	}
	if i := src.Info(); i.ID != "mercadolibre" || i.Name != "MercadoLibre" || i.BaseURL != mercadolibre.DefaultBaseURL {
		t.Errorf("info: %+v", i)
	}
	if p := src.Policy(); p.MinWatchInterval == 0 || !p.PriceSplit || p.PageSize != 48 {
		t.Errorf("política: %+v", p)
	}
	ficha := "https://departamento.mercadolibre.com.ar/MLA-2293165695-depto-en-palermo-_JM"
	if id, ok := src.ListingID(ficha + "#polycard_client=search"); !ok || id != "MLA2293165695" {
		t.Errorf("ListingID = %q, %v", id, ok)
	}
	if u, err := src.DetailURL("MLA2293165695"); err != nil || u != "https://inmueble.mercadolibre.com.ar/MLA-2293165695-_JM" {
		t.Errorf("DetailURL(id) = %q, %v", u, err)
	}
	if u, err := src.DetailURL(ficha + "?x=1#y"); err != nil || u != ficha {
		t.Errorf("DetailURL(url) = %q, %v", u, err)
	}
	for u, want := range map[string]bool{
		ficha: true,
		"https://inmuebles.mercadolibre.com.ar/departamentos/alquiler/": true,
		"https://mercadolibre.com.ar.evil.test/MLA-2293165695-x-_JM":    false,
		"https://evilmercadolibre.com.ar/MLA-2293165695-x-_JM":          false,
		"https://www.zonaprop.com.ar/departamentos-alquiler.html":       false,
	} {
		if src.Owns(u) != want {
			t.Errorf("Owns(%s) = %v", u, !want)
		}
	}
	for _, u := range []string{
		"https://inmuebles.mercadolibre.com.ar/departamentos/alquiler/",
		"https://departamento.mercadolibre.com.ar/x/MLA-2293165695-x-_JM",
		"https://departamento.mercadolibre.com.ar/MLA-2293165695-x-_JM/otra",
		"https://departamento.mercadolibre.com.ar/MLA-22-x-_JM",
	} {
		if id, ok := src.ListingID(u); ok {
			t.Errorf("ListingID(%s) = %q: no es una ficha", u, id)
		}
	}
}

func TestParseListingPage(t *testing.T) {
	src := newSource(t)
	page, err := src.ParseListingPage(testutil.Fixture(t, listingRange),
		base+"/departamentos/venta/capital-federal/palermo/_PriceRange_100000USD-120000USD_NoIndex_True")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Listings) != 48 || page.Parser != "state" || page.Fallback {
		t.Fatalf("%d avisos, parser %q, fallback %v", len(page.Listings), page.Parser, page.Fallback)
	}
	if page.Paging != (domain.Paging{Total: 490, TotalPages: 11, CurrentPage: 1}) {
		t.Errorf("paginación: %+v", page.Paging)
	}
	devs := 0
	for _, l := range page.Listings {
		p, ok := l.MainPrice(domain.OperationSale)
		if !ok || p.Currency != domain.CurrencyUSD || p.Amount < 100_000 || p.Amount > 120_000 || p.Operation != domain.OperationSale {
			t.Errorf("%s: precio %+v", l.ID, l.Prices)
		}
		if l.Title == "" || l.PropertyType != "Departamentos" || l.Location.City != "Capital Federal" || len(l.Photos) == 0 {
			t.Errorf("%s: %q %q %+v fotos=%d", l.ID, l.Title, l.PropertyType, l.Location, len(l.Photos))
		}
		if !src.Info().OwnsPhoto(l.Photos[0]) {
			t.Errorf("%s: la foto %s no es de la fuente", l.ID, l.Photos[0])
		}
		if l.PostingType == domain.PostingDevelopment {
			devs++
		}
	}
	if devs != 2 {
		t.Errorf("%d emprendimientos, quería 2", devs)
	}
	l := page.Listings[0]
	if l.Location.Neighborhood != "Palermo" || l.Features.Rooms == nil || l.Summary == "" {
		t.Errorf("primer aviso: %+v %+v %q", l.Location, l.Features, l.Summary)
	}

	// La página 2 del alquiler, ordenada por precio.
	page, err = src.ParseListingPage(testutil.Fixture(t, listingP2), base+"/departamentos/alquiler/capital-federal/palermo/_Desde_49_OrderId_PRICE_NoIndex_True")
	if err != nil {
		t.Fatal(err)
	}
	if page.Paging != (domain.Paging{Total: 1157, TotalPages: 25, CurrentPage: 2}) {
		t.Errorf("paginación p2: %+v", page.Paging)
	}
}

func TestParseDetail(t *testing.T) {
	src := newSource(t)
	l, err := src.ParseDetail(testutil.Fixture(t, detailPage), detailURL+"#polycard_client=search")
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != "MLA2293165695" || l.URL != detailURL || !l.DetailLoaded || l.PropertyType != "Departamentos" {
		t.Errorf("id %q url %q tipo %q", l.ID, l.URL, l.PropertyType)
	}
	if p, ok := l.MainPrice(domain.OperationRent); !ok || p != (domain.Price{Amount: 4000, Currency: domain.CurrencyUSD, Operation: domain.OperationRent}) {
		t.Errorf("precio: %+v", l.Prices)
	}
	if l.Expenses == nil || *l.Expenses != (domain.Price{Amount: 2_500_000, Currency: domain.CurrencyARS}) {
		t.Errorf("expensas: %+v", l.Expenses)
	}
	f := l.Features
	if f.TotalAreaM2 == nil || *f.TotalAreaM2 != 400 || f.Rooms == nil || *f.Rooms != 5 || f.Bedrooms == nil || *f.Bedrooms != 4 ||
		f.Bathrooms == nil || *f.Bathrooms != 2 || f.Garages == nil || *f.Garages != 2 || f.AgeYears == nil || *f.AgeYears != 45 {
		t.Errorf("características: %+v", f)
	}
	if f.Extra["Disposición"] != "Frente" || len(l.Amenities) < 10 {
		t.Errorf("extra %+v, amenities %v", f.Extra, l.Amenities)
	}
	if l.Location.Address != "Libertador Al 2100" || l.Location.Neighborhood != "Palermo" || l.Location.City != "Capital Federal" {
		t.Errorf("ubicación: %+v", l.Location)
	}
	if l.Geo == nil || l.Geo.Lat > -34.5 || l.Geo.Lat < -34.7 || l.Geo.Lon > -58.3 || l.Geo.Lon < -58.5 {
		t.Errorf("geo: %+v", l.Geo)
	}
	if l.Publisher.Name != "Interwin" || l.Description == "" || len(l.Photos) != 5 {
		t.Errorf("anunciante %q, descripción %d, fotos %d", l.Publisher.Name, len(l.Description), len(l.Photos))
	}
	for _, ph := range l.Photos {
		if !src.Info().OwnsPhoto(ph) {
			t.Errorf("foto ajena: %s", ph)
		}
	}
}

// TestBlocked: la página de verificación de cuenta es un bloqueo, no otra
// búsqueda.
func TestBlocked(t *testing.T) {
	src, err := mercadolibre.New("")
	if err != nil {
		t.Fatal(err)
	}
	for _, wall := range []string{
		"https://www.mercadolibre.com.ar/gz/account-verification?go=https%3A%2F%2Finmuebles.mercadolibre.com.ar%2Fdepartamentos%2Falquiler&tid=x",
		"https://www.mercadolibre.com.ar/captcha/wall/web-risk-verification?go_url=https%3A%2F%2Finmuebles.mercadolibre.com.ar%2Fph%2Fventa%2F&tid=x",
	} {
		if reason, ok := src.Blocked(wall); !ok || reason == "" {
			t.Errorf("Blocked(%q) = %q, %v", wall, reason, ok)
		}
	}
	for _, u := range []string{
		"https://inmuebles.mercadolibre.com.ar/departamentos/alquiler/capital-federal/palermo/",
		"https://inmueble.mercadolibre.com.ar/MLA-2293165695-_JM",
		"https://www.otro.test/gz/account-verification",
		"",
	} {
		if _, ok := src.Blocked(u); ok {
			t.Errorf("Blocked(%q) = true", u)
		}
	}
}
