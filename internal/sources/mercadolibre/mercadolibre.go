// Package mercadolibre es MercadoLibre Inmuebles como fuente de portero. Es
// un adaptador fino: lo propio del sitio (gramática de URLs, lectura de
// listados y fichas) vive en la librería
// github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles; acá solo se
// traduce entre el vocabulario de portero y el de la librería.
//
// El sitio sirve las búsquedas en un host (inmuebles.…) y cada ficha en el
// host de su tipo (departamento.…, casa.…): todos son de la fuente.
//
// Para sumar otra fuente, ver docs/fuentes.md.
package mercadolibre

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles"
	"github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles/parsers"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

const (
	// ID identifica a la fuente en los datos, la CLI y la config.
	ID domain.SourceID = "mercadolibre"
	// Name es lo que ve el usuario.
	Name = "MercadoLibre"
	// DefaultBaseURL es el sitio de búsquedas; se cambia con
	// PORTERO_SOURCE_MERCADOLIBRE_BASE_URL.
	DefaultBaseURL = "https://inmuebles.mercadolibre.com.ar"
	// MaxPagesPerSearch es el tope de páginas que se piden de una misma
	// búsqueda; lo que no entra se parte por precio.
	MaxPagesPerSearch = 10
	// photoHost es el dominio del CDN de fotos del sitio.
	photoHost = "mlstatic.com"
	// fixtureHost es el dominio que usan las páginas de testdata.
	fixtureHost = "portal.test"
	// minWatchInterval es el mínimo de `watch` contra el sitio real.
	minWatchInterval = 10 * time.Minute
)

// reader es lo que la fuente necesita de la librería para leer páginas.
type reader interface {
	ParseListingPage(body []byte, pageURL string) (inmuebles.Page, error)
	ParseDetail(body []byte, pageURL string) (inmuebles.Listing, error)
}

// Source implementa ports.Source y ports.SearchURLParser.
type Source struct {
	site   site
	reader reader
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
	return &Source{site: newSite(baseURL, u.Host), reader: parsers.Default()}, nil
}

// Info implementa ports.Source.
func (s *Source) Info() ports.SourceInfo {
	info := ports.SourceInfo{ID: ID, Name: Name, BaseURL: s.site.base, PhotoHosts: []string{photoHost}}
	if !s.site.real {
		// Un sitio de prueba sirve sus propias fotos.
		info.PhotoHosts = append(info.PhotoHosts, fixtureHost, s.site.host)
	}
	return info
}

// Policy implementa ports.Source. El filtro de precio del sitio convierte
// entre pesos y dólares, así que partir por precio cubre la búsqueda entera.
func (s *Source) Policy() ports.SourcePolicy {
	p := ports.SourcePolicy{PageSize: inmuebles.PageSize, MaxPagesPerSearch: MaxPagesPerSearch, PriceSplit: true}
	if s.site.real {
		p.MinWatchInterval = minWatchInterval
	}
	return p
}

// SearchURL implementa ports.Source.
func (s *Source) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if err := q.Validate(); err != nil {
		return "", err
	}
	sort, err := sortOf(q.Sort)
	if err != nil {
		return "", err
	}
	var u string
	if q.Native != "" {
		// Una búsqueda pegada conserva sus filtros; solo se le fija el orden
		// (si no trae uno) y la página.
		if u, err = inmuebles.SearchURLWithSort(DefaultBaseURL+"/"+strings.TrimPrefix(q.Native, "/"), sort); err == nil {
			u, err = inmuebles.SearchPageURL(u, page)
		}
	} else {
		var lq inmuebles.Query
		if lq, err = libraryQuery(q, sort); err == nil {
			u, err = inmuebles.SearchURL(lq, page)
		}
	}
	if err != nil {
		return "", invalidQuery(err)
	}
	return s.site.fromSite(u), nil
}

