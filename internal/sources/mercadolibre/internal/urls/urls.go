// Package urls conoce la gramática de URLs de MercadoLibre Inmuebles: cómo
// se arma una búsqueda, cómo se reconoce una ficha y qué hosts son del sitio.
package urls

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

const (
	// SourceID identifica a la fuente.
	SourceID domain.SourceID = "mercadolibre"
	// DefaultBaseURL es el sitio de búsquedas de inmuebles.
	DefaultBaseURL = "https://inmuebles.mercadolibre.com.ar"
	// PageSize es la cantidad de avisos por página de resultados.
	PageSize = 48
	// MaxPagesPerSearch es el tope de páginas que se piden de una misma
	// búsqueda; lo que no entra se parte por precio.
	MaxPagesPerSearch = 10

	siteDomain = "mercadolibre.com.ar"
	// detailBaseURL sirve la ficha de cualquier aviso a partir de su id.
	detailBaseURL = "https://inmueble." + siteDomain
	noIndex       = "_NoIndex_True"
)

var (
	// detailPathRe es la ruta de una ficha: /MLA-<número>-<slug>-_JM.
	detailPathRe = regexp.MustCompile(`^/MLA-(\d{6,})-[^/\\\s]*_JM$`)
	idRe         = regexp.MustCompile(`^MLA(\d{6,})$`)
	offsetRe     = regexp.MustCompile(`_Desde_\d+`)
)

// types traduce el vocabulario canónico de tipos al del sitio.
var types = map[string]string{
	"":                     "",
	"inmuebles":            "",
	"departamentos":        "departamentos",
	"casas":                "casas",
	"ph":                   "ph",
	"terrenos":             "terrenos-lotes",
	"oficinas-comerciales": "oficinas",
}

var operations = map[domain.Operation]string{
	domain.OperationSale:     "venta",
	domain.OperationRent:     "alquiler",
	domain.OperationTempRent: "alquiler-temporario",
}

const caba = "capital-federal"

// cabaBarrios son los barrios de CABA que el sitio ofrece como filtro.
var cabaBarrios = strings.Fields(`agronomia almagro balvanera barracas barrio-norte belgrano
	belgrano-barrancas belgrano-c belgrano-chico belgrano-r boedo botanico caballito chacarita
	coghlan colegiales congreso constitucion flores floresta la-boca las-canitas liniers mataderos
	monserrat monte-castro nueva-pompeya nunez once palermo palermo-chico palermo-hollywood
	palermo-nuevo palermo-soho palermo-viejo parque-avellaneda parque-centenario parque-chacabuco
	parque-chas parque-patricios paternal puerto-madero recoleta retiro saavedra san-cristobal
	san-nicolas san-telmo santa-rita velez-sarsfield versalles villa-crespo villa-del-parque
	villa-devoto villa-gral-mitre villa-lugano villa-luro villa-ortuzar villa-pueyrredon villa-real
	villa-riachuelo villa-soldati villa-urquiza`)

// locationAliases son otros nombres habituales de los mismos barrios.
var locationAliases = map[string]string{
	"caba": caba, "ciudad-de-buenos-aires": caba,
	"villa-general-mitre": "villa-gral-mitre", "la-paternal": "paternal",
	"boca": "la-boca", "montserrat": "monserrat",
}

var locations = func() map[string]string {
	m := map[string]string{caba: caba}
	for _, b := range cabaBarrios {
		m[b] = caba + "/" + b
	}
	return m
}()

// Builder arma y reconoce URLs contra una URL base.
type Builder struct {
	base string
	host string
	real bool
}

// New arma el Builder (baseURL sin barra final).
func New(baseURL string) *Builder {
	b := &Builder{base: baseURL, real: baseURL == DefaultBaseURL}
	if u, err := url.Parse(baseURL); err == nil {
		b.host = hostKey(u.Host)
	}
	return b
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: MercadoLibre: %s", domain.ErrInvalidQuery, fmt.Sprintf(format, a...))
}

// SearchURL arma la URL de la página `page` (1-based) de la búsqueda.
func (b *Builder) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if err := q.Validate(); err != nil {
		return "", err
	}
	if page < 1 {
		return "", invalid("página %d", page)
	}
	sort, err := sortSegment(q.Sort)
	if err != nil {
		return "", err
	}
	offset := ""
	if page > 1 {
		offset = fmt.Sprintf("_Desde_%d", (page-1)*PageSize+1)
	}
	if q.Native != "" {
		path, filters := splitNative(q.Native)
		if sort != "" && strings.Contains(filters, "_OrderId_") {
			sort = ""
		}
		return b.base + "/" + path + "/" + offset + sort + filters + noIndex, nil
	}
	path, err := structuredPath(q)
	if err != nil {
		return "", err
	}
	price := ""
	if q.Price != nil {
		cur := q.Price.Currency
		if cur == domain.CurrencyUnknown {
			cur = q.Operation.DefaultCurrency()
		}
		price = fmt.Sprintf("_PriceRange_%d%s-%d%s", q.Price.Min, cur, q.Price.Max, cur)
	}
	suffix := offset + sort + price
	if suffix != "" {
		suffix += noIndex
	}
	return b.base + "/" + path + suffix, nil
}

