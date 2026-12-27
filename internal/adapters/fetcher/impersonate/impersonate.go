// Package impersonate implementa ports.Fetcher con imroc/req/v3 imitando la
// huella TLS (uTLS), HTTP/2 y el orden de headers de Chrome. Es el fetcher por
// defecto: rápido, sin navegador, y a volumen bajo pasa el challenge de
// Cloudflare que usan algunas fuentes (verificado con Zonaprop el 2026-10-18).
package impersonate

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/imroc/req/v3"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/challenge"
	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Options configura el fetcher.
type Options struct {
	Timeout time.Duration
	Proxy   string // http://, https:// o socks5://
	// Profile: "chrome" (default), "firefox" o "safari".
	Profile string
}

// Fetcher es el adaptador.
type Fetcher struct{ c *req.Client }

var _ ports.Fetcher = (*Fetcher)(nil)

// New crea el cliente con cookie jar propio (mantiene __cf_bm entre pedidos).
func New(o Options) (*Fetcher, error) {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	c := req.C().SetTimeout(o.Timeout)
	switch o.Profile {
	case "", "chrome":
		c.ImpersonateChrome()
	case "firefox":
		c.ImpersonateFirefox()
	case "safari":
		c.ImpersonateSafari()
	default:
		return nil, fmt.Errorf("perfil de impersonación desconocido %q", o.Profile)
	}
	c.SetCommonHeader("Accept-Language", fetcher.DefaultAcceptLanguage)
	if o.Proxy != "" {
		u, err := proxy.Parse(o.Proxy)
		if err != nil {
			return nil, err
		}
		c.SetProxy(http.ProxyURL(u))
	}
	return &Fetcher{c: c}, nil
}

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return "http" }

// Fetch implementa ports.Fetcher.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	start := time.Now()
	rq := f.c.R().SetContext(ctx)
	if r.Referer != "" {
		rq.SetHeader("Referer", r.Referer)
	}
	resp, err := rq.Get(r.URL)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", r.URL, err)
	}
	body := resp.Bytes()
	final := r.URL
	if resp.Request != nil && resp.Request.RawRequest != nil && resp.Request.RawRequest.URL != nil {
		final = resp.Request.RawRequest.URL.String()
	}
	if resp.Response != nil && resp.Response.Request != nil && resp.Response.Request.URL != nil {
		final = resp.Response.Request.URL.String()
	}
	var hdr http.Header
	if resp.Response != nil {
		hdr = resp.Header
	}
	if err := challenge.Classify(r.URL, resp.StatusCode, hdr, body); err != nil {
		return nil, err
	}
	return &ports.FetchResponse{
		RequestedURL: r.URL, FinalURL: final, StatusCode: resp.StatusCode,
		Header: hdr, Body: body, Elapsed: time.Since(start),
	}, nil
}

// Close implementa ports.Fetcher.
func (f *Fetcher) Close() error { return nil }
