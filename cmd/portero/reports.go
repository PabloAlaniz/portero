package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
)

func newDiffCmd() *cobra.Command {
	var db, since string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Avisos nuevos, dados de baja y cambios de precio en una base SQLite",
		Long: `Sin --since, lista lo que detectó la última corrida registrada: avisos que
aparecieron por primera vez, avisos dados de baja y cambios de precio o
expensas. Con --since, lo mismo por fecha. Las bajas solo se detectan entre corridas completas de la misma
búsqueda.`,
		Example: `  portero diff --db out/portero.db
  portero diff --db out/portero.db --since 7d --json`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := app.OpenSQLite(cmd.Context(), db)
			if err != nil {
				return err
			}
			defer st.Close()
			var ch domain.Changes
			if since == "" {
				id, started, ok, err := st.LastRun(cmd.Context())
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("la base no tiene corridas registradas: usá --since")
				}
				if ch, err = st.ChangesInRun(cmd.Context(), id, started); err != nil {
					return err
				}
			} else {
				from, err := parseSince(since, time.Now())
				if err != nil {
					return err
				}
				if ch, err = st.ChangesSince(cmd.Context(), from); err != nil {
					return err
				}
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), ch)
			}
			printChanges(cmd.OutOrStdout(), ch)
			return nil
		},
	}
	cmd.Flags().StringVar(&db, "db", "", "base SQLite (la de --format sqlite -o)")
	cmd.Flags().StringVar(&since, "since", "", "desde cuándo: 2026-11-01, 24h, 7d (default: última corrida)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "salida JSON")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

// parseSince acepta una fecha (2006-01-02 o RFC3339) o una duración hacia
// atrás ("24h", "7d").
func parseSince(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return time.Time{}, nil
	case strings.HasSuffix(s, "d"):
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	default:
		if d, err := time.ParseDuration(s); err == nil {
			return now.Add(-d), nil
		}
		for _, layout := range []string{time.RFC3339, "2006-01-02"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t, nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("--since %q: usá una fecha (2026-11-01) o una duración (24h, 7d)", s)
}

func printChanges(w io.Writer, ch domain.Changes) {
	if ch.RunID != 0 {
		fmt.Fprintf(w, "Cambios detectados en la corrida #%d (%s)\n", ch.RunID, ch.Since.Local().Format("2006-01-02 15:04"))
	} else {
		fmt.Fprintf(w, "Cambios desde %s\n", ch.Since.Local().Format("2006-01-02 15:04"))
	}
	if ch.Empty() {
		fmt.Fprintln(w, "sin cambios")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	section := func(title string, n int) {
		if n > 0 {
			fmt.Fprintf(tw, "\n%s (%d)\n", title, n)
		}
	}
	section("Nuevos", len(ch.New))
	for _, r := range ch.New {
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", r.ID, money(r.Price, r.Currency), r.Neighborhood, truncate(r.Title, 60))
	}
	section("Cambios de precio", len(ch.PriceChanges))
	for _, c := range ch.PriceChanges {
		kind := ""
		if c.Kind == "expenses" {
			kind = " (expensas)"
		}
		fmt.Fprintf(tw, "  %s\t%s → %s\t%+.1f%%%s\t%s\n", c.ID, money(c.Previous, c.Currency), money(c.Current, c.Currency), c.Pct(), kind, truncate(c.Title, 50))
	}
	section("Dados de baja", len(ch.Delisted))
	for _, r := range ch.Delisted {
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", r.ID, money(r.Price, r.Currency), r.Neighborhood, truncate(r.Title, 60))
	}
	_ = tw.Flush()
}

func newStatsCmd() *cobra.Command {
	var db, op, groupBy, currency, format string
	var fx float64
	var minN int
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Precio por m² (p25, mediana, p75) de los avisos activos de una base SQLite",
		Example: `  portero stats --db out/portero.db --operation venta --group-by barrio,ambientes
  portero stats --db out/portero.db --operation alquiler --currency USD --fx-rate 1200 --format csv
  portero stats --db out/portero.db --group-by mes   # evolución por mes de alta`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			operation := domain.ParseOperation(op)
			if op != "" && operation == domain.OperationUnknown {
				return fmt.Errorf("%w: operación %q", domain.ErrInvalidQuery, op)
			}
			cur := operation.DefaultCurrency()
			if currency != "" {
				cur = domain.ParseCurrency(currency)
			}
			q := domain.MarketQuery{GroupBy: splitList(groupBy), Currency: cur, FXRate: fx, MinSamples: minN}
			if err := q.Validate(); err != nil {
				return err
			}
			st, err := app.OpenSQLite(cmd.Context(), db)
			if err != nil {
				return err
			}
			defer st.Close()
			samples, err := st.MarketSamples(cmd.Context(), operation)
			if err != nil {
				return err
			}
			sum, err := domain.SummarizeMarket(samples, q)
			if err != nil {
				return err
			}
			switch format {
			case "json":
				return writeJSON(cmd.OutOrStdout(), sum)
			case "csv":
				return writeStatsCSV(cmd.OutOrStdout(), q, sum)
			case "table":
				printStats(cmd.OutOrStdout(), q, sum)
				return nil
			}
			return fmt.Errorf("formato %q: table | csv | json", format)
		},
	}
	f := cmd.Flags()
	f.StringVar(&db, "db", "", "base SQLite (la de --format sqlite -o)")
	f.StringVar(&op, "operation", "", "venta | alquiler | alquiler-temporal (vacío = todas)")
	f.StringVar(&groupBy, "group-by", "barrio", "dimensiones separadas por coma: "+strings.Join(domain.GroupDimensions, ", "))
	f.StringVar(&currency, "currency", "", "moneda del resultado: ARS | USD (default: la de la operación)")
	f.Float64Var(&fx, "fx-rate", 0, "pesos por dólar para convertir la otra moneda (0 = descartarla)")
	f.IntVar(&minN, "min", 3, "mínimo de avisos por grupo")
	f.StringVar(&format, "format", "table", "table | csv | json")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

func printStats(w io.Writer, q domain.MarketQuery, sum domain.MarketSummary) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	for _, g := range q.GroupBy {
		fmt.Fprintf(tw, "%s\t", g)
	}
	fmt.Fprintf(tw, "avisos\tp25 %[1]s/m²\tmediana %[1]s/m²\tp75 %[1]s/m²\tprecio mediano\tm² mediana\t\n", q.Currency)
	for _, g := range sum.Groups {
		for _, d := range q.GroupBy {
			fmt.Fprintf(tw, "%s\t", g.Keys[d])
		}
		fmt.Fprintf(tw, "%d\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\t\n", g.N, g.PerM2P25, g.PerM2Median, g.PerM2P75, g.PriceMedian, g.AreaMedianM2)
	}
	_ = tw.Flush()
	if sum.Skipped > 0 {
		fmt.Fprintf(w, "\n%d avisos en otra moneda quedaron afuera (usá --fx-rate para convertirlos)\n", sum.Skipped)
	}
}

func writeStatsCSV(w io.Writer, q domain.MarketQuery, sum domain.MarketSummary) error {
	cw := csv.NewWriter(w)
	header := append(append([]string{}, q.GroupBy...), "n", "currency", "price_m2_p25", "price_m2_median", "price_m2_p75", "price_median", "area_median_m2")
	if err := cw.Write(header); err != nil {
		return err
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	for _, g := range sum.Groups {
		row := make([]string, 0, len(header))
		for _, d := range q.GroupBy {
			row = append(row, g.Keys[d])
		}
		row = append(row, strconv.Itoa(g.N), string(g.Currency), f(g.PerM2P25), f(g.PerM2Median), f(g.PerM2P75), f(g.PriceMedian), f(g.AreaMedianM2))
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func money(v float64, c domain.Currency) string {
	if v <= 0 {
		return "consultar"
	}
	return fmt.Sprintf("%s %s", c, thousands(int64(v)))
}

func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
