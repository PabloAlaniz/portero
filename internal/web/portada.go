package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// --- portada -----------------------------------------------------------------

// Tipos de novedad: una palabra y un color fijos para cada una.
const (
	novedadIn   = "entro"
	novedadOut  = "salio"
	novedadDown = "bajo"
	novedadUp   = "subio"
)

// novedad es un renglón del libro: algo que entró, salió o cambió de precio.
type novedad struct {
	Kind         string
	At           time.Time
	ID           string
	Title        string
	Neighborhood string
	PropertyType string
	Operation    domain.Operation
	Price        float64
	Previous     float64
	Currency     domain.Currency
	Pct          float64
}

// Word es la palabra con la que se anota la novedad.
func (n novedad) Word() string {
	switch n.Kind {
	case novedadIn:
		return "Entró"
	case novedadOut:
		return "Salió"
	case novedadDown:
		return "Bajó"
	}
	return "Subió"
}

// portadaData es lo que muestra la portada.
type portadaData struct {
	Today    time.Time
	Entries  []novedad
	Active   int
	Barrios  int
	Cities   []*cityGroup
	Names    []string // barrios para el buscador
	Sample   *sampleHistory
	ZonesOn  bool
	LoggedIn bool
}

// sampleHistory es el historial de un aviso real: la prueba de que cada
// aviso guarda lo que pidió antes.
type sampleHistory struct {
	Row     domain.ListingRow
	History []domain.PricePoint
}

// Cuántos renglones de cada tipo muestra la portada.
const (
	portadaDrops = 7
	portadaNew   = 4
	portadaGone  = 3
	// Un cambio de precio más grande que esto suele ser un error de carga
	// del aviso, no una baja real: no va a la portada.
	portadaMaxPct = 60
)

// portadaTTL es cuánto vale la portada armada: son seis consultas sobre toda
// la base y no hace falta repetirlas en cada visita.
const portadaTTL = 3 * time.Minute

type portadaCache struct {
	mu   sync.Mutex
	at   time.Time
	data portadaData
}

func (s *Server) portada(w http.ResponseWriter, r *http.Request) {
	d, err := s.portadaData(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	_, d.LoggedIn = currentSession(r)
	s.render(w, r, http.StatusOK, "portada", "Historial de precios de alquileres y ventas", d)
}

func (s *Server) portadaData(ctx context.Context) (portadaData, error) {
	now := s.d.Clock.Now()
	s.front.mu.Lock()
	defer s.front.mu.Unlock()
	if !s.front.at.IsZero() && time.Since(s.front.at) < portadaTTL {
		d := s.front.data
		d.Today = now
		return d, nil
	}
	d := portadaData{Today: now, ZonesOn: s.d.Freshness != nil}
	cities, err := s.places(ctx)
	if err != nil {
		return d, err
	}
	d.Cities = cities
	seen := map[string]bool{}
	for _, c := range cities {
		d.Active += c.Active
		d.Barrios += len(c.Places)
		for _, p := range c.Places {
			if !seen[p.Name] {
				seen[p.Name] = true
				d.Names = append(d.Names, p.Name)
			}
		}
	}
	slices.Sort(d.Names)
	if d.Entries, err = s.latestEntries(ctx, now); err != nil {
		return d, err
	}
	// El primer cambio de precio de la lista es el ejemplo de historial.
	for _, e := range d.Entries {
		if e.Kind != novedadDown && e.Kind != novedadUp {
			continue
		}
		_, row, hist, ok, err := s.d.Listings.ListingDetail(ctx, e.ID)
		if err != nil {
			return d, err
		}
		if ok && len(hist) > 1 {
			d.Sample = &sampleHistory{Row: row, History: hist}
			break
		}
	}
	s.front.at, s.front.data = time.Now(), d
	return d, nil
}

// latestEntries junta las últimas novedades de venta y alquiler. Mira las
// últimas 48 horas y, si la base no tiene nada tan nuevo, amplía la ventana:
// cada renglón lleva su fecha, así que nunca pasa por reciente lo que no lo es.
func (s *Server) latestEntries(ctx context.Context, now time.Time) ([]novedad, error) {
	for _, days := range []int{2, 7, 30, 365} {
		since := now.Add(-time.Duration(days) * 24 * time.Hour)
		var drops, news, gone []novedad
		for _, op := range []domain.Operation{domain.OperationSale, domain.OperationRent} {
			ch, err := s.d.Listings.FilterChanges(ctx, domain.ListingFilter{Operation: op}, since)
			if err != nil {
				return nil, err
			}
			for _, c := range ch.PriceChanges {
				pct := c.Pct()
				if c.Title == "" || pct == 0 || pct < -portadaMaxPct || pct > portadaMaxPct {
					continue
				}
				n := entryOf(c.ListingSummary, op, novedadDown)
				if pct > 0 {
					n.Kind = novedadUp
				}
				n.Price, n.Previous, n.Pct = c.Current, c.Previous, pct
				drops = append(drops, n)
			}
			for _, x := range ch.New {
				if x.Title != "" && x.Price > 0 {
					news = append(news, entryOf(x, op, novedadIn))
				}
			}
			for _, x := range ch.Delisted {
				if x.Title != "" {
					gone = append(gone, entryOf(x, op, novedadOut))
				}
			}
		}
		if len(drops)+len(news)+len(gone) == 0 {
			continue
		}
		out := slices.Concat(latest(drops, portadaDrops), latest(news, portadaNew), latest(gone, portadaGone))
		slices.SortStableFunc(out, func(a, b novedad) int { return b.At.Compare(a.At) })
		return out, nil
	}
	return nil, nil
}

func entryOf(x domain.ListingSummary, op domain.Operation, kind string) novedad {
	return novedad{
		Kind: kind, At: x.At, ID: x.ID, Title: x.Title, Neighborhood: x.Neighborhood,
		PropertyType: x.PropertyType, Operation: op, Price: x.Price, Currency: x.Currency,
	}
}

// latest deja los n renglones más recientes.
func latest(in []novedad, n int) []novedad {
	slices.SortStableFunc(in, func(a, b novedad) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.ID, b.ID))
	})
	return in[:min(n, len(in))]
}
