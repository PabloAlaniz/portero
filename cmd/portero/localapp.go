package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web/local"
)

const defaultLocalAddr = "127.0.0.1:7878"

func newLocalAppCmd(g *globalFlags) *cobra.Command {
	var addr, db string
	var fx float64
	var noOpen bool
	cmd := &cobra.Command{
		Use:   "app",
		Short: "Abre una web en tu computadora para buscar sin usar la terminal",
		Long: `Levanta una web local (solo en 127.0.0.1) para buscar propiedades, ver los
resultados guardados y su historial de precios. Cada búsqueda se puede
aportar a la web compartida con un checkbox (marcado por defecto). Los
datos quedan en una base SQLite en tu computadora.`,
		Example: `  portero app
  portero app --db ~/portero.db --no-open`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLocalApp(cmd.Context(), g, addr, db, fx, !noOpen, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&addr, "addr", defaultLocalAddr, "dirección local (solo 127.0.0.1, localhost o ::1)")
	cmd.Flags().StringVar(&db, "db", "", "base SQLite (default: en el directorio de configuración del usuario)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "no abrir el navegador")
	cmd.Flags().Float64Var(&fx, "fx-rate", domain.DefaultFXRate, "pesos por dólar con los que el tablero unifica monedas (se puede cambiar en la página)")
	return cmd
}

func runLocalApp(ctx context.Context, g *globalFlags, addr, db string, fx float64, open bool, out interface{ Write([]byte) (int, error) }) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--addr: %w", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("--addr: la web local escucha solo en 127.0.0.1, localhost o ::1")
	}
	if fx <= 0 {
		return errors.New("--fx-rate: tiene que ser mayor que 0")
	}
	if db == "" {
		if db, err = app.DefaultLocalDB(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		return err
	}
	logger := app.NewLogger(os.Stderr, g.cfg.LogLevel, g.cfg.LogFormat)
	lib, err := sqlitestore.Open(ctx, db, "")
	if err != nil {
		return err
	}
	defer lib.Close()

	cat, err := g.catalog()
	if err != nil {
		return err
	}
	srv, err := local.New(ctx, local.Deps{
		Sources:  sourceInfos(cat),
		Searcher: localSearcher{g: g, db: db, logger: logger}, Library: lib,
		Logger: logger, DBPath: db, ContributeServer: g.cfg.ContributeServer, FXRate: fx,
	})
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if errors.Is(err, syscall.EADDRINUSE) && addr == defaultLocalAddr {
		ln, err = lc.Listen(ctx, "tcp", "127.0.0.1:0") // otro proceso usa el puerto de siempre
	}
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Fprintf(out, "web local en %s (Ctrl-C para cerrar)\nbase: %s\n", url, db)
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shut)
	}()
	if open {
		openBrowser(ctx, url, logger)
	}
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func openBrowser(ctx context.Context, url string, logger *slog.Logger) {
	// url es la del listener local (http://127.0.0.1:puerto/), no un dato del usuario.
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.CommandContext(ctx, "open", url) //nolint:gosec // G204: URL local armada acá
	case "windows":
		c = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", url) //nolint:gosec // G204: URL local armada acá
	default:
		c = exec.CommandContext(ctx, "xdg-open", url) //nolint:gosec // G204: URL local armada acá
	}
	if err := c.Start(); err != nil {
		logger.Info("abrí la web a mano", "url", url, "error", err)
		return
	}
	go func() { _ = c.Wait() }()
}

// localSearcher corre cada búsqueda de la web local como un `portero search`
// a la base SQLite: misma configuración, mismo ritmo, y aporta si la
// casilla está marcada.
type localSearcher struct {
	g      *globalFlags
	db     string
	logger *slog.Logger
}

func (s localSearcher) Search(ctx context.Context, f local.SearchForm, sink local.Sink) (local.SearchOutcome, error) {
	q := queryFlags{
		source: f.Source, operation: f.Operation, propType: f.Type, location: f.Location, url: f.URL, rooms: f.Rooms,
		priceMin: f.PriceMin, priceMax: f.PriceMax, currency: f.Currency, sort: string(domain.SortPriceAsc),
	}
	if q.operation == "" {
		q.operation = string(domain.OperationRent)
	}
	if q.propType == "" {
		q.propType = "departamentos"
	}
	cat, err := s.g.catalog()
	if err != nil {
		return local.SearchOutcome{}, err
	}
	sq, err := q.build(cat)
	if err != nil {
		return local.SearchOutcome{}, err
	}
	cfg := s.config(f.Share)
	key := defaultResumeKey(cat, sq)
	src, err := cat.Get(sq.Source)
	if err != nil {
		return local.SearchOutcome{}, err
	}
	live := newLiveReporter(sink, src, key)
	a, err := app.New(cfg, s.logger, app.WithObserver(live.onFetch, live.onWait))
	if err != nil {
		return local.SearchOutcome{}, err
	}
	defer a.Close()
	a.Identify("app", version)
	store, err := a.Checkpoints()
	if err != nil {
		return local.SearchOutcome{}, err
	}
	out, err := a.Exporter(sq.Source, sq.Operation, false) //nolint:contextcheck // abre la base local, no hace pedidos
	if err != nil {
		return local.SearchOutcome{}, err
	}
	track, err := startTracking(ctx, a, out, sq)
	if err != nil {
		return local.SearchOutcome{}, errors.Join(err, out.Close())
	}
	outcome := local.SearchOutcome{Key: key, Shared: a.Sharing()}
	// Siempre la búsqueda entera: lo que no entra en el tope de páginas de
	// la fuente se parte por rango de precio.
	st, runErr := usecase.NewCrawl(a.Deps, out, store).Execute(ctx, usecase.CrawlInput{
		Query: sq, SplitByPrice: true, MaxSplitDepth: 30, MaxConsecutiveChallenges: 2,
		ResumeKey: "app-" + key,
		OnProgress: func(p usecase.CrawlProgress) {
			outcome.Pages, outcome.Listings, outcome.Total = p.Pages, p.Listings, p.Total
			live.crawl(p)
		},
	})
	if runErr == nil && st.NothingRead() {
		runErr = usecase.ErrNothingRead
	}
	complete := runErr == nil && st.Completed && st.Truncated == 0
	if runErr == nil {
		live.listingDone()
		// Segunda etapa: fichas (días publicado, vistas, descripción) de los
		// avisos nuevos o modificados desde la última lectura.
		var pending []domain.Listing
		if pending, runErr = s.pending(ctx, func(lib *sqlitestore.Store) ([]domain.Listing, error) {
			return lib.PendingDetails(ctx, key)
		}); runErr == nil {
			runErr = s.details(ctx, a, out, pending, live)
		}
	}
	trackErr := track(complete)
	return outcome, errors.Join(runErr, trackErr, out.Close())
}

