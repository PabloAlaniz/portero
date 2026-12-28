// Package pgstore persiste avisos, historial de precios y corridas en
// Postgres (driver pgx). Es el equivalente de sqlitestore para el servidor:
// varios workers comparten un pool de conexiones, y cada uno abre su propia
// sesión de exportación (Store) con su corrida en curso.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DB es la conexión compartida (pool) a la base.
type DB struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// Connect abre el pool, verifica la conexión y aplica las migraciones
// pendientes.
func Connect(ctx context.Context, dsn string) (*DB, error) {
	d, err := ConnectNoMigrate(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if _, err := d.Migrate(ctx); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// ConnectNoMigrate abre el pool sin tocar el esquema (portero migrate --status).
func ConnectNoMigrate(ctx context.Context, dsn string) (*DB, error) {
	if dsn == "" {
		return nil, errors.New("postgres necesita una URL de conexión: --out postgres://… o PORTERO_DATABASE_URL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// El error de pgx puede incluir la contraseña: no lo propagamos tal cual.
		return nil, errors.New("URL de postgres inválida (formato: postgres://usuario:clave@host:5432/base)")
	}
	// Ninguna consulta (p. ej. un filtro pesado desde la web pública) puede
	// tener ocupada una conexión más de 10 s. Las migraciones lo desactivan.
	if _, set := cfg.ConnConfig.RuntimeParams["statement_timeout"]; !set {
		cfg.ConnConfig.RuntimeParams["statement_timeout"] = "10s"
	}
	// Sin JIT: las consultas agregadas de la web tienen planes "caros" que lo
	// disparan, y compilar tarda más que lo que ahorra (la mitad del tiempo
	// de una serie semanal sobre decenas de miles de avisos).
	if _, set := cfg.ConnConfig.RuntimeParams["jit"]; !set {
		cfg.ConnConfig.RuntimeParams["jit"] = "off"
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("abriendo el pool de postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("conectando a postgres en %s: %w", cfg.ConnConfig.Host, err)
	}
	return &DB{pool: pool, now: time.Now}, nil
}

// Pool expone el pool (consultas ad hoc, tests).
func (d *DB) Pool() *pgxpool.Pool { return d.pool }

// Ping verifica la conexión (healthcheck).
func (d *DB) Ping(ctx context.Context) error { return d.pool.Ping(ctx) }

// Close cierra el pool.
func (d *DB) Close() { d.pool.Close() }
