package domain

import (
	"math"
	"testing"
	"time"
)

func TestQuantile(t *testing.T) {
	xs := []float64{4, 1, 3, 2} // ordenados: 1 2 3 4
	cases := map[float64]float64{0: 1, 0.25: 1.75, 0.5: 2.5, 0.75: 3.25, 1: 4}
	for q, want := range cases {
		if got := Quantile(xs, q); math.Abs(got-want) > 1e-9 {
			t.Errorf("Quantile(%v)=%v, want %v", q, got, want)
		}
	}
	if xs[0] != 4 {
		t.Error("Quantile no debe modificar la entrada")
	}
	if !math.IsNaN(Quantile(nil, 0.5)) {
		t.Error("vacío → NaN")
	}
}

func TestSummarizeMarket(t *testing.T) {
	jan := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	s := []MarketSample{
		{Neighborhood: "Palermo", Rooms: 2, Price: 100_000, Currency: CurrencyUSD, AreaM2: 50, FirstSeen: jan},
		{Neighborhood: "Palermo", Rooms: 2, Price: 150_000, Currency: CurrencyUSD, AreaM2: 50, FirstSeen: jan},
		{Neighborhood: "Palermo", Rooms: 3, Price: 120_000_000, Currency: CurrencyARS, AreaM2: 60, FirstSeen: jan}, // 100k USD a 1200
		{Neighborhood: "Belgrano", Rooms: 2, Price: 90_000, Currency: CurrencyUSD, AreaM2: 45, FirstSeen: jan},
		{Neighborhood: "Belgrano", Price: 0, Currency: CurrencyUSD, AreaM2: 45}, // sin precio: se ignora
		{Neighborhood: "Belgrano", Price: 10, Currency: CurrencyUSD, AreaM2: 0}, // sin superficie
	}
	// Sin tipo de cambio: el aviso en pesos se descarta.
	sum, err := SummarizeMarket(s, MarketQuery{GroupBy: []string{GroupNeighborhood}, Currency: CurrencyUSD})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Skipped != 1 || len(sum.Groups) != 2 || sum.Groups[0].Keys["barrio"] != "Palermo" || sum.Groups[0].N != 2 {
		t.Fatalf("%+v", sum)
	}
	if g := sum.Groups[0]; g.PerM2Median != 2500 || g.PriceMedian != 125_000 {
		t.Errorf("Palermo: %+v", g)
	}
	// Con tipo de cambio entra el aviso en pesos.
	sum, _ = SummarizeMarket(s, MarketQuery{GroupBy: []string{GroupNeighborhood, GroupRooms}, Currency: CurrencyUSD, FXRate: 1200})
	if sum.Skipped != 0 || len(sum.Groups) != 3 {
		t.Fatalf("%+v", sum)
	}
	// MinSamples filtra grupos chicos.
	sum, _ = SummarizeMarket(s, MarketQuery{GroupBy: []string{GroupNeighborhood}, Currency: CurrencyUSD, FXRate: 1200, MinSamples: 2})
	if len(sum.Groups) != 1 || sum.Groups[0].N != 3 {
		t.Errorf("%+v", sum)
	}
	if _, err := SummarizeMarket(s, MarketQuery{GroupBy: []string{"color"}, Currency: CurrencyUSD}); err == nil {
		t.Error("dimensión inválida")
	}
}

func TestPriceChangePct(t *testing.T) {
	if p := (PriceChange{Previous: 100, Current: 90}).Pct(); p != -10 {
		t.Errorf("%v", p)
	}
	if p := (PriceChange{Previous: 0, Current: 90}).Pct(); p != 0 {
		t.Errorf("%v", p)
	}
}
