package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// LastRun devuelve la última corrida registrada; ok=false si no hay.
func (s *Store) LastRun(ctx context.Context) (id int64, started time.Time, ok bool, err error) {
	var ts string
	err = s.db.QueryRowContext(ctx, `SELECT id, started_at FROM runs ORDER BY id DESC LIMIT 1`).Scan(&id, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, err
	}
	started, err = time.Parse(time.RFC3339, ts)
	return id, started, err == nil, err
}

const (
	refCols = `l.id, l.url, l.title, l.property_type, l.neighborhood, COALESCE(l.price, 0), COALESCE(l.currency, '')`
	chgCols = `l.id, l.url, l.title, l.property_type, l.neighborhood, c.kind, c.currency, c.previous_amount, c.amount, c.observed_at`

	newSinceSQL      = `SELECT ` + refCols + `, l.first_seen_at FROM listings l WHERE l.first_seen_at >= ? ORDER BY l.first_seen_at, l.id`
	delistedSinceSQL = `SELECT ` + refCols + `, l.delisted_at FROM listings l WHERE l.delisted_at >= ? ORDER BY l.delisted_at, l.id`
	pricesSinceSQL   = `SELECT ` + chgCols + ` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		WHERE c.observed_at >= ? ORDER BY c.observed_at, l.id`

	newInRunSQL      = `SELECT ` + refCols + `, l.first_seen_at FROM listings l WHERE l.first_run_id = ? ORDER BY l.id`
	delistedInRunSQL = `SELECT ` + refCols + `, l.delisted_at FROM listings l WHERE l.delisted_run_id = ? ORDER BY l.id`
	pricesInRunSQL   = `SELECT ` + chgCols + ` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		JOIN price_history h ON h.listing_id = c.listing_id AND h.kind = c.kind AND h.operation = c.operation
		 AND h.currency = c.currency AND h.amount = c.amount AND h.observed_at = c.observed_at
		WHERE h.run_id = ? ORDER BY l.id`
)

// ChangesSince devuelve avisos nuevos, bajas y cambios de precio desde since.
func (s *Store) ChangesSince(ctx context.Context, since time.Time) (domain.Changes, error) {
	ts := since.UTC().Format(time.RFC3339)
	return s.changes(ctx, domain.Changes{Since: since.UTC()}, newSinceSQL, delistedSinceSQL, pricesSinceSQL, ts)
}

// ChangesInRun devuelve lo que detectó una corrida: avisos que aparecieron
// por primera vez, bajas que marcó y cambios de precio que observó.
func (s *Store) ChangesInRun(ctx context.Context, runID int64, started time.Time) (domain.Changes, error) {
	return s.changes(ctx, domain.Changes{Since: started.UTC(), RunID: runID}, newInRunSQL, delistedInRunSQL, pricesInRunSQL, runID)
}

func (s *Store) changes(ctx context.Context, out domain.Changes, newQ, delQ, priceQ string, arg any) (domain.Changes, error) {
	var err error
	if out.New, err = s.refs(ctx, newQ, arg); err != nil {
		return out, err
	}
	if out.Delisted, err = s.refs(ctx, delQ, arg); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, priceQ, arg)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c domain.PriceChange
		var cur, at string
		if err := rows.Scan(&c.ID, &c.URL, &c.Title, &c.PropertyType, &c.Neighborhood,
			&c.Kind, &cur, &c.Previous, &c.Current, &at); err != nil {
			return out, err
		}
		c.Currency, c.Price = domain.Currency(cur), c.Current
		c.At, _ = time.Parse(time.RFC3339, at)
		c.SetKey(c.ID)
		out.PriceChanges = append(out.PriceChanges, c)
	}
	return out, rows.Err()
}

func (s *Store) refs(ctx context.Context, query string, args ...any) ([]domain.ListingSummary, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ListingSummary
	for rows.Next() {
		var r domain.ListingSummary
		var cur string
		var at sql.NullString
		if err := rows.Scan(&r.ID, &r.URL, &r.Title, &r.PropertyType, &r.Neighborhood, &r.Price, &cur, &at); err != nil {
			return nil, err
		}
		r.SetKey(r.ID)
		r.Currency = domain.Currency(cur)
		r.At, _ = time.Parse(time.RFC3339, at.String)
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarketSamples devuelve los avisos activos (no dados de baja) con precio y
// superficie, opcionalmente de una sola operación.
func (s *Store) MarketSamples(ctx context.Context, op domain.Operation) ([]domain.MarketSample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT neighborhood, property_type, COALESCE(rooms, 0), operation,
			price, currency, COALESCE(total_area_m2, covered_area_m2), first_seen_at
		FROM listings
		WHERE delisted_at IS NULL AND price > 0 AND COALESCE(total_area_m2, covered_area_m2) > 0
		  AND (? = '' OR operation = ?)`, string(op), string(op))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.MarketSample
	for rows.Next() {
		var m domain.MarketSample
		var opStr, cur, first string
		if err := rows.Scan(&m.Neighborhood, &m.PropertyType, &m.Rooms, &opStr, &m.Price, &cur, &m.AreaM2, &first); err != nil {
			return nil, err
		}
		m.Operation, m.Currency = domain.Operation(opStr), domain.Currency(cur)
		m.FirstSeen, _ = time.Parse(time.RFC3339, first)
		out = append(out, m)
	}
	return out, rows.Err()
}
