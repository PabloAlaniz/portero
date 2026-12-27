package contract

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/impersonate"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/plainhttp"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/rotating"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/tlsclient"
	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil/proxytest"
)

type factory struct {
	name string
	new  func(proxy string) (ports.Fetcher, error)
}

var httpFactories = []factory{
	{"http", func(p string) (ports.Fetcher, error) {
		return impersonate.New(impersonate.Options{Timeout: 5 * time.Second, Proxy: p})
	}},
	{"tls-client", func(p string) (ports.Fetcher, error) {
		return tlsclient.New(tlsclient.Options{Timeout: 5 * time.Second, Proxy: p})
	}},
	{"plain", func(p string) (ports.Fetcher, error) {
		return plainhttp.NewWithOptions(plainhttp.Options{Timeout: 5 * time.Second, Proxy: p})
	}},
}

func origin(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>desde el origen</html>"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchersThroughLocalProxies(t *testing.T) {
	srv := origin(t)
	proxies := map[string]func(t testing.TB) *proxytest.Proxy{
		"http":        func(t testing.TB) *proxytest.Proxy { return proxytest.HTTP(t, "", "") },
		"http-auth":   func(t testing.TB) *proxytest.Proxy { return proxytest.HTTP(t, "user", "s3cret") },
		"socks5":      func(t testing.TB) *proxytest.Proxy { return proxytest.SOCKS5(t, "", "") },
		"socks5-auth": func(t testing.TB) *proxytest.Proxy { return proxytest.SOCKS5(t, "user", "s3cret") },
	}
	for _, fac := range httpFactories {
		for kind, mk := range proxies {
			t.Run(fac.name+"/"+kind, func(t *testing.T) {
				p := mk(t)
				f, err := fac.new(p.URL)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL + "/x.html"})
				if err != nil || !strings.Contains(string(r.Body), "desde el origen") {
					t.Fatalf("%v %+v", err, r)
				}
				if p.Requests.Load() == 0 {
					t.Error("el pedido no pasó por el proxy")
				}
			})
		}
	}
}

func TestBadProxyCredentialsFail(t *testing.T) {
	srv := origin(t)
	p := proxytest.HTTP(t, "user", "s3cret")
	bad := strings.Replace(p.URL, "s3cret", "mal", 1)
	for _, fac := range httpFactories {
		f, err := fac.new(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL}); err == nil {
			t.Errorf("%s: credenciales malas deberían fallar", fac.name)
		}
		f.Close()
	}
}

func TestInvalidProxyRejected(t *testing.T) {
	for _, fac := range httpFactories {
		if _, err := fac.new("ftp://nope:21"); err == nil {
			t.Errorf("%s: proxy inválido aceptado", fac.name)
		}
	}
}

func TestRotationAcrossRealProxies(t *testing.T) {
	srv := origin(t)
	blocked := proxytest.HTTP(t, "", "")
	blocked.Block.Store(true) // responde 429 a todo
	good := proxytest.SOCKS5(t, "", "")
	for _, fac := range httpFactories {
		t.Run(fac.name, func(t *testing.T) {
			pool, _ := proxy.NewPool([]string{blocked.URL, good.URL}, time.Minute)
			f := rotating.New(fac.name, pool, fac.new, rotating.Options{})
			defer f.Close()
			if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL}); err == nil {
				t.Fatal("el primer proxy está bloqueado")
			}
			before := good.Requests.Load()
			r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: srv.URL})
			if err != nil || !strings.Contains(string(r.Body), "origen") || good.Requests.Load() <= before {
				t.Fatalf("después de rotar: %v", err)
			}
		})
	}
}
