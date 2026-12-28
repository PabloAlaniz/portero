package domain

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidCompare indica criterios de comparación inválidos.
var ErrInvalidCompare = errors.New("criterios de comparación inválidos")

// ErrNoGeo indica que el aviso no tiene coordenadas: no se puede buscar su
// competencia por distancia.
var ErrNoGeo = errors.New("el aviso no tiene ubicación en el mapa")

// Límites del radio de búsqueda de competidores.
const (
	CompareRadiusMin = 200
	CompareRadiusMax = 10_000
	// CompareMaxMembers acota el grupo de competidores (los más cercanos).
	CompareMaxMembers = 300
)

// CompareCriteria define qué avisos cuentan como competencia de otro.
type CompareCriteria struct {
	// RadiusM es el radio en metros alrededor del aviso.
	RadiusM int `json:"radius_m"`
	// RoomsDelta: ambientes ± este valor (negativo = sin filtrar).
	RoomsDelta int `json:"rooms_delta"`
	// AreaTolPct: superficie ± esta fracción (0,3 = ±30 %; 0 = sin filtrar).
	AreaTolPct float64 `json:"area_tol_pct"`
	// AnyType incluye otros tipos de propiedad (por defecto, el mismo).
	AnyType bool `json:"any_type,omitempty"`
	// IncludeDelisted suma los avisos dados de baja de la zona.
	IncludeDelisted bool `json:"include_delisted,omitempty"`
}

// DefaultCompareCriteria: 2 km, mismo tipo, ±1 ambiente y ±30 % de superficie.
func DefaultCompareCriteria() CompareCriteria {
	return CompareCriteria{RadiusM: 2000, RoomsDelta: 1, AreaTolPct: 0.30}
}

// Validate verifica que los criterios sean razonables.
func (c CompareCriteria) Validate() error {
	if c.RadiusM < CompareRadiusMin || c.RadiusM > CompareRadiusMax {
		return fmt.Errorf("%w: el radio va de %d m a %d km", ErrInvalidCompare, CompareRadiusMin, CompareRadiusMax/1000)
	}
	if c.RoomsDelta > 5 {
		return fmt.Errorf("%w: diferencia de ambientes de 0 a 5", ErrInvalidCompare)
	}
	if c.AreaTolPct < 0 || c.AreaTolPct > 2 || math.IsNaN(c.AreaTolPct) {
		return fmt.Errorf("%w: tolerancia de superficie de 0 a 200 %%", ErrInvalidCompare)
	}
	return nil
}

// Summary describe los criterios en una línea ("2 km · mismo tipo · ±1 amb. · ±30 % m²").
func (c CompareCriteria) Summary() string {
	p := []string{FormatDistance(float64(c.RadiusM))}
	if c.AnyType {
		p = append(p, "cualquier tipo")
	} else {
		p = append(p, "mismo tipo")
	}
	if c.RoomsDelta >= 0 {
		p = append(p, "±"+strconv.Itoa(c.RoomsDelta)+" amb.")
	}
	if c.AreaTolPct > 0 {
		p = append(p, "±"+strconv.Itoa(int(math.Round(c.AreaTolPct*100)))+" % m²")
	}
	if c.IncludeDelisted {
		p = append(p, "con bajas")
	}
	return strings.Join(p, " · ")
}

// FormatDistance muestra una distancia ("850 m", "1,9 km").
func FormatDistance(m float64) string {
	if m < 1000 {
		return strconv.Itoa(int(math.Round(m/10)*10)) + " m"
	}
	return strings.Replace(strconv.FormatFloat(m/1000, 'f', 1, 64), ".", ",", 1) + " km"
}

// earthRadiusM es el radio medio de la Tierra.
const earthRadiusM = 6_371_000.0

