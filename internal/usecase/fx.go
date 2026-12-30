package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// fxCheckEvery es cada cuánto se mira si ya se consultó la cotización de hoy.
// Si ya se consultó no sale ningún pedido; si falló, es el reintento.
const fxCheckEvery = time.Hour

// argentina es la hora oficial (UTC-3 fijo, sin horario de verano).
var argentina = time.FixedZone("ART", -3*60*60)

// ExchangeRates mantiene al día la cotización del dólar oficial con una
// consulta por día. La fecha de la última consulta sale de la base, así que
// reiniciar el servidor no la repite.
type ExchangeRates struct {
	d    Deps
	src  ports.ExchangeRateSource
	repo ports.ExchangeRateRepo
}

// NewExchangeRates construye el caso de uso.
func NewExchangeRates(d Deps, src ports.ExchangeRateSource, repo ports.ExchangeRateRepo) *ExchangeRates {
	return &ExchangeRates{d: d, src: src, repo: repo}
}

// Refresh consulta la cotización si todavía no se consultó hoy. updated dice
// si hubo consulta. Ante un error queda vigente la última guardada.
func (e *ExchangeRates) Refresh(ctx context.Context) (r domain.ExchangeRate, updated bool, err error) {
	now := e.d.Clock.Now()
	last, ok, err := e.repo.ExchangeRate(ctx)
	if err != nil {
		return last, false, err
	}
	if ok && sameDay(last.FetchedAt, now) {
		return last, false, nil
	}
	r, err = e.src.OfficialRate(ctx)
	if err != nil {
		return last, false, fmt.Errorf("consultando el dólar oficial: %w", err)
	}
	r.FetchedAt = now
	return r, true, e.repo.SaveExchangeRate(ctx, r)
}

func sameDay(a, b time.Time) bool {
	return a.In(argentina).Format(time.DateOnly) == b.In(argentina).Format(time.DateOnly)
}

// Run mantiene la cotización al día hasta que se cancele ctx.
func (e *ExchangeRates) Run(ctx context.Context) error {
	log := e.d.logger().With("job", "dolar-oficial")
	for {
		r, updated, err := e.Refresh(ctx)
		switch {
		case ctx.Err() != nil:
			return nil //nolint:nilerr // apagado: la consulta cortada no es una falla
		case err != nil:
			log.Warn("dólar oficial: sigue la última cotización guardada", "error", err)
		case updated:
			log.Info("dólar oficial actualizado", "pesos", r.ARSPerUSD, "dia", r.Day.Format(time.DateOnly), "fuente", r.Source)
		}
		if err := e.d.Sleeper.Sleep(ctx, fxCheckEvery); err != nil {
			return nil //nolint:nilerr // apagado
		}
	}
}
