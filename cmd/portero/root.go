package main

import (
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var version = "dev"

type queryFlags struct {
	source                                                    string // vacío = la fuente por defecto
	operation, propType, location, url, currency, sort, rooms string
	priceMin, priceMax                                        int64
	bedrooms, area, age                                       string
	bathrooms, garages, publishedDays                         int
	covered, mortgage                                         bool
}

func (q *queryFlags) bind(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&q.operation, "operation", "alquiler", "operación: venta | alquiler | alquiler-temporal")
	f.StringVar(&q.propType, "type", "departamentos", "tipo: departamentos, casas, ph, terrenos, oficinas, locales... (o el slug de la fuente)")
	f.StringVar(&q.location, "location", "", "ubicación (slug o texto): palermo, capital-federal, \"Villa Urquiza\"...")
	f.StringVar(&q.url, "url", "", "URL de búsqueda copiada de la fuente (la fuente sale de la URL; pisa operation/type/location)")
	f.Int64Var(&q.priceMin, "price-min", 0, "precio mínimo")
	f.Int64Var(&q.priceMax, "price-max", 0, "precio máximo")
	f.StringVar(&q.currency, "currency", "", "moneda del rango: ARS | USD (default: ARS en alquiler, USD en venta)")
	f.StringVar(&q.rooms, "ambientes", "", "ambientes: 2 (exacto), 2-3 (rango) o 3+ (3 o más)")
	f.StringVar(&q.sort, "sort", string(domain.SortPriceAsc), "orden: precio-ascendente | precio-descendente | publicado-descendente | relevantes")
	f.StringVar(&q.bedrooms, "dormitorios", "", "dormitorios: 2 (exacto), 1-2 (rango) o 3+ (3 o más)")
	f.IntVar(&q.bathrooms, "banos", 0, "mínimo de baños")
	f.IntVar(&q.garages, "cocheras", 0, "mínimo de cocheras")
	f.StringVar(&q.area, "superficie", "", "superficie en m²: 50-100 o 50+ (total; ver --cubierta)")
	f.BoolVar(&q.covered, "cubierta", false, "--superficie sobre la superficie cubierta en vez de la total")
	f.IntVar(&q.publishedDays, "publicado-dias", 0, "publicados en los últimos N días (cada fuente admite los suyos; Zonaprop: 7 | 15)")
	f.StringVar(&q.age, "antiguedad", "", "antigüedad máxima en años o a-estrenar (cada fuente admite los suyos; Zonaprop: 5 | 10 | 20 | 50)")
	f.BoolVar(&q.mortgage, "apto-credito", false, "solo avisos aptos para crédito hipotecario")
}

// applyFilters completa los filtros adicionales de la búsqueda.
func (q *queryFlags) applyFilters(sq *domain.SearchQuery) error {
	if q.bedrooms != "" {
		r, err := domain.ParseRoomsRange(q.bedrooms)
		if err != nil {
			return fmt.Errorf("dormitorios: %w", err)
		}
		sq.Bedrooms = &r
	}
	if q.area != "" {
		r, err := domain.ParseAreaRange(q.area, q.covered)
		if err != nil {
			return err
		}
		sq.Area = &r
	}
	if q.age != "" {
		n := 0
		if q.age != "a-estrenar" && q.age != "0" {
			if _, err := fmt.Sscanf(q.age, "%d", &n); err != nil || n <= 0 {
				return fmt.Errorf("%w: antigüedad %q (a-estrenar o un número de años)", domain.ErrInvalidQuery, q.age)
			}
		}
		sq.MaxAgeYears = &n
	}
	sq.Bathrooms, sq.Garages, sq.PublishedWithinDays, sq.MortgageReady = q.bathrooms, q.garages, q.publishedDays, q.mortgage
	return nil
}

