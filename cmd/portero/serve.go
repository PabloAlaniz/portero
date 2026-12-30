package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/fxrate"
	"github.com/pabloalaniz/portero/internal/adapters/passwords"
	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/adapters/store/querycache"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

// tagManagerEnv: contenedor de Google Tag Manager de la web (opcional).
const tagManagerEnv = "PORTERO_TAG_MANAGER_ID"

// bcraURLEnv cambia la URL de las cotizaciones (para probar contra un sitio local).
const bcraURLEnv = "PORTERO_BCRA_URL"

type serveFlags struct {
	db                     string
	addr                   string
	trustProxy             bool
	tagManager             string
	signup                 bool
	contributions          bool
	spotChecks             int
	sitemapEvery           time.Duration
	officialRate           bool
	backupDir              string
	backupMaxAge           time.Duration
	pageCheckEvery         time.Duration
	pageCheckPaths         []string
	alertAfter             int
	workers                int
	once                   bool
	maxPagesPerSearch      int
	maxSplitDepth          int
	maxConsecutiveBlocking int
	detailBatch            int
}

func newServeCmd(g *globalFlags) *cobra.Command {
	var f serveFlags
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Servidor: scheduler + workers que recorren el plan de cobertura en Postgres",
		Long: `Levanta el scheduler (encola las unidades vencidas cada minuto y rescata jobs
de workers caídos) y N workers que recorren cada unidad entera con partición
por precio. Un job cortado (anti-bot, reinicio) se retoma en la misma vuelta
desde el checkpoint guardado en la base.

Cada worker tiene su propio fetcher; con más de uno conviene usar proxies.`,
		Example: `  portero migrate && portero coverage seed examples/coverage.yaml
  portero serve --workers 1
  portero serve --once     # encola lo vencido, vacía la cola y sale (cron)`,
		RunE: func(cmd *cobra.Command, _ []string) error { return runServe(cmd.Context(), g, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.db, "db", "", "URL de Postgres (default: "+app.DatabaseURLEnv+")")
	fl.StringVar(&f.addr, "addr", ":8080", "dirección de la interfaz web (vacío = sin web)")
	fl.StringVar(&f.backupDir, "backup-dir", "", "carpeta de backups (*.dump) a vigilar: avisa si el último es viejo (vacío = no vigilar)")
	fl.DurationVar(&f.backupMaxAge, "backup-max-age", 26*time.Hour, "antigüedad máxima del último backup antes de avisar")
	fl.DurationVar(&f.pageCheckEvery, "page-check-every", 5*time.Minute, "cada cuánto pedir las páginas de --page-check-paths y avisar si fallan (0 = no revisar)")
	fl.StringSliceVar(&f.pageCheckPaths, "page-check-paths", []string{"/", "/estadisticas", "/barrios"}, "páginas de la web a revisar")
	fl.IntVar(&f.alertAfter, "alert-after", 3, "fallas seguidas de una unidad para avisar a los canales de operación")
	fl.BoolVar(&f.signup, "signup", true, "permitir que cualquiera cree una cuenta desde la web (para favoritos)")
	fl.BoolVar(&f.contributions, "contributions", true, "recibir aportes de la comunidad por /api/v1 (lo que suben las búsquedas de la CLI)")
	fl.IntVar(&f.spotChecks, "contribution-spot-checks", usecase.DefaultContributionLimits.SpotChecks,
		"avisos de cada aporte, elegidos al azar, que se verifican bajando su ficha del sitio real (0 = no verificar)")
	fl.DurationVar(&f.sitemapEvery, "sitemap-every", 12*time.Hour, "leer el sitemap de avisos de la fuente cada tanto (~3 pedidos; 0 = nunca)")
	fl.BoolVar(&f.officialRate, "dolar-oficial", true,
		"consultar el dólar oficial al BCRA una vez por día, para ordenar y filtrar juntos los precios en pesos y en dólares")
	fl.BoolVar(&f.trustProxy, "trust-proxy", false, "tomar la IP del cliente de X-Forwarded-For (detrás de un reverse proxy)")
	fl.StringVar(&f.tagManager, "tag-manager", os.Getenv(tagManagerEnv),
		"contenedor de Google Tag Manager (GTM-XXXXXXX) para medir visitas de la web (default: "+tagManagerEnv+"; vacío = sin medición)")
	fl.IntVar(&f.workers, "workers", 1, "workers de crawl en paralelo (0 = solo web)")
	fl.BoolVar(&f.once, "once", false, "encolar lo vencido, vaciar la cola y salir")
	fl.IntVar(&f.maxPagesPerSearch, "max-pages-per-search", 0, "páginas por sub-búsqueda antes de partir por precio (0 = el tope de cada fuente)")
	fl.IntVar(&f.maxSplitDepth, "max-split-depth", 30, "profundidad máxima de partición por precio")
	fl.IntVar(&f.maxConsecutiveBlocking, "max-challenges", 2, "cortar un job tras N páginas seguidas bloqueadas")
	fl.IntVar(&f.detailBatch, "detail-batch", 20, "fichas pedidas (comparaciones) a leer por tanda cuando no hay jobs de cobertura")
	return cmd
}

func runServe(parent context.Context, g *globalFlags, f serveFlags) error {
	ctx, stop := context.WithCancel(parent)
	defer stop()
	if f.workers < 0 || (f.workers == 0 && f.addr == "") {
		return errors.New("--workers debe ser 0 o más, y con 0 hace falta --addr")
	}
	logger := app.NewLogger(os.Stderr, g.cfg.LogLevel, g.cfg.LogFormat)
	// El servidor recibe aportes; no se aporta a sí mismo.
	g.cfg.ShareDisabled = true
	db, err := app.ConnectPostgres(ctx, f.db)
	if err != nil {
		return err
	}
	defer db.Close()
	host, _ := os.Hostname()
	ops, err := opsNotifiers(os.Stdout)
	if err != nil {
		return err
	}

	workers := make([]*usecase.Worker, f.workers)
	sysDeps := usecase.Deps{Sleeper: timing.System{}, Clock: timing.System{}, Logger: logger}
	sched := usecase.NewScheduler(sysDeps, db)
	if f.workers > 0 {
		// Sin workers nadie leería las fichas pedidas: no se refresca nada.
		sched.WithComparisons(usecase.NewCompare(sysDeps, db), db).WithFollowed(db.FollowedListingIDs)
	}
	for i := range workers {
		a, err := app.New(g.cfg, logger)
		if err != nil {
			return err
		}
		defer a.Close()
		open := func(op domain.Operation) usecase.CoverageSession { return db.Exporter(op) }
		name := fmt.Sprintf("%s/%d", host, i+1)
		workers[i] = usecase.NewWorker(a.Deps, db, db, db, open, usecase.WorkerOptions{
			Name: name, MaxPagesPerSearch: f.maxPagesPerSearch,
			MaxSplitDepth: f.maxSplitDepth, MaxConsecutiveChallenges: f.maxConsecutiveBlocking,
			AlertAfterFailures: f.alertAfter,
		}).WithFollowed(db.FollowedListingIDs).WithOps(ops...).
			WithDetails(usecase.NewDetailRefresher(a.Deps, db, db, name), f.detailBatch)
	}
	logger.Info("serve", "workers", f.workers, "fetcher", g.cfg.Fetcher.Name, "once", f.once)

	var sitemapWatches []*usecase.SitemapWatch
	if f.sitemapEvery > 0 {
		if f.sitemapEvery < time.Hour {
			return errors.New("--sitemap-every: mínimo 1h (el sitemap cambia pocas veces por día)")
		}
		a, err := app.New(g.cfg, logger)
		if err != nil {
			return err
		}
		defer a.Close()
		// Una vigilancia por cada fuente que publica sitemap.
		for _, src := range a.Deps.Sources.All() {
			if sm, ok := src.(ports.SitemapSource); ok {
				sitemapWatches = append(sitemapWatches, usecase.NewSitemapWatch(a.Deps, sm, db))
			}
		}
	}

	if f.once {
		if _, err := sched.Check(ctx); err != nil {
			return err
		}
		for _, sw := range sitemapWatches {
			res, err := sw.RunOnce(ctx)
			if err != nil {
				logger.Warn("sitemap: falló la pasada", "error", err)
			} else {
				logger.Info("sitemap leído", "archivos", res.Files, "avisos", res.Entries, "nuevos", res.New)
			}
		}
		errs := make([]error, len(workers))
		var wg sync.WaitGroup
		for i, w := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = w.Drain(ctx)
			}()
		}
		wg.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Join(errs...)
	}

	var wg sync.WaitGroup
	errc := make(chan error, 1)
	if f.addr != "" {
		srv, err := newWebServer(ctx, g, db, logger, f)
		if err != nil {
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			logger.Info("interfaz web", "addr", f.addr)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("servidor web: %w", err)
			}
		}()
		go func() {
			<-ctx.Done()
			shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = srv.Shutdown(shut)
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); _ = sched.Run(ctx) }()
	wg.Add(1)
	go func() { defer wg.Done(); runOfficialRate(ctx, sysDeps, db, f.officialRate) }()
	for _, sw := range sitemapWatches {
		wg.Add(1)
		go func() { defer wg.Done(); _ = sw.Run(ctx, f.sitemapEvery) }()
	}
	monitors, err := opsMonitors(ctx, sysDeps, f, ops)
	if err != nil {
		return err
	}
	for _, run := range monitors {
		wg.Add(1)
		go func() { defer wg.Done(); _ = run() }()
	}
	for _, w := range workers {
		wg.Add(1)
		go func() { defer wg.Done(); _ = w.Run(ctx) }()
	}
	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errc:
	}
	logger.Info("apagando: los jobs en curso vuelven a la cola y se retoman al arrancar")
	stop()
	wg.Wait()
	return runErr
}

