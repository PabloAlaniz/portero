package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var (
	_ ports.ComparisonRepo = (*DB)(nil)
	_ ports.ListingWriter  = (*DB)(nil)
)

// distExpr es la distancia en metros (haversine) entre la fila y el punto
// (lat, lon) de los argumentos.
func distExpr(lat, lon string) string {
	return `(2 * 6371000 * asin(least(1, sqrt(
		power(sin(radians(lat - ` + lat + `) / 2), 2) +
		cos(radians(` + lat + `)) * cos(radians(lat)) * power(sin(radians(lon - ` + lon + `) / 2), 2)))))`
}

// Nearby implementa ports.ComparisonRepo: prefiltro por rectángulo (usa el
// índice de lat/lon), distancia exacta y el resto de los criterios con el
// mismo filtro que la exploración.
func (d *DB) Nearby(ctx context.Context, t domain.CompareTarget, c domain.CompareCriteria, limit int) ([]domain.Comparable, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if !t.Geo.Valid() {
		return nil, domain.ErrNoGeo
	}
	if limit <= 0 || limit > domain.CompareMaxMembers {
		limit = domain.CompareMaxMembers
	}
	a := &sqlArgs{}
	where := filterWhere(c.Filter(t), a)
	lat, lon := a.add(t.Geo.Lat), a.add(t.Geo.Lon)
	b := domain.BBox(t.Geo, float64(c.RadiusM))
	q := `SELECT ` + rowCols + `, l.dist FROM (
			SELECT *, ` + distExpr(lat, lon) + ` AS dist FROM listings
			WHERE lat BETWEEN ` + a.add(b.MinLat) + ` AND ` + a.add(b.MaxLat) + `
			  AND lon BETWEEN ` + a.add(b.MinLon) + ` AND ` + a.add(b.MaxLon) + `
		) l ` + firstPriceJoin + `
		WHERE ` + where + ` AND l.dist <= ` + a.add(float64(c.RadiusM)) + ` AND l.id <> ` + a.add(t.Row.ID) + `
		ORDER BY l.dist, l.id LIMIT ` + a.add(limit)
	return d.comparables(ctx, q, a.args...)
}

