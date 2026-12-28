package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.FavoritesRepo = (*DB)(nil)

// errNotOwned: la lista (o el aviso) no existe o la lista es de otro usuario.
var errNotOwned = fmt.Errorf("%w: la lista o el aviso", ports.ErrNotFound)

const favListCols = `f.id, f.user_id, f.name, f.created_at,
	(SELECT COUNT(*) FROM favorite_items i WHERE i.list_id = f.id)`

func scanFavList(row pgx.Row) (domain.FavoriteList, error) {
	var l domain.FavoriteList
	err := row.Scan(&l.ID, &l.UserID, &l.Name, &l.CreatedAt, &l.Count)
	l.CreatedAt = l.CreatedAt.UTC()
	return l, err
}

// FavoriteLists implementa ports.FavoritesRepo.
func (d *DB) FavoriteLists(ctx context.Context, userID int64) ([]domain.FavoriteList, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+favListCols+` FROM favorite_lists f WHERE f.user_id=$1 ORDER BY f.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FavoriteList
	for rows.Next() {
		l, err := scanFavList(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FavoriteList implementa ports.FavoritesRepo.
func (d *DB) FavoriteList(ctx context.Context, userID, listID int64) (domain.FavoriteList, bool, error) {
	l, err := scanFavList(d.pool.QueryRow(ctx, `SELECT `+favListCols+` FROM favorite_lists f WHERE f.id=$1 AND f.user_id=$2`, listID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return l, false, nil
	}
	return l, err == nil, err
}

// CreateFavoriteList implementa ports.FavoritesRepo.
func (d *DB) CreateFavoriteList(ctx context.Context, userID int64, name string, at time.Time) (domain.FavoriteList, error) {
	l, err := scanFavList(d.pool.QueryRow(ctx, `INSERT INTO favorite_lists AS f (user_id, name, created_at) VALUES ($1, $2, $3)
		RETURNING f.id, f.user_id, f.name, f.created_at, 0::bigint`, userID, name, at.UTC()))
	if isUniqueViolation(err) {
		return l, fmt.Errorf("%w: ya tenés una lista %q", ports.ErrConflict, name)
	}
	return l, err
}

// RenameFavoriteList implementa ports.FavoritesRepo.
func (d *DB) RenameFavoriteList(ctx context.Context, userID, listID int64, name string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE favorite_lists SET name=$3 WHERE id=$1 AND user_id=$2`, listID, userID, name)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: ya tenés una lista %q", ports.ErrConflict, name)
	}
	if err == nil && tag.RowsAffected() == 0 {
		return errNotOwned
	}
	return err
}

// DeleteFavoriteList implementa ports.FavoritesRepo.
func (d *DB) DeleteFavoriteList(ctx context.Context, userID, listID int64) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM favorite_lists WHERE id=$1 AND user_id=$2`, listID, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotOwned
	}
	return err
}

// FavoriteItems implementa ports.FavoritesRepo: los avisos con su estado
// actual, los más recientes primero.
func (d *DB) FavoriteItems(ctx context.Context, userID, listID int64) ([]domain.FavoriteItem, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+rowCols+`, i.added_at, COALESCE(i.added_price, 0), COALESCE(i.added_currency, ''), i.note
		FROM favorite_items i
		JOIN favorite_lists f ON f.id = i.list_id AND f.user_id = $2
		JOIN listings l ON l.id = i.listing_id `+firstPriceJoin+`
		WHERE i.list_id = $1 ORDER BY i.added_at DESC, l.id`, listID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FavoriteItem
	for rows.Next() {
		var it domain.FavoriteItem
		var cur string
		row, err := scanRow(rows, &it.AddedAt, &it.AddedPrice, &cur, &it.Note)
		if err != nil {
			return nil, err
		}
		it.ListingRow, it.AddedCurrency, it.AddedAt = row, domain.Currency(cur), it.AddedAt.UTC()
		out = append(out, it)
	}
	return out, rows.Err()
}

// AddFavorite implementa ports.FavoritesRepo.
func (d *DB) AddFavorite(ctx context.Context, userID, listID int64, listingID string, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `INSERT INTO favorite_items(list_id, listing_id, added_at, added_price, added_currency)
		SELECT f.id, l.id, $4, l.price, l.currency FROM favorite_lists f, listings l
		WHERE f.id = $1 AND f.user_id = $2 AND l.id = $3
		ON CONFLICT DO NOTHING`, listID, userID, listingID, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// O ya estaba, o la lista/el aviso no existen: se distingue.
		var ok bool
		if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM favorite_lists WHERE id=$1 AND user_id=$2)
			AND EXISTS (SELECT 1 FROM listings WHERE id=$3)`, listID, userID, listingID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errNotOwned
		}
	}
	return nil
}

// RemoveFavorite implementa ports.FavoritesRepo.
func (d *DB) RemoveFavorite(ctx context.Context, userID, listID int64, listingID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM favorite_items i USING favorite_lists f
		WHERE i.list_id = f.id AND f.id = $1 AND f.user_id = $2 AND i.listing_id = $3`, listID, userID, listingID)
	return err
}

// FavoriteListsWith implementa ports.FavoritesRepo.
func (d *DB) FavoriteListsWith(ctx context.Context, userID int64, listingIDs []string) (map[string][]int64, error) {
	out := map[string][]int64{}
	if len(listingIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT i.listing_id, i.list_id FROM favorite_items i
		JOIN favorite_lists f ON f.id = i.list_id WHERE f.user_id = $1 AND i.listing_id = ANY($2)`, userID, listingIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var list int64
		if err := rows.Scan(&id, &list); err != nil {
			return nil, err
		}
		out[id] = append(out[id], list)
	}
	return out, rows.Err()
}

// FollowedListingIDs implementa ports.FavoritesRepo.
func (d *DB) FollowedListingIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := d.pool.Query(ctx, `SELECT listing_id FROM favorite_items
		UNION SELECT m.listing_id FROM comparison_members m JOIN comparisons c ON c.id = m.comparison_id WHERE c.enabled
		UNION SELECT target_id FROM comparisons WHERE enabled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
