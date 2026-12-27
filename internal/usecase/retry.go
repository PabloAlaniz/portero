package usecase

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// RetryPolicy configura los reintentos con backoff exponencial y jitter.
type RetryPolicy struct {
	MaxAttempts int           // intentos totales (>=1)
	BaseDelay   time.Duration // espera antes del 2do intento
	MaxDelay    time.Duration
	// ChallengeDelay es la espera base cuando el error es un challenge
	// anti-bot (conviene esperar bastante más que ante un 5xx).
	ChallengeDelay time.Duration
}

// DefaultRetryPolicy son valores conservadores.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 3, BaseDelay: 3 * time.Second, MaxDelay: 2 * time.Minute, ChallengeDelay: 20 * time.Second}
}

func (p RetryPolicy) delay(attempt int, err error) time.Duration {
	base := p.BaseDelay
	if ports.IsChallenge(err) && p.ChallengeDelay > 0 {
		base = p.ChallengeDelay
	}
	d := base << (attempt - 1)
	if p.MaxDelay > 0 && d > p.MaxDelay {
		d = p.MaxDelay
	}
	if d <= 0 {
		return 0
	}
	// jitter ±25 %
	j := time.Duration(rand.Int64N(int64(d)/2+1)) - d/4
	return d + j
}

// retryable decide si un error amerita reintento.
func retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if ports.IsChallenge(err) {
		return true
	}
	var se *ports.StatusError
	if errors.As(err, &se) {
		return se.Retryable()
	}
	if errors.Is(err, ports.ErrNoData) || errors.Is(err, ErrRedirected) {
		return false
	}
	// errores de red genéricos
	return true
}

func withRetry[T any](ctx context.Context, p RetryPolicy, s ports.Sleeper, log *slog.Logger, m *Metrics, op string, fn func() (T, error)) (T, error) {
	var zero T
	attempts := p.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 1; i <= attempts; i++ {
		v, err := fn()
		if err == nil {
			return v, nil
		}
		lastErr = err
		if !retryable(err) || i == attempts {
			break
		}
		d := p.delay(i, err)
		m.retried()
		log.Warn("reintentando", "op", op, "intento", i, "espera", d.Round(time.Millisecond), "err", err)
		if serr := s.Sleep(ctx, d); serr != nil {
			return zero, serr
		}
	}
	return zero, lastErr
}
