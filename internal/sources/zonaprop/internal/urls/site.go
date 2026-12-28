package urls

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// SourceID es el id de la fuente (zonaprop.ID): lo usan los parsers internos para
// marcar cada aviso con su fuente.
const SourceID domain.SourceID = "zonaprop"

// PageSize es la cantidad de avisos por página de resultados.
const PageSize = 30

// MaxPagesPerSearch es el tope de páginas que se piden de una misma búsqueda.
const MaxPagesPerSearch = 5

// Valores que ofrece el sitio para los filtros con opciones fijas.
var (
	PublishedWithinOptions = []int{7, 15}
	MaxAgeOptions          = []int{0, 5, 10, 20, 50}
)

var (
	listingIDRe = regexp.MustCompile(`-(\d{5,})\.html$`)
	slugRe      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// detailPathRe es la ruta de una ficha: /propiedades/<slug>-<id>.html,
	// con a lo sumo una carpeta en el medio (clasificado, emprendimiento).
	// El slug sale del título del aviso y trae puntuación (".", "!", ":").
	detailPathRe = regexp.MustCompile(`^/propiedades/(?:[A-Za-z0-9_-]+/)?[^/\\\s]*-\d{5,}\.html$`)
)

// IsDetailPath indica si la ruta de u tiene la forma exacta de una ficha: ni
// otra página del sitio que termine parecido, ni una ruta que esconda barras
// codificadas. ListingID es más laxa: también lee enlaces relativos.
func IsDetailPath(u *url.URL) bool {
	if u == nil || !detailPathRe.MatchString(u.Path) {
		return false
	}
	if strings.Count(u.EscapedPath(), "/") != strings.Count(u.Path, "/") {
		return false // %2F
	}
	for _, r := range u.Path {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// ListingID extrae el id numérico de la URL de una ficha ("" si no es una
// ficha). El id va al final de la ruta: lo que haya en la query o en el
// fragmento no cuenta, así una URL cualquiera del sitio no pasa por ficha.
func ListingID(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	if m := listingIDRe.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

// Canonical quita los parámetros de tracking (?n_src=...) y vuelve absoluta
// la URL de una ficha.
func Canonical(base, href string) string {
	if href == "" {
		return ""
	}
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		href = href[:i]
	}
	if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
		return href
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(href, "/")
}

// CurrencySlug es el segmento de URL que filtra por moneda.
func CurrencySlug(c domain.Currency) string {
	if c == domain.CurrencyUSD {
		return "dolar"
	}
	return "pesos"
}

// checkOptions valida lo que el sitio acepta y el dominio no puede saber.
func checkOptions(q domain.SearchQuery) error {
	if q.Native != "" {
		if !slugRe.MatchString(q.Native) {
			return fmt.Errorf("%w: búsqueda %q (usá la ruta de una URL de búsqueda)", domain.ErrInvalidQuery, q.Native)
		}
		return nil
	}
	if q.PublishedWithinDays != 0 && !slices.Contains(PublishedWithinOptions, q.PublishedWithinDays) {
		return fmt.Errorf("%w: publicados en los últimos %d días (opciones: %v)", domain.ErrInvalidQuery, q.PublishedWithinDays, PublishedWithinOptions)
	}
	if q.MaxAgeYears != nil && !slices.Contains(MaxAgeOptions, *q.MaxAgeYears) {
		return fmt.Errorf("%w: antigüedad hasta %d años (opciones: %v; 0 = a estrenar)", domain.ErrInvalidQuery, *q.MaxAgeYears, MaxAgeOptions)
	}
	return nil
}
