// Package ratelimit implementa ports.RateLimiter con espera aleatoria (jitter)
// entre requests: un intervalo uniforme en [Min, Max] desde el request anterior.
package ratelimit

import (
	"context"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Jitter espacia los requests con un delay aleatorio entre Min y Max.
// El primer request no espera.
type Jitter struct {
	Min, Max time.Duration
	Clock    ports.Clock
	Sleeper  ports.Sleeper
	Rand     func() float64 // [0,1); inyectable para tests

	mu   sync.Mutex
	last time.Time
}

var _ ports.RateLimiter = (*Jitter)(nil)

// NewJitter crea el limitador.
func NewJitter(min, max time.Duration, clock ports.Clock, sleeper ports.Sleeper) *Jitter {
	if max < min {
		max = min
	}
	return &Jitter{Min: min, Max: max, Clock: clock, Sleeper: sleeper, Rand: rand.Float64}
}

// Next devuelve el próximo intervalo a respetar.
func (j *Jitter) Next() time.Duration {
	if j.Max <= j.Min {
		return j.Min
	}
	return j.Min + time.Duration(j.Rand()*float64(j.Max-j.Min))
}

// Wait implementa ports.RateLimiter.
func (j *Jitter) Wait(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.last.IsZero() {
		wait := j.Next() - j.Clock.Now().Sub(j.last)
		if err := j.Sleeper.Sleep(ctx, wait); err != nil {
			return err
		}
	}
	j.last = j.Clock.Now()
	return ctx.Err()
}

// None no espera nunca (tests / fixtures).
type None struct{}

// Wait implementa ports.RateLimiter.
func (None) Wait(ctx context.Context) error { return ctx.Err() }
