package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// La migración 0002 renombra lo que una base anterior guardó con el id de
// fuente "f1". Se siembra una base ya migrada con datos viejos y se vuelve a
// correr su SQL.
func TestMigrationRenamesOldSourceID(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	old := listing(1_000_000, 300_000, t0)
	old.Source = "f1"
	s := d.Exporter("")
	if err := s.StartRun(ctx, "k", t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishRun(ctx, true, t0); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO sitemap_postings(listing_id, url, first_seen_at, last_seen_at) VALUES ('f1/7', 'https://x/7.html', now(), now())`,
		`INSERT INTO sitemap_runs(source, at, files, entries, new) VALUES ('f1', now(), 1, 1, 1)`,
		`INSERT INTO listing_views(listing_id, observed_at, views) VALUES ('f1/48845214', now(), 10)`,
		`INSERT INTO coverage_units(key, query, every_seconds, next_run_at, created_at, updated_at)
			VALUES ('k', '{"source": "f1", "location": "retiro"}', 3600, now(), now(), now())`,
	} {
		if _, err := d.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	sql, err := migrationsFS.ReadFile("migrations/0002_source_zonaprop.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Dos veces: tiene que poder repetirse sin romper nada.
	for range 2 {
		if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}

	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM listings WHERE id='zonaprop/48845214' AND source='zonaprop' AND data->>'source'='zonaprop'`: 1,
		`SELECT COUNT(*) FROM price_history WHERE listing_id='zonaprop/48845214'`:                                         2,
		`SELECT COUNT(*) FROM run_listings WHERE listing_id='zonaprop/48845214'`:                                          1,
		`SELECT COUNT(*) FROM listing_views WHERE listing_id='zonaprop/48845214'`:                                         1,
		`SELECT COUNT(*) FROM sitemap_postings WHERE listing_id='zonaprop/7'`:                                             1,
		`SELECT COUNT(*) FROM sitemap_runs WHERE source='zonaprop'`:                                                       1,
		`SELECT COUNT(*) FROM coverage_units WHERE query->>'source'='zonaprop'`:                                           1,
		`SELECT (SELECT COUNT(*) FROM listings WHERE source='f1') + (SELECT COUNT(*) FROM price_history WHERE listing_id LIKE 'f1/%')
			+ (SELECT COUNT(*) FROM sitemap_postings WHERE listing_id LIKE 'f1/%')`: 0,
		// Las claves foráneas vuelven a ser inmediatas.
		`SELECT COUNT(*) FROM pg_constraint WHERE contype='f' AND confrelid='listings'::regclass AND condeferrable`: 0,
	} {
		if n := count(t, d, q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}
	// Se puede seguir escribiendo el aviso con el id nuevo.
	if err := d.Exporter("").Write(ctx, func() domain.Listing { l := listing(900_000, 300_000, t0.Add(time.Hour)); return l }()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings`); n != 1 {
		t.Errorf("listings=%d", n)
	}
}
