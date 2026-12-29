package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.DetailQueue = (*DB)(nil)

// EnqueueDetails implementa ports.DetailQueue. No pide de nuevo las fichas
// leídas después de freshAfter, las que fallaron después de esa fecha, ni
// las que ya están en curso.
func (d *DB) EnqueueDetails(ctx context.Context, ids []string, priority int, freshAfter, now time.Time) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tag, err := d.pool.Exec(ctx, `INSERT INTO detail_requests AS r (listing_id, status, priority, requested_at, not_before)
		SELECT l.id, 'queued', $2, $4, $4 FROM listings l
		WHERE l.id = ANY($1) AND l.delisted_at IS NULL AND (l.detail_at IS NULL OR l.detail_at < $3)
		ON CONFLICT (listing_id) DO UPDATE SET
			status = CASE WHEN r.status = 'running' THEN r.status ELSE 'queued' END,
			priority = GREATEST(r.priority, excluded.priority),
			requested_at = CASE WHEN r.status IN ('done', 'failed') THEN excluded.requested_at ELSE r.requested_at END,
			not_before = CASE WHEN r.status IN ('done', 'failed') THEN excluded.not_before ELSE r.not_before END,
			attempts = CASE WHEN r.status IN ('done', 'failed') THEN 0 ELSE r.attempts END,
			error = CASE WHEN r.status IN ('done', 'failed') THEN '' ELSE r.error END
		WHERE NOT (r.status = 'failed' AND r.finished_at >= $3)`,
		ids, priority, freshAfter.UTC(), now.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ClaimDetail implementa ports.DetailQueue.
func (d *DB) ClaimDetail(ctx context.Context, worker string, now time.Time) (string, bool, error) {
	var id string
	err := d.pool.QueryRow(ctx, `UPDATE detail_requests r SET status = 'running', worker = $1, heartbeat_at = $2,
			attempts = r.attempts + 1
		WHERE r.listing_id = (SELECT listing_id FROM detail_requests
			WHERE status = 'queued' AND not_before <= $2
			ORDER BY priority DESC, requested_at, listing_id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING r.listing_id`, worker, now.UTC()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// maxDetailAttempts: intentos antes de dar una ficha por fallida.
const maxDetailAttempts = 3

// FinishDetail implementa ports.DetailQueue.
func (d *DB) FinishDetail(ctx context.Context, listingID, errMsg string, retryAt *time.Time, now time.Time) error {
	var err error
	switch {
	case retryAt != nil:
		_, err = d.pool.Exec(ctx, `UPDATE detail_requests SET
				status = CASE WHEN attempts >= $4 THEN 'failed' ELSE 'queued' END,
				not_before = $2, worker = '', heartbeat_at = NULL, error = $3,
				finished_at = CASE WHEN attempts >= $4 THEN $5::timestamptz ELSE NULL END
			WHERE listing_id = $1`, listingID, retryAt.UTC(), errMsg, maxDetailAttempts, now.UTC())
	case errMsg != "":
		_, err = d.pool.Exec(ctx, `UPDATE detail_requests SET status = 'failed', error = $2, finished_at = $3,
			worker = '', heartbeat_at = NULL WHERE listing_id = $1`, listingID, errMsg, now.UTC())
	default:
		_, err = d.pool.Exec(ctx, `UPDATE detail_requests SET status = 'done', error = '', finished_at = $2,
			worker = '', heartbeat_at = NULL WHERE listing_id = $1`, listingID, now.UTC())
	}
	return err
}

// RequeueStaleDetails implementa ports.DetailQueue.
func (d *DB) RequeueStaleDetails(ctx context.Context, before time.Time) (int, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE detail_requests SET status = 'queued', worker = '', heartbeat_at = NULL
		WHERE status = 'running' AND heartbeat_at < $1`, before.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// PendingDetails implementa ports.DetailQueue.
func (d *DB) PendingDetails(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM detail_requests
		WHERE listing_id = ANY($1) AND status IN ('queued', 'running')`, ids).Scan(&n)
	return n, err
}
