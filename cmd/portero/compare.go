package main

import (
	"encoding/csv"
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
	"github.com/pabloalaniz/portero/internal/usecase"
)

type compareFlags struct {
	db           string
	radius       string
	roomsDelta   int
	areaTol      float64
	anyType      bool
	delisted     bool
	fetchDetails bool
	noFetch      bool
	save         bool
	user         string
	format       string
}

func newCompareCmd(g *globalFlags) *cobra.Command {
	var f compareFlags
	cmd := &cobra.Command{
		Use:   "compare <url|id>",
		Short: "Compara un aviso con los similares de su zona (precio/m², expensas, vistas, cambios)",
		Long: `Lee la ficha del aviso y lo pone frente a los avisos parecidos guardados en
Postgres dentro del radio: misma operación y tipo, ambientes y superficie
parecidos. Muestra en qué percentil queda en precio, precio por m²,
expensas, vistas por día y días publicado, cuántos competidores subieron o
bajaron el precio y conclusiones.

Los competidores salen de la base: la zona tiene que estar en la cobertura
(portero coverage). Con --fetch-details se leen en el momento las fichas de
los competidores sin vistas recientes (unos segundos cada una). Con --save
la comparación queda guardada para el usuario y la sigue portero serve
(relee las fichas del grupo cada día).`,
		Example: `  portero compare /propiedades/clasificado/...-60024910.html
  portero compare 60024910 --radius 1.5km --rooms-delta 0 --area-tol 0.2 --fetch-details
  portero compare 60024910 --format csv > competencia.csv
  portero compare 60024910 --save --user vos@ejemplo.com`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runCompare(cmd, g, f, args[0]) },
	}
	def := domain.DefaultCompareCriteria()
	fl := cmd.Flags()
	fl.StringVar(&f.db, "db", "", "URL de Postgres (default: "+app.DatabaseURLEnv+")")
	fl.StringVar(&f.radius, "radius", strconv.Itoa(def.RadiusM/1000)+"km", "radio alrededor del aviso (1500m, 2km)")
	fl.IntVar(&f.roomsDelta, "rooms-delta", def.RoomsDelta, "ambientes ± este valor (-1 = sin filtrar)")
	fl.Float64Var(&f.areaTol, "area-tol", def.AreaTolPct, "superficie ± esta fracción (0.3 = ±30 %; 0 = sin filtrar)")
	fl.BoolVar(&f.anyType, "any-type", false, "incluir otros tipos de propiedad")
	fl.BoolVar(&f.delisted, "include-delisted", false, "incluir los avisos dados de baja de la zona")
	fl.BoolVar(&f.fetchDetails, "fetch-details", false, "leer ya las fichas de los competidores sin vistas recientes")
	fl.BoolVar(&f.noFetch, "no-fetch", false, "no leer la ficha del aviso: usar lo guardado en la base")
	fl.BoolVar(&f.save, "save", false, "guardar la comparación (la sigue portero serve); requiere --user")
	fl.StringVar(&f.user, "user", "", "email del usuario dueño de la comparación guardada")
	fl.StringVar(&f.format, "format", "table", "salida: table, csv o json")
	return cmd
}

// parseRadius acepta "2km", "1,5 km", "1500m" o un número de km.
func parseRadius(s string) (int, error) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	s = strings.Replace(s, ",", ".", 1)
	mult := 1000.0
	switch {
	case strings.HasSuffix(s, "km"):
		s = strings.TrimSuffix(s, "km")
	case strings.HasSuffix(s, "m"):
		s, mult = strings.TrimSuffix(s, "m"), 1
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("radio inválido %q (usá 2km o 1500m)", s)
	}
	return int(v * mult), nil
}

