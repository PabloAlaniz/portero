package domain

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidFilter indica un filtro de búsqueda guardada inválido.
var ErrInvalidFilter = errors.New("filtro inválido")

// ListingFilter filtra los avisos de la base (búsquedas guardadas). A
// diferencia de SearchQuery, que arma una URL de la fuente, opera sobre los
// datos ya guardados: tipos y barrios son los valores tal como los publica
// la fuente ("Departamentos", "Retiro").
type ListingFilter struct {
	Operation     Operation   `json:"operation"`
	PropertyTypes []string    `json:"property_types,omitempty"`
	Neighborhoods []string    `json:"neighborhoods,omitempty"`
	Cities        []string    `json:"cities,omitempty"`   // vacío = cualquiera ("Centro" existe en varias)
	Rooms         *RoomsRange `json:"rooms,omitempty"`    // ambientes
	Bedrooms      *RoomsRange `json:"bedrooms,omitempty"` // dormitorios
	// Rango de precio en Currency (los avisos en la otra moneda se comparan
	// convertidos al dólar oficial).
	Currency Currency `json:"currency,omitempty"`
	PriceMin float64  `json:"price_min,omitempty"`
	PriceMax float64  `json:"price_max,omitempty"`
	// Superficie (cubierta o, si no hay, total) en m².
	AreaMin float64 `json:"area_min,omitempty"`
	AreaMax float64 `json:"area_max,omitempty"`
	// Amenities (tags canónicos, ver AmenityTagNames): AmenitiesAll exige
	// todos y AmenitiesAny al menos uno. Incluyen lo detectado en la
	// descripción, no solo lo que trae la ficha.
	AmenitiesAll []string `json:"amenities_all,omitempty"`
	AmenitiesAny []string `json:"amenities_any,omitempty"`
	// IncludeDevelopments suma los emprendimientos (precio "desde").
	IncludeDevelopments bool `json:"include_developments,omitempty"`
	// IncludeDelisted suma los avisos dados de baja.
	IncludeDelisted bool `json:"include_delisted,omitempty"`
}

// Validate verifica que el filtro sea coherente.
func (f ListingFilter) Validate() error {
	if f.Operation == OperationUnknown {
		return fmt.Errorf("%w: elegí una operación", ErrInvalidFilter)
	}
	for _, r := range []*RoomsRange{f.Rooms, f.Bedrooms} {
		if r != nil && !r.Valid() {
			return fmt.Errorf("%w: rango de ambientes/dormitorios", ErrInvalidFilter)
		}
	}
	if f.PriceMin < 0 || f.PriceMax < 0 || (f.PriceMax > 0 && f.PriceMax < f.PriceMin) {
		return fmt.Errorf("%w: rango de precio", ErrInvalidFilter)
	}
	if (f.PriceMin > 0 || f.PriceMax > 0) && f.Currency == CurrencyUnknown {
		return fmt.Errorf("%w: el rango de precio necesita una moneda", ErrInvalidFilter)
	}
	if f.AreaMin < 0 || f.AreaMax < 0 || (f.AreaMax > 0 && f.AreaMax < f.AreaMin) {
		return fmt.Errorf("%w: rango de superficie", ErrInvalidFilter)
	}
	if len(f.PropertyTypes) > 20 || len(f.Neighborhoods) > 100 {
		return fmt.Errorf("%w: demasiados tipos o barrios", ErrInvalidFilter)
	}
	for _, a := range slices.Concat(f.AmenitiesAll, f.AmenitiesAny) {
		if !IsAmenityTag(a) {
			return fmt.Errorf("%w: amenity desconocido %q", ErrInvalidFilter, a)
		}
	}
	return nil
}