// DistanceM es la distancia en metros entre dos puntos (haversine).
func DistanceM(a, b GeoPoint) float64 {
	rad := math.Pi / 180
	dLat := (b.Lat - a.Lat) * rad
	dLon := (b.Lon - a.Lon) * rad
	h := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// GeoBox es un rectángulo de latitud y longitud.
type GeoBox struct {
	MinLat, MaxLat, MinLon, MaxLon float64
}

// BBox es el rectángulo que contiene el círculo de radio radiusM alrededor
// de p (prefiltro barato antes de calcular distancias).
func BBox(p GeoPoint, radiusM float64) GeoBox {
	dLat := radiusM / earthRadiusM * 180 / math.Pi
	dLon := dLat / math.Max(math.Cos(p.Lat*math.Pi/180), 0.01)
	return GeoBox{MinLat: p.Lat - dLat, MaxLat: p.Lat + dLat, MinLon: p.Lon - dLon, MaxLon: p.Lon + dLon}
}

// CompareTarget es el aviso que se compara con su competencia.
type CompareTarget struct {
	Row       ListingRow `json:"row"`
	Operation Operation  `json:"operation"`
	Geo       GeoPoint   `json:"geo"`
}

// NewCompareTarget arma el aviso a comparar desde lo guardado en la base.
func NewCompareTarget(l Listing, r ListingRow) (CompareTarget, error) {
	if l.Geo == nil || !l.Geo.Valid() {
		return CompareTarget{}, ErrNoGeo
	}
	op := OperationUnknown
	for _, p := range l.Prices {
		if p.Currency == r.Currency && p.Amount == r.Price {
			op = p.Operation
			break
		}
	}
	if op == OperationUnknown {
		if p, ok := l.MainPrice(OperationUnknown); ok {
			op = p.Operation
		}
	}
	if op == OperationUnknown {
		return CompareTarget{}, fmt.Errorf("%w: el aviso no tiene precio ni operación", ErrInvalidCompare)
	}
	return CompareTarget{Row: r, Operation: op, Geo: *l.Geo}, nil
}

// Filter traduce los criterios a un filtro de la base alrededor del aviso.
// La distancia la aplica el repositorio.
func (c CompareCriteria) Filter(t CompareTarget) ListingFilter {
	f := ListingFilter{Operation: t.Operation, IncludeDelisted: c.IncludeDelisted}
	if !c.AnyType && t.Row.PropertyType != "" {
		f.PropertyTypes = []string{t.Row.PropertyType}
	}
	if c.RoomsDelta >= 0 && t.Row.Rooms > 0 {
		f.Rooms = &RoomsRange{Min: max(t.Row.Rooms-c.RoomsDelta, 1), Max: t.Row.Rooms + c.RoomsDelta}
	}
	if c.AreaTolPct > 0 && t.Row.AreaM2 > 0 {
		f.AreaMin = math.Floor(t.Row.AreaM2 * (1 - min(c.AreaTolPct, 1)))
		f.AreaMax = math.Ceil(t.Row.AreaM2 * (1 + c.AreaTolPct))
	}
	return f
}

// Comparison es una comparación guardada: un aviso y su grupo de competidores,
// que se sigue en el tiempo.
type Comparison struct {
	ID              int64           `json:"id"`
	UserID          int64           `json:"user_id"`
	TargetID        string          `json:"target_id"`
	TargetTitle     string          `json:"target_title,omitempty"`
	Criteria        CompareCriteria `json:"criteria"`
	CreatedAt       time.Time       `json:"created_at"`
	RefreshEvery    time.Duration   `json:"refresh_every"`
	NextRefreshAt   time.Time       `json:"next_refresh_at"`
	LastRefreshedAt *time.Time      `json:"last_refreshed_at,omitempty"`
	Enabled         bool            `json:"enabled"`
	Members         int             `json:"members"`
	// ShareToken: link de solo lectura (/c/<token>); vacío = no compartida.
	ShareToken string `json:"-"`
}

// DefaultCompareRefresh: cada cuánto se vuelven a leer las fichas del grupo.
const DefaultCompareRefresh = 24 * time.Hour

// Comparable es un competidor con su distancia al aviso comparado.
type Comparable struct {
	Row       ListingRow `json:"row"`
	DistanceM float64    `json:"distance_m"`
	// Changes son sus cambios de precio observados (más viejo primero).
	Changes []PriceChange `json:"changes,omitempty"`
}

// ExpensesPerM2 son las expensas por m² (ok=false sin dato).
func ExpensesPerM2(r ListingRow) (float64, bool) {
	if r.Expenses <= 0 || r.AreaM2 <= 0 {
		return 0, false
	}
	return r.Expenses / r.AreaM2, true
}

// LastChange es el último cambio de precio del competidor (nil si no hubo).
func (c Comparable) LastChange() *PriceChange {
	for i := len(c.Changes) - 1; i >= 0; i-- {
		if c.Changes[i].Kind == "price" {
			return &c.Changes[i]
		}
	}
	return nil
}

// Metric es la posición del aviso en una métrica frente a su grupo.
type Metric struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Unit  string  `json:"unit,omitempty"` // moneda o "" (cantidades)
	N     int     `json:"n"`              // competidores con dato
	P25   float64 `json:"p25"`
	P50   float64 `json:"p50"`
	P75   float64 `json:"p75"`
	// Target es el valor del aviso; HasTarget=false si le falta el dato.
	Target    float64 `json:"target"`
	HasTarget bool    `json:"has_target"`
	// Rank: porcentaje del grupo con un valor menor al del aviso (0-100).
	Rank float64 `json:"rank"`
}

