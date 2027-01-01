package mirandabosch_test

import (
	"bytes"
	"errors"
	"regexp"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/mirandabosch"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// base es un host ficticio: con otra URL base la fuente lleva la web y la
// API a ese host, así que nada de esto toca la red.
const base = "https://www.portal.test"

const (
	searchP1   = "mirandabosch/search_venta_palermo_p1_2027-01-01.json.gz"
	searchP2   = "mirandabosch/search_venta_palermo_p2_2027-01-01.json.gz"
	property   = "mirandabosch/property_2874461_2027-01-01.json.gz"
	detailPage = "mirandabosch/detail_2874461_2027-01-01.html.gz"

	searchQuery = "/properties/search?country=argentina&is_commercial_search=false&limit=20&location=56&operation=sale&sort=by_price_low"
	detailURL   = base + "/Departamentos-en-Venta-en-Palermo-Cabello-3700_MB2874461"
	detailID    = "2874461"
)

func newSource(t testing.TB) *mirandabosch.Source {
	t.Helper()
	src, err := mirandabosch.New(base)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// TestConformance: Miranda Bosch cumple el contrato de ports.Source, con el
// aviso leído de la API y de la ficha de la web.
func TestConformance(t *testing.T) {
	fx := sourcetest.Fixtures{
		ListingPage:    testutil.Fixture(t, searchP1),
		ListingPageURL: base + searchQuery + "&offset=0",
		MinListings:    20,
		Detail:         testutil.Fixture(t, detailPage),
		DetailURL:      detailURL,
		WantDetailID:   detailID,
		Queries: []domain.SearchQuery{
			{Operation: domain.OperationSale, PropertyType: "departamentos", Location: "palermo", Sort: domain.SortPriceAsc},
			{Operation: domain.OperationRent, Location: "capital-federal", Price: &domain.PriceRange{Min: 1000, Max: 2000, Currency: domain.CurrencyUSD}},
			{Native: "location=56&operation=sale", Operation: domain.OperationSale},
		},
	}
	t.Run("web", func(t *testing.T) { sourcetest.Run(t, newSource(t), fx) })
	fx.Detail, fx.DetailURL = testutil.Fixture(t, property), base+"/properties/"+detailID
	t.Run("api", func(t *testing.T) { sourcetest.Run(t, newSource(t), fx) })
}

func TestSearchURL(t *testing.T) {
	src := newSource(t)
	const tail = "country=argentina&is_commercial_search=false&limit=20"
	cases := []struct {
		q    domain.SearchQuery
		page int
		want string
	}{
		{
			domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "depto", Location: "palermo", Sort: domain.SortPriceAsc},
			1,
			"?" + tail + "&location=56&offset=0&operation=sale&property_type=2&sort=by_price_low",
		},
		{
			domain.SearchQuery{Operation: domain.OperationRent, Location: "caba", Rooms: &domain.RoomsRange{Min: 2, Max: 3}, Bedrooms: &domain.RoomsRange{Min: 1, Max: 1}},
			3,
			"?bedrooms=1&" + tail + "&location=1&offset=40&operation=rent&rooms=2%2C3",
		},
		{
			domain.SearchQuery{Operation: domain.OperationSale, Price: &domain.PriceRange{Min: 100_000, Max: 150_000, Currency: domain.CurrencyUSD}, Sort: domain.SortNewest},
			1,
			"?" + tail + "&offset=0&operation=sale&price_from=100000&price_to=150000&sort=most_recent",
		},
		// Los tipos comerciales salen de la búsqueda comercial del sitio.
		{
			domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "oficinas", Location: "ubicacion-7022"},
			1,
			"?country=argentina&is_commercial_search=true&limit=20&location=7022&offset=0&operation=rent&property_type=11",
		},
		{domain.SearchQuery{Operation: domain.OperationTempRent}, 1, "?" + tail + "&offset=0&operation=temporary_rent"},
		// Una búsqueda pegada conserva su orden; sin orden, toma el pedido.
		{
			domain.SearchQuery{Native: "location=65&operation=sale&sort=most_recent", Sort: domain.SortPriceAsc},
			2,
			"?" + tail + "&location=65&offset=20&operation=sale&sort=most_recent",
		},
		{
			domain.SearchQuery{Native: "garages=1&location=65&operation=sale", Sort: domain.SortPriceDesc},
			1,
			"?country=argentina&garages=1&is_commercial_search=false&limit=20&location=65&offset=0&operation=sale&sort=by_price_high",
		},
	}
	for _, c := range cases {
		got, err := src.SearchURL(c.q, c.page)
		if want := base + "/properties/search" + c.want; err != nil || got != want {
			t.Errorf("%+v p%d:\n got %s (%v)\nwant %s", c.q, c.page, got, err, want)
		}
	}
	age := 5
	for _, q := range []domain.SearchQuery{
		{Operation: domain.OperationSale, Location: "tandil"},                                       // no la conoce
		{Operation: domain.OperationSale, PropertyType: "galpones"},                                 // tipo sin traducción
		{Operation: domain.OperationSale, Rooms: &domain.RoomsRange{Min: 3}},                        // sin «N o más»
		{Operation: domain.OperationSale, Rooms: &domain.RoomsRange{Min: 3, Max: 12}},               // más de lo que filtra
		{Operation: domain.OperationRent, Price: &domain.PriceRange{Max: 900_000, Currency: "ARS"}}, // solo dólares
		{Operation: domain.OperationSale, Bathrooms: 2},                                             // filtro que no arma
		{Operation: domain.OperationSale, MaxAgeYears: &age},                                        //
		{Native: "operation=sale&quicksearch=x"},                                                    // filtro desconocido
		{Native: "location=56"},                                                                     // sin operación
		{Native: "operation=sale&location=abc"},                                                     // valor inválido
		{Native: "operation=sale&country=uruguay"},                                                  // otro país
		{Operation: domain.OperationSale, Sort: "por-superficie"},                                   // orden desconocido
	} {
		if _, err := src.SearchURL(q, 1); !errors.Is(err, domain.ErrInvalidQuery) {
			t.Errorf("%+v: quería ErrInvalidQuery, dio %v", q, err)
		}
	}
}

