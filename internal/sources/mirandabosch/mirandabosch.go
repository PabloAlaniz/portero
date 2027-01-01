// Package mirandabosch es Miranda Bosch, una inmobiliaria de Buenos Aires,
// como fuente de portero.
//
// Los avisos salen de la API pública del sitio (la misma que usa su web en el
// navegador de cualquier visitante, sin login): /properties/search para las
// búsquedas y /properties/<id> para un aviso. La ficha de la web
// (/<título>_MB<id>) embebe el mismo aviso, así que también se lee: es la
// URL que se guarda de cada aviso y la que ve el usuario.
//
// Para sumar otra fuente, ver docs/fuentes.md.
package mirandabosch

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

const (
	// ID identifica a la fuente en los datos, la CLI y la config.
	ID domain.SourceID = "mirandabosch"
	// Name es lo que ve el usuario.
	Name = "Miranda Bosch"
	// DefaultBaseURL es la web del sitio; se cambia con
	// PORTERO_SOURCE_MIRANDABOSCH_BASE_URL.
	DefaultBaseURL = "https://" + webHost
	// PageSize es la cantidad de avisos que se piden por página: la misma
	// que pide la web.
	PageSize = 20
	// MaxPagesPerSearch es el tope de páginas que se piden de una misma
	// búsqueda. El sitio publica unos cientos de avisos: entra entero.
	MaxPagesPerSearch = 30
	// photoHost es el dominio desde el que el sitio sirve sus fotos.
	photoHost = "images.mirandabosch.com"
	// fixtureHost es el dominio que usan las páginas de testdata.
	fixtureHost = "portal.test"
	// minWatchInterval es el mínimo de `watch` contra el sitio real.
	minWatchInterval = 10 * time.Minute
)

// Source implementa ports.Source y ports.SearchURLParser.
type Source struct{ site site }

var (
	_ ports.Source          = (*Source)(nil)
	_ ports.SearchURLParser = (*Source)(nil)
)

// New arma la fuente contra baseURL (vacío = DefaultBaseURL). Con otra URL
// base (un sitio de prueba) la web y la API salen de ese host y no rige el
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
	return &Source{site: newSite(baseURL, u.Hostname())}, nil
}

// Info implementa ports.Source.
func (s *Source) Info() ports.SourceInfo {
	info := ports.SourceInfo{ID: ID, Name: Name, BaseURL: s.site.web, PhotoHosts: []string{photoHost}}
	if !s.site.real {
		// Un sitio de prueba sirve sus propias fotos.
		info.PhotoHosts = append(info.PhotoHosts, fixtureHost, s.site.host)
	}
	return info
}

// Policy implementa ports.Source. No se parte por precio: el sitio filtra
// solo en dólares y sus búsquedas entran en el tope de páginas.
func (s *Source) Policy() ports.SourcePolicy {
	p := ports.SourcePolicy{PageSize: PageSize, MaxPagesPerSearch: MaxPagesPerSearch}
	if s.site.real {
		p.MinWatchInterval = minWatchInterval
	}
	return p
}

// SearchURL implementa ports.Source: la URL de la API para la página `page`.
func (s *Source) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if err := q.Validate(); err != nil {
		return "", err
	}
	var (
		f   url.Values
		err error
	)
	if q.Native != "" {
		// Una búsqueda pegada conserva sus filtros y su orden, si trae uno.
		var native url.Values
		if native, err = url.ParseQuery(q.Native); err != nil {
			return "", invalid("búsqueda nativa %q", q.Native)
		}
		f, err = cleanFilters(native)
	} else {
		f, err = queryFilters(q)
	}
	if err != nil {
		return "", err
	}
	if q.Sort != domain.SortRelevance && f.Get(pSort) == "" {
		sort, ok := sorts[q.Sort]
		if !ok {
			return "", invalid("no ordena por %q (opciones: precio-ascendente, precio-descendente, publicado-descendente, relevantes)", q.Sort)
		}
		f.Set(pSort, sort)
	}
	return s.site.searchURL(f, page), nil
}

