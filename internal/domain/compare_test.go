package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestDistanceM(t *testing.T) {
	obelisco := GeoPoint{Lat: -34.603722, Lon: -58.381592}
	congreso := GeoPoint{Lat: -34.609722, Lon: -58.392222}
	// Obelisco → Congreso: ~1,17 km.
	if d := DistanceM(obelisco, congreso); math.Abs(d-1170) > 30 {
		t.Errorf("distancia = %.0f m, want ~1170", d)
	}
	if d := DistanceM(obelisco, obelisco); d != 0 {
		t.Errorf("mismo punto = %v", d)
	}
}

func TestBBoxContainsCircle(t *testing.T) {
	p := GeoPoint{Lat: -34.6, Lon: -58.4}
	b := BBox(p, 2000)
	// Los cuatro puntos cardinales a 2 km quedan dentro (justo en el borde).
	for _, q := range []GeoPoint{
		{Lat: b.MaxLat, Lon: p.Lon},
		{Lat: b.MinLat, Lon: p.Lon},
		{Lat: p.Lat, Lon: b.MaxLon},
		{Lat: p.Lat, Lon: b.MinLon},
	} {
		if d := DistanceM(p, q); math.Abs(d-2000) > 5 {
			t.Errorf("borde a %.1f m, want 2000", d)
		}
	}
}

