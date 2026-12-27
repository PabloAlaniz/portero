package pgstore

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// migrationsFS tiene las migraciones numeradas (0001_nombre.sql, ...). Se
// aplican en orden, una vez cada una y cada una en su transacción.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// migrationLockID serializa las migraciones entre procesos (advisory lock):
// dos `serve` que arrancan juntos no aplican la misma migración dos veces.
const migrationLockID = 7_201_026_001

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, err
	}
	out := make([]migration, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		num, _, ok := strings.Cut(name, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || !strings.HasSuffix(name, ".sql") {
			return nil, fmt.Errorf("migración con nombre inválido: %s (usá 0001_nombre.sql)", name)
		}
		b, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migraciones no correlativas: se esperaba la %d y está %s", i+1, m.name)
		}
	}
	return out, nil
}

// Migrate aplica las migraciones pendientes y devuelve cuántas aplicó.
func (d *DB) Migrate(ctx context.Context) (int, error) {
	ms, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLockID); err != nil {
		return 0, fmt.Errorf("tomando el lock de migraciones: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrationLockID) }()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TIMESTAMPTZ NOT NULL)`); err != nil {
		return 0, fmt.Errorf("creando schema_migrations: %w", err)
	}
	var cur int
	if err := conn.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&cur); err != nil {
		return 0, err
	}
	if cur > len(ms) {
		return 0, fmt.Errorf("la base está en la migración %d y este binario conoce hasta la %d: actualizá portero", cur, len(ms))
	}
	applied := 0
	for _, m := range ms[cur:] {
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES ($1, $2, $3)`,
				m.version, m.name, d.now().UTC())
			return err
		})
		if err != nil {
			return applied, fmt.Errorf("migración %s: %w", m.name, err)
		}
		applied++
	}
	if _, err := retagAmenities(ctx, conn.Conn()); err != nil {
		return applied, err
	}
	return applied, nil
}

// SchemaVersion devuelve la última migración aplicada.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

// KnownMigrations devuelve cuántas migraciones trae este binario.
func KnownMigrations() int {
	ms, err := loadMigrations()
	if err != nil {
		return 0
	}
	return len(ms)
}
