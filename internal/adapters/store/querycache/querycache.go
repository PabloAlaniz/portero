// Package querycache guarda por un rato corto el resultado de las consultas
// agregadas de la web (medianas, series, facetas, conteos).
//
// Esas consultas recorren todos los avisos del filtro y su resultado es el
// mismo para cualquier visitante: sin caché, cada carga de la portada o de
// una página de barrio las recalcula enteras. Los listados paginados, la
// ficha de un aviso y los cambios recientes no pasan por acá.
package querycache

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// DefaultTTL es cuánto vale una respuesta guardada. Los datos cambian con
// cada corrida o aporte, que tardan minutos: dos minutos de atraso no se
// notan y absorben las visitas seguidas.
const DefaultTTL = 2 * time.Minute

// maxEntries acota la memoria: cada combinación de filtros es una entrada.
const maxEntries = 512

// Cache decora un ports.ListingQuery. Los valores devueltos se comparten
// entre pedidos: quien los recibe no debe modificarlos.
type Cache struct {
	ports.ListingQuery
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	entries map[string]entry
	flight  singleflight.Group
}

type entry struct {
	value   any
	expires time.Time
}

// New envuelve q. ttl <= 0 usa DefaultTTL; now nil usa time.Now.
func New(q ports.ListingQuery, ttl time.Duration, now func() time.Time) *Cache {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Cache{ListingQuery: q, ttl: ttl, now: now, entries: map[string]entry{}}
}

var _ ports.ListingQuery = (*Cache)(nil)

// cacheKey arma la clave de una consulta. Los instantes que solo marcan "ahora"
// no entran: dentro del TTL no cambian el resultado.
func cacheKey(method string, args ...any) string {
	b, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return method + string(b)
}

func (c *Cache) lookup(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !c.now().Before(e.expires) {
		return nil, false
	}
	return e.value, true
}

func (c *Cache) store(key string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxEntries {
		now := c.now()
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxEntries {
			clear(c.entries)
		}
	}
	c.entries[key] = entry{value: v, expires: c.now().Add(c.ttl)}
}

