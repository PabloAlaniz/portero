package web

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// compareTimeout acota la lectura de la ficha al crear una comparación (el
// servidor corta la respuesta a los 60 s).
const compareTimeout = 45 * time.Second

// compareForm es el formulario de una comparación nueva.
type compareForm struct {
	Listing  string
	RadiusKm string
	Rooms    string // diferencia de ambientes; "" = sin filtrar
	AreaPct  string // tolerancia de superficie en %; "0" = sin filtrar
	AnyType  bool
	Delisted bool
}

func defaultCompareForm(listing string) compareForm {
	c := domain.DefaultCompareCriteria()
	return compareForm{
		Listing: listing, RadiusKm: strconv.FormatFloat(float64(c.RadiusM)/1000, 'f', -1, 64),
		Rooms: strconv.Itoa(c.RoomsDelta), AreaPct: strconv.Itoa(int(c.AreaTolPct * 100)),
	}
}

// criteria valida el formulario.
func (f compareForm) criteria() (domain.CompareCriteria, error) {
	c := domain.CompareCriteria{AnyType: f.AnyType, IncludeDelisted: f.Delisted, RoomsDelta: -1}
	km, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(f.RadiusKm), ",", ".", 1), 64)
	if err != nil {
		return c, errors.New("el radio tiene que ser un número de kilómetros (p. ej. 2 o 1,5)")
	}
	c.RadiusM = int(km * 1000)
	if s := strings.TrimSpace(f.Rooms); s != "" {
		if c.RoomsDelta, err = strconv.Atoi(s); err != nil || c.RoomsDelta < 0 {
			return c, errors.New("la diferencia de ambientes tiene que ser 0 o más")
		}
	}
	if s := strings.TrimSpace(f.AreaPct); s != "" {
		pct, err := strconv.Atoi(s)
		if err != nil {
			return c, errors.New("la tolerancia de superficie es un porcentaje (p. ej. 30)")
		}
		c.AreaTolPct = float64(pct) / 100
	}
	return c, c.Validate()
}

func parseCompareForm(r *http.Request) compareForm {
	return compareForm{
		Listing: strings.TrimSpace(r.PostFormValue("aviso")), RadiusKm: r.PostFormValue("radio"),
		Rooms: r.PostFormValue("ambientes"), AreaPct: r.PostFormValue("superficie"),
		AnyType: r.PostFormValue("cualquier_tipo") != "", Delisted: r.PostFormValue("bajas") != "",
	}
}

func (s *Server) comparisonsPage(w http.ResponseWriter, r *http.Request) {
	s.renderComparisons(w, r, http.StatusOK, defaultCompareForm(r.URL.Query().Get("aviso")), "")
}

func (s *Server) renderComparisons(w http.ResponseWriter, r *http.Request, status int, f compareForm, msg string) {
	si, _ := currentSession(r)
	list, err := s.d.Compare.List(r.Context(), si.user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "comparisons", "Comparar", map[string]any{"List": list, "Form": f, "Error": msg})
}

func (s *Server) compareCreate(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	f := parseCompareForm(r)
	crit, err := f.criteria()
	if err != nil {
		s.renderComparisons(w, r, http.StatusBadRequest, f, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), compareTimeout)
	defer cancel()
	res, err := s.d.Compare.Create(ctx, usecase.CompareRequest{
		Listing: f.Listing, Criteria: crit, UserID: si.user.ID, QueueDetails: true,
	})
	if err != nil {
		if msg, ok := compareErrorText(err); ok {
			s.renderComparisons(w, r, http.StatusUnprocessableEntity, f, msg)
			return
		}
		s.serverError(w, r, err)
		return
	}
	to := "/comparar/" + strconv.FormatInt(res.Comparison.ID, 10)
	if res.FetchErr != nil {
		to += "?ficha=vieja"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// compareErrorText traduce los errores que el usuario puede resolver.
func compareErrorText(err error) (string, bool) {
	switch {
	case errors.Is(err, domain.ErrNoGeo):
		return "El aviso no tiene ubicación en el mapa: no se puede buscar su competencia por distancia.", true
	case errors.Is(err, domain.ErrInvalidCompare):
		return strings.TrimPrefix(err.Error(), domain.ErrInvalidCompare.Error()+": "), true
	case ports.IsChallenge(err), errors.Is(err, context.DeadlineExceeded):
		return "La fuente no respondió a tiempo o frenó el pedido (anti-bot), y el aviso todavía no está en la base. Probá de nuevo en unos minutos.", true
	case errors.Is(err, usecase.ErrListingNotStored), errors.Is(err, usecase.ErrRedirected):
		return "No se pudo leer ese aviso. Revisá que la URL sea la de una ficha de una fuente soportada y que siga publicado.", true
	case strings.Contains(err.Error(), "URL") || strings.Contains(err.Error(), "no se reconoce"):
		return err.Error(), true
	}
	var se *ports.StatusError
	if errors.As(err, &se) && (se.StatusCode == http.StatusNotFound || se.StatusCode == http.StatusGone) {
		return "La fuente dice que ese aviso no existe (¿lo dieron de baja?).", true
	}
	return "", false
}

func (s *Server) comparisonID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "No existe esa comparación.")
		return 0, false
	}
	return id, true
}

