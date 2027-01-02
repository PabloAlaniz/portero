package ports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// FetchRequest es un pedido de una página.
type FetchRequest struct {
	URL     string
	Referer string
}

// FetchResponse es la respuesta cruda de una página.
type FetchResponse struct {
	RequestedURL string
	FinalURL     string // después de redirecciones
	StatusCode   int
	Header       map[string][]string
	Body         []byte
	Elapsed      time.Duration
}

// Fetcher es el puerto de transporte: sabe traer el HTML de una URL.
// Implementaciones: HTTP con huella TLS de Chrome, navegador headless,
// net/http plano, fixtures en disco, etc.
//
// Contrato de errores:
//   - *ChallengeError si un anti-bot (Cloudflare, AWS WAF) bloqueó el pedido.
//   - *StatusError para respuestas no-2xx que no son un challenge.
//   - errores de red/contexto tal cual.
type Fetcher interface {
	Name() string
	Fetch(ctx context.Context, req FetchRequest) (*FetchResponse, error)
	Close() error
}

// ChallengeError indica que el pedido fue frenado por un anti-bot.
type ChallengeError struct {
	URL        string
	StatusCode int
	Provider   string // "cloudflare", "aws-waf"…
	Reason     string
}

func (e *ChallengeError) Error() string {
	return fmt.Sprintf("challenge anti-bot (%s, HTTP %d) en %s: %s", e.Provider, e.StatusCode, e.URL, e.Reason)
}

// IsChallenge informa si err (o alguno envuelto) es un *ChallengeError.
func IsChallenge(err error) bool {
	var ce *ChallengeError
	return errors.As(err, &ce)
}

// StatusError es una respuesta HTTP no exitosa.
type StatusError struct {
	URL        string
	StatusCode int
}

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d en %s", e.StatusCode, e.URL) }

// Retryable indica si vale la pena reintentar (429 y 5xx).
func (e *StatusError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}
