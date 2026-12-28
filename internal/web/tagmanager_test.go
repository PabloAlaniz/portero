package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContentSecurityPolicyAnalytics(t *testing.T) {
	off := contentSecurityPolicy(nil, false)
	if strings.Contains(off, "google") || !strings.Contains(off, "script-src 'self';") {
		t.Errorf("sin Tag Manager la CSP no debe abrir hosts de terceros: %s", off)
	}
	on := contentSecurityPolicy(nil, true)
	for _, want := range []string{
		"script-src 'self' https://*.googletagmanager.com;",
		"connect-src 'self' https://*.google-analytics.com https://*.analytics.google.com https://*.googletagmanager.com;",
		"img-src 'self' data: https://*.google-analytics.com https://*.googletagmanager.com;",
	} {
		if !strings.Contains(on, want) {
			t.Errorf("falta %q en %s", want, on)
		}
	}
	if strings.Contains(on, "unsafe") {
		t.Errorf("la CSP con Tag Manager no debe permitir inline ni eval: %s", on)
	}
}

func TestTagManagerID(t *testing.T) {
	for _, bad := range []string{"G-0ABC", "GTM-", "gtm-abc123", `GTM-ABC"><script>`, "GTM-ABC 123"} {
		if _, err := New(Deps{TagManagerID: bad}); err == nil {
			t.Errorf("New aceptó el contenedor %q", bad)
		}
	}
	for id, want := range map[string]bool{"": false, "GTM-ABC1234": true} {
		s, err := New(Deps{TagManagerID: id})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.renderError(rec, httptest.NewRequest(http.MethodGet, "/x", nil), http.StatusNotFound, "No existe.")
		body := rec.Body.String()
		if !strings.Contains(body, "app.js") {
			t.Fatalf("la página no usa el layout: %s", body)
		}
		got := strings.Contains(body, `/static/tagmanager.js`) && strings.Contains(body, `data-container="GTM-ABC1234"`)
		if got != want {
			t.Errorf("contenedor %q: script de Tag Manager presente=%v, quería %v", id, got, want)
		}
		if strings.Contains(body, "googletagmanager.com") {
			t.Errorf("el HTML no debe llevar scripts de terceros directos")
		}
	}
}
