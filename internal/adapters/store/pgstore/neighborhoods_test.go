package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestNeighborhoods(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	mk := func(id, city, barrio, posting string) domain.Listing {
		return domain.Listing{
			Source: "zonaprop", ID: id, URL: "https://x/" + id + ".html", PropertyType: "Departamentos", PostingType: posting,
			Prices:   []domain.Price{{Amount: 100_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Location: domain.Location{Neighborhood: barrio, City: city}, ScrapedAt: at,
		}
	}
	s := d.Exporter(domain.OperationSale)
	if err := s.Write(ctx,
		mk("1", "Capital Federal", "Centro", "PROPERTY"),
		mk("2", "Capital Federal", "Centro", "PROPERTY"),
		mk("3", "Pilar", "Centro", "PROPERTY"),
		mk("4", "Pilar", "Centro", domain.PostingDevelopment), // emprendimiento: no cuenta
		mk("5", "", "Sin ciudad", "PROPERTY"),                 // sin ciudad: no hay página
	); err != nil {
		t.Fatal(err)
	}
	got, err := d.Neighborhoods(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].City != "Capital Federal" || got[0].Active != 2 || got[1].City != "Pilar" || got[1].Active != 1 {
		t.Fatalf("got %+v", got)
	}

	// El filtro por ciudad separa los dos "Centro".
	f := domain.ListingFilter{Operation: domain.OperationSale, Neighborhoods: []string{"Centro"}, Cities: []string{"Pilar"}}
	_, n, err := d.FindListings(ctx, f, domain.ListingPage{Limit: 10})
	if err != nil || n != 1 {
		t.Fatalf("filtro por ciudad: %d, %v", n, err)
	}
}
