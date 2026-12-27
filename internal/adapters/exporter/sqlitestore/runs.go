package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// StartRun implementa ports.RunRecorder: los avisos escritos desde ahora
// quedan asociados a esta corrida.
func (s *Store) StartRun(ctx context.Context, searchKey string, at time.Time) error {
	if s.runID != 0 {
		return errors.New("ya hay una corrida en curso")
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO runs(search_key, started_at) VALUES (?, ?)`,
		searchKey, at.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	s.runID, err = res.LastInsertId()
	return err
}

// FinishRun implementa ports.RunRecorder. Si la corrida fue completa, marca
// como dados de baja los avisos que estaban en la corrida completa anterior
// de la misma búsqueda y ahora no aparecieron.
func (s *Store) FinishRun(ctx context.Context, complete bool, at time.Time) (ports.RunSummary, error) {
	var sum ports.RunSummary
	if s.runID == 0 {
		return sum, errors.New("no hay una corrida en curso")
	}
	run := s.runID
	s.runID = 0
	sum.RunID = run
	ts := at.UTC().Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sum, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_listings WHERE run_id=?`, run).Scan(&sum.Seen); err != nil {
		return sum, err
	}
	var earlier int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
		WHERE id<? AND search_key=(SELECT search_key FROM runs WHERE id=?)`, run, run).Scan(&earlier); err != nil {
		return sum, err
	}
	sum.Baseline = earlier == 0
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET finished_at=?, complete=?, listings=? WHERE id=?`,
		ts, boolInt(complete), sum.Seen, run); err != nil {
		return sum, err
	}
	if complete {
		var prev int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM runs
			WHERE complete=1 AND id<? AND search_key=(SELECT search_key FROM runs WHERE id=?)
			ORDER BY id DESC LIMIT 1`, run, run).Scan(&prev)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// primera corrida completa de esta búsqueda: nada que comparar
		case err != nil:
			return sum, err
		default:
			res, err := tx.ExecContext(ctx, `UPDATE listings SET delisted_at=?, delisted_run_id=?
				WHERE delisted_at IS NULL
				  AND id IN (SELECT listing_id FROM run_listings WHERE run_id=?)
				  AND id NOT IN (SELECT listing_id FROM run_listings WHERE run_id=?)`, ts, run, prev, run)
			if err != nil {
				return sum, fmt.Errorf("marcando bajas: %w", err)
			}
			n, _ := res.RowsAffected()
			sum.Delisted = int(n)
		}
	}
	return sum, tx.Commit()
}
