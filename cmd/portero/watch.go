package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type watchFlags struct {
	config, db, only  string
	interval          time.Duration
	once, check, test bool
	cycles            int
}

func newWatchCmd(g *globalFlags) *cobra.Command {
	var f watchFlags
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Vigila búsquedas guardadas (searches.yaml) y avisa de nuevos, bajas y cambios de precio",
		Long: `Corre las búsquedas de searches.yaml cada cierto intervalo, guarda todo en una
base SQLite y manda una alerta (stdout, webhook, Telegram, Slack) cuando una
búsqueda tiene avisos nuevos, bajas o cambios de precio.

La primera corrida de cada búsqueda es la línea de base: no alerta avisos
nuevos. Las bajas solo se detectan si la búsqueda entra entera en sus páginas
(máximo 5). Ver examples/searches.yaml.`,
		Example: `  portero watch --config searches.yaml --check        # valida y muestra las URLs, sin red
  portero watch --config searches.yaml --test-notify  # manda una alerta de ejemplo
  portero watch --config searches.yaml --once         # un ciclo (para cron)
  portero watch --config searches.yaml                # loop cada "interval"`,
		RunE: func(cmd *cobra.Command, _ []string) error { return runWatch(cmd, g, f) },
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.config, "config", "c", "searches.yaml", "archivo de búsquedas")
	fl.StringVar(&f.db, "db", "", "base SQLite (pisa db del archivo)")
	fl.DurationVar(&f.interval, "interval", 0, "intervalo entre ciclos (pisa interval del archivo)")
	fl.BoolVar(&f.once, "once", false, "un solo ciclo y salir (para cron/systemd timers)")
	fl.IntVar(&f.cycles, "cycles", 0, "cantidad de ciclos (0 = sin fin)")
	fl.StringVar(&f.only, "only", "", "solo estas búsquedas (nombres separados por coma)")
	fl.BoolVar(&f.check, "check", false, "validar el archivo y mostrar las búsquedas sin hacer requests")
	fl.BoolVar(&f.test, "test-notify", false, "mandar una alerta de ejemplo por cada canal y salir")
	return cmd
}

func runWatch(cmd *cobra.Command, g *globalFlags, f watchFlags) error {
	cat, err := g.catalog()
	if err != nil {
		return err
	}
	wc, err := loadWatchFile(f.config, cat)
	if err != nil {
		return err
	}
	if f.db != "" {
		wc.DB = f.db
	}
	if f.interval > 0 {
		wc.Interval = f.interval
	}
	if wc.Searches, err = filterSearches(wc.Searches, f.only); err != nil {
		return err
	}
	cycles := f.cycles
	if f.once {
		cycles = 1
	}
	if cycles != 1 {
		if err := checkWatchInterval(cat, wc); err != nil {
			return err
		}
	}
	stdout := cmd.OutOrStdout()
	notifiers := make([]ports.Notifier, 0, len(wc.Notify))
	for _, n := range wc.Notify {
		nt, err := app.NewNotifier(n.Type, n.Options, stdout)
		if err != nil {
			return err
		}
		notifiers = append(notifiers, nt)
	}
	if len(notifiers) == 0 {
		notifiers = append(notifiers, mustStdout(stdout))
	}
	if f.check {
		printWatchPlan(stdout, cat, wc, notifiers)
		return nil
	}

	a, err := app.New(g.cfg, nil)
	if err != nil {
		return err
	}
	defer a.Close()
	open := func(ctx context.Context, q domain.SearchQuery) (usecase.TrackedStore, error) {
		st, err := sqlitestore.Open(ctx, wc.DB, q.Operation)
		if err != nil {
			return nil, err
		}
		// Con --share cada búsqueda vigilada también se aporta.
		if shared, ok := a.Share(st, q.Source).(usecase.TrackedStore); ok {
			return shared, nil
		}
		return st, nil
	}
	w := usecase.NewWatch(a.Deps, open, notifiers...)
	if f.test {
		return w.TestNotify(cmd.Context(), sampleAlert(a.Deps.Sources.Default(), a.Deps.Clock.Now()))
	}
	cr := g.startRun("watch", a)
	a.Logger.Info("watch", "busquedas", len(wc.Searches), "db", wc.DB, "intervalo", wc.Interval, "canales", len(notifiers))
	var last []usecase.WatchResult
	err = w.Run(cmd.Context(), wc.Searches, usecase.WatchOptions{
		Interval: wc.Interval, Jitter: 0.1, Cycles: cycles,
		OnCycle: func(n int, rs []usecase.WatchResult) {
			last = rs
			a.Logger.Info("ciclo terminado", "ciclo", n, "resumen", cycleSummary(rs))
		},
	})
	return cr.finish(last, err)
}