// loadComparison trae una comparación del usuario (404 si no es suya).
func (s *Server) loadComparison(w http.ResponseWriter, r *http.Request) (usecase.ComparisonView, bool) {
	si, _ := currentSession(r)
	id, ok := s.comparisonID(w, r)
	if !ok {
		return usecase.ComparisonView{}, false
	}
	v, err := s.d.Compare.Get(r.Context(), si.user.ID, id)
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa comparación.")
		return v, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return v, false
	}
	return v, true
}

// compareSort es el orden de la tabla de competidores.
var compareSorts = map[string]func(a, b domain.Comparable) int{
	"distancia": func(a, b domain.Comparable) int { return cmpF(a.DistanceM, b.DistanceM) },
	"precio":    func(a, b domain.Comparable) int { return cmpF(a.Row.Price, b.Row.Price) },
	"m2":        func(a, b domain.Comparable) int { return cmpF(nz(a.Row.PricePerM2), nz(b.Row.PricePerM2)) },
	"vistas-dia": func(a, b domain.Comparable) int {
		return -cmpF(viewsPerDay(a.Row), viewsPerDay(b.Row))
	},
	"cambio": func(a, b domain.Comparable) int { return cmpF(lastChangePct(a), lastChangePct(b)) },
}

func cmpF(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// nz manda los ceros (sin dato) al final de un orden ascendente.
func nz(v float64) float64 {
	if v <= 0 {
		return 1e18
	}
	return v
}

func viewsPerDay(r domain.ListingRow) float64 {
	v, ok := r.ViewsPerDay()
	if !ok {
		return -1
	}
	return v
}

func lastChangePct(c domain.Comparable) float64 {
	if ch := c.LastChange(); ch != nil {
		return ch.Pct()
	}
	return 1e18
}

func (s *Server) comparisonPage(w http.ResponseWriter, r *http.Request) {
	v, ok := s.loadComparison(w, r)
	if !ok {
		return
	}
	data := s.comparisonData(r, v)
	if v.Comparison.ShareToken != "" {
		data["ShareURL"] = shareURL(r, v.Comparison.ShareToken)
	}
	s.render(w, r, http.StatusOK, "compare", "Comparación: "+v.Target.Row.Title, data)
}

// sharedComparisonPage es el informe de solo lectura (/c/{token}): se abre
// sin cuenta, sin acciones y fuera de los buscadores.
func (s *Server) sharedComparisonPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.d.Compare.GetShared(r.Context(), r.PathValue("token"))
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "Este informe no existe o dejó de compartirse.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	data := s.comparisonData(r, v)
	data["Public"] = true
	data["Base"] = "/c/" + v.Comparison.ShareToken
	s.render(w, r, http.StatusOK, "compare", "Informe: "+v.Target.Row.Title, data)
}

// shareURL es la URL absoluta del informe compartido.
func shareURL(r *http.Request, token string) string {
	scheme := "http"
	if secureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/c/" + token
}

func (s *Server) comparisonShare(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.comparisonID(w, r)
	if !ok {
		return
	}
	if _, err := s.d.Compare.Share(r.Context(), si.user.ID, id); err != nil {
		s.comparisonActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/comparar/"+strconv.FormatInt(id, 10)+"#compartir", http.StatusSeeOther)
}

func (s *Server) comparisonUnshare(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.comparisonID(w, r)
	if !ok {
		return
	}
	if err := s.d.Compare.Unshare(r.Context(), si.user.ID, id); err != nil {
		s.comparisonActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/comparar/"+strconv.FormatInt(id, 10)+"#compartir", http.StatusSeeOther)
}

func (s *Server) comparisonActionError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa comparación.")
		return
	}
	s.serverError(w, r, err)
}

