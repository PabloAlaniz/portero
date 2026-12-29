package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// pageTemplate es una página: layout + parciales + la página.
type pageTemplate struct {
	t *template.Template
}

// layoutFiles son los templates compartidos por todas las páginas.
var layoutFiles = []string{"templates/layout.html", "templates/partials.html"}

func parsePages() (map[string]*pageTemplate, error) {
	names, err := fs.Glob(templatesFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	pages := map[string]*pageTemplate{}
	for _, n := range names {
		if n == layoutFiles[0] || n == layoutFiles[1] {
			continue
		}
		t, err := template.New(path.Base(n)).Funcs(funcs).ParseFS(templatesFS, append(append([]string{}, layoutFiles...), n)...)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", n, err)
		}
		pages[strings.TrimSuffix(path.Base(n), ".html")] = &pageTemplate{t: t}
	}
	return pages, nil
}

// view son los datos comunes a todas las páginas.
type view struct {
	User  domain.User
	CSRF  string
	Path  string
	Title string
	Data  any
	// CompareOn: la sección de comparaciones está activa.
	CompareOn bool
	// ZonesOn: hay página pública de zonas (/zonas).
	ZonesOn bool
	// TagManagerID: contenedor de Google Tag Manager a cargar (vacío = ninguno).
	TagManagerID string
}

// csrfHeaders es el JSON de hx-headers del <body>: htmx manda el token en
// cada pedido.
func (v view) CSRFHeaders() string {
	b, _ := json.Marshal(map[string]string{"X-CSRF-Token": v.CSRF})
	return string(b)
}

// render escribe una página completa, o solo el bloque `block` si es un
// pedido de htmx que lo pide.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page, title string, data any) {
	s.renderBlock(w, r, status, page, "layout", title, data)
}

