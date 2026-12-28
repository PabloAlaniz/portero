package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/ports"
)

// StartRun implementa ports.RunRecorder: los avisos escritos desde ahora
// quedan asociados a esta corrida.
func (s *Store) StartRun(ctx context.Context, searchKey string, at time.Time) error {
	if s.runID != 0 {
		return errors.New("ya hay una corrida en curso")
	}
	return s.db.pool.QueryRow(ctx, `INSERT INTO runs(search_key, started_at) VALUES ($1, $2) RETURNING id`,
		searchKey, at.UTC()).Scan(&s.runID)
}

var _ ports.RunResumer = (*Store)(nil)

// CurrentRun implementa ports.RunResumer.
func (s *Store) CurrentRun() int64 { return s.runID }

// DetachRun implementa ports.RunResumer: suelta la corrida sin cerrarla.
func (s *Store) DetachRun() int64 {
	id := s.runID
	s.runID = 0
	return id
}

// ResumeRun implementa ports.RunResumer: retoma una corrida abierta.
func (s *Store) ResumeRun(ctx context.Context, runID int64) error {
	if s.runID != 0 {
		return errors.New("ya hay una corrida en curso")
	}
	var finished bool
	err := s.db.pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL FROM runs WHERE id=$1`, runID).Scan(&finished)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no existe la corrida %d", runID)
	}
	if err != nil {
		return err
	}
	if finished {
		return fmt.Errorf("la corrida %d ya está cerrada", runID)
	}
	s.runID = runID
	return nil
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
	at = at.UTC()
	err := pgx.BeginFunc(ctx, s.db.pool, func(tx pgx.Tx) error {
		var key string
		if err := tx.QueryRow(ctx, `SELECT search_key FROM runs WHERE id=$1`, run).Scan(&key); err != nil {
			return err
		}
		// Serializa los cierres de corridas de la misma búsqueda.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "run:"+key); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM run_listings WHERE run_id=$1`, run).Scan(&sum.Seen); err != nil {
			return err
		}
		var earlier bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE id<$1 AND search_key=$2)`, run, key).
			Scan(&earlier); err != nil {
			return err
		}
		sum.Baseline = !earlier
		if _, err := tx.Exec(ctx, `UPDATE runs SET finished_at=$1, complete=$2, listings=$3 WHERE id=$4`,
			at, complete, sum.Seen, run); err != nil {
			return err
		}
		if !complete {
			return nil
		}
		var prev int64
		err := tx.QueryRow(ctx, `SELECT id FROM runs WHERE complete AND id<$1 AND search_key=$2
			ORDER BY id DESC LIMIT 1`, run, key).Scan(&prev)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil // primera corrida completa de esta búsqueda: nada que comparar
		case err != nil:
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE listings l SET delisted_at=$1, delisted_run_id=$2
			WHERE l.delisted_at IS NULL
			  AND EXISTS (SELECT 1 FROM run_listings p WHERE p.run_id=$3 AND p.listing_id=l.id)
			  AND NOT EXISTS (SELECT 1 FROM run_listings c WHERE c.run_id=$2 AND c.listing_id=l.id)`,
			at, run, prev)
		if err != nil {
			return fmt.Errorf("marcando bajas: %w", err)
		}
		sum.Delisted = int(tag.RowsAffected())
		return nil
	})
	return sum, err
}
