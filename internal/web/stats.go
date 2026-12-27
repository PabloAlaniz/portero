package web

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// statsLocation es la ubicación de los conteos (solo CABA, por ahora).
const statsLocation = "capital-federal"

// statsSource es la fuente de los conteos: la pedida con ?fuente= si está
// registrada, o la primera (la de por defecto). Cada fuente informa su
// propio total y no se mezclan.
func (s *Server) statsSource(q interface{ Get(string) string }) ports.SourceInfo {
	want := domain.SourceID(q.Get("fuente"))
	for _, i := range s.d.Sources {
		if i.ID == want {
			return i
		}
	}
	if len(s.d.Sources) > 0 {
		return s.d.Sources[0]
	}
	return ports.SourceInfo{}
}

// statsOperations es el orden fijo de las operaciones en los gráficos (y de
// sus colores: el color sigue a la operación, no a su posición).
var statsOperations = []struct {
	Op    domain.Operation
	Label string
	Color string
}{
	{domain.OperationSale, "Venta", "s1"},
	{domain.OperationRent, "Alquiler permanente", "s2"},
	{domain.OperationTempRent, "Alquiler temporario", "s3"},
}

// roomGroups son los grupos de "precio por ambientes".
var roomGroups = []struct {
	Label string
	Range domain.RoomsRange
	Color string
}{
	{"1 ambiente", domain.RoomsRange{Min: 1, Max: 1}, "s1"},
	{"2 ambientes", domain.RoomsRange{Min: 2, Max: 2}, "s2"},
	{"3 ambientes", domain.RoomsRange{Min: 3, Max: 3}, "s3"},
	{"4 o más", domain.RoomsRange{Min: 4}, "s4"},
}

type countRow struct {
	Type  string
	Cells []countCell // en el orden de statsOperations
}

type countCell struct {
	Total     int
	Change7d  float64
	Has7d     bool
	Change30d float64
	Has30d    bool
}

type roomStat struct {
	Label string
	Stats domain.FilterStats
	Has   bool
}

type statsData struct {
	// Conteos de CABA según una fuente (con más de una, se elige).
	Source      ports.SourceInfo
	Sources     []ports.SourceInfo
	Types       []string // tipos con conteos (slugs)
	Type        string
	Days        int // 0 = todo
	CountChart  *chartSpec
	CountDays   int // días con conteo en el período
	CountRows   []countRow
	CountLabels []string
	LastCount   time.Time
	// Alquileres en USD vs ARS.
	USDPct      float64
	HasUSD      bool
	ShareBase   int
	ShareChart  *chartSpec
	ShareWeeks  int
	Covered     int // barrios con crawl completo (alquiler)
	CoveredSale int
	// Precio por ambientes.
	RoomsOp    domain.Operation
	RoomsCur   domain.Currency
	Rooms      []roomStat
	RoomsChart *chartSpec
	// Los más vistos (misma operación que precio por ambientes).
	TopViewed     []domain.ListingRow
	TopViewedBase int
}

