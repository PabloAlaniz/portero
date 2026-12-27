package ports

import (
	"context"
	"time"
)

// RateLimiter espacia los pedidos a la fuente (con jitter). Wait bloquea hasta
// que se pueda hacer el próximo pedido o se cancele el contexto.
type RateLimiter interface {
	Wait(ctx context.Context) error
}

// Sleeper abstrae las esperas (backoff) para poder testear sin dormir.
type Sleeper interface {
	Sleep(ctx context.Context, d time.Duration) error
}

// Clock abstrae la hora actual.
type Clock interface {
	Now() time.Time
}
