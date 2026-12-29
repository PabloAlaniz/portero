package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rogpeppe/go-internal/testscript"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/fixture"
	"github.com/pabloalaniz/portero/internal/adapters/passwords"
	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/testutil/pgtest"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

// TestMain registra el binario "portero" para los scripts de testdata/script.
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){"portero": func() { os.Exit(run()) }})
}

// fakeSite sirve los fixtures reales de testdata/ imitando las rutas de la fuente:
//
//	/propiedades/...           ficha
//	/...bloqueado...           challenge de Cloudflare (403)
//	/...inexistente...         404
//	/...sin-estado...          listado sin __PRELOADED_STATE__ (simula un
//	                           cambio del HTML: solo lo lee el parser dom)
//	/...rotando...             listado de 1 página que cambia entre pedidos
//	                           (contados por ruta): desde el 2do, el aviso
//	                           48845214 se reemplaza por 99999999 y un precio
//	                           baja 10 %
//	cualquier otro *.html      listado de Palermo
//	POST /...                  webhook: guarda el cuerpo (ver `hooklog`); las
//	                           rutas /bot... responden como la API de Telegram
func fakeSite(t *testing.T) *httptest.Server {
	t.Helper()
	root := filepath.Join("..", "..", "testdata")
	load := func(name string) []byte {
		b, err := fixture.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	listing := load("zonaprop/listing_palermo_p1_2026-10-18.html.gz")
	detail := load("zonaprop/detail_48845214_2026-10-18.html.gz")
	challenge := load("challenge_cloudflare_2026-10-18.html")
	noState := bytes.ReplaceAll(listing, []byte("__PRELOADED_STATE__"), []byte("__OTRO_NOMBRE__"))
	onePage := bytes.Replace(listing, []byte(`"totalPages":114`), []byte(`"totalPages":1`), 1)
	changed := bytes.ReplaceAll(onePage, []byte("48845214"), []byte("99999999"))
	changed = bytes.Replace(changed, []byte(`"amount":1200000`), []byte(`"amount":1080000`), 1)
	var mu sync.Mutex
	rotations := map[string]int{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			hooks.add(r.URL.Path, b)
			if strings.HasPrefix(r.URL.Path, "/bot") {
				_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
			}
			return
		}
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/sitemaps_https.xml":
			_, _ = io.WriteString(w, `<sitemapindex><sitemap><loc>`+base+`/sitemap_list_https_1.xml.gz</loc></sitemap>`+
				`<sitemap><loc>`+base+`/sitemap_prop_https_1.xml.gz</loc></sitemap></sitemapindex>`)
			return
		case "/sitemap_prop_https_1.xml.gz":
			_, _ = io.WriteString(w, `<urlset>`+
				`<url><loc>`+base+`/propiedades/clasificado/veclapin-depto-60615045.html</loc><lastmod>2026-11-04</lastmod></url>`+
				`<url><loc>`+base+`/propiedades/clasificado/veclapin-casa-60615046.html</loc><lastmod>2026-11-05</lastmod></url>`+
				`</urlset>`)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch p := r.URL.Path; {
		case strings.Contains(p, "bloqueado"):
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write(challenge)
		case strings.Contains(p, "inexistente"):
			http.NotFound(w, r)
		case strings.Contains(p, "redirigida"):
			// Un filtro que el sitio no conoce: manda a una búsqueda más amplia.
			http.Redirect(w, r, "/departamentos-alquiler.html", http.StatusFound)
		case strings.Contains(p, "sin-estado"):
			_, _ = w.Write(noState)
		case strings.Contains(p, "rotando"):
			mu.Lock()
			rotations[p]++
			n := rotations[p]
			mu.Unlock()
			if n == 1 {
				_, _ = w.Write(onePage)
			} else {
				_, _ = w.Write(changed)
			}
		case strings.HasPrefix(p, "/propiedades/"):
			_, _ = w.Write(detail)
		case strings.HasSuffix(p, ".html"):
			_, _ = w.Write(listing)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// hookLog guarda los POST que recibe la fuente falso, por ruta.
type hookLog struct {
	mu     sync.Mutex
	bodies map[string][]string
}

func (h *hookLog) add(path string, b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bodies == nil {
		h.bodies = map[string][]string{}
	}
	h.bodies[path] = append(h.bodies[path], string(b))
}

func (h *hookLog) get(path string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.bodies[path]...)
}

var hooks hookLog

// cmdHookLog implementa `hooklog /ruta`: imprime los cuerpos recibidos en esa
// ruta, uno por línea, y falla si no hubo ninguno (con ! espera ninguno).
func cmdHookLog(ts *testscript.TestScript, neg bool, args []string) {
	if len(args) != 1 {
		ts.Fatalf("uso: hooklog /ruta")
	}
	got := hooks.get(args[0])
	if neg {
		if len(got) > 0 {
			ts.Fatalf("%s recibió %d POST", args[0], len(got))
		}
		return
	}
	if len(got) == 0 {
		ts.Fatalf("%s no recibió ningún POST", args[0])
	}
	_, _ = ts.Stdout().Write([]byte(strings.Join(got, "\n") + "\n"))
}

func TestCLI(t *testing.T) {
	srv := fakeSite(t)
	testscript.Run(t, testscript.Params{
		Dir: filepath.Join("testdata", "script"),
		Setup: func(env *testscript.Env) error {
			// Zonaprop apunta a la fuente falso: ningún script sale a la red.
			env.Setenv("PORTERO_SOURCE_ZONAPROP_BASE_URL", srv.URL)
			env.Setenv("SITE", srv.URL)
			env.Setenv("PORTERO_FETCHER", "plain")
			env.Setenv("PORTERO_DELAY_MIN", "0s")
			env.Setenv("PORTERO_DELAY_MAX", "0s")
			env.Setenv("PORTERO_LOG_LEVEL", "error")
			env.Setenv("PORTERO_CHECKPOINT_DIR", filepath.Join(env.WorkDir, "checkpoints"))
			// Con PORTERO_PG_TEST_DSN, cada script tiene su esquema de Postgres.
			env.Setenv("PORTERO_CONTRIBUTE_CONFIG", filepath.Join(env.WorkDir, "contribute.json"))
			// La web compartida por defecto: un puerto cerrado (los tests no
			// salen a la red; contribute_pg levanta una de verdad).
			env.Setenv("PORTERO_CONTRIBUTE_SERVER", "http://127.0.0.1:1")
			// La CLI aporta por defecto; los scripts no, salvo los de aportes.
			env.Setenv("PORTERO_SHARE", "0")
			if os.Getenv(pgtest.EnvDSN) != "" {
				env.Setenv("PORTERO_DATABASE_URL", pgtest.DSN(t))
			}
			return nil
		},
		Condition: func(cond string) (bool, error) {
			if cond == "postgres" {
				return os.Getenv(pgtest.EnvDSN) != "", nil
			}
			return false, fmt.Errorf("condición desconocida %q", cond)
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"exitcode": cmdExitCode, "hooklog": cmdHookLog, "pgq": cmdPGQuery,
			"contribserver": cmdContribServer,
		},
		UpdateScripts: os.Getenv("UPDATE_SCRIPTS") == "1",
	})
}

// cmdPGQuery implementa `pgq 'SELECT …'`: corre la consulta contra la base
// del script e imprime cada fila con sus columnas separadas por "|".
// cmdContribServer levanta la web con la API de aportes sobre la base del
// script (validando contra la fuente falso) y deja su URL en $CONTRIB_SERVER.
func cmdContribServer(ts *testscript.TestScript, neg bool, _ []string) {
	if neg {
		ts.Fatalf("uso: contribserver")
	}
	url, err := contribServer(ts, ts.Getenv("PORTERO_DATABASE_URL"), ts.Getenv("SITE"))
	if err != nil {
		ts.Fatalf("contribserver: %v", err)
	}
	ts.Setenv("CONTRIB_SERVER", url)
}

func contribServer(ts *testscript.TestScript, dsn, site string) (string, error) {
	db, err := pgstore.Connect(context.Background(), dsn)
	if err != nil {
		return "", err
	}
	ts.Defer(db.Close)
	auth, err := usecase.NewAuth(db, db, passwords.Bcrypt{Cost: 4}, timing.System{})
	if err != nil {
		return "", err
	}
	src, err := zonaprop.New(site)
	if err != nil {
		return "", err
	}
	contrib, err := usecase.NewContributions(db, db, usecase.Deps{
		Sources: sourcetest.Catalog{src}, Clock: timing.System{},
	}, usecase.DefaultContributionLimits)
	if err != nil {
		return "", err
	}
	w, err := web.New(web.Deps{
		Auth: auth, Searches: usecase.NewSavedSearches(db, timing.System{}), Favorites: usecase.NewFavorites(db, timing.System{}),
		Listings: db, Coverage: db, Jobs: db, Health: db.Ping, Clock: timing.System{}, Contributions: contrib,
	})
	if err != nil {
		return "", err
	}
	hs := httptest.NewServer(w.Handler())
	ts.Defer(hs.Close)
	return hs.URL, nil
}

func cmdPGQuery(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("uso: pgq 'SELECT …'")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, ts.Getenv("PORTERO_DATABASE_URL"))
	if err != nil {
		ts.Fatalf("conectando: %v", err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, args[0])
	if err != nil {
		ts.Fatalf("consulta: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			ts.Fatalf("leyendo fila: %v", err)
		}
		cols := make([]string, len(vals))
		for i, v := range vals {
			cols[i] = fmt.Sprint(v)
		}
		_, _ = fmt.Fprintln(ts.Stdout(), strings.Join(cols, "|"))
	}
	if err := rows.Err(); err != nil {
		ts.Fatalf("consulta: %v", err)
	}
}

// cmdExitCode implementa `exitcode N comando args...`: corre el comando y
// verifica el código de salida exacto (el `!` de testscript solo distingue
// éxito de fallo).
func cmdExitCode(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("uso: exitcode N comando [args...]")
	}
	want, err := strconv.Atoi(args[0])
	if err != nil {
		ts.Fatalf("código inválido %q", args[0])
	}
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			ts.Fatalf("ejecutando %s: %v", args[1], err)
		}
		got = ee.ExitCode()
	}
	if got != want {
		ts.Fatalf("código de salida %d, want %d", got, want)
	}
}

