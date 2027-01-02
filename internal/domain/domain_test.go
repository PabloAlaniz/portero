package domain

import (
	"errors"
	"testing"
	"time"
)

func TestParseCurrency(t *testing.T) {
	cases := map[string]Currency{
		"$": CurrencyARS, "ARS": CurrencyARS, "1": CurrencyUnknown, "USD": CurrencyUSD,
		"U$S": CurrencyUSD, "2": CurrencyUnknown, "dolar": CurrencyUSD, "€": CurrencyUnknown,
	}
	for in, want := range cases {
		if got := ParseCurrency(in); got != want {
			t.Errorf("ParseCurrency(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestPriceRangeSplit(t *testing.T) {
	r := PriceRange{Min: 1, Max: 999_999_999, Currency: CurrencyARS}
	lo, hi, ok := r.Split()
	if !ok {
		t.Fatal("debería partir")
	}
	if lo.Min != 1 || hi.Max != r.Max || lo.Max+1 != hi.Min {
		t.Fatalf("rangos no contiguos: %+v %+v", lo, hi)
	}
	if lo.Max != 31622 { // media geométrica
		t.Errorf("mid=%d, want 31622", lo.Max)
	}
	if lo.Currency != CurrencyARS || hi.Currency != CurrencyARS {
		t.Error("se perdió la moneda")
	}
	// rango de un solo valor: no se parte
	if _, _, ok := (PriceRange{Min: 5, Max: 5}).Split(); ok {
		t.Error("rango unitario no debería partirse")
	}
	// rango de dos valores
	lo, hi, ok = PriceRange{Min: 5, Max: 6}.Split()
	if !ok || lo.Max != 5 || hi.Min != 6 {
		t.Errorf("split 5-6: %+v %+v %v", lo, hi, ok)
	}
	// partir repetidamente siempre termina y cubre todo el rango
	var walk func(PriceRange, int) int64
	walk = func(r PriceRange, depth int) int64 {
		if depth == 0 {
			return r.Max - r.Min + 1
		}
		lo, hi, ok := r.Split()
		if !ok {
			return r.Max - r.Min + 1
		}
		return walk(lo, depth-1) + walk(hi, depth-1)
	}
	if got := walk(PriceRange{Min: 100, Max: 5000}, 8); got != 4901 {
		t.Errorf("cobertura=%d, want 4901", got)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Villa Urquiza": "villa-urquiza", " Núñez ": "nunez", "Capital Federal": "capital-federal",
		"palermo": "palermo", "San Isidro / GBA": "san-isidro-gba",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestSearchQueryValidate(t *testing.T) {
	ok := SearchQuery{Operation: OperationRent, PropertyType: "departamentos", Location: "palermo"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []SearchQuery{
		{PropertyType: "departamentos"},
		{Operation: OperationSale, Location: "Villa Urquiza"},
		{Operation: OperationSale, Price: &PriceRange{Min: 10, Max: 5}},
		{Native: "no valido.html"},
		{Operation: OperationSale, Source: "F1"},
	}
	for _, q := range bad {
		if err := q.Validate(); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("%+v: esperaba ErrInvalidQuery, got %v", q, err)
		}
	}
	if r := ok.EffectivePriceRange(""); r.Currency != CurrencyARS {
		t.Errorf("alquiler debería partir en pesos: %+v", r)
	}
	if r := (SearchQuery{Operation: OperationSale}).EffectivePriceRange(""); r.Currency != CurrencyUSD {
		t.Errorf("venta debería partir en dólares: %+v", r)
	}
	if (SearchQuery{Native: "x-venta"}).Splittable() {
		t.Error("un slug crudo no es particionable")
	}
}

func TestParseOperationAndSort(t *testing.T) {
	if ParseOperation("Alquiler") != OperationRent || ParseOperation("venta") != OperationSale ||
		ParseOperation("Alquiler temporal") != OperationTempRent {
		t.Error("ParseOperation")
	}
	if s, err := ParseSortOrder("relevantes"); err != nil || s != SortRelevance {
		t.Error("relevantes")
	}
	if _, err := ParseSortOrder("cualquiera"); err == nil {
		t.Error("orden inválido debería fallar")
	}
}

func fp(v float64) *float64 { return &v }
func ip(v int) *int         { return &v }

func TestPricePerM2AndMainPrice(t *testing.T) {
	l := Listing{Source: "zonaprop", ID: "1", Prices: []Price{
		{Amount: 120000, Currency: CurrencyUSD, Operation: OperationSale},
		{Amount: 900000, Currency: CurrencyARS, Operation: OperationRent},
	}, Features: Features{CoveredAreaM2: fp(40)}}
	p, ok := l.MainPrice(OperationRent)
	if !ok || p.Currency != CurrencyARS {
		t.Fatalf("MainPrice alquiler: %+v", p)
	}
	v, cur, ok := l.PricePerM2(OperationSale)
	if !ok || cur != CurrencyUSD || v != 3000 {
		t.Errorf("PricePerM2 = %v %v %v", v, cur, ok)
	}
	l.Features.TotalAreaM2 = fp(60) // el total tiene prioridad
	if v, _, _ := l.PricePerM2(OperationSale); v != 2000 {
		t.Errorf("con total: %v", v)
	}
	if _, _, ok := (Listing{Source: "zonaprop", ID: "2", Prices: []Price{{Amount: 0}}}).PricePerM2(""); ok {
		t.Error("sin precio no hay $/m²")
	}
}

func TestMergeDetail(t *testing.T) {
	base := Listing{
		Source: "zonaprop",
		ID:     "1", Title: "listado", Photos: []string{"a"}, Features: Features{Rooms: ip(2)},
		Location: Location{Neighborhood: "Palermo"}, PropertyType: "Departamentos",
	}
	views := 10
	d := Listing{
		Source: "zonaprop",
		ID:     "1", Description: "larga", Photos: []string{"a", "b", "c"}, PropertyType: "Apartamento",
		Features: Features{CoveredAreaM2: fp(40), Extra: map[string]string{"Orientación": "E"}},
		Geo:      &GeoPoint{Lat: -34.5, Lon: -58.4}, Views: &views, Amenities: []string{"Balcón"},
	}
	m := base.MergeDetail(d)
	if m.Title != "listado" || m.Description != "larga" || len(m.Photos) != 3 || *m.Features.Rooms != 2 ||
		*m.Features.CoveredAreaM2 != 40 || m.Geo == nil || *m.Views != 10 || !m.DetailLoaded ||
		m.Location.Neighborhood != "Palermo" || m.Features.Extra["Orientación"] != "E" || m.PropertyType != "Departamentos" {
		t.Errorf("merge inesperado: %+v", m)
	}
}

func TestListingURLHelpers(t *testing.T) {
	if TotalPagesFor(3392, 30) != 114 || TotalPagesFor(0, 30) != 0 || TotalPagesFor(30, 30) != 1 || TotalPagesFor(5, 0) != 0 {
		t.Error("TotalPagesFor")
	}
	if (GeoPoint{}).Valid() || !(GeoPoint{Lat: -34.6, Lon: -58.4}).Valid() {
		t.Error("GeoPoint.Valid")
	}
}

func TestCrawlStateMarkSeen(t *testing.T) {
	st := NewCrawlState(SearchQuery{Operation: OperationRent})
	if !st.MarkSeen("1") || st.MarkSeen("1") || len(st.Frontier) != 1 || st.Frontier[0].NextPage != 1 {
		t.Error("MarkSeen/NewCrawlState")
	}
}

func TestFillDaysOnline(t *testing.T) {
	pub := time.Date(2024, 8, 9, 13, 43, 0, 0, time.UTC)
	l := Listing{Source: "zonaprop", PublishedAt: &pub, ScrapedAt: time.Date(2026, 11, 6, 18, 0, 0, 0, time.UTC)}
	l.FillDaysOnline()
	if l.DaysOnline == nil || *l.DaysOnline != 819 {
		t.Fatalf("días = %v", l.DaysOnline)
	}
	// Si la ficha los dice, mandan.
	l.DaysOnline = ip(12)
	l.FillDaysOnline()
	if *l.DaysOnline != 12 {
		t.Errorf("pisó los días de la ficha: %d", *l.DaysOnline)
	}
	// Sin fecha de publicación no se inventa.
	l = Listing{Source: "zonaprop", ScrapedAt: time.Now()}
	l.FillDaysOnline()
	if l.DaysOnline != nil {
		t.Error("sin fecha de publicación no hay días")
	}
}
