package challenge

import (
	"errors"
	"net/http"
	"testing"

	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil"
)

func TestClassifyChallengeFixture(t *testing.T) {
	body := testutil.Fixture(t, testutil.Challenge)
	h := http.Header{}
	h.Set("Cf-Mitigated", "challenge")
	err := Classify("https://www.portal.test/x.html", 403, h, body)
	if !ports.IsChallenge(err) {
		t.Fatalf("esperaba ChallengeError, got %v", err)
	}
	// sin header también lo detecta por el contenido
	if !ports.IsChallenge(Classify("u", 403, http.Header{}, body)) {
		t.Error("detección por cuerpo")
	}
}

func TestClassifyNormalPages(t *testing.T) {
	body := testutil.Fixture(t, testutil.ListingP1)
	if err := Classify("u", 200, http.Header{}, body); err != nil {
		t.Errorf("listado real marcado como error: %v", err)
	}
	err := Classify("u", 503, http.Header{}, []byte("<html>mantenimiento</html>"))
	var se *ports.StatusError
	if !asStatus(err, &se) || !se.Retryable() {
		t.Errorf("503 debería ser StatusError reintentable: %v", err)
	}
	if err := Classify("u", 404, http.Header{}, nil); ports.IsChallenge(err) || err == nil {
		t.Errorf("404: %v", err)
	}
}

func asStatus(err error, target **ports.StatusError) bool {
	se := &ports.StatusError{}
	ok := errors.As(err, &se)
	if ok {
		*target = se
	}
	return ok
}

func TestNormalPageWithInjectedScriptIsNotChallenge(t *testing.T) {
	body := []byte(`<html><head><script src="/cdn-cgi/challenge-platform/scripts/jsd/main.js"></script></head><body>avisos</body></html>`)
	if _, ok := Detect(200, http.Header{}, body); ok {
		t.Error("una página 200 con el script inyectado no es un challenge")
	}
	if _, ok := Detect(403, http.Header{}, body); !ok {
		t.Error("con 403 sí lo es")
	}
}

// AWS WAF contesta su challenge con un 202, que sin mirar el header pasaría
// por una página válida y vacía.
func TestClassifyAWSWAF(t *testing.T) {
	for action, status := range map[string]int{"challenge": http.StatusAccepted, "captcha": http.StatusMethodNotAllowed} {
		h := http.Header{}
		h.Set("x-amzn-waf-action", action)
		var ce *ports.ChallengeError
		if err := Classify("u", status, h, nil); !errors.As(err, &ce) || ce.Provider != "aws-waf" || ce.StatusCode != status {
			t.Errorf("%s: %v", action, err)
		}
	}
	if err := Classify("u", http.StatusAccepted, nil, nil); err != nil {
		t.Errorf("un 202 sin el header no es un challenge: %v", err)
	}
}
