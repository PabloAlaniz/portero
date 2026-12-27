package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var (
	_ ports.UserRepo        = (*DB)(nil)
	_ ports.SessionRepo     = (*DB)(nil)
	_ ports.SavedSearchRepo = (*DB)(nil)
)

const userCols = `id, email, name, role, created_at, disabled_at`

func scanUser(row pgx.Row, extra ...any) (domain.User, error) {
	var u domain.User
	var role string
	dst := append([]any{&u.ID, &u.Email, &u.Name, &role, &u.CreatedAt, &u.DisabledAt}, extra...)
	if err := row.Scan(dst...); err != nil {
		return u, err
	}
	u.Role, u.CreatedAt = domain.Role(role), u.CreatedAt.UTC()
	return u, nil
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// CreateUser implementa ports.UserRepo.
func (d *DB) CreateUser(ctx context.Context, u domain.User, hash string) (domain.User, error) {
	out, err := scanUser(d.pool.QueryRow(ctx, `INSERT INTO users(email, name, password_hash, role, created_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+userCols, u.Email, u.Name, hash, string(u.Role), u.CreatedAt.UTC()))
	if isUniqueViolation(err) {
		return out, fmt.Errorf("%w: el usuario %s", ports.ErrConflict, u.Email)
	}
	return out, err
}

// UserByEmail implementa ports.UserRepo.
func (d *DB) UserByEmail(ctx context.Context, email string) (domain.User, string, bool, error) {
	var hash string
	u, err := scanUser(d.pool.QueryRow(ctx, `SELECT `+userCols+`, password_hash FROM users WHERE email=$1`, email), &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, "", false, nil
	}
	return u, hash, err == nil, err
}

// Users implementa ports.UserRepo.
func (d *DB) Users(ctx context.Context) ([]domain.User, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func affectedOne(tag pgconn.CommandTag, err error, what string) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("no existe %s", what)
	}
	return nil
}

// SetPassword implementa ports.UserRepo.
func (d *DB) SetPassword(ctx context.Context, userID int64, hash string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, userID, hash)
	return affectedOne(tag, err, "el usuario")
}

// SetDisabled implementa ports.UserRepo.
func (d *DB) SetDisabled(ctx context.Context, userID int64, disabled bool, at time.Time) error {
	var ts *time.Time
	if disabled {
		u := at.UTC()
		ts = &u
	}
	tag, err := d.pool.Exec(ctx, `UPDATE users SET disabled_at=$2 WHERE id=$1`, userID, ts)
	return affectedOne(tag, err, "el usuario")
}

// SetRole implementa ports.UserRepo.
func (d *DB) SetRole(ctx context.Context, userID int64, role domain.Role) error {
	tag, err := d.pool.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, userID, string(role))
	return affectedOne(tag, err, "el usuario")
}

// CreateSession implementa ports.SessionRepo.
func (d *DB) CreateSession(ctx context.Context, tokenHash []byte, s domain.Session, ua string) error {
	if len(ua) > 300 {
		ua = ua[:300]
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO sessions(token_hash, user_id, csrf, user_agent, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, tokenHash, s.UserID, s.CSRF, ua, s.CreatedAt.UTC(), s.ExpiresAt.UTC())
	return err
}

// SessionUser implementa ports.SessionRepo.
func (d *DB) SessionUser(ctx context.Context, tokenHash []byte, now time.Time) (domain.Session, domain.User, bool, error) {
	var s domain.Session
	u, err := scanUser(d.pool.QueryRow(ctx, `SELECT u.id, u.email, u.name, u.role, u.created_at, u.disabled_at,
			s.user_id, s.csrf, s.created_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash=$1 AND s.expires_at > $2 AND u.disabled_at IS NULL`, tokenHash, now.UTC()),
		&s.UserID, &s.CSRF, &s.CreatedAt, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, u, false, nil
	}
	return s, u, err == nil, err
}

// DeleteSession implementa ports.SessionRepo.
func (d *DB) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, tokenHash)
	return err
}

// DeleteUserSessions implementa ports.SessionRepo.
func (d *DB) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, userID)
	return err
}

// PurgeSessions implementa ports.SessionRepo.
func (d *DB) PurgeSessions(ctx context.Context, now time.Time) (int, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now.UTC())
	return int(tag.RowsAffected()), err
}

// CreateSearch implementa ports.SavedSearchRepo.
func (d *DB) CreateSearch(ctx context.Context, s domain.SavedSearch) (int64, error) {
	f, err := json.Marshal(s.Filter)
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.pool.QueryRow(ctx, `INSERT INTO saved_searches(user_id, name, filter, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4) RETURNING id`, s.UserID, s.Name, f, s.CreatedAt.UTC()).Scan(&id)
	return id, err
}

// UpdateSearch implementa ports.SavedSearchRepo.
func (d *DB) UpdateSearch(ctx context.Context, s domain.SavedSearch) error {
	f, err := json.Marshal(s.Filter)
	if err != nil {
		return err
	}
	tag, err := d.pool.Exec(ctx, `UPDATE saved_searches SET name=$3, filter=$4, updated_at=$5
		WHERE id=$1 AND user_id=$2`, s.ID, s.UserID, s.Name, f, s.UpdatedAt.UTC())
	return affectedOne(tag, err, "la búsqueda")
}

// DeleteSearch implementa ports.SavedSearchRepo.
func (d *DB) DeleteSearch(ctx context.Context, userID, id int64) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM saved_searches WHERE id=$1 AND user_id=$2`, id, userID)
	return affectedOne(tag, err, "la búsqueda")
}

const searchCols = `id, user_id, name, filter, created_at, updated_at`

func scanSearch(row pgx.Row) (domain.SavedSearch, error) {
	var s domain.SavedSearch
	var f []byte
	if err := row.Scan(&s.ID, &s.UserID, &s.Name, &f, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return s, err
	}
	s.CreatedAt, s.UpdatedAt = s.CreatedAt.UTC(), s.UpdatedAt.UTC()
	return s, json.Unmarshal(f, &s.Filter)
}

// Search implementa ports.SavedSearchRepo.
func (d *DB) Search(ctx context.Context, userID, id int64) (domain.SavedSearch, bool, error) {
	s, err := scanSearch(d.pool.QueryRow(ctx, `SELECT `+searchCols+` FROM saved_searches WHERE id=$1 AND user_id=$2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

// Searches implementa ports.SavedSearchRepo.
func (d *DB) Searches(ctx context.Context, userID int64) ([]domain.SavedSearch, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+searchCols+` FROM saved_searches WHERE user_id=$1 ORDER BY name, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SavedSearch
	for rows.Next() {
		s, err := scanSearch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
