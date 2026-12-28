package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// CoverageSession es lo que el worker necesita de la base para recorrer una
// unidad: guardar avisos y llevar una corrida que puede abarcar varios jobs.
type CoverageSession interface {
	ports.ListingExporter
	ports.RunRecorder
	ports.RunResumer
}

// OpenSession abre una sesión de escritura (la operación fija qué precio se
// toma como principal).
type OpenSession func(op domain.Operation) CoverageSession

// WorkerOptions configura un worker de cobertura.
type WorkerOptions struct {
	// Name identifica al worker en los jobs ("host/1").
	Name string
	// MaxPagesPerSearch: páginas por sub-búsqueda antes de partir por precio
	// (0 = el tope de la fuente; nunca más que ese).
	MaxPagesPerSearch int
	// MaxSplitDepth: profundidad máxima de partición por precio.
	MaxSplitDepth int
	// MaxConsecutiveChallenges corta el job tras N páginas bloqueadas seguidas.
	MaxConsecutiveChallenges int
	// Heartbeat: cada cuánto avisa que sigue vivo (default 1 min).
	Heartbeat time.Duration
	// Idle: espera entre consultas a la cola vacía (default 30 s).
	Idle time.Duration
	// AlertAfterFailures: fallas seguidas de una unidad a partir de las que
	// se avisa a los canales de operación (default 3). Se avisa una vez al
	// llegar y otra cuando se recupera.
	AlertAfterFailures int
}

func (o WorkerOptions) withDefaults() WorkerOptions {
	if o.Name == "" {
		o.Name = "worker"
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = time.Minute
	}
	if o.Idle <= 0 {
		o.Idle = 30 * time.Second
	}
	if o.AlertAfterFailures <= 0 {
		o.AlertAfterFailures = 3
	}
	return o
}

// Worker toma jobs de la cola y recorre la unidad de cada uno con Crawl
// (paginado, partición por precio, dedup y checkpoint por página). Si un
// job se corta (anti-bot, error, apagado), el siguiente retoma desde el
// checkpoint y en la misma corrida: las bajas se calculan sobre la vuelta
// entera.
type Worker struct {
	d           Deps
	jobs        ports.JobQueue
	checkpoints ports.CheckpointStore
	counts      ports.CountRecorder
	open        OpenSession
	opts        WorkerOptions
	// followed devuelve los avisos en favoritos de algún usuario (se les
	// miden las vistas aunque su zona no lo tenga activado). Opcional.
	followed func(context.Context) (map[string]bool, error)
	// ops reciben los avisos de unidades que fallan o se recuperan.
	ops []ports.OpsNotifier
	// details lee las fichas pedidas (comparaciones) cuando no hay jobs de
	// cobertura; detailBatch fichas por vuelta. Opcional.
	details     *DetailRefresher
	detailBatch int
	// detailsPausedUntil: tras un bloqueo del anti-bot no se piden fichas
	// hasta esta hora.
	detailsPausedUntil time.Time
	// detailsTurn: después de un job de cobertura le toca a una tanda de
	// fichas, para que una cola larga de crawls no las demore horas.
	detailsTurn bool
}

// WithDetails configura la lectura de fichas pedidas: el worker toma hasta
// batch fichas cada vez que la cola de cobertura está vacía.
func (w *Worker) WithDetails(r *DetailRefresher, batch int) *Worker {
	w.details, w.detailBatch = r, max(batch, 1)
	return w
}

// WithOps configura los canales de avisos de operación.
func (w *Worker) WithOps(ns ...ports.OpsNotifier) *Worker {
	w.ops = ns
	return w
}

// WithFollowed configura de dónde salen los avisos seguidos.
func (w *Worker) WithFollowed(f func(context.Context) (map[string]bool, error)) *Worker {
	w.followed = f
	return w
}

// NewWorker construye el caso de uso. counts guarda los totales de las
// unidades de conteo.
func NewWorker(d Deps, jobs ports.JobQueue, checkpoints ports.CheckpointStore, counts ports.CountRecorder,
	open OpenSession, opts WorkerOptions,
) *Worker {
	return &Worker{d: d, jobs: jobs, checkpoints: checkpoints, counts: counts, open: open, opts: opts.withDefaults()}
}

