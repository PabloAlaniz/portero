// Package selfprobe pide páginas del propio servidor por HTTP local.
package selfprobe

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

var _ ports.PageProber = (*Prober)(nil)

// Prober implementa ports.PageProber contra una dirección de escucha.
type Prober struct {
	base   string
	client *http.Client
}

// New arma el prober a partir de la dirección de escucha del servidor
// (":8080", "0.0.0.0:8080", "127.0.0.1:8080"). timeout <= 0 usa 20 s.
func New(listenAddr string, timeout time.Duration) (*Prober, error) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil, fmt.Errorf("dirección %q: %w", listenAddr, err)
	}
	// Una dirección «todas las interfaces» se consulta por loopback.
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Prober{
		base: "http://" + net.JoinHostPort(host, port),
		// Sin seguir redirecciones: una página que redirige responde, y el
		// destino podría estar fuera del servidor.
		client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

// Probe implementa ports.PageProber.
func (p *Prober) Probe(ctx context.Context, path string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path, nil)
	if err != nil {
		return 0, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// Leer el cuerpo: una página que corta a mitad de camino también falla.
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<20)); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}
