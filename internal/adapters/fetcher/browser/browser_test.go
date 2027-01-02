package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil/proxytest"
)

// Tests de integración: requieren Chrome/Chromium. Se activan con
// PORTERO_BROWSER_TEST=1 (y opcionalmente PORTERO_BROWSER_PATH).
func needBrowser(t *testing.T) {
	t.Helper()
	if os.Getenv("PORTERO_BROWSER_TEST") == "" {
		t.Skip("definí PORTERO_BROWSER_TEST=1 para correr los tests con Chrome")
	}
}

func site(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "si")
		w.Write([]byte(`<html><head><title>ok</title></head><body><div id="x">hola</div></body></html>`))
	})
	mux.HandleFunc("/slow.html", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(700 * time.Millisecond):
		case <-r.Context().Done():
		}
		w.Write([]byte(`<html><body>lento</body></html>`))
	})
	mux.HandleFunc("/missing.html", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`<html><body>no está</body></html>`))
	})
	mux.HandleFunc("/busy.html", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`<html><body>despacio</body></html>`))
	})
	mux.HandleFunc("/challenge.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<html><head><title>Just a moment...</title></head><body></body></html>`))
	})
	// challenge que se resuelve solo: a los 800 ms el JS navega al contenido
	mux.HandleFunc("/solvable.html", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<html><head><title>Just a moment...</title></head><body>
		<script>setTimeout(() => location.replace("/ok.html"), 800)</script></body></html>`))
	})
	// imita a AWS WAF: un 202 cuyo JS deja una cookie y recarga la página
	mux.HandleFunc("/waf.html", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("waf-test"); err == nil {
			// la página buena llega de a partes: no se la puede leer a medias
			w.Write([]byte("<html><body>" + strings.Repeat("<p>relleno</p>", 500)))
			w.(http.Flusher).Flush()
			time.Sleep(1200 * time.Millisecond)
			w.Write([]byte(`<div>avisos</div></body></html>`))
			return
		}
		w.Header().Set("X-Amzn-Waf-Action", "challenge")
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`<html><body><script>setTimeout(() => { document.cookie = "waf-test=1"; location.reload() }, 800)</script></body></html>`))
	})
	// imita a Zonaprop: el estado viene en un <script> que la app borra al hidratar
	mux.HandleFunc("/spa.html", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><script id="preloadedData">window.__PRELOADED_STATE__ = {"listStore":{"paging":{"total":7}}};</script>
		<script>document.getElementById("preloadedData").remove(); delete window.__PRELOADED_STATE__;</script></body></html>`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newFetcher(t *testing.T, o Options) *Fetcher {
	t.Helper()
	o.ExecPath = os.Getenv("PORTERO_BROWSER_PATH")
	o.Headless = true
	if o.ChallengeWait == 0 {
		o.ChallengeWait = 3 * time.Second
	}
	f, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestBrowserStatusAndChallenges(t *testing.T) {
	needBrowser(t)
	srv := site(t)
	f := newFetcher(t, Options{})
	ctx := context.Background()

	r, err := f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/ok.html"})
	if err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `<div id="x">hola</div>`) {
		t.Fatalf("ok: %v %+v", err, r)
	}
	if http.Header(r.Header).Get("X-Test") != "si" {
		t.Errorf("headers reales: %v", r.Header)
	}
	var se *ports.StatusError
	if _, err := f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/missing.html"}); !errors.As(err, &se) || se.StatusCode != http.StatusNotFound || se.Retryable() {
		t.Errorf("404: %v", err)
	}
	if _, err := f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/busy.html"}); !errors.As(err, &se) || se.StatusCode != http.StatusTooManyRequests || !se.Retryable() {
		t.Errorf("429: %v", err)
	}
	start := time.Now()
	_, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/challenge.html"})
	var ce *ports.ChallengeError
	if !errors.As(err, &ce) || ce.StatusCode != http.StatusForbidden {
		t.Errorf("challenge: %v", err)
	}
	if time.Since(start) < 3*time.Second {
		t.Error("debería esperar ChallengeWait antes de rendirse")
	}
	r, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/solvable.html"})
	if err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "hola") || !strings.HasSuffix(r.FinalURL, "/ok.html") {
		t.Errorf("challenge resoluble: %v %+v", err, r)
	}
	r, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/waf.html"})
	if err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "avisos") {
		t.Errorf("challenge de AWS WAF: %v %+v", err, r)
	}
	r, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/spa.html"})
	if err != nil || !strings.Contains(string(r.Body), `window.__PRELOADED_STATE__ = {"listStore":{"paging":{"total":7}}}`) {
		t.Errorf("estado reinyectado: %v", err)
	}
}