// TestRealSite: contra el sitio real las búsquedas y los avisos por id salen
// de la API, y las fichas de la web quedan en la web.
func TestRealSite(t *testing.T) {
	src, err := mirandabosch.New("")
	if err != nil {
		t.Fatal(err)
	}
	const api, web = "https://sitemiddle.mirandabosch.com", "https://www.mirandabosch.com"
	u, err := src.SearchURL(domain.SearchQuery{Operation: domain.OperationSale, Location: "recoleta"}, 2)
	if want := api + "/properties/search?country=argentina&is_commercial_search=false&limit=20&location=65&offset=20&operation=sale"; err != nil || u != want {
		t.Errorf("SearchURL = %s (%v)\nwant %s", u, err, want)
	}
	ficha := web + "/Departamentos-en-Venta-en-Palermo-República-Árabe-Siria-2700_MB2833177"
	for ref, want := range map[string]string{
		"2874461":                       api + "/properties/2874461",
		"MB2874461":                     api + "/properties/2874461",
		api + "/properties/2874461?x=1": api + "/properties/2874461",
		ficha + "?utm=1":                web + "/Departamentos-en-Venta-en-Palermo-Rep%C3%BAblica-%C3%81rabe-Siria-2700_MB2833177",
	} {
		if got, err := src.DetailURL(ref); err != nil || got != want {
			t.Errorf("DetailURL(%q) = %q (%v), quería %q", ref, got, err, want)
		}
	}
	for _, ref := range []string{"", "0", "abc", web + "/residencial/venta", api + "/properties/search", "https://otro.test/x_MB1"} {
		if _, err := src.DetailURL(ref); !errors.Is(err, domain.ErrInvalidRef) {
			t.Errorf("DetailURL(%q): quería ErrInvalidRef, dio %v", ref, err)
		}
	}
	for raw, want := range map[string]string{
		ficha:                       "2833177",
		api + "/properties/2833177": "2833177",
		// Cada forma vale solo en su host, y solo como ruta completa.
		web + "/properties/2833177":                 "",
		api + "/x_MB2833177":                        "",
		web + "/residencial/x_MB2833177":            "",
		web + "/residencial/venta-palermo":          "",
		web + "/x?next=/y_MB2833177":                "",
		"https://mirandabosch.com.ar/x_MB123":       "",
		"https://user@www.mirandabosch.com/x_MB123": "",
	} {
		if got, ok := src.ListingID(raw); got != want || ok != (want != "") {
			t.Errorf("ListingID(%q) = %q, %v; quería %q", raw, got, ok, want)
		}
	}
	for raw, want := range map[string]bool{
		web + "/contacto": true, "https://mirandabosch.com/": true, api + "/properties/types": true,
		"/residencial/venta":                 true,
		"https://images.mirandabosch.com/x":  false,
		"https://art.mirandabosch.com/":      false,
		"https://www.mirandabosch.com.ar/":   false,
		"ftp://www.mirandabosch.com/":        false,
		"residencial/venta":                  false,
		"https://evil.test/www.mirandabosch": false,
	} {
		if got := src.Owns(raw); got != want {
			t.Errorf("Owns(%q) = %v", raw, got)
		}
	}
	if p := src.Policy(); p.MinWatchInterval == 0 || p.PriceSplit {
		t.Errorf("política contra el sitio real: %+v", p)
	}
}