// Valid indica si hay con qué comparar.
func (m Metric) Valid() bool { return m.N > 0 }

// VsMedian es la diferencia del aviso contra la mediana (en %).
func (m Metric) VsMedian() (float64, bool) {
	if !m.HasTarget || m.N == 0 || m.P50 == 0 {
		return 0, false
	}
	return (m.Target - m.P50) / m.P50 * 100, true
}

// Claves de las métricas del resumen.
const (
	MetricPrice         = "price"
	MetricPricePerM2    = "price_m2"
	MetricExpenses      = "expenses"
	MetricExpensesPerM2 = "expenses_m2"
	MetricViewsPerDay   = "views_day"
	MetricDaysOnline    = "days_online"
)

// ChangeCount resume subas y bajas de precio del grupo en una ventana.
type ChangeCount struct {
	Days      int     `json:"days"`
	Drops     int     `json:"drops"`      // competidores que bajaron
	Rises     int     `json:"rises"`      // competidores que subieron
	DropP50   float64 `json:"drop_p50"`   // baja mediana (%; negativa)
	RiseP50   float64 `json:"rise_p50"`   // suba mediana (%)
	TargetPct float64 `json:"target_pct"` // variación del aviso en la ventana (%)
}

// CompareSummary es la posición del aviso frente a su competencia.
type CompareSummary struct {
	Currency Currency `json:"currency"`
	// Competidores activos que entran en la comparación de precios.
	Count int `json:"count"`
	// OtherCurrency: activos publicados en otra moneda (no se convierten).
	OtherCurrency int `json:"other_currency"`
	// NoArea: activos sin superficie (no entran en precio/m²).
	NoArea int `json:"no_area"`
	// Delisted: competidores dados de baja desde que empezó el seguimiento.
	Delisted int `json:"delisted"`
	// Measured: competidores activos con vistas medidas.
	Measured int           `json:"measured"`
	Metrics  []Metric      `json:"metrics"`
	Changes  []ChangeCount `json:"changes"`
	Insights []string      `json:"insights"`
}

// Metric devuelve la métrica por clave (ok=false si no está).
func (s CompareSummary) Metric(key string) (Metric, bool) {
	for _, m := range s.Metrics {
		if m.Key == key {
			return m, true
		}
	}
	return Metric{}, false
}