// build arma la búsqueda. Con --url, la fuente sale de la URL (o de
// --source) y es ella la que la interpreta.
func (q *queryFlags) build(cat ports.SourceCatalog) (domain.SearchQuery, error) {
	sort, err := domain.ParseSortOrder(q.sort)
	if err != nil {
		return domain.SearchQuery{}, err
	}
	src, err := querySource(cat, q.source, q.url)
	if err != nil {
		return domain.SearchQuery{}, err
	}
	sq := domain.SearchQuery{Sort: sort, Source: src.Info().ID}
	if q.url != "" {
		p, ok := src.(ports.SearchURLParser)
		if !ok {
			return sq, fmt.Errorf("%s no acepta URLs de búsqueda: usá --operation, --type y --location", src.Info().Name)
		}
		parsed, err := p.ParseSearchURL(q.url)
		if err != nil {
			return sq, err
		}
		parsed.Source, parsed.Sort = sq.Source, sort
		return parsed, parsed.Validate()
	}
	sq.Operation = domain.ParseOperation(q.operation)
	sq.PropertyType = domain.NormalizePropertyType(q.propType)
	if q.rooms != "" {
		r, err := domain.ParseRoomsRange(q.rooms)
		if err != nil {
			return sq, err
		}
		sq.Rooms = &r
	}
	sq.Location = domain.Slugify(q.location)
	if err := q.applyFilters(&sq); err != nil {
		return sq, err
	}
	if q.priceMin > 0 || q.priceMax > 0 {
		cur := sq.Operation.DefaultCurrency()
		if q.currency != "" {
			cur = domain.ParseCurrency(q.currency)
			if cur == domain.CurrencyUnknown {
				return sq, fmt.Errorf("moneda %q inválida", q.currency)
			}
		}
		max := q.priceMax
		if max == 0 {
			max = 999_999_999
		}
		sq.Price = &domain.PriceRange{Min: q.priceMin, Max: max, Currency: cur}
	}
	return sq, sq.Validate()
}

// querySource elige la fuente: la pedida, la dueña de la URL o la de
// por defecto.
func querySource(cat ports.SourceCatalog, id, rawURL string) (ports.Source, error) {
	if id != "" {
		return cat.Get(domain.SourceID(strings.ToLower(id)))
	}
	if rawURL != "" {
		if src, ok := cat.ByURL(rawURL); ok {
			return src, nil
		}
		return nil, fmt.Errorf("ninguna fuente reconoce la URL %q (ver `portero fuentes`)", rawURL)
	}
	return cat.Default(), nil
}

type globalFlags struct {
	cfg      config.Config
	statsOut string
}

func newRootCmd() *cobra.Command {
	// La CLI aporta por defecto a la web compartida; el entorno y --share
	// lo pueden apagar.
	def := config.Default()
	def.Share = true
	g := &globalFlags{cfg: def.FromEnv()}
	root := &cobra.Command{
		Use:           "portero",
		Short:         "Sigue avisos inmobiliarios: búsquedas, altas, bajas y precios",
		Long:          "portero sigue el mercado inmobiliario: lee avisos de portales con fetchers\nintercambiables, parsers con fallback, crawl con partición por precio, reintentos\ny checkpoints.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	pf := root.PersistentFlags()
	c := &g.cfg
	pf.StringVar(&c.Fetcher.Name, "fetcher", c.Fetcher.Name, "método de descarga: "+strings.Join(app.FetcherNames(), " | ")+" (vacío = el que necesita cada fuente)")
	pf.StringVar(&c.Fetcher.Proxy, "proxy", c.Fetcher.Proxy, "proxy único: http://, https://, socks5:// (usuario:clave@ opcional)")
	pf.StringSliceVar(&c.Fetcher.Proxies, "proxies", c.Fetcher.Proxies, "lista de proxies para rotar (separados por coma)")
	pf.StringVar(&c.Fetcher.ProxyFile, "proxy-file", c.Fetcher.ProxyFile, "archivo con un proxy por línea para rotar")
	pf.DurationVar(&c.Fetcher.ProxyCooldown, "proxy-cooldown", c.Fetcher.ProxyCooldown, "cuánto descansa un proxy bloqueado antes de volver a usarlo")
	pf.StringVar(&c.Fetcher.Profile, "profile", c.Fetcher.Profile, "huella TLS del fetcher http: chrome | firefox | safari")
	pf.DurationVar(&c.Fetcher.Timeout, "timeout", c.Fetcher.Timeout, "timeout por request")
	pf.StringVar(&c.Fetcher.BrowserPath, "browser-path", c.Fetcher.BrowserPath, "ruta a Chrome/Chromium (fetcher browser; vacío = autodetectar)")
	pf.BoolVar(&c.Fetcher.Headless, "headless", c.Fetcher.Headless, "navegador sin ventana (fetcher browser)")
	pf.IntVar(&c.Fetcher.BrowserTabs, "browser-tabs", c.Fetcher.BrowserTabs, "pestañas del pool del fetcher browser")
	pf.DurationVar(&c.Fetcher.ChallengeWait, "challenge-wait", c.Fetcher.ChallengeWait, "cuánto esperar a que el navegador resuelva un challenge")
	pf.StringVar(&c.Fetcher.UserDataDir, "user-data-dir", c.Fetcher.UserDataDir, "perfil persistente del navegador (conserva cookies)")
	pf.DurationVar(&c.DelayMin, "delay-min", c.DelayMin, "espera mínima entre requests")
	pf.DurationVar(&c.DelayMax, "delay-max", c.DelayMax, "espera máxima entre requests")
	pf.IntVar(&c.MaxAttempts, "retries", c.MaxAttempts, "intentos por página (incluye el primero)")
	pf.StringVar(&c.Format, "format", c.Format, "formato de salida: "+strings.Join(app.ExporterNames(), " | "))
	pf.StringVarP(&c.Out, "out", "o", c.Out, "archivo de salida (- = stdout)")
	pf.StringVar(&c.LogLevel, "log-level", c.LogLevel, "debug | info | warn | error")
	pf.StringVar(&c.LogFormat, "log-format", c.LogFormat, "text | json (logs a stderr)")
	pf.StringVar((*string)(&c.Source), "source", string(c.Source), "fuente de avisos (ver 'portero fuentes'; vacío = "+string(app.DefaultSource)+")")
	pf.StringVar(&c.BaseURL, "base-url", c.BaseURL, "URL base de la fuente elegida (para probar contra un sitio local)")
	pf.StringVar(&g.statsOut, "stats-out", "", "escribe un resumen JSON de la corrida (métricas, resultado, error)")
	pf.BoolVar(&c.Share, "share", c.Share, "aportar esta corrida a la web compartida; --share=false para no hacerlo (ver portero contribute)")
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		c.ShareForced = c.Share && pf.Changed("share")
		if c.DelayMin < time.Second {
			fmt.Fprintln(root.ErrOrStderr(), "aviso: --delay-min menor a 1s aumenta el riesgo de bloqueos (429/challenge)")
		}
		return nil
	}
	root.PersistentPostRun = func(cmd *cobra.Command, _ []string) {
		updateNotice(cmd.Context(), root.ErrOrStderr(), cmd.Name(), version, latestRelease)
	}
	root.AddCommand(newSearchCmd(g), newCrawlCmd(g), newDetailCmd(g), newFetchersCmd(), newVersionCmd(), newDoctorCmd(g), newDiffCmd(), newStatsCmd(), newWatchCmd(g), newNotifiersCmd(), newFetchCmd(g), newMigrateCmd(), newCoverageCmd(g), newServeCmd(g), newCompareCmd(g), newUserCmd(), newAlertCmd(), newContributeCmd(g), newLocalAppCmd(g), newSourcesCmd(g))
	return root
}

func newFetchersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "fetchers",
		Short: "Lista los métodos de descarga disponibles",
		Run: func(cmd *cobra.Command, _ []string) {
			for _, n := range app.FetcherNames() {
				fmt.Fprintf(cmd.OutOrStdout(), "%-11s %s\n", n, app.FetcherDescription(n))
			}
		},
	}
}

func newNotifiersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "notifiers",
		Short: "Lista los canales de alerta de watch",
		Run: func(cmd *cobra.Command, _ []string) {
			for _, n := range app.NotifierNames() {
				fmt.Fprintf(cmd.OutOrStdout(), "%-9s %s\n", n, app.NotifierDescription(n))
			}
		},
	}
}

// Los releases fijan la versión con -ldflags. Un binario instalado con
// `go install …@v0.1.0` no pasa por ahí: la toma de la información del
// módulo, para que `portero version` y los aportes no digan "dev".
func init() {
	if version != "dev" {
		return
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	// Un build local trae una pseudo-versión (v0.0.0-fecha-commit) o
	// "+dirty": eso sigue siendo "dev" (más el commit, en `portero version`).
	v := bi.Main.Version
	if v == "" || v == "(devel)" || strings.HasPrefix(v, "v0.0.0-") || strings.Contains(v, "+dirty") {
		return
	}
	version = strings.TrimPrefix(v, "v")
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Muestra la versión",
		Run: func(cmd *cobra.Command, _ []string) {
			v := version
			if bi, ok := debug.ReadBuildInfo(); ok && v == "dev" {
				var suffix strings.Builder
				for _, s := range bi.Settings {
					if s.Key == "vcs.revision" && len(s.Value) >= 7 {
						suffix.WriteString("+" + s.Value[:7])
					}
				}
				v += suffix.String()
			}
			fmt.Fprintln(cmd.OutOrStdout(), "portero", v)
		},
	}
}

// catalog arma las fuentes con la config actual (flags y entorno).
func (g *globalFlags) catalog() (*app.Catalog, error) { return app.NewCatalog(g.cfg) }

// sourceInfos describe las fuentes del catálogo, la de por defecto primero
// (para la web y `portero fuentes`).
func sourceInfos(cat ports.SourceCatalog) []ports.SourceInfo {
	def := cat.Default().Info()
	out := []ports.SourceInfo{def}
	for _, s := range cat.All() {
		if i := s.Info(); i.ID != def.ID {
			out = append(out, i)
		}
	}
	return out
}
