package sqlitestore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func listing(price, exp float64, at time.Time) domain.Listing {
	rooms := 2
	return domain.Listing{
		Source: "zonaprop",
		ID:     "48845214", Title: "Depto", URL: "https://x/48845214.html",
		Prices:    []domain.Price{{Amount: price, Currency: domain.CurrencyARS, Operation: domain.OperationRent}},
		Expenses:  &domain.Price{Amount: exp, Currency: domain.CurrencyARS},
		Features:  domain.Features{Rooms: &rooms},
		Location:  domain.Location{Neighborhood: "Palermo", City: "Capital Federal"},
		Geo:       &domain.GeoPoint{Lat: -34.57, Lon: -58.43},
		ScrapedAt: at,
	}
}

func count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUpsertAndPriceHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "portero.db")
	s, err := Open(ctx, path, domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	// 1ª corrida
	if err := s.Write(ctx, listing(1_000_000, 300_000, t0), domain.Listing{Source: "zonaprop", ID: ""}); err != nil {
		t.Fatal(err)
	}
	// 2ª corrida: mismo precio → no agrega historial
	if err := s.Write(ctx, listing(1_000_000, 300_000, t0.Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	// 3ª corrida: sube el precio, expensas iguales; sin rooms (no debe borrar el dato)
	l3 := listing(1_100_000, 300_000, t0.Add(48*time.Hour))
	l3.Features.Rooms = nil
	if err := s.Write(ctx, l3); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM listings`); n != 1 {
		t.Fatalf("listings=%d", n)
	}
	var price float64
	var first, last string
	var scrapes, rooms int
	if err := s.DB().QueryRow(`SELECT price, first_seen_at, last_seen_at, scrape_count, rooms FROM listings`).
		Scan(&price, &first, &last, &scrapes, &rooms); err != nil {
		t.Fatal(err)
	}
	if price != 1_100_000 || first != "2026-10-01T12:00:00Z" || last != "2026-10-03T12:00:00Z" || scrapes != 3 || rooms != 2 {
		t.Errorf("price=%v first=%s last=%s scrapes=%d rooms=%d", price, first, last, scrapes, rooms)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM price_history WHERE kind='price'`); n != 2 {
		t.Errorf("historial de precio=%d, want 2", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM price_history WHERE kind='expenses'`); n != 1 {
		t.Errorf("historial de expensas=%d, want 1", n)
	}
	var prev, cur float64
	if err := s.DB().QueryRow(`SELECT previous_amount, amount FROM price_changes WHERE kind='price'`).Scan(&prev, &cur); err != nil {
		t.Fatal(err)
	}
	if prev != 1_000_000 || cur != 1_100_000 {
		t.Errorf("price_changes %v→%v", prev, cur)
	}
	_ = s.Close()

	// reabrir: las migraciones no se re-aplican y los datos siguen
	s2, err := Open(ctx, path, domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if v, _ := s2.SchemaVersion(ctx); v != len(migrations) {
		t.Errorf("schema=%d", v)
	}
	if n := count(t, s2, `SELECT COUNT(*) FROM schema_migrations`); n != len(migrations) {
		t.Errorf("migraciones aplicadas=%d", n)
	}
	if n := count(t, s2, `SELECT COUNT(*) FROM price_history`); n != 3 {
		t.Errorf("historial tras reabrir=%d", n)
	}
}

func TestOpenNeedsFile(t *testing.T) {
	if _, err := Open(context.Background(), "-", ""); err == nil {
		t.Error("stdout no es válido para sqlite")
	}
}
