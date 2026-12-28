// Package timing implementa ports.Clock y ports.Sleeper reales.
package timing

import (
	"context"
	"time"
)

// System es el reloj/sleeper real.
type System struct{}

// Now implementa ports.Clock.
func (System) Now() time.Time { return time.Now() }

// Sleep implementa ports.Sleeper respetando la cancelación del contexto.
func (System) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