// SummarizeComparison ubica al aviso frente a sus competidores. Los precios
// se comparan en la moneda del aviso; los que están en otra quedan afuera
// (se informan, no se convierten). targetChanges son los cambios de precio
// del aviso.
func SummarizeComparison(t CompareTarget, group []Comparable, targetChanges []PriceChange, now time.Time) CompareSummary {
	s := CompareSummary{Currency: t.Row.Currency}
	// Las expensas se comparan en la moneda de las del aviso (casi siempre pesos).
	expCur := t.Row.ExpensesCur
	if expCur == CurrencyUnknown {
		expCur = CurrencyARS
	}
	var active []Comparable
	for _, c := range group {
		if c.Row.DelistedAt != nil {
			s.Delisted++
			continue
		}
		active = append(active, c)
	}
	vals := map[string][]float64{}
	for _, c := range active {
		r := c.Row
		if v, ok := r.ViewsPerDay(); ok {
			s.Measured++
			vals[MetricViewsPerDay] = append(vals[MetricViewsPerDay], v)
		}
		if r.DaysOnline != nil {
			vals[MetricDaysOnline] = append(vals[MetricDaysOnline], float64(*r.DaysOnline))
		}
		if r.Expenses > 0 && r.ExpensesCur == expCur {
			vals[MetricExpenses] = append(vals[MetricExpenses], r.Expenses)
			if v, ok := ExpensesPerM2(r); ok {
				vals[MetricExpensesPerM2] = append(vals[MetricExpensesPerM2], v)
			}
		}
		if r.Price <= 0 {
			continue
		}
		if r.Currency != t.Row.Currency {
			s.OtherCurrency++
			continue
		}
		s.Count++
		vals[MetricPrice] = append(vals[MetricPrice], r.Price)
		if r.PricePerM2 > 0 {
			vals[MetricPricePerM2] = append(vals[MetricPricePerM2], r.PricePerM2)
		} else {
			s.NoArea++
		}
	}
	cur := string(t.Row.Currency)
	tv := targetValues(t.Row)
	for _, d := range []struct{ key, label, unit string }{
		{MetricPrice, "Precio", cur},
		{MetricPricePerM2, "Precio por m²", cur},
		{MetricExpenses, "Expensas", string(expCur)},
		{MetricExpensesPerM2, "Expensas por m²", string(expCur)},
		{MetricViewsPerDay, "Vistas por día", ""},
		{MetricDaysOnline, "Días publicado", ""},
	} {
		m := Metric{Key: d.key, Label: d.label, Unit: d.unit, N: len(vals[d.key])}
		if v, ok := tv[d.key]; ok {
			m.Target, m.HasTarget = v, true
		}
		if m.N > 0 {
			xs := vals[d.key]
			m.P25, m.P50, m.P75 = Quantile(xs, 0.25), Quantile(xs, 0.5), Quantile(xs, 0.75)
			if m.HasTarget {
				m.Rank = rankPct(xs, m.Target)
			}
		}
		s.Metrics = append(s.Metrics, m)
	}
	for _, days := range []int{30, 90} {
		s.Changes = append(s.Changes, countChanges(active, targetChanges, now.Add(-time.Duration(days)*24*time.Hour), days))
	}
	s.Insights = Insights(s)
	return s
}

func targetValues(r ListingRow) map[string]float64 {
	out := map[string]float64{}
	if r.Price > 0 {
		out[MetricPrice] = r.Price
	}
	if r.PricePerM2 > 0 {
		out[MetricPricePerM2] = r.PricePerM2
	}
	if r.Expenses > 0 {
		out[MetricExpenses] = r.Expenses
		if v, ok := ExpensesPerM2(r); ok {
			out[MetricExpensesPerM2] = v
		}
	}
	if v, ok := r.ViewsPerDay(); ok {
		out[MetricViewsPerDay] = v
	}
	if r.DaysOnline != nil {
		out[MetricDaysOnline] = float64(*r.DaysOnline)
	}
	return out
}

// rankPct es el porcentaje de xs menor a v (los empates cuentan la mitad).
func rankPct(xs []float64, v float64) float64 {
	var below, equal float64
	for _, x := range xs {
		switch {
		case x < v:
			below++
		case x == v:
			equal++
		}
	}
	return (below + equal/2) / float64(len(xs)) * 100
}

