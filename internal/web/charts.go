package web

import (
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// chartSpec es lo que app.js dibuja con Chart.js (va en data-chart).
type chartSpec struct {
	Title  string         `json:"title"`
	Labels []string       `json:"labels"`
	Format string         `json:"format"` // "money" | "int"
	Prefix string         `json:"prefix,omitempty"`
	Sets   []chartDataset `json:"datasets"`
}

// chartDataset es una serie. Style: "line", "step", "band-low", "band-high"
// (rellena hasta la serie anterior) o "bar". Color: "accent", "muted",
// "down", "up". Los valores nil son huecos.
type chartDataset struct {
	Label  string     `json:"label"`
	Values []*float64 `json:"values"`
	Style  string     `json:"style"`
	Color  string     `json:"color"`
}

func val(v float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return &v
}

// seriesCharts arma los gráficos de evolución semanal de un filtro.
func seriesCharts(s domain.Series) []chartSpec {
	pts := s.WithData()
	if len(pts) < 2 {
		return nil
	}
	labels := make([]string, len(pts))
	var p25, p50, p75, m2, count, news, gone []*float64
	for i, p := range pts {
		labels[i] = p.Week.Format("02/01")
		has := p.Count > 0
		p25 = append(p25, val(p.PriceP25, has))
		p50 = append(p50, val(p.PriceP50, has))
		p75 = append(p75, val(p.PriceP75, has))
		m2 = append(m2, val(p.M2P50, has && p.M2P50 > 0))
		count = append(count, val(float64(p.Count), true))
		news = append(news, val(float64(p.New), true))
		gone = append(gone, val(float64(p.Delisted), true))
	}
	cur := string(s.Currency)
	return []chartSpec{
		{Title: "Precio mediano (" + cur + ")", Labels: labels, Format: "money", Prefix: cur, Sets: []chartDataset{
			{Label: "p25", Values: p25, Style: "band-low", Color: "accent"},
			{Label: "p75", Values: p75, Style: "band-high", Color: "accent"},
			{Label: "Mediana", Values: p50, Style: "line", Color: "accent"},
		}},
		{Title: "Precio por m² mediano (" + cur + ")", Labels: labels, Format: "money", Prefix: cur, Sets: []chartDataset{
			{Label: "Mediana " + cur + "/m²", Values: m2, Style: "line", Color: "accent"},
		}},
		{Title: "Avisos activos, nuevos y bajas", Labels: labels, Format: "int", Sets: []chartDataset{
			{Label: "Activos", Values: count, Style: "line", Color: "muted"},
			{Label: "Nuevos", Values: news, Style: "bar", Color: "down"},
			{Label: "Bajas", Values: gone, Style: "bar", Color: "up"},
		}},
	}
}

// historyCharts arma los gráficos del historial de un aviso: una serie
// escalonada por concepto y moneda, extendida hasta hoy (o la baja).
func historyCharts(hist []domain.PricePoint, end time.Time) []chartSpec {
	type acc struct {
		label  string
		labels []string
		values []*float64
	}
	byKey := map[string]*acc{}
	var order []string
	for _, p := range hist {
		key := p.Kind + " " + string(p.Currency)
		a, ok := byKey[key]
		if !ok {
			label := "Precio " + string(p.Currency)
			if p.Kind == "expenses" {
				label = "Expensas " + string(p.Currency)
			}
			a = &acc{label: label}
			byKey[key] = a
			order = append(order, key)
		}
		a.labels = append(a.labels, p.At.Local().Format("02/01/06"))
		a.values = append(a.values, val(p.Amount, true))
	}
	var out []chartSpec
	for _, k := range order {
		a := byKey[k]
		if len(a.values) < 2 {
			continue // un solo punto: el gráfico no dice nada todavía
		}
		a.labels = append(a.labels, end.Local().Format("02/01/06"))
		a.values = append(a.values, a.values[len(a.values)-1])
		out = append(out, chartSpec{Title: a.label, Labels: a.labels, Format: "money", Sets: []chartDataset{
			{Label: a.label, Values: a.values, Style: "step", Color: "accent"},
		}})
	}
	return out
}

// viewsChart: vistas acumuladas de un aviso por medición (desde la segunda).
func viewsChart(pts []domain.ViewPoint) *chartSpec {
	if len(pts) < 2 {
		return nil
	}
	spec := &chartSpec{Title: "Vistas acumuladas", Format: "int"}
	vals := make([]*float64, len(pts))
	for i, p := range pts {
		spec.Labels = append(spec.Labels, p.At.Local().Format("02/01/06"))
		vals[i] = val(float64(p.Views), true)
	}
	spec.Sets = []chartDataset{{Label: "Vistas", Values: vals, Style: "line", Color: "accent"}}
	return spec
}