// DetailURL implementa ports.Source: con el id devuelve el aviso en la API;
// con la URL de una ficha (de la web o de la API), esa misma URL.
func (s *Source) DetailURL(idOrURL string) (string, error) {
	ref := strings.TrimSpace(idOrURL)
	if id := strings.TrimPrefix(strings.ToUpper(ref), "MB"); validID(id) {
		return s.site.api + "/properties/" + id, nil
	}
	if p, ok := s.site.parse(ref); ok {
		if _, isDetail := p.listingID(); isDetail {
			return s.site.detailURL(p), nil
		}
	}
	return "", fmt.Errorf("%w: %q no es un aviso de %s (usá el id o la URL de la ficha)", domain.ErrInvalidRef, idOrURL, Name)
}

// ListingID implementa ports.Source. Solo reconoce la ruta de una ficha: la
// de la web (/<título>_MB<id>) o la del aviso en la API (/properties/<id>).
func (s *Source) ListingID(rawURL string) (string, bool) {
	p, ok := s.site.parse(rawURL)
	if !ok {
		return "", false
	}
	return p.listingID()
}

// Owns implementa ports.Source: la web o la API del sitio, o una ruta
// relativa a él.
func (s *Source) Owns(rawURL string) bool {
	_, ok := s.site.parse(rawURL)
	return ok
}

// ParseListingPage implementa ports.Source: lee la respuesta de una búsqueda
// de la API. pageURL dice qué página es.
func (s *Source) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	out := domain.SearchResultPage{URL: pageURL, Parser: ParserAPI}
	total, items, err := decodeSearch(body)
	if err != nil {
		return out, err
	}
	limit, offset := PageSize, 0
	if u, err := url.Parse(pageURL); err == nil {
		if n, err := strconv.Atoi(u.Query().Get(pLimit)); err == nil && n > 0 {
			limit = n
		}
		if n, err := strconv.Atoi(u.Query().Get(pOffset)); err == nil && n > 0 {
			offset = n
		}
	}
	out.Paging = domain.Paging{Total: total, TotalPages: domain.TotalPagesFor(total, limit), CurrentPage: offset/limit + 1}
	out.Listings = make([]domain.Listing, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		if id := string(it.ID); !validID(id) || seen[id] {
			continue
		}
		seen[string(it.ID)] = true
		out.Listings = append(out.Listings, s.listing(it, ParserAPI))
	}
	if len(out.Listings) == 0 && len(items) > 0 {
		// Hay items pero ninguno se pudo leer: cambió la respuesta.
		return out, ports.ErrNoData
	}
	return out, nil
}

// ParseDetail implementa ports.Source: lee un aviso de la API o la ficha de
// la web, que trae los mismos datos.
func (s *Source) ParseDetail(body []byte, _ string) (domain.Listing, error) {
	p, parser, err := decodeDetail(body)
	if err != nil {
		return domain.Listing{Source: ID}, err
	}
	out := s.listing(p, parser)
	out.DetailLoaded = true
	return out, nil
}

// ParseSearchURL implementa ports.SearchURLParser: acepta una búsqueda de la
// web (/residencial/…, /comercial/…) o de la API. Los filtros quedan como
// búsqueda nativa, en el vocabulario de la API y sin página.
func (s *Source) ParseSearchURL(rawURL string) (domain.SearchQuery, error) {
	notSearch := fmt.Errorf("%w: %q no es una URL de búsqueda de %s", domain.ErrInvalidQuery, rawURL, Name)
	p, ok := s.site.parse(rawURL)
	if !ok {
		return domain.SearchQuery{}, notSearch
	}
	if _, isDetail := p.listingID(); isDetail {
		return domain.SearchQuery{}, notSearch
	}
	var (
		f   url.Values
		err error
	)
	switch {
	case p.api && p.path == searchPath:
		f, err = cleanFilters(p.query)
	case p.web:
		f, err = webFilters(p.path)
	default:
		err = notSearch
	}
	if err != nil {
		return domain.SearchQuery{}, err
	}
	return domain.SearchQuery{Source: ID, Native: f.Encode(), Operation: operationOf(f)}, nil
}
