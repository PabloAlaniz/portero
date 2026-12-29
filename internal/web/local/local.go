// Package local es la web que corre en la computadora del usuario
// (`portero app`): buscar propiedades sin usar la terminal, ver los
// resultados y su historial; cada búsqueda puede aportarse a la web
// compartida con un checkbox (marcado por defecto).
//
// Escucha solo en 127.0.0.1, rechaza pedidos con otro Host (DNS rebinding)
// y exige un token por proceso en todo POST. No conoce la base ni la fuente:
// recibe interfaces chicas que arma el composition root.
package local

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

// SearchForm es lo que el usuario pide en el formulario.
type SearchForm struct {
	// Source es la fuente elegida (vacía = la de por defecto).
	Source    string
	Operation string
	Type      string
	Location  string
	Rooms     string
	PriceMin  int64
	PriceMax  int64
	Currency  string
	// URL pegada de la fuente (pisa operación, tipo y ubicación).
	URL string
	// Share aporta esta búsqueda a la web compartida.
	Share bool
}

// SearchOutcome es el resultado de una búsqueda terminada (o frenada).
type SearchOutcome struct {
	Key      string
	Pages    int
	Listings int
	Total    int
	Shared   bool
}

// Progress es el avance de una búsqueda: primero el listado (todos los
// avisos), después las fichas (días publicado, vistas, descripción).
type Progress struct {
	// Key es la búsqueda (para ver los resultados mientras sigue).
	Key      string
	Pages    int
	Listings int // avisos distintos guardados
	Total    int // avisos que informa la fuente (0 = todavía no se sabe)
	// Etapa de fichas: DetailsTotal > 0 cuando empezó.
	Details      int
	DetailsTotal int
	// Now dice qué se está haciendo ("Ficha 12 de 406 · Depto 2 amb…").
	Now string
}

// InDetails indica que el listado terminó y se están leyendo las fichas.
func (p Progress) InDetails() bool { return p.DetailsTotal > 0 }

// DetailsPercent es el avance de las fichas en %.
func (p Progress) DetailsPercent() int {
	if p.DetailsTotal <= 0 {
		return 0
	}
	return min(100, p.Details*100/p.DetailsTotal)
}

// Searcher trae una búsqueda entera y la guarda en la base local. Siempre
// trae todo: el tope de páginas por búsqueda de la fuente se resuelve
// adentro (partiendo por precio), no se le pregunta al usuario. Si se corta
// (el usuario, el anti-bot), lo guardado queda y la próxima vez sigue desde
// donde quedó. Cuenta lo que va haciendo a sink.
type Searcher interface {
	Search(ctx context.Context, f SearchForm, sink Sink) (SearchOutcome, error)
	// Details lee solo las fichas de una búsqueda guardada: hasta limit,
	// las que faltan o vencieron, de la más vieja a la más nueva.
	Details(ctx context.Context, key string, limit int, share bool, sink Sink) (SearchOutcome, error)
}

// DetailBatch es el tope de fichas por pedido de "leer fichas": unos 20
// minutos al ritmo con la fuente.
const DetailBatch = 200

// Library lee la base local.
type Library interface {
	RecentSearches(ctx context.Context, limit int) ([]domain.LocalSearch, error)
	SearchDashboard(ctx context.Context, key string) ([]domain.ResultItem, error)
	ListingWithHistory(ctx context.Context, id string) (domain.Listing, []domain.PricePoint, bool, error)
}

// Deps son las dependencias de la web local.
type Deps struct {
	// Sources son las fuentes registradas (el nombre que se muestra junto a
	// cada aviso).
	Sources  []ports.SourceInfo
	Searcher Searcher
	Library  Library
	Logger   *slog.Logger
	// ContributeServer es la web compartida (se muestra junto al checkbox).
	ContributeServer string
	// FXRate son los pesos por dólar con los que el tablero de resultados
	// unifica monedas por defecto (0 = domain.DefaultFXRate).
	FXRate float64
	// DBPath se muestra en la página para que el usuario sepa dónde están sus datos.
	DBPath string
}