func (s *Server) renderBlock(w http.ResponseWriter, r *http.Request, status int, page, block, title string, data any) {
	p, ok := s.pages[page]
	if !ok {
		s.d.Logger.Error("página inexistente", "page", page)
		http.Error(w, "error interno", http.StatusInternalServerError)
		return
	}
	v := view{
		Path: r.URL.Path, Title: title, Data: data, CompareOn: s.d.Compare != nil, ZonesOn: s.d.Freshness != nil,
		TagManagerID: s.d.TagManagerID,
	}
	if si, ok := currentSession(r); ok {
		v.User, v.CSRF = si.user, si.session.CSRF
		// La página lleva el nombre y el token CSRF del usuario: nunca se
		// cachea, aunque el handler la haya marcado pública.
		w.Header().Set("Cache-Control", "private, no-store")
	} else if strings.HasPrefix(w.Header().Get("Cache-Control"), "public") {
		// La misma URL cambia con la cookie de sesión.
		w.Header().Add("Vary", "Cookie")
	}
	var buf bytes.Buffer
	if err := p.t.ExecuteTemplate(&buf, block, v); err != nil {
		s.d.Logger.Error("render", "page", page, "block", block, "error", err)
		http.Error(w, "error interno", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.render(w, r, status, "error", http.StatusText(status), map[string]any{"Status": status, "Message": msg})
}

func isHX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// assetVersion es un hash de los estáticos: va en sus URLs (?v=) para que
// un deploy nuevo no use el CSS/JS viejo que el navegador tenía en caché.
var assetVersion = func() string {
	h := sha256.New()
	_ = fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		h.Write([]byte(p))
		h.Write(b)
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}()

var funcs = template.FuncMap{
	"asset":       func(name string) string { return "/static/" + name + "?v=" + assetVersion },
	"sourceName":  SourceName,
	"sourceID":    SourceListingID,
	"listingPath": listingPath,
	"money":       domain.FormatMoney,
	"moneyShort": func(v float64, c domain.Currency) string {
		switch {
		case v <= 0:
			return "–"
		case v >= 1_000_000:
			return fmt.Sprintf("%s %s M", c, strings.Replace(strconv.FormatFloat(v/1_000_000, 'f', 2, 64), ".", ",", 1))
		case v >= 10_000:
			return fmt.Sprintf("%s %d k", c, int(math.Round(v/1000)))
		}
		return domain.FormatMoney(v, c)
	},
	// num/int son cantidades: 0 es "0", no "consultar" (eso es para precios).
	"num": formatNumber,
	"int": func(v int) string { return formatNumber(float64(v)) },
	"pct": func(v float64) string {
		if v == 0 {
			return "0 %"
		}
		return strings.Replace(fmt.Sprintf("%+.1f %%", v), ".", ",", 1)
	},
	"pctChange": func(prev, cur float64) float64 {
		if prev == 0 {
			return 0
		}
		return (cur - prev) / prev * 100
	},
	"date": func(t time.Time) string {
		if t.IsZero() {
			return "–"
		}
		return t.Local().Format("02/01/2006")
	},
	"datetime": func(t time.Time) string {
		if t.IsZero() {
			return "–"
		}
		return t.Local().Format("02/01/2006 15:04")
	},
	"dateptr": func(t *time.Time) string {
		if t == nil {
			return "–"
		}
		return t.Local().Format("02/01/2006 15:04")
	},
	"ago":      ago,
	"stamp":    stamp,
	"longDate": longDate,
	"folio":    func(t time.Time) int { return t.Local().YearDay() },
	"opLabel": func(o domain.Operation) string {
		switch o {
		case domain.OperationRent:
			return "Alquiler"
		case domain.OperationTempRent:
			return "Alquiler temporal"
		}
		return "Venta"
	},
	"neg":   func(v float64) bool { return v < 0 },
	"lower": strings.ToLower,
	"every": func(d time.Duration) string {
		if d%(24*time.Hour) == 0 {
			return fmt.Sprintf("cada %d d", d/(24*time.Hour))
		}
		return "cada " + d.String()
	},
	"add":        func(a, b int) int { return a + b },
	"sub":        func(a, b int) int { return a - b },
	"query":      func(v url.Values) template.URL { return template.URL(v.Encode()) }, //nolint:gosec // url.Values.Encode escapa todo
	"list":       func(v ...any) []any { return v },
	"typeLabel":  typeLabel,
	"perDay":     perDayText,
	"viewsGain":  viewsGainText,
	"viewsDelta": func(prev, cur int) string { return signed(cur - prev) },
	// deref lee un *int (vistas, días publicado); 0 si es nil.
	"deref": func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	},
	"timeOf": func(t *time.Time) time.Time {
		if t == nil {
			return time.Time{}
		}
		return *t
	},
	"urlValues": func(k, v string) url.Values { return url.Values{k: {v}} },
	"pctPlain": func(v float64) string {
		return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1) + " %"
	},
	"star": func(id string, on, loggedIn bool) starData { return starData{ID: id, On: on, LoggedIn: loggedIn} },
	"tabLabel": func(t string) string {
		return map[string]string{
			"avisos": "Avisos", "nuevos": "Entraron", "bajas": "Salieron", "precios": "Cambiaron de precio",
			tabEvolution: "Evolución",
		}[t]
	},
	"sortLabel": func(o string) string {
		return map[string]string{
			"precio": "Precio ↑", "-precio": "Precio ↓", "m2": "Precio/m² ↑", "-m2": "Precio/m² ↓",
			"nuevos": "Más nuevos", "bajas-precio": "Mayor baja de precio",
			"vistas": "Más vistos", "vistas-dia": "Más vistas por día", "vistas-suba": "Más vistas recientes",
		}[o]
	},
	"set": func(v url.Values, kv ...string) url.Values {
		out := url.Values{}
		for k, vs := range v {
			out[k] = append([]string(nil), vs...)
		}
		for i := 0; i+1 < len(kv); i += 2 {
			if kv[i+1] == "" {
				out.Del(kv[i])
			} else {
				out.Set(kv[i], kv[i+1])
			}
		}
		return out
	},
	"has": func(list []string, v string) bool {
		for _, s := range list {
			if s == v {
				return true
			}
		}
		return false
	},
	"rooms": func(r *domain.RoomsRange) string {
		if r == nil {
			return ""
		}
		return r.String()
	},
	"fnum": func(v float64) string {
		if v == 0 {
			return ""
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	},
	"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	},
	"distance": domain.FormatDistance,
	// metricValue formatea un valor de una métrica de comparación: monto si
	// tiene moneda, decimal si es un ritmo (vistas/día), entero si no.
	"metricValue": func(m domain.Metric, v float64) string {
		switch {
		case m.Unit != "":
			return domain.FormatMoney(v, domain.Currency(m.Unit))
		case m.Key == domain.MetricViewsPerDay:
			return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1)
		}
		return formatNumber(math.Round(v))
	},
	"round":      func(v float64) int { return int(math.Round(v)) },
	"vsMedian":   func(m domain.Metric) float64 { v, _ := m.VsMedian(); return v },
	"lastChange": func(cs []domain.PriceChange) *domain.PriceChange { return domain.Comparable{Changes: cs}.LastChange() },
	"expM2":      func(r domain.ListingRow) float64 { v, _ := domain.ExpensesPerM2(r); return v },
	"truncate": func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n-1]) + "…"
		}
		return s
	},
	"statusLabel": func(st domain.JobStatus) string {
		switch st {
		case domain.JobQueued:
			return "en cola"
		case domain.JobRunning:
			return "corriendo"
		case domain.JobDone:
			return "terminado"
		case domain.JobBlocked:
			return "bloqueado"
		case domain.JobFailed:
			return "falló"
		}
		return string(st)
	},
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "nunca"
	}
	d := time.Since(t)
	switch {
	case d < 0:
		d = -d
		switch {
		case d < time.Hour:
			return fmt.Sprintf("en %d min", int(d.Minutes())+1)
		case d < 48*time.Hour:
			return fmt.Sprintf("en %d h", int(d.Hours()))
		}
		return fmt.Sprintf("en %d días", int(d.Hours()/24))
	case d < time.Minute:
		return "recién"
	case d < time.Hour:
		return fmt.Sprintf("hace %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("hace %d h", int(d.Hours()))
	}
	return fmt.Sprintf("hace %d días", int(d.Hours()/24))
}

