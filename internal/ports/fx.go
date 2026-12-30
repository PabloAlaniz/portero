package ports

import (
	"context"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ExchangeRateSource consulta la última cotización publicada del dólar oficial.
type ExchangeRateSource interface {
	OfficialRate(ctx context.Context) (domain.ExchangeRate, error)
}

// ExchangeRateRepo guarda las cotizaciones, una por día.
type ExchangeRateRepo interface {
	SaveExchangeRate(ctx context.Context, r domain.ExchangeRate) error
	// ExchangeRate devuelve la cotización más reciente (ok=false si no hay).
	ExchangeRate(ctx context.Context) (r domain.ExchangeRate, ok bool, err error)
}