//go:embed templates/*.html
var templatesFS embed.FS

// Server es la web local.
type Server struct {
	d     Deps
	token string
	pages map[string]*template.Template
	mux   *http.ServeMux
	// ctx es el de la aplicación: las búsquedas siguen aunque se cierre la pestaña.
	ctx context.Context

	mu      sync.Mutex
	jobs    map[int]*job
	nextJob int
	running *job
}

// job es una búsqueda en curso o terminada.
type job struct {
	ID   int
	Form SearchForm
	// DetailsOnly: no es una búsqueda sino la lectura de las fichas
	// pendientes de una ya guardada (Key).
	DetailsOnly bool
	Started     time.Time
	Progress
	Done    bool
	Outcome SearchOutcome
	// Cómo terminó si no terminó bien: Stopped (lo frenó el usuario),
	// Blocked (el anti-bot de la fuente) o Err (otra falla).
	Stopped bool
	Blocked bool
	Err     string
	cancel  context.CancelFunc
	hub     *hub
}

// Percent es el avance del listado en % (0 si no se sabe el total).
func (p Progress) Percent() int {
	if p.Total <= 0 {
		return 0
	}
	return min(100, p.Listings*100/p.Total)
}

// ETA estima cuánto falta de la etapa en curso: listado a ~6,5 s por
// página de 30 avisos, fichas a ~6,5 s cada una (el ritmo con la fuente).
func (p Progress) ETA() string {
	const perRequest = 6500 * time.Millisecond
	var left time.Duration
	switch {
	case p.InDetails():
		left = time.Duration(p.DetailsTotal-p.Details) * perRequest
	case p.Total > 0 && p.Listings < p.Total:
		left = time.Duration((p.Total-p.Listings+29)/30) * perRequest
	}
	switch {
	case left <= 0:
		return ""
	case left < time.Minute:
		return "menos de un minuto"
	case left < time.Hour:
		return fmt.Sprintf("unos %d min", int(left.Minutes())+1)
	case left < 48*time.Hour:
		return fmt.Sprintf("unas %d h", int(left.Hours())+1)
	}
	return fmt.Sprintf("unos %d días", int(left.Hours()/24)+1)
}