var (
	monthsShort = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
	monthsLong  = [...]string{
		"enero", "febrero", "marzo", "abril", "mayo", "junio",
		"julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre",
	}
	weekdays = [...]string{"Domingo", "Lunes", "Martes", "Miércoles", "Jueves", "Viernes", "Sábado"}
)

// Stamp es stamp para las plantillas de otros paquetes (la web local).
func Stamp(t time.Time) string { return stamp(t) }

// stamp es la fecha como la deja un fechador: "29 dic 26".
func stamp(t time.Time) string {
	if t.IsZero() {
		return "–"
	}
	t = t.Local()
	return fmt.Sprintf("%02d %s %02d", t.Day(), monthsShort[t.Month()-1], t.Year()%100)
}

// longDate es la fecha del encabezado de una hoja: "Martes 29 de diciembre".
func longDate(t time.Time) string {
	t = t.Local()
	return fmt.Sprintf("%s %d de %s", weekdays[t.Weekday()], t.Day(), monthsLong[t.Month()-1])
}

func itoa(n int) string { return strconv.Itoa(n) }

// perDayText es "12,5" (vistas por día publicado) o "" sin medición.
func perDayText(r domain.ListingRow) string {
	v, ok := r.ViewsPerDay()
	if !ok {
		return ""
	}
	if v >= 100 {
		return formatNumber(v)
	}
	return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1)
}

// viewsGainText es "+130 en 7 días" (vistas sumadas desde la medición
// anterior) o "" si hay una sola medición.
func viewsGainText(r domain.ListingRow) string {
	g, days, ok := r.ViewsGain()
	if !ok {
		return ""
	}
	d := int(math.Round(days))
	unit := "días"
	if d == 1 {
		unit = "día"
	}
	return fmt.Sprintf("%s en %d %s", signed(g), d, unit)
}

// signed es un entero con signo y separador de miles ("+1.234", "-5", "0").
func signed(n int) string {
	switch {
	case n > 0:
		return "+" + formatNumber(float64(n))
	case n < 0:
		return "-" + formatNumber(float64(-n))
	}
	return "0"
}

// formatNumber formatea una cantidad con separador de miles ("1.234").
func formatNumber(v float64) string {
	if v <= 0 {
		return "0"
	}
	return domain.FormatMoney(v, "")
}

// StaticHandler sirve los estáticos embebidos (CSS, JS, íconos) bajo
// /static/, con caché larga. Lo reusa la web local (`portero app`).
func StaticHandler() http.Handler {
	static, _ := fs.Sub(staticFS, "static")
	return cacheFor(365*24*time.Hour, http.StripPrefix("/static/", http.FileServerFS(static)))
}

// AssetURL devuelve la URL versionada de un estático.
func AssetURL(name string) string { return "/static/" + name + "?v=" + assetVersion }
