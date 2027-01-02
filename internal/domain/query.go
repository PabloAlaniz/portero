package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Operation es el tipo de operación inmobiliaria.
type Operation string

const (
	OperationSale     Operation = "venta"
	OperationRent     Operation = "alquiler"
	OperationTempRent Operation = "alquiler-temporal"
	OperationUnknown  Operation = ""
)

// ParseOperation acepta slugs y etiquetas ("Alquiler", "alquiler temporal", "venta").
func ParseOperation(s string) Operation {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	switch s {
	case "venta", "sale", "sell":
		return OperationSale
	case "alquiler", "rent":
		return OperationRent
	case "alquiler-temporal", "temporal", "temporary-rent":
		return OperationTempRent
	}
	return OperationUnknown
}

// DefaultCurrency es la moneda natural para partir búsquedas por precio:
// venta en dólares, alquileres en pesos. Solo se parte en fuentes que filtran
// convirtiendo entre monedas (ver ports.SourcePolicy.PriceSplit).
func (o Operation) DefaultCurrency() Currency {
	if o == OperationSale {
		return CurrencyUSD
	}
	return CurrencyARS
}

// SortOrder fija el orden de los resultados. El orden por defecto de una
// fuente ("relevantes") puede variar entre pedidos, lo que produce duplicados
// y huecos al paginar; por eso siempre usamos un orden determinista.
type SortOrder string

const (
	// SortPriceAsc es el orden por defecto: estable al paginar.
	SortPriceAsc  SortOrder = "precio-ascendente"
	SortPriceDesc SortOrder = "precio-descendente"
	SortNewest    SortOrder = "publicado-descendente"
	// SortRelevance es el orden de la fuente (no determinista). Solo para depurar.
	SortRelevance SortOrder = ""
)