func TestCompareCriteria(t *testing.T) {
	c := DefaultCompareCriteria()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []CompareCriteria{
		{RadiusM: 100}, {RadiusM: 20_000}, {RadiusM: 1000, RoomsDelta: 9}, {RadiusM: 1000, AreaTolPct: -1},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidCompare) {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
	if got := c.Summary(); got != "2,0 km · mismo tipo · ±1 amb. · ±30 % m²" {
		t.Errorf("Summary = %q", got)
	}
	tg := CompareTarget{Operation: OperationSale, Row: ListingRow{PropertyType: "Departamentos", Rooms: 1, AreaM2: 100}}
	f := c.Filter(tg)
	if f.Operation != OperationSale || len(f.PropertyTypes) != 1 || f.Rooms.Min != 1 || f.Rooms.Max != 2 ||
		f.AreaMin != 70 || f.AreaMax != 130 {
		t.Errorf("Filter = %+v (rooms %+v)", f, f.Rooms)
	}
	// Sin dato en el aviso, no se filtra por ese atributo.
	f = CompareCriteria{RadiusM: 1000, RoomsDelta: 1, AreaTolPct: 0.3, AnyType: true}.Filter(CompareTarget{Operation: OperationRent})
	if f.Rooms != nil || f.AreaMin != 0 || f.PropertyTypes != nil {
		t.Errorf("Filter sin datos = %+v", f)
	}
}

func TestNewCompareTarget(t *testing.T) {
	l := Listing{Source: "zonaprop", ID: "1", Prices: []Price{
		{Amount: 500_000, Currency: CurrencyARS, Operation: OperationRent},
		{Amount: 90_000, Currency: CurrencyUSD, Operation: OperationSale},
	}}
	if _, err := NewCompareTarget(l, ListingRow{}); !errors.Is(err, ErrNoGeo) {
		t.Fatalf("sin geo: %v", err)
	}
	l.Geo = &GeoPoint{Lat: -34.6, Lon: -58.4}
	tg, err := NewCompareTarget(l, ListingRow{Price: 90_000, Currency: CurrencyUSD})
	if err != nil || tg.Operation != OperationSale {
		t.Fatalf("target = %+v, %v", tg, err)
	}
}

func TestSummarizeComparison(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	gone := now.Add(-48 * time.Hour)
	row := func(id string, price, area float64, cur Currency, views, days int) ListingRow {
		r := ListingRow{ID: id, Price: price, Currency: cur, AreaM2: area, Expenses: area * 1000, ExpensesCur: CurrencyARS}
		if area > 0 {
			r.PricePerM2 = price / area
		}
		if views >= 0 {
			r.Views, r.DaysOnline = ip(views), ip(days)
		}
		return r
	}
	chg := func(at time.Time, prev, cur float64) PriceChange {
		return PriceChange{ListingSummary: ListingSummary{Currency: CurrencyUSD, At: at}, Kind: "price", Previous: prev, Current: cur}
	}
	group := []Comparable{
		{Row: row("a", 100_000, 50, CurrencyUSD, 100, 10)}, // 2000/m², 10 vistas/día
		{Row: row("b", 125_000, 50, CurrencyUSD, 200, 10), // 2500/m², 20/día; bajó 10 % hace 10 días
			Changes: []PriceChange{chg(now.Add(-10*24*time.Hour), 138_888, 125_000)}},
		{Row: row("c", 150_000, 50, CurrencyUSD, 300, 10)}, // 3000/m², 30/día
		{Row: row("d", 175_000, 50, CurrencyUSD, -1, 0), // 3500/m², sin vistas; subió hace 60 días
			Changes: []PriceChange{chg(now.Add(-60*24*time.Hour), 170_000, 175_000)}},
		{Row: row("e", 90_000_000, 50, CurrencyARS, -1, 0)}, // otra moneda
		{Row: row("f", 120_000, 0, CurrencyUSD, -1, 0)},     // sin superficie
	}
	baja := row("g", 1, 50, CurrencyUSD, -1, 0)
	baja.DelistedAt = &gone
	group = append(group, Comparable{Row: baja})

	tg := CompareTarget{Operation: OperationSale, Row: row("t", 200_000, 50, CurrencyUSD, 50, 10)} // 4000/m², 5/día
	s := SummarizeComparison(tg, group, nil, now)

	if s.Count != 5 || s.OtherCurrency != 1 || s.NoArea != 1 || s.Delisted != 1 || s.Measured != 3 {
		t.Fatalf("conteos = %+v", s)
	}
	m, _ := s.Metric(MetricPricePerM2)
	if m.N != 4 || m.P50 != 2750 || m.Rank != 100 || !m.HasTarget {
		t.Errorf("precio/m² = %+v", m)
	}
	v, _ := s.Metric(MetricViewsPerDay)
	if v.N != 3 || v.P50 != 20 || v.Rank != 0 {
		t.Errorf("vistas/día = %+v", v)
	}
	if c := s.Changes[0]; c.Days != 30 || c.Drops != 1 || c.Rises != 0 || math.Abs(c.DropP50+10) > 0.01 {
		t.Errorf("cambios 30 d = %+v", c)
	}
	if c := s.Changes[1]; c.Drops != 1 || c.Rises != 1 {
		t.Errorf("cambios 90 d = %+v", c)
	}
	all := strings.Join(s.Insights, "\n")
	for _, want := range []string{"percentil 100", "25 % más caro", "Menos vistas que la mediana", "1 bajó el precio", "otra moneda", "se dio de baja"} {
		if !strings.Contains(all, want) {
			t.Errorf("faltan conclusiones con %q en:\n%s", want, all)
		}
	}
}

func TestInsightsEmptyGroup(t *testing.T) {
	s := SummarizeComparison(CompareTarget{Row: ListingRow{Price: 1, Currency: CurrencyUSD}}, nil, nil, time.Now())
	if len(s.Insights) != 1 || !strings.Contains(s.Insights[0], "No hay competidores") {
		t.Errorf("Insights = %v", s.Insights)
	}
}

func TestFormatDistance(t *testing.T) {
	for m, want := range map[float64]string{847: "850 m", 1949: "1,9 km", 2000: "2,0 km"} {
		if got := FormatDistance(m); got != want {
			t.Errorf("FormatDistance(%v) = %q, want %q", m, got, want)
		}
	}
}

func TestPriceAt(t *testing.T) {
	d := func(day int) time.Time { return time.Date(2026, 10, day, 0, 0, 0, 0, time.UTC) }
	r := ListingRow{Price: 90, Currency: CurrencyUSD, FirstSeenAt: d(1)}
	chg := []PriceChange{
		{ListingSummary: ListingSummary{Currency: CurrencyUSD, At: d(10)}, Kind: "price", Previous: 100, Current: 95},
		{ListingSummary: ListingSummary{Currency: CurrencyUSD, At: d(20)}, Kind: "price", Previous: 95, Current: 90},
	}
	for day, want := range map[int]float64{5: 100, 15: 95, 25: 90} {
		if got, ok := PriceAt(r, chg, d(day)); !ok || got != want {
			t.Errorf("día %d = %v %v, want %v", day, got, ok, want)
		}
	}
	if _, ok := PriceAt(r, chg, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("antes de estar en la base")
	}
	gone := d(22)
	r.DelistedAt = &gone
	if _, ok := PriceAt(r, chg, d(25)); ok {
		t.Error("después de la baja")
	}
}
