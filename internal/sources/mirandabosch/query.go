package mirandabosch

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Los parámetros de /properties/search, con los nombres de la API.
const (
	pOperation  = "operation"
	pType       = "property_type"
	pLocation   = "location"
	pRooms      = "rooms"
	pBedrooms   = "bedrooms"
	pPriceFrom  = "price_from"
	pPriceTo    = "price_to"
	pSort       = "sort"
	pCommercial = "is_commercial_search"
	pCountry    = "country"
	pLimit      = "limit"
	pOffset     = "offset"

	country = "argentina"
	// maxCount es el mayor valor de ambientes o dormitorios que filtra el sitio.
	maxCount = 8
)

// operations traduce la operación de portero a la de la API.
var operations = map[domain.Operation]string{
	domain.OperationSale:     "sale",
	domain.OperationRent:     "rent",
	domain.OperationTempRent: "temporary_rent",
}

// propertyType es un tipo de propiedad del sitio. Los comerciales solo
// aparecen en la búsqueda comercial, que el sitio mantiene aparte.
type propertyType struct {
	id         int
	commercial bool
}

// propertyTypes traduce el vocabulario de tipos de portero al del sitio.
var propertyTypes = map[string]propertyType{
	"departamentos":        {id: 2},
	"casas":                {id: 1},
	"ph":                   {id: 3},
	"terrenos":             {id: 6},
	"quintas-vacacionales": {id: 5},
	"cocheras":             {id: 13},
	"oficinas-comerciales": {id: 11, commercial: true},
	"locales-comerciales":  {id: 9, commercial: true},
}

// sorts traduce el orden de portero al de la API.
var sorts = map[domain.SortOrder]string{
	domain.SortPriceAsc:  "by_price_low",
	domain.SortPriceDesc: "by_price_high",
	domain.SortNewest:    "most_recent",
}

var (
	idListRe = regexp.MustCompile(`^[0-9]{1,9}(,[0-9]{1,9})*$`)
	numberRe = regexp.MustCompile(`^[0-9]{1,12}$`)
)

// filters son los parámetros de búsqueda que la fuente acepta y el formato
// de cada uno. Además de los que arma sola, deja pasar los otros filtros del
// sitio cuando vienen en una URL pegada.
var filters = map[string]*regexp.Regexp{
	pOperation:         regexp.MustCompile(`^(sale|rent|temporary_rent)$`),
	pType:              idListRe,
	pLocation:          idListRe,
	pRooms:             idListRe,
	pBedrooms:          idListRe,
	pPriceFrom:         numberRe,
	pPriceTo:           numberRe,
	pSort:              regexp.MustCompile(`^(by_price_low|by_price_high|most_recent)$`),
	pCommercial:        regexp.MustCompile(`^(true|false)$`),
	"restrooms":        numberRe,
	"garages":          numberRe,
	"surface_type":     regexp.MustCompile(`^(covered|total)$`),
	"surface_from":     numberRe,
	"surface_to":       numberRe,
	"publication_date": regexp.MustCompile(`^(today|yesterday|last_week|last_15_days|last_30_days|last_45_days)$`),
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s: %s", domain.ErrInvalidQuery, Name, fmt.Sprintf(format, a...))
}

// cleanFilters valida los parámetros de una búsqueda de la API y devuelve
// solo los filtros: sin página, sin tamaño de página y sin país.
func cleanFilters(in url.Values) (url.Values, error) {
	out := url.Values{}
	for key, vals := range in {
		val := ""
		if len(vals) > 0 {
			val = vals[len(vals)-1]
		}
		switch key {
		case pLimit, pOffset:
			continue
		case pCountry:
			if val != "" && val != country {
				return nil, invalid("solo se buscan avisos de Argentina (country=%s)", val)
			}
			continue
		}
		re, ok := filters[key]
		switch {
		case !ok:
			return nil, invalid("filtro desconocido %q", key)
		case val == "":
			continue
		case !re.MatchString(val):
			return nil, invalid("valor inválido en %s=%q", key, val)
		}
		out.Set(key, val)
	}
	if out.Get(pOperation) == "" {
		return nil, invalid("falta la operación (operation=sale|rent|temporary_rent)")
	}
	return out, nil
}

