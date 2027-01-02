package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/challenge"
	"github.com/pabloalaniz/portero/internal/ports"
)

type docResponse struct {
	status int
	header http.Header
	url    string
}

// snapshot es el documento en un instante: el HTML, si terminó de llegar
// (readyState) y cuándo empezó (timeOrigin, distinto en cada documento).
type snapshot struct {
	HTML   string  `json:"html"`
	State  string  `json:"state"`
	Origin float64 `json:"origin"`
}

const snapshotJS = `({html: document.documentElement.outerHTML, state: document.readyState, origin: performance.timeOrigin})`

func (f *Fetcher) fetchIn(ctx context.Context, t *tab, r ports.FetchRequest) (*ports.FetchResponse, error) {
	start := time.Now()
	tctx, cancel := context.WithTimeout(t.ctx, f.o.Timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel) // propaga la cancelación del llamador
	defer stop()

	reqURL, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	// Registra la respuesta del documento principal (y las siguientes, si un
	// challenge recarga la página).
	var mu sync.Mutex
	var doc *docResponse
	lctx, lcancel := context.WithCancel(tctx)
	defer lcancel()
	events := chromedp.Events(lctx, network.ResponseReceived)
	go func() {
		for ev, err := range events {
			if err != nil {
				return
			}
			if ev.Type != network.ResourceTypeDocument || ev.Response == nil {
				continue
			}
			ru, err := url.Parse(ev.Response.URL)
			if err != nil || ru.Hostname() != reqURL.Hostname() {
				continue // iframes de terceros (turnstile, ads)
			}
			mu.Lock()
			doc = &docResponse{status: int(ev.Response.Status), header: toHeader(ev.Response.Headers), url: ev.Response.URL}
			mu.Unlock()
		}
	}()

	if err := chromedp.Do(tctx, chromedp.Navigate(r.URL)); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Chrome aborta la navegación ante un error HTTP sin cuerpo (p.ej. un
		// 429 del proxy); si llegamos a ver la respuesta, devolvemos su status.
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		d := doc
		mu.Unlock()
		if d != nil && d.status >= 400 {
			return nil, &ports.StatusError{URL: r.URL, StatusCode: d.status}
		}
		return nil, fmt.Errorf("navegando a %s: %w", r.URL, err)
	}
	var html, final string
	// El challenge se resuelve cargando otro documento: para no leer el viejo
	// con el status del nuevo, se recuerda cuál lo mostró.
	var blockedDoc *docResponse
	var blockedOrigin float64
	status := 0
	var hdr http.Header
	deadline := time.Now().Add(f.o.ChallengeWait)
	for {
		if final, err = chromedp.Run(tctx, chromedp.Location()); err != nil {
			return nil, f.wrap(ctx, r.URL, "leyendo URL", err)
		}
		snap, err := chromedp.Run(tctx, chromedp.Evaluate[snapshot](snapshotJS))
		if err != nil {
			return nil, f.wrap(ctx, r.URL, "leyendo HTML", err)
		}
		html = snap.HTML
		mu.Lock()
		cur := doc
		if doc != nil {
			status, hdr = doc.status, doc.header
		}
		mu.Unlock()
		if status == 0 {
			status = http.StatusOK // sin evento (p. ej. data: URL)
		}
		cerr := challenge.Classify(r.URL, status, hdr, []byte(html))
		if cerr == nil {
			stale := blockedOrigin != 0 && cur != blockedDoc && snap.Origin == blockedOrigin
			if !stale && snap.State != "loading" {
				break
			}
			// Falta que termine de llegar la página que siguió al challenge;
			// lo acota el Timeout del pedido.
			if err := f.poll(tctx); err != nil {
				return nil, f.wrap(ctx, r.URL, "esperando la página", err)
			}
			continue
		}
		if !ports.IsChallenge(cerr) {
			return nil, cerr // 404, 429 sin challenge, 5xx: lo decide el retry
		}
		blockedDoc, blockedOrigin = cur, snap.Origin
		if time.Now().After(deadline) {
			var ce *ports.ChallengeError
			errors.As(cerr, &ce)
			ce.Reason += " (no se resolvió en " + f.o.ChallengeWait.String() + ")"
			return nil, ce
		}
		if err := f.poll(tctx); err != nil {
			return nil, f.wrap(ctx, r.URL, "esperando challenge", err)
		}
	}
	html = withPreloadedState(tctx, html)
	return &ports.FetchResponse{
		RequestedURL: r.URL, FinalURL: final, StatusCode: status,
		Header: hdr, Body: []byte(html), Elapsed: time.Since(start),
	}, nil
}

// withPreloadedState devuelve el HTML con el estado que traía la página.
// __PRELOADED_STATE__ es la convención de Redux para el estado que el
// servidor embebe en el HTML. Al hidratar, una SPA suele quitar ese <script>
// del DOM; lo reinyectamos (capturado por stateHook) para que los parsers de
// cualquier fuente que lo use lean lo mismo que con los fetchers HTTP. En una
// página sin ese estado no hace nada.
func withPreloadedState(ctx context.Context, html string) string {
	if stateAssignRe.MatchString(html) {
		return html
	}
	state, err := chromedp.Run(ctx, chromedp.Evaluate[string](
		`(() => { try { return window.__PORTERO_STATE__ || (window.__PRELOADED_STATE__ ? JSON.stringify(window.__PRELOADED_STATE__) : "") } catch (e) { return "" } })()`,
	))
	if err != nil || len(state) <= 2 {
		return html
	}
	return html + "\n<script id=\"preloadedData\">window.__PRELOADED_STATE__ = " + state + ";</script>"
}

// poll espera hasta la próxima lectura del documento.
func (f *Fetcher) poll(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(f.o.PollInterval):
		return nil
	}
}

func (f *Fetcher) wrap(ctx context.Context, u, what string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%s de %s: %w", what, u, err)
}

func isStatus(err error) bool {
	var se *ports.StatusError
	return errors.As(err, &se)
}

func toHeader(h network.Headers) http.Header {
	out := http.Header{}
	for k, v := range h {
		for _, line := range strings.Split(fmt.Sprint(v), "\n") {
			out.Add(k, line)
		}
	}
	return out
}

// stateHook guarda una copia serializada de __PRELOADED_STATE__ (convención
// de Redux) en el momento en que la página lo asigna, antes de que la app lo
// mute o lo borre.
const stateHook = `(() => {
  let v;
  try {
    Object.defineProperty(window, "__PRELOADED_STATE__", {
      configurable: true,
      get() { return v; },
      set(x) { v = x; try { window.__PORTERO_STATE__ = JSON.stringify(x); } catch (e) {} },
    });
  } catch (e) {}
})();`

var stateAssignRe = regexp.MustCompile(`__PRELOADED_STATE__\s*=\s*\{`)
