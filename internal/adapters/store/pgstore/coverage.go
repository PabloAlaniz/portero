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
	_ ports.CoverageRepo    = (*DB)(nil)
	_ ports.JobQueue        = (*DB)(nil)
	_ ports.CheckpointStore = (*DB)(nil)
)

// SaveUnit implementa ports.CoverageRepo.
func (d *DB) SaveUnit(ctx context.Context, u domain.CoverageUnit, now time.Time) (bool, error) {
	if err := u.Validate(); err != nil {
		return false, err
	}
	q, err := json.Marshal(u.Query)
	if err != nil {
		return false, err
	}
	mode := u.Mode
	if mode == "" {
		mode = domain.CoverageCrawl
	}
	var created bool
	err = d.pool.QueryRow(ctx, `INSERT INTO coverage_units(key, query, every_seconds, enabled, next_run_at, created_at, updated_at, mode, views)
		VALUES ($1, $2, $3, $4, $5, $5, $5, $6, $7)
		ON CONFLICT (key) DO UPDATE SET query=excluded.query, every_seconds=excluded.every_seconds,
			enabled=excluded.enabled, updated_at=excluded.updated_at, mode=excluded.mode, views=excluded.views
		RETURNING (xmax = 0)`, u.Key, q, int64(u.Every/time.Second), u.Enabled, now.UTC(), string(mode), u.Views).Scan(&created)
	return created, err
}

const unitCols = `u.key, u.mode, u.views, u.query, u.every_seconds, u.enabled, u.next_run_at, COALESCE(u.open_run_id, 0), u.failures,
	COALESCE(u.last_job_id, 0), u.last_complete_at,
	CASE WHEN u.mode = 'count'
		THEN COALESCE((SELECT c.total FROM market_counts c WHERE c.unit_key = u.key ORDER BY c.id DESC LIMIT 1), 0)
		ELSE COALESCE((SELECT r.listings FROM runs r WHERE r.search_key = u.key AND r.complete ORDER BY r.id DESC LIMIT 1), 0)
	END`

func scanUnit(row pgx.Row) (domain.CoverageUnit, error) {
	var u domain.CoverageUnit
	var q []byte
	var every int64
	var mode string
	if err := row.Scan(&u.Key, &mode, &u.Views, &q, &every, &u.Enabled, &u.NextRunAt, &u.OpenRunID, &u.Failures,
		&u.LastJobID, &u.LastCompleteAt, &u.LastCompleteListings); err != nil {
		return u, err
	}
	u.Every, u.Mode = time.Duration(every)*time.Second, domain.CoverageMode(mode)
	u.NextRunAt = u.NextRunAt.UTC()
	if u.LastCompleteAt != nil {
		t := u.LastCompleteAt.UTC()
		u.LastCompleteAt = &t
	}
	if err := json.Unmarshal(q, &u.Query); err != nil {
		return u, fmt.Errorf("unidad %s: consulta guardada inválida: %w", u.Key, err)
	}
	return u, nil
}

// Units implementa ports.CoverageRepo.
func (d *DB) Units(ctx context.Context) ([]domain.CoverageUnit, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+unitCols+` FROM coverage_units u ORDER BY u.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.CoverageUnit
	for rows.Next() {
		u, err := scanUnit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Unit implementa ports.CoverageRepo.
func (d *DB) Unit(ctx context.Context, key string) (domain.CoverageUnit, bool, error) {
	u, err := scanUnit(d.pool.QueryRow(ctx, `SELECT `+unitCols+` FROM coverage_units u WHERE u.key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	return u, err == nil, err
}

// SetEnabled implementa ports.CoverageRepo.
func (d *DB) SetEnabled(ctx context.Context, key string, enabled bool) error {
	tag, err := d.pool.Exec(ctx, `UPDATE coverage_units SET enabled=$2, updated_at=$3 WHERE key=$1`, key, enabled, d.now().UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("no hay una unidad %q", key)
	}
	return nil
}

