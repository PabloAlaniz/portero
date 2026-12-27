package web

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Nombres de los parámetros del filtro (en la URL y en el formulario).
const (
	pOp     = "op"
	pType   = "tipo"
	pBarrio = "barrio"
	pRooms  = "amb"
	pBeds   = "dorm"
	pCur    = "moneda"
	pPMin   = "pmin"
	pPMax   = "pmax"
	pAMin   = "m2min"
	pAMax   = "m2max"
	pDev    = "emprend"
	pDel    = "bajas"
	pAmAll  = "con"        // amenities: todos
	pAmAny  = "con_alguno" // amenities: al menos uno
)

// parseFilter lee un filtro de un formulario o query string.
func parseFilter(v url.Values) (domain.ListingFilter, error) {
	f := domain.ListingFilter{
		Operation:           domain.ParseOperation(v.Get(pOp)),
		PropertyTypes:       v[pType],
		Neighborhoods:       v[pBarrio],
		AmenitiesAll:        v[pAmAll],
		AmenitiesAny:        v[pAmAny],
		IncludeDevelopments: v.Get(pDev) == "1",
		IncludeDelisted:     v.Get(pDel) == "1",
	}
	if f.Operation == domain.OperationUnknown {
		f.Operation = domain.OperationSale
	}
	rng := func(key, label string) (*domain.RoomsRange, error) {
		s := strings.TrimSpace(v.Get(key))
		if s == "" {
			return nil, nil
		}
		r, err := domain.ParseRoomsRange(s)
		if err != nil {
			return nil, fmt.Errorf("%s: usá 2, 2-3 o 3+", label)
		}
		return &r, nil
	}
	var err error
	if f.Rooms, err = rng(pRooms, "ambientes"); err != nil {
		return f, err
	}
	if f.Bedrooms, err = rng(pBeds, "dormitorios"); err != nil {
		return f, err
	}
	num := func(key, label string) (float64, error) {
		s := strings.TrimSpace(v.Get(key))
		if s == "" {
			return 0, nil
		}
		// Se aceptan separadores de miles: "200.000".
		s = strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), " ", "")
		n, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s: número inválido", label)
		}
		return n, nil
	}
	if f.PriceMin, err = num(pPMin, "precio mínimo"); err != nil {
		return f, err
	}
	if f.PriceMax, err = num(pPMax, "precio máximo"); err != nil {
		return f, err
	}
	if f.AreaMin, err = num(pAMin, "superficie mínima"); err != nil {
		return f, err
	}
	if f.AreaMax, err = num(pAMax, "superficie máxima"); err != nil {
		return f, err
	}
	if f.PriceMin > 0 || f.PriceMax > 0 {
		f.Currency = domain.ParseCurrency(v.Get(pCur))
		if f.Currency == domain.CurrencyUnknown {
			f.Currency = f.Operation.DefaultCurrency()
		}
	}
	f = f.Normalize()
	return f, f.Validate()
}

// filterValues es el inverso de parseFilter (links que conservan el filtro).
func filterValues(f domain.ListingFilter) url.Values {
	v := url.Values{}
	v.Set(pOp, string(f.Operation))
	for _, t := range f.PropertyTypes {
		v.Add(pType, t)
	}
	for _, b := range f.Neighborhoods {
		v.Add(pBarrio, b)
	}
	if f.Rooms != nil {
		v.Set(pRooms, f.Rooms.String())
	}
	if f.Bedrooms != nil {
		v.Set(pBeds, f.Bedrooms.String())
	}
	set := func(k string, n float64) {
		if n > 0 {
			v.Set(k, strconv.FormatFloat(n, 'f', -1, 64))
		}
	}
	set(pPMin, f.PriceMin)
	set(pPMax, f.PriceMax)
	set(pAMin, f.AreaMin)
	set(pAMax, f.AreaMax)
	if f.Currency != "" {
		v.Set(pCur, string(f.Currency))
	}
	for _, a := range f.AmenitiesAll {
		v.Add(pAmAll, a)
	}
	for _, a := range f.AmenitiesAny {
		v.Add(pAmAny, a)
	}
	if f.IncludeDevelopments {
		v.Set(pDev, "1")
	}
	if f.IncludeDelisted {
		v.Set(pDel, "1")
	}
	return v
}

// pageParam lee un entero positivo de la query (página, días).
func intParam(v url.Values, key string, def, minV, maxV int) int {
	n, err := strconv.Atoi(v.Get(key))
	if err != nil {
		return def
	}
	return min(max(n, minV), maxV)
}

// filterView es el filtro tal como lo muestra el formulario (más el nombre
// de la búsqueda cuando se está guardando).
type filterView struct {
	domain.ListingFilter
	Name string
}
