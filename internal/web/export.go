package web

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// --- exportar CSV ------------------------------------------------------------

// maxExportRows es el tope de filas del CSV.
const maxExportRows = 20_000

func (s *Server) searchExport(w http.ResponseWriter, r *http.Request) {
	ss, ok := s.savedSearch(w, r)
	if !ok {
		return
	}
	s.writeCSV(w, r, ss.Filter, fmt.Sprintf("busqueda-%d.csv", ss.ID))
}

// exploreExport descarga el filtro de la exploración (público).
func (s *Server) exploreExport(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query())
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.writeCSV(w, r, f, "portero-"+s.d.Clock.Now().Format("2006-01-02")+".csv")
}

func (s *Server) writeCSV(w http.ResponseWriter, r *http.Request, filter domain.ListingFilter, filename string) {
	rows, _, err := s.d.Listings.FindListings(r.Context(), filter,
		domain.ListingPage{Sort: domain.ParseListingSort(r.URL.Query().Get("orden")), Limit: 500})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// FindListings limita a 500 por página: se pide por tandas.
	for len(rows)%500 == 0 && len(rows) > 0 && len(rows) < maxExportRows {
		more, _, err := s.d.Listings.FindListings(r.Context(), filter,
			domain.ListingPage{Sort: domain.ParseListingSort(r.URL.Query().Get("orden")), Offset: len(rows), Limit: 500})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if len(more) == 0 {
			break
		}
		rows = append(rows, more...)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"id", "titulo", "tipo", "barrio", "direccion", "moneda", "precio", "precio_inicial",
		"m2", "precio_m2", "ambientes", "dormitorios", "banos", "expensas", "primera_vez", "ultima_vez", "baja",
		"vistas", "vistas_dia", "vistas_anteriores", "fecha_vistas", "url",
	})
	f := func(v float64) string {
		if v == 0 {
			return ""
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	i := func(v int) string {
		if v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	}
	for _, x := range rows {
		baja := ""
		if x.DelistedAt != nil {
			baja = x.DelistedAt.Format(time.RFC3339)
		}
		_ = cw.Write([]string{
			x.ID, csvSafe(x.Title), x.PropertyType, x.Neighborhood, csvSafe(x.Address), string(x.Currency),
			f(x.Price), f(x.FirstPrice), f(x.AreaM2), strconv.FormatFloat(x.PricePerM2, 'f', 0, 64),
			i(x.Rooms), i(x.Bedrooms), i(x.Bathrooms), f(x.Expenses),
			x.FirstSeenAt.Format(time.RFC3339), x.LastSeenAt.Format(time.RFC3339), baja,
			intp(x.Views), perDayCSV(x), intp(x.PrevViews), timep(x.ViewsAt), x.URL,
		})
	}
	cw.Flush()
}

func intp(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func timep(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func perDayCSV(r domain.ListingRow) string {
	v, ok := r.ViewsPerDay()
	if !ok {
		return ""
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// csvSafe neutraliza fórmulas al abrir el CSV en una planilla.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
