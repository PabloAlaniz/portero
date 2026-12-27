// Package observe decora el transporte y las esperas para mostrar en vivo
// qué está haciendo una búsqueda (qué URL se pide, cuánto tardó, cuánto se
// espera hasta el próximo pedido). No cambia el comportamiento: solo avisa.
package observe

import (
	"context"
	"errors"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// FetchEvent es un pedido a la fuente: uno al empezar (Done=false) y otro al
// terminar (Done=true, con Status, Took y Err).
type FetchEvent struct {
	URL    string
	Done   bool
	Status int
	Took   time.Duration
	Err    error
}

type fetcher struct {
	ports.Fetcher
	fn  func(FetchEvent)
	now func() time.Time
}

// Fetcher envuelve f y llama fn antes y después de cada pedido.
func Fetcher(f ports.Fetcher, fn func(FetchEvent)) ports.Fetcher {
	return fetcher{Fetcher: f, fn: fn, now: time.Now}
}

func (f fetcher) Fetch(ctx context.Context, req ports.FetchRequest) (*ports.FetchResponse, error) {
	f.fn(FetchEvent{URL: req.URL})
	start := f.now()
	resp, err := f.Fetcher.Fetch(ctx, req)
	ev := FetchEvent{URL: req.URL, Done: true, Took: f.now().Sub(start), Err: err}
	if resp != nil {
		ev.Status = resp.StatusCode
	}
	var se *ports.StatusError
	var ce *ports.ChallengeError
	switch {
	case ev.Status != 0:
	case errors.As(err, &se):
		ev.Status = se.StatusCode
	case errors.As(err, &ce):
		ev.Status = ce.StatusCode
	}
	f.fn(ev)
	return resp, err
}

type sleeper struct {
	ports.Sleeper
	fn func(time.Duration)
}

// Sleeper envuelve s y llama fn antes de cada espera de más de 0: cubre la
// pausa de cortesía entre pedidos y las esperas de reintento.
func Sleeper(s ports.Sleeper, fn func(time.Duration)) ports.Sleeper {
	return sleeper{Sleeper: s, fn: fn}
}

func (s sleeper) Sleep(ctx context.Context, d time.Duration) error {
	if d > 0 {
		s.fn(d)
	}
	return s.Sleeper.Sleep(ctx, d)
}
