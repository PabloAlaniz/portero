package usecase

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// WatchSearch es una búsqueda vigilada.
type WatchSearch struct {
	Name string
	// Key identifica la búsqueda en la base (corridas y bajas). Dos búsquedas
	// con la misma clave comparten historial.
	Key     string
	Query   domain.SearchQuery
	Pages   int
	Details int
	Rules   domain.AlertRules
}

// TrackedStore es lo que Watch necesita de la base: guardar avisos,
// registrar corridas y decir qué cambió en cada una.
type TrackedStore interface {
	ports.ListingExporter
	ports.RunRecorder
	ports.ChangeReader
}

// OpenStore abre la base para una búsqueda (su operación fija qué precio se
// toma como principal; su fuente, a qué fuente van los aportes).
type OpenStore func(ctx context.Context, q domain.SearchQuery) (TrackedStore, error)

// WatchResult resume una búsqueda dentro de un ciclo.
type WatchResult struct {
	Search   string `json:"search"`
	RunID    int64  `json:"run_id,omitempty"`
	Pages    int    `json:"pages"`
	Listings int    `json:"listings"`
	Complete bool   `json:"complete"`
	// Baseline: primera corrida de la búsqueda; sus avisos no se alertan.
	Baseline bool `json:"baseline"`
	New      int  `json:"new"`
	Delisted int  `json:"delisted"`
	Prices   int  `json:"price_changes"`
	Notified bool `json:"notified"`
	// Error de la búsqueda o de las notificaciones.
	Error string `json:"error,omitempty"`
}

// WatchOptions configura el loop.
type WatchOptions struct {
	Interval time.Duration
	// Jitter es la fracción del intervalo que se suma o resta al azar (0.1 = ±10 %).
	Jitter float64
	// Cycles es la cantidad de ciclos (0 = hasta que se cancele el contexto).
	Cycles int
	// OnCycle, si no es nil, recibe el resultado de cada ciclo.
	OnCycle func(n int, results []WatchResult)
}

// Watch corre búsquedas guardadas cada cierto intervalo y notifica los
// cambios que cumplen las reglas de cada una.
type Watch struct {
	d         Deps
	open      OpenStore
	notifiers []ports.Notifier
}

// NewWatch construye el caso de uso.
func NewWatch(d Deps, open OpenStore, notifiers ...ports.Notifier) *Watch {
	return &Watch{d: d, open: open, notifiers: notifiers}
}

// Run ejecuta ciclos hasta completar opts.Cycles o hasta que se cancele ctx.
// Devuelve el error del último ciclo (una búsqueda que falla no corta el
// ciclo: las demás siguen).
func (w *Watch) Run(ctx context.Context, searches []WatchSearch, opts WatchOptions) error {
	if len(searches) == 0 {
		return errors.New("no hay búsquedas para vigilar")
	}
	if opts.Cycles != 1 && opts.Interval <= 0 {
		return errors.New("falta el intervalo entre ciclos")
	}
	log := w.d.logger()
	for n := 1; ; n++ {
		results, err := w.Cycle(ctx, searches)
		if opts.OnCycle != nil {
			opts.OnCycle(n, results)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if opts.Cycles > 0 && n >= opts.Cycles {
			return err
		}
		wait := jittered(opts.Interval, opts.Jitter)
		log.Info("próximo ciclo", "en", wait.Round(time.Second), "a_las", w.d.Clock.Now().Add(wait).Format("15:04"))
		if err := w.d.Sleeper.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func jittered(d time.Duration, frac float64) time.Duration {
	if frac <= 0 || d <= 0 {
		return d
	}
	delta := (rand.Float64()*2 - 1) * frac * float64(d)
	return d + time.Duration(delta)
}

// Cycle corre cada búsqueda una vez.
func (w *Watch) Cycle(ctx context.Context, searches []WatchSearch) ([]WatchResult, error) {
	var errs []error
	results := make([]WatchResult, 0, len(searches))
	for _, s := range searches {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		r, err := w.runOne(ctx, s)
		if err != nil {
			r.Error = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
			w.d.logger().Error("búsqueda vigilada con error", "busqueda", s.Name, "error", err)
		}
		results = append(results, r)
	}
	return results, errors.Join(errs...)
}

func (w *Watch) runOne(ctx context.Context, s WatchSearch) (WatchResult, error) {
	log := w.d.logger().With("busqueda", s.Name)
	res := WatchResult{Search: s.Name}
	st, err := w.open(ctx, s.Query)
	if err != nil {
		return res, err
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			log.Error("cerrando la base", "error", cerr)
		}
	}()
	started := w.d.Clock.Now()
	if err := st.StartRun(ctx, s.Key, started); err != nil {
		return res, err
	}
	out, runErr := NewSearchListings(w.d, st).Execute(ctx, SearchInput{Query: s.Query, Pages: s.Pages, Details: s.Details})
	res.Pages, res.Listings = out.Pages, len(out.Listings)
	// Completa si se leyeron todas las páginas. Con resultados pero sin total
	// informado no se puede saber: no cuenta (no marca bajas).
	res.Complete = runErr == nil && out.Pages >= out.Paging.TotalPages && (out.Paging.TotalPages > 0 || len(out.Listings) == 0)
	// La corrida se cierra aunque se haya cancelado el contexto.
	sum, err := st.FinishRun(context.WithoutCancel(ctx), res.Complete, w.d.Clock.Now())
	if err != nil {
		return res, errors.Join(runErr, err)
	}
	res.RunID, res.Baseline = sum.RunID, sum.Baseline
	if runErr != nil {
		return res, runErr
	}
	ch, err := st.ChangesInRun(ctx, sum.RunID, started)
	if err != nil {
		return res, err
	}
	if sum.Baseline {
		// Todo es "nuevo" en la primera corrida: se toma como línea de base.
		ch.New = nil
		log.Info("primera corrida: línea de base, sin alertas de avisos nuevos", "avisos", res.Listings)
	}
	ch = s.Rules.Apply(ch)
	res.New, res.Delisted, res.Prices = len(ch.New), len(ch.Delisted), len(ch.PriceChanges)
	log.Info("búsqueda vigilada", "paginas", res.Pages, "avisos", res.Listings, "completa", res.Complete,
		"nuevos", res.New, "bajas", res.Delisted, "cambios_precio", res.Prices)
	if ch.Empty() {
		return res, nil
	}
	var u string
	if src, err := w.d.Sources.Get(s.Query.Source); err == nil {
		u, _ = src.SearchURL(s.Query, 1)
	}
	alert := domain.Alert{Search: s.Name, SearchURL: u, RunID: sum.RunID, At: w.d.Clock.Now(), Changes: ch}
	err = w.notify(ctx, alert)
	res.Notified = err == nil
	return res, err
}

// notify manda la alerta por todos los canales; un canal que falla no
// impide que se intenten los demás.
func (w *Watch) notify(ctx context.Context, a domain.Alert) error {
	var errs []error
	for _, n := range w.notifiers {
		if err := n.Notify(ctx, a); err != nil {
			errs = append(errs, fmt.Errorf("notificador %s: %w", n.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// TestNotify manda una alerta de ejemplo por todos los canales.
func (w *Watch) TestNotify(ctx context.Context, a domain.Alert) error {
	if len(w.notifiers) == 0 {
		return errors.New("no hay notificadores configurados")
	}
	return w.notify(ctx, a)
}