// El 130 (Ctrl-C) depende de una señal: se prueba el mapeo directo.
func TestExitCode(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{errors.New("cualquiera"), 1},
		{&ports.ChallengeError{URL: "u", StatusCode: 403}, 3},
		{fmt.Errorf("envuelto: %w", &ports.ChallengeError{URL: "u"}), 3},
		{usecase.ErrCrawlAborted, 3},
		{fmt.Errorf("%w: precio", usecase.ErrDrift), 4},
		{context.Canceled, 130},
		{fmt.Errorf("envuelto: %w", context.Canceled), 130},
	}
	for _, c := range cases {
		if got := exitCode(c.err); got != c.want {
			t.Errorf("exitCode(%v)=%d, want %d", c.err, got, c.want)
		}
	}
}

func TestDefaultResumeKeyIncludesFilters(t *testing.T) {
	base := domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "casas", Location: "tigre", Sort: domain.SortPriceAsc}
	withPool := base
	withPool.MortgageReady = true
	withArea := base
	withArea.Area = &domain.AreaRange{Min: 100, Max: 200}
	cat := testCatalog(t)
	keys := map[string]bool{}
	for _, q := range []domain.SearchQuery{base, withPool, withArea} {
		keys[defaultResumeKey(cat, q)] = true
	}
	if len(keys) != 3 {
		t.Errorf("búsquedas distintas comparten checkpoint: %v", keys)
	}
	if k := defaultResumeKey(cat, base); k != "zonaprop-casas-venta-tigre-orden-precio-ascendente" {
		t.Errorf("clave=%q", k)
	}
}

