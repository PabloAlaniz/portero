// Package web es la interfaz web del servidor (portero serve): login,
// búsquedas guardadas sobre la base compartida, ficha de cada aviso con su
// historial y administración de la cobertura y los jobs. HTML del lado del
// servidor con html/template + htmx; todo embebido en el binario.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

// SessionCookie es el nombre de la cookie de sesión.
const SessionCookie = "portero_session"

// Deps son las dependencias de la interfaz web.
type Deps struct {
	// Sources son las fuentes registradas: dan el nombre que se muestra
	// junto a cada aviso («Ver en Zonaprop»).
	Sources   []ports.SourceInfo
	Auth      *usecase.Auth
	Searches  *usecase.SavedSearches
	Favorites *usecase.Favorites
	// Compare compara un aviso con su zona (nil = sección desactivada).
	Compare  *usecase.Compare
	Listings ports.ListingQuery
	// Rates da el dólar oficial con el que se ordena y filtra por precio (nil = no se
	// informa en la página).
	Rates    ports.ExchangeRateRepo
	Coverage ports.CoverageRepo
	Jobs     ports.JobQueue
	// Health verifica la base (/healthz).
	Health func(context.Context) error
	Clock  ports.Clock
	Logger *slog.Logger
	// TrustProxy toma la IP del cliente de X-Forwarded-For (detrás de un
	// reverse proxy) para limitar los intentos de login.
	TrustProxy bool
	// SignupClosed desactiva el registro abierto (/signup da 404).
	SignupClosed bool
	// Contributions recibe aportes de la comunidad por /api/v1 (nil = API
	// desactivada).
	Contributions *usecase.Contributions
	// Freshness alimenta /zonas: qué zonas están al día (nil = sin página).
	Freshness ports.FreshnessQuery
	// TagManagerID es el contenedor de Google Tag Manager (GTM-XXXXXXX) que
	// cargan las páginas para medir visitas. Vacío = sin medición: no se
	// carga ningún script de terceros.
	TagManagerID string
}

// Server es la aplicación web.
type Server struct {
	d       Deps
	pages   map[string]*pageTemplate
	limiter *loginLimiter
	signups *loginLimiter
	// Límites de la API de aportes: claves nuevas por IP y aportes por clave.
	contribSignups *loginLimiter
	contribUploads *loginLimiter
	// contribIngest acota los aportes que se procesan a la vez: cada uno
	// puede ocupar cientos de MB mientras se valida.
	contribIngest chan struct{}
	mux           *http.ServeMux
	csp           string // ver contentSecurityPolicy
	front         portadaCache
}

var tagManagerIDRe = regexp.MustCompile(`^GTM-[A-Z0-9]{4,12}$`)