func mustStdout(w io.Writer) ports.Notifier {
	n, err := app.NewNotifier("stdout", nil, w)
	if err != nil {
		panic(err) // registrado en app: no puede fallar
	}
	return n
}

func filterSearches(all []usecase.WatchSearch, only string) ([]usecase.WatchSearch, error) {
	names := splitList(only)
	if len(names) == 0 {
		return all, nil
	}
	var out []usecase.WatchSearch
	for _, n := range names {
		found := false
		for _, s := range all {
			if s.Name == n {
				out = append(out, s)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("--only: no hay una búsqueda %q", n)
		}
	}
	return out, nil
}

func cycleSummary(rs []usecase.WatchResult) string {
	var ok, failed, alerts int
	for _, r := range rs {
		switch {
		case r.Error != "":
			failed++
		default:
			ok++
		}
		if r.Notified {
			alerts++
		}
	}
	return fmt.Sprintf("%d ok, %d con error, %d alertas", ok, failed, alerts)
}

func printWatchPlan(w io.Writer, cat ports.SourceCatalog, wc watchConfig, ns []ports.Notifier) {
	fmt.Fprintf(w, "db: %s\nintervalo: %s\n", wc.DB, wc.Interval)
	names := make([]string, len(ns))
	for i, n := range ns {
		names[i] = n.Name()
	}
	fmt.Fprintf(w, "canales: %s\n\n", strings.Join(names, ", "))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "búsqueda\tpáginas\talertas\tURL")
	for _, s := range wc.Searches {
		u, err := searchURL(cat, s.Query)
		if err != nil {
			u = "error: " + err.Error()
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", s.Name, s.Pages, rulesSummary(s.Rules), u)
	}
	_ = tw.Flush()
}

func rulesSummary(r domain.AlertRules) string {
	var p []string
	add := func(on bool, s string) {
		if on {
			p = append(p, s)
		}
	}
	add(r.New, "nuevos")
	add(r.Delisted, "bajas")
	add(r.PriceDrops, "bajan")
	add(r.PriceRises, "suben")
	add(r.Expenses, "expensas")
	if r.MinChangePct > 0 {
		p = append(p, fmt.Sprintf("≥%g%%", r.MinChangePct))
	}
	if len(p) == 0 {
		return "ninguna"
	}
	return strings.Join(p, ",")
}

// sampleAlert es la alerta de --test-notify.
func sampleAlert(src ports.Source, now time.Time) domain.Alert {
	base := src.Info().BaseURL
	ref := domain.ListingSummary{
		Source: src.Info().ID, ID: "00000000", URL: base + "/ejemplo-00000000.html",
		Title: "Aviso de ejemplo (prueba de portero watch)", Neighborhood: "Palermo",
		Price: 100_000, Currency: domain.CurrencyUSD, At: now,
	}
	drop := domain.PriceChange{ListingSummary: ref, Kind: "price", Previous: 110_000, Current: 100_000}
	return domain.Alert{
		Search: "prueba", SearchURL: base, At: now,
		Changes: domain.Changes{Since: now, New: []domain.ListingSummary{ref}, PriceChanges: []domain.PriceChange{drop}},
	}
}

// checkWatchInterval aplica el intervalo mínimo de cada fuente vigilada
// (ports.SourcePolicy): ninguna búsqueda se repite más seguido que eso.
func checkWatchInterval(cat ports.SourceCatalog, wc watchConfig) error {
	for _, s := range wc.Searches {
		src, err := cat.Get(s.Query.Source)
		if err != nil {
			return err
		}
		if min := src.Policy().MinWatchInterval; wc.Interval < min {
			return fmt.Errorf("interval %s: el mínimo contra %s es %s", wc.Interval, src.Info().Name, min)
		}
	}
	return nil
}

// searchURL es la URL de la primera página de q en su fuente.
func searchURL(cat ports.SourceCatalog, q domain.SearchQuery) (string, error) {
	src, err := cat.Get(q.Source)
	if err != nil {
		return "", err
	}
	return src.SearchURL(q, 1)
}
