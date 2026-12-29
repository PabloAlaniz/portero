package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var (
	_ ports.SitemapRepo    = (*DB)(nil)
	_ ports.FreshnessQuery = (*DB)(nil)
)

// SaveSitemap implementa ports.SitemapRepo: upsert de todas las entradas en
// un solo pedido (unnest) y registro de la pasada.
func (d *DB) SaveSitemap(ctx context.Context, entries []domain.SitemapEntry, res domain.SitemapResult) (int, error) {
	ids := make([]string, len(entries))
	urls := make([]string, len(entries))
	mods := make([]*time.Time, len(entries))
	for i, e := range entries {
		ids[i], urls[i] = (domain.ListingRef{Source: e.Source, ID: e.ID}).String(), e.URL
		if !e.LastMod.IsZero() {
			m := e.LastMod.UTC()
			mods[i] = &m
		}
	}
	at := res.At.UTC()
	var inserted int
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// xmax = 0 solo en las filas recién insertadas.
		if err := tx.QueryRow(ctx, `WITH up AS (
			INSERT INTO sitemap_postings(listing_id, url, lastmod, first_seen_at, last_seen_at)
			SELECT id, url, mod::date, $4, $4 FROM unnest($1::text[], $2::text[], $3::timestamptz[]) AS t(id, url, mod)
			ON CONFLICT (listing_id) DO UPDATE SET url=excluded.url,
				lastmod=COALESCE(excluded.lastmod, sitemap_postings.lastmod), last_seen_at=excluded.last_seen_at
			RETURNING (xmax = 0) AS inserted)
			SELECT COUNT(*) FILTER (WHERE inserted) FROM up`, ids, urls, mods, at).Scan(&inserted); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sitemap_runs(source, at, files, entries, new) VALUES ($1,$2,$3,$4,$5)`,
			string(res.Source), at, res.Files, len(entries), inserted)
		return err
	})
	return inserted, err
}

// freshnessZonesSQL: zonas con avisos activos (sin emprendimientos, igual que
// las páginas de barrio, para que los números coincidan), su último dato y cuántos
// aportantes las vieron en 30 días (por run_listings → runs → contributions).
const freshnessZonesSQL = `WITH recent AS (
	SELECT DISTINCT rl.listing_id, c.contributor_id
	FROM contributions c
	JOIN runs r ON r.contribution_id = c.id
	JOIN run_listings rl ON rl.run_id = r.id
	WHERE c.status = 'accepted' AND c.received_at > $1
)
SELECT l.city, l.neighborhood, COUNT(DISTINCT l.id), MAX(l.last_seen_at), COUNT(DISTINCT recent.contributor_id)
FROM listings l
LEFT JOIN recent ON recent.listing_id = l.id
WHERE l.delisted_at IS NULL AND l.neighborhood <> ''
	AND l.posting_type <> '` + domain.PostingDevelopment + `'
GROUP BY l.city, l.neighborhood
ORDER BY MAX(l.last_seen_at) DESC, COUNT(DISTINCT l.id) DESC, l.city, l.neighborhood`

// zoneDetailsSQL: por zona, cuántos avisos activos tienen la ficha vigente y
// cuántos vencida, y la ficha más vieja. Mismo universo que freshnessZonesSQL.
// La regla es la de domain.DetailPolicy.Level; $1 es su corte por antigüedad.
const zoneDetailsSQL = `SELECT l.city, l.neighborhood,
	COUNT(*) FILTER (WHERE l.detail_at >= $1 AND (l.modified_at IS NULL OR l.modified_at <= l.detail_at)),
	COUNT(*) FILTER (WHERE l.detail_at < $1 OR l.modified_at > l.detail_at),
	MIN(l.detail_at)
FROM listings l
WHERE l.delisted_at IS NULL AND l.neighborhood <> ''
	AND l.posting_type <> '` + domain.PostingDevelopment + `'
GROUP BY l.city, l.neighborhood`

// Freshness implementa ports.FreshnessQuery.
func (d *DB) Freshness(ctx context.Context, now time.Time) (domain.FreshnessReport, error) {
	var rep domain.FreshnessReport
	since := now.Add(-30 * 24 * time.Hour).UTC()
	rows, err := d.pool.Query(ctx, freshnessZonesSQL, since)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var z domain.ZoneFreshness
		if err := rows.Scan(&z.City, &z.Neighborhood, &z.Active, &z.LastSeen, &z.Contributors); err != nil {
			rows.Close()
			return rep, err
		}
		z.LastSeen = z.LastSeen.UTC()
		rep.Zones = append(rep.Zones, z)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	if err := d.zoneDetails(ctx, rep.Zones, now); err != nil {
		return rep, err
	}
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT contributor_id), COUNT(*) FROM contributions
		WHERE status = 'accepted' AND received_at > $1`, since).Scan(&rep.Contributors30d, &rep.Contributions30d); err != nil {
		return rep, err
	}
	rep.Sitemaps, err = d.sitemaps(ctx, now)
	return rep, err
}

