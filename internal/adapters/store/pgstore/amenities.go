package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
)

// retagBatch es cuántos avisos se re-etiquetan por transacción.
const retagBatch = 500

// RetagAmenities recalcula los amenities de los avisos etiquetados con una
// versión anterior del diccionario y devuelve cuántos actualizó. Migrate lo
// llama al final; es idempotente.
func (d *DB) RetagAmenities(ctx context.Context) (int, error) {
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	return retagAmenities(ctx, conn.Conn())
}

func retagAmenities(ctx context.Context, conn *pgx.Conn) (int, error) {
	total := 0
	for {
		n := 0
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT id, data FROM listings WHERE amenity_tags_v < $1
				ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED`, domain.AmenityTagsVersion, retagBatch)
			if err != nil {
				return err
			}
			type upd struct {
				id         string
				tags, auto []string
			}
			var ups []upd
			for rows.Next() {
				var id string
				var data []byte
				if err := rows.Scan(&id, &data); err != nil {
					rows.Close()
					return err
				}
				var l domain.Listing
				if err := json.Unmarshal(data, &l); err != nil {
					rows.Close()
					return fmt.Errorf("aviso %s: %w", id, err)
				}
				tags, auto := domain.AmenityTags(l)
				ups = append(ups, upd{id, tags, auto})
			}
			if err := rows.Err(); err != nil {
				return err
			}
			b := &pgx.Batch{}
			for _, u := range ups {
				b.Queue(`UPDATE listings SET amenity_tags = $2, amenity_tags_auto = $3, amenity_tags_v = $4 WHERE id = $1`,
					u.id, u.tags, u.auto, domain.AmenityTagsVersion)
			}
			n = len(ups)
			return tx.SendBatch(ctx, b).Close()
		})
		if err != nil {
			return total, fmt.Errorf("re-etiquetando amenities: %w", err)
		}
		total += n
		if n < retagBatch {
			return total, nil
		}
	}
}