func TestParseSearchURL(t *testing.T) {
	src := newSource(t)
	cases := map[string]string{
		"/residencial/venta":                                                                              "operation=sale",
		"/residencial/venta-palermo-en-capital-federal":                                                   "location=7022&operation=sale",
		"/residencial/venta-palermo-palermo-chico-palermo-hollywood":                                      "location=56%2C4343%2C4344&operation=sale",
		"/residencial/departamentos-venta-recoleta-de-2-ambientes":                                        "location=65&operation=sale&property_type=2&rooms=2",
		"/residencial/casas-ph-alquiler-temporal-ubicacion-98":                                            "location=98&operation=temporary_rent&property_type=1%2C3",
		"/residencial/venta-belgrano-de-1-dormitorio-de-2-3-ambientes":                                    "bedrooms=1&location=36&operation=sale&rooms=2%2C3",
		"/residencial/venta-menos-200000-dolar":                                                           "operation=sale&price_to=200000",
		"/residencial/alquiler-mas-1500-dolar-orden-precio-mas-bajo":                                      "operation=rent&price_from=1500&sort=by_price_low",
		"/residencial/venta-palermo-100000-150000-dolar-pagina-3":                                         "location=56&operation=sale&price_from=100000&price_to=150000",
		"/residencial/venta-orden-mas-recientes-pagina-2/":                                                "operation=sale&sort=most_recent",
		"/comercial/oficinas-alquiler":                                                                    "is_commercial_search=true&operation=rent&property_type=11",
		"/comercial/locales-comerciales-venta-centro-microcentro":                                         "is_commercial_search=true&location=41&operation=sale&property_type=9",
		"/properties/search?operation=sale&location=56&limit=50&offset=100&country=argentina&restrooms=2": "location=56&operation=sale&restrooms=2",
	}
	for raw, want := range cases {
		q, err := src.ParseSearchURL(base + raw)
		if err != nil || q.Native != want || q.Source != mirandabosch.ID || q.Operation == domain.OperationUnknown {
			t.Errorf("%s:\n got %+v (%v)\nwant %s", raw, q, err, want)
			continue
		}
		if _, err := src.SearchURL(q, 1); err != nil {
			t.Errorf("%s: la búsqueda leída no se puede armar: %v", raw, err)
		}
	}
	for _, raw := range []string{
		base + "/residencial",                      // sin operación
		base + "/residencial/palermo",              // sin operación
		base + "/residencial/venta-tandil",         // ubicación fuera de la tabla
		base + "/residencial/venta-mas-de-2-banos", // filtro que no lee
		base + "/residencial/venta-de-ambientes",   // sin cantidad
		base + "/residencial/venta-orden-raro",     //
		base + "/uruguay/propiedades/venta",        // otro país
		base + "/contacto",                         //
		base + "/properties/types?operation=sale",  // otro endpoint
		detailURL,                             // una ficha
		base + "/properties/" + detailID,      //
		"https://otro.test/residencial/venta", // otro sitio
	} {
		if q, err := src.ParseSearchURL(raw); !errors.Is(err, domain.ErrInvalidQuery) {
			t.Errorf("%s: quería ErrInvalidQuery, dio %+v, %v", raw, q, err)
		}
	}
}

