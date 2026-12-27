package web

import (
	"slices"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- gráficos ---------------------------------------------------------------

// scatterSpec es un gráfico de dispersión (app.js lo dibuja si Kind = "scatter").
type scatterSpec struct {
	Kind   string       `json:"kind"`
	Title  string       `json:"title"`
	XLabel string       `json:"x_label"`
	YLabel string       `json:"y_label"`
	Prefix string       `json:"prefix,omitempty"`
	Sets   []scatterSet `json:"datasets"`
}

type scatterSet struct {
	Label  string         `json:"label"`
	Color  string         `json:"color"`
	Radius int            `json:"radius"`
	Points []scatterPoint `json:"points"`
}

type scatterPoint struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Label string  `json:"label"`
}

// compareChartsData son los gráficos de una comparación.
type compareChartsData struct {
	Scatter *scatterSpec
	PriceM2 *chartSpec // precio/m² mediano del grupo por semana vs el aviso
	Moves   *chartSpec // bajas y subas de precio del grupo por semana
	Views   *chartSpec // vistas acumuladas del aviso vs la mediana del grupo
}

const compareWeeks = 26

func compareCharts(v usecase.ComparisonView, now time.Time) compareChartsData {
	// Semanas (lunes UTC) hasta hoy; la última es "ahora".
	end := now.UTC()
	start := end.Add(-time.Duration(compareWeeks) * 7 * 24 * time.Hour)
	var weeks []time.Time
	for w := start; !w.After(end); w = w.Add(7 * 24 * time.Hour) {
		weeks = append(weeks, w)
	}
	weeks[len(weeks)-1] = end
	labels := make([]string, len(weeks))
	for i, w := range weeks {
		labels[i] = w.Local().Format("02/01")
	}
	return compareChartsData{
		Scatter: scatterChart(v),
		PriceM2: priceM2Chart(v, weeks, labels),
		Moves:   movesChart(v, weeks, labels),
		Views:   viewsCompareChart(v),
	}
}

// scatterChart: superficie vs precio de los competidores activos en la
// moneda del aviso, con el aviso resaltado.
func scatterChart(v usecase.ComparisonView) *scatterSpec {
	t := v.Target.Row
	cur := string(t.Currency)
	comp := scatterSet{Label: "Competidores", Color: "muted", Radius: 4}
	for _, m := range v.Members {
		r := m.Row
		if r.DelistedAt == nil && r.Currency == t.Currency && r.Price > 0 && r.AreaM2 > 0 {
			comp.Points = append(comp.Points, scatterPoint{X: r.AreaM2, Y: r.Price, Label: r.Title})
		}
	}
	if len(comp.Points) == 0 || t.AreaM2 <= 0 || t.Price <= 0 {
		return nil
	}
	me := scatterSet{
		Label: "Este aviso", Color: "accent", Radius: 7,
		Points: []scatterPoint{{X: t.AreaM2, Y: t.Price, Label: t.Title}},
	}
	return &scatterSpec{
		Kind: "scatter", Title: "Superficie y precio (" + cur + ")", XLabel: "m²", YLabel: "Precio", Prefix: cur,
		Sets: []scatterSet{comp, me},
	}
}

