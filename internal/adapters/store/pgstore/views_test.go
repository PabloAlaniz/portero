package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestViewsHistory(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	s := d.Exporter(domain.OperationSale)
	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC) }
	measure := func(id string, views, days int, when time.Time) {
		l := domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://x/" + id + ".html", PostingType: "PROPERTY",
			Prices:    []domain.Price{{Amount: 100_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			ScrapedAt: when,
		}
		if views >= 0 {
			l.Views, l.DaysOnline = &views, &days
		}
		if err := s.Write(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	// A: 100 vistas el 01, 160 el 08 (repetida el 08 a la tarde: 170), 300 el 15.
	measure("10000001", 100, 10, at(1, 10))
	measure("10000001", 160, 17, at(8, 10))
	measure("10000001", 170, 17, at(8, 18))
	// Un paso del crawler sin ficha no borra las vistas.
	measure("10000001", -1, 0, at(12, 10))
	measure("10000001", 300, 24, at(15, 10))
	// B: muchas vistas pero estancado. C: sin medir.
	measure("10000002", 5000, 100, at(8, 10))
	measure("10000002", 5010, 107, at(15, 10))
	measure("10000003", -1, 0, at(15, 10))

	hist, err := d.ListingViews(ctx, "zonaprop/10000001")
	if err != nil || len(hist) != 4 {
		t.Fatalf("historial=%+v %v", hist, err)
	}
	f := domain.ListingFilter{Operation: domain.OperationSale}
	rows, _, err := d.FindListings(ctx, f, domain.ListingPage{Sort: domain.SortListingViewsGain})
	if err != nil || len(rows) != 3 {
		t.Fatalf("filas=%d %v", len(rows), err)
	}
	a := rows[0]
	// La anterior es la del 08 a la tarde (170), no la de la mañana: dos
	// mediciones el mismo día no se corren entre sí.
	if a.ID != "zonaprop/10000001" || *a.Views != 300 || *a.PrevViews != 170 || *a.DaysOnline != 24 {
		t.Fatalf("A=%+v views=%v prev=%v", a, *a.Views, *a.PrevViews)
	}
	if g, days, ok := a.ViewsGain(); !ok || g != 130 || days < 6.6 || days > 6.7 {
		t.Errorf("ganancia=%d en %.2f días", g, days)
	}
	if v, ok := a.ViewsPerDay(); !ok || v != 12.5 {
		t.Errorf("vistas/día=%v", v)
	}
	if rows[2].ID != "zonaprop/10000003" || rows[2].Views != nil {
		t.Errorf("el aviso sin medir va al final: %+v", rows[2])
	}
	byTotal, _, _ := d.FindListings(ctx, f, domain.ListingPage{Sort: domain.SortListingViews})
	if byTotal[0].ID != "zonaprop/10000002" {
		t.Errorf("por total primero B, no %s", byTotal[0].ID)
	}
	top, base, err := d.TopViewed(ctx, f, 10)
	if err != nil || base != 2 || len(top) != 2 || top[0].ID != "zonaprop/10000001" {
		t.Errorf("ranking=%v base=%d %v", len(top), base, err)
	}
}
