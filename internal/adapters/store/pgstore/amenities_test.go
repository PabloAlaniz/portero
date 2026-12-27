package pgstore

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestAmenityFilter(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	s := d.Exporter(domain.OperationSale)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	mk := func(id, desc string, amenities ...string) domain.Listing {
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://x/" + id + ".html", PostingType: "PROPERTY", Description: desc, Amenities: amenities,
			Prices:    []domain.Price{{Amount: 100_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Location:  domain.Location{Neighborhood: "Retiro"},
			ScrapedAt: at,
		}
	}
	if err := s.Write(ctx,
		mk("10000001", "Luminoso.", "Parrilla", "Patio"),           // ficha
		mk("10000002", "Con parrilla y terraza propia."),           // solo descripción
		mk("10000003", "Sin terraza.", "Parrilla", "Balcón"),       // no
		mk("10000004", "Patio y terraza, sin parrilla.", "Jardín"), // no
	); err != nil {
		t.Fatal(err)
	}
	f := domain.ListingFilter{
		Operation:    domain.OperationSale,
		AmenitiesAll: []string{"Parrilla"}, AmenitiesAny: []string{"Patio", "Terraza"},
	}
	rows, n, err := d.FindListings(ctx, f, domain.ListingPage{Limit: 10})
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	if err != nil || n != 2 || !slices.Equal(ids, []string{"zonaprop/10000001", "zonaprop/10000002"}) {
		t.Fatalf("ids=%v n=%d %v", ids, n, err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings WHERE id = 'zonaprop/10000002' AND amenity_tags_auto = '{Parrilla,Terraza}'`); n != 1 {
		t.Error("amenity_tags_auto")
	}
	fc, err := d.Facets(ctx, domain.OperationSale)
	if err != nil || len(fc.Amenities) != len(domain.AmenityTagNames()) || fc.Amenities[0] != (domain.Facet{Value: "Parrilla", Count: 3}) {
		t.Fatalf("facets=%+v %v", fc.Amenities, err)
	}

	// Las filas de una versión anterior del diccionario se re-etiquetan.
	if _, err := d.Pool().Exec(ctx, `UPDATE listings SET amenity_tags = '{}', amenity_tags_v = 0`); err != nil {
		t.Fatal(err)
	}
	if n, err := d.RetagAmenities(ctx); err != nil || n != 4 {
		t.Fatalf("re-etiquetados=%d %v", n, err)
	}
	if _, n, _ := d.FindListings(ctx, f, domain.ListingPage{Limit: 10}); n != 2 {
		t.Errorf("después de re-etiquetar: %d", n)
	}
	if n, _ := d.RetagAmenities(ctx); n != 0 {
		t.Errorf("segunda pasada: %d", n)
	}
}