// New arma la web local. ctx corta las búsquedas en curso al apagar.
func New(ctx context.Context, d Deps) (*Server, error) {
	if len(d.Sources) > 0 {
		web.SetSources(d.Sources)
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	s := &Server{d: d, token: hex.EncodeToString(b), mux: http.NewServeMux(), ctx: ctx, jobs: map[int]*job{}}
	if err := s.parse(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

var funcs = template.FuncMap{
	"asset":      web.AssetURL,
	"sourceName": web.SourceName,
	"sourceID":   web.SourceListingID,
	"money":      domain.FormatMoney,
	"stamp":      web.Stamp,
	"date": func(t time.Time) string {
		if t.IsZero() {
			return "–"
		}
		return t.Local().Format("02/01/2006 15:04")
	},
	"deref": func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	},
	"m2": func(v float64) string {
		if v <= 0 {
			return "–"
		}
		return strconv.FormatFloat(v, 'f', 0, 64) + " m²"
	},
	"change": func(first, cur float64) string {
		if first <= 0 || cur <= 0 || first == cur {
			return ""
		}
		return strings.Replace(fmt.Sprintf("%+.1f %%", (cur-first)/first*100), ".", ",", 1)
	},
}

func (s *Server) parse() error {
	names, err := fs.Glob(templatesFS, "templates/*.html")
	if err != nil {
		return err
	}
	s.pages = map[string]*template.Template{}
	for _, n := range names {
		if n == "templates/layout.html" {
			continue
		}
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templatesFS, "templates/layout.html", n)
		if err != nil {
			return fmt.Errorf("template %s: %w", n, err)
		}
		s.pages[strings.TrimSuffix(strings.TrimPrefix(n, "templates/"), ".html")] = t
	}
	return nil
}

func (s *Server) routes() {
	s.mux.Handle("GET /static/", web.StaticHandler())
	s.mux.HandleFunc("GET /{$}", s.home)
	s.mux.HandleFunc("POST /buscar", s.searchStart)
	s.mux.HandleFunc("POST /fichas", s.detailsStart)
	s.mux.HandleFunc("GET /buscar/{id}", s.searchPage)
	s.mux.HandleFunc("GET /buscar/{id}/estado", s.searchStatus)
	s.mux.HandleFunc("GET /buscar/{id}/eventos", s.searchEvents)
	s.mux.HandleFunc("POST /buscar/{id}/frenar", s.searchStop)
	s.mux.HandleFunc("GET /resultados", s.results)
	s.mux.HandleFunc("GET /aviso/{source}/{id}", s.listing)
}

// Handler devuelve el handler con las protecciones de una web local.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			http.Error(w, "host no permitido", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// Las fotos vienen de la CDN de la fuente.
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https:; style-src 'self'; script-src 'self'; frame-ancestors 'none'")
		if r.Method == http.MethodPost {
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" ||
				subtle.ConstantTimeCompare([]byte(r.PostFormValue("_t")), []byte(s.token)) != 1 {
				http.Error(w, "pedido no permitido: recargá la página", http.StatusForbidden)
				return
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

// localHost acepta solo 127.0.0.1, ::1 y localhost (con puerto): una página
// de internet no puede hablarle a la web local cambiando su DNS.
func localHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

type view struct {
	Title string
	Token string
	Path  string
	Data  any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page, title string, data any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "página inexistente", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, "layout.html", view{Title: title, Token: s.token, Path: r.URL.Path, Data: data}); err != nil {
		s.d.Logger.Error("render", "page", page, "error", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Logger.Error("web local", "path", r.URL.Path, "error", err)
	s.render(w, r, http.StatusInternalServerError, "error", "Error", err.Error())
}

// --- búsquedas ------------------------------------------------------------

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	recent, err := s.d.Library.RecentSearches(r.Context(), 20)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	s.render(w, r, http.StatusOK, "home", "", map[string]any{
		"Recent": recent, "Running": running, "Server": s.d.ContributeServer, "DBPath": s.d.DBPath,
		"Sources": s.d.Sources, "DetailBatch": DetailBatch,
		"Error": r.URL.Query().Get("error"),
	})
}

func formInt(r *http.Request, k string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(k), ".", "")), 10, 64)
	return max(v, 0)
}

func (s *Server) searchStart(w http.ResponseWriter, r *http.Request) {
	f := SearchForm{
		Source: r.PostFormValue("fuente"), Operation: r.PostFormValue("operacion"), Type: r.PostFormValue("tipo"),
		Location: strings.TrimSpace(r.PostFormValue("ubicacion")), Rooms: strings.TrimSpace(r.PostFormValue("ambientes")),
		PriceMin: formInt(r, "precio_min"), PriceMax: formInt(r, "precio_max"), Currency: r.PostFormValue("moneda"),
		URL: strings.TrimSpace(r.PostFormValue("url")), Share: r.PostFormValue("aportar") == "on",
	}
	if f.URL == "" && f.Location == "" {
		http.Redirect(w, r, "/?error=ubicacion", http.StatusSeeOther)
		return
	}
	s.start(w, r, &job{Form: f}) //nolint:contextcheck // el trabajo cuelga del contexto de la app, no del pedido
}

// detailsStart lee las fichas pendientes de una búsqueda guardada.
func (s *Server) detailsStart(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.PostFormValue("k"))
	if key == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.start(w, r, &job{ //nolint:contextcheck // el trabajo cuelga del contexto de la app, no del pedido
		DetailsOnly: true, Form: SearchForm{Share: r.PostFormValue("aportar") == "on"},
		Progress: Progress{Key: key, Now: "Eligiendo las fichas más viejas…"},
	})
}

