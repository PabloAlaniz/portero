package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.ExchangeRateRepo = (*DB)(nil)

// usdRateExpr son los pesos por dólar de la última cotización guardada o, si no
// hay ninguna, los de referencia. No depende de la fila: Postgres la resuelve
// una vez por consulta.
var usdRateExpr = fmt.Sprintf(`COALESCE((SELECT ars_per_usd FROM fx_rates ORDER BY day DESC LIMIT 1), %v)`,
	domain.DefaultFXRate)

// priceARSExpr es el precio del aviso en pesos, para comparar avisos en
// distinta moneda.
var priceARSExpr = `(` + priceExpr + ` * CASE l.currency WHEN 'USD' THEN ` + usdRateExpr + ` ELSE 1 END)`

// SaveExchangeRate implementa ports.ExchangeRateRepo.
func (d *DB) SaveExchangeRate(ctx context.Context, r domain.ExchangeRate) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO fx_rates(day, ars_per_usd, source, fetched_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (day) DO UPDATE SET ars_per_usd = excluded.ars_per_usd, source = excluded.source, fetched_at = excluded.fetched_at`,
		r.Day, r.ARSPerUSD, r.Source, r.FetchedAt.UTC())
	return err
}

// ExchangeRate implementa ports.ExchangeRateRepo.
func (d *DB) ExchangeRate(ctx context.Context) (domain.ExchangeRate, bool, error) {
	var r domain.ExchangeRate
	err := d.pool.QueryRow(ctx, `SELECT day, ars_per_usd, source, fetched_at FROM fx_rates ORDER BY day DESC LIMIT 1`).
		Scan(&r.Day, &r.ARSPerUSD, &r.Source, &r.FetchedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}
