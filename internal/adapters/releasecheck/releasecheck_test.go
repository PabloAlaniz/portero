package releasecheck

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"0.1.2", "0.2.1", true},
		{"0.2.1", "0.2.1", false},
		{"0.2.1", "0.1.9", false},
		{"0.9.0", "0.10.0", true}, // numérico, no alfabético
		{"v1.0.0", "1.0.1", true},
		{"dev", "0.2.1", false},
		{"0.2.1", "", false},
		{"0.2.1", "nightly", false},
	}
	for _, c := range cases {
		if got := Newer(c.current, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, quiero %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestLatestAsksOncePerTTL(t *testing.T) {
	var hits atomic.Int32
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"tag_name":"v0.3.0"}`)
	}))
	defer srv.Close()
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	c := Checker{URL: srv.URL, CachePath: filepath.Join(t.TempDir(), "sub", "release-check.json"), Now: func() time.Time { return now }}

	for range 3 {
		if got := c.Latest(context.Background()); got != "0.3.0" {
			t.Fatalf("última = %q, quiero 0.3.0", got)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("pedidos dentro del día = %d, quiero 1", hits.Load())
	}

	// Al día siguiente pregunta de nuevo; si falla conserva lo último que
	// supo y no reintenta hasta el otro día.
	now = now.Add(25 * time.Hour)
	status = http.StatusServiceUnavailable
	for range 2 {
		if got := c.Latest(context.Background()); got != "0.3.0" {
			t.Fatalf("con el servicio caído = %q, quiero 0.3.0", got)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("pedidos = %d, quiero 2", hits.Load())
	}
}

func TestLatestWithoutNetworkIsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // nadie escucha
	c := Checker{URL: srv.URL, Timeout: time.Second}
	if got := c.Latest(context.Background()); got != "" {
		t.Fatalf("sin red = %q, quiero vacío", got)
	}
}