// typeLabel muestra un slug de tipo ("oficinas-comerciales" → "Oficinas").
func typeLabel(slug string) string {
	s := strings.TrimSuffix(slug, "-comerciales")
	s = strings.ReplaceAll(s, "-", " ")
	if s == "ph" {
		return "PH"
	}
	if s == "" {
		return slug
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (s *Server) statsPage(w http.ResponseWriter, r *http.Request) {
	ctx, q, now := r.Context(), r.URL.Query(), s.d.Clock.Now()
	d := statsData{Type: q.Get("tipo"), Days: intParam(q, "periodo", 90, 0, 3650)}
	if d.Days != 0 && d.Days != 365 {
		d.Days = 90
	}

	// --- Conteos ---
	d.Source, d.Sources = s.statsSource(q), s.d.Sources
	latest, err := s.d.Listings.LatestCounts(ctx, d.Source.ID, statsLocation, now)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	byType := map[string]*countRow{}
	for _, c := range latest {
		row, ok := byType[c.PropertyType]
		if !ok {
			row = &countRow{Type: c.PropertyType, Cells: make([]countCell, len(statsOperations))}
			byType[c.PropertyType] = row
			d.Types = append(d.Types, c.PropertyType)
		}
		for i, o := range statsOperations {
			if o.Op == c.Operation {
				cell := countCell{Total: c.Total}
				cell.Change7d, cell.Has7d = c.ChangePct(c.Total7d)
				cell.Change30d, cell.Has30d = c.ChangePct(c.Total30d)
				row.Cells[i] = cell
			}
		}
		if c.At.After(d.LastCount) {
			d.LastCount = c.At
		}
	}
	// Departamentos primero; el resto por cantidad de avisos.
	slices.SortStableFunc(d.Types, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "departamentos":
			return -1
		case b == "departamentos":
			return 1
		}
		return sumCells(byType[b].Cells) - sumCells(byType[a].Cells)
	})
	for _, t := range d.Types {
		d.CountRows = append(d.CountRows, *byType[t])
	}
	if !slices.Contains(d.Types, d.Type) {
		d.Type = "departamentos"
		if len(d.Types) > 0 && !slices.Contains(d.Types, d.Type) {
			d.Type = d.Types[0]
		}
	}
	for _, o := range statsOperations {
		d.CountLabels = append(d.CountLabels, o.Label)
	}
	since := time.Time{}
	if d.Days > 0 {
		since = now.AddDate(0, 0, -d.Days)
	}
	series, err := s.d.Listings.CountSeries(ctx, d.Source.ID, statsLocation, d.Type, since)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d.CountChart, d.CountDays = countChart(series)

	// --- Alquileres: pesos o dólares ---
	const shareWeeks = 26
	rentDeptos := domain.ListingFilter{Operation: domain.OperationRent, PropertyTypes: []string{"Departamentos"}}
	share, err := s.d.Listings.CurrencyShare(ctx, rentDeptos, shareWeeks, now)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d.ShareChart, d.ShareWeeks = shareChart(share)
	if n := len(share); n > 0 {
		last := share[n-1]
		d.USDPct, d.HasUSD = last.USDPct()
		d.ShareBase = last.ARS + last.USD
	}
	if d.Covered, err = s.d.Listings.CoveredNeighborhoods(ctx, domain.OperationRent); err != nil {
		s.serverError(w, r, err)
		return
	}
	if d.CoveredSale, err = s.d.Listings.CoveredNeighborhoods(ctx, domain.OperationSale); err != nil {
		s.serverError(w, r, err)
		return
	}

	// --- Precio por ambientes ---
	d.RoomsOp = domain.ParseOperation(q.Get("op"))
	if d.RoomsOp != domain.OperationSale {
		d.RoomsOp = domain.OperationRent
	}
	d.RoomsCur = d.RoomsOp.DefaultCurrency()
	if d.Rooms, d.RoomsChart, err = s.roomsSection(ctx, domain.ListingFilter{Operation: d.RoomsOp, PropertyTypes: []string{"Departamentos"}}, now); err != nil {
		s.serverError(w, r, err)
		return
	}

	// --- Los más vistos ---
	top := domain.ListingFilter{Operation: d.RoomsOp, PropertyTypes: []string{"Departamentos"}}
	if d.TopViewed, d.TopViewedBase, err = s.d.Listings.TopViewed(ctx, top, 10); err != nil {
		s.serverError(w, r, err)
		return
	}

	s.render(w, r, http.StatusOK, "stats", "Mercado inmobiliario de CABA: avisos y precios", d)
}