func TestParseListingPage(t *testing.T) {
	src := newSource(t)
	p1, err := src.ParseListingPage(testutil.Fixture(t, searchP1), base+searchQuery+"&offset=0")
	if err != nil {
		t.Fatal(err)
	}
	if p1.Paging != (domain.Paging{Total: 102, TotalPages: 6, CurrentPage: 1}) || p1.Parser != mirandabosch.ParserAPI || p1.Fallback {
		t.Errorf("página 1: %+v parser=%s", p1.Paging, p1.Parser)
	}
	p2, err := src.ParseListingPage(testutil.Fixture(t, searchP2), base+searchQuery+"&offset=20")
	if err != nil {
		t.Fatal(err)
	}
	if p2.Paging.CurrentPage != 2 || len(p2.Listings) != 20 {
		t.Errorf("página 2: %+v, %d avisos", p2.Paging, len(p2.Listings))
	}
	seen := map[string]bool{}
	var last float64
	for _, l := range append(p1.Listings, p2.Listings...) {
		if seen[l.ID] {
			t.Errorf("aviso repetido entre páginas: %s", l.ID)
		}
		seen[l.ID] = true
		price, ok := l.MainPrice(domain.OperationSale)
		if !ok || price.Currency != domain.CurrencyUSD || price.Operation != domain.OperationSale || price.Amount < last {
			t.Errorf("aviso %s: precio %+v (anterior %v): tienen que venir en dólares y en orden", l.ID, price, last)
		}
		last = price.Amount
		if l.Location.Neighborhood == "" || l.Geo == nil || len(l.Photos) == 0 || l.Title == "" || l.PropertyType == "" || l.Summary == "" {
			t.Errorf("aviso %s incompleto: %+v", l.ID, l)
		}
		if l.Publisher.Name != mirandabosch.Name || l.DetailLoaded {
			t.Errorf("aviso %s: anunciante %+v, detail=%v", l.ID, l.Publisher, l.DetailLoaded)
		}
		for _, ph := range l.Photos {
			if !src.Info().OwnsPhoto(ph) {
				t.Errorf("aviso %s: foto de otro dominio %s", l.ID, ph)
			}
		}
	}

	// Una búsqueda sin resultados es una página válida y vacía.
	empty, err := src.ParseListingPage([]byte(`{"total":0,"items":[]}`), base+searchQuery)
	if err != nil || len(empty.Listings) != 0 || empty.Paging.TotalPages != 0 {
		t.Errorf("búsqueda vacía: %+v, %v", empty, err)
	}
	// Lo que no es la respuesta de una búsqueda es ErrNoData.
	for _, body := range []string{`{}`, `{"total":3}`, `{"items":[]}`, `[]`, `{"total":2,"items":[{"id":"x"},{"title":"sin id"}]}`, `{"message":"error"}`} {
		if _, err := src.ParseListingPage([]byte(body), base+searchQuery); !errors.Is(err, ports.ErrNoData) {
			t.Errorf("%s: quería ErrNoData, dio %v", body, err)
		}
	}
	// Un aviso ilegible o repetido no tira la página.
	page, err := src.ParseListingPage([]byte(`{"total":3,"items":[{"id":7,"show_price":false,"price":{"value":100,"currency":"USD"}},{"id":7},{"id":null}]}`), base+searchQuery)
	if err != nil || len(page.Listings) != 1 || len(page.Listings[0].Prices) != 0 {
		t.Errorf("página con avisos raros: %+v, %v", page, err)
	}
	if want := base + "/properties/7"; page.Listings[0].URL != want {
		t.Errorf("sin link, la URL es la del aviso en la API: %s", page.Listings[0].URL)
	}
}

