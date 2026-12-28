package domain

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ListingSummary es la versión resumida de un aviso para reportes.
type ListingSummary struct {
	Source       SourceID  `json:"source"`
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	Title        string    `json:"title"`
	PropertyType string    `json:"property_type,omitempty"`
	Neighborhood string    `json:"neighborhood,omitempty"`
	Price        float64   `json:"price,omitempty"`
	Currency     Currency  `json:"currency,omitempty"`
	At           time.Time `json:"at"` // primera vez visto o fecha de baja, según la lista
}

// PriceChange es un cambio de precio o de expensas observado.
type PriceChange struct {
	ListingSummary
	Kind     string  `json:"kind"` // price | expenses
	Previous float64 `json:"previous"`
	Current  float64 `json:"current"`
}

// Pct es la variación porcentual.
func (c PriceChange) Pct() float64 {
	if c.Previous == 0 {
		return 0
	}
	return (c.Current - c.Previous) / c.Previous * 100
}

// Changes es lo que cambió desde un momento dado.
type Changes struct {
	Since        time.Time        `json:"since"`
	RunID        int64            `json:"run_id,omitempty"` // si el diff es de una corrida`
	New          []ListingSummary `json:"new"`
	Delisted     []ListingSummary `json:"delisted"`
	PriceChanges []PriceChange    `json:"price_changes"`
}

// Empty indica si no hubo cambios.
func (c Changes) Empty() bool { return len(c.New)+len(c.Delisted)+len(c.PriceChanges) == 0 }

// MarketSample es un aviso activo con precio y superficie, para estadísticas.
type MarketSample struct {
	Neighborhood string
	PropertyType string
	Rooms        int // 0 = sin dato
	Operation    Operation
	Price        float64
	Currency     Currency
	AreaM2       float64
	FirstSeen    time.Time
}

// Dimensiones por las que se pueden agrupar las estadísticas.
const (
	GroupNeighborhood = "barrio"
	GroupType         = "tipo"
	GroupRooms        = "ambientes"
	GroupMonth        = "mes"
)

// GroupDimensions son las dimensiones válidas.
var GroupDimensions = []string{GroupNeighborhood, GroupType, GroupRooms, GroupMonth}

// DefaultFXRate son los pesos por dólar que usa la web local para unificar
// monedas si el usuario no indica otro (se edita en la página o con
// `portero app --fx-rate`). Es una referencia, no una cotización en vivo.
const DefaultFXRate = 1450.0

// MarketQuery configura el resumen.
type MarketQuery struct {
	GroupBy  []string
	Currency Currency // moneda del resultado
	// FXRate son pesos por dólar; si es 0, los avisos en la otra moneda se
	// descartan en vez de convertirse.
	FXRate float64
	// MinSamples descarta grupos con menos avisos (ruido).
	MinSamples int
}

// MarketGroup es una fila del resumen.
type MarketGroup struct {
	Keys          map[string]string `json:"keys"`
	N             int               `json:"n"`
	PerM2P25      float64           `json:"price_m2_p25"`
	PerM2Median   float64           `json:"price_m2_median"`
	PerM2P75      float64           `json:"price_m2_p75"`
	PriceMedian   float64           `json:"price_median"`
	AreaMedianM2  float64           `json:"area_median_m2"`
	Currency      Currency          `json:"currency"`
	keyForSorting string
}

// MarketSummary es el resultado completo.
type MarketSummary struct {
	Groups []MarketGroup `json:"groups"`
	// Skipped son avisos descartados por estar en otra moneda sin --fx-rate.
	Skipped int `json:"skipped_other_currency"`
}

// Validate verifica la consulta.
func (q MarketQuery) Validate() error {
	for _, g := range q.GroupBy {
		if !slices.Contains(GroupDimensions, g) {
			return fmt.Errorf("%w: agrupar por %q (opciones: %s)", ErrInvalidQuery, g, strings.Join(GroupDimensions, ", "))
		}
	}
	if q.Currency != CurrencyARS && q.Currency != CurrencyUSD {
		return fmt.Errorf("%w: moneda %q", ErrInvalidQuery, q.Currency)
	}
	if q.FXRate < 0 {
		return fmt.Errorf("%w: tipo de cambio %v", ErrInvalidQuery, q.FXRate)
	}
	return nil
}

