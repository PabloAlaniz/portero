// Package argenprop es Argenprop como fuente de portero.
//
// El sitio necesita un navegador, así que la fuente se lee con el fetcher
// browser (SourcePolicy.Fetcher). Las búsquedas son rutas con un segmento por filtro
// (/departamentos/alquiler/recoleta/2-ambientes/dolares-500-800) y la página
// va en la query (?pagina-2). Ver docs/fuentes.md.
package argenprop

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

const (
	// ID identifica a la fuente en los datos, la CLI y la config.
	ID domain.SourceID = "argenprop"
	// Name es lo que ve el usuario.
	Name = "Argenprop"
	// DefaultBaseURL es el sitio; se cambia con
	// PORTERO_SOURCE_ARGENPROP_BASE_URL.
	DefaultBaseURL = "https://www.argenprop.com"
	// PageSize es la cantidad de avisos por página.
	PageSize = 20
	// MaxPagesPerSearch es el tope de páginas que se piden de una misma
	// búsqueda; lo que no entra se parte por precio.
	MaxPagesPerSearch = 3
	// photoHost es el dominio de las fotos (el del sitio).
	photoHost = "argenprop.com"
	// minWatchInterval es el mínimo de `watch` contra el sitio real.
	minWatchInterval = 10 * time.Minute
)

// Source implementa ports.Source y ports.SearchURLParser.
type Source struct {
	base string // sin barra final
	host string // sin www
	real bool   // base es el sitio real
}

var (
	_ ports.Source          = (*Source)(nil)
	_ ports.SearchURLParser = (*Source)(nil)
)

// New arma la fuente contra baseURL (vacío = DefaultBaseURL).
func New(baseURL string) (*Source, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%s: URL base inválida %q", ID, baseURL)
	}
	return &Source{base: baseURL, host: hostKey(u.Host), real: baseURL == DefaultBaseURL}, nil
}

// Info implementa ports.Source.
func (s *Source) Info() ports.SourceInfo {
	return ports.SourceInfo{ID: ID, Name: Name, BaseURL: s.base, PhotoHosts: []string{photoHost}}
}

// Policy implementa ports.Source. El filtro de precio en dólares también
// trae los avisos en pesos, convertidos, y «hasta» incluye los que no dicen
// el precio: partir por precio cubre la búsqueda entera. Ordenado por precio,
// los avisos que empatan cambian de página entre un pedido y otro.
func (s *Source) Policy() ports.SourcePolicy {
	p := ports.SourcePolicy{
		PageSize: PageSize, MaxPagesPerSearch: MaxPagesPerSearch,
		PriceSplit: true, SplitCurrency: domain.CurrencyUSD, NotFoundIsEmpty: true,
		StableSort: domain.SortNewest,
		Private:    true,
	}
	if s.real {
		// Un sitio de prueba no verifica nada.
		p.MinWatchInterval, p.Fetcher = minWatchInterval, "browser"
	}
	return p
}

// detailPath es la ruta de una ficha: "/<descripción>--<id>", con un
// segmento adelante en los emprendimientos.
var detailPath = regexp.MustCompile(`^/(?:[a-z0-9-]+/)?[a-zA-Z0-9-]*[a-zA-Z0-9]--([0-9]+)/?$`)

var digits = regexp.MustCompile(`^[0-9]+$`)

// ListingID implementa ports.Source.
func (s *Source) ListingID(rawURL string) (string, bool) {
	p, ok := s.path(rawURL)
	if !ok {
		return "", false
	}
	m := detailPath.FindStringSubmatch(p.Path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// DetailURL implementa ports.Source: acepta el id del aviso o la URL de su
// ficha. El sitio solo mira el id del final de la ruta.
func (s *Source) DetailURL(idOrURL string) (string, error) {
	ref := strings.TrimSpace(idOrURL)
	if digits.MatchString(ref) {
		return s.base + "/aviso--" + ref, nil
	}
	if _, ok := s.ListingID(ref); ok {
		return s.canonical(ref), nil
	}
	return "", fmt.Errorf("%w: %q no es un aviso de %s (usá el id o la URL de la ficha)", domain.ErrInvalidRef, idOrURL, Name)
}

// Owns implementa ports.Source.
func (s *Source) Owns(rawURL string) bool {
	_, ok := s.path(rawURL)
	return ok
}

// path devuelve rawURL interpretada, si es del sitio. Una ruta relativa
// ("/…") lo es.
func (s *Source) path(rawURL string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false
	}
	if u.Host == "" {
		return u, u.Scheme == "" && strings.HasPrefix(u.Path, "/")
	}
	return u, (u.Scheme == "https" || u.Scheme == "http") && hostKey(u.Host) == s.host
}

// canonical lleva un enlace del sitio a la URL base, sin query.
func (s *Source) canonical(href string) string {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil || u.Path == "" {
		return ""
	}
	return s.base + strings.TrimSuffix(u.EscapedPath(), "/")
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