// countChanges cuenta qué competidores bajaron o subieron el precio desde
// since (variación neta de sus cambios en la ventana).
func countChanges(group []Comparable, target []PriceChange, since time.Time, days int) ChangeCount {
	out := ChangeCount{Days: days}
	var drops, rises []float64
	for _, c := range group {
		if pct, ok := netChange(c.Changes, since); ok {
			switch {
			case pct < 0:
				drops = append(drops, pct)
			case pct > 0:
				rises = append(rises, pct)
			}
		}
	}
	out.Drops, out.Rises = len(drops), len(rises)
	if len(drops) > 0 {
		out.DropP50 = Quantile(drops, 0.5)
	}
	if len(rises) > 0 {
		out.RiseP50 = Quantile(rises, 0.5)
	}
	out.TargetPct, _ = netChange(target, since)
	return out
}

// netChange es la variación del precio entre antes del primer cambio desde
// since y después del último (en %). ok=false si no hubo cambios.
func netChange(changes []PriceChange, since time.Time) (float64, bool) {
	var first, last *PriceChange
	for i := range changes {
		c := &changes[i]
		if c.Kind != "price" || c.At.Before(since) {
			continue
		}
		if first == nil {
			first = c
		}
		last = c
	}
	if first == nil || first.Previous <= 0 || first.Currency != last.Currency {
		return 0, false
	}
	return (last.Current - first.Previous) / first.Previous * 100, true
}

// Insights son conclusiones en castellano sobre la posición del aviso.
func Insights(s CompareSummary) []string {
	if s.Count == 0 {
		return []string{"No hay competidores activos en " + string(s.Currency) + " con estos criterios: ampliá el radio o la tolerancia, o revisá que la zona esté en la cobertura."}
	}
	var out []string
	if s.Count < 5 {
		out = append(out, fmt.Sprintf("El grupo es chico (%d avisos): tomá las comparaciones con cautela.", s.Count))
	}
	out = append(out, priceInsights(s)...)
	out = append(out, viewsInsights(s)...)
	if line, ok := changesInsight(s); ok {
		out = append(out, line)
	}
	if s.OtherCurrency > 0 {
		out = append(out, fmt.Sprintf("%d %s en otra moneda y no %s en la comparación de precios.",
			s.OtherCurrency, plural(s.OtherCurrency, "aviso está publicado", "avisos están publicados"), plural(s.OtherCurrency, "entra", "entran")))
	}
	if s.Delisted > 0 {
		out = append(out, fmt.Sprintf("%d %s de baja desde que empezó el seguimiento (vendidos, alquilados o retirados).",
			s.Delisted, plural(s.Delisted, "competidor se dio", "competidores se dieron")))
	}
	return out
}

// comparable indica si la métrica tiene dato del aviso y grupo suficiente.
func (m Metric) comparable() bool { return m.HasTarget && m.N >= 3 }

// priceInsights: precio por m² (o precio, si falta la superficie) y expensas.
func priceInsights(s CompareSummary) []string {
	var out []string
	if m, ok := s.Metric(MetricPricePerM2); ok && m.comparable() {
		vs, _ := m.VsMedian()
		out = append(out, fmt.Sprintf("El precio por m² (%s) está en el percentil %d del grupo, %s la mediana (%s).",
			FormatMoney(m.Target, Currency(m.Unit)), int(math.Round(m.Rank)), vsText(vs), FormatMoney(m.P50, Currency(m.Unit))))
		switch {
		case m.Target > m.P75:
			out = append(out, "Está entre el 25 % más caro por m² de la zona: si no hay un diferencial claro (amenities, estado, vista), es candidato a bajar.")
		case m.Target < m.P25:
			out = append(out, "Está entre el 25 % más barato por m² de la zona: buen precio relativo, o algo que el mercado descuenta (estado, ubicación exacta).")
		}
	} else if m, ok := s.Metric(MetricPrice); ok && m.comparable() {
		vs, _ := m.VsMedian()
		out = append(out, fmt.Sprintf("El precio está en el percentil %d del grupo, %s la mediana (%s).",
			int(math.Round(m.Rank)), vsText(vs), FormatMoney(m.P50, Currency(m.Unit))))
	}
	if m, ok := s.Metric(MetricExpensesPerM2); ok && m.comparable() {
		cur := Currency(m.Unit)
		switch {
		case m.Target > m.P75:
			out = append(out, fmt.Sprintf("Expensas por m² altas: %s contra una mediana de %s.", FormatMoney(m.Target, cur), FormatMoney(m.P50, cur)))
		case m.Target < m.P25:
			out = append(out, fmt.Sprintf("Expensas por m² bajas: %s contra una mediana de %s.", FormatMoney(m.Target, cur), FormatMoney(m.P50, cur)))
		}
	}
	return out
}