// runOfficialRate mantiene al día el dólar oficial (enabled=false: no consulta).
func runOfficialRate(ctx context.Context, d usecase.Deps, repo ports.ExchangeRateRepo, enabled bool) {
	if enabled {
		_ = usecase.NewExchangeRates(d, fxrate.NewBCRA(os.Getenv(bcraURLEnv)), repo).Run(ctx)
	}
}

// newWebServer arma la interfaz web sobre la base.
func newWebServer(ctx context.Context, g *globalFlags, db *pgstore.DB, logger *slog.Logger, f serveFlags) (*http.Server, error) {
	clock := timing.System{}
	// La web lee la ficha del aviso al crear una comparación: tiene su propio
	// fetcher (y su rate limit), aparte de los workers.
	fetch, err := app.New(g.cfg, logger)
	if err != nil {
		return nil, err
	}
	go func() { <-ctx.Done(); _ = fetch.Close() }()
	auth, err := usecase.NewAuth(db, db, passwords.Bcrypt{}, clock)
	if err != nil {
		return nil, err
	}
	if n, err := auth.PurgeSessions(ctx); err == nil && n > 0 {
		logger.Info("sesiones vencidas borradas", "sesiones", n)
	}
	var contrib *usecase.Contributions
	if f.contributions {
		limits := usecase.DefaultContributionLimits
		limits.SpotChecks = max(0, f.spotChecks)
		if contrib, err = usecase.NewContributions(db, db, fetch.Deps, limits); err != nil {
			return nil, err
		}
	}
	favorites := usecase.NewFavorites(db, clock)
	if f.workers > 0 {
		// Sin workers nadie leería las fichas pedidas.
		favorites.WithDetails(db)
	}
	w, err := web.New(web.Deps{
		Sources: sourceInfos(fetch.Deps.Sources),
		Auth:    auth, Searches: usecase.NewSavedSearches(db, clock), Favorites: favorites,
		Compare:  usecase.NewCompare(fetch.Deps, db),
		Listings: querycache.New(db, 0, clock.Now), Coverage: db, Jobs: db, Health: db.Ping, Clock: clock, Logger: logger,
		TrustProxy: f.trustProxy, SignupClosed: !f.signup, Contributions: contrib, Freshness: querycache.NewFreshness(db, 0, clock.Now), Rates: db,
		TagManagerID: strings.TrimSpace(f.tagManager),
	})
	if err != nil {
		return nil, err
	}
	return &http.Server{
		Addr: f.addr, Handler: w.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
	}, nil
}