func structuredPath(q domain.SearchQuery) (string, error) {
	if q.Bathrooms != 0 || q.Garages != 0 || q.Area != nil || q.PublishedWithinDays != 0 || q.MaxAgeYears != nil || q.MortgageReady {
		return "", invalid("solo se filtra por tipo, operación, ubicación, ambientes, dormitorios y precio (para otros filtros, pegá la URL de la búsqueda con --url)")
	}
	var segs []string
	typ, ok := types[domain.NormalizePropertyType(q.PropertyType)]
	if !ok {
		return "", invalid("tipo %q (opciones: departamentos, casas, ph, terrenos, oficinas)", q.PropertyType)
	}
	if typ != "" {
		segs = append(segs, typ)
	}
	op, ok := operations[q.Operation]
	if !ok {
		return "", invalid("operación %q", q.Operation)
	}
	segs = append(segs, op)
	if q.Bedrooms != nil {
		s, err := countSegment(*q.Bedrooms, "dormitorio", "dormitorios")
		if err != nil {
			return "", err
		}
		segs = append(segs, s)
	}
	if q.Rooms != nil {
		s, err := countSegment(*q.Rooms, "ambiente", "ambientes")
		if err != nil {
			return "", err
		}
		segs = append(segs, s)
	}
	if q.Location != "" {
		loc := q.Location
		if a, ok := locationAliases[loc]; ok {
			loc = a
		}
		p, ok := locations[loc]
		if !ok {
			return "", invalid("ubicación %q: se conocen capital-federal y sus barrios (para otra zona, pegá la URL de la búsqueda con --url)", q.Location)
		}
		segs = append(segs, p)
	}
	return strings.Join(segs, "/") + "/", nil
}

// countSegment traduce "exactamente N" y "N o más"; el sitio no tiene rangos.
func countSegment(r domain.RoomsRange, one, many string) (string, error) {
	switch {
	case r.Max == r.Min && r.Min == 1:
		return "1-" + one, nil
	case r.Max == r.Min:
		return fmt.Sprintf("%d-%s", r.Min, many), nil
	case r.Max == 0:
		return fmt.Sprintf("mas-de-%d-%s", r.Min, many), nil
	}
	return "", invalid("%s %d-%d: se admite un valor exacto (2) o un mínimo (3+)", many, r.Min, r.Max)
}

func sortSegment(s domain.SortOrder) (string, error) {
	switch s {
	case domain.SortRelevance:
		return "", nil
	case domain.SortPriceAsc:
		return "_OrderId_PRICE", nil
	case domain.SortPriceDesc:
		return "_OrderId_PRICE*DESC", nil
	}
	return "", invalid("no ordena por %q (opciones: precio-ascendente, precio-descendente, relevantes)", s)
}

// splitNative separa la ruta de una búsqueda nativa de sus filtros
// ("_PriceRange_…"), sin página ni _NoIndex_True.
func splitNative(native string) (path, filters string) {
	native = strings.Trim(native, "/")
	if i := strings.Index(native, "_"); i >= 0 {
		path, filters = strings.TrimRight(native[:i], "/"), native[i:]
	} else {
		path = native
	}
	filters = offsetRe.ReplaceAllString(filters, "")
	filters = strings.ReplaceAll(filters, noIndex, "")
	return path, filters
}

// ParseSearchURL convierte una URL de búsqueda del sitio en búsqueda nativa.
func (b *Builder) ParseSearchURL(rawURL string) (native string, op domain.Operation, err error) {
	u, perr := url.Parse(strings.TrimSpace(rawURL))
	if perr != nil || !b.Owns(rawURL) || detailPathRe.MatchString(u.Path) {
		return "", "", invalid("%q no es una URL de búsqueda", rawURL)
	}
	path, filters := splitNative(u.Path)
	if path == "" || strings.ContainsAny(path+filters, " \t\n") {
		return "", "", invalid("%q no es una URL de búsqueda", rawURL)
	}
	for _, seg := range strings.Split(path, "/") {
		for o, slug := range operations {
			if seg == slug {
				op = o
			}
		}
	}
	if filters != "" {
		return path + "/" + filters, op, nil
	}
	return path, op, nil
}

// Owns indica si la URL es del sitio (o una ruta relativa a él).
func (b *Builder) Owns(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if u.Host == "" {
		return u.Scheme == "" && strings.HasPrefix(u.Path, "/")
	}
	h := strings.ToLower(u.Hostname())
	if b.real {
		return h == siteDomain || strings.HasSuffix(h, "."+siteDomain)
	}
	return hostKey(u.Host) == b.host
}

// ListingID devuelve el id ("MLA123456") si rawURL es la ruta exacta de una
// ficha del sitio.
func (b *Builder) ListingID(rawURL string) (string, bool) {
	if !b.Owns(rawURL) {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || strings.Count(u.EscapedPath(), "/") != 1 {
		return "", false
	}
	m := detailPathRe.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false
	}
	return "MLA" + m[1], true
}

// DetailURL acepta el id del aviso o la URL de su ficha.
func (b *Builder) DetailURL(idOrURL string) (string, error) {
	s := strings.TrimSpace(idOrURL)
	if m := idRe.FindStringSubmatch(strings.ToUpper(s)); m != nil {
		return b.detailBase() + "/MLA-" + m[1] + "-_JM", nil
	}
	if _, ok := b.ListingID(s); ok {
		return b.Canonical(s), nil
	}
	return "", fmt.Errorf("%w: %q no es un aviso de MercadoLibre (usá el id MLA… o la URL de la ficha)", domain.ErrInvalidRef, idOrURL)
}

// Canonical vuelve absoluta la URL de una ficha y le quita query y
// fragmento. Acepta la forma sin esquema que trae el listado
// ("departamento.mercadolibre.com.ar/MLA-…").
func (b *Builder) Canonical(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "/") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Host == "" || !b.real {
		return b.detailBase() + u.Path
	}
	return "https://" + strings.ToLower(u.Host) + u.Path
}

func (b *Builder) detailBase() string {
	if b.real {
		return detailBaseURL
	}
	return b.base
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
