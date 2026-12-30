package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.ListingQuery = (*DB)(nil)

// areaExpr es la superficie para precio/m²: cubierta o, si falta, total.
const areaExpr = `COALESCE(l.covered_area_m2, l.total_area_m2)`

// realPrice arma la expresión SQL del precio publicado sin los simbólicos
// (domain.Price.IsSymbolic): NULL cuando el monto es de relleno. Así un
// "USD 1" se trata igual que un aviso sin precio: no encabeza el orden por
// precio ni entra en medianas.
func realPrice(amount, currency string) string {
	return fmt.Sprintf("(CASE WHEN %s > (CASE %s WHEN 'ARS' THEN %v ELSE %v END) THEN %s END)",
		amount, currency, domain.SymbolicPriceMax(domain.CurrencyARS), domain.SymbolicPriceMax(domain.CurrencyUSD), amount)
}

// priceExpr es el precio actual del aviso, sin simbólicos.
var priceExpr = realPrice("l.price", "l.currency")

// initialRunsSQL devuelve las corridas que forman la carga inicial de cada
// búsqueda: sus avisos ya estaban publicados, no son "nuevos". Es la primera
// corrida de la búsqueda y, si llegó como aporte en varias partes, también
// las demás partes de esa misma corrida (mismo aportante y mismo inicio).
const initialRunsSQL = `SELECT r.id FROM runs r
	LEFT JOIN contributions c ON c.id = r.contribution_id
	JOIN (
		SELECT DISTINCT ON (r0.search_key) r0.search_key, r0.id, c0.contributor_id, c0.started_at
		FROM runs r0 LEFT JOIN contributions c0 ON c0.id = r0.contribution_id
		ORDER BY r0.search_key, r0.id
	) f ON f.search_key = r.search_key
	WHERE r.id = f.id
	   OR (c.started_at IS NOT NULL AND c.contributor_id = f.contributor_id AND c.started_at = f.started_at)`

// sqlArgs junta argumentos posicionales ($1, $2, …).
type sqlArgs struct{ args []any }

func (a *sqlArgs) add(v any) string {
	a.args = append(a.args, v)
	return fmt.Sprintf("$%d", len(a.args))
}

// filterWhere traduce el filtro a condiciones sobre listings l.
func filterWhere(f domain.ListingFilter, a *sqlArgs) string {
	c := []string{"l.operation = " + a.add(string(f.Operation))}
	if !f.IncludeDevelopments {
		c = append(c, "l.posting_type <> '"+domain.PostingDevelopment+"'")
	}
	if !f.IncludeDelisted {
		c = append(c, "l.delisted_at IS NULL")
	}
	if len(f.PropertyTypes) > 0 {
		c = append(c, "l.property_type = ANY("+a.add(f.PropertyTypes)+")")
	}
	if len(f.Neighborhoods) > 0 {
		c = append(c, "l.neighborhood = ANY("+a.add(f.Neighborhoods)+")")
	}
	if len(f.Cities) > 0 {
		c = append(c, "l.city = ANY("+a.add(f.Cities)+")")
	}
	rng := func(col string, r *domain.RoomsRange) {
		if r == nil {
			return
		}
		c = append(c, col+" >= "+a.add(r.Min))
		if r.Max > 0 {
			c = append(c, col+" <= "+a.add(r.Max))
		}
	}
	rng("l.rooms", f.Rooms)
	rng("l.bedrooms", f.Bedrooms)
	if f.PriceMin > 0 || f.PriceMax > 0 {
		c = append(c, priceRange(f, a))
	}
	if f.AreaMin > 0 {
		c = append(c, areaExpr+" >= "+a.add(f.AreaMin))
	}
	if f.AreaMax > 0 {
		c = append(c, areaExpr+" <= "+a.add(f.AreaMax))
	}
	if len(f.AmenitiesAll) > 0 {
		c = append(c, "l.amenity_tags @> "+a.add(f.AmenitiesAll)+"::text[]")
	}
	if len(f.AmenitiesAny) > 0 {
		c = append(c, "l.amenity_tags && "+a.add(f.AmenitiesAny)+"::text[]")
	}
	return strings.Join(c, " AND ")
}

// priceRange es la condición del rango de precio: los avisos en la moneda del
// filtro por su precio publicado, y los de la otra convertidos al oficial (sin
// los simbólicos: un "USD 1" no es un aviso de mil pesos).
func priceRange(f domain.ListingFilter, a *sqlArgs) string {
	converted := "(" + priceExpr + " * " + usdRateExpr + ")" // a pesos
	if f.Currency == domain.CurrencyUSD {
		converted = "(" + priceExpr + " / " + usdRateExpr + ")"
	}
	cur := a.add(string(f.Currency))
	same, other := "l.currency = "+cur, "l.currency <> "+cur
	if f.PriceMin > 0 {
		v := a.add(f.PriceMin)
		same, other = same+" AND l.price >= "+v, other+" AND "+converted+" >= "+v
	}
	if f.PriceMax > 0 {
		v := a.add(f.PriceMax)
		same, other = same+" AND l.price <= "+v, other+" AND "+converted+" <= "+v
	}
	return "((" + same + ") OR (" + other + "))"
}

