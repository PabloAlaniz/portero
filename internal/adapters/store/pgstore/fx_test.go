package pgstore

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestPriceSortComparesCurrencies(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	mk := func(id string, amount float64, cur domain.Currency, area float64) domain.Listing {
		l := withID(listing(amount, 0, at), id)
		l.Prices[0].Currency = cur
		l.Features.TotalAreaM2 = &area
		return l
	}
	if err := d.Exporter(domain.OperationRent).Write(ctx,
		mk("1", 600_000, domain.CurrencyARS, 100), // 6.000 por m²
		mk("2", 4_400, domain.CurrencyUSD, 100),
		mk("3", 500, domain.CurrencyUSD, 20), // con 1.450: 725.000; con 1.000: 500.000
		mk("4", 900_000, domain.CurrencyARS, 30),
		mk("5", 1, domain.CurrencyUSD, 30), // simbólico: siempre al final
	); err != nil {
		t.Fatal(err)
	}
	check := func(s domain.ListingSort, want ...string) {
		t.Helper()
		rows, _, err := d.FindListings(ctx, domain.ListingFilter{Operation: domain.OperationRent}, domain.ListingPage{Sort: s})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.ID[len("zonaprop/"):])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", s, got, want)
		}
	}
	if _, ok, err := d.ExchangeRate(ctx); ok || err != nil {
		t.Fatalf("base vacía: %v %v", ok, err)
	}
	// Sin cotización guardada: la de referencia.
	check(domain.SortListingPriceAsc, "1", "3", "4", "2", "5")
	check(domain.SortListingPriceDesc, "2", "4", "3", "1", "5")

	day := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	for _, r := range []domain.ExchangeRate{
		{ARSPerUSD: 1000, Day: day, Source: "BCRA", FetchedAt: at},
		{ARSPerUSD: 9000, Day: day.AddDate(0, 0, -1), Source: "BCRA", FetchedAt: at},
		{ARSPerUSD: 1100, Day: day, Source: "BCRA", FetchedAt: at.Add(time.Hour)}, // mismo día: reemplaza
	} {
		if err := d.SaveExchangeRate(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	r, ok, err := d.ExchangeRate(ctx)
	if err != nil || !ok || r.ARSPerUSD != 1100 || !r.Day.Equal(day) || !r.FetchedAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("%+v %v %v", r, ok, err)
	}
	check(domain.SortListingPriceAsc, "3", "1", "4", "2", "5")
	check(domain.SortListingM2Asc, "1", "3", "4", "2", "5")
	check(domain.SortListingM2Desc, "2", "4", "3", "1", "5")
}
