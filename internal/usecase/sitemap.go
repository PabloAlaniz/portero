package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// ErrNoPropertySitemaps indica que el índice no lista sitemaps de avisos
// (¿cambió la fuente?).
var ErrNoPropertySitemaps = errors.New("el índice no lista sitemaps de avisos")

// SitemapWatch lee el sitemap de avisos de una fuente que lo publica: unos
// pocos pedidos que dicen qué se publicó en la última semana. Es la parte
// barata que corre el servidor; precios y zonas llegan con los aportes.
type SitemapWatch struct {
	loader pageLoader
	src    ports.SitemapSource
	repo   ports.SitemapRepo
}

// NewSitemapWatch construye el caso de uso para la fuente src.
func NewSitemapWatch(d Deps, src ports.SitemapSource, repo ports.SitemapRepo) *SitemapWatch {
	return &SitemapWatch{loader: pageLoader{d: d}, src: src, repo: repo}
}

func (s *SitemapWatch) load(ctx context.Context, u string) (domain.Sitemap, error) {
	d := s.loader.d
	return withRetry(ctx, d.Retry, d.Sleeper, d.logger(), d.Metrics, "sitemap", func() (domain.Sitemap, error) {
		resp, err := s.loader.fetch(ctx, s.src, u, "")
		if err != nil {
			return domain.Sitemap{}, err
		}
		sm, err := s.src.ParseSitemap(resp.Body)
		if err != nil {
			return sm, &ParseError{What: "sitemap", URL: u, Err: err}
		}
		return sm, nil
	})
}

// RunOnce baja el índice y los sitemaps de avisos y guarda las entradas.
func (s *SitemapWatch) RunOnce(ctx context.Context) (domain.SitemapResult, error) {
	res := domain.SitemapResult{Source: s.src.Info().ID, At: s.loader.d.Clock.Now()}
	idx, err := s.load(ctx, s.src.SitemapIndexURL())
	if err != nil {
		return res, err
	}
	seen := map[string]bool{}
	var entries []domain.SitemapEntry
	for _, loc := range idx.Index {
		sm, err := s.load(ctx, loc)
		if err != nil {
			return res, fmt.Errorf("%s: %w", loc, err)
		}
		res.Files++
		for _, e := range sm.Entries {
			if e.Source == "" {
				e.Source = s.src.Info().ID
			}
			if k := (domain.ListingRef{Source: e.Source, ID: e.ID}).String(); !seen[k] {
				seen[k] = true
				entries = append(entries, e)
			}
		}
	}
	if res.Files == 0 {
		return res, ErrNoPropertySitemaps
	}
	res.Entries = len(entries)
	res.New, err = s.repo.SaveSitemap(context.WithoutCancel(ctx), entries, res)
	return res, err
}

// Run repite RunOnce cada every hasta que se cancele ctx. Un error se
// loguea y se reintenta en la próxima vuelta.
func (s *SitemapWatch) Run(ctx context.Context, every time.Duration) error {
	log := s.loader.d.logger().With("job", "sitemap", "fuente", s.src.Info().ID)
	for {
		res, err := s.RunOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return nil //nolint:nilerr // apagado: el error de la pasada cortada no es una falla
		case err != nil:
			log.Warn("sitemap: falló la pasada", "error", err)
		default:
			log.Info("sitemap leído", "archivos", res.Files, "avisos", res.Entries, "nuevos", res.New)
		}
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}