// EnqueueDue implementa ports.JobQueue. El índice único parcial evita
// duplicados aunque corran dos schedulers a la vez.
func (d *DB) EnqueueDue(ctx context.Context, now time.Time) (int, error) {
	tag, err := d.pool.Exec(ctx, `INSERT INTO jobs(unit_key, status, enqueued_at, requested_by)
		SELECT u.key, 'queued', $1, 'scheduler' FROM coverage_units u
		WHERE u.enabled AND u.next_run_at <= $1
		  AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.unit_key = u.key AND j.status IN ('queued', 'running'))
		ORDER BY u.next_run_at
		ON CONFLICT DO NOTHING`, now.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ManualPriority es la prioridad de los jobs pedidos a mano (van primero).
const ManualPriority = 10

// Enqueue implementa ports.JobQueue.
func (d *DB) Enqueue(ctx context.Context, unitKey, requestedBy string, now time.Time) (int64, bool, error) {
	if _, ok, err := d.Unit(ctx, unitKey); err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("no hay una unidad %q", unitKey)
		}
		return 0, false, err
	}
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO jobs(unit_key, status, priority, enqueued_at, requested_by)
		VALUES ($1, 'queued', $2, $3, $4) ON CONFLICT DO NOTHING RETURNING id`,
		unitKey, ManualPriority, now.UTC(), requestedBy).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

const jobCols = `j.id, j.unit_key, j.status, j.priority, j.attempts, j.worker, j.requested_by, j.enqueued_at,
	j.started_at, j.heartbeat_at, j.finished_at, j.result, j.error`

func scanJob(row pgx.Row) (domain.Job, error) {
	var j domain.Job
	var st string
	var res []byte
	if err := row.Scan(&j.ID, &j.UnitKey, &st, &j.Priority, &j.Attempts, &j.Worker, &j.RequestedBy, &j.EnqueuedAt,
		&j.StartedAt, &j.HeartbeatAt, &j.FinishedAt, &res, &j.Error); err != nil {
		return j, err
	}
	j.Status = domain.JobStatus(st)
	j.EnqueuedAt = j.EnqueuedAt.UTC()
	for _, t := range []**time.Time{&j.StartedAt, &j.HeartbeatAt, &j.FinishedAt} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	if len(res) > 0 {
		j.Result = &domain.JobResult{}
		if err := json.Unmarshal(res, j.Result); err != nil {
			return j, err
		}
	}
	return j, nil
}

// Claim implementa ports.JobQueue: SKIP LOCKED reparte los jobs entre
// workers sin que dos tomen el mismo.
func (d *DB) Claim(ctx context.Context, worker string, now time.Time) (domain.Job, domain.CoverageUnit, bool, error) {
	var job domain.Job
	var unit domain.CoverageUnit
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var err error
		job, err = scanJob(tx.QueryRow(ctx, `UPDATE jobs j SET status='running', started_at=$1, heartbeat_at=$1,
				attempts=j.attempts+1, worker=$2
			WHERE j.id = (SELECT id FROM jobs WHERE status='queued' ORDER BY priority DESC, id
				LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING `+jobCols, now.UTC(), worker))
		if err != nil {
			return err
		}
		unit, err = scanUnit(tx.QueryRow(ctx, `SELECT `+unitCols+` FROM coverage_units u WHERE u.key=$1`, job.UnitKey))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE coverage_units SET last_job_id=$2 WHERE key=$1`, job.UnitKey, job.ID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return job, unit, false, nil
	}
	return job, unit, err == nil, err
}

// Heartbeat implementa ports.JobQueue.
func (d *DB) Heartbeat(ctx context.Context, jobID int64, now time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE jobs SET heartbeat_at=$2 WHERE id=$1 AND status='running'`, jobID, now.UTC())
	return err
}

// Complete implementa ports.JobQueue.
func (d *DB) Complete(ctx context.Context, o ports.JobOutcome) error {
	res, err := json.Marshal(o.Result)
	if err != nil {
		return err
	}
	var openRun *int64
	if o.OpenRunID != 0 {
		openRun = &o.OpenRunID
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if o.Status == domain.JobQueued {
			_, err := tx.Exec(ctx, `UPDATE jobs SET status='queued', heartbeat_at=NULL, worker='', result=$2, error=$3
				WHERE id=$1`, o.JobID, res, o.Error)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE coverage_units SET open_run_id=$2 WHERE key=$1`, o.UnitKey, openRun)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE jobs SET status=$2, finished_at=$3, result=$4, error=$5 WHERE id=$1`,
			o.JobID, string(o.Status), o.At.UTC(), res, o.Error); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE coverage_units SET next_run_at=$2, open_run_id=$3, failures=$4,
				last_complete_at=COALESCE($5, last_complete_at), updated_at=$6
			WHERE key=$1`, o.UnitKey, o.NextRunAt.UTC(), openRun, o.Failures, o.CompletedAt, o.At.UTC())
		return err
	})
}

// RequeueStale implementa ports.JobQueue.
func (d *DB) RequeueStale(ctx context.Context, before time.Time) (int, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE jobs SET status='queued', heartbeat_at=NULL, worker='',
			error='se perdió el worker (sin heartbeat); vuelve a la cola'
		WHERE status='running' AND heartbeat_at < $1`, before.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// Jobs implementa ports.JobQueue: los más recientes primero.
func (d *DB) Jobs(ctx context.Context, limit int) ([]domain.Job, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `SELECT `+jobCols+` FROM jobs j
		ORDER BY (j.status IN ('queued', 'running')) DESC, j.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Load implementa ports.CheckpointStore.
func (d *DB) Load(ctx context.Context, key string) (domain.CrawlState, bool, error) {
	var b []byte
	err := d.pool.QueryRow(ctx, `SELECT state FROM crawl_checkpoints WHERE key=$1`, key).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CrawlState{}, false, nil
	}
	if err != nil {
		return domain.CrawlState{}, false, err
	}
	var st domain.CrawlState
	if err := json.Unmarshal(b, &st); err != nil {
		return st, false, fmt.Errorf("checkpoint %s inválido: %w", key, err)
	}
	return st, true, nil
}

// Save implementa ports.CheckpointStore.
func (d *DB) Save(ctx context.Context, key string, st domain.CrawlState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, `INSERT INTO crawl_checkpoints(key, state, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET state=excluded.state, updated_at=excluded.updated_at`, key, b, d.now().UTC())
	return err
}
