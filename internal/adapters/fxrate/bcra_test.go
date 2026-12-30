package fxrate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOfficialRate(t *testing.T) {
	const ok = `{"status":200,"results":{"fecha":"2026-12-29","detalle":[
		{"codigoMoneda":"ARS","tipoCotizacion":0},{"codigoMoneda":"USD","tipoPase":1,"tipoCotizacion":1630.5}]}}`
	cases := []struct {
		name, body string
		status     int
		want       float64
	}{
		{"cotización", ok, http.StatusOK, 1630.5},
		{"error del servidor", ok, http.StatusInternalServerError, 0},
		{"sin dólar", `{"results":{"fecha":"2026-12-29","detalle":[]}}`, http.StatusOK, 0},
		{"dólar en cero", `{"results":{"fecha":"2026-12-29","detalle":[{"codigoMoneda":"USD","tipoCotizacion":0}]}}`, http.StatusOK, 0},
		{"sin fecha", `{"results":{}}`, http.StatusOK, 0},
		{"no es JSON", `<html>`, http.StatusOK, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			r, err := NewBCRA(srv.URL).OfficialRate(context.Background())
			if (err == nil) != (c.want > 0) || r.ARSPerUSD != c.want {
				t.Fatalf("%+v, %v", r, err)
			}
			if err == nil && (r.Source != "BCRA" || r.Day.Format(time.DateOnly) != "2026-12-29") {
				t.Errorf("%+v", r)
			}
		})
	}
}
