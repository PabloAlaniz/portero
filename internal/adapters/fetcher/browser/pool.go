package browser

import (
	"context"
	"errors"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func (f *Fetcher) newTab() (*tab, error) {
	ctx, cancel := chromedp.NewContext(f.browserCtx)
	// Captura __PRELOADED_STATE__ apenas la página lo asigna: una SPA lo borra
	// al hidratar, y los parsers lo necesitan (ver stateHook).
	if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument,
		page.AddScriptToEvaluateOnNewDocumentParams{Source: stateHook}); err != nil {
		cancel()
		return nil, err
	}
	if f.proxyUser != nil {
		if err := f.enableProxyAuth(ctx); err != nil {
			cancel()
			return nil, err
		}
	}
	return &tab{ctx: ctx, cancel: cancel}, nil
}

func (f *Fetcher) acquire(ctx context.Context) (*tab, error) {
	if f.alive.Load() == 0 {
		return nil, errors.New("el navegador no tiene pestañas utilizables")
	}
	select {
	case <-f.closed:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case t := <-f.pool:
		return t, nil
	}
}

// release devuelve la pestaña al pool; si quedó rota, la reemplaza.
func (f *Fetcher) release(t *tab, broken bool) {
	select {
	case <-f.closed:
		t.cancel()
		return
	default:
	}
	if broken {
		t.cancel()
		nt, err := f.newTab()
		if err != nil {
			f.alive.Add(-1)
			return
		}
		t = nt
	}
	f.pool <- t
}
