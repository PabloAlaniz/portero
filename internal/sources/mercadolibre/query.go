package mercadolibre

import (
	"fmt"
	"strings"

	"github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles"

	"github.com/pabloalaniz/portero/internal/domain"
)

// propertyTypes traduce el vocabulario de tipos de portero al del sitio.
var propertyTypes = map[string]string{
	"":                     "",
	"inmuebles":            "",
	"departamentos":        "departamentos",
	"casas":                "casas",
	"ph":                   "ph",
	"terrenos":             "terrenos-lotes",
	"oficinas-comerciales": "oficinas",
	"quintas-vacacionales": "quintas",
}

// operations traduce la operación del sitio a la de portero.
var operations = map[string]domain.Operation{
	inmuebles.OperationSale:     domain.OperationSale,
	inmuebles.OperationRent:     domain.OperationRent,
	inmuebles.OperationTempRent: domain.OperationTempRent,
}

// locationAliases son otros nombres habituales de las ubicaciones del sitio.
var locationAliases = map[string]string{
	"caba": "capital-federal", "ciudad-de-buenos-aires": "capital-federal",
	"villa-general-mitre": "villa-gral-mitre", "la-paternal": "paternal",
	"boca": "la-boca", "montserrat": "monserrat",
	"gba-norte": "bsas-gba-norte", "gba-oeste": "bsas-gba-oeste", "gba-sur": "bsas-gba-sur",
	"costa-atlantica": "bsas-costa-atlantica",
}

// locations lleva el nombre de una ubicación ("palermo", "tigre", "cordoba")
// a sus rutas en el sitio ("capital-federal/palermo", "bsas-gba-norte/tigre",
// "cordoba"), con las que conoce la librería. Un nombre puede estar en más
// de una zona.
var locations = func() map[string][]string {
	m := map[string][]string{}
	for _, path := range inmuebles.Locations() {
		name := path[strings.LastIndex(path, "/")+1:]
		m[name] = append(m[name], path)
	}
	return m
}()

const capitalFederal = "capital-federal/"

// locationPath resuelve el nombre de una ubicación. Si varias zonas lo usan,
// gana la zona que se llama así ("cordoba" es la provincia) y después el
// barrio de Capital Federal; si no, la búsqueda es ambigua.
func locationPath(name string) (string, error) {
	if alias, ok := locationAliases[name]; ok {
		name = alias
	}
	paths := locations[name]
	switch len(paths) {
	case 0:
		return "", invalid("ubicación %q: no está entre las que conoce la librería (pegá la URL de la búsqueda con --url)", name)
	case 1:
		return paths[0], nil
	}
	for _, p := range paths {
		if p == name || p == capitalFederal+name {
			return p, nil
		}
	}
	return "", invalid("ubicación %q: hay varias (%s); pegá la URL de la búsqueda con --url", name, strings.Join(paths, ", "))
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s: %s", domain.ErrInvalidQuery, Name, fmt.Sprintf(format, a...))
}

// sortOf traduce el orden de portero al de la librería.
func sortOf(s domain.SortOrder) (string, error) {
	switch s {
	case domain.SortRelevance:
		return inmuebles.SortRelevance, nil
	case domain.SortPriceAsc:
		return inmuebles.SortPriceAsc, nil
	case domain.SortPriceDesc:
		return inmuebles.SortPriceDesc, nil
	}
	return "", invalid("no ordena por %q (opciones: precio-ascendente, precio-descendente, relevantes)", s)
}

// libraryQuery traduce una búsqueda de portero a la de la librería. Lo que
// el sitio no puede filtrar devuelve domain.ErrInvalidQuery.
func libraryQuery(q domain.SearchQuery, sort string) (inmuebles.Query, error) {
	if q.Bathrooms != 0 || q.Garages != 0 || q.Area != nil || q.PublishedWithinDays != 0 || q.MaxAgeYears != nil || q.MortgageReady {
		return inmuebles.Query{}, invalid("solo se filtra por tipo, operación, ubicación, ambientes, dormitorios y precio (para otros filtros, pegá la URL de la búsqueda con --url)")
	}
	out := inmuebles.Query{Sort: sort}
	for name, op := range operations {
		if op == q.Operation {
			out.Operation = name
		}
	}
	if out.Operation == "" {
		return out, invalid("operación %q", q.Operation)
	}
	typ, ok := propertyTypes[domain.NormalizePropertyType(q.PropertyType)]
	if !ok {
		return out, invalid("tipo %q (opciones: departamentos, casas, ph, terrenos, oficinas, quintas)", q.PropertyType)
	}
	out.PropertyType = typ
	if q.Location != "" {
		var err error
		if out.Location, err = locationPath(q.Location); err != nil {
			return out, err
		}
	}
	var err error
	if out.Rooms, err = countOf(q.Rooms, "ambientes"); err != nil {
		return out, err
	}
	if out.Bedrooms, err = countOf(q.Bedrooms, "dormitorios"); err != nil {
		return out, err
	}
	if q.Price != nil {
		out.Price = &inmuebles.PriceRange{Min: q.Price.Min, Max: q.Price.Max}
		if q.Price.Currency != domain.CurrencyUnknown {
			out.Price.Currency = string(q.Price.Currency)
		}
	}
	return out, nil
}

// countOf traduce "exactamente N" y "N o más"; el sitio no tiene rangos.
func countOf(r *domain.RoomsRange, what string) (*inmuebles.Count, error) {
	switch {
	case r == nil:
		return nil, nil
	case r.Max == r.Min:
		return &inmuebles.Count{Exact: r.Min}, nil
	case r.Max == 0:
		return &inmuebles.Count{Min: r.Min}, nil
	}
	return nil, invalid("%s %d-%d: se admite un valor exacto (2) o un mínimo (3+)", what, r.Min, r.Max)
}
