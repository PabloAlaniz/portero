package local

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

type fakeSearcher struct {
	release chan struct{}
	err     error
	got     SearchForm
	// Lo pedido a Details.
	detailsKey   string
	detailsLimit int
	detailsShare bool
	mu           sync.Mutex
}

func (f *fakeSearcher) Search(ctx context.Context, form SearchForm, sink Sink) (SearchOutcome, error) {
	f.mu.Lock()
	f.got = form
	f.mu.Unlock()
	sink.Activity(Activity{Text: "Página 1 de 4: 30 avisos, todos nuevos"})
	sink.Progress(Progress{Pages: 1, Listings: 30, Total: 120, Now: "Página 1 de 4"})
	sink.Wait(5*time.Second, "Pausa de cortesía con la fuente")
	select {
	case <-f.release:
	case <-ctx.Done():
		return SearchOutcome{Key: "departamentos-alquiler-palermo", Listings: 30, Total: 120}, ctx.Err()
	}
	return SearchOutcome{Key: "departamentos-alquiler-palermo", Pages: 4, Listings: 120, Total: 120}, f.err
}

func (f *fakeSearcher) Details(_ context.Context, key string, limit int, share bool, sink Sink) (SearchOutcome, error) {
	f.mu.Lock()
	f.detailsKey, f.detailsLimit, f.detailsShare = key, limit, share
	f.mu.Unlock()
	sink.Progress(Progress{Key: key, Details: 2, DetailsTotal: 2})
	return SearchOutcome{Key: key, Shared: share}, f.err
}

type fakeLibrary struct{}

func (fakeLibrary) RecentSearches(context.Context, int) ([]domain.LocalSearch, error) {
	return []domain.LocalSearch{{
		Key: "departamentos-alquiler-palermo", Runs: 3, Listings: 60, StartedAt: time.Now(),
		Active: 58, DetailFresh: 41, DetailStale: 5,
	}}, nil
}

func (fakeLibrary) SearchDashboard(_ context.Context, key string) ([]domain.ResultItem, error) {
	if key != "departamentos-alquiler-palermo" {
		return nil, nil
	}
	return []domain.ResultItem{{
		ListingRow: domain.ListingRow{
			ID: "48845214", Title: "Depto luminoso", Price: 900_000,
			FirstPrice: 1_000_000, Currency: domain.CurrencyARS, Neighborhood: "Palermo", URL: "https://www.portal.test/propiedades/x-48845214.html",
		},
		Publisher: "Inmo </script>",
	}}, nil
}

func (fakeLibrary) ListingWithHistory(_ context.Context, id string) (domain.Listing, []domain.PricePoint, bool, error) {
	if id != "zonaprop/48845214" {
		return domain.Listing{}, nil, false, nil
	}
	return domain.Listing{Source: "zonaprop", ID: "48845214", Title: "Depto luminoso", URL: "https://www.portal.test/propiedades/x-48845214.html", Description: "Al frente"},
		[]domain.PricePoint{{Kind: "price", Currency: domain.CurrencyARS, Amount: 1_000_000}}, true, nil
}