func runCompare(cmd *cobra.Command, g *globalFlags, f compareFlags, listing string) error {
	ctx := cmd.Context()
	switch f.format {
	case "table", "csv", "json":
	default:
		return fmt.Errorf("formato desconocido %q: table, csv o json", f.format)
	}
	if f.save && f.user == "" {
		return errors.New("--save necesita --user (el email del dueño de la comparación)")
	}
	radius, err := parseRadius(f.radius)
	if err != nil {
		return err
	}
	crit := domain.CompareCriteria{
		RadiusM: radius, RoomsDelta: f.roomsDelta, AreaTolPct: f.areaTol, AnyType: f.anyType, IncludeDelisted: f.delisted,
	}
	if err := crit.Validate(); err != nil {
		return err
	}
	db, err := app.ConnectPostgres(ctx, f.db)
	if err != nil {
		return err
	}
	defer db.Close()
	a, err := app.New(g.cfg, nil)
	if err != nil {
		return err
	}
	defer a.Close()
	uc := usecase.NewCompare(a.Deps, db)
	req := usecase.CompareRequest{Listing: listing, Criteria: crit, SkipFetch: f.noFetch}
	stderr := cmd.ErrOrStderr()

	if f.save {
		u, _, ok, err := db.UserByEmail(ctx, f.user)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("no existe el usuario %s (portero user add)", f.user)
		}
		req.UserID, req.QueueDetails = u.ID, true
		res, err := uc.Create(ctx, req)
		if err != nil {
			return err
		}
		warnFetch(stderr, res.FetchErr)
		fmt.Fprintf(stderr, "comparación %d guardada: %d competidores, %d fichas pedidas (las lee portero serve)\n",
			res.Comparison.ID, res.Comparison.Members, res.Queued)
		v, err := uc.Get(ctx, u.ID, res.Comparison.ID)
		if err != nil {
			return err
		}
		return writeComparison(cmd.OutOrStdout(), f.format, v)
	}

	opts := usecase.PreviewOptions{FetchDetails: f.fetchDetails}
	if f.fetchDetails {
		opts.Progress = func(done, total int, id string, err error) {
			status := "ok"
			if err != nil {
				status = err.Error()
			}
			fmt.Fprintf(stderr, "ficha %d/%d %s: %s\n", done, total, id, status)
		}
	}
	v, res, err := uc.Preview(ctx, req, opts)
	if err != nil {
		return err
	}
	warnFetch(stderr, res.FetchErr)
	return writeComparison(cmd.OutOrStdout(), f.format, v)
}

func warnFetch(w io.Writer, err error) {
	if err != nil {
		fmt.Fprintf(w, "aviso: no se pudieron leer todas las fichas (%v); se usa lo guardado\n", err)
	}
}

func writeComparison(w io.Writer, format string, v usecase.ComparisonView) error {
	switch format {
	case "json":
		return writeJSON(w, map[string]any{
			"target": v.Target, "criteria": v.Comparison.Criteria, "summary": v.Summary,
			"competitors": v.Members, "target_changes": v.TargetChanges,
		})
	case "csv":
		return writeComparisonCSV(w, v)
	}
	return writeComparisonTable(w, v)
}

func fmtF(v float64, dec int) string {
	if v == 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'f', dec, 64)
}

func fmtIntp(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func writeComparisonCSV(w io.Writer, v usecase.ComparisonView) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"rol", "id", "titulo", "tipo", "barrio", "distancia_m", "moneda", "precio", "m2", "precio_m2", "ambientes",
		"expensas", "vistas", "vistas_dia", "dias_publicado", "ultimo_cambio_pct", "ultimo_cambio_fecha", "baja", "url",
	})
	row := func(role string, c domain.Comparable) []string {
		r := c.Row
		vpd := ""
		if x, ok := r.ViewsPerDay(); ok {
			vpd = strconv.FormatFloat(x, 'f', 2, 64)
		}
		var pct, at, baja string
		if ch := c.LastChange(); ch != nil {
			pct, at = strconv.FormatFloat(ch.Pct(), 'f', 2, 64), ch.At.Format(time.RFC3339)
		}
		if r.DelistedAt != nil {
			baja = r.DelistedAt.Format(time.RFC3339)
		}
		return []string{
			role, r.ID, r.Title, r.PropertyType, r.Neighborhood, fmtF(c.DistanceM, 0), string(r.Currency),
			fmtF(r.Price, -1), fmtF(r.AreaM2, -1), fmtF(r.PricePerM2, 0), strconv.Itoa(r.Rooms), fmtF(r.Expenses, -1),
			fmtIntp(r.Views), vpd, fmtIntp(r.DaysOnline), pct, at, baja, r.URL,
		}
	}
	_ = cw.Write(row("aviso", domain.Comparable{Row: v.Target.Row, Changes: v.TargetChanges}))
	for _, m := range v.Members {
		_ = cw.Write(row("competidor", m))
	}
	cw.Flush()
	return cw.Error()
}

