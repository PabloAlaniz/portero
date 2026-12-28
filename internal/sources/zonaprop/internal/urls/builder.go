// Package urls arma y lee las URLs "semánticas" de Zonaprop:
//
//	/<tipo>-<operacion>-<ubicacion>[-<min>-<max>-<moneda>][-orden-<orden>][-pagina-N].html
//
// Verificado el 2026-10-18 contra el sitio (p. ej.
// departamentos-alquiler-palermo-1000000-1200000-pesos-orden-precio-ascendente-pagina-2.html).
package urls

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Builder construye URLs de búsqueda y de ficha.
type Builder struct{ Base string }

// New devuelve un builder para la URL base del sitio.
func New(base string) *Builder {
	return &Builder{Base: strings.TrimSuffix(base, "/")}
}

// locationAliases lleva los nombres habituales de un barrio al slug que usa
// el sitio. Con el nombre de la izquierda la búsqueda existe pero no
// devuelve ningún aviso, sin error que lo delate.
var locationAliases = map[string]string{
	"paternal":      "la-paternal",
	"boca":          "la-boca",
	"nueva-pompeya": "pompeya",
}

// locationSlug devuelve el slug del sitio para una ubicación.
func locationSlug(location string) string {
	if slug, ok := locationAliases[location]; ok {
		return slug
	}
	return location
}

// SearchURL arma la URL de la página `page` (1-based) de la búsqueda.
func (b *Builder) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if err := q.Validate(); err != nil {
		return "", err
	}
	if err := checkOptions(q); err != nil {
		return "", err
	}
	if page < 1 {
		page = 1
	}
	var parts []string
	if q.Native != "" {
		parts = append(parts, q.Native)
	} else {
		pt := q.PropertyType
		if pt == "" {
			pt = "inmuebles"
		}
		parts = append(parts, pt, string(q.Operation))
		if pageSuffix(q.Location) {
			// "…-pagina-3.html" sería ambiguo con la paginación.
			return "", fmt.Errorf("%w: ubicación %q confundible con un número de página", domain.ErrInvalidQuery, q.Location)
		}
		if q.Location != "" {
			parts = append(parts, locationSlug(q.Location))
		}
		parts = append(parts, filterSegments(q)...)
		if q.Price != nil {
			cur := q.Price.Currency
			if cur == domain.CurrencyUnknown {
				cur = q.Operation.DefaultCurrency()
			}
			parts = append(parts, fmt.Sprintf("%d-%d-%s", q.Price.Min, q.Price.Max, CurrencySlug(cur)))
		}
		if q.Sort != domain.SortRelevance {
			parts = append(parts, "orden-"+string(q.Sort))
		}
	}
	if page > 1 {
		parts = append(parts, fmt.Sprintf("pagina-%d", page))
	}
	return b.Base + "/" + strings.Join(parts, "-") + ".html", nil
}

// DetailURL acepta una URL de ficha (absoluta o relativa) o un id numérico.
// Con un id usa /propiedades/-<id>.html, que el sitio redirige a la URL
// canónica de la ficha. La forma con /clasificado/ y sin título la rechaza
// el anti-bot (403).
func (b *Builder) DetailURL(idOrURL string) (string, error) {
	s := strings.TrimSpace(idOrURL)
	if s == "" {
		return "", errors.New("falta la URL o el id del aviso")
	}
	if isDigits(s) {
		return fmt.Sprintf("%s/propiedades/-%s.html", b.Base, s), nil
	}
	if strings.HasPrefix(s, "/") {
		return Canonical(b.Base, s), nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("URL de ficha inválida: %q", s)
	}
	return Canonical(b.Base, s), nil
}

// ParseSearchURL convierte una URL de búsqueda pegada desde el navegador en un
// slug crudo (sin -pagina-N ni .html).
func ParseSearchURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	p := strings.TrimPrefix(u.Path, "/")
	if !strings.HasSuffix(p, ".html") || strings.Contains(p, "/") {
		return "", fmt.Errorf("no parece una URL de búsqueda de Zonaprop: %q", raw)
	}
	p = strings.TrimSuffix(p, ".html")
	if i := strings.LastIndex(p, "-pagina-"); i >= 0 && isDigits(p[i+len("-pagina-"):]) {
		p = p[:i]
	}
	return p, nil
}

// pageSuffix indica si el segmento termina en "pagina-N" (con o sin guion previo).
func pageSuffix(seg string) bool {
	i := strings.LastIndex(seg, "pagina-")
	return i >= 0 && (i == 0 || seg[i-1] == '-') && isDigits(seg[i+len("pagina-"):])
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// roomsSegment arma el segmento de ambientes (verificado contra el sitio el
// 18/10/2026; el sitio redirige si va después del precio):
// exacto "2-ambientes" / "1-ambiente", mínimo "mas-de-3-ambientes" (3 o más),
// rango "desde-2-hasta-3-ambientes".
func roomsSegment(r domain.RoomsRange) string { return rangeSegment(r, "ambiente", "ambientes") }

// filterSegments arma los segmentos de filtros entre la ubicación y el precio,
// en el orden canónico del sitio (verificado el 2026-11-02: una URL con los
// filtros desordenados redirige a este orden):
//
//	con-apto-credito, baños, habitaciones, ambientes, cocheras, m², publicado, antigüedad
func filterSegments(q domain.SearchQuery) []string {
	var s []string
	if q.MortgageReady {
		s = append(s, "con-apto-credito")
	}
	if q.Bathrooms > 0 {
		s = append(s, minSegment(q.Bathrooms, "bano", "banos"))
	}
	if q.Bedrooms != nil {
		s = append(s, rangeSegment(*q.Bedrooms, "habitacion", "habitaciones"))
	}
	if q.Rooms != nil {
		s = append(s, roomsSegment(*q.Rooms))
	}
	if q.Garages > 0 {
		s = append(s, minSegment(q.Garages, "garage", "garages"))
	}
	if q.Area != nil {
		seg := fmt.Sprintf("%d-%d-m2", q.Area.Min, q.Area.Max)
		if q.Area.Covered {
			seg += "-cubiertos"
		}
		s = append(s, seg)
	}
	switch q.PublishedWithinDays {
	case 7:
		s = append(s, "publicado-hace-menos-de-1-semana")
	case 15:
		s = append(s, "publicado-hace-menos-de-15-dias")
	}
	if q.MaxAgeYears != nil {
		if *q.MaxAgeYears == 0 {
			s = append(s, "a-estrenar")
		} else {
			s = append(s, fmt.Sprintf("hasta-%d-anos", *q.MaxAgeYears))
		}
	}
	return s
}

// rangeSegment: exacto "2-ambientes" / "1-ambiente", mínimo "mas-de-3-ambientes",
// rango "desde-2-hasta-3-ambientes". Igual para habitaciones.
func rangeSegment(r domain.RoomsRange, one, many string) string {
	switch {
	case r.Max == r.Min && r.Min == 1:
		return "1-" + one
	case r.Max == r.Min:
		return fmt.Sprintf("%d-%s", r.Min, many)
	case r.Max == 0:
		return fmt.Sprintf("mas-de-%d-%s", r.Min, many)
	default:
		return fmt.Sprintf("desde-%d-hasta-%d-%s", r.Min, r.Max, many)
	}
}

// minSegment: "mas-de-1-bano", "mas-de-2-banos".
func minSegment(n int, one, many string) string {
	if n == 1 {
		return "mas-de-1-" + one
	}
	return fmt.Sprintf("mas-de-%d-%s", n, many)
}
