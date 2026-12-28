package selfprobe_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/selfprobe"
)

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rota":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/redirige":
			http.Redirect(w, r, "https://otro.test/", http.StatusFound)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	p, err := selfprobe.New(strings.TrimPrefix(srv.URL, "http://"), 0)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"/": 200, "/rota": 500, "/redirige": 302} {
		if got, err := p.Probe(context.Background(), path); err != nil || got != want {
			t.Errorf("%s: %d, %v (esperaba %d)", path, got, err, want)
		}
	}
	srv.Close()
	if _, err := p.Probe(context.Background(), "/"); err == nil {
		t.Error("servidor apagado: esperaba error")
	}
}

func TestNewAddr(t *testing.T) {
	for _, addr := range []string{":8080", "0.0.0.0:8080", "[::]:8080", "127.0.0.1:8080"} {
		if _, err := selfprobe.New(addr, 0); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	if _, err := selfprobe.New("sin-puerto", 0); err == nil {
		t.Error("dirección sin puerto: esperaba error")
	}
}