// firstPriceJoin trae el primer precio observado en la moneda actual.
const firstPriceJoin = `LEFT JOIN LATERAL (SELECT h.amount FROM price_history h
	WHERE h.listing_id = l.id AND h.kind = 'price' AND h.operation = l.operation AND h.currency = l.currency
	ORDER BY h.id LIMIT 1) fp ON TRUE`

var rowCols = `l.id, l.url, l.title, l.property_type, l.neighborhood, l.address,
	COALESCE(` + priceExpr + `, 0), COALESCE(l.currency, ''), COALESCE(l.expenses, 0), COALESCE(l.expenses_currency, ''),
	COALESCE(` + areaExpr + `, 0), COALESCE(l.rooms, 0), COALESCE(l.bedrooms, 0), COALESCE(l.bathrooms, 0),
	COALESCE(l.data->'photos'->>0, ''), l.first_seen_at, l.last_seen_at, l.delisted_at, COALESCE(` + realPrice("fp.amount", "l.currency") + `, 0),
	l.views, l.views_at, l.prev_views, l.prev_views_at, l.days_online, l.detail_at`

// scanRow escanea las columnas de rowCols y, al final, las extra.
func scanRow(row pgx.Row, extra ...any) (domain.ListingRow, error) {
	var r domain.ListingRow
	var cur, expCur string
	dst := []any{
		&r.ID, &r.URL, &r.Title, &r.PropertyType, &r.Neighborhood, &r.Address,
		&r.Price, &cur, &r.Expenses, &expCur, &r.AreaM2, &r.Rooms, &r.Bedrooms, &r.Bathrooms,
		&r.Photo, &r.FirstSeenAt, &r.LastSeenAt, &r.DelistedAt, &r.FirstPrice,
		&r.Views, &r.ViewsAt, &r.PrevViews, &r.PrevViewsAt, &r.DaysOnline, &r.DetailAt,
	}
	if err := row.Scan(append(dst, extra...)...); err != nil {
		return r, err
	}
	r.Currency, r.ExpensesCur = domain.Currency(cur), domain.Currency(expCur)
	r.FirstSeenAt, r.LastSeenAt = r.FirstSeenAt.UTC(), r.LastSeenAt.UTC()
	if r.Price > 0 && r.AreaM2 > 0 {
		r.PricePerM2 = r.Price / r.AreaM2
	}
	return r, nil
}

// Expresiones de vistas (NULL si falta la medición).
const (
	viewsPerDayExpr = `(l.views::float / GREATEST(l.days_online, 1))`
	viewsGainExpr   = `((l.views - l.prev_views)::float /
		GREATEST(EXTRACT(EPOCH FROM l.views_at - l.prev_views_at) / 86400, 1))`
)

// orderBy arma el orden. Precio y precio/m² se comparan en pesos (dólares al
// oficial): si no, USD 4.400 quedaría antes que ARS 600.000.
func orderBy(s domain.ListingSort) string {
	switch s {
	case domain.SortListingPriceDesc:
		return priceARSExpr + " DESC NULLS LAST, l.id"
	case domain.SortListingM2Asc:
		return priceARSExpr + " / NULLIF(" + areaExpr + ", 0) ASC NULLS LAST, l.id"
	case domain.SortListingM2Desc:
		return priceARSExpr + " / NULLIF(" + areaExpr + ", 0) DESC NULLS LAST, l.id"
	case domain.SortListingNewest:
		return "l.first_seen_at DESC, l.id"
	case domain.SortListingPriceDrops:
		return priceExpr + " / NULLIF(fp.amount, 0) ASC NULLS LAST, l.id"
	case domain.SortListingViews:
		return "l.views DESC NULLS LAST, l.id"
	case domain.SortListingViewsPerDay:
		return viewsPerDayExpr + " DESC NULLS LAST, l.id"
	case domain.SortListingViewsGain:
		return viewsGainExpr + " DESC NULLS LAST, l.id"
	}
	return priceARSExpr + " ASC NULLS LAST, l.id"
}

