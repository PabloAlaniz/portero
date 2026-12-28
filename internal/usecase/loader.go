package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// ErrRedirected indica que la fuente redirigió a otra búsqueda (algunos sitios,
// ante un filtro inválido, no dan 404: redirigen a una búsqueda más amplia).
var ErrRedirected = errors.New("la fuente redirigió a otra búsqueda")

// ParseError indica que la página llegó bien pero el parser no pudo leerla.
type ParseError struct {
	What string // "listado" | "ficha"
	URL  string
	Err  error
}

func (e *ParseError) Error() string {
	return "parseando " + e.What + " " + e.URL + ": " + e.Err.Error()
}
func (e *ParseError) Unwrap() error { return e.Err }

// Deps agrupa los puertos que usan los casos de uso.
type Deps struct {
	Fetcher ports.Fetcher
	// Sources son las fuentes de avisos: cada búsqueda elige la suya
	// (SearchQuery.Source) y cada ficha se resuelve por su URL.
	Sources ports.SourceCatalog
	Limiter ports.RateLimiter
	Sleeper ports.Sleeper
	Clock   ports.Clock
	Retry   RetryPolicy
	Logger  *slog.Logger
	// Metrics es opcional: si es nil no se cuenta nada.
	Metrics *Metrics
}

func (d Deps) logger() *slog.Logger {
	if d.Logger == nil {
		return slog.Default()
	}
	return d.Logger
}

// pageLoader combina rate limiting, fetch, verificación de redirección,
// parseo y reintentos. Es un servicio interno de la capa de aplicación.
type pageLoader struct{ d Deps }

func (l pageLoader) fetch(ctx context.Context, src ports.Source, rawURL, referer string) (*ports.FetchResponse, error) {
	if err := l.d.Limiter.Wait(ctx); err != nil {
		return nil, err
	}
	resp, err := l.d.Fetcher.Fetch(ctx, ports.FetchRequest{URL: rawURL, Referer: referer})
	l.d.Metrics.fetched(resp, err)
	if err != nil {
		return nil, err
	}
	if bd, ok := src.(ports.BlockDetector); ok && resp.FinalURL != rawURL {
		if reason, blocked := bd.Blocked(resp.FinalURL); blocked {
			return nil, &ports.ChallengeError{URL: rawURL, StatusCode: resp.StatusCode, Provider: string(src.Info().ID), Reason: reason}
		}
	}
	if redirected(src, rawURL, resp.FinalURL) {
		return nil, fmt.Errorf("%w: pedí %s y obtuve %s", ErrRedirected, rawURL, resp.FinalURL)
	}
	return resp, nil
}

func (l pageLoader) loadListingPage(ctx context.Context, src ports.Source, rawURL string) (domain.SearchResultPage, error) {
	return withRetry(ctx, l.d.Retry, l.d.Sleeper, l.d.logger(), l.d.Metrics, "listado", func() (domain.SearchResultPage, error) {
		resp, err := l.fetch(ctx, src, rawURL, "")
		if err != nil {
			return domain.SearchResultPage{}, err
		}
		page, err := src.ParseListingPage(resp.Body, rawURL)
		if err != nil {
			return domain.SearchResultPage{}, &ParseError{What: "listado", URL: rawURL, Err: err}
		}
		now := l.d.Clock.Now()
		id := src.Info().ID
		for i := range page.Listings {
			page.Listings[i].Source = id
			page.Listings[i].ScrapedAt = now
			page.Listings[i].SearchURL = rawURL
		}
		l.d.Metrics.page(len(page.Listings), page.Fallback)
		if page.Fallback {
			l.d.logger().Warn("el parser principal no pudo leer la página; usé uno de respaldo (¿cambió el HTML de la fuente?)",
				"fuente", id, "url", rawURL, "parser", page.Parser)
		}
		l.d.logger().Info("página obtenida", "fuente", id, "url", rawURL, "avisos", len(page.Listings),
			"pagina", page.Paging.CurrentPage, "total_paginas", page.Paging.TotalPages, "total", page.Paging.Total,
			"parser", page.Parser, "fetcher", l.d.Fetcher.Name(), "ms", resp.Elapsed.Milliseconds())
		return page, nil
	})
}

func (l pageLoader) loadDetail(ctx context.Context, src ports.Source, rawURL string) (domain.Listing, error) {
	li, err := withRetry(ctx, l.d.Retry, l.d.Sleeper, l.d.logger(), l.d.Metrics, "ficha", func() (domain.Listing, error) {
		resp, err := l.fetch(ctx, src, rawURL, "")
		if err != nil {
			return domain.Listing{}, err
		}
		li, err := src.ParseDetail(resp.Body, rawURL)
		if err != nil {
			return domain.Listing{}, &ParseError{What: "ficha", URL: rawURL, Err: err}
		}
		li.Source = src.Info().ID
		li.ScrapedAt = l.d.Clock.Now()
		li.FillDaysOnline()
		return li, nil
	})
	l.d.Metrics.detail(err)
	return li, err
}

// redirected indica si el pedido terminó en otra página: otra ruta (sin
// contar la barra final), otra query (si la pedida tenía una; el orden de
// los parámetros no importa) o un sitio que no es de la fuente. Una ficha que
// redirige a su URL canónica (mismo id en la fuente) no cuenta.
func redirected(src ports.Source, requested, final string) bool {
	if final == "" || final == requested {
		return false
	}
	ru, err1 := url.Parse(requested)
	fu, err2 := url.Parse(final)
	if err1 != nil || err2 != nil {
		return false
	}
	if src != nil && fu.IsAbs() && !src.Owns(final) {
		return true
	}
	rp, fp := strings.TrimSuffix(ru.Path, "/"), strings.TrimSuffix(fu.Path, "/")
	if rp == fp && (ru.RawQuery == "" || ru.Query().Encode() == fu.Query().Encode()) {
		return false
	}
	if src != nil {
		if id, ok := src.ListingID(requested); ok {
			if fid, ok := src.ListingID(final); ok && fid == id {
				return false
			}
		}
	}
	return true
}

// source devuelve la fuente de una búsqueda o de un aviso (vacío = la fuente
// por defecto).
func (l pageLoader) source(id domain.SourceID) (ports.Source, error) {
	if l.d.Sources == nil {
		return nil, errors.New("no hay fuentes configuradas")
	}
	return l.d.Sources.Get(id)
}

// resolveListing interpreta lo que el usuario da para nombrar un aviso: una
// URL de ficha (la fuente sale de la URL), "fuente/id" o un id suelto de la
// fuente por defecto. Devuelve la fuente y la URL de la ficha.
func resolveListing(cat ports.SourceCatalog, s string) (ports.Source, string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, "", errors.New("falta la URL o el id del aviso")
	}
	if cat == nil {
		return nil, "", errors.New("no hay fuentes configuradas")
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "/") {
		src, ok := cat.ByURL(s)
		if !ok {
			return nil, "", fmt.Errorf("%w: ninguna fuente reconoce %q", domain.ErrInvalidRef, s)
		}
		u, err := src.DetailURL(s)
		return src, u, err
	}
	src, id := cat.Default(), s
	if ref, err := domain.ParseListingRef(s); err == nil {
		if src, err = cat.Get(ref.Source); err != nil {
			return nil, "", err
		}
		id = ref.ID
	}
	u, err := src.DetailURL(id)
	return src, u, err
}
