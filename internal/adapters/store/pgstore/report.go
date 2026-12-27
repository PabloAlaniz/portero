package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
)

// LastRun devuelve la última corrida registrada; ok=false si no hay.
func (s *Store) LastRun(ctx context.Context) (id int64, started time.Time, ok bool, err error) {
	err = s.db.pool.QueryRow(ctx, `SELECT id, started_at FROM runs ORDER BY id DESC LIMIT 1`).Scan(&id, &started)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	return id, started.UTC(), err == nil, err
}

const (
	refCols = `l.id, l.url, l.title, l.property_type, l.neighborhood, COALESCE(l.price, 0), COALESCE(l.currency, '')`
	chgCols = `l.id, l.url, l.title, l.property_type, l.neighborhood, c.kind, c.currency, c.previous_amount, c.amount, c.observed_at`

	newSinceSQL      = `SELECT ` + refCols + `, l.first_seen_at FROM listings l WHERE l.first_seen_at >= $1 ORDER BY l.first_seen_at, l.id`
	delistedSinceSQL = `SELECT ` + refCols + `, l.delisted_at FROM listings l WHERE l.delisted_at >= $1 ORDER BY l.delisted_at, l.id`
	pricesSinceSQL   = `SELECT ` + chgCols + ` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		WHERE c.observed_at >= $1 ORDER BY c.observed_at, l.id`

	newInRunSQL      = `SELECT ` + refCols + `, l.first_seen_at FROM listings l WHERE l.first_run_id = $1 ORDER BY l.id`
	delistedInRunSQL = `SELECT ` + refCols + `, l.delisted_at FROM listings l WHERE l.delisted_run_id = $1 ORDER BY l.id`
	pricesInRunSQL   = `SELECT ` + chgCols + ` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		WHERE c.run_id = $1 ORDER BY l.id`
)

// ChangesSince devuelve avisos nuevos, bajas y cambios de precio desde since.
func (s *Store) ChangesSince(ctx context.Context, since time.Time) (domain.Changes, error) {
	return s.db.changes(ctx, domain.Changes{Since: since.UTC()}, newSinceSQL, delistedSinceSQL, pricesSinceSQL, since.UTC())
}

// ChangesInRun implementa ports.ChangeReader: avisos que aparecieron por
// primera vez en la corrida, bajas que marcó y cambios de precio que observó.
func (s *Store) ChangesInRun(ctx context.Context, runID int64, started time.Time) (domain.Changes, error) {
	return s.db.changes(ctx, domain.Changes{Since: started.UTC(), RunID: runID}, newInRunSQL, delistedInRunSQL, pricesInRunSQL, runID)
}

func (d *DB) changes(ctx context.Context, out domain.Changes, newQ, delQ, priceQ string, arg any) (domain.Changes, error) {
	var err error
	if out.New, err = d.refs(ctx, newQ, arg); err != nil {
		return out, err
	}
	if out.Delisted, err = d.refs(ctx, delQ, arg); err != nil {
		return out, err
	}
	rows, err := d.pool.Query(ctx, priceQ, arg)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c domain.PriceChange
		var cur string
		if err := rows.Scan(&c.ID, &c.URL, &c.Title, &c.PropertyType, &c.Neighborhood,
			&c.Kind, &cur, &c.Previous, &c.Current, &c.At); err != nil {
			return out, err
		}
		c.Currency, c.Price, c.At = domain.Currency(cur), c.Current, c.At.UTC()
		c.SetKey(c.ID)
		out.PriceChanges = append(out.PriceChanges, c)
	}
	return out, rows.Err()
}

func (d *DB) refs(ctx context.Context, query string, args ...any) ([]domain.ListingSummary, error) {
	rows, err := d.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ListingSummary
	for rows.Next() {
		var r domain.ListingSummary
		var cur string
		var at *time.Time
		if err := rows.Scan(&r.ID, &r.URL, &r.Title, &r.PropertyType, &r.Neighborhood, &r.Price, &cur, &at); err != nil {
			return nil, err
		}
		r.SetKey(r.ID)
		r.Currency = domain.Currency(cur)
		if at != nil {
			r.At = at.UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarketSamples devuelve los avisos activos (no dados de baja) con precio y
// superficie, opcionalmente de una sola operación.
func (s *Store) MarketSamples(ctx context.Context, op domain.Operation) ([]domain.MarketSample, error) {
	rows, err := s.db.pool.Query(ctx, `SELECT neighborhood, property_type, COALESCE(rooms, 0), operation,
			price, currency, COALESCE(total_area_m2, covered_area_m2), first_seen_at
		FROM listings
		WHERE delisted_at IS NULL AND price > 0 AND COALESCE(total_area_m2, covered_area_m2) > 0
		  AND ($1 = '' OR operation = $1)`, string(op))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.MarketSample
	for rows.Next() {
		var m domain.MarketSample
		var opStr, cur string
		if err := rows.Scan(&m.Neighborhood, &m.PropertyType, &m.Rooms, &opStr, &m.Price, &cur, &m.AreaM2, &m.FirstSeen); err != nil {
			return nil, err
		}
		m.Operation, m.Currency, m.FirstSeen = domain.Operation(opStr), domain.Currency(cur), m.FirstSeen.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}