// config es la configuración de una corrida de la web local: guarda en la
// base SQLite y aporta según la casilla.
func (s localSearcher) config(share bool) config.Config {
	cfg := s.g.cfg
	cfg.Format, cfg.Out = "sqlite", s.db
	// Checkpoints junto a la base: una búsqueda frenada sigue donde quedó.
	cfg.CheckpointDir = filepath.Join(filepath.Dir(s.db), "checkpoints")
	// El checkbox manda: marcado aporta (la clave se crea sola la primera
	// vez) aunque se haya corrido `contribute off`; desmarcado no aporta.
	cfg.Share, cfg.ShareForced, cfg.ShareDisabled = share, share, !share
	return cfg
}

// Details lee solo las fichas de una búsqueda guardada, sin repetir el
// listado: hasta limit, las que faltan o vencieron, de la más vieja a la
// más nueva.
func (s localSearcher) Details(ctx context.Context, key string, limit int, share bool, sink local.Sink) (local.SearchOutcome, error) {
	outcome := local.SearchOutcome{Key: key}
	pending, err := s.pending(ctx, func(lib *sqlitestore.Store) ([]domain.Listing, error) {
		return lib.OldestDetails(ctx, key, limit)
	})
	if err != nil || len(pending) == 0 {
		return outcome, err
	}
	cat, err := s.g.catalog()
	if err != nil {
		return outcome, err
	}
	srcID := pending[0].Source
	src, err := cat.Get(srcID)
	if err != nil {
		return outcome, err
	}
	live := newLiveReporter(sink, src, key)
	a, err := app.New(s.config(share), s.logger, app.WithObserver(live.onFetch, live.onWait))
	if err != nil {
		return outcome, err
	}
	defer a.Close()
	a.Identify("app", version)
	out, err := a.Exporter(srcID, local.KeyOperation(key), false) //nolint:contextcheck // abre la base local, no hace pedidos
	if err != nil {
		return outcome, err
	}
	outcome.Shared = a.Sharing()
	return outcome, errors.Join(s.details(ctx, a, out, pending, live), out.Close())
}

// pending abre la base local y elige las fichas a leer.
func (s localSearcher) pending(ctx context.Context, pick func(*sqlitestore.Store) ([]domain.Listing, error)) ([]domain.Listing, error) {
	lib, err := sqlitestore.Open(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	pending, err := pick(lib)
	return pending, errors.Join(err, lib.Close())
}

// details lee las fichas de pending y las guarda. Un aviso cuya ficha falla
// se saltea y queda anotado (se reintenta más adelante); el anti-bot o
// frenar cortan la etapa.
func (s localSearcher) details(ctx context.Context, a *app.App, out ports.ListingExporter, pending []domain.Listing, live *liveReporter) error {
	if len(pending) == 0 {
		return nil
	}
	lib, err := sqlitestore.Open(ctx, s.db, "")
	if err != nil {
		return err
	}
	defer lib.Close()
	uc := usecase.NewGetListingDetail(a.Deps)
	live.detailsStart(len(pending))
	for i, l := range pending {
		target := l.URL
		if target == "" {
			target = l.ID
		}
		live.detailStart(i, l)
		d, err := uc.Execute(ctx, target)
		var merged *domain.Listing
		problem := ""
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case ports.IsChallenge(err):
			return err
		case err != nil:
			a.Logger.Warn("no se pudo leer la ficha", "id", l.ID, "error", err)
			problem = "no se pudo leer la ficha (" + shortErr(err) + "); se reintenta en la próxima búsqueda"
		case d.ID != l.ID:
			// La fuente mandó otra ficha (aviso dado de baja que redirige).
			a.Logger.Warn("la ficha es de otro aviso", "id", l.ID, "ficha", d.ID)
			problem = "la fuente redirige a otro aviso (¿lo dieron de baja?)"
		default:
			m := l.MergeDetail(d)
			m.ScrapedAt = d.ScrapedAt
			if err := out.Write(ctx, m); err != nil {
				return err
			}
			merged = &m
		}
		if merged == nil {
			if err := lib.MarkDetailTried(ctx, l.Ref().String(), time.Now()); err != nil {
				a.Logger.Warn("no se pudo anotar el intento", "id", l.ID, "error", err)
			}
		}
		live.detailDone(i, l, merged, problem)
	}
	return nil
}

// shortErr resume un error de ficha para el registro ("HTTP 404").
func shortErr(err error) string {
	var se *ports.StatusError
	if errors.As(err, &se) {
		return fmt.Sprintf("HTTP %d", se.StatusCode)
	}
	return truncate(err.Error(), 80)
}