// New arma el servidor y parsea los templates.
func New(d Deps) (*Server, error) {
	if len(d.Sources) > 0 {
		SetSources(d.Sources)
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	pages, err := parsePages()
	if err != nil {
		return nil, err
	}
	if d.TagManagerID != "" && !tagManagerIDRe.MatchString(d.TagManagerID) {
		return nil, fmt.Errorf("contenedor de Tag Manager inválido %q: se espera GTM-XXXXXXX", d.TagManagerID)
	}
	s := &Server{
		d: d, pages: pages, mux: http.NewServeMux(),
		limiter: newLoginLimiter(10, 15*time.Minute),
		signups: newLoginLimiter(5, time.Hour),

		contribSignups: newLoginLimiter(5, time.Hour),
		contribUploads: newLoginLimiter(120, time.Hour),
		contribIngest:  make(chan struct{}, maxConcurrentContributions),
		csp:            contentSecurityPolicy(d.Sources, d.TagManagerID != ""),
	}
	s.routes()
	return s, nil
}

// Handler devuelve el handler HTTP con los middlewares globales.
func (s *Server) Handler() http.Handler {
	return s.securityHeaders(s.recoverer(s.withSession(s.mux)))
}

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	files := http.StripPrefix("/static/", http.FileServerFS(static))
	// Las URLs llevan ?v=<hash del contenido>: se pueden cachear un año.
	s.mux.Handle("GET /static/", cacheFor(365*24*time.Hour, files))
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.apiRoutes()

	// Público: la portada y explorar la base no requieren cuenta.
	s.mux.HandleFunc("GET /{$}", s.portada)
	s.mux.HandleFunc("GET /explore", s.explore)
	s.mux.HandleFunc("GET /explore/export.csv", s.exploreExport)
	s.mux.HandleFunc("GET /listings/{source}/{id}", s.listingPage)
	s.mux.HandleFunc("GET /estadisticas", s.statsPage)
	s.mux.HandleFunc("GET /barrios", s.barriosIndex)
	s.mux.HandleFunc("GET /sitemap.xml", s.sitemap)
	s.mux.HandleFunc("GET /robots.txt", s.robots)
	// Catch-all: /{ciudad} y /{ciudad}/{barrio}. Es el patrón menos
	// específico, así que cualquier otra ruta tiene prioridad.
	s.mux.HandleFunc(placesPattern, s.placeRoute)
	if s.d.Freshness != nil {
		s.mux.HandleFunc("GET /zonas", s.zonesPage)
	}
	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("POST /login", s.loginSubmit)
	s.mux.HandleFunc("POST /logout", s.logout)
	if !s.d.SignupClosed {
		s.mux.HandleFunc("GET /signup", s.signupPage)
		s.mux.HandleFunc("POST /signup", s.signupSubmit)
	}

	// Con cuenta: búsquedas guardadas y listas de favoritos.
	user := func(p string, h http.HandlerFunc) { s.mux.Handle(p, s.requireUser(h)) }
	user("GET /mis-busquedas", s.home)
	user("POST /searches", s.searchSave)
	user("GET /searches/{id}", s.searchPage)
	user("POST /searches/{id}", s.searchSave)
	user("POST /searches/{id}/delete", s.searchDelete)
	user("GET /searches/{id}/export.csv", s.searchExport)
	user("GET /favoritos", s.favoritesPage)
	user("POST /favoritos", s.favoritesCreate)
	user("POST /favoritos/toggle", s.favoriteToggle)
	user("GET /favoritos/{id}", s.favoriteListPage)
	user("POST /favoritos/{id}", s.favoriteListRename)
	user("POST /favoritos/{id}/delete", s.favoriteListDelete)
	user("POST /favoritos/{id}/quitar", s.favoriteRemove)
	if s.d.Compare != nil {
		user("GET /comparar", s.comparisonsPage)
		user("POST /comparar", s.compareCreate)
		user("GET /comparar/{id}", s.comparisonPage)
		user("GET /comparar/{id}/pendientes", s.comparisonPending)
		user("GET /comparar/{id}/export.csv", s.comparisonExport)
		user("POST /comparar/{id}/delete", s.comparisonDelete)
		user("POST /comparar/{id}/compartir", s.comparisonShare)
		user("POST /comparar/{id}/dejar-de-compartir", s.comparisonUnshare)
		// Informe compartido: solo lectura, sin cuenta.
		s.mux.HandleFunc("GET /c/{token}", s.sharedComparisonPage)
	}

	admin := func(p string, h http.HandlerFunc) { s.mux.Handle(p, s.requireUser(s.requireAdmin(h))) }
	admin("GET /admin/coverage", s.adminCoverage)
	admin("POST /admin/coverage/{key}/run", s.adminCoverageRun)
	admin("POST /admin/coverage/{key}/pause", s.adminCoverageEnable(false))
	admin("POST /admin/coverage/{key}/resume", s.adminCoverageEnable(true))
	admin("GET /admin/jobs", s.adminJobs)
	admin("GET /admin/users", s.adminUsers)
	admin("POST /admin/users", s.adminUserCreate)
	admin("POST /admin/users/status", s.adminUserStatus)
}

// --- contexto de la sesión -------------------------------------------------

type ctxKey int

const sessionKey ctxKey = iota

type sessionInfo struct {
	user    domain.User
	session domain.Session
	token   string
}

func currentSession(r *http.Request) (sessionInfo, bool) {
	si, ok := r.Context().Value(sessionKey).(sessionInfo)
	return si, ok
}