// comparisonData arma lo que muestra la página de una comparación (la del
// dueño y la compartida).
func (s *Server) comparisonData(r *http.Request, v usecase.ComparisonView) map[string]any {
	sortKey := r.URL.Query().Get("orden")
	if _, ok := compareSorts[sortKey]; !ok {
		sortKey = "distancia"
	}
	members := slices.Clone(v.Members)
	slices.SortStableFunc(members, compareSorts[sortKey])
	var active, delisted []domain.Comparable
	for _, m := range members {
		if m.Row.DelistedAt != nil {
			delisted = append(delisted, m)
		} else {
			active = append(active, m)
		}
	}
	return map[string]any{
		"V": v, "Active": active, "Delisted": delisted, "Sort": sortKey,
		"Base":       "/comparar/" + strconv.FormatInt(v.Comparison.ID, 10),
		"PendingBox": map[string]any{"ID": v.Comparison.ID, "Pending": v.Pending},
		"Stale":      r.URL.Query().Get("ficha") == "vieja",
		"Charts":     compareCharts(v, s.d.Clock.Now()),
		"Now":        s.d.Clock.Now(),
	}
}

// comparisonPending es el parcial que htmx consulta mientras hay fichas en
// cola: cuando se vacía, recarga la página para mostrar las vistas nuevas.
func (s *Server) comparisonPending(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.comparisonID(w, r)
	if !ok {
		return
	}
	n, err := s.d.Compare.Pending(r.Context(), si.user.ID, id)
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa comparación.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if n == 0 && r.URL.Query().Get("habia") != "" {
		w.Header().Set("HX-Refresh", "true")
	}
	s.renderBlock(w, r, http.StatusOK, "compare", "pending", "", map[string]any{"ID": id, "Pending": n})
}

func (s *Server) comparisonDelete(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.comparisonID(w, r)
	if !ok {
		return
	}
	if err := s.d.Compare.Delete(r.Context(), si.user.ID, id); err != nil && !errors.Is(err, usecase.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/comparar", http.StatusSeeOther)
}

func (s *Server) comparisonExport(w http.ResponseWriter, r *http.Request) {
	v, ok := s.loadComparison(w, r)
	if !ok {
		return
	}
	name := "comparacion-" + v.Target.Row.ID + "-" + s.d.Clock.Now().Format("2006-01-02") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"rol", "id", "titulo", "tipo", "barrio", "direccion", "distancia_m", "moneda", "precio", "m2", "precio_m2",
		"ambientes", "expensas", "expensas_m2", "vistas", "vistas_dia", "dias_publicado",
		"ultimo_cambio_pct", "ultimo_cambio_fecha", "baja", "url",
	})
	row := func(role string, c domain.Comparable) []string {
		x := c.Row
		f := func(v float64, dec int) string {
			if v == 0 {
				return ""
			}
			return strconv.FormatFloat(v, 'f', dec, 64)
		}
		expM2, _ := domain.ExpensesPerM2(x)
		var chgPct, chgAt, baja string
		if ch := c.LastChange(); ch != nil {
			chgPct, chgAt = strconv.FormatFloat(ch.Pct(), 'f', 2, 64), ch.At.Format(time.RFC3339)
		}
		if x.DelistedAt != nil {
			baja = x.DelistedAt.Format(time.RFC3339)
		}
		return []string{
			role, x.ID, csvSafe(x.Title), x.PropertyType, x.Neighborhood, csvSafe(x.Address), f(c.DistanceM, 0),
			string(x.Currency), f(x.Price, -1), f(x.AreaM2, -1), f(x.PricePerM2, 0), strconv.Itoa(x.Rooms),
			f(x.Expenses, -1), f(expM2, 0), intp(x.Views), perDayCSV(x), intp(x.DaysOnline), chgPct, chgAt, baja, x.URL,
		}
	}
	target := domain.Comparable{Row: v.Target.Row, Changes: v.TargetChanges}
	_ = cw.Write(row("aviso", target))
	for _, m := range v.Members {
		_ = cw.Write(row("competidor", m))
	}
	cw.Flush()
}