// ParseSortOrder valida un orden recibido por CLI/config.
func ParseSortOrder(s string) (SortOrder, error) {
	switch SortOrder(strings.ToLower(strings.TrimSpace(s))) {
	case SortPriceAsc, "precio", "price-asc":
		return SortPriceAsc, nil
	case SortPriceDesc, "price-desc":
		return SortPriceDesc, nil
	case SortNewest, "newest", "recientes":
		return SortNewest, nil
	case "relevantes", "relevance", "none":
		return SortRelevance, nil
	}
	return "", fmt.Errorf("orden desconocido %q", s)
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// SearchQuery describe una búsqueda de avisos de forma independiente de la URL.
type SearchQuery struct {
	Operation    Operation   `json:"operation"`
	PropertyType string      `json:"property_type"` // slug: departamentos, casas, ph, ...
	Location     string      `json:"location"`      // slug: palermo, capital-federal, ...
	Price        *PriceRange `json:"price,omitempty"`
	Rooms        *RoomsRange `json:"rooms,omitempty"` // ambientes
	Sort         SortOrder   `json:"sort"`
	// Filtros adicionales. Una fuente que no admite alguno (o alguno de sus
	// valores) devuelve ErrInvalidQuery al armar la URL.
	Bedrooms  *RoomsRange `json:"bedrooms,omitempty"`  // dormitorios
	Bathrooms int         `json:"bathrooms,omitempty"` // mínimo de baños (0 = sin filtro)
	Garages   int         `json:"garages,omitempty"`   // mínimo de cocheras (0 = sin filtro)
	Area      *AreaRange  `json:"area,omitempty"`      // superficie en m²
	// PublishedWithinDays: publicados en los últimos N días.
	PublishedWithinDays int `json:"published_within_days,omitempty"`
	// MaxAgeYears: antigüedad máxima; 0 = a estrenar. Nil = sin filtro.
	MaxAgeYears *int `json:"max_age_years,omitempty"`
	// MortgageReady: solo avisos aptos para crédito hipotecario.
	MortgageReady bool `json:"mortgage_ready,omitempty"`
	// Native es una búsqueda armada a mano en la fuente, en su propio formato
	// (p. ej. la ruta de una URL de búsqueda pegada del navegador). Solo la
	// interpreta la fuente; si está, tiene prioridad sobre los demás campos.
	Native string `json:"native,omitempty"`
	// Source es la fuente a consultar; vacío = la fuente por defecto.
	Source SourceID `json:"source,omitempty"`
}

// Errores de validación de la búsqueda.
var (
	ErrInvalidQuery = errors.New("búsqueda inválida")
)

// Validate verifica que la búsqueda sea construible.
func (q SearchQuery) Validate() error {
	if q.Source != "" && !q.Source.Valid() {
		return fmt.Errorf("%w: fuente %q", ErrInvalidQuery, q.Source)
	}
	if q.Native != "" {
		if strings.TrimSpace(q.Native) == "" || strings.ContainsAny(q.Native, " \t\n") {
			return fmt.Errorf("%w: búsqueda nativa %q", ErrInvalidQuery, q.Native)
		}
		return nil
	}
	if q.Operation == OperationUnknown {
		return fmt.Errorf("%w: falta la operación (venta|alquiler|alquiler-temporal)", ErrInvalidQuery)
	}
	if q.PropertyType != "" && !slugRe.MatchString(q.PropertyType) {
		return fmt.Errorf("%w: tipo %q", ErrInvalidQuery, q.PropertyType)
	}
	if q.Location != "" && !slugRe.MatchString(q.Location) {
		return fmt.Errorf("%w: ubicación %q (usá el slug, p. ej. villa-urquiza)", ErrInvalidQuery, q.Location)
	}
	if q.Rooms != nil && !q.Rooms.Valid() {
		return fmt.Errorf("%w: ambientes %d-%d", ErrInvalidQuery, q.Rooms.Min, q.Rooms.Max)
	}
	if q.Price != nil && !q.Price.Valid() {
		return fmt.Errorf("%w: rango de precio %d-%d", ErrInvalidQuery, q.Price.Min, q.Price.Max)
	}
	return q.validateFilters()
}

func (q SearchQuery) validateFilters() error {
	if q.Bedrooms != nil && !q.Bedrooms.Valid() {
		return fmt.Errorf("%w: dormitorios %d-%d", ErrInvalidQuery, q.Bedrooms.Min, q.Bedrooms.Max)
	}
	if q.Bathrooms < 0 || q.Bathrooms > 20 {
		return fmt.Errorf("%w: baños %d", ErrInvalidQuery, q.Bathrooms)
	}
	if q.Garages < 0 || q.Garages > 20 {
		return fmt.Errorf("%w: cocheras %d", ErrInvalidQuery, q.Garages)
	}
	if q.Area != nil && !q.Area.Valid() {
		return fmt.Errorf("%w: superficie %d-%d", ErrInvalidQuery, q.Area.Min, q.Area.Max)
	}
	// Cada fuente acepta solo algunos valores: los valida al armar la URL.
	if q.PublishedWithinDays < 0 || q.PublishedWithinDays > 365 {
		return fmt.Errorf("%w: publicados en los últimos %d días", ErrInvalidQuery, q.PublishedWithinDays)
	}
	if q.MaxAgeYears != nil && (*q.MaxAgeYears < 0 || *q.MaxAgeYears > 200) {
		return fmt.Errorf("%w: antigüedad hasta %d años", ErrInvalidQuery, *q.MaxAgeYears)
	}
	return nil
}

// AreaMax representa "sin tope" en un rango de superficie (50+ = 50 a AreaMax).
const AreaMax = 999_999

// AreaRange filtra por superficie en m². Covered elige cubierta en vez de total.
type AreaRange struct {
	Min     int  `json:"min"`
	Max     int  `json:"max"`
	Covered bool `json:"covered,omitempty"`
}

// Valid indica si el rango es coherente.
func (r AreaRange) Valid() bool { return r.Min >= 0 && r.Max > 0 && r.Max >= r.Min && r.Max <= AreaMax }

// ParseAreaRange interpreta "50-100" y "50+" (50 o más).
func ParseAreaRange(s string, covered bool) (AreaRange, error) {
	s = strings.TrimSpace(s)
	r := AreaRange{Covered: covered, Max: AreaMax}
	var err error
	if strings.HasSuffix(s, "+") {
		_, err = fmt.Sscanf(strings.TrimSuffix(s, "+"), "%d", &r.Min)
	} else {
		_, err = fmt.Sscanf(s, "%d-%d", &r.Min, &r.Max)
	}
	if err != nil || !r.Valid() {
		return AreaRange{}, fmt.Errorf("%w: superficie %q (usá 50-100 o 50+)", ErrInvalidQuery, s)
	}
	return r, nil
}

// WithPrice devuelve una copia de la búsqueda con el rango de precio indicado.
func (q SearchQuery) WithPrice(r PriceRange) SearchQuery {
	q.Price = &r
	return q
}

// Splittable indica si la búsqueda se puede partir por precio.
func (q SearchQuery) Splittable() bool {
	if q.Native != "" {
		return false
	}
	return q.Price == nil || q.Price.Max-q.Price.Min >= 1
}

// EffectivePriceRange devuelve el rango a usar para partir: el informado o el
// rango completo en la moneda cur (vacía = la habitual de la operación).
func (q SearchQuery) EffectivePriceRange(cur Currency) PriceRange {
	if q.Price != nil {
		return *q.Price
	}
	if cur == CurrencyUnknown {
		cur = q.Operation.DefaultCurrency()
	}
	return PriceRange{Min: 1, Max: 999_999_999, Currency: cur}
}

// Slugify convierte un texto libre ("Villa Urquiza") en slug ("villa-urquiza").
func Slugify(s string) string {
	repl := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
		"Á", "a", "É", "e", "Í", "i", "Ó", "o", "Ú", "u", "Ñ", "n")
	s = strings.ToLower(repl.Replace(strings.TrimSpace(s)))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// RoomsRange filtra por cantidad de ambientes. Max == 0 significa "sin
// máximo" (N o más); Min == Max, exactamente N.
type RoomsRange struct {
	Min int `json:"min"`
	Max int `json:"max,omitempty"`
}

// Valid indica si el rango es coherente.
func (r RoomsRange) Valid() bool {
	return r.Min >= 1 && r.Min <= 20 && (r.Max == 0 || (r.Max >= r.Min && r.Max <= 20))
}

// ParseRoomsRange interpreta "2" (exactamente 2), "2-3" (de 2 a 3) y "3+" (3 o más).
func ParseRoomsRange(s string) (RoomsRange, error) {
	s = strings.TrimSpace(s)
	var r RoomsRange
	var err error
	switch {
	case strings.HasSuffix(s, "+"):
		_, err = fmt.Sscanf(strings.TrimSuffix(s, "+"), "%d", &r.Min)
	case strings.Contains(s, "-"):
		_, err = fmt.Sscanf(s, "%d-%d", &r.Min, &r.Max)
	default:
		_, err = fmt.Sscanf(s, "%d", &r.Min)
		r.Max = r.Min
	}
	if err != nil || !r.Valid() {
		return RoomsRange{}, fmt.Errorf("%w: ambientes %q (usá 2, 2-3 o 3+)", ErrInvalidQuery, s)
	}
	return r, nil
}

// propertyTypeAliases mapea nombres cómodos al vocabulario canónico de tipos
// (cada fuente traduce esos slugs a los suyos).
var propertyTypeAliases = map[string]string{
	"departamento": "departamentos", "deptos": "departamentos", "depto": "departamentos",
	"casa": "casas", "phs": "ph", "terreno": "terrenos", "lotes": "terrenos",
	"oficina": "oficinas-comerciales", "oficinas": "oficinas-comerciales",
	"local": "locales-comerciales", "locales": "locales-comerciales",
	"quinta": "quintas-vacacionales", "quintas": "quintas-vacacionales",
	"todos": "inmuebles", "propiedades": "inmuebles",
}

// NormalizePropertyType convierte "oficinas" en "oficinas-comerciales",
// "quintas" en "quintas-vacacionales", etc.
func NormalizePropertyType(s string) string {
	slug := Slugify(s)
	if v, ok := propertyTypeAliases[slug]; ok {
		return v
	}
	return slug
}
