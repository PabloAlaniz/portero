package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func newSearchCmd(g *globalFlags) *cobra.Command {
	var q queryFlags
	var pages, details int
	cmd := &cobra.Command{
		Use:   "search",
		Short: "Trae las primeras N páginas de una búsqueda",
		Example: `  portero search --operation alquiler --type departamentos --location palermo --pages 2 --fetcher http --format jsonl
  portero search --url /departamentos-venta-belgrano.html --format csv -o belgrano.csv`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cat, err := g.catalog()
			if err != nil {
				return err
			}
			sq, err := q.build(cat)
			if err != nil {
				return err
			}
			a, err := app.New(g.cfg, nil)
			if err != nil {
				return err
			}
			defer a.Close()
			cr := g.startRun("search", a)
			out, err := a.Exporter(sq.Source, sq.Operation, false)
			if err != nil {
				return err
			}
			track, err := startTracking(cmd.Context(), a, out, sq)
			if err != nil {
				return errors.Join(err, out.Close())
			}
			res, runErr := usecase.NewSearchListings(a.Deps, out).Execute(cmd.Context(), usecase.SearchInput{Query: sq, Pages: pages, Details: details})
			// Completa: recorrió todas las páginas de la búsqueda.
			trackErr := track(runErr == nil && res.Pages >= res.Paging.TotalPages)
			closeErr := errors.Join(trackErr, out.Close())
			a.Logger.Info("búsqueda terminada", "paginas", res.Pages, "avisos", len(res.Listings),
				"total_en_sitio", res.Paging.Total, "paginas_en_sitio", res.Paging.TotalPages)
			summary := searchSummary{Pages: res.Pages, Listings: len(res.Listings), TotalOnSite: res.Paging.Total, PagesOnSite: res.Paging.TotalPages}
			return cr.finish(summary, errors.Join(runErr, closeErr))
		},
	}
	q.bind(cmd)
	cmd.Flags().IntVar(&pages, "pages", 1, "páginas a traer (no más que el tope de la fuente; ver 'portero fuentes')")
	cmd.Flags().IntVar(&details, "details", 0, "cuántas fichas visitar para completar datos (0 = ninguna)")
	return cmd
}

func newCrawlCmd(g *globalFlags) *cobra.Command {
	var q queryFlags
	var in usecase.CrawlInput
	var z zoneFlags
	cmd := &cobra.Command{
		Use:   "crawl",
		Short: "Recorre una búsqueda completa (paginación, partición por precio, dedup, checkpoint)",
		Long: `Recorre una búsqueda completa. Con varias ubicaciones separadas por coma
(--location palermo,belgrano,nunez) recorre una zona después de la otra: cada
una es una corrida aparte, con su propio checkpoint y su propio aporte. En ese
caso -o y --stats-out llevan {location} para escribir un archivo por zona.
Una zona que falla se reintenta después de una espera y, si sigue fallando,
la cola continúa con las demás y el comando termina con error.`,
		Example: `  portero crawl --operation venta --type casas --location nordelta --resume --format jsonl -o casas.jsonl
  portero crawl --location palermo --max-pages-per-search 5 --max-pages 40 --resume
  portero crawl --location palermo,belgrano,nunez --resume --skip-completed -o 'datos/{location}.jsonl'`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			locations := splitLocations(q.location)
			if len(locations) <= 1 || q.url != "" {
				if err := crawlOne(cmd.Context(), g, q, in, z); !errors.Is(err, errSkipped) {
					return err
				}
				return nil
			}
			return crawlZones(cmd.Context(), g, q, in, z, locations)
		},
	}
	q.bind(cmd)
	f := cmd.Flags()
	f.IntVar(&in.MaxPagesPerSearch, "max-pages-per-search", 0, "páginas máximas por sub-búsqueda, más se parte por precio (0 = el tope de la fuente; nunca más que ese)")
	f.BoolVar(&in.SplitByPrice, "split", true, "partir por rango de precio las búsquedas grandes")
	f.IntVar(&in.MaxSplitDepth, "max-split-depth", 30, "profundidad máxima de partición")
	f.IntVar(&in.MaxPages, "max-pages", 0, "tope de páginas en esta corrida (0 = sin tope)")
	f.IntVar(&in.MaxListings, "max-listings", 0, "tope de avisos nuevos en esta corrida (0 = sin tope)")
	f.IntVar(&in.Details, "details", 0, "fichas a visitar para completar datos")
	f.IntVar(&in.MaxConsecutiveChallenges, "max-challenges", 2, "cortar tras N páginas seguidas bloqueadas por el anti-bot")
	f.BoolVar(&z.resume, "resume", false, "guardar checkpoint y reanudar desde donde quedó")
	f.StringVar(&z.resumeKey, "resume-key", "", "nombre del checkpoint (default: derivado de la búsqueda)")
	f.BoolVar(&z.skipCompleted, "skip-completed", false, "con --resume: saltear la búsqueda si su checkpoint dice que ya se recorrió entera")
	f.IntVar(&z.retries, "zone-retries", 1, "con varias ubicaciones: reintentos de una zona que falla antes de seguir con la próxima")
	f.DurationVar(&z.retryWait, "zone-retry-wait", 30*time.Minute, "con varias ubicaciones: espera antes de reintentar una zona")
	return cmd
}

func finishCrawl(a *app.App, s usecase.CrawlStats, runErr, closeErr error) error {
	a.Logger.Info("crawl terminado", "paginas", s.Pages, "avisos_nuevos", s.NewListings, "duplicados", s.Duplicates,
		"particiones", s.Splits, "truncadas", s.Truncated, "reanudado", s.Resumed, "completo", s.Completed)
	return errors.Join(runErr, closeErr)
}

// defaultResumeKey deriva un nombre estable de la búsqueda (checkpoint,
// corridas, unidades de cobertura) a partir de la URL de su primera página,
// que incluye todos los filtros y el orden. Empieza con el id de la fuente
// para que dos fuentes con rutas parecidas no compartan corridas.
func defaultResumeKey(cat ports.SourceCatalog, q domain.SearchQuery) string {
	src, err := cat.Get(q.Source)
	if err != nil {
		return "busqueda"
	}
	u, err := src.SearchURL(q, 1)
	if err != nil {
		return "busqueda"
	}
	pu, err := url.Parse(u)
	if err != nil {
		return "busqueda"
	}
	p := strings.TrimSuffix(pu.Path, path.Ext(pu.Path))
	key := domain.Slugify(strings.ReplaceAll(p+" "+pu.RawQuery, "/", " "))
	if key == "" {
		return "busqueda"
	}
	if q.Native != "" {
		key += "-" + string(q.Sort) // una búsqueda nativa no lleva el orden adentro
	}
	return string(src.Info().ID) + "-" + key
}

func newDetailCmd(g *globalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "detail <id|url>...",
		Short: "Trae la ficha completa de uno o más avisos",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.New(g.cfg, nil)
			if err != nil {
				return err
			}
			defer a.Close()
			cr := g.startRun("detail", a)
			out, err := a.Exporter("", "", false)
			if err != nil {
				return err
			}
			uc := usecase.NewGetListingDetail(a.Deps)
			var errs []error
			for _, arg := range args {
				li, err := uc.Execute(cmd.Context(), arg)
				if err != nil {
					fmt.Fprintf(os.Stderr, "%s: %v\n", arg, err)
					errs = append(errs, err)
					continue
				}
				if err := out.Write(cmd.Context(), li); err != nil {
					errs = append(errs, err)
				}
			}
			return cr.finish(nil, errors.Join(append(errs, out.Close())...))
		},
	}
	return cmd
}