// Normalize ordena y limpia las listas (para comparar y guardar).
func (f ListingFilter) Normalize() ListingFilter {
	clean := func(in []string) []string {
		var out []string
		for _, s := range in {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	f.PropertyTypes, f.Neighborhoods, f.Cities = clean(f.PropertyTypes), clean(f.Neighborhoods), clean(f.Cities)
	f.AmenitiesAll, f.AmenitiesAny = clean(f.AmenitiesAll), clean(f.AmenitiesAny)
	// Uno solo en "al menos uno" equivale a exigirlo.
	if len(f.AmenitiesAny) == 1 {
		f.AmenitiesAll = clean(append(f.AmenitiesAll, f.AmenitiesAny...))
		f.AmenitiesAny = nil
	}
	if f.PriceMin == 0 && f.PriceMax == 0 {
		f.Currency = CurrencyUnknown
	}
	return f
}

// Summary describe el filtro en una línea ("Departamentos · venta · Retiro · 2-3 amb.").
func (f ListingFilter) Summary() string {
	var p []string
	if len(f.PropertyTypes) > 0 {
		p = append(p, strings.Join(f.PropertyTypes, ", "))
	}
	p = append(p, string(f.Operation))
	switch n := len(f.Neighborhoods); {
	case n == 0:
		p = append(p, "todos los barrios")
	case n <= 3:
		p = append(p, strings.Join(f.Neighborhoods, ", "))
	default:
		p = append(p, fmt.Sprintf("%d barrios", n))
	}
	if f.Rooms != nil {
		p = append(p, f.Rooms.String()+" amb.")
	}
	if f.Bedrooms != nil {
		p = append(p, f.Bedrooms.String()+" dorm.")
	}
	switch {
	case f.PriceMin > 0 && f.PriceMax > 0:
		p = append(p, FormatMoney(f.PriceMin, f.Currency)+" a "+FormatMoney(f.PriceMax, ""))
	case f.PriceMax > 0:
		p = append(p, "hasta "+FormatMoney(f.PriceMax, f.Currency))
	case f.PriceMin > 0:
		p = append(p, "desde "+FormatMoney(f.PriceMin, f.Currency))
	}
	switch {
	case f.AreaMin > 0 && f.AreaMax > 0:
		p = append(p, fmt.Sprintf("%g a %g m²", f.AreaMin, f.AreaMax))
	case f.AreaMax > 0:
		p = append(p, fmt.Sprintf("hasta %g m²", f.AreaMax))
	case f.AreaMin > 0:
		p = append(p, fmt.Sprintf("desde %g m²", f.AreaMin))
	}
	if len(f.AmenitiesAll) > 0 {
		p = append(p, "con "+strings.Join(f.AmenitiesAll, " y "))
	}
	if len(f.AmenitiesAny) > 0 {
		p = append(p, "con "+strings.Join(f.AmenitiesAny, " o "))
	}
	return strings.Join(p, " · ")
}

// String muestra el rango como se escribe en los filtros: "2", "2-3", "3+".
func (r RoomsRange) String() string {
	switch r.Max {
	case 0:
		return strconv.Itoa(r.Min) + "+"
	case r.Min:
		return strconv.Itoa(r.Min)
	}
	return fmt.Sprintf("%d-%d", r.Min, r.Max)
}

// FormatMoney formatea un monto con separador de miles ("USD 120.000").
func FormatMoney(v float64, c Currency) string {
	if v <= 0 {
		return "consultar"
	}
	s := strconv.FormatInt(int64(v), 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	if c == "" {
		return b.String()
	}
	return string(c) + " " + b.String()
}

// ListingSort es el orden de la tabla de avisos.
type ListingSort string

const (
	SortListingPriceAsc   ListingSort = "precio"
	SortListingPriceDesc  ListingSort = "-precio"
	SortListingM2Asc      ListingSort = "m2"
	SortListingM2Desc     ListingSort = "-m2"
	SortListingNewest     ListingSort = "nuevos"
	SortListingPriceDrops ListingSort = "bajas-precio"
	// Vistas (los avisos sin medición van al final).
	SortListingViews       ListingSort = "vistas"
	SortListingViewsPerDay ListingSort = "vistas-dia"
	SortListingViewsGain   ListingSort = "vistas-suba"
)

// ParseListingSort valida un orden; vacío o desconocido = precio ascendente.
func ParseListingSort(s string) ListingSort {
	switch v := ListingSort(s); v {
	case SortListingPriceAsc, SortListingPriceDesc, SortListingM2Asc, SortListingM2Desc,
		SortListingNewest, SortListingPriceDrops, SortListingViews, SortListingViewsPerDay, SortListingViewsGain:
		return v
	}
	return SortListingPriceAsc
}

// ListingPage pide una página de resultados.
type ListingPage struct {
	Sort   ListingSort
	Offset int
	Limit  int
}

// ListingRow es un aviso de la base resumido para listarlo.
type ListingRow struct {
	ID           string     `json:"id"`
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	PropertyType string     `json:"property_type"`
	Neighborhood string     `json:"neighborhood"`
	Address      string     `json:"address"`
	Price        float64    `json:"price"`
	Currency     Currency   `json:"currency"`
	Expenses     float64    `json:"expenses,omitempty"`
	ExpensesCur  Currency   `json:"expenses_currency,omitempty"`
	AreaM2       float64    `json:"area_m2,omitempty"`
	PricePerM2   float64    `json:"price_per_m2,omitempty"`
	Rooms        int        `json:"rooms,omitempty"`
	Bedrooms     int        `json:"bedrooms,omitempty"`
	Bathrooms    int        `json:"bathrooms,omitempty"`
	Photo        string     `json:"photo,omitempty"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
	DelistedAt   *time.Time `json:"delisted_at,omitempty"`
	// FirstPrice es el primer precio observado en la misma moneda (para ver
	// cuánto cambió desde que está en la base).
	FirstPrice float64 `json:"first_price,omitempty"`
	// Vistas: última medición y la anterior (de otro día). nil = sin medir.
	Views       *int       `json:"views,omitempty"`
	ViewsAt     *time.Time `json:"views_at,omitempty"`
	PrevViews   *int       `json:"prev_views,omitempty"`
	PrevViewsAt *time.Time `json:"prev_views_at,omitempty"`
	// DaysOnline: días publicado según la ficha, a la fecha de ViewsAt.
	DaysOnline *int `json:"days_online,omitempty"`
	// DetailAt: última vez que se leyó la ficha. nil = solo listado.
	DetailAt *time.Time `json:"detail_at,omitempty"`
}

// ViewsPerDay son las vistas por día publicado (ok=false sin medición).
func (r ListingRow) ViewsPerDay() (float64, bool) {
	if r.Views == nil || r.DaysOnline == nil {
		return 0, false
	}
	return float64(*r.Views) / float64(max(*r.DaysOnline, 1)), true
}

// ViewsGain son las vistas sumadas entre las dos últimas mediciones y los
// días entre ellas (ok=false sin dos mediciones).
func (r ListingRow) ViewsGain() (gain int, days float64, ok bool) {
	if r.Views == nil || r.PrevViews == nil || r.ViewsAt == nil || r.PrevViewsAt == nil {
		return 0, 0, false
	}
	return *r.Views - *r.PrevViews, max(r.ViewsAt.Sub(*r.PrevViewsAt).Hours()/24, 1), true
}

// ViewsGainPerDay es la ganancia de vistas por día entre mediciones.
func (r ListingRow) ViewsGainPerDay() (float64, bool) {
	g, d, ok := r.ViewsGain()
	if !ok {
		return 0, false
	}
	return float64(g) / d, true
}

// ViewPoint es una medición de vistas de un aviso.
type ViewPoint struct {
	Views      int       `json:"views"`
	DaysOnline *int      `json:"days_online,omitempty"`
	At         time.Time `json:"at"`
}

// PriceChangePct es la variación desde el primer precio observado.
func (r ListingRow) PriceChangePct() float64 {
	if r.FirstPrice <= 0 || r.Price <= 0 {
		return 0
	}
	return (r.Price - r.FirstPrice) / r.FirstPrice * 100
}

// PricePoint es una observación del historial de un aviso.
type PricePoint struct {
	Kind      string    `json:"kind"` // price | expenses
	Operation Operation `json:"operation,omitempty"`
	Currency  Currency  `json:"currency"`
	Amount    float64   `json:"amount"`
	At        time.Time `json:"at"`
}

// Facet es un valor posible de un filtro con su cantidad de avisos activos.
type Facet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Facets son los valores presentes en la base para armar el formulario.
type Facets struct {
	PropertyTypes []Facet `json:"property_types"`
	Neighborhoods []Facet `json:"neighborhoods"`
	// Amenities en el orden del diccionario (AmenityTagNames).
	Amenities []Facet `json:"amenities"`
}

// FilterStats resume los avisos activos de un filtro en una moneda.
type FilterStats struct {
	Currency Currency `json:"currency"`
	Count    int      `json:"count"`
	PriceP25 float64  `json:"price_p25"`
	PriceP50 float64  `json:"price_p50"`
	PriceP75 float64  `json:"price_p75"`
	// Precio por m² (solo avisos con superficie).
	M2Count int     `json:"m2_count"`
	M2P25   float64 `json:"m2_p25"`
	M2P50   float64 `json:"m2_p50"`
	M2P75   float64 `json:"m2_p75"`
}

// SeriesPoint es el estado de un filtro al cierre de una semana.
type SeriesPoint struct {
	// Week es el lunes (UTC) de la semana; el estado es al cierre (o ahora,
	// si es la semana en curso).
	Week     time.Time `json:"week"`
	Count    int       `json:"count"` // avisos activos con precio en la moneda
	PriceP25 float64   `json:"price_p25,omitempty"`
	PriceP50 float64   `json:"price_p50,omitempty"`
	PriceP75 float64   `json:"price_p75,omitempty"`
	M2P50    float64   `json:"m2_p50,omitempty"`
	New      int       `json:"new"`         // aparecieron en la semana (sin la línea de base)
	Delisted int       `json:"delisted"`    // se dieron de baja en la semana
	Drops    int       `json:"price_drops"` // bajas de precio observadas en la semana
}

// Series es la evolución semanal de un filtro en una moneda.
type Series struct {
	Currency Currency      `json:"currency"`
	Points   []SeriesPoint `json:"points"`
}

// WithData devuelve los puntos desde la primera semana con avisos.
func (s Series) WithData() []SeriesPoint {
	for i, p := range s.Points {
		if p.Count > 0 {
			return s.Points[i:]
		}
	}
	return nil
}

// Change compara la mediana de la última semana con la de weeksAgo antes
// (en %). ok=false si falta alguna de las dos.
func (s Series) Change(weeksAgo int) (pct float64, ok bool) {
	pts := s.WithData()
	if len(pts) <= weeksAgo || weeksAgo <= 0 {
		return 0, false
	}
	prev, cur := pts[len(pts)-1-weeksAgo].PriceP50, pts[len(pts)-1].PriceP50
	if prev <= 0 || cur <= 0 {
		return 0, false
	}
	return (cur - prev) / prev * 100, true
}

// CurrencySharePoint son los avisos activos por moneda al cierre de una semana.
type CurrencySharePoint struct {
	Week time.Time `json:"week"`
	ARS  int       `json:"ars"`
	USD  int       `json:"usd"`
}

// USDPct es el porcentaje publicado en dólares (ok=false sin avisos).
func (p CurrencySharePoint) USDPct() (float64, bool) {
	n := p.ARS + p.USD
	if n == 0 {
		return 0, false
	}
	return float64(p.USD) / float64(n) * 100, true
}

// ResultItem es un aviso de una búsqueda con lo que hace falta para
// analizarla (el tablero de resultados de la web local): la fila más datos
// de la ficha.
type ResultItem struct {
	ListingRow
	// SearchURL es la página de la fuente donde se encontró el aviso.
	SearchURL    string     `json:"search_url,omitempty"`
	AgeYears     *int       `json:"age_years,omitempty"`
	Garages      *int       `json:"garages,omitempty"`
	Publisher    string     `json:"publisher,omitempty"`
	Amenities    []string   `json:"amenities,omitempty"`
	PublishedAt  *time.Time `json:"published_at,omitempty"`
	DetailLoaded bool       `json:"detail_loaded"`
}
