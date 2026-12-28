// Package tlsclient implementa ports.Fetcher con bogdanfinn/tls-client, una
// alternativa a imroc/req con perfiles de navegador muy actualizados. Útil si
// el perfil de req deja de pasar.
package tlsclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/challenge"
	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Options configura el fetcher.
type Options struct {
	Timeout time.Duration
	Proxy   string
	// Profile: "chrome" (default) | "firefox".
	Profile string
}

type profile struct {
	client  profiles.ClientProfile
	headers fhttp.Header
}

func chromeHeaders(major string) fhttp.Header {
	return fhttp.Header{
		"sec-ch-ua":                 {`"Chromium";v="` + major + `", "Google Chrome";v="` + major + `", "Not.A/Brand";v="99"`},
		"sec-ch-ua-mobile":          {"?0"},
		"sec-ch-ua-platform":        {`"Windows"`},
		"upgrade-insecure-requests": {"1"},
		"user-agent":                {"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + major + ".0.0.0 Safari/537.36"},
		"accept":                    {"text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"},
		"sec-fetch-site":            {"none"},
		"sec-fetch-mode":            {"navigate"},
		"sec-fetch-user":            {"?1"},
		"sec-fetch-dest":            {"document"},
		"accept-encoding":           {"gzip, deflate, br, zstd"},
		"accept-language":           {fetcher.DefaultAcceptLanguage},
		fhttp.HeaderOrderKey: {
			"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "upgrade-insecure-requests",
			"user-agent", "accept", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest",
			"referer", "accept-encoding", "accept-language", "cookie",
		},
	}
}

func pickProfile(name string) profile {
	switch name {
	case "firefox":
		return profile{client: profiles.Firefox_148, headers: fhttp.Header{
			"user-agent":                {"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:148.0) Gecko/20100101 Firefox/148.0"},
			"accept":                    {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
			"accept-language":           {"es-AR,es;q=0.8,en-US;q=0.5,en;q=0.3"},
			"accept-encoding":           {"gzip, deflate, br, zstd"},
			"upgrade-insecure-requests": {"1"},
			"sec-fetch-dest":            {"document"},
			"sec-fetch-mode":            {"navigate"},
			"sec-fetch-site":            {"none"},
			"sec-fetch-user":            {"?1"},
			fhttp.HeaderOrderKey: {
				"user-agent", "accept", "accept-language", "accept-encoding", "referer", "cookie",
				"upgrade-insecure-requests", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "sec-fetch-user",
			},
		}}
	default:
		return profile{client: profiles.Chrome_146, headers: chromeHeaders("146")}
	}
}

// Fetcher es el adaptador.
type Fetcher struct {
	c tls_client.HttpClient
	p profile
}

var _ ports.Fetcher = (*Fetcher)(nil)

// New crea el cliente con perfil Chrome y cookie jar.
func New(o Options) (*Fetcher, error) {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	p := pickProfile(o.Profile)
	opts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(int(o.Timeout.Seconds())),
		tls_client.WithClientProfile(p.client),
		tls_client.WithCookieJar(tls_client.NewCookieJar()),
	}
	if o.Proxy != "" {
		if _, err := proxy.Parse(o.Proxy); err != nil {
			return nil, err
		}
		opts = append(opts, tls_client.WithProxyUrl(o.Proxy))
	}
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return nil, err
	}
	return &Fetcher{c: c, p: p}, nil
}

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return "tls-client" }

// Fetch implementa ports.Fetcher.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	start := time.Now()
	req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = f.p.headers.Clone()
	if r.Referer != "" {
		req.Header.Set("referer", r.Referer)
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
	hdr := http.Header(resp.Header)
	if err := challenge.Classify(r.URL, resp.StatusCode, hdr, body); err != nil {
		return nil, err
	}
	final := r.URL
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	return &ports.FetchResponse{
		RequestedURL: r.URL, FinalURL: final, StatusCode: resp.StatusCode,
		Header: hdr, Body: body, Elapsed: time.Since(start),
	}, nil
}

// Close implementa ports.Fetcher.
func (f *Fetcher) Close() error { f.c.CloseIdleConnections(); return nil }
