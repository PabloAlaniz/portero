package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/adapters/exporter/parquetfile"
	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/browser"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/impersonate"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/plainhttp"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/rotating"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/tlsclient"
	"github.com/pabloalaniz/portero/internal/adapters/notifier"
	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// FetcherFactory construye un fetcher a partir de la configuración.
type FetcherFactory func(cfg config.FetcherConfig) (ports.Fetcher, error)

type registration struct {
	factory     FetcherFactory
	description string
}

var (
	regMu    sync.RWMutex
	registry = map[string]registration{}
)

// RegisterFetcher agrega un método de descarga. Para sumar uno nuevo alcanza
// con escribir el adaptador (que implemente ports.Fetcher) y registrarlo acá;
// los casos de uso no se tocan (principio abierto/cerrado).
func RegisterFetcher(name, description string, f FetcherFactory) {
	regMu.Lock()
	defer regMu.Unlock()
	registry[name] = registration{factory: f, description: description}
}

// NewFetcher instancia el fetcher registrado con ese nombre. Si hay más de un
// proxy configurado, lo envuelve en el decorador de rotación.
func NewFetcher(cfg config.FetcherConfig) (ports.Fetcher, error) {
	list, err := ProxyList(cfg)
	if err != nil {
		return nil, err
	}
	switch len(list) {
	case 0:
		cfg.Proxy = ""
		return newBaseFetcher(cfg)
	case 1:
		cfg.Proxy = list[0]
		return newBaseFetcher(cfg)
	}
	pool, err := proxy.NewPool(list, cfg.ProxyCooldown)
	if err != nil {
		return nil, err
	}
	if _, err := lookupFetcher(cfg.Name); err != nil {
		return nil, err
	}
	return rotating.New(cfg.Name, pool, func(p string) (ports.Fetcher, error) {
		c := cfg
		c.Proxy = p
		return newBaseFetcher(c)
	}, rotating.Options{RotateOnNetworkError: cfg.RotateOnNetworkError}), nil
}