func writeComparisonTable(w io.Writer, v usecase.ComparisonView) error {
	t, s := v.Target.Row, v.Summary
	fmt.Fprintf(w, "%s\n%s · %s · %s\n", t.Title, t.Neighborhood, t.PropertyType, t.URL)
	fmt.Fprintf(w, "Competencia: %s · %d activos en %s\n\n", v.Comparison.Criteria.Summary(), s.Count, s.Currency)

	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "\tEste aviso\tp25\tMediana\tp75\tPercentil\tN\t")
	for _, m := range s.Metrics {
		f := func(x float64) string {
			if m.Unit != "" {
				return domain.FormatMoney(x, domain.Currency(m.Unit))
			}
			return strings.Replace(strconv.FormatFloat(x, 'f', 1, 64), ".", ",", 1)
		}
		target, rank := "–", "–"
		if m.HasTarget {
			target = f(m.Target)
			if m.Valid() {
				rank = strconv.Itoa(int(m.Rank + 0.5))
			}
		}
		if !m.Valid() {
			fmt.Fprintf(tw, "%s\t%s\t–\t–\t–\t%s\t0\t\n", m.Label, target, rank)
			continue
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t\n", m.Label, target, f(m.P25), f(m.P50), f(m.P75), rank, m.N)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w, "\nConclusiones:")
	for _, line := range s.Insights {
		fmt.Fprintf(w, "  - %s\n", line)
	}
	fmt.Fprintln(w)

	tw = tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDIST.\tPRECIO\tM²\tPRECIO/M²\tAMB.\tEXPENSAS\tVISTAS/DÍA\tDÍAS\tÚLT. CAMBIO\tTÍTULO")
	for _, m := range v.Members {
		r := m.Row
		vpd, chg := "–", "–"
		if x, ok := r.ViewsPerDay(); ok {
			vpd = strings.Replace(strconv.FormatFloat(x, 'f', 1, 64), ".", ",", 1)
		}
		if c := m.LastChange(); c != nil {
			chg = strings.Replace(fmt.Sprintf("%+.1f%% %s", c.Pct(), c.At.Local().Format("02/01")), ".", ",", 1)
		}
		title := r.Title
		if r.DelistedAt != nil {
			title = "[baja] " + title
		}
		if rs := []rune(title); len(rs) > 50 {
			title = string(rs[:49]) + "…"
		}
		days := "–"
		if r.DaysOnline != nil {
			days = strconv.Itoa(*r.DaysOnline)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n", r.ID, domain.FormatDistance(m.DistanceM),
			domain.FormatMoney(r.Price, r.Currency), fmtF(r.AreaM2, 0), fmtF(r.PricePerM2, 0), r.Rooms,
			domain.FormatMoney(r.Expenses, r.ExpensesCur), vpd, days, chg, title)
	}
	if len(v.Members) == 0 {
		fmt.Fprintln(tw, "(sin competidores con estos criterios)")
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if v.Pending > 0 {
		fmt.Fprintf(w, "\n%d fichas en cola para medir vistas (las lee portero serve).\n", v.Pending)
	}
	return nil
}