// convert lleva un monto a la moneda pedida; ok=false si no se puede.
func (q MarketQuery) convert(amount float64, from Currency) (float64, bool) {
	switch {
	case from == q.Currency:
		return amount, true
	case q.FXRate <= 0:
		return 0, false
	case from == CurrencyARS && q.Currency == CurrencyUSD:
		return amount / q.FXRate, true
	case from == CurrencyUSD && q.Currency == CurrencyARS:
		return amount * q.FXRate, true
	}
	return 0, false
}

// SummarizeMarket agrupa las muestras y calcula cuartiles de precio por m².
func SummarizeMarket(samples []MarketSample, q MarketQuery) (MarketSummary, error) {
	if err := q.Validate(); err != nil {
		return MarketSummary{}, err
	}
	type acc struct {
		keys               map[string]string
		perM2, price, area []float64
	}
	groups := map[string]*acc{}
	var out MarketSummary
	for _, s := range samples {
		if s.Price <= 0 || s.AreaM2 <= 0 {
			continue
		}
		price, ok := q.convert(s.Price, s.Currency)
		if !ok {
			out.Skipped++
			continue
		}
		keys := make(map[string]string, len(q.GroupBy))
		parts := make([]string, 0, len(q.GroupBy))
		for _, g := range q.GroupBy {
			v := sampleKey(s, g)
			keys[g] = v
			parts = append(parts, v)
		}
		k := strings.Join(parts, "\x00")
		a := groups[k]
		if a == nil {
			a = &acc{keys: keys}
			groups[k] = a
		}
		a.perM2 = append(a.perM2, price/s.AreaM2)
		a.price = append(a.price, price)
		a.area = append(a.area, s.AreaM2)
	}
	for k, a := range groups {
		if len(a.perM2) < q.MinSamples {
			continue
		}
		out.Groups = append(out.Groups, MarketGroup{
			Keys: a.keys, N: len(a.perM2), Currency: q.Currency,
			PerM2P25: Quantile(a.perM2, 0.25), PerM2Median: Quantile(a.perM2, 0.5), PerM2P75: Quantile(a.perM2, 0.75),
			PriceMedian: Quantile(a.price, 0.5), AreaMedianM2: Quantile(a.area, 0.5),
			keyForSorting: k,
		})
	}
	// Orden estable: por mes (si agrupa por mes) y después por cantidad de avisos.
	slices.SortFunc(out.Groups, func(a, b MarketGroup) int {
		if a.Keys[GroupMonth] != b.Keys[GroupMonth] {
			return strings.Compare(a.Keys[GroupMonth], b.Keys[GroupMonth])
		}
		if a.N != b.N {
			return b.N - a.N
		}
		return strings.Compare(a.keyForSorting, b.keyForSorting)
	})
	return out, nil
}

func sampleKey(s MarketSample, dim string) string {
	switch dim {
	case GroupNeighborhood:
		if s.Neighborhood == "" {
			return "(sin barrio)"
		}
		return s.Neighborhood
	case GroupType:
		if s.PropertyType == "" {
			return "(sin tipo)"
		}
		return s.PropertyType
	case GroupRooms:
		switch {
		case s.Rooms <= 0:
			return "?"
		case s.Rooms >= 5:
			return "5+"
		}
		return strconv.Itoa(s.Rooms)
	case GroupMonth:
		return s.FirstSeen.UTC().Format("2006-01")
	}
	return ""
}

// Quantile calcula el cuantil q (0..1) con interpolación lineal (tipo 7, el
// de R y numpy por defecto). No modifica xs.
func Quantile(xs []float64, q float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	pos := q * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}

// SetKey completa Source e ID a partir de la clave "fuente/id" con la que
// se guarda el aviso (ver ListingRef). Una clave sin fuente queda como id.
func (s *ListingSummary) SetKey(key string) {
	if ref, err := ParseListingRef(key); err == nil {
		s.Source, s.ID = ref.Source, ref.ID
		return
	}
	s.ID = key
}