// withSession carga la sesión de la cookie (si hay) y verifica el origen y
// el token CSRF de todo pedido que modifica algo.
func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
			sess, u, ok, err := s.d.Auth.Authenticate(r.Context(), c.Value)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			if ok {
				r = r.WithContext(context.WithValue(r.Context(), sessionKey, sessionInfo{user: u, session: sess, token: c.Value}))
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) {
				http.Error(w, "origen no permitido", http.StatusForbidden)
				return
			}
			if si, ok := currentSession(r); ok && !validCSRF(r, si.session.CSRF) {
				http.Error(w, "token CSRF inválido: recargá la página", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rechaza pedidos que vienen de otro sitio (CSRF, incluido el
// formulario de login).
func sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "cross-site", "same-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Navegadores viejos sin Sec-Fetch-Site ni Origin: alcanza el token
		// CSRF (las rutas sin sesión no modifican datos de nadie).
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func validCSRF(r *http.Request, want string) bool {
	got := r.Header.Get("X-CSRF-Token")
	if got == "" {
		got = r.PostFormValue("_csrf")
	}
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := currentSession(r); !ok {
			// Después del login vuelve a donde estaba: la página actual
			// (htmx) o la que pidió (GET). Un POST sin sesión no se repite.
			next := r.URL.RequestURI()
			if r.Method != http.MethodGet {
				next = localPath(r.Header.Get("HX-Current-URL"), r.Referer())
			}
			to := "/login?next=" + url.QueryEscape(next)
			if isHX(r) {
				w.Header().Set("HX-Redirect", to)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localPath devuelve la ruta (con query) del primer URL válido, o "/".
func localPath(urls ...string) string {
	for _, raw := range urls {
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			return safeNext(u.RequestURI())
		}
	}
	return "/"
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if si, _ := currentSession(r); !si.user.IsAdmin() {
			s.renderError(w, r, http.StatusForbidden, "Esta sección es solo para administradores.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy: sin scripts ni estilos inline. Las fotos vienen del
// CDN de cada fuente y de ningún otro lado: los avisos pueden llegar por un
// aporte, y una imagen de un host cualquiera serviría para registrar a
// quienes visitan la web.
//
// Con Tag Manager (analytics) se suman solo los hosts de Google que usa la
// etiqueta de Analytics. Los scripts inline siguen prohibidos: las etiquetas
// de HTML personalizado del contenedor no corren.
func contentSecurityPolicy(sources []ports.SourceInfo, analytics bool) string {
	img := []string{"'self'", "data:"}
	script, connect := "'self'", "'self'"
	if analytics {
		img = append(img, "https://*.google-analytics.com", "https://*.googletagmanager.com")
		script += " https://*.googletagmanager.com"
		connect += " https://*.google-analytics.com https://*.analytics.google.com https://*.googletagmanager.com"
	}
	for _, src := range sources {
		for _, h := range src.PhotoHosts {
			if h = strings.ToLower(strings.TrimSpace(h)); h != "" && !strings.ContainsAny(h, " ;,'\"/") {
				img = append(img, "https://"+h, "https://*."+h)
			}
		}
	}
	return "default-src 'self'; img-src " + strings.Join(img, " ") + "; " +
		"style-src 'self'; script-src " + script + "; connect-src " + connect +
		"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", s.csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint // valor centinela de net/http
					panic(v)
				}
				s.d.Logger.Error("panic en un handler", "path", r.URL.Path, "panic", v)
				http.Error(w, "error interno", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func cacheFor(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+itoa(int(d.Seconds())))
		next.ServeHTTP(w, r)
	})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if s.d.Health != nil {
		if err := s.d.Health(r.Context()); err != nil {
			s.d.Logger.Error("healthz", "error", err)
			http.Error(w, "base no disponible", http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = w.Write([]byte("ok\n"))
}

// clientIP es la IP para los límites por IP (login, altas, claves de
// aportante). Con TrustProxy se toma la última entrada de X-Forwarded-For:
// es la que agregó el reverse proxy de confianza (nginx, Caddy y Traefik
// agregan al final). Las anteriores las manda el cliente y se pueden
// inventar para esquivar los límites. Supone un solo proxy adelante.
func (s *Server) clientIP(r *http.Request) string {
	if s.d.TrustProxy {
		if ip := lastForwardedFor(r.Header.Values("X-Forwarded-For")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// lastForwardedFor devuelve la última IP de los headers X-Forwarded-For (un
// proxy puede mandar el header repetido en vez de una lista).
func lastForwardedFor(values []string) string {
	for i := len(values) - 1; i >= 0; i-- {
		parts := strings.Split(values[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			if ip := strings.TrimSpace(parts[j]); ip != "" {
				return ip
			}
		}
	}
	return ""
}

// secureRequest indica si el pedido llegó por HTTPS (directo o vía proxy):
// en ese caso la cookie lleva Secure.
func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// loginLimiter frena los intentos fallidos de login por IP.
type loginLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
}

func newLoginLimiter(maxFails int, window time.Duration) *loginLimiter {
	return &loginLimiter{max: maxFails, window: window, fails: map[string][]time.Time{}}
}

func (l *loginLimiter) prune(key string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range l.fails[key] {
		if now.Sub(t) < l.window {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = keep
	}
	return keep
}

func (l *loginLimiter) blocked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key, now)) >= l.max
}

func (l *loginLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[key] = append(l.prune(key, now), now)
	if len(l.fails) > 10_000 { // tope de memoria: se olvida todo
		l.fails = map[string][]time.Time{}
	}
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	s.d.Logger.Error("error en un handler", "path", r.URL.Path, "error", err)
	s.renderError(w, r, http.StatusInternalServerError, "Ocurrió un error interno. Probá de nuevo en un rato.")
}
