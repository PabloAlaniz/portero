// Package mercadolibre es MercadoLibre Inmuebles, la sección inmobiliaria de
// un sitio de clasificados argentino, que se lee de sus páginas HTML
// públicas. Implementa ports.Source; todo lo propio del sitio (gramática de
// URLs, parsers) vive en internal/sources/mercadolibre/internal.
//
// El sitio sirve las búsquedas en un host (inmuebles.…) y cada ficha en el
// host de su tipo (departamento.…, casa.…): todos son de la fuente.
//
// Para sumar otra fuente, ver docs/fuentes.md.
package mercadolibre

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/detail"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/listing"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/urls"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
)

const (
	// ID identifica a la fuente en los datos, la CLI y la config.
	ID = urls.SourceID
	// Name es lo que ve el usuario.
	Name = "MercadoLibre"
	// DefaultBaseURL es el sitio de la fuente; se cambia con
	// PORTERO_SOURCE_MERCADOLIBRE_BASE_URL.
	DefaultBaseURL = urls.DefaultBaseURL
	// photoHost es el dominio del CDN de fotos del sitio.
	photoHost = "mlstatic.com"
	// fixtureHost es el dominio que usan las páginas de testdata.
	fixtureHost = "portal.test"
	// minWatchInterval es el mínimo de `watch` contra el sitio real.
	minWatchInterval = 10 * time.Minute
)

// Source implementa ports.Source y ports.SearchURLParser.
type Source struct {
	base   string
	urls   *urls.Builder
	list   sourcekit.Chain
	detail sourcekit.DetailParser
}

var (
	_ ports.Source          = (*Source)(nil)
	_ ports.SearchURLParser = (*Source)(nil)
)

// New arma la fuente contra baseURL (vacío = DefaultBaseURL). Con otra URL
// base (un sitio de prueba) todas las páginas salen de ese host y no rige el
// intervalo mínimo de watch.
func New(baseURL string) (*Source, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%s: URL base inválida %q", ID, baseURL)
	}
	b := urls.New(baseURL)
	return &Source{
		base:   baseURL,
		urls:   b,
		list:   sourcekit.Chain{Parsers: []sourcekit.ListingParser{listing.State{URLs: b}, listing.JSONLD{URLs: b}}},
		detail: detail.Parser{URLs: b},
	}, nil
}

// Info implementa ports.Source.
func (s *Source) Info() ports.SourceInfo {
	info := ports.SourceInfo{ID: ID, Name: Name, BaseURL: s.base, PhotoHosts: []string{photoHost}}
	if s.base != DefaultBaseURL {
		// Un sitio de prueba sirve sus propias fotos.
		info.PhotoHosts = append(info.PhotoHosts, fixtureHost)
		if u, err := url.Parse(s.base); err == nil && u.Hostname() != "" {
			info.PhotoHosts = append(info.PhotoHosts, strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."))
		}
	}
	return info
}

// Policy implementa ports.Source. El filtro de precio del sitio convierte
// entre pesos y dólares, así que partir por precio cubre la búsqueda entera.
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
// (/MLA-<número>-…-_JM); el id es "MLA<número>".
func (s *Source) ListingID(rawURL string) (string, bool) { return s.urls.ListingID(rawURL) }

// Owns implementa ports.Source: cualquier host del sitio, o una ruta
// relativa a él.
func (s *Source) Owns(rawURL string) bool { return s.urls.Owns(rawURL) }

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

// ParseSearchURL implementa ports.SearchURLParser: la ruta de la búsqueda y
// sus filtros (sin página) quedan como búsqueda nativa.
func (s *Source) ParseSearchURL(rawURL string) (domain.SearchQuery, error) {
	native, op, err := s.urls.ParseSearchURL(rawURL)
	if err != nil {
		return domain.SearchQuery{}, err
	}
	return domain.SearchQuery{Source: ID, Native: native, Operation: op}, nil
}