// priceM2Chart: precio por m² del aviso y mediana del grupo al cierre de
// cada semana, reconstruidos con los cambios observados.
func priceM2Chart(v usecase.ComparisonView, weeks []time.Time, labels []string) *chartSpec {
	t := v.Target.Row
	cur := string(t.Currency)
	var med, tgt []*float64
	points := 0
	for _, w := range weeks {
		var xs []float64
		for _, m := range v.Members {
			if m.Row.Currency != t.Currency || m.Row.AreaM2 <= 0 {
				continue
			}
			if p, ok := domain.PriceAt(m.Row, m.Changes, w); ok {
				xs = append(xs, p/m.Row.AreaM2)
			}
		}
		if len(xs) >= 3 {
			med = append(med, val(domain.Quantile(xs, 0.5), true))
			points++
		} else {
			med = append(med, nil)
		}
		p, ok := domain.PriceAt(t, v.TargetChanges, w)
		tgt = append(tgt, val(p/max(t.AreaM2, 1), ok && t.AreaM2 > 0))
	}
	if points < 2 {
		return nil
	}
	return &chartSpec{
		Title:  "Precio por m²: este aviso vs la mediana del grupo (" + cur + ")",
		Labels: labels, Format: "money", Prefix: cur, Sets: []chartDataset{
			{Label: "Mediana del grupo", Values: med, Style: "line", Color: "muted"},
			{Label: "Este aviso", Values: tgt, Style: "step", Color: "accent"},
		},
	}
}

// movesChart: bajas y subas de precio de los competidores por semana.
func movesChart(v usecase.ComparisonView, weeks []time.Time, labels []string) *chartSpec {
	start, end := weeks[0], weeks[len(weeks)-1]
	drops := make([]float64, len(weeks))
	rises := make([]float64, len(weeks))
	moves := 0
	for _, m := range v.Members {
		for _, c := range m.Changes {
			if c.Kind != "price" || c.At.Before(start) || c.At.After(end) {
				continue
			}
			i := min(int(c.At.Sub(start)/(7*24*time.Hour)), len(weeks)-1)
			if c.Current < c.Previous {
				drops[i]++
			} else {
				rises[i]++
			}
			moves++
		}
	}
	if moves == 0 {
		return nil
	}
	ptrs := func(xs []float64) []*float64 {
		out := make([]*float64, len(xs))
		for i, x := range xs {
			out[i] = val(x, true)
		}
		return out
	}
	return &chartSpec{
		Title: "Cambios de precio de los competidores por semana", Labels: labels, Format: "int",
		Sets: []chartDataset{
			{Label: "Bajas", Values: ptrs(drops), Style: "bar", Color: "down"},
			{Label: "Subas", Values: ptrs(rises), Style: "bar", Color: "up"},
		},
	}
}

// viewsCompareChart: vistas por día publicado del aviso y la mediana del
// grupo, por día de medición.
func viewsCompareChart(v usecase.ComparisonView) *chartSpec {
	type day = string
	perDay := func(p domain.ViewPoint) (float64, bool) {
		if p.DaysOnline == nil {
			return 0, false
		}
		return float64(p.Views) / float64(max(*p.DaysOnline, 1)), true
	}
	days := map[day]bool{}
	group := map[day][]float64{}
	target := map[day]float64{}
	for id, pts := range v.Views {
		for _, p := range pts {
			x, ok := perDay(p)
			if !ok {
				continue
			}
			k := p.At.UTC().Format(time.DateOnly)
			if id == v.Target.Row.ID {
				target[k] = x
				days[k] = true
			} else {
				group[k] = append(group[k], x)
			}
		}
	}
	for k, xs := range group {
		if len(xs) >= 3 {
			days[k] = true
		}
	}
	if len(days) < 2 {
		return nil
	}
	keys := make([]string, 0, len(days))
	for k := range days {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	spec := &chartSpec{Title: "Vistas por día publicado: este aviso vs la mediana del grupo", Format: "int"}
	var med, tgt []*float64
	for _, k := range keys {
		t, _ := time.Parse(time.DateOnly, k)
		spec.Labels = append(spec.Labels, t.Format("02/01"))
		if xs := group[k]; len(xs) >= 3 {
			med = append(med, val(domain.Quantile(xs, 0.5), true))
		} else {
			med = append(med, nil)
		}
		x, ok := target[k]
		tgt = append(tgt, val(x, ok))
	}
	spec.Sets = []chartDataset{
		{Label: "Mediana del grupo", Values: med, Style: "line", Color: "muted"},
		{Label: "Este aviso", Values: tgt, Style: "line", Color: "accent"},
	}
	return spec
}
