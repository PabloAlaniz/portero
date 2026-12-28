package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Un aviso publicado a "USD 1" no encabeza el orden por precio ni mueve las
// medianas ni la serie semanal: se trata como un aviso sin precio.
func TestSymbolicPricesAreNotPrices(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	area := 50.0
	sale := func(id string, amount float64) domain.Listing {
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://x/" + id + ".html", PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:   []domain.Price{{Amount: amount, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Features: domain.Features{TotalAreaM2: &area},
			Location: domain.Location{Neighborhood: "Palermo", City: "Capital Federal"}, ScrapedAt: at,
		}
	}
	s := d.Exporter(domain.OperationSale)
	_ = s.StartRun(ctx, "venta-palermo", at)
	if err := s.Write(ctx, sale("simbolico", 1), sale("barato", 100_000), sale("caro", 200_000)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishRun(ctx, true, at); err != nil {
		t.Fatal(err)
	}
	f := domain.ListingFilter{Operation: domain.OperationSale}

	for _, sort := range []domain.ListingSort{domain.SortListingPriceAsc, domain.SortListingPriceDesc, domain.SortListingM2Asc} {
		rows, n, err := d.FindListings(ctx, f, domain.ListingPage{Limit: 10, Sort: sort})
		if err != nil || n != 3 || len(rows) != 3 {
			t.Fatalf("orden %q: %d filas de %d, %v", sort, len(rows), n, err)
		}
		last := rows[2]
		if last.ID != "zonaprop/simbolico" || last.Price != 0 || last.PricePerM2 != 0 {
			t.Errorf("orden %q: último = %s precio=%v m²=%v, quiero el simbólico al final y sin precio", sort, last.ID, last.Price, last.PricePerM2)
		}
	}

	st, err := d.FilterStats(ctx, f)
	if err != nil || len(st) != 1 {
		t.Fatalf("stats: %v, %v", st, err)
	}
	if st[0].Count != 2 || st[0].PriceP50 != 150_000 {
		t.Errorf("stats: n=%d mediana=%v, quiero 2 avisos y 150.000", st[0].Count, st[0].PriceP50)
	}

	ser, err := d.Series(ctx, f, domain.CurrencyUSD, 1, at.Add(24*time.Hour))
	if err != nil || len(ser.Points) != 1 {
		t.Fatalf("serie: %v, %v", ser, err)
	}
	if p := ser.Points[0]; p.Count != 2 || p.PriceP50 != 150_000 {
		t.Errorf("serie: n=%d mediana=%v, quiero 2 avisos y 150.000", p.Count, p.PriceP50)
	}
}