// zoneDetails completa en zones los conteos de fichas de cada zona.
func (d *DB) zoneDetails(ctx context.Context, zones []domain.ZoneFreshness, now time.Time) error {
	type key struct{ city, neighborhood string }
	idx := make(map[key]int, len(zones))
	for i, z := range zones {
		idx[key{z.City, z.Neighborhood}] = i
	}
	rows, err := d.pool.Query(ctx, zoneDetailsSQL, domain.DefaultDetailPolicy.StaleBefore(now).UTC())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var fresh, stale int
		var oldest *time.Time
		if err := rows.Scan(&k.city, &k.neighborhood, &fresh, &stale, &oldest); err != nil {
			return err
		}
		i, ok := idx[k]
		if !ok {
			continue
		}
		if oldest != nil {
			u := oldest.UTC()
			oldest = &u
		}
		zones[i].DetailFresh, zones[i].DetailStale, zones[i].OldestDetail = fresh, stale, oldest
	}
	return rows.Err()
}

// sitemaps arma lo publicado por día y la última pasada de cada fuente con
// sitemap (la fuente de cada entrada es el prefijo de su clave "fuente/id").
func (d *DB) sitemaps(ctx context.Context, now time.Time) ([]domain.SourceSitemap, error) {
	var out []domain.SourceSitemap
	idx := map[domain.SourceID]int{}
	get := func(src domain.SourceID) *domain.SourceSitemap {
		i, ok := idx[src]
		if !ok {
			i = len(out)
			idx[src] = i
			out = append(out, domain.SourceSitemap{Source: src})
		}
		return &out[i]
	}
	runs, err := d.pool.Query(ctx, `SELECT DISTINCT ON (source) source, at, files, entries, new
		FROM sitemap_runs ORDER BY source, id DESC`)
	if err != nil {
		return nil, err
	}
	for runs.Next() {
		var r domain.SitemapResult
		if err := runs.Scan(&r.Source, &r.At, &r.Files, &r.Entries, &r.New); err != nil {
			runs.Close()
			return nil, err
		}
		r.At = r.At.UTC()
		get(r.Source).Last = &r
	}
	runs.Close()
	if err := runs.Err(); err != nil {
		return nil, err
	}
	days, err := d.pool.Query(ctx, `SELECT split_part(listing_id, '/', 1), lastmod, COUNT(*) FROM sitemap_postings
		WHERE lastmod >= $1::date GROUP BY 1, lastmod ORDER BY 1, lastmod`, now.Add(-14*24*time.Hour).UTC())
	if err != nil {
		return nil, err
	}
	defer days.Close()
	for days.Next() {
		var src domain.SourceID
		var dc domain.DayCount
		if err := days.Scan(&src, &dc.Day, &dc.Count); err != nil {
			return nil, err
		}
		dc.Day = dc.Day.UTC()
		s := get(src)
		s.Days = append(s.Days, dc)
	}
	return out, days.Err()
}
