package domain

import (
	"fmt"
	"strings"
)

// Currency es la moneda de un precio.
type Currency string

const (
	CurrencyARS     Currency = "ARS"
	CurrencyUSD     Currency = "USD"
	CurrencyUnknown Currency = ""
)

// ParseCurrency normaliza las formas habituales de expresar la moneda
// ("$", "ARS", "USD", "U$S", "1", "2", "pesos", "dolar").
func ParseCurrency(s string) Currency {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "$", "ARS", "PESOS", "$ARS":
		return CurrencyARS
	case "USD", "U$S", "US$", "DOLAR", "DÓLAR", "DOLARES", "DÓLARES":
		return CurrencyUSD
	default:
		return CurrencyUnknown
	}
}

// Price es un monto en una moneda, opcionalmente asociado a una operación
// (un mismo aviso puede publicarse en venta y alquiler a la vez).
type Price struct {
	Amount    float64   `json:"amount"`
	Currency  Currency  `json:"currency"`
	Operation Operation `json:"operation,omitempty"`
}

// IsZero indica si el precio no está informado ("Consultar precio").
func (p Price) IsZero() bool { return p.Amount <= 0 }

// Montos hasta los que un precio publicado se considera simbólico: hay
// anunciantes que cargan "1" (o un número igual de chico) para no mostrar el
// precio. Ningún aviso real de inmuebles está por debajo, ni por día.
const (
	symbolicMaxUSD = 10
	symbolicMaxARS = 1000
)

// SymbolicPriceMax devuelve el monto máximo que se toma como simbólico en la
// moneda dada.
func SymbolicPriceMax(c Currency) float64 {
	if c == CurrencyARS {
		return symbolicMaxARS
	}
	return symbolicMaxUSD
}

// IsSymbolic indica si el precio está informado pero es un valor de relleno
// (p. ej. "USD 1"): no sirve para ordenar ni para estadísticas.
func (p Price) IsSymbolic() bool {
	return p.Amount > 0 && p.Amount <= SymbolicPriceMax(p.Currency)
}

func (p Price) String() string {
	if p.IsZero() {
		return "consultar"
	}
	return fmt.Sprintf("%s %.0f", p.Currency, p.Amount)
}

// PriceRange es un rango de precio inclusivo usado para filtrar y partir búsquedas.
type PriceRange struct {
	Min      int64    `json:"min"`
	Max      int64    `json:"max"`
	Currency Currency `json:"currency"`
}

// Valid indica si el rango es coherente.
func (r PriceRange) Valid() bool { return r.Min >= 0 && r.Max >= r.Min && r.Max > 0 }

// Split parte el rango en dos mitades contiguas usando la media geométrica,
// porque los precios se distribuyen en órdenes de magnitud. ok=false si ya no
// se puede partir.
func (r PriceRange) Split() (lo, hi PriceRange, ok bool) {
	if !r.Valid() || r.Max-r.Min < 1 {
		return r, r, false
	}
	minV := r.Min
	if minV < 1 {
		minV = 1
	}
	mid := isqrt(minV * r.Max)
	if mid >= r.Max {
		mid = r.Max - 1
	}
	if mid < r.Min {
		mid = r.Min
	}
	return PriceRange{Min: r.Min, Max: mid, Currency: r.Currency},
		PriceRange{Min: mid + 1, Max: r.Max, Currency: r.Currency}, true
}

// isqrt calcula floor(sqrt(n)) sin usar floats para evitar errores de redondeo.
func isqrt(n int64) int64 {
	if n < 2 {
		return n
	}
	x := n
	y := (x + 1) / 2
	for y < x {
		x = y
		y = (x + n/x) / 2
	}
	return x
}