// TestParseDetail: el aviso de la API y la ficha de la web dan lo mismo.
func TestParseDetail(t *testing.T) {
	src := newSource(t)
	api, err := src.ParseDetail(testutil.Fixture(t, property), base+"/properties/"+detailID)
	if err != nil {
		t.Fatal(err)
	}
	web, err := src.ParseDetail(testutil.Fixture(t, detailPage), detailURL)
	if err != nil {
		t.Fatal(err)
	}
	if api.Parser != mirandabosch.ParserAPI || web.Parser != mirandabosch.ParserNextData {
		t.Errorf("parsers: api=%s web=%s", api.Parser, web.Parser)
	}
	for name, l := range map[string]domain.Listing{"api": api, "web": web} {
		f := l.Features
		switch {
		case l.ID != detailID || l.URL != detailURL || !l.DetailLoaded:
			t.Errorf("%s: id=%s url=%s detail=%v", name, l.ID, l.URL, l.DetailLoaded)
		case len(l.Prices) != 1 || l.Prices[0] != (domain.Price{Amount: 890_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}):
			t.Errorf("%s: precio %+v", name, l.Prices)
		case l.Expenses == nil || *l.Expenses != (domain.Price{Amount: 796_054, Currency: domain.CurrencyARS}):
			t.Errorf("%s: expensas %+v", name, l.Expenses)
		case f.TotalAreaM2 == nil || *f.TotalAreaM2 != 122.18 || f.CoveredAreaM2 == nil || *f.CoveredAreaM2 != 121.18:
			t.Errorf("%s: superficies %+v", name, f)
		case f.Rooms == nil || *f.Rooms != 3 || f.Bedrooms == nil || *f.Bedrooms != 2 || f.Bathrooms == nil || *f.Bathrooms != 2 || f.AgeYears == nil || *f.AgeYears != 115:
			t.Errorf("%s: características %+v", name, f)
		case f.Extra["Disposición"] != "Frente" || f.Extra["Expensas"] != "":
			t.Errorf("%s: extras %+v", name, f.Extra)
		case l.Location.Address != "Cabello al 3700" || l.Location.Neighborhood != "Palermo" || l.Location.Zone != "" ||
			l.Location.City != "Capital Federal" || l.Location.Province != "Capital Federal" || l.Location.Raw != "Capital Federal > Palermo > Palermo":
			t.Errorf("%s: ubicación %+v", name, l.Location)
		case l.Geo == nil || len(l.Photos) != 33 || len(l.Amenities) != 20 || l.Description == "":
			t.Errorf("%s: geo=%v fotos=%d amenities=%d", name, l.Geo, len(l.Photos), len(l.Amenities))
		case l.PublishedAt == nil || l.PublishedAt.UTC().Format("2006-01-02T15:04") != "2026-08-19T19:29" || l.ModifiedAt == nil:
			t.Errorf("%s: fechas %v %v", name, l.PublishedAt, l.ModifiedAt)
		case l.Status != "Activo" || l.Reserved || l.Title != "Cabello y República Árabe Siria" || l.Summary != "Departamentos · 122.18 m² · 3 amb.":
			t.Errorf("%s: estado=%q título=%q resumen=%q", name, l.Status, l.Title, l.Summary)
		}
	}
	// Fuera de la ciudad la cadena trae también el partido.
	gba, err := src.ParseDetail([]byte(`{"id":8,"location_name":"Lomas de San Isidro","location_chain":["GBA Norte","San Isidro","San Isidro","Lomas de San Isidro"]}`), detailURL)
	if loc := gba.Location; err != nil || loc.Province != "GBA Norte" || loc.City != "San Isidro" || loc.Neighborhood != "San Isidro" || loc.Zone != "Lomas de San Isidro" {
		t.Errorf("ubicación fuera de la ciudad: %+v, %v", loc, err)
	}
	for _, body := range []string{``, `{}`, `{"id":"abc"}`, `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{}}}</script></html>`, `<script id="__NEXT_DATA__">`} {
		if _, err := src.ParseDetail([]byte(body), detailURL); !errors.Is(err, ports.ErrNoData) {
			t.Errorf("%q: quería ErrNoData, dio %v", body, err)
		}
	}
}

