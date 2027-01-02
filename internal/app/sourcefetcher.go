package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/ports"
)

// sourceFetcher baja cada página con el método que necesita su fuente
// (ports.SourcePolicy.Fetcher). Cada método se arma recién con el primer
// pedido que lo usa: Chrome no arranca si ninguna fuente lo pide.
type sourceFetcher struct {
	sources ports.SourceCatalog
	open    func(name string) (ports.Fetcher, error)

	mu     sync.Mutex
	opened map[string]ports.Fetcher
	used   map[string]bool
	closed bool
}

var _ ports.Fetcher = (*sourceFetcher)(nil)

var errFetcherClosed = errors.New("el método de descarga ya se cerró")

// newSourceFetcher arma el método elegido en la configuración o, si no se
// eligió ninguno, el que corresponde a cada fuente.
func newSourceFetcher(cfg config.FetcherConfig, sources ports.SourceCatalog) (ports.Fetcher, error) {
	def, err := NewFetcher(cfg)
	if err != nil || cfg.Name != "" {
		return def, err
	}
	for _, s := range sources.All() {
		if _, err := lookupFetcher(s.Policy().Fetcher); err != nil {
			return nil, errors.Join(fmt.Errorf("fuente %s: %w", s.Info().ID, err), def.Close())
		}
	}
	return &sourceFetcher{
		sources: sources,
		opened:  map[string]ports.Fetcher{DefaultFetcher: def},
		used:    map[string]bool{},
		open: func(name string) (ports.Fetcher, error) {
			c := cfg
			c.Name = name
			return NewFetcher(c)
		},
	}, nil
}

// Name implementa ports.Fetcher: los métodos que se usaron ("http",
// "browser+http") o, antes del primer pedido, el de siempre.
func (f *sourceFetcher) Name() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.used) == 0 {
		return DefaultFetcher
	}
	return strings.Join(slices.Sorted(maps.Keys(f.used)), "+")
}

// Fetch implementa ports.Fetcher.
func (f *sourceFetcher) Fetch(ctx context.Context, req ports.FetchRequest) (*ports.FetchResponse, error) {
	t, err := f.forURL(req.URL)
	if err != nil {
		return nil, err
	}
	return t.Fetch(ctx, req)
}

func (f *sourceFetcher) forURL(rawURL string) (ports.Fetcher, error) {
	name := DefaultFetcher
	if s, ok := f.sources.ByURL(rawURL); ok {
		if n := s.Policy().Fetcher; n != "" {
			name = n
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, errFetcherClosed
	}
	if t, ok := f.opened[name]; ok {
		f.used[name] = true
		return t, nil
	}
	t, err := f.open(name)
	if err != nil {
		return nil, fmt.Errorf("método de descarga %s: %w", name, err)
	}
	f.opened[name], f.used[name] = t, true
	return t, nil
}

// Close implementa ports.Fetcher.
func (f *sourceFetcher) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	var err error
	for _, t := range f.opened {
		err = errors.Join(err, t.Close())
	}
	f.opened = nil
	return err
}
