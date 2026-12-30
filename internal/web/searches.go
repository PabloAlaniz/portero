package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- búsquedas ----------------------------------------------------------------

// pageSize es la cantidad de avisos por página de resultados.
const pageSize = 50

type searchCard struct {
	Search domain.SavedSearch
	Stats  []domain.FilterStats
	Total  int
	Query  url.Values
	// Change4w: variación de la mediana contra hace 4 semanas.
	Change4w   float64
	HasChange  bool
	SinceWeeks int // semanas con datos
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	list, err := s.d.Searches.List(r.Context(), si.user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	cards := make([]searchCard, 0, len(list))
	for _, ss := range list {
		st, err := s.d.Listings.FilterStats(r.Context(), ss.Filter)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		c := searchCard{Search: ss, Stats: st, Query: filterValues(ss.Filter)}
		ser, err := s.d.Listings.Series(r.Context(), ss.Filter, mainCurrency(ss.Filter, st), 6, s.d.Clock.Now())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		c.Change4w, c.HasChange = ser.Change(4)
		c.SinceWeeks = len(ser.WithData())
		for _, x := range st {
			c.Total += x.Count
		}
		cards = append(cards, c)
	}
	s.render(w, r, http.StatusOK, "home", "Mis búsquedas", map[string]any{"Cards": cards})
}

// resultsData es lo que muestran la exploración y una búsqueda guardada.
type resultsData struct {
	Search  *domain.SavedSearch
	Filter  filterView
	Query   url.Values // filtro + orden + pestaña (links)
	Base    string     // ruta de la página (para links de orden y paginado)
	Tab     string
	Sort    domain.ListingSort
	Page    int
	Pages   int
	Total   int
	Rows    []domain.ListingRow
	Stats   []domain.FilterStats
	Days    int
	Changes domain.Changes
	// Rate es el dólar oficial usado para ordenar o filtrar por precio (nil =
	// no se comparan precios o no hay cotización).
	Rate   *domain.ExchangeRate
	Facets domain.Facets
	Error  string
	// Evolución semanal (moneda principal del filtro) y sus gráficos.
	Series domain.Series
	Weeks  int
	Charts []chartSpec
	// Marked: avisos que el usuario tiene en alguna lista de favoritos.
	Marked   map[string]bool
	LoggedIn bool
	// HasViews: algún aviso de la página tiene vistas medidas (si ninguno,
	// la tabla no muestra esa columna).
	HasViews bool
	// Applied: filtros activos, cada uno con el link que lo quita (solo en
	// la exploración). ClearURL los quita todos.
	Applied  []appliedFilter
	ClearURL string
	// Empty explica una búsqueda sin avisos (nil si hay resultados).
	Empty *emptyResults
}

func (s *Server) loadResults(r *http.Request, f domain.ListingFilter, base string) (resultsData, error) {
	q := r.URL.Query()
	d := resultsData{
		Filter: filterView{ListingFilter: f}, Base: base,
		Tab:   q.Get("tab"),
		Sort:  listingSort(q),
		Page:  intParam(q, "pagina", 1, 1, 10_000),
		Days:  intParam(q, "dias", 7, 1, 365),
		Weeks: intParam(q, "semanas", 26, 4, 104),
	}
	// En la exploración los links llevan el filtro; en una búsqueda guardada
	// el filtro sale de la base y alcanza con pestaña, orden y página.
	d.Query = url.Values{}
	if base == "/explore" {
		d.Query = filterValues(f)
	}
	var err error
	if d.Stats, err = s.d.Listings.FilterStats(r.Context(), f); err != nil {
		return d, err
	}
	switch d.Tab {
	case tabEvolution:
		if d.Series, err = s.d.Listings.Series(r.Context(), f, mainCurrency(f, d.Stats), d.Weeks, s.d.Clock.Now()); err != nil {
			return d, err
		}
		d.Charts = seriesCharts(d.Series)
	case "nuevos", "bajas", "precios":
		since := s.d.Clock.Now().Add(-time.Duration(d.Days) * 24 * time.Hour)
		d.Changes, err = s.d.Listings.FilterChanges(r.Context(), f, since)
	default:
		d.Tab = "avisos"
		d.Rows, d.Total, err = s.d.Listings.FindListings(r.Context(), f,
			domain.ListingPage{Sort: d.Sort, Offset: (d.Page - 1) * pageSize, Limit: pageSize})
		d.Pages = max(1, (d.Total+pageSize-1)/pageSize)
		if err == nil && s.d.Rates != nil && (d.Sort.ComparesPrices() || f.PriceMin > 0 || f.PriceMax > 0) {
			rate, ok, rerr := s.d.Rates.ExchangeRate(r.Context())
			if err = rerr; ok {
				d.Rate = &rate
			}
		}
	}
	if err != nil {
		return d, err
	}
	d.HasViews = slices.ContainsFunc(d.Rows, func(x domain.ListingRow) bool { return x.Views != nil })
	d.Marked, d.LoggedIn, err = s.marked(r, d.Rows)
	return d, err
}

// tabEvolution es la pestaña de la evolución semanal del filtro.
const tabEvolution = "evolucion"

// listingSort es el orden pedido. Sin pedido, los más nuevos primero: el
// libro se lee por fecha.
func listingSort(q url.Values) domain.ListingSort {
	if !q.Has("orden") {
		return domain.SortListingNewest
	}
	return domain.ParseListingSort(q.Get("orden"))
}

// mainCurrency es la moneda de la serie: la del rango de precio, la más
// frecuente entre los avisos, o la natural de la operación.
func mainCurrency(f domain.ListingFilter, stats []domain.FilterStats) domain.Currency {
	switch {
	case f.Currency != "":
		return f.Currency
	case len(stats) > 0:
		return stats[0].Currency
	}
	return f.Operation.DefaultCurrency()
}

// marked dice qué avisos de la página tiene el usuario en favoritos.
func (s *Server) marked(r *http.Request, rows []domain.ListingRow) (map[string]bool, bool, error) {
	si, ok := currentSession(r)
	if !ok || s.d.Favorites == nil || len(rows) == 0 {
		return nil, ok, nil
	}
	ids := make([]string, len(rows))
	for i, x := range rows {
		ids[i] = x.ID
	}
	in, err := s.d.Favorites.Marked(r.Context(), si.user.ID, ids)
	out := make(map[string]bool, len(in))
	for id := range in {
		out[id] = true
	}
	return out, true, err
}

// explore muestra resultados de un filtro sin guardar (y el formulario
// para guardarlo).
// Con ?editar=ID muestra el formulario para cambiar esa búsqueda.
func (s *Server) explore(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var editing *domain.SavedSearch
	if id := q.Get("editar"); id != "" {
		si, _ := currentSession(r)
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
			return
		}
		ss, err := s.d.Searches.Get(r.Context(), si.user.ID, n)
		if errors.Is(err, usecase.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
			return
		}
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		editing = &ss
	}
	f, ferr := parseFilter(q)
	if editing != nil && !q.Has(pOp) {
		f, ferr = editing.Filter, nil
	}
	facets, err := s.d.Listings.Facets(r.Context(), f.Operation)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	f.Neighborhoods = canonNeighborhoods(f.Neighborhoods, facets.Neighborhoods)
	// La exploración es pública y siempre muestra resultados (por defecto,
	// todo lo que hay en venta).
	d := resultsData{Facets: facets, Filter: filterView{ListingFilter: f}, Query: filterValues(f), Base: "/explore"}
	if ferr != nil {
		d.Error = ferr.Error()
	} else {
		if d, err = s.loadResults(r, f, "/explore"); err != nil {
			s.serverError(w, r, err)
			return
		}
		d.Facets = facets
	}
	_, d.LoggedIn = currentSession(r)
	d.Search = editing
	if editing != nil {
		d.Query.Set("editar", strconv.FormatInt(editing.ID, 10))
	}
	d.Applied = appliedFilters(f, d.Query)
	reset := url.Values{pOp: {string(f.Operation)}}
	if editing != nil {
		reset.Set("editar", d.Query.Get("editar"))
	}
	d.ClearURL = "/explore?" + reset.Encode()
	if ferr == nil && d.Tab == "avisos" && d.Total == 0 {
		if d.Empty, err = s.explainEmpty(r.Context(), f, d.Applied); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if isHX(r) && r.Header.Get("HX-Target") == "results" {
		s.renderBlock(w, r, http.StatusOK, "explore", "results", "", d)
		return
	}
	title := "Buscar departamentos y casas"
	if r.URL.RawQuery != "" {
		// Cada combinación de filtros es una URL: solo se indexa la limpia.
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	if editing != nil {
		title = "Editar " + editing.Name
	}
	s.render(w, r, http.StatusOK, "explore", title, d)
}

func (s *Server) savedSearch(w http.ResponseWriter, r *http.Request) (domain.SavedSearch, bool) {
	si, _ := currentSession(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
		return domain.SavedSearch{}, false
	}
	ss, err := s.d.Searches.Get(r.Context(), si.user.ID, id)
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
		return ss, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return ss, false
	}
	return ss, true
}

func (s *Server) searchPage(w http.ResponseWriter, r *http.Request) {
	ss, ok := s.savedSearch(w, r)
	if !ok {
		return
	}
	d, err := s.loadResults(r, ss.Filter, fmt.Sprintf("/searches/%d", ss.ID))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d.Search = &ss
	if isHX(r) && r.Header.Get("HX-Target") == "results" {
		s.renderBlock(w, r, http.StatusOK, "search", "results", "", d)
		return
	}
	s.render(w, r, http.StatusOK, "search", ss.Name, d)
}

func (s *Server) searchSave(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Formulario inválido.")
		return
	}
	f, err := parseFilter(r.PostForm)
	in := domain.SavedSearch{Name: strings.TrimSpace(r.PostFormValue("name")), Filter: f}
	if idStr := r.PathValue("id"); idStr != "" {
		if in.ID, err = strconv.ParseInt(idStr, 10, 64); err != nil {
			s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
			return
		}
	}
	if err == nil {
		var id int64
		id, err = s.d.Searches.Save(r.Context(), si.user.ID, in)
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/searches/%d", id), http.StatusSeeOther)
			return
		}
	}
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa búsqueda.")
		return
	}
	if !errors.Is(err, domain.ErrInvalidFilter) {
		s.serverError(w, r, err)
		return
	}
	facets, ferr := s.d.Listings.Facets(r.Context(), f.Operation)
	if ferr != nil {
		s.serverError(w, r, ferr)
		return
	}
	var ss *domain.SavedSearch
	if in.ID != 0 {
		ss = &in
	}
	s.render(w, r, http.StatusUnprocessableEntity, "explore", "Explorar", resultsData{
		Search: ss, Facets: facets, Filter: filterView{ListingFilter: f, Name: in.Name},
		Query: filterValues(f), Base: "/explore", Error: err.Error(),
	})
}

func (s *Server) searchDelete(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		err = s.d.Searches.Delete(r.Context(), si.user.ID, id)
	}
	if err != nil && !errors.Is(err, usecase.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/mis-busquedas", http.StatusSeeOther)
}