func (d *DB) comparables(ctx context.Context, q string, args ...any) ([]domain.Comparable, error) {
	rows, err := d.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Comparable
	for rows.Next() {
		var c domain.Comparable
		var dist *float64
		if c.Row, err = scanRow(rows, &dist); err != nil {
			return nil, err
		}
		if dist != nil {
			c.DistanceM = *dist
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const comparisonCols = `c.id, c.user_id, c.target_id, COALESCE(l.title, ''), c.criteria, c.created_at,
	c.refresh_every_seconds, c.next_refresh_at, c.last_refreshed_at, c.enabled,
	(SELECT COUNT(*) FROM comparison_members m WHERE m.comparison_id = c.id), COALESCE(c.share_token, '')`

const comparisonFrom = ` FROM comparisons c LEFT JOIN listings l ON l.id = c.target_id `

func scanComparison(row pgx.Row) (domain.Comparison, error) {
	var c domain.Comparison
	var crit []byte
	var every int64
	err := row.Scan(&c.ID, &c.UserID, &c.TargetID, &c.TargetTitle, &crit, &c.CreatedAt,
		&every, &c.NextRefreshAt, &c.LastRefreshedAt, &c.Enabled, &c.Members, &c.ShareToken)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(crit, &c.Criteria); err != nil {
		return c, fmt.Errorf("comparación %d: %w", c.ID, err)
	}
	c.RefreshEvery = time.Duration(every) * time.Second
	c.CreatedAt, c.NextRefreshAt = c.CreatedAt.UTC(), c.NextRefreshAt.UTC()
	c.LastRefreshedAt = utcPtr(c.LastRefreshedAt)
	return c, nil
}

func (d *DB) comparisonList(ctx context.Context, q string, args ...any) ([]domain.Comparison, error) {
	rows, err := d.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Comparison
	for rows.Next() {
		c, err := scanComparison(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateComparison implementa ports.ComparisonRepo.
func (d *DB) CreateComparison(ctx context.Context, c domain.Comparison) (int64, error) {
	crit, err := json.Marshal(c.Criteria)
	if err != nil {
		return 0, err
	}
	every := c.RefreshEvery
	if every <= 0 {
		every = domain.DefaultCompareRefresh
	}
	var id int64
	err = d.pool.QueryRow(ctx, `INSERT INTO comparisons(user_id, target_id, criteria, created_at, refresh_every_seconds, next_refresh_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		c.UserID, c.TargetID, crit, c.CreatedAt.UTC(), int64(every/time.Second), c.CreatedAt.Add(every).UTC()).Scan(&id)
	return id, err
}

// Comparison implementa ports.ComparisonRepo.
func (d *DB) Comparison(ctx context.Context, userID, id int64) (domain.Comparison, bool, error) {
	c, err := scanComparison(d.pool.QueryRow(ctx, `SELECT `+comparisonCols+comparisonFrom+
		`WHERE c.id = $1 AND ($2::bigint = 0 OR c.user_id = $2::bigint)`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// SetShareToken implementa ports.ComparisonRepo.
func (d *DB) SetShareToken(ctx context.Context, userID, id int64, token *string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE comparisons SET share_token = $3 WHERE id = $1 AND user_id = $2`, id, userID, token)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: la comparación", ports.ErrNotFound)
	}
	return nil
}

// ComparisonByToken implementa ports.ComparisonRepo.
func (d *DB) ComparisonByToken(ctx context.Context, token string) (domain.Comparison, bool, error) {
	if token == "" {
		return domain.Comparison{}, false, nil
	}
	c, err := scanComparison(d.pool.QueryRow(ctx, `SELECT `+comparisonCols+comparisonFrom+`WHERE c.share_token = $1`, token))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// UserComparisons implementa ports.ComparisonRepo.
func (d *DB) UserComparisons(ctx context.Context, userID int64) ([]domain.Comparison, error) {
	return d.comparisonList(ctx, `SELECT `+comparisonCols+comparisonFrom+`WHERE c.user_id = $1 ORDER BY c.id DESC`, userID)
}

// DeleteComparison implementa ports.ComparisonRepo.
func (d *DB) DeleteComparison(ctx context.Context, userID, id int64) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM comparisons WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: la comparación", ports.ErrNotFound)
	}
	return nil
}

// AddMembers implementa ports.ComparisonRepo.
func (d *DB) AddMembers(ctx context.Context, id int64, listingIDs []string, at time.Time) (int, error) {
	if len(listingIDs) == 0 {
		return 0, nil
	}
	tag, err := d.pool.Exec(ctx, `INSERT INTO comparison_members(comparison_id, listing_id, added_at)
		SELECT $1, x, $3 FROM unnest($2::text[]) AS x ON CONFLICT DO NOTHING`, id, listingIDs, at.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// MemberRows implementa ports.ComparisonRepo.
func (d *DB) MemberRows(ctx context.Context, id int64, from domain.GeoPoint) ([]domain.Comparable, error) {
	return d.comparables(ctx, `SELECT `+rowCols+`, l.dist FROM (
			SELECT x.*, CASE WHEN x.lat IS NULL OR x.lon IS NULL THEN NULL ELSE `+distExpr("$2", "$3")+` END AS dist
			FROM listings x JOIN comparison_members m ON m.listing_id = x.id WHERE m.comparison_id = $1
		) l `+firstPriceJoin+` ORDER BY l.dist NULLS LAST, l.id`, id, from.Lat, from.Lon)
}

// DueComparisons implementa ports.ComparisonRepo.
func (d *DB) DueComparisons(ctx context.Context, now time.Time) ([]domain.Comparison, error) {
	return d.comparisonList(ctx, `SELECT `+comparisonCols+comparisonFrom+
		`WHERE c.enabled AND c.next_refresh_at <= $1 ORDER BY c.next_refresh_at LIMIT 100`, now.UTC())
}

// MarkRefreshed implementa ports.ComparisonRepo.
func (d *DB) MarkRefreshed(ctx context.Context, id int64, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE comparisons SET last_refreshed_at = $2::timestamptz,
		next_refresh_at = $2::timestamptz + make_interval(secs => refresh_every_seconds) WHERE id = $1`, id, at.UTC())
	return err
}

// PriceChangesOf implementa ports.ComparisonRepo.
func (d *DB) PriceChangesOf(ctx context.Context, ids []string, since time.Time) (map[string][]domain.PriceChange, error) {
	out := map[string][]domain.PriceChange{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT `+chgCols+` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		WHERE c.listing_id = ANY($1) AND c.kind = 'price' AND c.observed_at >= $2
		ORDER BY c.listing_id, c.observed_at`, ids, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c domain.PriceChange
		var cur string
		if err := rows.Scan(&c.ID, &c.URL, &c.Title, &c.PropertyType, &c.Neighborhood,
			&c.Kind, &cur, &c.Previous, &c.Current, &c.At); err != nil {
			return nil, err
		}
		c.Currency, c.Price, c.At = domain.Currency(cur), c.Current, c.At.UTC()
		out[c.ID] = append(out[c.ID], c)
	}
	return out, rows.Err()
}

// ViewsOf implementa ports.ComparisonRepo.
func (d *DB) ViewsOf(ctx context.Context, ids []string, since time.Time) (map[string][]domain.ViewPoint, error) {
	out := map[string][]domain.ViewPoint{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT listing_id, views, days_online, observed_at FROM listing_views
		WHERE listing_id = ANY($1) AND observed_at >= $2 ORDER BY listing_id, observed_at`, ids, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p domain.ViewPoint
		if err := rows.Scan(&id, &p.Views, &p.DaysOnline, &p.At); err != nil {
			return nil, err
		}
		p.At = p.At.UTC()
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// SaveListing implementa ports.ListingWriter: la ficha leída a pedido se
// combina con lo guardado (datos del listado que la ficha no trae, como la
// búsqueda de origen) y se escribe fuera de toda corrida, así que no cuenta
// para altas ni bajas de ninguna unidad.
func (d *DB) SaveListing(ctx context.Context, l domain.Listing) error {
	stored, row, _, ok, err := d.ListingDetail(ctx, l.Ref().String())
	if err != nil {
		return err
	}
	op := domain.OperationUnknown
	if ok {
		merged := stored.MergeDetail(l)
		// Las vistas guardadas son de otra medición: solo se registran las
		// de esta ficha (si no, se repetiría la vieja con fecha nueva).
		merged.Views, merged.DaysOnline = l.Views, l.DaysOnline
		merged.ScrapedAt = l.ScrapedAt
		l = merged
		for _, p := range stored.Prices {
			if p.Currency == row.Currency && p.Amount == row.Price {
				op = p.Operation
			}
		}
	}
	if op == domain.OperationUnknown {
		if p, found := l.MainPrice(domain.OperationUnknown); found {
			op = p.Operation
		}
	}
	return d.Exporter(op).Write(ctx, l)
}
