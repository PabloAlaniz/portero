// Package plainhttp implementa ports.Fetcher con net/http puro. Los sitios
// con anti-bot (p. ej. el challenge de Cloudflare) lo bloquean; sirve para
// tests con httptest, para servir fixtures locales o para fuentes sin
// anti-bot.
package plainhttp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/challenge"
	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Fetcher es el adaptador.
type Fetcher struct{ c *http.Client }

var _ ports.Fetcher = (*Fetcher)(nil)

// New crea el fetcher; c nil = cliente con timeout y cookie jar.
func New(c *http.Client) *Fetcher {
	if c == nil {
		jar, _ := cookiejar.New(nil)
		c = &http.Client{Timeout: 30 * time.Second, Jar: jar}
	}
	return &Fetcher{c: c}
}

// Options configura NewWithOptions.
type Options struct {
	Timeout time.Duration
	Proxy   string // http://, https://, socks5://
}

// NewWithOptions crea el fetcher con timeout, cookie jar y proxy opcional.
func NewWithOptions(o Options) (*Fetcher, error) {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	jar, _ := cookiejar.New(nil)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if o.Proxy != "" {
		u, err := proxy.Parse(o.Proxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &Fetcher{c: &http.Client{Timeout: o.Timeout, Jar: jar, Transport: tr}}, nil
}

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return "plain" }

// Fetch implementa ports.Fetcher.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", fetcher.ChromeUserAgent)
	req.Header.Set("Accept-Language", fetcher.DefaultAcceptLanguage)
	if r.Referer != "" {
		req.Header.Set("Referer", r.Referer)
	}
	resp, err := f.c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", r.URL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if err := challenge.Classify(r.URL, resp.StatusCode, resp.Header, body); err != nil {
		return nil, err
	}
	return &ports.FetchResponse{
		RequestedURL: r.URL, FinalURL: resp.Request.URL.String(), StatusCode: resp.StatusCode,
		Header: resp.Header, Body: body, Elapsed: time.Since(start),
	}, nil
}

// Close implementa ports.Fetcher.
func (f *Fetcher) Close() error { f.c.CloseIdleConnections(); return nil }
