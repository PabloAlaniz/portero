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

var (
	_ ports.ContributorRepo  = (*DB)(nil)
	_ ports.ContributionRepo = (*DB)(nil)
)

const contributorSQL = `SELECT c.id, c.created_at, c.disabled_at IS NOT NULL,
	(SELECT COUNT(*) FROM contributions WHERE contributor_id=c.id),
	(SELECT COUNT(*) FROM contributions WHERE contributor_id=c.id AND status='accepted')
	FROM contributors c`

func scanContributor(row pgx.Row) (domain.Contributor, error) {
	var c domain.Contributor
	err := row.Scan(&c.ID, &c.CreatedAt, &c.Disabled, &c.Contributions, &c.Accepted)
	c.CreatedAt = c.CreatedAt.UTC()
	return c, err
}

// CreateContributor implementa ports.ContributorRepo.
func (d *DB) CreateContributor(ctx context.Context, keyHash string, at time.Time) (domain.Contributor, error) {
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO contributors(key_hash, created_at) VALUES ($1, $2) RETURNING id`,
		keyHash, at.UTC()).Scan(&id)
	if isUniqueViolation(err) {
		return domain.Contributor{}, fmt.Errorf("%w: clave repetida", ports.ErrConflict)
	}
	if err != nil {
		return domain.Contributor{}, err
	}
	return domain.Contributor{ID: id, CreatedAt: at.UTC()}, nil
}

// ContributorByKey implementa ports.ContributorRepo.
func (d *DB) ContributorByKey(ctx context.Context, keyHash string) (domain.Contributor, bool, error) {
	c, err := scanContributor(d.pool.QueryRow(ctx, contributorSQL+` WHERE c.key_hash=$1`, keyHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// SetContributorDisabled deshabilita (o rehabilita) una clave.
func (d *DB) SetContributorDisabled(ctx context.Context, id int64, disabled bool, at time.Time) error {
	var when *time.Time
	if disabled {
		u := at.UTC()
		when = &u
	}
	tag, err := d.pool.Exec(ctx, `UPDATE contributors SET disabled_at=$1 WHERE id=$2`, when, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return err
}

// SaveContribution implementa ports.ContributionRepo. Los avisos de un aporte
// aceptado se escriben como una corrida de su búsqueda, cerrada como
// incompleta: por ahora los aportes no marcan bajas. Un aporte no reescribe
// los avisos que ya escribió el servidor u otro aportante (ver guestWrite).
func (d *DB) SaveContribution(ctx context.Context, rec ports.ContributionRecord, listings []domain.Listing) (int64, error) {
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO contributions(contributor_id, source, search_key, command, client_version,
		started_at, finished_at, complete, listings, evidence, status, reason, checked, mismatched, received_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id`,
		rec.ContributorID, string(rec.Meta.Source), rec.Meta.SearchKey, rec.Meta.Command, rec.Meta.ClientVersion,
		nullTime(rec.Meta.StartedAt), nullTime(rec.End.FinishedAt), rec.End.Complete, rec.End.Listings,
		rec.End.Evidence, rec.Status, rec.Reason, rec.Checked, rec.Mismatched, rec.ReceivedAt.UTC()).Scan(&id)
	if err != nil || len(listings) == 0 {
		return id, err
	}
	s := d.Exporter("")
	s.guest, s.contributorID = true, rec.ContributorID
	if err := s.StartRun(ctx, rec.Meta.SearchKey, rec.ReceivedAt); err != nil {
		return id, err
	}
	if _, err := d.pool.Exec(ctx, `UPDATE runs SET contribution_id=$1 WHERE id=$2`, id, s.CurrentRun()); err != nil {
		_, ferr := s.FinishRun(ctx, false, rec.ReceivedAt)
		return id, errors.Join(err, ferr)
	}
	werr := s.Write(ctx, listings...)
	_, ferr := s.FinishRun(ctx, false, rec.ReceivedAt)
	return id, errors.Join(werr, ferr)
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}