// start arranca j, salvo que ya haya un trabajo en curso, y lleva a su página.
func (s *Server) start(w http.ResponseWriter, r *http.Request, j *job) {
	s.mu.Lock()
	if s.running != nil {
		// Una búsqueda por vez: el ritmo con la fuente es el mismo que en la CLI.
		id := s.running.ID
		s.mu.Unlock()
		http.Redirect(w, r, "/buscar/"+strconv.Itoa(id), http.StatusSeeOther)
		return
	}
	s.nextJob++
	ctx, cancel := context.WithCancel(s.ctx)
	j.ID, j.Started, j.cancel, j.hub = s.nextJob, time.Now(), cancel, newHub()
	s.jobs[j.ID], s.running = j, j
	s.mu.Unlock()
	go s.run(ctx, j) //nolint:contextcheck // la búsqueda sigue aunque se cierre la pestaña: cuelga del contexto de la app
	http.Redirect(w, r, "/buscar/"+strconv.Itoa(j.ID), http.StatusSeeOther)
}

func (s *Server) run(ctx context.Context, j *job) {
	defer j.cancel()
	var out SearchOutcome
	var err error
	if j.DetailsOnly {
		out, err = s.d.Searcher.Details(ctx, j.Key, DetailBatch, j.Form.Share, jobSink{s: s, j: j})
	} else {
		out, err = s.d.Searcher.Search(ctx, j.Form, jobSink{s: s, j: j})
	}
	s.mu.Lock()
	j.Done, j.Outcome, s.running = true, out, nil
	j.Now = ""
	switch {
	case err == nil:
	case ctx.Err() != nil:
		j.Stopped = true
	case ports.IsChallenge(err) || errors.Is(err, usecase.ErrCrawlAborted):
		j.Blocked = true
		s.d.Logger.Warn("búsqueda frenada por el anti-bot", "error", err)
	default:
		j.Err = err.Error()
		s.d.Logger.Warn("búsqueda fallida", "error", err)
	}
	var done doneData
	if j.succeeded() {
		done.Redirect = "/resultados?k=" + j.Outcome.Key
	}
	s.mu.Unlock()
	j.hub.publish("done", done)
}

// succeeded indica que la búsqueda terminó bien (ni frenada ni con error).
func (j *job) succeeded() bool { return j.Done && !j.Stopped && !j.Blocked && j.Err == "" }

// searchStop frena la búsqueda en curso; lo guardado queda.
func (s *Server) searchStop(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	s.mu.Lock()
	j, ok := s.jobs[id]
	if ok && !j.Done {
		j.cancel()
	}
	s.mu.Unlock()
	http.Redirect(w, r, "/buscar/"+strconv.Itoa(id), http.StatusSeeOther)
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) (job, bool) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		http.NotFound(w, r)
		return job{}, false
	}
	return *j, true
}

func (s *Server) searchPage(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.job(w, r); ok {
		s.render(w, r, http.StatusOK, "search", "Buscando", j)
	}
}

// searchStatus es el bloque de estado: lo pide el navegador cuando cambia de
// forma (aparece el total, empiezan las fichas, termina) y lo usa la recarga
// sin JavaScript.
func (s *Server) searchStatus(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages["search"].ExecuteTemplate(w, "status", j); err != nil {
		s.d.Logger.Error("render", "error", err)
	}
}

func (s *Server) results(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("k")
	items, err := s.d.Library.SearchDashboard(r.Context(), key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	recent, err := s.d.Library.RecentSearches(r.Context(), 500)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := buildDashboard(key, items, lastRun(recent, key), s.d.FXRate)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "results", d.Title, map[string]any{"Key": key, "D": d})
}

func (s *Server) listing(w http.ResponseWriter, r *http.Request) {
	l, hist, ok, err := s.d.Library.ListingWithHistory(r.Context(), r.PathValue("source")+"/"+r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	photos := l.Photos
	if len(photos) > 6 {
		photos = photos[:6]
	}
	s.render(w, r, http.StatusOK, "listing", l.Title, map[string]any{"L": l, "History": hist, "Photos": photos})
}
