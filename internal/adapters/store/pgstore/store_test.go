package pgstore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/testutil/pgtest"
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

func withID(l domain.Listing, id string) domain.Listing {
	l.ID, l.URL = id, "https://x/"+id+".html"
	return l
}

func openTest(t *testing.T) (*DB, string) {
	t.Helper()
	dsn := pgtest.DSN(t)
	d, err := Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, dsn
}

func count(t *testing.T, d *DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.Pool().QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUpsertAndPriceHistory(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTest(t)
	s := d.Exporter(domain.OperationRent)
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	if err := s.Write(ctx, listing(1_000_000, 300_000, t0), domain.Listing{Source: "zonaprop", ID: ""}); err != nil {
		t.Fatal(err)
	}
	// mismo precio → no agrega historial
	if err := s.Write(ctx, listing(1_000_000, 300_000, t0.Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	// sube el precio, expensas iguales; sin rooms (no debe borrar el dato)
	l3 := listing(1_100_000, 300_000, t0.Add(48*time.Hour))
	l3.Features.Rooms = nil
	if err := s.Write(ctx, l3); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings`); n != 1 {
		t.Fatalf("listings=%d", n)
	}
	var price float64
	var first, last time.Time
	var scrapes, rooms int
	var title string
	if err := d.Pool().QueryRow(ctx, `SELECT price, first_seen_at, last_seen_at, scrape_count, rooms, data->>'title' FROM listings`).
		Scan(&price, &first, &last, &scrapes, &rooms, &title); err != nil {
		t.Fatal(err)
	}
	if price != 1_100_000 || !first.Equal(t0) || !last.Equal(t0.Add(48*time.Hour)) || scrapes != 3 || rooms != 2 || title != "Depto" {
		t.Errorf("price=%v first=%s last=%s scrapes=%d rooms=%d title=%q", price, first, last, scrapes, rooms, title)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM price_history WHERE kind='price'`); n != 2 {
		t.Errorf("historial de precio=%d, want 2", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM price_history WHERE kind='expenses'`); n != 1 {
		t.Errorf("historial de expensas=%d, want 1", n)
	}
	var prev, cur float64
	if err := d.Pool().QueryRow(ctx, `SELECT previous_amount, amount FROM price_changes WHERE kind='price'`).Scan(&prev, &cur); err != nil {
		t.Fatal(err)
	}
	if prev != 1_000_000 || cur != 1_100_000 {
		t.Errorf("price_changes %v→%v", prev, cur)
	}

	// Reconectar no re-aplica migraciones y los datos siguen.
	d2, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if v, _ := d2.SchemaVersion(ctx); v != KnownMigrations() {
		t.Errorf("schema=%d, want %d", v, KnownMigrations())
	}
	if n, err := d2.Migrate(ctx); n != 0 || err != nil {
		t.Errorf("migrar de nuevo aplicó %d (%v)", n, err)
	}
	if n := count(t, d2, `SELECT COUNT(*) FROM price_history`); n != 3 {
		t.Errorf("historial tras reconectar=%d", n)
	}
}

// Igual que en sqlitestore: la corrida parcial no marca bajas, la completa
// sí, y un aviso que reaparece limpia su baja.
func TestRunsDetectDelistings(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	s := d.Exporter(domain.OperationRent)
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	a, b := withID(listing(1_000_000, 0, t0), "10000001"), withID(listing(2_000_000, 0, t0), "10000002")
	area := 50.0
	a.Features.TotalAreaM2, b.Features.TotalAreaM2 = &area, &area
	run := func(day int, complete bool, ls ...domain.Listing) int {
		at := t0.Add(time.Duration(day) * 24 * time.Hour)
		if err := s.StartRun(ctx, "departamentos-alquiler-palermo", at); err != nil {
			t.Fatal(err)
		}
		for i := range ls {
			ls[i].ScrapedAt = at
		}
		if err := s.Write(ctx, ls...); err != nil {
			t.Fatal(err)
		}
		sum, err := s.FinishRun(ctx, complete, at)
		if err != nil {
			t.Fatal(err)
		}
		if sum.Seen != len(ls) || sum.Baseline != (day == 0) {
			t.Errorf("día %d: %+v", day, sum)
		}
		return sum.Delisted
	}
	if n := run(0, true, a, b); n != 0 {
		t.Errorf("primera corrida: bajas=%d", n)
	}
	if n := run(1, false, a); n != 0 {
		t.Errorf("corrida parcial no marca bajas: %d", n)
	}
	a2 := a
	a2.Prices = []domain.Price{{Amount: 900_000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}}
	if n := run(2, true, a2); n != 1 {
		t.Errorf("bajas=%d, want 1", n)
	}
	id, started, ok, err := s.LastRun(ctx)
	if err != nil || !ok || !started.Equal(t0.Add(48*time.Hour)) {
		t.Fatalf("última corrida=%d %v %v %v", id, started, ok, err)
	}
	ch, err := s.ChangesInRun(ctx, id, started)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.New) != 0 || len(ch.Delisted) != 1 || ch.Delisted[0].ID != "10000002" || len(ch.PriceChanges) != 1 {
		t.Fatalf("cambios=%+v", ch)
	}
	if pc := ch.PriceChanges[0]; pc.ID != "10000001" || pc.Previous != 1_000_000 || pc.Current != 900_000 || pc.Pct() != -10 {
		t.Errorf("cambio=%+v", pc)
	}
	ms, err := s.MarketSamples(ctx, domain.OperationRent)
	if err != nil || len(ms) != 1 || ms[0].AreaM2 != 50 {
		t.Errorf("muestras=%+v err=%v", ms, err)
	}
	byTime, err := s.ChangesSince(ctx, t0.Add(48*time.Hour))
	if err != nil || len(byTime.New) != 0 || len(byTime.Delisted) != 1 || len(byTime.PriceChanges) != 1 {
		t.Errorf("por tiempo=%+v err=%v", byTime, err)
	}
	run(3, true, a2, b)
	if n := count(t, d, `SELECT COUNT(*) FROM listings WHERE delisted_at IS NOT NULL`); n != 0 {
		t.Errorf("la baja debería limpiarse al reaparecer: %d", n)
	}
}

func TestRunsAreScopedBySearch(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i, key := range []string{"palermo", "belgrano"} {
		s := d.Exporter(domain.OperationRent)
		at := t0.Add(time.Duration(i) * time.Hour)
		if err := s.StartRun(ctx, key, at); err != nil {
			t.Fatal(err)
		}
		_ = s.Write(ctx, withID(listing(1, 0, at), []string{"10000001", "20000001"}[i]))
		sum, err := s.FinishRun(ctx, true, at)
		if err != nil || sum.Delisted != 0 || !sum.Baseline {
			t.Errorf("%s: otra búsqueda no genera bajas: %+v %v", key, sum, err)
		}
	}
}

// Dos sesiones (workers) escriben en paralelo los mismos avisos: sin
// deadlocks ni historial duplicado.
func TestConcurrentSessions(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	var ls []domain.Listing
	for i := range 30 {
		ls = append(ls, withID(listing(float64(1000+i), 0, t0), fmt.Sprintf("%08d", 30_000_000+i)))
	}
	errs := make(chan error, 2)
	for w := range 2 {
		go func() {
			batch := append([]domain.Listing(nil), ls...)
			if w == 1 {
				for i, j := 0, len(batch)-1; i < j; i, j = i+1, j-1 {
					batch[i], batch[j] = batch[j], batch[i]
				}
			}
			errs <- d.Exporter(domain.OperationRent).Write(ctx, batch...)
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, d, `SELECT COUNT(*) FROM price_history`); n != len(ls) {
		t.Errorf("historial=%d, want %d", n, len(ls))
	}
}

func TestConnectErrors(t *testing.T) {
	if _, err := Open(context.Background(), "", ""); err == nil {
		t.Error("sin DSN debería fallar")
	}
	_, err := Open(context.Background(), "postgres://u:secreto@[::1", "")
	if err == nil {
		t.Fatal("DSN inválido debería fallar")
	}
	if got := err.Error(); strings.Contains(got, "secreto") {
		t.Errorf("el error no debe mostrar la clave: %s", got)
	}
}