// DetailURL implementa ports.Source: acepta el id del aviso o la URL de su
// ficha.
func (s *Source) DetailURL(idOrURL string) (string, error) {
	ref := strings.TrimSpace(idOrURL)
	if u, err := inmuebles.DetailURL(strings.ToUpper(ref)); err == nil {
		return s.site.fromSite(u), nil
	}
	if _, ok := s.ListingID(ref); ok {
		return s.site.fromSite(inmuebles.CanonicalURL(s.site.toSite(ref))), nil
	}
	return "", fmt.Errorf("%w: %q no es un aviso de %s (usá el id MLA… o la URL de la ficha)", domain.ErrInvalidRef, idOrURL, Name)
}

// ListingID implementa ports.Source. Solo reconoce la ruta de una ficha
// (/MLA-<número>-…-_JM); el id es "MLA<número>".
func (s *Source) ListingID(rawURL string) (string, bool) {
	return inmuebles.ListingID(s.site.toSite(rawURL))
}

// Owns implementa ports.Source: cualquier host del sitio, o una ruta
// relativa a él.
func (s *Source) Owns(rawURL string) bool { return s.site.toSite(rawURL) != "" }

// verificationPath es la página a la que el sitio manda un pedido que no
// quiere responder (pasa desde IPs de datacenter): pide iniciar sesión.
const verificationPath = "/gz/account-verification"

// Blocked implementa ports.BlockDetector.
func (s *Source) Blocked(finalURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(finalURL))
	if err != nil || !s.Owns(finalURL) || !strings.HasPrefix(u.Path, verificationPath) {
		return "", false
	}
	return "el sitio pidió verificar la cuenta", true
}

// ParseListingPage implementa ports.Source.
func (s *Source) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	page, err := s.reader.ParseListingPage(body, s.site.toSite(pageURL))
	if err != nil {
		return domain.SearchResultPage{URL: pageURL}, noData(err)
	}
	out := domain.SearchResultPage{
		URL:      pageURL,
		Listings: make([]domain.Listing, 0, len(page.Listings)),
		Paging:   domain.Paging{Total: page.Paging.Total, TotalPages: page.Paging.Pages, CurrentPage: page.Paging.Page},
		Parser:   page.Parser,
		Fallback: page.Fallback,
	}
	for _, l := range page.Listings {
		out.Listings = append(out.Listings, s.listing(l))
	}
	return out, nil
}

// ParseDetail implementa ports.Source.
func (s *Source) ParseDetail(body []byte, pageURL string) (domain.Listing, error) {
	l, err := s.reader.ParseDetail(body, s.site.toSite(pageURL))
	if err != nil {
		return domain.Listing{Source: ID}, noData(err)
	}
	out := s.listing(l)
	out.DetailLoaded = true
	return out, nil
}

// ParseSearchURL implementa ports.SearchURLParser: la ruta de la búsqueda y
// sus filtros (sin página) quedan como búsqueda nativa.
func (s *Source) ParseSearchURL(rawURL string) (domain.SearchQuery, error) {
	u, err := inmuebles.SearchPageURL(s.site.toSite(rawURL), 1)
	if _, isDetail := s.ListingID(rawURL); err != nil || isDetail {
		return domain.SearchQuery{}, fmt.Errorf("%w: %q no es una URL de búsqueda de %s", domain.ErrInvalidQuery, rawURL, Name)
	}
	op, _ := inmuebles.SearchOperation(u)
	native := strings.TrimSuffix(strings.TrimPrefix(u, DefaultBaseURL+"/"), "/")
	return domain.SearchQuery{Source: ID, Native: native, Operation: operations[op]}, nil
}

// invalidQuery traduce el error de la librería al del dominio.
func invalidQuery(err error) error {
	if errors.Is(err, domain.ErrInvalidQuery) {
		return err
	}
	msg := strings.TrimPrefix(err.Error(), inmuebles.ErrInvalidQuery.Error()+": ")
	return fmt.Errorf("%w: %s: %s", domain.ErrInvalidQuery, Name, msg)
}

// noData traduce el error de la librería al de los ports.
func noData(err error) error {
	if errors.Is(err, inmuebles.ErrNoData) {
		return ports.ErrNoData
	}
	return err
}