type env struct {
	srv      *httptest.Server
	searcher *fakeSearcher
	token    string
	client   *http.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{searcher: &fakeSearcher{release: make(chan struct{})}}
	s, err := New(context.Background(), Deps{Sources: []ports.SourceInfo{{ID: "zonaprop", Name: "Zonaprop"}}, Searcher: e.searcher, Library: fakeLibrary{}, DBPath: "/tmp/portero.db", ContributeServer: "https://portero.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	e.token = s.token
	e.srv = httptest.NewServer(s.Handler())
	t.Cleanup(e.srv.Close)
	e.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

func (e *env) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := e.client.Get(e.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) post(t *testing.T, path string, form url.Values) *http.Response {
	t.Helper()
	resp, err := e.client.PostForm(e.srv.URL+path, form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestSearchFlow(t *testing.T) {
	e := newEnv(t)
	code, body := e.get(t, "/")
	if code != http.StatusOK || !strings.Contains(body, "departamentos-alquiler-palermo") || !strings.Contains(body, "/tmp/portero.db") {
		t.Fatalf("home: %d", code)
	}
	resp := e.post(t, "/buscar", url.Values{
		"_t": {e.token}, "operacion": {"alquiler"}, "tipo": {"departamentos"},
		"ubicacion": {"palermo"}, "precio_max": {"1.500.000"},
	})
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !regexp.MustCompile(`^/buscar/\d+$`).MatchString(loc) {
		t.Fatalf("buscar: %d %s", resp.StatusCode, loc)
	}
	// Mientras corre, una segunda búsqueda lleva a la que está en curso.
	if r2 := e.post(t, "/buscar", url.Values{"_t": {e.token}, "ubicacion": {"retiro"}}); r2.Header.Get("Location") != loc {
		t.Errorf("segunda búsqueda: %s", r2.Header.Get("Location"))
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, body = e.get(t, loc+"/estado")
		if strings.Contains(body, `data-k="total">120<`) || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(body, "25 %") || !strings.Contains(body, `<progress`) {
		t.Fatalf("estado en curso: %s", body)
	}
	e.searcher.mu.Lock()
	got := e.searcher.got
	e.searcher.mu.Unlock()
	if got.PriceMax != 1_500_000 || got.Location != "palermo" {
		t.Errorf("formulario: %+v", got)
	}
	// En vivo: al conectar llega la foto (actividad, avance y la espera en
	// curso); al terminar, el fin con a dónde ir.
	stream := openEvents(t, e.srv.URL+loc+"/eventos", "")
	snap := stream.until(t, "wait")
	if kinds(snap) != "activity progress wait" || !strings.Contains(snap[1].data, `"percent":25`) ||
		!strings.Contains(snap[1].data, `"now":"Página 1 de 4"`) || !strings.Contains(snap[2].data, `"seconds":5`) {
		t.Fatalf("foto: %+v", snap)
	}
	close(e.searcher.release)
	done := stream.until(t, "done")
	last := done[len(done)-1]
	if !strings.Contains(last.data, `"redirect":"/resultados?k=departamentos-alquiler-palermo"`) {
		t.Errorf("fin: %+v", last)
	}
	// Reconectar después del fin devuelve solo el fin y cierra.
	again := openEvents(t, e.srv.URL+loc+"/eventos", last.id)
	if evs := again.until(t, "done"); kinds(evs) != "done" {
		t.Errorf("reconexión: %+v", evs)
	}
	code, body = e.get(t, "/resultados?k=departamentos-alquiler-palermo")
	if code != http.StatusOK || !strings.Contains(body, "Depto luminoso") || !strings.Contains(body, "-10,0 %") {
		t.Errorf("resultados: %d", code)
	}
	// El tablero: payload JSON embebido (sin poder cerrar el <script>),
	// pestañas y la tabla para cuando no hay JS.
	_, payload, ok := strings.Cut(body, `<script type="application/json" id="dash-data">`)
	payload, _, _ = strings.Cut(payload, "</script>")
	var dash struct {
		Meta  dashMeta         `json:"meta"`
		Items []map[string]any `json:"items"`
	}
	if !ok || json.Unmarshal([]byte(payload), &dash) != nil || len(dash.Items) != 1 || dash.Items[0]["pub"] != "Inmo </script>" || dash.Items[0]["u"] != "https://www.portal.test/propiedades/x-48845214.html" ||
		dash.Meta.Currency != "ARS" || dash.Meta.FXRate != domain.DefaultFXRate || dash.Meta.Runs != 3 {
		t.Errorf("payload del tablero: %q", payload)
	}
	for _, want := range []string{
		"Departamentos · Alquiler · Palermo", `id="tab-ofertas"`, `id="fallback-table"`, "results.js",
		`data-export="csv"`, `data-export="pdf"`, `id="print-summary"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("resultados sin %q", want)
		}
	}
	if code, body := e.get(t, "/resultados?k=nada"); code != http.StatusOK || !strings.Contains(body, "no tiene resultados guardados") {
		t.Errorf("búsqueda sin resultados: %d", code)
	}
	code, body = e.get(t, "/aviso/zonaprop/48845214")
	if code != http.StatusOK || !strings.Contains(body, "Al frente") || !strings.Contains(body, "Ver en Zonaprop") {
		t.Errorf("aviso: %d", code)
	}
	if code, _ := e.get(t, "/aviso/zonaprop/nada"); code != http.StatusNotFound {
		t.Errorf("aviso inexistente: %d", code)
	}
}

func TestSearchStop(t *testing.T) {
	e := newEnv(t)
	loc := e.post(t, "/buscar", url.Values{"_t": {e.token}, "ubicacion": {"palermo"}}).Header.Get("Location")
	_, page := e.get(t, loc)
	if !strings.Contains(page, loc+"/frenar") {
		t.Fatal("falta el botón Frenar")
	}
	if r := e.post(t, loc+"/frenar", url.Values{"_t": {e.token}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("frenar: %d", r.StatusCode)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := e.client.Get(e.srv.URL + loc + "/estado")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(b), "Frenaste la búsqueda") {
			if !strings.Contains(string(b), "Ver resultados") || !strings.Contains(string(b), "30 avisos de 120") {
				t.Errorf("frenada: %s", b)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no mostró que se frenó")
}

func TestSearchFailureShown(t *testing.T) {
	e := newEnv(t)
	e.searcher.err = errors.New("challenge anti-bot")
	close(e.searcher.release)
	loc := e.post(t, "/buscar", url.Values{"_t": {e.token}, "ubicacion": {"palermo"}}).Header.Get("Location")
	deadline := time.Now().Add(2 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		_, body = e.get(t, loc+"/estado")
		if strings.Contains(body, "falló") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no mostró el error: %s", body)
}

func TestSearchNeedsLocation(t *testing.T) {
	e := newEnv(t)
	if loc := e.post(t, "/buscar", url.Values{"_t": {e.token}}).Header.Get("Location"); loc != "/?error=ubicacion" {
		t.Errorf("sin ubicación: %s", loc)
	}
}

func TestSecurity(t *testing.T) {
	e := newEnv(t)
	// POST sin token.
	if r := e.post(t, "/buscar", url.Values{"ubicacion": {"palermo"}}); r.StatusCode != http.StatusForbidden {
		t.Errorf("sin token: %d", r.StatusCode)
	}
	// Host ajeno (DNS rebinding).
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/", nil)
	req.Host = "evil.example:80"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("host ajeno: %d", resp.StatusCode)
	}
	// POST de otro sitio aunque traiga el token.
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/buscar", strings.NewReader("ubicacion=palermo&_t="+e.token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site: %d", resp.StatusCode)
	}
	for _, h := range []string{"localhost:1", "127.0.0.1:8080", "[::1]:9"} {
		if !localHost(h) {
			t.Errorf("%s debería ser local", h)
		}
	}
}

func TestShareCheckbox(t *testing.T) {
	e := newEnv(t)
	_, body := e.get(t, "/")
	if !strings.Contains(body, `name="aportar" checked>`) || !strings.Contains(body, "https://portero.example.org") {
		t.Fatal("el checkbox de aportar tiene que venir marcado y mostrar el servidor")
	}
	close(e.searcher.release)
	for _, c := range []struct {
		form url.Values
		want bool
	}{
		{url.Values{"aportar": {"on"}}, true},
		{url.Values{}, false}, // desmarcado: el navegador no lo manda
	} {
		c.form.Set("_t", e.token)
		c.form.Set("ubicacion", "palermo")
		loc := e.post(t, "/buscar", c.form).Header.Get("Location")
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, b := e.get(t, loc+"/estado"); strings.Contains(b, "Listo") {
				break
			}
		}
		e.searcher.mu.Lock()
		got := e.searcher.got.Share
		e.searcher.mu.Unlock()
		if got != c.want {
			t.Errorf("aportar=%v: Share=%v", c.form.Get("aportar"), got)
		}
	}
}

func TestSearchBlockedByAntiBot(t *testing.T) {
	e := newEnv(t)
	e.searcher.err = fmt.Errorf("crawl abortado: %w", &ports.ChallengeError{URL: "u", StatusCode: 403, Provider: "cloudflare"})
	close(e.searcher.release)
	loc := e.post(t, "/buscar", url.Values{"_t": {e.token}, "ubicacion": {"palermo"}}).Header.Get("Location")
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, b := e.get(t, loc+"/estado"); strings.Contains(b, "El portal frenó la búsqueda") {
			if !strings.Contains(b, "Ver resultados") {
				t.Error("tiene que dejar ver lo guardado")
			}
			return
		}
	}
	t.Fatal("no mostró el bloqueo")
}

// --- SSE --------------------------------------------------------------------

type sseEvent struct{ id, kind, data string }

type sseStream struct {
	sc   *bufio.Scanner
	body io.Closer
}

func openEvents(t *testing.T, u, lastID string) *sseStream {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type: %s", ct)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return &sseStream{sc: bufio.NewScanner(resp.Body), body: resp.Body}
}

// until lee eventos hasta uno del tipo kind (incluido).
func (s *sseStream) until(t *testing.T, kind string) []sseEvent {
	t.Helper()
	var out []sseEvent
	var cur sseEvent
	timer := time.AfterFunc(5*time.Second, func() { s.body.Close() })
	defer timer.Stop()
	for s.sc.Scan() {
		line := s.sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			cur.id = line[4:]
		case strings.HasPrefix(line, "event: "):
			cur.kind = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.data = line[6:]
		case line == "" && cur.kind != "":
			out = append(out, cur)
			if cur.kind == kind {
				return out
			}
			cur = sseEvent{}
		}
	}
	t.Fatalf("el stream terminó sin %q: %+v", kind, out)
	return nil
}

func kinds(evs []sseEvent) string {
	k := make([]string, len(evs))
	for i, e := range evs {
		k[i] = e.kind
	}
	return strings.Join(k, " ")
}

func TestReadDetails(t *testing.T) {
	e := newEnv(t)
	const key = "departamentos-alquiler-palermo"
	_, home := e.get(t, "/")
	for _, want := range []string{
		`<td class="num">58</td>`, `<td class="num">41</td>`,
		`17 <button class="btn btn-sm" type="submit" name="k" value="` + key + `"`,
		"Aportar las fichas a la web compartida", "hasta 200 fichas",
	} {
		if !strings.Contains(home, want) {
			t.Errorf("inicio: falta %q", want)
		}
	}
	// Sin token no arranca; sin búsqueda vuelve al inicio.
	if r := e.post(t, "/fichas", url.Values{"k": {key}}); r.StatusCode != http.StatusForbidden {
		t.Errorf("sin token: %d", r.StatusCode)
	}
	if r := e.post(t, "/fichas", url.Values{"_t": {e.token}}); r.Header.Get("Location") != "/" {
		t.Errorf("sin búsqueda: %s", r.Header.Get("Location"))
	}
	resp := e.post(t, "/fichas", url.Values{"_t": {e.token}, "k": {key}, "aportar": {"on"}})
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !regexp.MustCompile(`^/buscar/\d+$`).MatchString(loc) {
		t.Fatalf("fichas: %d %s", resp.StatusCode, loc)
	}
	var body string
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, body = e.get(t, loc+"/estado"); strings.Contains(body, "Se pidieron") || time.Now().After(deadline) {
			break
		}
	}
	if !strings.Contains(body, "Se pidieron 2 de 2 fichas, aportadas a la web compartida") || !strings.Contains(body, "/resultados?k="+key) {
		t.Errorf("estado final: %s", body)
	}
	if _, page := e.get(t, loc); !strings.Contains(page, "Leyendo fichas") || !strings.Contains(page, key+" · se aporta") {
		t.Errorf("página de la lectura: %s", page)
	}
	e.searcher.mu.Lock()
	defer e.searcher.mu.Unlock()
	if e.searcher.detailsKey != key || e.searcher.detailsLimit != DetailBatch || !e.searcher.detailsShare {
		t.Errorf("pedido: %q %d %v", e.searcher.detailsKey, e.searcher.detailsLimit, e.searcher.detailsShare)
	}
}
