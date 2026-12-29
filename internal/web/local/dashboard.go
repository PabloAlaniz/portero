package local

import (
	"encoding/json"
	"html/template"
	"slices"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// El tablero de resultados se calcula en el navegador (static/results.js):
// los filtros recalculan todo al instante. Acá se arma el payload que va
// embebido en la página como JSON (<script type="application/json">, que la
// CSP permite porque no se ejecuta).

// dashItem es un aviso con claves cortas (el payload puede tener miles).
type dashItem struct {
	ID         string   `json:"id"`
	Title      string   `json:"t,omitempty"`
	Address    string   `json:"a,omitempty"`
	Hood       string   `json:"b,omitempty"`
	Type       string   `json:"ty,omitempty"`
	Price      float64  `json:"p,omitempty"`
	Currency   string   `json:"c,omitempty"`
	FirstPrice float64  `json:"p0,omitempty"`
	Expenses   float64  `json:"e,omitempty"`
	ExpCur     string   `json:"ec,omitempty"`
	Area       float64  `json:"m2,omitempty"`
	Rooms      int      `json:"r,omitempty"`
	Bedrooms   int      `json:"bd,omitempty"`
	Bathrooms  int      `json:"bt,omitempty"`
	Garages    *int     `json:"g,omitempty"`
	Age        *int     `json:"age,omitempty"`
	Publisher  string   `json:"pub,omitempty"`
	Amenities  []string `json:"am,omitempty"`
	Detail     bool     `json:"det,omitempty"`
	Views      *int     `json:"v,omitempty"`
	Days       *int     `json:"d,omitempty"`
	FirstSeen  int64    `json:"fs,omitempty"` // unix
	Delisted   bool     `json:"del,omitempty"`
	Photo      string   `json:"ph,omitempty"`
	URL        string   `json:"u,omitempty"`
}

// dashMeta es lo que el tablero necesita saber de la búsqueda.
type dashMeta struct {
	Key       string   `json:"key"`
	Operation string   `json:"op"`
	Currency  string   `json:"cur"` // moneda de análisis por defecto
	FXRate    float64  `json:"fx"`  // pesos por dólar por defecto
	Hoods     []string `json:"hoods"`
	Types     []string `json:"types"`
	// LastRunAt es el inicio de la última corrida: lo visto desde entonces
	// es "nuevo" (si hubo corridas antes).
	LastRunAt int64 `json:"last_run,omitempty"`
	Runs      int   `json:"runs"`
}

type dashboard struct {
	Title    string
	Meta     dashMeta
	Items    []domain.ResultItem
	Payload  template.JS // JSON dentro de <script type="application/json">
	SiteURL  string      // la búsqueda en su fuente
	Source   string      // clave de un aviso: sourceName saca el nombre de la fuente
	Currency string
}

// KeyOperation saca la operación de la clave de la búsqueda
// ("departamentos-alquiler-retiro-orden-precio-ascendente").
func KeyOperation(key string) domain.Operation {
	if strings.Contains(key, "-alquiler-temporal") {
		return domain.OperationTempRent
	}
	for _, w := range strings.Split(key, "-") {
		if op := domain.ParseOperation(w); op != domain.OperationUnknown {
			return op
		}
	}
	return domain.OperationUnknown
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// dashTitle arma un título legible: "Departamentos · Alquiler · Retiro".
func dashTitle(key string, op domain.Operation, hoods []string) string {
	var parts []string
	if t, _, ok := strings.Cut(key, "-"); ok && domain.ParseOperation(t) == domain.OperationUnknown {
		parts = append(parts, capitalize(t))
	}
	switch op {
	case domain.OperationSale:
		parts = append(parts, "Venta")
	case domain.OperationRent:
		parts = append(parts, "Alquiler")
	case domain.OperationTempRent:
		parts = append(parts, "Alquiler temporal")
	}
	switch {
	case len(hoods) == 0:
	case len(hoods) <= 3:
		parts = append(parts, strings.Join(hoods, ", "))
	default:
		parts = append(parts, strconv.Itoa(len(hoods))+" barrios")
	}
	if len(parts) == 0 {
		return "Resultados"
	}
	return strings.Join(parts, " · ")
}

// dashCurrency es la moneda de análisis: la natural de la operación, o la
// mayoritaria si no se sabe.
func dashCurrency(op domain.Operation, items []domain.ResultItem) domain.Currency {
	if op != domain.OperationUnknown {
		return op.DefaultCurrency()
	}
	var ars, usd int
	for _, it := range items {
		switch it.Currency {
		case domain.CurrencyARS:
			ars++
		case domain.CurrencyUSD:
			usd++
		}
	}
	if usd > ars {
		return domain.CurrencyUSD
	}
	return domain.CurrencyARS
}

func distinct(items []domain.ResultItem, f func(domain.ResultItem) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		if v := f(it); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

func buildDashboard(key string, items []domain.ResultItem, last *domain.LocalSearch, fx float64) (dashboard, error) {
	op := KeyOperation(key)
	if fx <= 0 {
		fx = domain.DefaultFXRate
	}
	cur := dashCurrency(op, items)
	meta := dashMeta{
		Key: key, Operation: string(op), Currency: string(cur), FXRate: fx,
		Hoods: distinct(items, func(it domain.ResultItem) string { return it.Neighborhood }),
		Types: distinct(items, func(it domain.ResultItem) string { return it.PropertyType }),
	}
	if last != nil {
		meta.Runs = last.Runs
		if !last.StartedAt.IsZero() {
			meta.LastRunAt = last.StartedAt.Unix()
		}
	}
	out := make([]dashItem, len(items))
	for i, it := range items {
		out[i] = dashItem{
			ID: it.ID, Title: it.Title, Address: it.Address, Hood: it.Neighborhood, Type: it.PropertyType,
			Price: it.Price, Currency: string(it.Currency), FirstPrice: it.FirstPrice,
			Expenses: it.Expenses, ExpCur: string(it.ExpensesCur), Area: it.AreaM2,
			Rooms: it.Rooms, Bedrooms: it.Bedrooms, Bathrooms: it.Bathrooms, Garages: it.Garages, Age: it.AgeYears,
			Publisher: strings.TrimSpace(it.Publisher), Amenities: it.Amenities, Detail: it.DetailLoaded,
			Views: it.Views, Days: it.DaysOnline, Delisted: it.DelistedAt != nil, Photo: it.Photo, URL: it.URL,
		}
		if !it.FirstSeenAt.IsZero() {
			out[i].FirstSeen = it.FirstSeenAt.Unix()
		}
	}
	b, err := json.Marshal(struct {
		Meta  dashMeta   `json:"meta"`
		Items []dashItem `json:"items"`
	}{meta, out})
	if err != nil {
		return dashboard{}, err
	}
	return dashboard{
		Title: dashTitle(key, op, mainHoods(items)), Meta: meta, Items: items, Currency: string(cur),
		// json.Marshal escapa <, > y & (<...): no puede cerrar el <script>.
		Payload: template.JS(b), //nolint:gosec // JSON de datos, ver arriba
		SiteURL: siteURL(items), Source: firstID(items),
	}, nil
}

// mainHoods son los barrios con al menos el 5 % de los avisos, del que más
// tiene al que menos: las fuentes mezclan avisos de barrios vecinos y el título
// no debería ponerlos a la par.
func mainHoods(items []domain.ResultItem) []string {
	count := map[string]int{}
	for _, it := range items {
		if it.Neighborhood != "" {
			count[it.Neighborhood]++
		}
	}
	hoods := make([]string, 0, len(count))
	for h := range count {
		hoods = append(hoods, h)
	}
	slices.SortFunc(hoods, func(a, b string) int {
		if count[a] != count[b] {
			return count[b] - count[a]
		}
		return strings.Compare(a, b)
	})
	out := hoods[:0:0]
	for i, h := range hoods {
		if i == 0 || count[h]*20 >= len(items) {
			out = append(out, h)
		}
	}
	return out
}

// lastRun busca la búsqueda en las recientes (para saber qué es nuevo).
func lastRun(searches []domain.LocalSearch, key string) *domain.LocalSearch {
	for i := range searches {
		if searches[i].Key == key {
			return &searches[i]
		}
	}
	return nil
}

// siteURL es la página de la fuente de la que salió la búsqueda.
func siteURL(items []domain.ResultItem) string {
	for _, it := range items {
		if it.SearchURL != "" {
			return it.SearchURL
		}
	}
	return ""
}

func firstID(items []domain.ResultItem) string {
	if len(items) == 0 {
		return ""
	}
	return items[0].ID
}