// Run toma jobs hasta que se cancele ctx.
func (w *Worker) Run(ctx context.Context) error {
	for {
		ran, err := w.RunOnce(ctx)
		if ctx.Err() != nil {
			return nil //nolint:nilerr // apagado ordenado
		}
		if err != nil {
			w.log().Error("worker", "error", err)
		}
		if ran {
			continue
		}
		if err := w.d.Sleeper.Sleep(ctx, w.opts.Idle); err != nil {
			return nil //nolint:nilerr // apagado ordenado
		}
	}
}

// Drain toma jobs hasta que la cola quede vacía (portero serve --once).
func (w *Worker) Drain(ctx context.Context) (int, error) {
	var errs []error
	n := 0
	for ctx.Err() == nil {
		ran, err := w.RunOnce(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		if !ran {
			break
		}
		n++
	}
	return n, errors.Join(errs...)
}

func (w *Worker) log() *slog.Logger { return w.d.logger().With("worker", w.opts.Name) }

// RunOnce toma un job y lo corre, o lee una tanda de fichas pedidas: se
// alternan (job, tanda, job…) mientras haya de las dos, así ninguna cola
// espera a que la otra se vacíe. ran=false si no había nada que hacer. El
// error es el del job (ya registrado en la cola) o el de la cola misma.
func (w *Worker) RunOnce(ctx context.Context) (ran bool, err error) {
	if w.detailsTurn {
		w.detailsTurn = false
		if ran, err := w.runDetails(ctx); ran || err != nil {
			return ran, err
		}
	}
	job, unit, ok, err := w.jobs.Claim(ctx, w.opts.Name, w.d.Clock.Now())
	if err != nil {
		return false, err
	}
	if !ok {
		return w.runDetails(ctx)
	}
	w.detailsTurn = w.details != nil
	log := w.log().With("job", job.ID, "unidad", unit.Key)
	log.Info("job tomado", "intento", job.Attempts, "pedido_por", job.RequestedBy)

	hbCtx, stopHB := context.WithCancel(ctx)
	go w.heartbeat(hbCtx, job.ID)
	var res domain.JobResult
	var openRun int64
	var runErr error
	if unit.Mode == domain.CoverageCount {
		res, runErr = w.count(ctx, unit)
	} else {
		res, openRun, runErr = w.crawl(ctx, log, unit)
	}
	stopHB()

	o := w.outcome(ctx, job, unit, res, openRun, runErr)
	if err := w.jobs.Complete(context.WithoutCancel(ctx), o); err != nil {
		return true, errors.Join(runErr, fmt.Errorf("cerrando el job %d: %w", job.ID, err))
	}
	w.alert(context.WithoutCancel(ctx), log, unit, o)
	log.Info("job terminado", "estado", o.Status, "paginas", res.Pages, "avisos_nuevos", res.Listings, "total_sitio", res.Total,
		"fichas", res.Details,
		"vuelta_terminada", res.Finished, "completa", res.Complete, "bajas", res.Delisted,
		"proxima", o.NextRunAt.Local().Format(time.DateTime))
	if o.Status == domain.JobQueued {
		return true, nil // apagado: no es un error del job
	}
	return true, runErr
}

// runDetails lee hasta detailBatch fichas de la cola. Los crawls tienen
// prioridad: entre tandas se vuelve a mirar la cola de cobertura.
func (w *Worker) runDetails(ctx context.Context) (bool, error) {
	if w.details == nil || w.d.Clock.Now().Before(w.detailsPausedUntil) {
		return false, nil
	}
	worked := false
	for range w.detailBatch {
		ran, err := w.details.RunOnce(ctx)
		worked = worked || ran
		if err != nil {
			if ports.IsChallenge(err) {
				w.detailsPausedUntil = w.d.Clock.Now().Add(detailRetryAfterChallenge)
				w.log().Warn("anti-bot leyendo fichas: se pausan", "hasta", w.detailsPausedUntil.Local().Format(time.TimeOnly))
			}
			return worked, err
		}
		if !ran {
			break
		}
	}
	return worked, nil
}

func (w *Worker) heartbeat(ctx context.Context, jobID int64) {
	for {
		if err := w.d.Sleeper.Sleep(ctx, w.opts.Heartbeat); err != nil {
			return
		}
		if err := w.jobs.Heartbeat(ctx, jobID, w.d.Clock.Now()); err != nil && ctx.Err() == nil {
			w.log().Warn("heartbeat", "job", jobID, "error", err)
		}
	}
}

// crawl recorre la unidad. Devuelve la corrida que queda abierta (0 si la
// vuelta terminó) para que el próximo job la retome.
func (w *Worker) crawl(ctx context.Context, log *slog.Logger, u domain.CoverageUnit) (domain.JobResult, int64, error) {
	var res domain.JobResult
	st := w.open(u.Query.Operation)
	defer func() {
		// La corrida abierta queda para el próximo job: no la cierra Close.
		st.DetachRun()
		if err := st.Close(); err != nil {
			log.Error("cerrando la sesión", "error", err)
		}
	}()
	if err := w.startOrResume(ctx, log, st, u); err != nil {
		return res, u.OpenRunID, err
	}
	res.RunID = st.CurrentRun()
	want, err := w.wantDetail(ctx, u)
	if err != nil {
		return res, st.CurrentRun(), err
	}
	stats, err := NewCrawl(w.d, st, w.checkpoints).Execute(ctx, CrawlInput{
		Query: u.Query, MaxPagesPerSearch: w.opts.MaxPagesPerSearch, SplitByPrice: true,
		MaxSplitDepth: w.opts.MaxSplitDepth, ResumeKey: u.Key,
		MaxConsecutiveChallenges: w.opts.MaxConsecutiveChallenges,
		WantDetail:               want,
	})
	res.Pages, res.Listings, res.Splits, res.Truncated, res.Resumed =
		stats.Pages, stats.NewListings, stats.Splits, stats.Truncated, stats.Resumed
	res.Details, res.DetailsBlocked = stats.Details, stats.DetailsBlocked
	if err != nil {
		// El checkpoint quedó guardado: el próximo job sigue en la misma corrida.
		return res, st.CurrentRun(), err
	}
	// La vuelta terminó. Es completa (marca bajas) si no se truncó ninguna
	// sub-búsqueda. Sin ninguna página leída (slug inválido: la fuente
	// redirige o da 404) no cuenta: marcaría como baja todo lo anterior.
	empty := stats.Pages == 0 && !stats.Resumed
	res.Finished, res.Complete = true, stats.Completed && stats.Truncated == 0 && !empty
	sum, err := st.FinishRun(context.WithoutCancel(ctx), res.Complete, w.d.Clock.Now())
	if err != nil {
		return res, 0, fmt.Errorf("cerrando la corrida: %w", err)
	}
	res.Seen, res.Delisted = sum.Seen, sum.Delisted
	if empty {
		return res, 0, ErrEmptyUnit
	}
	return res, 0, nil
}

// ErrEmptyUnit indica que una unidad no devolvió ninguna página.
var ErrEmptyUnit = errors.New("la unidad no devolvió ninguna página: ¿ubicación o tipo inválidos? (la fuente redirige o da 404)")

// count lee el total de avisos de la primera página de la unidad y lo
// guarda: 1 pedido, sin corrida ni checkpoint.
func (w *Worker) count(ctx context.Context, u domain.CoverageUnit) (domain.JobResult, error) {
	var res domain.JobResult
	out, err := NewSearchListings(w.d, discardExporter{}).Execute(ctx, SearchInput{Query: u.Query, Pages: 1})
	res.Pages = out.Pages
	if err != nil {
		return res, err
	}
	if out.Pages == 0 {
		return res, ErrEmptyUnit
	}
	res.Total, res.Finished, res.Complete = out.Paging.Total, true, true
	err = w.counts.RecordCount(context.WithoutCancel(ctx), u.Key, domain.MarketCount{
		Source: w.sourceID(u.Query), Operation: u.Query.Operation, PropertyType: u.Query.PropertyType, Location: u.Query.Location,
		Total: out.Paging.Total, At: w.d.Clock.Now(),
	})
	return res, err
}

// discardExporter descarta los avisos (las unidades de conteo solo leen el total).
type discardExporter struct{}

func (discardExporter) Write(context.Context, ...domain.Listing) error { return nil }
func (discardExporter) Close() error                                   { return nil }

// alert avisa a los canales de operación cuando una unidad llega a
// AlertAfterFailures fallas seguidas (una sola vez) y cuando se recupera.
func (w *Worker) alert(ctx context.Context, log *slog.Logger, u domain.CoverageUnit, o ports.JobOutcome) {
	th := w.opts.AlertAfterFailures
	e := domain.OpsEvent{At: o.At, Unit: u.Key, Status: o.Status, Failures: o.Failures, Error: o.Error}
	switch {
	case (o.Status == domain.JobBlocked || o.Status == domain.JobFailed) && o.Failures == th:
		e.Kind = domain.OpsUnitFailing
		next := o.NextRunAt
		e.NextRunAt = &next
	case o.Status == domain.JobDone && u.Failures >= th:
		e.Kind = domain.OpsUnitRecovered
	default:
		return
	}
	NotifyOps(ctx, log, w.ops, e)
}

// NotifyOps manda un evento a todos los canales; un canal que falla se
// registra en el log y no impide los demás.
func NotifyOps(ctx context.Context, log *slog.Logger, ns []ports.OpsNotifier, e domain.OpsEvent) {
	for _, n := range ns {
		if err := n.NotifyOps(ctx, e); err != nil {
			log.Error("aviso de operación", "canal", n.Name(), "evento", e.Kind, "error", err)
		}
	}
}

// wantDetail decide qué fichas visitar en la vuelta: todas si la unidad
// mide vistas; si no, las de los avisos que alguien sigue.
func (w *Worker) wantDetail(ctx context.Context, u domain.CoverageUnit) (func(domain.Listing) bool, error) {
	if u.Views {
		return func(domain.Listing) bool { return true }, nil
	}
	if w.followed == nil {
		return nil, nil
	}
	ids, err := w.followed(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return func(l domain.Listing) bool { return ids[l.Ref().String()] }, nil
}

// startOrResume retoma la corrida abierta de la unidad si hay un checkpoint
// para continuarla; si no, la cierra como incompleta y empieza otra.
func (w *Worker) startOrResume(ctx context.Context, log *slog.Logger, st CoverageSession, u domain.CoverageUnit) error {
	cp, hasCP, err := w.checkpoints.Load(ctx, u.Key)
	if err != nil {
		return err
	}
	resumable := hasCP && !cp.Completed
	if u.OpenRunID != 0 {
		if err := st.ResumeRun(ctx, u.OpenRunID); err != nil {
			log.Warn("no se pudo retomar la corrida; se empieza otra", "corrida", u.OpenRunID, "error", err)
		} else {
			if resumable {
				log.Info("retomando la vuelta", "corrida", u.OpenRunID, "pendientes", len(cp.Frontier), "vistos", len(cp.Seen))
				return nil
			}
			if _, err := st.FinishRun(ctx, false, w.d.Clock.Now()); err != nil {
				return err
			}
		}
	}
	if resumable {
		// Checkpoint sin corrida que lo acompañe: no sirve para calcular bajas
		// de la vuelta entera. Se descarta y se empieza de cero.
		if err := w.checkpoints.Save(ctx, u.Key, domain.CrawlState{Completed: true}); err != nil {
			return err
		}
	}
	return st.StartRun(ctx, u.Key, w.d.Clock.Now())
}

// outcome decide el estado del job y la próxima vuelta de la unidad.
func (w *Worker) outcome(ctx context.Context, job domain.Job, u domain.CoverageUnit, res domain.JobResult, openRun int64, err error) ports.JobOutcome {
	now := w.d.Clock.Now()
	o := ports.JobOutcome{JobID: job.ID, UnitKey: u.Key, Result: res, At: now, OpenRunID: openRun}
	switch {
	case err == nil:
		o.Status, o.Failures = domain.JobDone, 0
		started := now
		if job.StartedAt != nil {
			started = *job.StartedAt
		}
		o.NextRunAt = started.Add(u.Every)
		if res.Complete {
			o.CompletedAt = &now
		}
	case ctx.Err() != nil:
		// Apagado ordenado: el job vuelve a la cola y se retoma al arrancar.
		o.Status, o.Error = domain.JobQueued, "interrumpido: "+err.Error()
		o.NextRunAt, o.Failures = u.NextRunAt, u.Failures
	case ports.IsChallenge(err), errors.Is(err, ErrCrawlAborted):
		o.Status, o.Error, o.Failures = domain.JobBlocked, err.Error(), u.Failures+1
		o.NextRunAt = u.Backoff(now, o.Failures)
	default:
		o.Status, o.Error, o.Failures = domain.JobFailed, err.Error(), u.Failures+1
		o.NextRunAt = u.Backoff(now, o.Failures)
	}
	return o
}

// Scheduler encola las unidades vencidas y rescata los jobs de workers que
// murieron.
type Scheduler struct {
	d    Deps
	jobs ports.JobQueue
	// Tick es la frecuencia de revisión (default 1 min).
	Tick time.Duration
	// StaleAfter: un job en curso sin heartbeat por este tiempo vuelve a la
	// cola (default 10 min).
	StaleAfter time.Duration
	// compare refresca las comparaciones vencidas (opcional).
	compare *Compare
	details ports.DetailQueue
	// followed devuelve los avisos que alguien sigue (favoritos); sus fichas
	// se piden una vez por día para medir vistas (opcional).
	followed     func(context.Context) (map[string]bool, error)
	lastFollowed time.Time
}

// followedEvery es cada cuánto se revisa qué fichas seguidas hay que pedir.
const followedEvery = time.Hour

// WithFollowed hace que el scheduler pida todos los días la ficha de los
// avisos seguidos, por la cola de fichas (necesita WithComparisons).
func (s *Scheduler) WithFollowed(followed func(context.Context) (map[string]bool, error)) *Scheduler {
	s.followed = followed
	return s
}

// enqueueFollowed pide las fichas seguidas que no se leyeron en el último
// día. La cola descarta las que están frescas o ya pedidas.
func (s *Scheduler) enqueueFollowed(ctx context.Context, now time.Time) error {
	if s.followed == nil || s.details == nil || now.Sub(s.lastFollowed) < followedEvery {
		return nil
	}
	s.lastFollowed = now
	set, err := s.followed(ctx)
	if err != nil || len(set) == 0 {
		return err
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	n, err := s.details.EnqueueDetails(ctx, ids, detailPriorityMember, now.Add(-detailFresh), now)
	if n > 0 {
		s.d.logger().Info("fichas de avisos seguidos pedidas", "fichas", n)
	}
	return err
}

// WithComparisons hace que el scheduler refresque las comparaciones
// vencidas y rescate las fichas pedidas por workers caídos.
func (s *Scheduler) WithComparisons(c *Compare, q ports.DetailQueue) *Scheduler {
	s.compare, s.details = c, q
	return s
}

// NewScheduler construye el caso de uso.
func NewScheduler(d Deps, jobs ports.JobQueue) *Scheduler {
	return &Scheduler{d: d, jobs: jobs, Tick: time.Minute, StaleAfter: 10 * time.Minute}
}

// Check hace una revisión: rescata jobs colgados y encola lo vencido.
func (s *Scheduler) Check(ctx context.Context) (enqueued int, err error) {
	now := s.d.Clock.Now()
	stale, err := s.jobs.RequeueStale(ctx, now.Add(-s.StaleAfter))
	if err != nil {
		return 0, err
	}
	if stale > 0 {
		s.d.logger().Warn("jobs sin heartbeat devueltos a la cola", "jobs", stale)
	}
	n, err := s.jobs.EnqueueDue(ctx, now)
	if n > 0 {
		s.d.logger().Info("unidades encoladas", "jobs", n)
	}
	if err != nil || s.compare == nil {
		return n, err
	}
	if k, err := s.details.RequeueStaleDetails(ctx, now.Add(-s.StaleAfter)); err != nil {
		return n, err
	} else if k > 0 {
		s.d.logger().Warn("fichas sin heartbeat devueltas a la cola", "fichas", k)
	}
	if err := s.enqueueFollowed(ctx, now); err != nil {
		return n, err
	}
	_, err = s.compare.RefreshDue(ctx)
	return n, err
}

// Run revisa cada Tick hasta que se cancele ctx.
func (s *Scheduler) Run(ctx context.Context) error {
	for {
		if _, err := s.Check(ctx); err != nil && ctx.Err() == nil {
			s.d.logger().Error("scheduler", "error", err)
		}
		if err := s.d.Sleeper.Sleep(ctx, s.Tick); err != nil {
			return nil //nolint:nilerr // apagado ordenado
		}
	}
}

// sourceID es la fuente de una unidad (vacía = la fuente por defecto).
func (w *Worker) sourceID(q domain.SearchQuery) domain.SourceID {
	if q.Source != "" || w.d.Sources == nil {
		return q.Source
	}
	return w.d.Sources.Default().Info().ID
}
