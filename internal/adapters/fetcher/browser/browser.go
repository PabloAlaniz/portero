// Package browser implementa ports.Fetcher con Chrome/Chromium headless
// controlado por chromedp. Es más lento y pesado que el fetcher HTTP, pero
// ejecuta JavaScript real: es el plan B si Cloudflare endurece el challenge.
//
// Un proceso de Chrome por Fetcher, con un pool de pestañas (Options.Tabs)
// para pedidos concurrentes. Captura el status HTTP real del documento
// (eventos Network.responseReceived), detecta challenges con el mismo
// clasificador que los fetchers HTTP, recicla pestañas rotas y cierra todo
// en Close.
package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Options configura el navegador.
type Options struct {
	ExecPath string // vacío = autodetectar chrome/chromium
	Headless bool
	// Proxy http://, https://, socks5:// (con usuario:clave solo para http/https).
	Proxy string
	// ProxyBypass se pasa a --proxy-bypass-list (p. ej. "<-loopback>" en tests).
	ProxyBypass string
	UserDataDir string // perfil persistente (mantiene cf_clearance)
	// ChallengeWait es cuánto esperar a que se resuelva un challenge JS.
	ChallengeWait time.Duration
	// Timeout por pedido (navegación + espera del challenge).
	Timeout time.Duration
	// Tabs es la cantidad de pestañas del pool (pedidos concurrentes). Default 1.
	Tabs int
	// UserAgent a enviar. Vacío = el del Chrome instalado sin "Headless"
	// (Cloudflare desafía a todo UA que diga HeadlessChrome).
	UserAgent string
	// PollInterval entre lecturas del DOM mientras se espera un challenge.
	PollInterval time.Duration
	// NoSandbox desactiva el sandbox de Chrome. Solo para contenedores, donde
	// el sandbox no puede crear namespaces y el contenedor ya aísla el proceso.
	NoSandbox bool
}

// ErrClosed indica que el fetcher ya se cerró.
var ErrClosed = errors.New("fetcher browser cerrado")

type tab struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// Fetcher es el adaptador.
type Fetcher struct {
	o           Options
	allocCancel context.CancelFunc
	browserCtx  context.Context
	cancel      context.CancelFunc
	proxyUser   *url.Userinfo

	pool      chan *tab
	alive     atomic.Int32
	closed    chan struct{}
	closeOnce sync.Once
}

var _ ports.Fetcher = (*Fetcher)(nil)

// New lanza el navegador y abre el pool de pestañas.
func New(o Options) (*Fetcher, error) {
	if o.ChallengeWait <= 0 {
		o.ChallengeWait = 20 * time.Second
	}
	if o.Timeout <= 0 {
		o.Timeout = 60 * time.Second
	}
	if o.Timeout < o.ChallengeWait+5*time.Second {
		o.Timeout = o.ChallengeWait + 5*time.Second
	}
	if o.Tabs <= 0 {
		o.Tabs = 1
	}
	if o.PollInterval <= 0 {
		o.PollInterval = 500 * time.Millisecond
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		headlessFlag(o.Headless),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.Flag("lang", "es-AR"),
		chromedp.Flag("window-size", "1366,900"),
	)
	if o.ExecPath != "" {
		opts = append(opts, chromedp.ExecPath(o.ExecPath))
	}
	if o.NoSandbox {
		opts = append(opts, chromedp.NoSandbox)
	}
	if o.UserAgent == "" {
		o.UserAgent = userAgentFor(o.ExecPath)
	}
	opts = append(opts, chromedp.UserAgent(o.UserAgent))
	var proxyUser *url.Userinfo
	if o.Proxy != "" {
		server, user, err := splitProxy(o.Proxy)
		if err != nil {
			return nil, err
		}
		proxyUser = user
		opts = append(opts, chromedp.ProxyServer(server))
		if o.ProxyBypass != "" {
			opts = append(opts, chromedp.Flag("proxy-bypass-list", o.ProxyBypass))
		}
	}
	if o.UserDataDir != "" {
		opts = append(opts, chromedp.UserDataDir(o.UserDataDir))
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	bctx, cancel := chromedp.NewContext(allocCtx)
	if err := chromedp.Do(bctx); err != nil { // arranca el proceso
		cancel()
		allocCancel()
		return nil, fmt.Errorf("no se pudo iniciar Chrome: %w", err)
	}
	f := &Fetcher{
		o: o, allocCancel: allocCancel, browserCtx: bctx, cancel: cancel, proxyUser: proxyUser,
		pool: make(chan *tab, o.Tabs), closed: make(chan struct{}),
	}
	for i := range o.Tabs {
		t, err := f.newTab()
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("abriendo pestaña %d: %w", i+1, err)
		}
		f.alive.Add(1)
		f.pool <- t
	}
	return f, nil
}

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return "browser" }

// Fetch navega a la URL, espera a que pase un eventual challenge y devuelve el
// HTML del documento con el status HTTP real.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	t, err := f.acquire(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := f.fetchIn(ctx, t, r)
	broken := err != nil && !ports.IsChallenge(err) && !isStatus(err) && ctx.Err() == nil
	f.release(t, broken)
	return resp, err
}

// Close cierra pestañas y navegador. Es idempotente.
func (f *Fetcher) Close() error {
	f.closeOnce.Do(func() {
		close(f.closed)
		for {
			select {
			case t := <-f.pool:
				t.cancel()
				continue
			default:
			}
			break
		}
		_ = chromedp.Cancel(f.browserCtx) // cierre ordenado del proceso
		f.cancel()
		f.allocCancel()
	})
	return nil
}

func ptr[T any](v T) *T { return &v }
