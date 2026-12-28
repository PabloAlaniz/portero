package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func newCoverageCmd(g *globalFlags) *cobra.Command {
	var dbURL string
	cmd := &cobra.Command{
		Use:   "coverage",
		Short: "Plan de cobertura del servidor: unidades que se recorren enteras cada cierto tiempo",
		Long: `Una unidad es una búsqueda (operación × tipo × ubicación) que serve recorre
entera cada "every" (por defecto 7d), con partición por precio si la fuente la admite. El conjunto de
unidades define qué parte de cada fuente queda en la base. Ver examples/coverage.yaml.`,
	}
	cmd.PersistentFlags().StringVar(&dbURL, "db", "", "URL de Postgres (default: "+app.DatabaseURLEnv+")")
	connect := func(ctx context.Context) (*pgstore.DB, error) { return app.ConnectPostgres(ctx, dbURL) }

	var check, verify bool
	seed := &cobra.Command{
		Use:   "seed <coverage.yaml>",
		Short: "Crea o actualiza las unidades del archivo (las existentes conservan su agenda)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := g.catalog()
			if err != nil {
				return err
			}
			units, err := loadCoverageFile(args[0], cat)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if check {
				printUnitPlan(out, cat, units)
				return nil
			}
			if verify {
				return verifyLocations(cmd.Context(), g, out, units)
			}
			d, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer d.Close()
			created := 0
			for _, u := range units {
				c, err := d.SaveUnit(cmd.Context(), u, time.Now())
				if err != nil {
					return err
				}
				if c {
					created++
				}
			}
			fmt.Fprintf(out, "unidades: %d (%d nuevas, %d actualizadas)\n", len(units), created, len(units)-created)
			return nil
		},
	}
	seed.Flags().BoolVar(&check, "check", false, "validar y mostrar las unidades y sus URLs, sin tocar la base")
	seed.Flags().BoolVar(&verify, "verify", false,
		"pedir a la fuente la primera página de una unidad por ubicación (detecta slugs inválidos), sin tocar la base")

	list := &cobra.Command{
		Use:     "list",
		Aliases: []string{"status"},
		Short:   "Lista las unidades con su última vuelta completa y la próxima",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer d.Close()
			units, err := d.Units(cmd.Context())
			if err != nil {
				return err
			}
			printUnits(cmd.OutOrStdout(), units)
			return nil
		},
	}

	run := &cobra.Command{
		Use:   "run <unidad>...",
		Short: "Encola unidades ya, con prioridad (las corre el próximo worker libre de serve)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer d.Close()
			who := os.Getenv("USER")
			for _, k := range args {
				id, ok, err := d.Enqueue(cmd.Context(), k, "cli:"+who, time.Now())
				switch {
				case err != nil:
					return err
				case !ok:
					fmt.Fprintf(cmd.OutOrStdout(), "%s: ya tiene un job en cola o en curso\n", k)
				default:
					fmt.Fprintf(cmd.OutOrStdout(), "%s: job %d encolado\n", k, id)
				}
			}
			return nil
		},
	}

	setEnabled := func(use, short string, enabled bool) *cobra.Command {
		return &cobra.Command{
			Use: use + " <unidad>...", Short: short, Args: cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				d, err := connect(cmd.Context())
				if err != nil {
					return err
				}
				defer d.Close()
				for _, k := range args {
					if err := d.SetEnabled(cmd.Context(), k, enabled); err != nil {
						return err
					}
				}
				return nil
			},
		}
	}

	jobs := &cobra.Command{
		Use:   "jobs",
		Short: "Muestra la cola y los últimos jobs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer d.Close()
			js, err := d.Jobs(cmd.Context(), 30)
			if err != nil {
				return err
			}
			printJobs(cmd.OutOrStdout(), js)
			return nil
		},
	}

	cmd.AddCommand(seed, list, run, jobs,
		setEnabled("pause", "Pausa unidades (el scheduler no las encola)", false),
		setEnabled("resume", "Reactiva unidades pausadas", true))
	return cmd
}

func printUnitPlan(w io.Writer, cat ports.SourceCatalog, units []domain.CoverageUnit) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "unidad\tmodo\tcada\tURL")
	for _, u := range units {
		url, err := searchURL(cat, u.Query)
		if err != nil {
			url = "error: " + err.Error()
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", u.Key, modeLabel(u), fmtEvery(u.Every), url)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "\n%d unidades\n", len(units))
}

func printUnits(w io.Writer, units []domain.CoverageUnit) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "unidad\tmodo\testado\tcada\túltima completa\tavisos\tpróxima\tfallas")
	for _, u := range units {
		state := "activa"
		switch {
		case !u.Enabled:
			state = "pausada"
		case u.OpenRunID != 0:
			state = "a medias"
		}
		last := "-"
		if u.LastCompleteAt != nil {
			last = u.LastCompleteAt.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%d\n", u.Key, modeLabel(u), state, fmtEvery(u.Every), last,
			u.LastCompleteListings, u.NextRunAt.Local().Format("2006-01-02 15:04"), u.Failures)
	}
	_ = tw.Flush()
}

func printJobs(w io.Writer, js []domain.Job) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "job\tunidad\testado\tintento\tpáginas\tavisos\tbajas\tinicio\terror")
	for _, j := range js {
		var pages, ls, del int
		if j.Result != nil {
			pages, ls, del = j.Result.Pages, j.Result.Listings, j.Result.Delisted
		}
		start := "-"
		if j.StartedAt != nil {
			start = j.StartedAt.Local().Format("01-02 15:04")
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%d\t%d\t%d\t%s\t%s\n", j.ID, j.UnitKey, j.Status, j.Attempts, pages, ls, del, start, j.Error)
	}
	_ = tw.Flush()
}

// modeLabel es el modo de la unidad, con "+vistas" si las mide.
func modeLabel(u domain.CoverageUnit) string {
	if u.Views {
		return string(u.Mode) + "+vistas"
	}
	return string(u.Mode)
}

func fmtEvery(d time.Duration) string {
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	return d.String()
}

// verifyLocations pide la primera página de una unidad por ubicación y
// muestra el total de avisos o el error. Un slug inválido hace que la fuente
// redirija a otra búsqueda o dé 404: así se detecta antes de sembrar.
func verifyLocations(ctx context.Context, g *globalFlags, w io.Writer, units []domain.CoverageUnit) error {
	a, err := app.New(g.cfg, nil)
	if err != nil {
		return err
	}
	defer a.Close()
	seen := map[string]bool{}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ubicación\tbúsqueda probada\tavisos\testado")
	var bad []string
	checked := 0
	for _, u := range units {
		loc := u.Query.Location
		if u.Query.Native != "" {
			loc = u.Query.Native
		}
		if seen[loc] {
			continue
		}
		seen[loc] = true
		checked++
		res, err := usecase.NewSearchListings(a.Deps, &exporter.Memory{}).Execute(ctx, usecase.SearchInput{Query: u.Query, Pages: 1})
		state := "ok"
		switch {
		case ctx.Err() != nil:
			_ = tw.Flush()
			return ctx.Err()
		case err != nil:
			state, bad = "ERROR: "+err.Error(), append(bad, loc)
		case res.Pages == 0:
			state, bad = "ERROR: sin páginas", append(bad, loc)
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", loc, u.Key, res.Paging.Total, state)
		_ = tw.Flush()
	}
	fmt.Fprintf(w, "\n%d ubicaciones probadas, %d con error\n", checked, len(bad))
	if len(bad) > 0 {
		return fmt.Errorf("ubicaciones inválidas o sin respuesta: %s", strings.Join(bad, ", "))
	}
	return nil
}