// load devuelve la respuesta guardada o la calcula una sola vez aunque
// lleguen varios pedidos iguales a la vez. Los errores no se guardan.
func load[T any](ctx context.Context, c *Cache, key string, fn func(context.Context) (T, error)) (T, error) {
	if key == "" {
		return fn(ctx)
	}
	if v, ok := c.lookup(key); ok {
		return v.(T), nil
	}
	// La consulta compartida no depende del pedido que la disparó: si ese
	// visitante se va, los demás igual reciben el resultado.
	v, err, _ := c.flight.Do(key, func() (any, error) {
		out, err := fn(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		c.store(key, out)
		return out, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}

// FilterStats implementa ports.ListingQuery.
func (c *Cache) FilterStats(ctx context.Context, f domain.ListingFilter) ([]domain.FilterStats, error) {
	return load(ctx, c, cacheKey("FilterStats", f), func(ctx context.Context) ([]domain.FilterStats, error) {
		return c.ListingQuery.FilterStats(ctx, f)
	})
}

// Series implementa ports.ListingQuery.
func (c *Cache) Series(ctx context.Context, f domain.ListingFilter, cur domain.Currency, weeks int, now time.Time) (domain.Series, error) {
	return load(ctx, c, cacheKey("Series", f, cur, weeks), func(ctx context.Context) (domain.Series, error) {
		return c.ListingQuery.Series(ctx, f, cur, weeks, now)
	})
}

// CurrencyShare implementa ports.ListingQuery.
func (c *Cache) CurrencyShare(ctx context.Context, f domain.ListingFilter, weeks int, now time.Time) ([]domain.CurrencySharePoint, error) {
	return load(ctx, c, cacheKey("CurrencyShare", f, weeks), func(ctx context.Context) ([]domain.CurrencySharePoint, error) {
		return c.ListingQuery.CurrencyShare(ctx, f, weeks, now)
	})
}

// CountSeries implementa ports.ListingQuery.
func (c *Cache) CountSeries(ctx context.Context, src domain.SourceID, location, propertyType string, since time.Time) (map[domain.Operation][]domain.CountPoint, error) {
	// since es "ahora menos el período": al día alcanza para distinguir períodos.
	key := cacheKey("CountSeries", src, location, propertyType, since.UTC().Format(time.DateOnly))
	return load(ctx, c, key, func(ctx context.Context) (map[domain.Operation][]domain.CountPoint, error) {
		return c.ListingQuery.CountSeries(ctx, src, location, propertyType, since)
	})
}

// LatestCounts implementa ports.ListingQuery.
func (c *Cache) LatestCounts(ctx context.Context, src domain.SourceID, location string, now time.Time) ([]domain.CountSummary, error) {
	return load(ctx, c, cacheKey("LatestCounts", src, location), func(ctx context.Context) ([]domain.CountSummary, error) {
		return c.ListingQuery.LatestCounts(ctx, src, location, now)
	})
}

// CoveredNeighborhoods implementa ports.ListingQuery.
func (c *Cache) CoveredNeighborhoods(ctx context.Context, op domain.Operation) (int, error) {
	return load(ctx, c, cacheKey("CoveredNeighborhoods", op), func(ctx context.Context) (int, error) {
		return c.ListingQuery.CoveredNeighborhoods(ctx, op)
	})
}

type topViewed struct {
	rows []domain.ListingRow
	base int
}

// TopViewed implementa ports.ListingQuery.
func (c *Cache) TopViewed(ctx context.Context, f domain.ListingFilter, limit int) ([]domain.ListingRow, int, error) {
	v, err := load(ctx, c, cacheKey("TopViewed", f, limit), func(ctx context.Context) (topViewed, error) {
		rows, base, err := c.ListingQuery.TopViewed(ctx, f, limit)
		return topViewed{rows, base}, err
	})
	return v.rows, v.base, err
}

// Facets implementa ports.ListingQuery.
func (c *Cache) Facets(ctx context.Context, op domain.Operation) (domain.Facets, error) {
	return load(ctx, c, cacheKey("Facets", op), func(ctx context.Context) (domain.Facets, error) {
		return c.ListingQuery.Facets(ctx, op)
	})
}

// Neighborhoods implementa ports.ListingQuery.
func (c *Cache) Neighborhoods(ctx context.Context) ([]domain.NeighborhoodCount, error) {
	return load(ctx, c, cacheKey("Neighborhoods"), func(ctx context.Context) ([]domain.NeighborhoodCount, error) {
		return c.ListingQuery.Neighborhoods(ctx)
	})
}

// FreshnessTTL es cuánto vale el informe de zonas: recorre todos los avisos
// activos y cambia de a poco.
const FreshnessTTL = 10 * time.Minute

// Freshness decora un ports.FreshnessQuery. El informe guardado se comparte
// entre pedidos: quien lo recibe no debe modificarlo.
type Freshness struct {
	q ports.FreshnessQuery
	c *Cache
}

var _ ports.FreshnessQuery = (*Freshness)(nil)

// NewFreshness envuelve q. ttl <= 0 usa FreshnessTTL; now nil usa time.Now.
func NewFreshness(q ports.FreshnessQuery, ttl time.Duration, now func() time.Time) *Freshness {
	if ttl <= 0 {
		ttl = FreshnessTTL
	}
	return &Freshness{q: q, c: New(nil, ttl, now)}
}

// Freshness implementa ports.FreshnessQuery.
func (f *Freshness) Freshness(ctx context.Context, now time.Time) (domain.FreshnessReport, error) {
	return load(ctx, f.c, "Freshness", func(ctx context.Context) (domain.FreshnessReport, error) {
		return f.q.Freshness(ctx, now)
	})
}