// roomsSection arma los tiles y el gráfico de "precio por ambientes" de un
// filtro (operación, tipo y, en las páginas por barrio, ubicación), en la
// moneda por defecto de la operación.
func (s *Server) roomsSection(ctx context.Context, base domain.ListingFilter, now time.Time) ([]roomStat, *chartSpec, error) {
	const weeks = 26
	cur := base.Operation.DefaultCurrency()
	var stats []roomStat
	var series []domain.Series
	for _, g := range roomGroups {
		rg := g.Range
		f := base
		f.Rooms = &rg
		st, err := s.d.Listings.FilterStats(ctx, f)
		if err != nil {
			return nil, nil, err
		}
		rs := roomStat{Label: g.Label}
		for _, x := range st {
			if x.Currency == cur {
				rs.Stats, rs.Has = x, true
			}
		}
		stats = append(stats, rs)
		ser, err := s.d.Listings.Series(ctx, f, cur, weeks, now)
		if err != nil {
			return nil, nil, err
		}
		series = append(series, ser)
	}
	return stats, roomsChart(series, cur), nil
}

func sumCells(cs []countCell) int {
	n := 0
	for _, c := range cs {
		n += c.Total
	}
	return n
}

// countChart: una línea por operación, un punto por día. nil con menos de
// dos días (todavía no hay evolución que mostrar).
func countChart(series map[domain.Operation][]domain.CountPoint) (*chartSpec, int) {
	days := map[string]bool{}
	for _, pts := range series {
		for _, p := range pts {
			days[p.At.Format("2006-01-02")] = true
		}
	}
	keys := make([]string, 0, len(days))
	for k := range days {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) < 2 {
		return nil, len(keys)
	}
	idx := map[string]int{}
	labels := make([]string, len(keys))
	for i, k := range keys {
		idx[k] = i
		t, _ := time.Parse("2006-01-02", k)
		labels[i] = t.Format("02/01/06")
	}
	spec := &chartSpec{Title: "Cantidad de avisos", Labels: labels, Format: "int"}
	for _, o := range statsOperations {
		pts := series[o.Op]
		if len(pts) == 0 {
			continue
		}
		vals := make([]*float64, len(keys))
		for _, p := range pts {
			vals[idx[p.At.Format("2006-01-02")]] = val(float64(p.Total), true)
		}
		spec.Sets = append(spec.Sets, chartDataset{Label: o.Label, Values: vals, Style: "line", Color: o.Color})
	}
	return spec, len(keys)
}

// shareChart: % de alquileres publicados en dólares, por semana.
func shareChart(pts []domain.CurrencySharePoint) (*chartSpec, int) {
	first := -1
	for i, p := range pts {
		if p.ARS+p.USD > 0 {
			first = i
			break
		}
	}
	if first < 0 {
		return nil, 0
	}
	pts = pts[first:]
	if len(pts) < 2 {
		return nil, len(pts)
	}
	spec := &chartSpec{Title: "Alquileres publicados en dólares", Format: "pct"}
	vals := make([]*float64, len(pts))
	for i, p := range pts {
		spec.Labels = append(spec.Labels, p.Week.Format("02/01"))
		pct, ok := p.USDPct()
		vals[i] = val(pct, ok)
	}
	spec.Sets = []chartDataset{{Label: "% en USD", Values: vals, Style: "line", Color: "s1"}}
	return spec, len(pts)
}

// roomsChart: mediana semanal por grupo de ambientes.
func roomsChart(series []domain.Series, cur domain.Currency) *chartSpec {
	// Todas las series tienen las mismas semanas: se recorta desde la
	// primera semana con datos en alguna.
	first, n := -1, 0
	for _, s := range series {
		n = max(n, len(s.Points))
		for i, p := range s.Points {
			if p.Count > 0 && (first < 0 || i < first) {
				first = i
				break
			}
		}
	}
	if first < 0 || n-first < 2 {
		return nil
	}
	spec := &chartSpec{Title: "Precio mediano por ambientes (" + string(cur) + ")", Format: "money", Prefix: string(cur)}
	for _, p := range series[0].Points[first:] {
		spec.Labels = append(spec.Labels, p.Week.Format("02/01"))
	}
	for i, s := range series {
		vals := make([]*float64, 0, n-first)
		for _, p := range s.Points[first:] {
			vals = append(vals, val(p.PriceP50, p.Count > 0))
		}
		spec.Sets = append(spec.Sets, chartDataset{Label: roomGroups[i].Label, Values: vals, Style: "line", Color: roomGroups[i].Color})
	}
	return spec
}
