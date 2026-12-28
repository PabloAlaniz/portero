package pgstore

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.CountRecorder = (*DB)(nil)

// RecordCount implementa ports.CountRecorder.
func (d *DB) RecordCount(ctx context.Context, unitKey string, c domain.MarketCount) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO market_counts(unit_key, source, operation, property_type, location, total, observed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, unitKey, string(c.Source), string(c.Operation), c.PropertyType, c.Location, c.Total, c.At.UTC())
	return err
}

// CountSeries implementa ports.ListingQuery: un punto por día (el último
// conteo del día) y por operación.
func (d *DB) CountSeries(ctx context.Context, src domain.SourceID, location, propertyType string, since time.Time) (map[domain.Operation][]domain.CountPoint, error) {
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT ON (operation, date_trunc('day', observed_at, 'UTC'))
			operation, observed_at, total
		FROM market_counts
		WHERE ($4 = '' OR source = $4) AND location = $1 AND property_type = $2 AND observed_at >= $3
		ORDER BY operation, date_trunc('day', observed_at, 'UTC'), observed_at DESC`, location, propertyType, since.UTC(), string(src))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[domain.Operation][]domain.CountPoint{}
	for rows.Next() {
		var op string
		var p domain.CountPoint
		if err := rows.Scan(&op, &p.At, &p.Total); err != nil {
			return nil, err
		}
		p.At = p.At.UTC()
		out[domain.Operation(op)] = append(out[domain.Operation(op)], p)
	}
	return out, rows.Err()
}

// LatestCounts implementa ports.ListingQuery.
func (d *DB) LatestCounts(ctx context.Context, src domain.SourceID, location string, now time.Time) ([]domain.CountSummary, error) {
	rows, err := d.pool.Query(ctx, `WITH last AS (
			SELECT DISTINCT ON (operation, property_type) operation, property_type, total, observed_at
			FROM market_counts WHERE ($3 = '' OR source = $3) AND location = $1
			ORDER BY operation, property_type, observed_at DESC
		)
		SELECT l.operation, l.property_type, l.total, l.observed_at,
			COALESCE((SELECT c.total FROM market_counts c WHERE ($3 = '' OR c.source = $3) AND c.location = $1 AND c.operation = l.operation
				AND c.property_type = l.property_type AND c.observed_at <= $2::timestamptz - interval '7 days'
				ORDER BY c.observed_at DESC LIMIT 1), 0),
			COALESCE((SELECT c.total FROM market_counts c WHERE ($3 = '' OR c.source = $3) AND c.location = $1 AND c.operation = l.operation
				AND c.property_type = l.property_type AND c.observed_at <= $2::timestamptz - interval '30 days'
				ORDER BY c.observed_at DESC LIMIT 1), 0)
		FROM last l ORDER BY l.property_type, l.operation`, location, now.UTC(), string(src))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.CountSummary
	for rows.Next() {
		var c domain.CountSummary
		var op string
		if err := rows.Scan(&op, &c.PropertyType, &c.Total, &c.At, &c.Total7d, &c.Total30d); err != nil {
			return nil, err
		}
		c.Operation, c.At = domain.Operation(op), c.At.UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// CoveredNeighborhoods implementa ports.ListingQuery: ubicaciones distintas
// de las unidades de crawl de la operación con al menos una vuelta completa.
func (d *DB) CoveredNeighborhoods(ctx context.Context, op domain.Operation) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT query->>'location') FROM coverage_units
		WHERE mode = 'crawl' AND last_complete_at IS NOT NULL AND query->>'operation' = $1`, string(op)).Scan(&n)
	return n, err
}
