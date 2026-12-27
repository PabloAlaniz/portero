// Package zonaprop es Zonaprop, un portal inmobiliario argentino que se lee de
// sus páginas HTML públicas. Implementa ports.Source; todo lo propio de este
// sitio (gramática de URLs, parsers, árbol de ubicaciones, sitemap) vive en
// internal/sources/zonaprop/internal y nadie más lo importa.
//
// Para sumar otra fuente, ver docs/fuentes.md.
package zonaprop

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit/sitemapxml"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/detail"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/dom"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/preloaded"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

const (
	// ID identifica a la fuente en los datos, la CLI y la config.
	ID = urls.SourceID
	// Name es lo que ve el usuario.
	Name = "Zonaprop"
	// DefaultBaseURL es el sitio de la fuente; se cambia con
	// PORTERO_SOURCE_ZONAPROP_BASE_URL.
	DefaultBaseURL = "https://www.zonaprop.com.ar"
	// sitemapIndexPath es el índice de sitemaps que declara robots.txt.
	sitemapIndexPath = "/sitemaps_https.xml"
	// photoHost es el dominio del CDN de fotos del sitio.
	photoHost = "zonapropcdn.com"
	// fixtureHost es el dominio que usan las páginas de testdata.
	fixtureHost = "portal.test"
	// minWatchInterval es el mínimo de `watch` contra el sitio real.
	minWatchInterval = 10 * time.Minute
)

// Source implementa ports.Source, ports.SearchURLParser y ports.SitemapSource.
type Source struct {
	base    string
	host    string
	urls    *urls.Builder
	list    sourcekit.Chain
	detail  sourcekit.DetailParser
	sitemap sitemapxml.Parser
}

var (
	_ ports.Source          = (*Source)(nil)
	_ ports.SearchURLParser = (*Source)(nil)
	_ ports.SitemapSource   = (*Source)(nil)
)

// New arma la fuente contra baseURL (vacío = DefaultBaseURL). Con otra URL
// base (un sitio de prueba) no rige el intervalo mínimo de watch.
func New(baseURL string) (*Source, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%s: URL base inválida %q", ID, baseURL)
	}
	return &Source{
		base:    baseURL,
		host:    hostKey(u.Host),
		urls:    urls.New(baseURL),
		list:    sourcekit.Chain{Parsers: []sourcekit.ListingParser{preloaded.New(baseURL), dom.New(baseURL)}},
		detail:  detail.New(baseURL),
		sitemap: sitemapxml.Parser{Source: ID, ListingID: urls.ListingID},
	}, nil
}

// Info implementa ports.Source.
func (s *Source) Info() ports.SourceInfo {
	info := ports.SourceInfo{ID: ID, Name: Name, BaseURL: s.base, PhotoHosts: []string{photoHost}}
	if s.base != DefaultBaseURL {
		// Un sitio de prueba sirve sus propias fotos.
		info.PhotoHosts = append(info.PhotoHosts, fixtureHost)
		if u, err := url.Parse(s.base); err == nil && u.Hostname() != "" {
			info.PhotoHosts = append(info.PhotoHosts, hostKey(u.Hostname()))
		}
	}
	return info
}

// Policy implementa ports.Source.
func (s *Source) Policy() ports.SourcePolicy {
	p := ports.SourcePolicy{PageSize: urls.PageSize, MaxPagesPerSearch: urls.MaxPagesPerSearch, PriceSplit: true}
	if s.base == DefaultBaseURL {
		p.MinWatchInterval = minWatchInterval
	}
	return p
}

// SearchURL implementa ports.Source.
func (s *Source) SearchURL(q domain.SearchQuery, page int) (string, error) {
	return s.urls.SearchURL(q, page)
}

// DetailURL implementa ports.Source.
func (s *Source) DetailURL(idOrURL string) (string, error) { return s.urls.DetailURL(idOrURL) }

// ListingID implementa ports.Source. Solo reconoce la ruta de una ficha
// (/propiedades/…-<id>.html): otra página del sitio que termine parecido, o
// que lleve el id en la query, no es una ficha.
func (s *Source) ListingID(rawURL string) (string, bool) {
	if !s.Owns(rawURL) {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !urls.IsDetailPath(u) {
		return "", false
	}
	id := urls.ListingID(u.Path)
	return id, id != ""
}

// Owns implementa ports.Source: URLs absolutas del sitio (con o sin www) o
// rutas relativas a él.
func (s *Source) Owns(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if u.Host == "" {
		return u.Scheme == "" && strings.HasPrefix(u.Path, "/")
	}
	return hostKey(u.Host) == s.host
}

// ParseListingPage implementa ports.Source.
func (s *Source) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	page, err := s.list.ParseListingPage(body, pageURL)
	for i := range page.Listings {
		page.Listings[i].Source = ID
	}
	return page, err
}

// ParseDetail implementa ports.Source.
func (s *Source) ParseDetail(body []byte, pageURL string) (domain.Listing, error) {
	li, err := s.detail.ParseDetail(body, pageURL)
	li.Source = ID
	return li, err
}

// ParseSearchURL implementa ports.SearchURLParser: la ruta de la búsqueda
// (sin -pagina-N ni .html) queda como búsqueda nativa.
func (s *Source) ParseSearchURL(rawURL string) (domain.SearchQuery, error) {
	if !s.Owns(rawURL) {
		return domain.SearchQuery{}, fmt.Errorf("%w: %q no es una URL de %s", domain.ErrInvalidQuery, rawURL, Name)
	}
	slug, err := urls.ParseSearchURL(rawURL)
	if err != nil {
		return domain.SearchQuery{}, err
	}
	return domain.SearchQuery{Source: ID, Native: slug, Operation: parse.OperationFromURL(slug)}, nil
}

// SitemapIndexURL implementa ports.SitemapSource.
func (s *Source) SitemapIndexURL() string { return s.base + sitemapIndexPath }

// ParseSitemap implementa ports.SitemapSource. Del índice quedan solo los
// archivos de avisos sueltos (sitemap_prop_https_N), no los de búsquedas,
// inmobiliarias o emprendimientos.
func (s *Source) ParseSitemap(body []byte) (domain.Sitemap, error) {
	sm, err := s.sitemap.ParseSitemap(body)
	if err != nil {
		return sm, err
	}
	idx := sm.Index[:0]
	for _, loc := range sm.Index {
		if strings.Contains(loc, "/sitemap_prop_https_") {
			idx = append(idx, loc)
		}
	}
	sm.Index = idx
	return sm, nil
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