// El ejemplo documentado tiene que seguir siendo válido.
func TestExampleSearchesFile(t *testing.T) {
	cfg, err := loadWatchFile(filepath.Join("..", "..", "examples", "searches.yaml"), testCatalog(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Searches) < 2 || cfg.Interval != 6*time.Hour || cfg.Searches[0].Pages != 2 {
		t.Errorf("config=%+v", cfg)
	}
}

func TestParseInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{"30m": 30 * time.Minute, "1d": 24 * time.Hour, "2h30m": 150 * time.Minute} {
		if got, err := parseInterval(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"0s", "-1h", "xd", "mañana"} {
		if _, err := parseInterval(bad); err == nil {
			t.Errorf("%s debería fallar", bad)
		}
	}
}

func TestExampleCoverageFiles(t *testing.T) {
	for file, want := range map[string]int{"coverage.yaml": 2 + 3*6, "coverage-caba.yaml": 48 * 2 * 3, "coverage-gba.yaml": 24 * 2 * 2} {
		units, err := loadCoverageFile(filepath.Join("..", "..", "examples", file), testCatalog(t))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(units) != want {
			t.Errorf("%s: %d unidades, want %d", file, len(units), want)
		}
		for _, u := range units {
			every := 7 * 24 * time.Hour
			if u.Mode == domain.CoverageCount {
				every = 24 * time.Hour
			}
			if u.Every != every || !u.Enabled || u.Query.Sort != domain.SortPriceAsc {
				t.Errorf("%s: %+v", file, u)
			}
		}
	}
}

func TestCoverageUnitsOverrideMatrix(t *testing.T) {
	units, err := parseCoverageFile(strings.NewReader(`
matrix:
  - operations: [venta]
    types: [departamentos]
    locations: [retiro, palermo]
units:
  - operation: venta
    type: departamentos
    location: retiro
    views: true
`), testCatalog(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 2 || !units[0].Views || units[0].Query.Location != "retiro" || units[1].Views {
		t.Fatalf("units=%+v", units)
	}
	// Repetida dentro de matrix: error (no hay una intención clara).
	_, err = parseCoverageFile(strings.NewReader(`
matrix:
  - operations: [venta]
    types: [departamentos]
    locations: [retiro, retiro]
`), testCatalog(t))
	if err == nil || !strings.Contains(err.Error(), "unidad repetida") {
		t.Errorf("repetida en matrix: %v", err)
	}
}

func TestResolveSiteURL(t *testing.T) {
	cfg := config.Default()
	cfg.BaseURL = "https://portal.test/"
	cat, err := app.NewCatalog(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolveSiteURL(cat, "/deptos-venta.html"); err != nil || got != "https://portal.test/deptos-venta.html" {
		t.Errorf("ruta: %q %v", got, err)
	}
	if got, err := resolveSiteURL(cat, "https://www.portal.test/x.html"); err != nil || got != "https://www.portal.test/x.html" {
		t.Errorf("absoluta: %q %v", got, err)
	}
	if _, err := resolveSiteURL(cat, "https://otro.test/x.html"); err == nil {
		t.Error("una URL de otro sitio tiene que fallar")
	}
	if _, err := resolveSiteURL(cat, "/avisos-api/x"); err == nil {
		t.Error("las APIs internas no se consultan")
	}
}

// testCatalog son las fuentes registradas con la config por defecto.
func testCatalog(t *testing.T) *app.Catalog {
	t.Helper()
	cat, err := app.NewCatalog(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	return cat
}
