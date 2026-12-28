package pgstore

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Cuatro vueltas semanales de una zona:
//
//	03/11 (línea de base): A 100k, B 200k, C 300k
//	10/11: A baja a 90k, aparece D 150k
//	17/11: B y C ya no están (vuelta completa → bajas)
//	24/11: A 90k, D 150k
func TestWeeklySeries(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	usd := func(id string, price float64, at time.Time) domain.Listing {
		area := 50.0
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://x/" + id + ".html", Title: id, PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:    []domain.Price{{Amount: price, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Features:  domain.Features{TotalAreaM2: &area},
			Location:  domain.Location{Neighborhood: "Retiro"},
			ScrapedAt: at,
		}
	}
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }
	vuelta := func(at time.Time, ls ...domain.Listing) {
		s := d.Exporter(domain.OperationSale)
		if err := s.StartRun(ctx, "departamentos-venta-retiro", at); err != nil {
			t.Fatal(err)
		}
		if err := s.Write(ctx, ls...); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishRun(ctx, true, at); err != nil {
			t.Fatal(err)
		}
	}
	vuelta(day(3), usd("10000001", 100_000, day(3)), usd("10000002", 200_000, day(3)), usd("10000003", 300_000, day(3)))
	vuelta(day(10), usd("10000001", 90_000, day(10)), usd("10000002", 200_000, day(10)), usd("10000003", 300_000, day(10)), usd("10000004", 150_000, day(10)))
	vuelta(day(17), usd("10000001", 90_000, day(17)), usd("10000004", 150_000, day(17)))
	vuelta(day(24), usd("10000001", 90_000, day(24)), usd("10000004", 150_000, day(24)))

	f := domain.ListingFilter{Operation: domain.OperationSale, Neighborhoods: []string{"Retiro"}}
	s, err := d.Series(ctx, f, domain.CurrencyUSD, 5, day(25))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Points) != 5 || !s.Points[1].Week.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("semanas=%d primera con datos=%v", len(s.Points), s.Points[1].Week)
	}
	type want struct {
		n                 int
		p50, m2           float64
		nw, gone, dropped int
	}
	for i, w := range []want{
		{0, 0, 0, 0, 0, 0},          // 26/10: antes de la primera vuelta
		{3, 200_000, 4000, 0, 0, 0}, // 02/11: línea de base (no cuenta como nuevos)
		{4, 175_000, 3500, 1, 0, 1}, // 09/11: D nuevo, A bajó
		{2, 120_000, 2400, 0, 2, 0}, // 16/11: B y C dados de baja
		{2, 120_000, 2400, 0, 0, 0}, // 23/11 (en curso)
	} {
		p := s.Points[i]
		if p.Count != w.n || math.Abs(p.PriceP50-w.p50) > 0.01 || math.Abs(p.M2P50-w.m2) > 0.01 ||
			p.New != w.nw || p.Delisted != w.gone || p.Drops != w.dropped {
			t.Errorf("semana %s: %+v, want %+v", p.Week.Format("02/01"), p, w)
		}
	}
	if got := len(s.WithData()); got != 4 {
		t.Errorf("semanas con datos=%d", got)
	}
	if pct, ok := s.Change(2); !ok || math.Abs(pct-(-31.428571)) > 0.001 {
		t.Errorf("cambio a 2 semanas=%v %v", pct, ok)
	}

	// El rango de precio se aplica al precio de cada semana: A (100k → 90k)
	// entra siempre; D (150k) desde que aparece; B y C nunca.
	f.Currency, f.PriceMax = domain.CurrencyUSD, 160_000
	s, err = d.Series(ctx, f, domain.CurrencyUSD, 5, day(25))
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range []int{0, 1, 2, 2, 2} {
		if s.Points[i].Count != n {
			t.Errorf("con tope de precio, semana %d: %d avisos, want %d", i, s.Points[i].Count, n)
		}
	}
	// Otra moneda: sin datos.
	if s, _ := d.Series(ctx, f, domain.CurrencyARS, 5, day(25)); len(s.WithData()) != 0 {
		t.Error("no hay avisos en ARS")
	}
}
