// Package rotating es un decorador de ports.Fetcher que reparte los pedidos
// entre varios proxies: usa uno por vez y rota cuando la fuente responde con
// un challenge anti-bot o un 429 (y, opcionalmente, ante errores de red).
// No hace falta un port nuevo: para los casos de uso es un Fetcher más, y el
// reintento con backoff de la capa de aplicación vuelve a llamar y ya sale
// por el proxy siguiente.
package rotating

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Factory crea el fetcher concreto que sale por un proxy.
type Factory func(proxyURL string) (ports.Fetcher, error)

// Options configura la rotación.
type Options struct {
	// RotateOnNetworkError rota también ante errores de conexión (proxy caído).
	RotateOnNetworkError bool
	Logger               *slog.Logger
}

// Fetcher es el decorador.
type Fetcher struct {
	pool    *proxy.Pool
	factory Factory
	o       Options
	name    string

	mu      sync.Mutex
	clients map[string]ports.Fetcher
}

var _ ports.Fetcher = (*Fetcher)(nil)

// New crea el decorador. innerName es el nombre del fetcher concreto.
func New(innerName string, pool *proxy.Pool, f Factory, o Options) *Fetcher {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Fetcher{pool: pool, factory: f, o: o, name: innerName, clients: map[string]ports.Fetcher{}}
}

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return fmt.Sprintf("%s+proxies(%d)", f.name, f.pool.Len()) }

func (f *Fetcher) client(p string) (ports.Fetcher, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.clients[p]; ok {
		return c, nil
	}
	c, err := f.factory(p)
	if err != nil {
		return nil, fmt.Errorf("creando fetcher para %s: %w", proxy.Redact(p), err)
	}
	f.clients[p] = c
	return c, nil
}

// Fetch implementa ports.Fetcher.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	p := f.pool.Current()
	c, err := f.client(p)
	if err != nil {
		f.rotate(p, err)
		return nil, err
	}
	resp, err := c.Fetch(ctx, r)
	if err != nil && ctx.Err() == nil && f.shouldRotate(err) {
		f.rotate(p, err)
	}
	return resp, err
}

func (f *Fetcher) shouldRotate(err error) bool {
	if ports.IsChallenge(err) {
		return true
	}
	var se *ports.StatusError
	if errors.As(err, &se) {
		return se.StatusCode == http.StatusTooManyRequests || se.StatusCode == http.StatusForbidden
	}
	// errores del propio proxy (CONNECT rechazado, 407, SOCKS caído): siempre rotar
	if msg := strings.ToLower(err.Error()); strings.Contains(msg, "proxy") || strings.Contains(msg, "socks") || strings.Contains(msg, "tunnel") {
		return true
	}
	return f.o.RotateOnNetworkError
}

func (f *Fetcher) rotate(p string, cause error) {
	next := f.pool.Fail(p)
	if next != p {
		f.o.Logger.Warn("roto proxy", "de", proxy.Redact(p), "a", proxy.Redact(next), "motivo", cause.Error())
	}
}

// Close cierra todos los fetchers creados.
func (f *Fetcher) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var errs []error
	for _, c := range f.clients {
		errs = append(errs, c.Close())
	}
	f.clients = map[string]ports.Fetcher{}
	return errors.Join(errs...)
}
