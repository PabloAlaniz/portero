package pgstore

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// MaxSeriesWeeks es el máximo de semanas de una serie.
const MaxSeriesWeeks = 104

// Series implementa ports.ListingQuery.
//
// No hay una fila por aviso por semana: price_history guarda un punto solo
// cuando el monto cambia. Cada punto se convierte en un tramo de vigencia
// [observado, siguiente observación) y se cruza con el cierre de cada
// semana; un aviso cuenta si ya había aparecido y no estaba dado de baja a
// ese cierre. Es una sola pasada sobre el historial del filtro.
func (d *DB) Series(ctx context.Context, f domain.ListingFilter, cur domain.Currency, weeks int, now time.Time) (domain.Series, error) {
	out := domain.Series{Currency: cur}
	weeks = min(max(weeks, 1), MaxSeriesWeeks)

	a := &sqlArgs{}
	cte := weeklyCTE(f, weeks, now, a)
	pCur := a.add(string(cur))
	priceCond := ""
	if f.Currency == cur {
		if f.PriceMin > 0 {
			priceCond += " AND i.amount >= " + a.add(f.PriceMin)
		}
		if f.PriceMax > 0 {
			priceCond += " AND i.amount <= " + a.add(f.PriceMax)
		}
	}

	q := cte + `,
	state AS (
		SELECT w.wk, i.amount, i.area
		FROM weeks w
		JOIN iv i ON i.from_t < w.cut AND (i.to_t IS NULL OR i.to_t >= w.cut) AND i.currency = ` + pCur + `
		 AND ` + realPrice("i.amount", "i.currency") + ` IS NOT NULL` + priceCond + `
		 AND i.first_seen_at < w.cut AND (i.delisted_at IS NULL OR i.delisted_at >= w.cut)
	),
	agg AS (
		SELECT wk, COUNT(*) AS n,
			percentile_cont(0.25) WITHIN GROUP (ORDER BY amount) AS p25,
			percentile_cont(0.5)  WITHIN GROUP (ORDER BY amount) AS p50,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY amount) AS p75,
			percentile_cont(0.5)  WITHIN GROUP (ORDER BY amount / NULLIF(area, 0)) AS m2
		FROM state GROUP BY wk
	),
	news AS (
		SELECT w.wk, COUNT(*) AS n FROM weeks w
		JOIN base b ON b.first_seen_at >= w.wk AND b.first_seen_at < w.wk + interval '1 week'
		 AND b.first_run_id IS NOT NULL AND b.first_run_id NOT IN (SELECT MIN(id) FROM runs GROUP BY search_key)
		GROUP BY w.wk
	),
	gone AS (
		SELECT w.wk, COUNT(*) AS n FROM weeks w
		JOIN base b ON b.delisted_at >= w.wk AND b.delisted_at < w.wk + interval '1 week'
		GROUP BY w.wk
	),
	drops AS (
		SELECT w.wk, COUNT(*) AS n FROM weeks w
		JOIN iv i ON i.from_t >= w.wk AND i.from_t < w.wk + interval '1 week'
		 AND i.currency = ` + pCur + ` AND i.amount < i.prev_amount
		GROUP BY w.wk
	)
	SELECT w.wk, COALESCE(agg.n, 0), COALESCE(agg.p25, 0), COALESCE(agg.p50, 0), COALESCE(agg.p75, 0), COALESCE(agg.m2, 0),
	       COALESCE(news.n, 0), COALESCE(gone.n, 0), COALESCE(drops.n, 0)
	FROM weeks w
	LEFT JOIN agg USING (wk) LEFT JOIN news USING (wk) LEFT JOIN gone USING (wk) LEFT JOIN drops USING (wk)
	ORDER BY w.wk`

	rows, err := d.pool.Query(ctx, q, a.args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p domain.SeriesPoint
		if err := rows.Scan(&p.Week, &p.Count, &p.PriceP25, &p.PriceP50, &p.PriceP75, &p.M2P50,
			&p.New, &p.Delisted, &p.Drops); err != nil {
			return out, err
		}
		p.Week = p.Week.UTC()
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}

// weeklyCTE arma las CTE comunes de las series semanales:
//
//	weeks(wk, cut)   lunes de cada semana y su cierre (o ahora)
//	base(...)        avisos del filtro (atributos actuales, con bajas)
//	iv(...)          tramos de vigencia de cada precio de la operación, con
//	                 el precio anterior en la misma moneda y los datos del
//	                 aviso (alta, baja, superficie)
//
// Cada tramo lleva consigo los datos de su aviso para que cruzarlo con las
// semanas no necesite volver a unirlo con base: esa unión, sin índice sobre
// una CTE, puede terminar en un plan cuadrático. Devuelve el SQL (empieza
// con WITH).
func weeklyCTE(f domain.ListingFilter, weeks int, now time.Time, a *sqlArgs) string {
	weeks = min(max(weeks, 1), MaxSeriesWeeks)
	// Los atributos del filtro (barrio, tipo, ambientes, m²) son los actuales;
	// el rango de precio lo aplica quien llama sobre el precio vigente; la
	// baja se decide por fecha.
	base := f
	base.IncludeDelisted = true
	base.PriceMin, base.PriceMax = 0, 0
	where := filterWhere(base, a)
	pNow, pWeeks, pOp := a.add(now.UTC()), a.add(weeks), a.add(string(f.Operation))
	return `WITH weeks AS (
		SELECT wk, LEAST(wk + interval '1 week', ` + pNow + `::timestamptz) AS cut
		FROM generate_series(
			date_trunc('week', ` + pNow + `::timestamptz, 'UTC') - (` + pWeeks + `::int - 1) * interval '1 week',
			date_trunc('week', ` + pNow + `::timestamptz, 'UTC'), interval '1 week') AS wk
	),
	base AS (
		SELECT l.id, l.first_seen_at, l.delisted_at, l.first_run_id, ` + areaExpr + ` AS area
		FROM listings l WHERE ` + where + `
	),
	iv AS (
		SELECT h.listing_id, h.amount, h.currency, h.observed_at AS from_t,
		       lead(h.observed_at) OVER (PARTITION BY h.listing_id ORDER BY h.observed_at, h.id) AS to_t,
		       lag(h.amount) OVER (PARTITION BY h.listing_id, h.currency ORDER BY h.id) AS prev_amount,
		       b.first_seen_at, b.delisted_at, b.area
		FROM price_history h JOIN base b ON b.id = h.listing_id
		WHERE h.kind = 'price' AND h.operation = ` + pOp + `
	)`
}

// CurrencyShare implementa ports.ListingQuery.
func (d *DB) CurrencyShare(ctx context.Context, f domain.ListingFilter, weeks int, now time.Time) ([]domain.CurrencySharePoint, error) {
	a := &sqlArgs{}
	cte := weeklyCTE(f, weeks, now, a)
	rows, err := d.pool.Query(ctx, cte+`
	SELECT w.wk,
		COUNT(*) FILTER (WHERE i.currency = 'ARS'),
		COUNT(*) FILTER (WHERE i.currency = 'USD')
	FROM weeks w
	LEFT JOIN iv i ON i.from_t < w.cut AND (i.to_t IS NULL OR i.to_t >= w.cut)
	 AND i.first_seen_at < w.cut AND (i.delisted_at IS NULL OR i.delisted_at >= w.cut)
	GROUP BY w.wk ORDER BY w.wk`, a.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.CurrencySharePoint
	for rows.Next() {
		var p domain.CurrencySharePoint
		if err := rows.Scan(&p.Week, &p.ARS, &p.USD); err != nil {
			return nil, err
		}
		p.Week = p.Week.UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}
