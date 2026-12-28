// Package challenge detecta respuestas de anti-bot (Cloudflare) y clasifica
// respuestas HTTP según el contrato de errores de ports.Fetcher. Lo comparten
// todos los adaptadores de transporte.
package challenge

import (
	"bytes"
	"net/http"

	"github.com/pabloalaniz/portero/internal/ports"
)

// strong son marcadores propios de la página de challenge.
var strong = [][]byte{
	[]byte("<title>Just a moment...</title>"),
	[]byte("cf-browser-verification"),
	[]byte("Attention Required! | Cloudflare"),
	[]byte("window._cf_chl_opt"),
}

// weak aparecen también en páginas normales (Cloudflare inyecta el script de
// challenge-platform en respuestas 200), así que solo cuentan con 403/429/503.
var weak = [][]byte{
	[]byte("/cdn-cgi/challenge-platform/"),
	[]byte("challenges.cloudflare.com/turnstile"),
}

// Detect devuelve un motivo si la respuesta parece un challenge anti-bot.
func Detect(status int, header http.Header, body []byte) (string, bool) {
	if header != nil && header.Get("cf-mitigated") == "challenge" {
		return "header cf-mitigated: challenge", true
	}
	head := body
	if len(head) > 64<<10 {
		head = head[:64<<10]
	}
	blocked := status == http.StatusForbidden || status == http.StatusServiceUnavailable || status == http.StatusTooManyRequests
	if blocked || status == http.StatusOK {
		for _, m := range strong {
			if bytes.Contains(head, m) {
				return "marcador en el HTML: " + string(m), true
			}
		}
	}
	if blocked {
		for _, m := range weak {
			if bytes.Contains(body, m) {
				return "marcador en el HTML: " + string(m), true
			}
		}
	}
	return "", false
}

// Classify devuelve nil para respuestas válidas, *ports.ChallengeError para
// challenges y *ports.StatusError para otros códigos no exitosos.
func Classify(rawURL string, status int, header http.Header, body []byte) error {
	if reason, ok := Detect(status, header, body); ok {
		return &ports.ChallengeError{URL: rawURL, StatusCode: status, Provider: "cloudflare", Reason: reason}
	}
	if status < 200 || status > 299 {
		return &ports.StatusError{URL: rawURL, StatusCode: status}
	}
	return nil
}