// FindListings implementa ports.ListingQuery.
func (d *DB) FindListings(ctx context.Context, f domain.ListingFilter, p domain.ListingPage) ([]domain.ListingRow, int, error) {
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 50
	}
	a := &sqlArgs{}
	where := filterWhere(f, a)
	var total int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM listings l WHERE `+where, a.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + rowCols + ` FROM listings l ` + firstPriceJoin + ` WHERE ` + where +
		` ORDER BY ` + orderBy(p.Sort) + ` LIMIT ` + a.add(p.Limit) + ` OFFSET ` + a.add(max(p.Offset, 0))
	rows, err := d.pool.Query(ctx, q, a.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.ListingRow
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// maxChanges limita cada lista de cambios (la UI muestra los más recientes).
const maxChanges = 300

// FilterChanges implementa ports.ListingQuery.
func (d *DB) FilterChanges(ctx context.Context, f domain.ListingFilter, since time.Time) (domain.Changes, error) {
	out := domain.Changes{Since: since.UTC()}
	var err error

	// Nuevos: aparecieron desde since, sin contar la primera vuelta de cada
	// unidad (en la línea de base todo es "nuevo").
	a := &sqlArgs{}
	where := filterWhere(f, a)
	s := a.add(since.UTC())
	out.New, err = d.refs(ctx, `SELECT `+refCols+`, l.first_seen_at FROM listings l WHERE `+where+
		` AND l.first_seen_at >= `+s+` AND l.first_run_id IS NOT NULL
		  AND l.first_run_id NOT IN (`+initialRunsSQL+`)
		ORDER BY l.first_seen_at DESC, l.id LIMIT `+strconv.Itoa(maxChanges), a.args...)
	if err != nil {
		return out, err
	}

	fd := f
	fd.IncludeDelisted = true
	a = &sqlArgs{}
	where = filterWhere(fd, a)
	s = a.add(since.UTC())
	out.Delisted, err = d.refs(ctx, `SELECT `+refCols+`, l.delisted_at FROM listings l WHERE `+where+
		` AND l.delisted_at >= `+s+` ORDER BY l.delisted_at DESC, l.id LIMIT `+strconv.Itoa(maxChanges), a.args...)
	if err != nil {
		return out, err
	}

	a = &sqlArgs{}
	where = filterWhere(f, a)
	s = a.add(since.UTC())
	rows, err := d.pool.Query(ctx, `SELECT `+chgCols+` FROM price_changes c JOIN listings l ON l.id = c.listing_id
		WHERE `+where+` AND c.kind = 'price' AND c.observed_at >= `+s+`
		ORDER BY c.observed_at DESC, l.id LIMIT `+strconv.Itoa(maxChanges), a.args...)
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
		out.PriceChanges = append(out.PriceChanges, c)
	}
	return out, rows.Err()
}

// ListingDetail implementa ports.ListingQuery.
func (d *DB) ListingDetail(ctx context.Context, id string) (domain.Listing, domain.ListingRow, []domain.PricePoint, bool, error) {
	var l domain.Listing
	var data []byte
	row, err := scanRow(d.pool.QueryRow(ctx, `SELECT `+rowCols+`, l.data FROM listings l `+firstPriceJoin+` WHERE l.id = $1`, id), &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, row, nil, false, nil
	}
	if err != nil {
		return l, row, nil, false, err
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return l, row, nil, false, fmt.Errorf("aviso %s: %w", id, err)
	}
	rows, err := d.pool.Query(ctx, `SELECT kind, operation, currency, amount, observed_at FROM price_history
		WHERE listing_id = $1 ORDER BY id`, id)
	if err != nil {
		return l, row, nil, false, err
	}
	defer rows.Close()
	var hist []domain.PricePoint
	for rows.Next() {
		var p domain.PricePoint
		var op, cur string
		if err := rows.Scan(&p.Kind, &op, &cur, &p.Amount, &p.At); err != nil {
			return l, row, nil, false, err
		}
		p.Operation, p.Currency, p.At = domain.Operation(op), domain.Currency(cur), p.At.UTC()
		hist = append(hist, p)
	}
	return l, row, hist, true, rows.Err()
}

// Facets implementa ports.ListingQuery.
func (d *DB) Facets(ctx context.Context, op domain.Operation) (domain.Facets, error) {
	var out domain.Facets
	var err error
	if out.PropertyTypes, err = d.facet(ctx, "property_type", op); err != nil {
		return out, err
	}
	if out.Neighborhoods, err = d.facet(ctx, "neighborhood", op); err != nil {
		return out, err
	}
	out.Amenities, err = d.amenityFacet(ctx, op)
	return out, err
}

// amenityFacet cuenta los avisos activos con cada amenity, en el orden del
// diccionario (incluye los que tienen 0).
func (d *DB) amenityFacet(ctx context.Context, op domain.Operation) ([]domain.Facet, error) {
	rows, err := d.pool.Query(ctx, `SELECT t, COUNT(*) FROM listings, unnest(amenity_tags) t
		WHERE delisted_at IS NULL AND ($1 = '' OR operation = $1) GROUP BY 1`, string(op))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return nil, err
		}
		counts[t] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	names := domain.AmenityTagNames()
	out := make([]domain.Facet, len(names))
	for i, t := range names {
		out[i] = domain.Facet{Value: t, Count: counts[t]}
	}
	return out, nil
}

func (d *DB) facet(ctx context.Context, col string, op domain.Operation) ([]domain.Facet, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+col+`, COUNT(*) FROM listings
		WHERE delisted_at IS NULL AND `+col+` <> '' AND ($1 = '' OR operation = $1)
		GROUP BY 1 ORDER BY 1`, string(op))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Facet
	for rows.Next() {
		var f domain.Facet
		if err := rows.Scan(&f.Value, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Neighborhoods implementa ports.ListingQuery.
func (d *DB) Neighborhoods(ctx context.Context) ([]domain.NeighborhoodCount, error) {
	rows, err := d.pool.Query(ctx, `SELECT city, neighborhood, COUNT(*), MAX(last_seen_at) FROM listings
		WHERE delisted_at IS NULL AND city <> '' AND neighborhood <> ''
			AND posting_type <> '`+domain.PostingDevelopment+`'
		GROUP BY 1, 2 ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NeighborhoodCount
	for rows.Next() {
		var n domain.NeighborhoodCount
		if err := rows.Scan(&n.City, &n.Neighborhood, &n.Active, &n.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// FilterStats implementa ports.ListingQuery.
func (d *DB) FilterStats(ctx context.Context, f domain.ListingFilter) ([]domain.FilterStats, error) {
	a := &sqlArgs{}
	where := filterWhere(f, a)
	rows, err := d.pool.Query(ctx, `SELECT l.currency, COUNT(*),
			percentile_cont(0.25) WITHIN GROUP (ORDER BY `+priceExpr+`),
			percentile_cont(0.5)  WITHIN GROUP (ORDER BY `+priceExpr+`),
			percentile_cont(0.75) WITHIN GROUP (ORDER BY `+priceExpr+`),
			COUNT(`+areaExpr+`) FILTER (WHERE `+areaExpr+` > 0),
			percentile_cont(0.25) WITHIN GROUP (ORDER BY `+priceExpr+` / NULLIF(`+areaExpr+`, 0)),
			percentile_cont(0.5)  WITHIN GROUP (ORDER BY `+priceExpr+` / NULLIF(`+areaExpr+`, 0)),
			percentile_cont(0.75) WITHIN GROUP (ORDER BY `+priceExpr+` / NULLIF(`+areaExpr+`, 0))
		FROM listings l WHERE `+where+` AND `+priceExpr+` IS NOT NULL AND l.currency IS NOT NULL
		GROUP BY l.currency ORDER BY COUNT(*) DESC`, a.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FilterStats
	for rows.Next() {
		var s domain.FilterStats
		var cur string
		var m25, m50, m75 *float64
		if err := rows.Scan(&cur, &s.Count, &s.PriceP25, &s.PriceP50, &s.PriceP75, &s.M2Count, &m25, &m50, &m75); err != nil {
			return nil, err
		}
		s.Currency = domain.Currency(cur)
		if m50 != nil {
			s.M2P25, s.M2P50, s.M2P75 = *m25, *m50, *m75
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListingViews implementa ports.ListingQuery: las mediciones de un aviso.
func (d *DB) ListingViews(ctx context.Context, id string) ([]domain.ViewPoint, error) {
	rows, err := d.pool.Query(ctx, `SELECT views, days_online, observed_at FROM listing_views
		WHERE listing_id = $1 ORDER BY observed_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ViewPoint
	for rows.Next() {
		var p domain.ViewPoint
		if err := rows.Scan(&p.Views, &p.DaysOnline, &p.At); err != nil {
			return nil, err
		}
		p.At = p.At.UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// TopViewed implementa ports.ListingQuery: los avisos del filtro con más
// vistas por día entre sus dos últimas mediciones, y cuántos tienen dos
// mediciones (la base del ranking).
func (d *DB) TopViewed(ctx context.Context, f domain.ListingFilter, limit int) ([]domain.ListingRow, int, error) {
	a := &sqlArgs{}
	where := filterWhere(f, a) + " AND l.prev_views IS NOT NULL AND l.views IS NOT NULL"
	var base int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM listings l WHERE `+where, a.args...).Scan(&base); err != nil {
		return nil, 0, err
	}
	rows, err := d.pool.Query(ctx, `SELECT `+rowCols+` FROM listings l `+firstPriceJoin+` WHERE `+where+
		` ORDER BY `+viewsGainExpr+` DESC NULLS LAST, l.id LIMIT `+a.add(min(max(limit, 1), 100)), a.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.ListingRow
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, base, rows.Err()
}