// ProxyList junta --proxy, --proxies y --proxy-file, sin duplicados.
func ProxyList(cfg config.FetcherConfig) ([]string, error) {
	var all []string
	if cfg.Proxy != "" {
		all = append(all, cfg.Proxy)
	}
	for _, p := range cfg.Proxies {
		l, err := proxy.ParseList(p)
		if err != nil {
			return nil, err
		}
		all = append(all, l...)
	}
	if cfg.ProxyFile != "" {
		l, err := proxy.LoadFile(cfg.ProxyFile)
		if err != nil {
			return nil, fmt.Errorf("leyendo --proxy-file: %w", err)
		}
		all = append(all, l...)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range all {
		if _, err := proxy.Parse(p); err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// DefaultFetcher es el método de descarga de las fuentes que no piden otro.
const DefaultFetcher = "http"

func lookupFetcher(name string) (registration, error) {
	if name == "" {
		name = DefaultFetcher
	}
	regMu.RLock()
	r, ok := registry[name]
	regMu.RUnlock()
	if !ok {
		return r, fmt.Errorf("fetcher %q desconocido (opciones: %s)", name, strings.Join(FetcherNames(), ", "))
	}
	return r, nil
}

func newBaseFetcher(cfg config.FetcherConfig) (ports.Fetcher, error) {
	r, err := lookupFetcher(cfg.Name)
	if err != nil {
		return nil, err
	}
	return r.factory(cfg)
}

// FetcherNames lista los fetchers registrados, ordenados.
func FetcherNames() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// FetcherDescription devuelve la descripción de un fetcher registrado.
func FetcherDescription(name string) string {
	regMu.RLock()
	defer regMu.RUnlock()
	return registry[name].description
}

func init() {
	RegisterFetcher("http", "HTTP con huella TLS/HTTP2 de Chrome (imroc/req). Rápido; pasa el Cloudflare actual.",
		func(c config.FetcherConfig) (ports.Fetcher, error) {
			return impersonate.New(impersonate.Options{Timeout: c.Timeout, Proxy: c.Proxy, Profile: c.Profile})
		})
	RegisterFetcher("tls-client", "HTTP con bogdanfinn/tls-client (perfil Chrome 146 / Firefox 148). Alternativa a http.",
		func(c config.FetcherConfig) (ports.Fetcher, error) {
			return tlsclient.New(tlsclient.Options{Timeout: c.Timeout, Proxy: c.Proxy, Profile: c.Profile})
		})
	RegisterFetcher("browser", "Chrome/Chromium headless vía chromedp. Lento; para cuando Cloudflare exija JS.",
		func(c config.FetcherConfig) (ports.Fetcher, error) {
			return browser.New(browser.Options{
				ExecPath: c.BrowserPath, Headless: c.Headless, Proxy: c.Proxy,
				UserDataDir: c.UserDataDir, ChallengeWait: c.ChallengeWait, Timeout: c.Timeout * 2, Tabs: c.BrowserTabs,
				ProxyBypass: c.ProxyBypass, NoSandbox: c.BrowserNoSandbox,
			})
		})
	RegisterFetcher("plain", "net/http estándar. Hoy Cloudflare lo bloquea (403); útil para mirrors/tests.",
		func(c config.FetcherConfig) (ports.Fetcher, error) {
			return plainhttp.NewWithOptions(plainhttp.Options{Timeout: c.Timeout, Proxy: c.Proxy})
		})
}

// ExportTarget describe adónde escribir.
type ExportTarget struct {
	Out       string // archivo, o "-"/"" para stdout
	Append    bool   // agregar en vez de pisar (crawl reanudado)
	Operation domain.Operation
}

// ExporterFactory construye un exportador.
type ExporterFactory func(ctx context.Context, t ExportTarget) (ports.ListingExporter, error)

var exporters = map[string]exporterReg{}

type exporterReg struct {
	factory     ExporterFactory
	description string
}

// RegisterExporter agrega un formato de salida (--format).
func RegisterExporter(name, description string, f ExporterFactory) {
	regMu.Lock()
	defer regMu.Unlock()
	exporters[name] = exporterReg{factory: f, description: description}
}

// ExporterNames lista los formatos registrados.
func ExporterNames() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	names := make([]string, 0, len(exporters))
	for n := range exporters {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// NewExporter instancia el exportador del formato pedido.
func NewExporter(ctx context.Context, format string, t ExportTarget) (ports.ListingExporter, error) {
	regMu.RLock()
	r, ok := exporters[strings.ToLower(format)]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("formato %q no soportado (opciones: %s)", format, strings.Join(ExporterNames(), ", "))
	}
	return r.factory(ctx, t)
}

// openStream abre stdout o un archivo para los formatos de texto.
func openStream(t ExportTarget, appendable bool) (w io.WriteCloser, existing bool, err error) {
	if t.Out == "" || t.Out == "-" {
		return exporter.NopCloser(os.Stdout), false, nil
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if t.Append {
		if !appendable {
			return nil, false, errors.New("este formato no admite reanudar sobre el mismo archivo; usá jsonl, csv o sqlite")
		}
		if st, err := os.Stat(t.Out); err == nil && st.Size() > 0 {
			existing = true
		}
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	fh, err := os.OpenFile(t.Out, flags, 0o644) //nolint:gosec // G302: archivo de salida del usuario, legible como cualquier export
	if err != nil {
		return nil, false, fmt.Errorf("abriendo salida: %w", err)
	}
	return fh, existing, nil
}

func init() {
	RegisterExporter(exporter.FormatJSONL, "un aviso JSON por línea (streaming, admite --resume)",
		func(_ context.Context, t ExportTarget) (ports.ListingExporter, error) {
			w, _, err := openStream(t, true)
			if err != nil {
				return nil, err
			}
			return exporter.New(exporter.FormatJSONL, w, t.Operation)
		})
	RegisterExporter(exporter.FormatJSON, "array JSON",
		func(_ context.Context, t ExportTarget) (ports.ListingExporter, error) {
			w, _, err := openStream(t, false)
			if err != nil {
				return nil, err
			}
			return exporter.New(exporter.FormatJSON, w, t.Operation)
		})
	RegisterExporter(exporter.FormatCSV, "CSV con columnas planas (admite --resume)",
		func(_ context.Context, t ExportTarget) (ports.ListingExporter, error) {
			w, existing, err := openStream(t, true)
			if err != nil {
				return nil, err
			}
			c := exporter.NewCSV(w, t.Operation)
			if existing {
				c.SkipHeader()
			}
			return c, nil
		})
	RegisterExporter("parquet", "Apache Parquet (columnar, zstd) para DuckDB/pandas/polars (--out archivo.parquet)",
		func(_ context.Context, t ExportTarget) (ports.ListingExporter, error) {
			if t.Out == "" || t.Out == "-" {
				return nil, errors.New("parquet necesita un archivo: usá --out avisos.parquet")
			}
			w, _, err := openStream(t, false)
			if err != nil {
				return nil, err
			}
			return parquetfile.New(w, t.Operation), nil
		})
	RegisterExporter("sqlite", "base SQLite con upsert por id e historial de precios (--out archivo.db)",
		func(ctx context.Context, t ExportTarget) (ports.ListingExporter, error) {
			return sqlitestore.Open(ctx, t.Out, t.Operation)
		})
	RegisterExporter("postgres", "base Postgres compartida, mismo modelo que sqlite (--out postgres://… o "+DatabaseURLEnv+")",
		func(ctx context.Context, t ExportTarget) (ports.ListingExporter, error) {
			return pgstore.Open(ctx, DatabaseURL(t.Out), t.Operation)
		})
}

// DatabaseURLEnv es la variable con la URL de Postgres (serve, migrate,
// --format postgres).
const DatabaseURLEnv = "PORTERO_DATABASE_URL"

// DatabaseURL devuelve la URL de Postgres: la explícita si parece una URL de
// conexión, o la de PORTERO_DATABASE_URL.
func DatabaseURL(explicit string) string {
	if strings.HasPrefix(explicit, "postgres://") || strings.HasPrefix(explicit, "postgresql://") {
		return explicit
	}
	return os.Getenv(DatabaseURLEnv)
}

// ConnectPostgres abre el pool compartido y aplica las migraciones.
func ConnectPostgres(ctx context.Context, url string) (*pgstore.DB, error) {
	return pgstore.Connect(ctx, DatabaseURL(url))
}

// NotifierFactory construye un notificador a partir de sus opciones (las
// claves del bloque `notify` de searches.yaml, ya con ${VARIABLES} expandidas).
type NotifierFactory func(opts map[string]string, stdout io.Writer) (ports.Notifier, error)

type notifierReg struct {
	factory     NotifierFactory
	description string
	keys        []string // opciones admitidas
}

var notifiers = map[string]notifierReg{}

// RegisterNotifier agrega un canal de alertas para `portero watch`.
func RegisterNotifier(name, description string, keys []string, f NotifierFactory) {
	regMu.Lock()
	defer regMu.Unlock()
	notifiers[name] = notifierReg{factory: f, description: description, keys: keys}
}

// NotifierNames lista los canales registrados.
func NotifierNames() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	names := make([]string, 0, len(notifiers))
	for n := range notifiers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// NotifierDescription devuelve la descripción de un canal registrado.
func NotifierDescription(name string) string {
	regMu.RLock()
	defer regMu.RUnlock()
	return notifiers[name].description
}

// NewNotifier instancia el canal pedido. Rechaza opciones desconocidas (un
// typo en searches.yaml no debería pasar en silencio).
func NewNotifier(name string, opts map[string]string, stdout io.Writer) (ports.Notifier, error) {
	regMu.RLock()
	r, ok := notifiers[strings.ToLower(name)]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("notificador %q desconocido (opciones: %s)", name, strings.Join(NotifierNames(), ", "))
	}
	for k := range opts {
		if !slices.Contains(r.keys, k) {
			return nil, fmt.Errorf("notificador %s: opción %q desconocida (admite: %s)", name, k, strings.Join(r.keys, ", "))
		}
	}
	return r.factory(opts, stdout)
}

func optInt(opts map[string]string, key string) (int, error) {
	v, ok := opts[key]
	if !ok || v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s: %q no es un entero válido", key, v)
	}
	return n, nil
}

func init() {
	RegisterNotifier("stdout", "imprime las alertas como texto en la salida estándar", []string{"max_items"},
		func(o map[string]string, w io.Writer) (ports.Notifier, error) {
			n, err := optInt(o, "max_items")
			return notifier.NewWriter(w, n), err
		})
	RegisterNotifier("webhook", "POST JSON a una URL (firma HMAC-SHA256 opcional con secret)", []string{"url", "secret", "max_items"},
		func(o map[string]string, _ io.Writer) (ports.Notifier, error) {
			n, err := optInt(o, "max_items")
			if err != nil {
				return nil, err
			}
			return notifier.NewWebhook(notifier.WebhookOptions{URL: o["url"], Secret: o["secret"], MaxItems: n})
		})
	RegisterNotifier("telegram", "mensaje de un bot de Telegram (token de @BotFather + chat_id)", []string{"token", "chat_id", "api_url", "max_items"},
		func(o map[string]string, _ io.Writer) (ports.Notifier, error) {
			n, err := optInt(o, "max_items")
			if err != nil {
				return nil, err
			}
			return notifier.NewTelegram(notifier.TelegramOptions{Token: o["token"], ChatID: o["chat_id"], APIURL: o["api_url"], MaxItems: n})
		})
	RegisterNotifier("slack", "incoming webhook de Slack", []string{"url", "max_items"},
		func(o map[string]string, _ io.Writer) (ports.Notifier, error) {
			n, err := optInt(o, "max_items")
			if err != nil {
				return nil, err
			}
			return notifier.NewSlack(notifier.SlackOptions{WebhookURL: o["url"], MaxItems: n})
		})
}
