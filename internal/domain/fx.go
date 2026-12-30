package domain

import (
	"strconv"
	"strings"
	"time"
)

// ExchangeRate es la cotización del dólar oficial de un día.
type ExchangeRate struct {
	ARSPerUSD float64
	Day       time.Time // día de la cotización (sin hora)
	Source    string    // quién la publica ("BCRA")
	FetchedAt time.Time // cuándo se consultó
}

// Label es el valor en pesos con dos decimales ("1.630,50").
func (r ExchangeRate) Label() string {
	whole, cents, _ := strings.Cut(strconv.FormatFloat(r.ARSPerUSD, 'f', 2, 64), ".")
	n, _ := strconv.ParseFloat(whole, 64)
	return FormatMoney(n, "") + "," + cents
}

// ComparesPrices indica si el orden compara montos entre avisos y necesita
// llevarlos a una misma moneda.
func (s ListingSort) ComparesPrices() bool {
	switch s {
	case SortListingPriceAsc, SortListingPriceDesc, SortListingM2Asc, SortListingM2Desc:
		return true
	}
	return false
}