// searchURL arma la URL de la página `page` de una búsqueda ya validada. Los
// parámetros salen ordenados por nombre: la misma búsqueda, la misma URL.
func (s site) searchURL(f url.Values, page int) string {
	v := url.Values{}
	for k, vals := range f {
		v[k] = vals
	}
	if v.Get(pCommercial) == "" {
		v.Set(pCommercial, "false")
	}
	v.Set(pCountry, country)
	v.Set(pLimit, strconv.Itoa(PageSize))
	v.Set(pOffset, strconv.Itoa((max(page, 1)-1)*PageSize))
	return s.api + searchPath + "?" + v.Encode()
}

// queryFilters traduce una búsqueda de portero a los filtros de la API. Lo
// que el sitio no puede filtrar devuelve domain.ErrInvalidQuery.
func queryFilters(q domain.SearchQuery) (url.Values, error) {
	if q.Bathrooms != 0 || q.Garages != 0 || q.Area != nil || q.PublishedWithinDays != 0 || q.MaxAgeYears != nil || q.MortgageReady {
		return nil, invalid("solo se filtra por tipo, operación, ubicación, ambientes, dormitorios y precio (para otros filtros, pegá la URL de la búsqueda con --url)")
	}
	v := url.Values{}
	op, ok := operations[q.Operation]
	if !ok {
		return nil, invalid("operación %q", q.Operation)
	}
	v.Set(pOperation, op)
	if typ := domain.NormalizePropertyType(q.PropertyType); typ != "" && typ != "inmuebles" {
		pt, ok := propertyTypes[typ]
		if !ok {
			return nil, invalid("tipo %q (opciones: departamentos, casas, ph, terrenos, quintas, cocheras, oficinas, locales)", q.PropertyType)
		}
		v.Set(pType, strconv.Itoa(pt.id))
		if pt.commercial {
			v.Set(pCommercial, "true")
		}
	}
	if q.Location != "" {
		id, err := locationID(q.Location)
		if err != nil {
			return nil, err
		}
		v.Set(pLocation, strconv.Itoa(id))
	}
	for _, c := range []struct {
		key, what string
		r         *domain.RoomsRange
	}{{pRooms, "ambientes", q.Rooms}, {pBedrooms, "dormitorios", q.Bedrooms}} {
		list, err := countList(c.r, c.what)
		if err != nil {
			return nil, err
		}
		if list != "" {
			v.Set(c.key, list)
		}
	}
	if q.Price != nil {
		// El sitio publica y filtra todo en dólares.
		if q.Price.Currency != domain.CurrencyUSD && q.Price.Currency != domain.CurrencyUnknown {
			return nil, invalid("el precio se filtra en dólares (--currency USD)")
		}
		if q.Price.Min > 0 {
			v.Set(pPriceFrom, strconv.FormatInt(q.Price.Min, 10))
		}
		if q.Price.Max > 0 {
			v.Set(pPriceTo, strconv.FormatInt(q.Price.Max, 10))
		}
	}
	return v, nil
}

// locationID resuelve el nombre de una ubicación: uno de la tabla, un alias
// o "ubicacion-<id>".
func locationID(name string) (int, error) {
	if rest, ok := strings.CutPrefix(name, "ubicacion-"); ok && numberRe.MatchString(rest) && len(rest) <= 9 {
		if id, err := strconv.Atoi(rest); err == nil && id > 0 {
			return id, nil
		}
	}
	if alias, ok := locationAliases[name]; ok {
		name = alias
	}
	if id, ok := siteLocations[name]; ok {
		return id, nil
	}
	return 0, invalid("ubicación %q: no está entre las que conoce la fuente (usá ubicacion-<id> con el id del sitio, o pegá la URL de la búsqueda con --url)", name)
}

// countList traduce un rango de ambientes o dormitorios a la lista de
// valores que filtra el sitio ("2,3"). El sitio no tiene «N o más».
func countList(r *domain.RoomsRange, what string) (string, error) {
	switch {
	case r == nil:
		return "", nil
	case r.Max == 0:
		return "", invalid("%s %d+: el sitio filtra por valores exactos; usá un rango (%d-%d)", what, r.Min, r.Min, maxCount)
	case r.Max > maxCount:
		return "", invalid("%s %d-%d: el sitio filtra hasta %d", what, r.Min, r.Max, maxCount)
	}
	parts := make([]string, 0, r.Max-r.Min+1)
	for n := r.Min; n <= r.Max; n++ {
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, ","), nil
}

// operationOf devuelve la operación de portero de unos filtros de la API.
func operationOf(f url.Values) domain.Operation {
	for op, name := range operations {
		if name == f.Get(pOperation) {
			return op
		}
	}
	return domain.OperationUnknown
}
