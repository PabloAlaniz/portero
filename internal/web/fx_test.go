package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestExploreShowsExchangeRate(t *testing.T) {
	e := newEnv(t)
	const note = "dólar oficial a ARS 1.630,50 (BCRA, 29/12/2026)"
	get := func(path string) string {
		t.Helper()
		st, body, _ := e.client().do(http.MethodGet, path, nil, nil)
		if st != http.StatusOK {
			t.Fatalf("%s: %d", path, st)
		}
		return body
	}
	if strings.Contains(get("/explore?orden=precio"), "dólar oficial") {
		t.Error("sin cotización no se informa ninguna")
	}
	if err := e.db.SaveExchangeRate(context.Background(), domain.ExchangeRate{
		ARSPerUSD: 1630.5, Day: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), Source: "BCRA", FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{"/explore?orden=precio": true, "/explore?orden=-m2": true, "/explore?pmax=200000": true, "/explore": false} {
		if got := strings.Contains(get(path), note); got != want {
			t.Errorf("%s: nota=%v, want %v", path, got, want)
		}
	}
}
