package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/web/local"
)

// La web local de punta a punta: formulario → búsqueda entera (crawl contra
// la fuente falso; "rotando" informa 1 página) → SQLite → resultados y ficha.
func TestLocalAppEndToEnd(t *testing.T) {
	// Solo la ficha 48845214 existe; las demás dan 404 y se saltean (parsear
	// 30 fichas de 500 KB con -race tarda más de un minuto).
	upstream, _ := url.Parse(fakeSite(t).URL)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/propiedades/") && !strings.Contains(r.URL.Path, "48845214") {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer site.Close()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.BaseURL, cfg.Fetcher.Name = site.URL, "plain"
	cfg.DelayMin, cfg.DelayMax, cfg.LogLevel = 20*time.Millisecond, 20*time.Millisecond, "error"
	cfg.ContributeConfig = filepath.Join(dir, "contribute.json")
	// Checkbox marcado con la web compartida caída: la búsqueda sigue igual.
	cfg.ContributeServer = "http://127.0.0.1:1"
	g := &globalFlags{cfg: cfg}
	db := filepath.Join(dir, "portero.db")
	ctx := context.Background()
	lib, err := sqlitestore.Open(ctx, db, "")
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	logger := app.NewLogger(io.Discard, "error", "text")
	srv, err := local.New(ctx, local.Deps{
		Sources:  []ports.SourceInfo{{ID: "zonaprop", Name: "Zonaprop"}},
		Searcher: localSearcher{g: g, db: db, logger: logger}, Library: lib,
		Logger: logger, DBPath: db, ContributeServer: cfg.ContributeServer,
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		resp, err := cl.Get(hs.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	_, home := get("/")
	tok := regexp.MustCompile(`name="_t" value="([0-9a-f]+)"`).FindStringSubmatch(home)
	if tok == nil {
		t.Fatal("no encontré el token en el formulario")
	}
	resp, err := cl.PostForm(hs.URL+"/buscar", url.Values{"_t": {tok[1]}, "operacion": {"alquiler"}, "tipo": {"departamentos"}, "ubicacion": {"rotando-local"}, "aportar": {"on"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	job := resp.Header.Get("Location")
	// El avance llega en vivo (SSE) hasta el evento de fin.
	evCtx, cancelEv := context.WithTimeout(ctx, 60*time.Second)
	defer cancelEv()
	req, _ := http.NewRequestWithContext(evCtx, http.MethodGet, hs.URL+job+"/eventos", nil)
	evResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	stream, _ := io.ReadAll(evResp.Body)
	evResp.Body.Close()
	events := string(stream)
	m := regexp.MustCompile(`event: done\ndata: \{"redirect":"([^"]+)"\}`).FindStringSubmatch(events)
	if m == nil {
		t.Fatalf("sin fin exitoso; stream:\n%s", events)
	}
	results := m[1]
	for _, want := range []string{"event: wait", "Pausa de cortesía", "Página 1 de 1", "Listado completo: 30 avisos", "Empiezan las fichas: 30", "208 vistas · 12 días publicado", `"warn":true`, `"inDetails":true`} {
		if !strings.Contains(events, want) {
			t.Errorf("falta %q en el stream", want)
		}
	}
	_, body := get(results)
	if n := strings.Count(body, `href="/aviso/`); n != 30 {
		t.Errorf("avisos en resultados: %d", n)
	}
	// Etapa de fichas: la del 48845214 (208 vistas, 12 días publicado).
	if !strings.Contains(body, `<td class="num">208</td>`) || !strings.Contains(body, `<td class="num">12</td>`) {
		t.Error("faltan vistas y días publicado de la ficha leída")
	}
	_, done := get(job + "/estado")
	if !strings.Contains(done, "y 30 fichas") {
		t.Errorf("estado final: %s", done)
	}
	if _, body = get("/aviso/zonaprop/48845214"); !strings.Contains(body, "Ver en Zonaprop") {
		t.Error("ficha del aviso")
	}
	if _, home = get("/"); !strings.Contains(home, "departamentos-alquiler-rotando-local-orden-precio-ascendente") {
		t.Error("la búsqueda debería figurar en el inicio")
	}
	// En el inicio: 1 ficha al día y 29 por leer (las que dieron 404), con
	// su botón. Leerlas no repite el listado.
	key := "zonaprop-departamentos-alquiler-rotando-local-orden-precio-ascendente"
	if !strings.Contains(home, `<td class="num">1</td>`) || !strings.Contains(home, `29 <button class="btn btn-sm" type="submit" name="k" value="`+key+`"`) {
		t.Errorf("faltan los conteos de fichas en el inicio:\n%s", home)
	}
	resp, err = cl.PostForm(hs.URL+"/fichas", url.Values{"_t": {tok[1]}, "k": {key}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	job = resp.Header.Get("Location")
	req, _ = http.NewRequestWithContext(evCtx, http.MethodGet, hs.URL+job+"/eventos", nil)
	if evResp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	stream, _ = io.ReadAll(evResp.Body)
	evResp.Body.Close()
	if events = string(stream); !strings.Contains(events, `"redirect":"/resultados?k=`+key+`"`) ||
		!strings.Contains(events, "Empiezan las fichas: 29") || strings.Contains(events, "Listado completo") {
		t.Errorf("lectura de fichas; stream:\n%s", events)
	}
	if _, done = get(job + "/estado"); !strings.Contains(done, "Se pidieron 29 de 29 fichas") {
		t.Errorf("estado final de las fichas: %s", done)
	}
	if n, _ := lib.RecentSearches(ctx, 1); len(n) != 1 || n[0].Runs != 1 || n[0].Active != 30 || n[0].DetailFresh != 1 {
		t.Errorf("leer fichas no es otra corrida ni cambia los avisos: %+v", n)
	}
	// No se pudo pedir la clave: no quedó nada guardado.
	if _, err := os.Stat(cfg.ContributeConfig); !os.IsNotExist(err) {
		t.Errorf("no debería haber credenciales: %v", err)
	}
}

func TestLocalAppRejectsPublicAddr(t *testing.T) {
	g := &globalFlags{cfg: config.Default()}
	err := runLocalApp(context.Background(), g, "0.0.0.0:7878", filepath.Join(t.TempDir(), "x.db"), 1450, false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "solo en 127.0.0.1") {
		t.Errorf("%v", err)
	}
}
