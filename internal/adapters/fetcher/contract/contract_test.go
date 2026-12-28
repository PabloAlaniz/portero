// Package contract verifica que todos los fetchers HTTP cumplan el mismo
// contrato de ports.Fetcher (Liskov): body, URL final tras redirecciones,
// ChallengeError tipado y StatusError, contra un servidor local.
package contract

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/impersonate"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/plainhttp"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/tlsclient"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil"
)

func server(t *testing.T) *httptest.Server {
	challenge := testutil.Fixture(t, testutil.Challenge)
	mux := http.NewServeMux()
	mux.HandleFunc("/ok.html", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "sin UA", http.StatusBadRequest)
			return
		}
		w.Write([]byte("<html>ok " + r.Header.Get("Referer") + "</html>"))
	})
	mux.HandleFunc("/redir.html", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ok.html", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/challenge.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		w.Write(challenge)
	})
	mux.HandleFunc("/busy.html", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func fetchers(t *testing.T) []ports.Fetcher {
	imp, err := impersonate.New(impersonate.Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	tc, err := tlsclient.New(tlsclient.Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return []ports.Fetcher{imp, tc, plainhttp.New(&http.Client{Timeout: 5 * time.Second})}
}

func TestFetcherContract(t *testing.T) {
	srv := server(t)
	ctx := context.Background()
	for _, f := range fetchers(t) {
		t.Run(f.Name(), func(t *testing.T) {
			defer f.Close()
			r, err := f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/ok.html", Referer: "ref"})
			if err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "ok ref") {
				t.Fatalf("ok: %v %+v", err, r)
			}
			r, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/redir.html"})
			if err != nil || !strings.HasSuffix(r.FinalURL, "/ok.html") {
				t.Errorf("redirect: %v final=%v", err, r)
			}
			_, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/challenge.html"})
			if !ports.IsChallenge(err) {
				t.Errorf("challenge: %v", err)
			}
			_, err = f.Fetch(ctx, ports.FetchRequest{URL: srv.URL + "/busy.html"})
			var se *ports.StatusError
			if !errors.As(err, &se) || !se.Retryable() {
				t.Errorf("429: %v", err)
			}
			cctx, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := f.Fetch(cctx, ports.FetchRequest{URL: srv.URL + "/ok.html"}); err == nil {
				t.Error("debería respetar la cancelación")
			}
		})
	}
}
