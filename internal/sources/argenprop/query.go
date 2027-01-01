package argenprop

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// propertyType es un tipo de propiedad: su slug en las búsquedas, el de sus
// fichas ("departamento-en-venta-…") y el nombre visible.
type propertyType struct{ search, detail, label string }

var propertyTypes = map[string]propertyType{
	"inmuebles":            {search: "inmuebles"},
	"departamentos":        {"departamentos", "departamento", "Departamentos"},
	"casas":                {"casas", "casa", "Casas"},
	"ph":                   {"ph", "ph", "PH"},
	"terrenos":             {"terrenos", "terreno", "Terrenos"},
	"oficinas-comerciales": {"oficinas", "oficina", "Oficinas comerciales"},
	"locales-comerciales":  {"locales", "local", "Locales Comerciales"},
	"quintas-vacacionales": {"quintas", "quinta", "Quintas Vacacionales"},
	"cocheras":             {"cocheras", "cochera", "Cocheras"},
	"galpones":             {"galpones", "galpon", "Bodegas/Galpones"},
	"campos":               {"campos", "campo", "Campos"},
	"hoteles":              {"hoteles", "hotel", "Hoteles"},
	"negocios-especiales":  {"negocios-especiales", "negocio-especial", "Negocios especiales"},
}

// locationAliases son los nombres de portero que el sitio escribe distinto.
var locationAliases = map[string]string{
	"caba": "capital-federal", "ciudad-de-buenos-aires": "capital-federal",
	"la-boca": "boca", "la-paternal": "paternal", "nueva-pompeya": "pompeya",
	"montserrat": "monserrat", "villa-gral-mitre": "villa-general-mitre",
	"tigre": "partido-de-tigre", "pilar": "partido-de-pilar",
}

var sortSegments = map[domain.SortOrder]string{
	domain.SortRelevance: "",
	domain.SortPriceAsc:  "orden-menorprecio",
	domain.SortPriceDesc: "orden-mayorprecio",
	domain.SortNewest:    "orden-masnuevos",
}

// maxExact es hasta dónde el sitio filtra ambientes y dormitorios por
// cantidad exacta; después solo tiene "5 o más".
const maxExact = 4

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s: %s", domain.ErrInvalidQuery, Name, fmt.Sprintf(format, a...))
}

// SearchURL implementa ports.Source. Los segmentos van en el orden del
// sitio: a una ruta desordenada la redirige, y un filtro que no conoce lo
// descarta.
func (s *Source) SearchURL(q domain.SearchQuery, page int) (string, error) {
	if err := q.Validate(); err != nil {
		return "", err
	}
	path, query := q.Native, ""
	if q.Native != "" {
		path, query, _ = strings.Cut(strings.Trim(path, "/"), "?")
		if seg := sortSegments[q.Sort]; seg != "" && !strings.Contains(path, "/orden-") {
			path += "/" + seg
		}
	} else {
		segs, err := segments(q)
		if err != nil {
			return "", err
		}
		path = strings.Join(segs, "/")
	}
	if page > 1 {
		if query != "" {
			query += "&"
		}
		query += "pagina-" + strconv.Itoa(page)
	}
	if query != "" {
		query = "?" + query
	}
	return s.base + "/" + path + query, nil
}

func segments(q domain.SearchQuery) ([]string, error) {
	if q.Bathrooms != 0 || q.Garages > 1 || q.Area != nil || q.PublishedWithinDays != 0 || q.MaxAgeYears != nil || q.MortgageReady {
		return nil, invalid("solo se filtra por tipo, operación, ubicación, ambientes, dormitorios, precio en dólares y con cochera (para otros filtros, pegá la URL de la búsqueda con --url)")
	}
	slug := domain.NormalizePropertyType(q.PropertyType)
	if slug == "" {
		slug = "inmuebles"
	}
	typ, ok := propertyTypes[slug]
	if !ok {
		return nil, invalid("tipo %q (opciones: departamentos, casas, ph, terrenos, oficinas, locales, quintas, cocheras, galpones, campos, hoteles, negocios-especiales)", q.PropertyType)
	}
	segs := []string{typ.search, string(q.Operation)}
	if loc := q.Location; loc != "" {
		if alias, ok := locationAliases[loc]; ok {
			loc = alias
		}
		segs = append(segs, loc)
	}
	for _, c := range []struct {
		r         *domain.RoomsRange
		one, many string
	}{{q.Rooms, "monoambiente", "ambientes"}, {q.Bedrooms, "1-dormitorio", "dormitorios"}} {
		seg, err := countSegment(c.r, c.one, c.many)
		if err != nil {
			return nil, err
		}
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if q.Price != nil {
		if q.Price.Currency != domain.CurrencyUSD {
			return nil, invalid("el precio se filtra en dólares: usá --currency USD (también trae los avisos en pesos, convertidos)")
		}
		if q.Price.Min <= 1 {
			// "hasta" incluye los avisos que no dicen el precio.
			segs = append(segs, fmt.Sprintf("dolares-hasta-%d", q.Price.Max))
		} else {
			segs = append(segs, fmt.Sprintf("dolares-%d-%d", q.Price.Min, q.Price.Max))
		}
	}
	if q.Garages == 1 {
		segs = append(segs, "con-cochera")
	}
	sort, ok := sortSegments[q.Sort]
	if !ok {
		return nil, invalid("no ordena por %q", q.Sort)
	}
	if sort != "" {
		segs = append(segs, sort)
	}
	return segs, nil
}

// countSegment arma "2-ambientes", "monoambiente" o "5-o-mas-ambientes".
func countSegment(r *domain.RoomsRange, one, many string) (string, error) {
	switch {
	case r == nil:
		return "", nil
	case r.Min == 1 && r.Max == 1:
		return one, nil
	case r.Min == r.Max && r.Min <= maxExact:
		return fmt.Sprintf("%d-%s", r.Min, many), nil
	case r.Max == 0 && r.Min == maxExact+1:
		return fmt.Sprintf("%d-o-mas-%s", r.Min, many), nil
	}
	return "", invalid("%s: se admite un valor exacto de 1 a %d, o %d+", many, maxExact, maxExact+1)
}

var pageParam = regexp.MustCompile(`^pagina-[0-9]+$`)

// ParseSearchURL implementa ports.SearchURLParser: la ruta y los filtros (sin
// página) quedan como búsqueda nativa.
func (s *Source) ParseSearchURL(rawURL string) (domain.SearchQuery, error) {
	u, ok := s.path(rawURL)
	if ok {
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		_, isDetail := s.ListingID(rawURL)
		if !isDetail && len(segs) >= 2 {
			if op := domain.ParseOperation(segs[1]); op != domain.OperationUnknown {
				native := strings.Join(segs, "/")
				var params []string
				for p := range strings.SplitSeq(u.RawQuery, "&") {
					if p != "" && !pageParam.MatchString(p) {
						params = append(params, p)
					}
				}
				if len(params) > 0 {
					native += "?" + strings.Join(params, "&")
				}
				return domain.SearchQuery{Source: ID, Native: native, Operation: op}, nil
			}
		}
	}
	return domain.SearchQuery{}, fmt.Errorf("%w: %q no es una URL de búsqueda de %s", domain.ErrInvalidQuery, rawURL, Name)
}
