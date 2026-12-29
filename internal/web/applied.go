package web

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// --- filtros aplicados y búsqueda sin resultados -------------------------------

// appliedFilter es un filtro activo, tal como se muestra arriba de los
// resultados: su texto y el link que lo quita.
type appliedFilter struct {
	Label  string
	Remove string // URL de la misma búsqueda sin este filtro
}

// appliedFilters arma la lista de filtros activos de una exploración. La
// operación no entra: no se quita, se cambia.
func appliedFilters(f domain.ListingFilter, q url.Values) []appliedFilter {
	var out []appliedFilter
	without := func(key, value string) string {
		v := url.Values{}
		for k, vs := range q {
			for _, x := range vs {
				if k == key && (value == "" || x == value) {
					continue
				}
				v.Add(k, x)
			}
		}
		// Sin rango de precio la moneda no filtra nada.
		if !v.Has(pPMin) && !v.Has(pPMax) {
			v.Del(pCur)
		}
		return "/explore?" + v.Encode()
	}
	add := func(label, key, value string) {
		out = append(out, appliedFilter{Label: label, Remove: without(key, value)})
	}
	for _, t := range f.PropertyTypes {
		add(t, pType, t)
	}
	for _, b := range f.Neighborhoods {
		add(b, pBarrio, b)
	}
	if f.Rooms != nil {
		add(f.Rooms.String()+" amb.", pRooms, "")
	}
	if f.Bedrooms != nil {
		add(f.Bedrooms.String()+" dorm.", pBeds, "")
	}
	if f.PriceMin > 0 {
		add("desde "+domain.FormatMoney(f.PriceMin, f.Currency), pPMin, "")
	}
	if f.PriceMax > 0 {
		add("hasta "+domain.FormatMoney(f.PriceMax, f.Currency), pPMax, "")
	}
	if f.AreaMin > 0 {
		add("desde "+formatNumber(f.AreaMin)+" m²", pAMin, "")
	}
	if f.AreaMax > 0 {
		add("hasta "+formatNumber(f.AreaMax)+" m²", pAMax, "")
	}
	for _, a := range f.AmenitiesAll {
		add("con "+a, pAmAll, a)
	}
	for _, a := range f.AmenitiesAny {
		add("o "+a, pAmAny, a)
	}
	if f.IncludeDevelopments {
		add("con emprendimientos", pDev, "")
	}
	if f.IncludeDelisted {
		add("con dados de baja", pDel, "")
	}
	return out
}

// canonNeighborhoods corrige los barrios escritos a mano ("palermo",
// "nunez") al nombre con el que están guardados, si existe.
func canonNeighborhoods(in []string, facets []domain.Facet) []string {
	bySlug := make(map[string]string, len(facets))
	for _, fc := range facets {
		if _, ok := bySlug[domain.Slugify(fc.Value)]; !ok {
			bySlug[domain.Slugify(fc.Value)] = fc.Value
		}
	}
	out := make([]string, 0, len(in))
	for _, b := range in {
		if v, ok := bySlug[domain.Slugify(b)]; ok {
			b = v
		}
		out = append(out, b)
	}
	return out
}

// emptyResults explica una búsqueda sin avisos y qué hacer con ella.
type emptyResults struct {
	// NoData: la zona todavía no está en la base (nadie la buscó). Si es
	// false, hay avisos de la zona pero el resto de los filtros no deja ninguno.
	NoData bool
	// Where es la zona en palabras ("Palermo", "Palermo y Belgrano").
	Where string
	// What es la búsqueda a correr, en palabras de quien busca.
	What string
	// Commands son las mismas búsquedas para la terminal, una por barrio.
	Commands []string
	// Loosen son los filtros que se pueden quitar para ver avisos.
	Loosen  []appliedFilter
	ZoneURL string // la zona sin el resto de los filtros
}

// maxEmptyCommands acota los comandos que se muestran (uno por barrio).
const maxEmptyCommands = 3

func (s *Server) explainEmpty(ctx context.Context, f domain.ListingFilter, chips []appliedFilter) (*emptyResults, error) {
	e := &emptyResults{Where: joinNames(f.Neighborhoods), What: searchInWords(f)}
	zone := domain.ListingFilter{Operation: f.Operation, Neighborhoods: f.Neighborhoods}
	e.ZoneURL = "/explore?" + filterValues(zone).Encode()
	e.NoData = len(f.Neighborhoods) > 0
	if e.NoData {
		stats, err := s.d.Listings.FilterStats(ctx, zone)
		if err != nil {
			return nil, err
		}
		for _, st := range stats {
			if st.Count > 0 {
				e.NoData = false
			}
		}
	}
	if !e.NoData {
		for _, c := range chips {
			if !slices.Contains(f.Neighborhoods, c.Label) {
				e.Loosen = append(e.Loosen, c)
			}
		}
		return e, nil
	}
	for i, b := range f.Neighborhoods {
		if i == maxEmptyCommands {
			break
		}
		e.Commands = append(e.Commands, searchCommand(f, b))
	}
	return e, nil
}

// searchCommand es la búsqueda del filtro para un barrio, lista para pegar
// en la terminal.
func searchCommand(f domain.ListingFilter, barrio string) string {
	p := []string{"portero search", "--operation", string(f.Operation), "--location", domain.Slugify(barrio)}
	if len(f.PropertyTypes) == 1 {
		p = append(p, "--type", domain.Slugify(f.PropertyTypes[0]))
	}
	if f.Rooms != nil {
		p = append(p, "--ambientes", f.Rooms.String())
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	if f.PriceMin > 0 {
		p = append(p, "--price-min", num(f.PriceMin))
	}
	if f.PriceMax > 0 {
		p = append(p, "--price-max", num(f.PriceMax))
	}
	if f.Currency != "" {
		p = append(p, "--currency", string(f.Currency))
	}
	return strings.Join(p, " ")
}

// searchInWords describe el filtro como lo diría quien busca: «departamentos
// en alquiler en Palermo, 2 ambientes, hasta USD 800».
func searchInWords(f domain.ListingFilter) string {
	what := "propiedades"
	if len(f.PropertyTypes) > 0 {
		what = strings.ToLower(joinNames(f.PropertyTypes))
	}
	op := map[domain.Operation]string{
		domain.OperationSale: "en venta", domain.OperationRent: "en alquiler", domain.OperationTempRent: "en alquiler temporal",
	}[f.Operation]
	p := []string{strings.TrimSpace(what + " " + op)}
	if len(f.Neighborhoods) > 0 {
		p[0] += " en " + joinNames(f.Neighborhoods)
	}
	if f.Rooms != nil {
		p = append(p, f.Rooms.String()+" ambientes")
	}
	switch {
	case f.PriceMin > 0 && f.PriceMax > 0:
		p = append(p, "de "+domain.FormatMoney(f.PriceMin, f.Currency)+" a "+domain.FormatMoney(f.PriceMax, f.Currency))
	case f.PriceMax > 0:
		p = append(p, "hasta "+domain.FormatMoney(f.PriceMax, f.Currency))
	case f.PriceMin > 0:
		p = append(p, "desde "+domain.FormatMoney(f.PriceMin, f.Currency))
	}
	return strings.Join(p, ", ")
}

// joinNames une nombres como en una frase: «A», «A y B», «A, B y C».
func joinNames(in []string) string {
	switch len(in) {
	case 0:
		return ""
	case 1:
		return in[0]
	}
	return strings.Join(in[:len(in)-1], ", ") + " y " + in[len(in)-1]
}
