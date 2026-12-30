package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// detailState lee de la fila lo que quedó de la ficha.
func detailState(t *testing.T, d *DB, id string) (detailAt *time.Time, description string, views *int) {
	t.Helper()
	err := d.Pool().QueryRow(context.Background(),
		`SELECT detail_at, COALESCE(data->>'description', ''), views FROM listings WHERE id = $1`, id).
		Scan(&detailAt, &description, &views)
	if err != nil {
		t.Fatal(err)
	}
	return detailAt, description, views
}

func TestCardKeepsStoredDetail(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	s := d.Exporter(domain.OperationRent)
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return t0.Add(72 * time.Hour) }

	// Solo listado: sin fecha de ficha.
	if err := s.Write(ctx, listing(1_000_000, 300_000, t0)); err != nil {
		t.Fatal(err)
	}
	if at, _, _ := detailState(t, d, "zonaprop/48845214"); at != nil {
		t.Fatalf("una tarjeta no tiene fecha de ficha: %v", at)
	}

	// Ficha: queda su fecha, la descripción y las vistas.
	views := 150
	full := listing(1_000_000, 300_000, t0.Add(time.Hour))
	full.Description, full.Amenities, full.Views, full.DetailLoaded = "Luminoso, con balcón", []string{"Pileta"}, &views, true
	if err := s.Write(ctx, full); err != nil {
		t.Fatal(err)
	}
	at, desc, v := detailState(t, d, "zonaprop/48845214")
	if at == nil || !at.Equal(t0.Add(time.Hour)) || desc == "" || v == nil || *v != 150 {
		t.Fatalf("ficha mal guardada: at=%v desc=%q views=%v", at, desc, v)
	}

	// Otra vez en un listado, con precio nuevo: conserva la ficha y su
	// fecha, toma el precio y no repite la medición de vistas.
	if err := s.Write(ctx, listing(1_100_000, 300_000, t0.Add(48*time.Hour))); err != nil {
		t.Fatal(err)
	}
	at, desc, _ = detailState(t, d, "zonaprop/48845214")
	if at == nil || !at.Equal(t0.Add(time.Hour)) {
		t.Errorf("la tarjeta movió la fecha de la ficha: %v", at)
	}
	if desc != "Luminoso, con balcón" {
		t.Errorf("la tarjeta borró la descripción de la ficha: %q", desc)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings WHERE data->'amenities' ? 'Pileta' AND (data->>'detail_loaded')::boolean`); n != 1 {
		t.Error("la tarjeta borró las amenities o la marca de ficha")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings WHERE price = 1100000 AND (data->'prices'->0->>'amount')::float = 1100000`); n != 1 {
		t.Error("la tarjeta no actualizó el precio")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listing_views`); n != 1 {
		t.Errorf("mediciones de vistas=%d, se esperaba 1", n)
	}

	// Una ficha con fecha futura (reloj de quien la leyó) se acota a ahora.
	future := full
	future.ScrapedAt = t0.Add(30 * 24 * time.Hour)
	if err := s.Write(ctx, future); err != nil {
		t.Fatal(err)
	}
	if at, _, _ := detailState(t, d, "zonaprop/48845214"); at == nil || !at.Equal(d.now()) {
		t.Errorf("fecha de ficha sin acotar: %v", at)
	}
}

func TestDetailAtBackfill(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	s := d.Exporter(domain.OperationRent)
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return t0.Add(240 * time.Hour) }
	views := 10
	withViews := withID(listing(1, 1, t0), "1")
	withViews.Views, withViews.DetailLoaded = &views, true
	noViews := withID(listing(1, 1, t0.Add(time.Hour)), "2")
	noViews.DetailLoaded = true
	card := withID(listing(1, 1, t0), "3")
	if err := s.Write(ctx, withViews, noViews, card); err != nil {
		t.Fatal(err)
	}
	// Como una base anterior: sin la columna, y un aviso marcado con ficha
	// cuyo contenido ya se había pisado con una tarjeta.
	if _, err := d.Pool().Exec(ctx, `ALTER TABLE listings DROP COLUMN detail_at;
		INSERT INTO listings (id, source, source_id, data, first_seen_at, last_seen_at, detail_loaded)
			SELECT 'zonaprop/4', source, '4', data || '{"id":"4","detail_loaded":false}', first_seen_at, last_seen_at, true
			FROM listings WHERE id = 'zonaprop/3';
		DROP TABLE fx_rates; -- la crea la 0004, que se vuelve a aplicar
		DELETE FROM schema_migrations WHERE version >= 3`); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Migrate(ctx); err != nil || n != KnownMigrations()-2 {
		t.Fatalf("migración: n=%d err=%v", n, err)
	}
	want := map[string]*time.Time{"1": &t0, "2": ptr(t0.Add(time.Hour)), "3": nil, "4": nil}
	for id, w := range want {
		at, _, _ := detailState(t, d, "zonaprop/"+id)
		if (at == nil) != (w == nil) || (at != nil && !at.Equal(*w)) {
			t.Errorf("aviso %s: detail_at=%v, se esperaba %v", id, at, w)
		}
	}
}

func ptr[T any](v T) *T { return &v }
