package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Consultas de lectura para la web local (`portero app`).

func parseTS(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, s.String)
	return t.UTC()
}

func tsPtr(s sql.NullString) *time.Time {
	if t := parseTS(s); !t.IsZero() {
		return &t
	}
	return nil
}

// RecentSearches devuelve las búsquedas corridas, la más reciente primero.
func (s *Store) RecentSearches(ctx context.Context, limit int) ([]domain.LocalSearch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.search_key, r.id, r.started_at, r.finished_at, r.complete, r.listings,
		(SELECT COUNT(*) FROM runs x WHERE x.search_key = r.search_key)
		FROM runs r WHERE r.id = (SELECT MAX(id) FROM runs y WHERE y.search_key = r.search_key)
		ORDER BY r.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LocalSearch
	for rows.Next() {
		var ls domain.LocalSearch
		var started, finished sql.NullString
		if err := rows.Scan(&ls.Key, &ls.LastRunID, &started, &finished, &ls.Complete, &ls.Listings, &ls.Runs); err != nil {
			return nil, err
		}
		ls.StartedAt, ls.FinishedAt = parseTS(started), tsPtr(finished)
		out = append(out, ls)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	cut := staleCut(s.now())
	for i := range out {
		if err := s.db.QueryRowContext(ctx, detailCountsSQL, out[i].Key, cut).
			Scan(&out[i].Active, &out[i].DetailFresh, &out[i].DetailStale); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// staleCut es el corte por antigüedad de domain.DefaultDetailPolicy, en el
// formato de las fechas guardadas (RFC 3339 en UTC, que ordena como texto).
func staleCut(now time.Time) string {
	return domain.DefaultDetailPolicy.StaleBefore(now).UTC().Format(time.RFC3339)
}

// staleDetailSQL es la condición de "ficha vencida" de un aviso que la
// tiene: la regla de domain.DetailPolicy.Level (?2 = corte por antigüedad).
const staleDetailSQL = `(detail_at < ?2 OR (modified_at IS NOT NULL AND modified_at > detail_at))`

// detailCountsSQL cuenta los avisos activos de una búsqueda (?1) y cuántos
// tienen la ficha vigente y vencida.
const detailCountsSQL = `SELECT COUNT(*),
	COALESCE(SUM(detail_at IS NOT NULL AND NOT ` + staleDetailSQL + `), 0),
	COALESCE(SUM(detail_at IS NOT NULL AND ` + staleDetailSQL + `), 0)
	FROM listings WHERE id IN (` + searchIDsSQL + `) AND delisted_at IS NULL`

// SearchResults devuelve lo que se sabe de una búsqueda: los avisos de sus
// corridas desde la última completa (una búsqueda frenada y retomada se
// reparte en varias corridas), del más barato al más caro.
func (s *Store) SearchResults(ctx context.Context, key string) ([]domain.ListingRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.id, l.url, l.title, l.property_type, l.neighborhood, l.address,
		COALESCE(l.price, 0), COALESCE(l.currency, ''), COALESCE(l.expenses, 0), COALESCE(l.expenses_currency, ''),
		COALESCE(l.total_area_m2, l.covered_area_m2, 0), COALESCE(l.rooms, 0), COALESCE(l.bedrooms, 0), COALESCE(l.bathrooms, 0),
		COALESCE(json_extract(l.data, '$.photos[0]'), ''), l.first_seen_at, l.last_seen_at, l.delisted_at,
		l.days_online, l.views,
		COALESCE((SELECT p.amount FROM price_history p WHERE p.listing_id = l.id AND p.kind = 'price'
			AND p.currency = l.currency ORDER BY p.id LIMIT 1), 0)
		FROM listings l
		WHERE l.id IN (`+searchIDsSQL+`)
		ORDER BY l.price IS NULL, l.price, l.id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ListingRow
	for rows.Next() {
		var r domain.ListingRow
		var first, last, delisted sql.NullString
		var days, views sql.NullInt64
		if err := rows.Scan(&r.ID, &r.URL, &r.Title, &r.PropertyType, &r.Neighborhood, &r.Address,
			&r.Price, &r.Currency, &r.Expenses, &r.ExpensesCur, &r.AreaM2, &r.Rooms, &r.Bedrooms, &r.Bathrooms,
			&r.Photo, &first, &last, &delisted, &days, &views, &r.FirstPrice); err != nil {
			return nil, err
		}
		r.FirstSeenAt, r.LastSeenAt, r.DelistedAt = parseTS(first), parseTS(last), tsPtr(delisted)
		if r.AreaM2 > 0 && r.Price > 0 {
			r.PricePerM2 = r.Price / r.AreaM2
		}
		if days.Valid {
			d := int(days.Int64)
			r.DaysOnline = &d
		}
		if views.Valid {
			v := int(views.Int64)
			r.Views = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SearchDashboard devuelve los avisos de SearchResults con los datos de la
// ficha que usa el tablero (antigüedad, anunciante, amenities, ...).
func (s *Store) SearchDashboard(ctx context.Context, key string) ([]domain.ResultItem, error) {
	rows, err := s.SearchResults(ctx, key)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	data, err := s.db.QueryContext(ctx, `SELECT id, data FROM listings WHERE id IN (`+searchIDsSQL+`)`, key)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	byID := make(map[string]domain.Listing, len(rows))
	for data.Next() {
		var id, raw string
		if err := data.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var l domain.Listing
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return nil, fmt.Errorf("aviso %s: %w", id, err)
		}
		byID[id] = l
	}
	if err := data.Err(); err != nil {
		return nil, err
	}
	out := make([]domain.ResultItem, len(rows))
	for i, r := range rows {
		it := domain.ResultItem{ListingRow: r}
		if l, ok := byID[r.ID]; ok {
			it.AgeYears, it.Garages = l.Features.AgeYears, l.Features.Garages
			it.Publisher, it.PublishedAt, it.DetailLoaded = l.Publisher.Name, l.PublishedAt, l.DetailLoaded
			it.SearchURL = l.SearchURL
			if tags, _ := domain.AmenityTags(l); len(tags) > 0 {
				it.Amenities = tags
			}
		}
		out[i] = it
	}
	return out, nil
}

// ListingWithHistory devuelve el aviso guardado y su historial de precios.
func (s *Store) ListingWithHistory(ctx context.Context, id string) (domain.Listing, []domain.PricePoint, bool, error) {
	var l domain.Listing
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM listings WHERE id = ?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil, false, nil
	}
	if err != nil {
		return l, nil, false, err
	}
	if err := json.Unmarshal([]byte(data), &l); err != nil {
		return l, nil, false, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind, operation, currency, amount, observed_at FROM price_history
		WHERE listing_id = ? ORDER BY id`, id)
	if err != nil {
		return l, nil, false, err
	}
	defer rows.Close()
	var hist []domain.PricePoint
	for rows.Next() {
		var p domain.PricePoint
		var op, cur string
		var at sql.NullString
		if err := rows.Scan(&p.Kind, &op, &cur, &p.Amount, &at); err != nil {
			return l, nil, false, err
		}
		p.Operation, p.Currency, p.At = domain.Operation(op), domain.Currency(cur), parseTS(at)
		hist = append(hist, p)
	}
	return l, hist, true, rows.Err()
}

// searchIDsSQL son los avisos de una búsqueda (?1 = clave): los de sus
// corridas desde la última completa.
const searchIDsSQL = `SELECT rl.listing_id FROM run_listings rl JOIN runs r ON r.id = rl.run_id
	WHERE r.search_key = ?1 AND r.id >= COALESCE(
		(SELECT MAX(id) FROM runs WHERE search_key = ?1 AND complete = 1), 0)`

// PendingDetails devuelve los avisos activos de una búsqueda cuya ficha
// falta o es anterior a su última modificación: primero los que nunca se
// leyeron, después los modificados más recientemente.
func (s *Store) PendingDetails(ctx context.Context, key string) ([]domain.Listing, error) {
	return s.listings(ctx, `SELECT data FROM listings
		WHERE id IN (`+searchIDsSQL+`) AND delisted_at IS NULL
		  AND (detail_at IS NULL OR (modified_at IS NOT NULL AND modified_at > detail_at))
		ORDER BY detail_at IS NOT NULL, modified_at DESC, id`, key)
}

// OldestDetails devuelve hasta limit avisos activos de una búsqueda cuya
// ficha falta o venció (también por antigüedad, a diferencia de
// PendingDetails): primero los que nunca se leyeron ni se intentaron,
// después los de lectura o intento más viejo.
func (s *Store) OldestDetails(ctx context.Context, key string, limit int) ([]domain.Listing, error) {
	return s.listings(ctx, `SELECT data FROM listings
		WHERE id IN (`+searchIDsSQL+`) AND delisted_at IS NULL
		  AND (detail_at IS NULL OR `+staleDetailSQL+`)
		ORDER BY COALESCE(detail_tried_at, detail_at) IS NOT NULL, COALESCE(detail_tried_at, detail_at), id
		LIMIT ?3`, key, staleCut(s.now()), limit)
}

// MarkDetailTried anota que la ficha de un aviso se pidió y falló.
func (s *Store) MarkDetailTried(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE listings SET detail_tried_at=? WHERE id=?`, at.UTC().Format(time.RFC3339), id)
	return err
}

// listings corre una consulta que devuelve el JSON de cada aviso.
func (s *Store) listings(ctx context.Context, query string, args ...any) ([]domain.Listing, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Listing
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var l domain.Listing
		if err := json.Unmarshal([]byte(data), &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