func TestBrowserTabPoolConcurrency(t *testing.T) {
	needBrowser(t)
	srv := site(t)
	f := newFetcher(t, Options{Tabs: 3})
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// URLs distintas: Chrome serializa pedidos idénticos (cache lock)
			_, err := f.Fetch(context.Background(), ports.FetchRequest{URL: fmt.Sprintf("%s/slow.html?i=%d", srv.URL, i)})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// 6 pedidos de 700 ms en 3 pestañas ≈ 1,4 s; en serie serían ≥ 4,2 s
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Errorf("el pool no paraleliza: %v", d)
	}
}

func TestBrowserCancellationAndClose(t *testing.T) {
	needBrowser(t)
	srv := site(t)
	f := newFetcher(t, Options{Timeout: 10 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/slow.html"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelación: %v", err)
	}
	// la pestaña sigue sirviendo
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL + "/ok.html"}); err != nil {
		t.Errorf("después de cancelar: %v", err)
	}
	f.Close()
	f.Close() // idempotente
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL + "/ok.html"}); !errors.Is(err, ErrClosed) {
		t.Errorf("después de Close: %v", err)
	}
}

func TestSplitProxy(t *testing.T) {
	cases := []struct {
		in, server string
		user       bool
		bad        bool
	}{
		{"http://u:p@127.0.0.1:8080", "http://127.0.0.1:8080", true, false},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080", false, false},
		{"socks5h://127.0.0.1:1080", "socks5://127.0.0.1:1080", false, false},
		{"socks5://u:p@127.0.0.1:1080", "", false, true},
		{"ftp://x:1", "", false, true},
		{"nada", "", false, true},
	}
	for _, c := range cases {
		s, u, err := splitProxy(c.in)
		if (err != nil) != c.bad || s != c.server || (u != nil) != c.user {
			t.Errorf("%s => %q %v %v", c.in, s, u, err)
		}
	}
}

func TestBrowserThroughLocalProxies(t *testing.T) {
	needBrowser(t)
	srv := site(t)
	cases := map[string]*proxytest.Proxy{
		"http":      proxytest.HTTP(t, "", ""),
		"http-auth": proxytest.HTTP(t, "user", "s3cret"),
		"socks5":    proxytest.SOCKS5(t, "", ""),
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFetcher(t, Options{Proxy: p.URL, ProxyBypass: "<-loopback>"})
			r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL + "/ok.html"})
			if err != nil || !strings.Contains(string(r.Body), "hola") || r.StatusCode != http.StatusOK {
				t.Fatalf("%v %+v", err, r)
			}
			if p.Requests.Load() == 0 {
				t.Error("Chrome no pasó por el proxy")
			}
		})
	}
	t.Run("blocked-proxy-429", func(t *testing.T) {
		p := proxytest.HTTP(t, "", "")
		p.Block.Store(true)
		f := newFetcher(t, Options{Proxy: p.URL, ProxyBypass: "<-loopback>"})
		_, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL + "/ok.html"})
		var se *ports.StatusError
		if !errors.As(err, &se) || se.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("esperaba 429 del proxy, got %v", err)
		}
	})
}
