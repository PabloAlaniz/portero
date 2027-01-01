// Package app es la raíz de composición (composition root): arma los
// adaptadores concretos a partir de la configuración y se los inyecta a los
// casos de uso. Es el único lugar que conoce a todas las capas.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/checkpoint"
	"github.com/pabloalaniz/portero/internal/adapters/exporter/contribute"
	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/adapters/observe"
	"github.com/pabloalaniz/portero/internal/adapters/ratelimit"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// App agrupa las dependencias armadas.
type App struct {
	Config config.Config
	Logger *slog.Logger
	Deps   usecase.Deps

	// share no es nil si esta corrida aporta a la web compartida.
	share            *sharing
	command, version string
}

// NewLogger crea un *slog.Logger que escribe en w.
func NewLogger(w io.Writer, level, format string) *slog.Logger {
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		lv = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lv}
	if strings.EqualFold(format, "json") {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// Option ajusta lo que arma New.
type Option func(*options)

type options struct {
	onFetch func(observe.FetchEvent)
	onWait  func(d time.Duration, retry bool)
}

// WithObserver avisa cada pedido a la fuente (al empezar y al terminar) y cada
// espera (retry=false: pausa de cortesía entre pedidos; retry=true: espera
// antes de reintentar), para mostrar el avance en vivo. Cualquiera de las dos
// funciones puede ser nil.
func WithObserver(onFetch func(observe.FetchEvent), onWait func(d time.Duration, retry bool)) Option {
	return func(o *options) { o.onFetch, o.onWait = onFetch, onWait }
}

// New arma la aplicación.
func New(cfg config.Config, logger *slog.Logger, opts ...Option) (*App, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if logger == nil {
		logger = NewLogger(os.Stderr, cfg.LogLevel, cfg.LogFormat)
	}
	catalog, err := NewCatalog(cfg)
	if err != nil {
		return nil, err
	}
	f, err := newSourceFetcher(cfg.Fetcher, catalog)
	if err != nil {
		return nil, err
	}
	share, err := newSharing(cfg, logger)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if share != nil {
		// Las páginas bajadas van como evidencia del aporte.
		f = contribute.CaptureFetcher(f, share.recorder, func(u string) string {
			if src, ok := catalog.ByURL(u); ok && src.Policy().Private {
				return "" // no se guarda como evidencia
			}
			return usecase.EvidenceKind(catalog, u)
		})
		logger.Info("esta corrida aporta a la web compartida", "servidor", share.creds.Server)
	}
	if o.onFetch != nil {
		// Afuera de la captura del aporte: se ve cada pedido real a la fuente.
		f = observe.Fetcher(f, o.onFetch)
	}
	sys := timing.System{}
	// La pausa de cortesía (Jitter) y las esperas de reintento usan el mismo
	// reloj; se observan por separado para saber cuál es cuál.
	var polite, retry ports.Sleeper = sys, sys
	if o.onWait != nil {
		polite = observe.Sleeper(sys, func(d time.Duration) { o.onWait(d, false) })
		retry = observe.Sleeper(sys, func(d time.Duration) { o.onWait(d, true) })
	}
	deps := usecase.Deps{
		Fetcher: f,
		Sources: catalog,
		Limiter: ratelimit.NewJitter(cfg.DelayMin, cfg.DelayMax, sys, polite),
		Sleeper: retry,
		Clock:   sys,
		Retry: usecase.RetryPolicy{
			MaxAttempts: cfg.MaxAttempts, BaseDelay: cfg.RetryBaseDelay,
			MaxDelay: cfg.RetryMaxDelay, ChallengeDelay: cfg.ChallengeDelay,
		},
		Logger:  logger,
		Metrics: &usecase.Metrics{},
	}
	return &App{Config: cfg, Logger: logger, Deps: deps, share: share}, nil
}

// Close libera el fetcher (p. ej. cierra el navegador).
func (a *App) Close() error { return a.Deps.Fetcher.Close() }

// Exporter abre la salida configurada usando el exportador registrado para
// --format. Con appendMode (crawl reanudado) agrega a la salida existente.
// Si la corrida aporta, la salida también escribe el aporte de la fuente src
// (ver Share).
func (a *App) Exporter(src domain.SourceID, op domain.Operation, appendMode bool) (ports.ListingExporter, error) {
	out, err := NewExporter(context.Background(), a.Config.Format, ExportTarget{Out: a.Config.Out, Append: appendMode, Operation: op})
	if err != nil {
		return nil, err
	}
	return a.Share(out, src), nil
}

// Checkpoints devuelve el store de checkpoints en disco.
func (a *App) Checkpoints() (ports.CheckpointStore, error) {
	return checkpoint.NewFile(a.Config.CheckpointDir)
}

// OpenSQLite abre una base existente para consultas (diff, stats).
func OpenSQLite(ctx context.Context, path string) (*sqlitestore.Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("base %q: %w", path, err)
	}
	return sqlitestore.Open(ctx, path, "")
}
