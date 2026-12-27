package usecase_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type memSitemap struct {
	entries []domain.SitemapEntry
	res     domain.SitemapResult
}

func (m *memSitemap) SaveSitemap(_ context.Context, es []domain.SitemapEntry, res domain.SitemapResult) (int, error) {
	m.entries, m.res = es, res
	return len(es) - 1, nil // finge que uno ya estaba
}

const smBase = "https://www.portal.test"

func smIndex(files ...string) string {
	var b strings.Builder
	b.WriteString(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, f := range files {
		b.WriteString("<sitemap><loc>" + smBase + "/" + f + "</loc></sitemap>")
	}
	return b.String() + "</sitemapindex>"
}

func smURLs(ids ...string) string {
	var b strings.Builder
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, id := range ids {
		b.WriteString("<url><loc>" + smBase + "/propiedades/clasificado/x-" + id + ".html</loc><lastmod>2026-11-05</lastmod></url>")
	}
	return b.String() + "</urlset>"
}

func smSite(pages map[string]string) func(string, int) (*ports.FetchResponse, error) {
	return func(u string, _ int) (*ports.FetchResponse, error) {
		body, ok := pages[strings.TrimPrefix(u, smBase)]
		if !ok {
			return nil, &ports.StatusError{URL: u, StatusCode: http.StatusNotFound}
		}
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: []byte(body)}, nil
	}
}

func TestSitemapWatchRunOnce(t *testing.T) {
	f := &funcFetcher{fn: smSite(map[string]string{
		"/sitemaps_https.xml": smIndex("sitemap_list_https_1.xml.gz", "sitemap_prop_https_1.xml.gz", "sitemap_prop_https_2.xml.gz"),
		// El 2 aparece en los dos archivos: se cuenta una vez.
		"/sitemap_prop_https_1.xml.gz": smURLs("60000001", "60000002"),
		"/sitemap_prop_https_2.xml.gz": smURLs("60000002", "60000003"),
	})}
	repo := &memSitemap{}
	res, err := usecase.NewSitemapWatch(deps(f, &sleeper{}), smSource(t), repo).RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 2 || res.Entries != 3 || res.New != 2 || len(repo.entries) != 3 {
		t.Fatalf("%+v %d", res, len(repo.entries))
	}
	// Solo índice + 2 sitemaps de avisos: el de búsquedas no se pide.
	if len(f.calls) != 3 {
		t.Errorf("pedidos: %v", f.calls)
	}
}

func TestSitemapWatchErrors(t *testing.T) {
	t.Run("índice sin avisos", func(t *testing.T) {
		f := &funcFetcher{fn: smSite(map[string]string{"/sitemaps_https.xml": smIndex("sitemap_list_https_1.xml.gz")})}
		_, err := usecase.NewSitemapWatch(deps(f, &sleeper{}), smSource(t), &memSitemap{}).RunOnce(context.Background())
		if !errors.Is(err, usecase.ErrNoPropertySitemaps) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("challenge en vez de XML", func(t *testing.T) {
		f := &funcFetcher{fn: smSite(map[string]string{"/sitemaps_https.xml": "<html>Just a moment...</html>"})}
		repo := &memSitemap{}
		_, err := usecase.NewSitemapWatch(deps(f, &sleeper{}), smSource(t), repo).RunOnce(context.Background())
		var pe *usecase.ParseError
		if !errors.As(err, &pe) || repo.entries != nil {
			t.Fatalf("%v", err)
		}
	})
}

// smSource es Zonaprop contra el host de prueba (publica sitemap).
func smSource(t *testing.T) ports.SitemapSource {
	t.Helper()
	src, err := zonaprop.New(smBase)
	if err != nil {
		t.Fatal(err)
	}
	return src
}