// TestNoContactData: la fuente no lee los datos de contacto del vendedor
// que manda el sitio, y los fixtures se guardan sin ellos (ver
// scripts/scrub-fixtures-mirandabosch.py).
func TestNoContactData(t *testing.T) {
	contact := regexp.MustCompile(`"broker"|"real_estate"|"apartment_number"|@mirandabosch\.com|wa\.me/[1-9]`)
	for _, name := range []string{searchP1, searchP2, property, detailPage} {
		if m := contact.Find(testutil.Fixture(t, name)); m != nil {
			t.Errorf("%s tiene datos de contacto (%s): pasale el script antes de guardarlo", name, m)
		}
	}
	src := newSource(t)
	l, err := src.ParseDetail([]byte(`{"id":5,"address":"Calle 123, Piso 4 B","rounded_address":"Calle al 100",
		"broker":{"fullname":"Nombre Apellido","email":"alguien@example.com","phone":{"area_code":"549","number":"1100000000"}},
		"real_estate":{"name":"X","phone_number":"44440000"}}`), base+"/properties/5")
	if err != nil {
		t.Fatal(err)
	}
	if l.Location.Address != "Calle al 100" || l.Publisher.Name != mirandabosch.Name {
		t.Errorf("dirección %q, anunciante %+v", l.Location.Address, l.Publisher)
	}
	dump := []byte(l.Title + l.Description + l.Location.Address + l.Location.Raw + l.Publisher.Name + l.Publisher.ID + l.Publisher.URL)
	for k, v := range l.Features.Extra {
		dump = append(dump, k+v...)
	}
	for _, leak := range []string{"Apellido", "example.com", "1100000000", "44440000", "Piso 4"} {
		if bytes.Contains(dump, []byte(leak)) {
			t.Errorf("el aviso leído trae %q", leak)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(testutil.Fixture(f, property))
	f.Add(testutil.Fixture(f, searchP2))
	f.Add([]byte(`{"total":1,"items":[{"id":1,"latitude":-34.5,"longitude":"x","price":{"value":"1e400"},"attributes":[{"code":"antiguedad","value":-1}]}]}`))
	f.Add([]byte(`<script id="__NEXT_DATA__">{"props":{"pageProps":{"propertyData":{"id":"9","photos":[{"big":5}],"location_chain":[null,1]}}}}</script>`))
	src := newSource(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		if page, err := src.ParseListingPage(body, base+searchQuery); err == nil {
			for _, l := range page.Listings {
				if l.Validate() != nil {
					t.Fatalf("aviso inválido: %+v", l)
				}
			}
		}
		if l, err := src.ParseDetail(body, detailURL); err == nil && l.Validate() != nil {
			t.Fatalf("ficha inválida: %+v", l)
		}
	})
}
