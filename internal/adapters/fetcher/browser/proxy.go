package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
)

// splitProxy separa las credenciales (Chrome no las acepta en --proxy-server).
func splitProxy(raw string) (server string, user *url.Userinfo, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", nil, fmt.Errorf("proxy inválido %q", raw)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h", "socks4":
	default:
		return "", nil, fmt.Errorf("esquema de proxy %q no soportado", u.Scheme)
	}
	if u.User != nil && strings.HasPrefix(u.Scheme, "socks") {
		return "", nil, errors.New("SOCKS con usuario/clave no está soportado por Chrome; usá un proxy http o uno SOCKS sin auth")
	}
	scheme := u.Scheme
	if scheme == "socks5h" {
		scheme = "socks5"
	}
	return scheme + "://" + u.Host, u.User, nil
}

// enableProxyAuth responde los pedidos de autenticación del proxy con las
// credenciales de la URL (dominio Fetch de CDP).
func (f *Fetcher) enableProxyAuth(ctx context.Context) error {
	paused := chromedp.Events(ctx, fetch.RequestPaused)
	auth := chromedp.Events(ctx, fetch.AuthRequired)
	if _, err := chromedp.Call(ctx, fetch.Enable, fetch.EnableParams{HandleAuthRequests: ptr(true)}); err != nil {
		return err
	}
	user := f.proxyUser.Username()
	pass, _ := f.proxyUser.Password()
	go func() {
		for ev, err := range paused {
			if err != nil {
				return
			}
			_, _ = chromedp.Call(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
		}
	}()
	go func() {
		for ev, err := range auth {
			if err != nil {
				return
			}
			resp := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseDefault}
			if ev.AuthChallenge != nil && ev.AuthChallenge.Source == fetch.AuthChallengeSourceProxy {
				resp = &fetch.AuthChallengeResponse{
					Response: fetch.AuthChallengeResponseResponseProvideCredentials,
					Username: user, Password: pass,
				}
			}
			_, _ = chromedp.Call(ctx, fetch.ContinueWithAuth, fetch.ContinueWithAuthParams{RequestID: ev.RequestID, AuthChallengeResponse: resp})
		}
	}()
	return nil
}