// viewsInsights: interés (vistas por día) y tiempo publicado.
func viewsInsights(s CompareSummary) []string {
	var out []string
	if m, ok := s.Metric(MetricViewsPerDay); ok && m.comparable() {
		out = append(out, fmt.Sprintf("Recibe %s vistas por día; la mediana del grupo es %s (percentil %d).",
			decimal(m.Target), decimal(m.P50), int(math.Round(m.Rank))))
		if pm, ok := s.Metric(MetricPricePerM2); ok && pm.comparable() && m.Target < m.P50 && pm.Target > pm.P50 {
			out = append(out, "Menos vistas que la mediana con precio por encima: el precio puede estar frenando el interés.")
		}
	} else if s.Measured < 3 {
		out = append(out, "Todavía hay pocas vistas medidas en el grupo: se van sumando a medida que se leen las fichas.")
	}
	if m, ok := s.Metric(MetricDaysOnline); ok && m.comparable() && m.Target > m.P75 {
		out = append(out, fmt.Sprintf("Lleva %d días publicado, más que el 75 %% del grupo (mediana %d).",
			int(m.Target), int(math.Round(m.P50))))
	}
	return out
}

// changesInsight resume subas y bajas en la ventana más corta con movimientos.
func changesInsight(s CompareSummary) (string, bool) {
	for _, c := range s.Changes {
		if c.Drops == 0 && c.Rises == 0 {
			continue
		}
		var p []string
		if c.Drops > 0 {
			p = append(p, fmt.Sprintf("%d %s el precio (%s mediana)", c.Drops, plural(c.Drops, "bajó", "bajaron"), pctText(c.DropP50)))
		}
		if c.Rises > 0 {
			p = append(p, fmt.Sprintf("%d %s (%s mediana)", c.Rises, plural(c.Rises, "subió", "subieron"), pctText(c.RiseP50)))
		}
		return fmt.Sprintf("En los últimos %d días, de %d competidores %s.", c.Days, s.Count, strings.Join(p, " y ")), true
	}
	return "", false
}

func vsText(pct float64) string {
	switch {
	case math.Abs(pct) < 1:
		return "en línea con"
	case pct > 0:
		return pctText(pct) + " sobre"
	}
	return pctText(pct) + " bajo"
}

func pctText(v float64) string {
	return strings.Replace(fmt.Sprintf("%+.1f %%", v), ".", ",", 1)
}

func decimal(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// SortComparables ordena por distancia (los más cercanos primero).
func SortComparables(cs []Comparable) {
	slices.SortStableFunc(cs, func(a, b Comparable) int {
		switch {
		case a.DistanceM < b.DistanceM:
			return -1
		case a.DistanceM > b.DistanceM:
			return 1
		}
		return strings.Compare(a.Row.ID, b.Row.ID)
	})
}

// PriceAt reconstruye el precio de un aviso en t a partir del actual y sus
// cambios observados (del más viejo al más nuevo). ok=false si en t todavía
// no estaba en la base o ya estaba dado de baja.
func PriceAt(r ListingRow, changes []PriceChange, t time.Time) (float64, bool) {
	if t.Before(r.FirstSeenAt) || (r.DelistedAt != nil && !t.Before(*r.DelistedAt)) || r.Price <= 0 {
		return 0, false
	}
	for _, c := range changes {
		if c.Kind == "price" && c.Currency == r.Currency && c.At.After(t) {
			return c.Previous, c.Previous > 0
		}
	}
	return r.Price, true
}
