package usecase_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil/pgtest"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// movingClock es un reloj que el test adelanta a mano.
type movingClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movingClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *movingClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type coverageEnv struct {
	db    *pgstore.DB
	clock *movingClock
	unit  domain.CoverageUnit
	// site decide la respuesta de cada pedido (call cuenta desde 1 por worker).
	site func(u string, call int) (*ports.FetchResponse, error)
}

func newCoverageEnv(t *testing.T) *coverageEnv {
	t.Helper()
	db, err := pgstore.Connect(context.Background(), pgtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	e := &coverageEnv{db: db, clock: &movingClock{t: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)}, site: fakeSite}
	e.unit = domain.CoverageUnit{Key: "departamentos-alquiler-palermo", Query: palermo, Every: 7 * 24 * time.Hour, Enabled: true}
	if created, err := db.SaveUnit(context.Background(), e.unit, e.clock.Now()); err != nil || !created {
		t.Fatalf("SaveUnit: %v %v", created, err)
	}
	return e
}

// runJob corre un ciclo de scheduler + un job y devuelve el job cerrado.
func (e *coverageEnv) runJob(t *testing.T) domain.Job {
	t.Helper()
	ctx := context.Background()
	d := deps(&funcFetcher{fn: e.site}, &sleeper{})
	d.Clock = e.clock
	if _, err := usecase.NewScheduler(d, e.db).Check(ctx); err != nil {
		t.Fatal(err)
	}
	w := usecase.NewWorker(d, e.db, e.db, e.db,
		func(op domain.Operation) usecase.CoverageSession { return e.db.Exporter(op) },
		usecase.WorkerOptions{Name: "test/1", MaxPagesPerSearch: 3, MaxConsecutiveChallenges: 1, Heartbeat: time.Hour})
	ran, _ := w.RunOnce(ctx)
	if !ran {
		t.Fatal("no había job para correr")
	}
	jobs, err := e.db.Jobs(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%v err=%v", jobs, err)
	}
	return jobs[0]
}

func (e *coverageEnv) reload(t *testing.T) domain.CoverageUnit {
	t.Helper()
	u, ok, err := e.db.Unit(context.Background(), e.unit.Key)
	if err != nil || !ok {
		t.Fatalf("unidad: %v %v", ok, err)
	}
	return u
}

func TestWorkerResumesTheSameRunAfterBlock(t *testing.T) {
	ctx := context.Background()
	e := newCoverageEnv(t)

	// Job 1: el anti-bot bloquea desde el 3er pedido (pasa la 1ra página y la
	// partición, y se corta adentro de una sub-búsqueda).
	e.site = func(u string, call int) (*ports.FetchResponse, error) {
		if call >= 3 {
			return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare"}
		}
		return fakeSite(u, call)
	}
	j1 := e.runJob(t)
	u := e.reload(t)
	if j1.Status != domain.JobBlocked || u.Failures != 1 || u.OpenRunID == 0 {
		t.Fatalf("job1=%+v unidad=%+v", j1, u)
	}
	if want := e.clock.Now().Add(time.Hour); !u.NextRunAt.Equal(want) {
		t.Errorf("backoff: próxima=%s, want %s", u.NextRunAt, want)
	}
	firstRun := u.OpenRunID

	// Antes del backoff, el scheduler no la encola.
	if n, _ := e.db.EnqueueDue(ctx, e.clock.Now()); n != 0 {
		t.Errorf("encoló durante el backoff: %d", n)
	}

	// Job 2, pasada la hora: retoma en la misma corrida y termina la vuelta.
	e.site = fakeSite
	e.clock.add(time.Hour)
	j2 := e.runJob(t)
	u = e.reload(t)
	if j2.Status != domain.JobDone || j2.Result == nil || !j2.Result.Resumed || !j2.Result.Complete || j2.Result.RunID != firstRun {
		t.Fatalf("job2=%+v result=%+v", j2, j2.Result)
	}
	if u.OpenRunID != 0 || u.Failures != 0 || u.LastCompleteAt == nil || u.LastCompleteListings != 9 {
		t.Errorf("unidad tras la vuelta: %+v", u)
	}
	if want := j2.StartedAt.Add(7 * 24 * time.Hour); !u.NextRunAt.Equal(want) {
		t.Errorf("próxima vuelta=%s, want %s", u.NextRunAt, want)
	}
	var runs int
	_ = e.db.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM runs`).Scan(&runs)
	if runs != 1 {
		t.Errorf("una vuelta en dos jobs debería ser una sola corrida: %d", runs)
	}

	// Una semana después falta un aviso: la vuelta completa lo da de baja.
	e.clock.add(7 * 24 * time.Hour)
	e.site = func(u string, call int) (*ports.FetchResponse, error) {
		r, err := fakeSite(u, call)
		if err == nil {
			r.Body = []byte(strings.ReplaceAll(string(r.Body), `"10000021"`, `"10000099"`))
		}
		return r, err
	}
	j3 := e.runJob(t)
	if j3.Status != domain.JobDone || j3.Result.Delisted != 1 || j3.Result.Resumed {
		t.Fatalf("job3=%+v result=%+v", j3, j3.Result)
	}
	var delisted string
	_ = e.db.Pool().QueryRow(ctx, `SELECT id FROM listings WHERE delisted_at IS NOT NULL`).Scan(&delisted)
	if delisted != "zonaprop/10000021" {
		t.Errorf("baja=%q", delisted)
	}
}

func TestQueueNeverDuplicates(t *testing.T) {
	ctx := context.Background()
	e := newCoverageEnv(t)
	now := e.clock.Now()
	// Scheduler dos veces y "correr ahora": un solo job activo.
	n1, _ := e.db.EnqueueDue(ctx, now)
	n2, _ := e.db.EnqueueDue(ctx, now)
	_, ok, err := e.db.Enqueue(ctx, e.unit.Key, "admin@x", now)
	if n1 != 1 || n2 != 0 || ok || err != nil {
		t.Fatalf("encolados=%d,%d manual=%v err=%v", n1, n2, ok, err)
	}
	if _, _, err := e.db.Enqueue(ctx, "no-existe", "admin@x", now); err == nil {
		t.Error("encolar una unidad inexistente debería fallar")
	}
	// Dos workers a la vez: uno solo lo toma.
	var wg sync.WaitGroup
	got := make(chan bool, 2)
	for _, name := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, ok, err := e.db.Claim(ctx, name, now)
			if err != nil {
				t.Error(err)
			}
			got <- ok
		}()
	}
	wg.Wait()
	close(got)
	claimed := 0
	for ok := range got {
		if ok {
			claimed++
		}
	}
	if claimed != 1 {
		t.Fatalf("lo tomaron %d workers", claimed)
	}
	// Un worker que muere: sin heartbeat, el job vuelve a la cola.
	if n, _ := e.db.RequeueStale(ctx, now.Add(-time.Minute)); n != 0 {
		t.Errorf("rescató un job vivo: %d", n)
	}
	if n, _ := e.db.RequeueStale(ctx, now.Add(time.Minute)); n != 1 {
		t.Errorf("no rescató el job colgado: %d", n)
	}
	if _, _, ok, _ := e.db.Claim(ctx, "c", now); !ok {
		t.Error("el job rescatado debería poder tomarse")
	}
}

func TestPausedUnitIsNotScheduled(t *testing.T) {
	ctx := context.Background()
	e := newCoverageEnv(t)
	if err := e.db.SetEnabled(ctx, e.unit.Key, false); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.db.EnqueueDue(ctx, e.clock.Now()); n != 0 {
		t.Errorf("encoló una unidad pausada")
	}
	// Re-sembrar no pisa la agenda ni crea otra.
	e.unit.Enabled = true
	if created, err := e.db.SaveUnit(ctx, e.unit, e.clock.Now().Add(time.Hour)); created || err != nil {
		t.Errorf("re-sembrar: created=%v err=%v", created, err)
	}
	if err := e.db.SetEnabled(ctx, "no-existe", true); err == nil {
		t.Error("pausar una unidad inexistente debería fallar")
	}
}

func TestWorkerFailsOnEmptyUnit(t *testing.T) {
	e := newCoverageEnv(t)
	e.site = func(u string, _ int) (*ports.FetchResponse, error) {
		// La fuente redirige un slug inválido a una búsqueda más amplia.
		r, _ := ok(u, domain.SearchResultPage{Listings: listings("10000001")})
		r.FinalURL = "https://www.portal.test/departamentos-alquiler.html"
		return r, nil
	}
	j := e.runJob(t)
	u := e.reload(t)
	if j.Status != domain.JobFailed || !strings.Contains(j.Error, "ninguna página") || u.Failures != 1 || u.LastCompleteAt != nil {
		t.Fatalf("job=%+v unidad=%+v", j, u)
	}
}

func TestWorkerCountUnit(t *testing.T) {
	ctx := context.Background()
	e := newCoverageEnv(t)
	if err := e.db.SetEnabled(ctx, e.unit.Key, false); err != nil { // solo la de conteo
		t.Fatal(err)
	}
	e.unit = domain.CoverageUnit{
		Key: domain.CountKeyPrefix + "departamentos-alquiler-palermo", Mode: domain.CoverageCount,
		Query: palermo, Every: 24 * time.Hour, Enabled: true,
	}
	if _, err := e.db.SaveUnit(ctx, e.unit, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	var calls int
	e.site = func(u string, call int) (*ports.FetchResponse, error) {
		calls++
		return fakeSite(u, call)
	}
	j := e.runJob(t)
	if j.Status != domain.JobDone || j.Result.Total != 300 || calls != 1 {
		t.Fatalf("job=%+v result=%+v pedidos=%d", j, j.Result, calls)
	}
	u := e.reload(t)
	if u.LastCompleteListings != 300 || !u.NextRunAt.Equal(j.StartedAt.Add(24*time.Hour)) {
		t.Errorf("unidad=%+v", u)
	}
	var runs, listings int
	_ = e.db.Pool().QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM runs), (SELECT COUNT(*) FROM listings)`).Scan(&runs, &listings)
	if runs != 0 || listings != 0 {
		t.Errorf("un conteo no crea corridas ni avisos: runs=%d listings=%d", runs, listings)
	}

	// Bloqueado: backoff como cualquier unidad.
	e.clock.add(25 * time.Hour)
	e.site = func(u string, _ int) (*ports.FetchResponse, error) {
		return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare"}
	}
	if j := e.runJob(t); j.Status != domain.JobBlocked {
		t.Errorf("bloqueado: %+v", j)
	}
	if u := e.reload(t); u.Failures != 1 {
		t.Errorf("fallas=%d", u.Failures)
	}
}

// viewsParser simula fichas con 42 vistas.
type viewsParser struct{}

func (viewsParser) Name() string { return "views" }
func (viewsParser) ParseDetail(_ []byte, u string) (domain.Listing, error) {
	v, days := 42, 7
	return domain.Listing{Source: "zonaprop", ID: idFromURL(u), Views: &v, DaysOnline: &days}, nil
}

// runViewsJob corre un job con fichas que traen vistas; detail decide la
// respuesta a los pedidos de fichas.
func (e *coverageEnv) runViewsJob(t *testing.T, followed map[string]bool, detail func(u string) (*ports.FetchResponse, error)) domain.Job {
	t.Helper()
	ctx := context.Background()
	site := func(u string, call int) (*ports.FetchResponse, error) {
		if strings.Contains(u, "/propiedades/") {
			return detail(u)
		}
		return fakeSite(u, call)
	}
	d := deps(&funcFetcher{fn: site}, &sleeper{})
	d.Clock = e.clock
	d = withDetail(d, viewsParser{})
	if _, err := usecase.NewScheduler(d, e.db).Check(ctx); err != nil {
		t.Fatal(err)
	}
	w := usecase.NewWorker(d, e.db, e.db, e.db,
		func(op domain.Operation) usecase.CoverageSession { return e.db.Exporter(op) },
		usecase.WorkerOptions{Name: "test/1", MaxPagesPerSearch: 3, MaxConsecutiveChallenges: 1, Heartbeat: time.Hour}).
		WithFollowed(func(context.Context) (map[string]bool, error) { return followed, nil })
	if ran, _ := w.RunOnce(ctx); !ran {
		t.Fatal("no había job")
	}
	jobs, _ := e.db.Jobs(ctx, 1)
	return jobs[0]
}

func countViews(t *testing.T, e *coverageEnv) int {
	t.Helper()
	var n int
	_ = e.db.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM listings WHERE views = 42`).Scan(&n)
	return n
}

func TestWorkerMeasuresViews(t *testing.T) {
	okDetail := func(u string) (*ports.FetchResponse, error) {
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: []byte("ficha")}, nil
	}
	// Zona sin vistas: solo el aviso seguido.
	e := newCoverageEnv(t)
	j := e.runViewsJob(t, map[string]bool{"zonaprop/10000011": true}, okDetail)
	if j.Status != domain.JobDone || j.Result.Details != 1 || countViews(t, e) != 1 {
		t.Fatalf("seguidos: job=%+v vistas=%d", j.Result, countViews(t, e))
	}

	// Zona con vistas: todas las fichas (9 avisos).
	e = newCoverageEnv(t)
	e.unit.Views = true
	if _, err := e.db.SaveUnit(context.Background(), e.unit, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	j = e.runViewsJob(t, nil, okDetail)
	if j.Result.Details != 9 || countViews(t, e) != 9 {
		t.Fatalf("zona con vistas: job=%+v vistas=%d", j.Result, countViews(t, e))
	}

	// Fichas bloqueadas: la vuelta sigue (precios, bajas) y deja de pedirlas.
	e = newCoverageEnv(t)
	e.unit.Views = true
	_, _ = e.db.SaveUnit(context.Background(), e.unit, e.clock.Now())
	var detailCalls int
	j = e.runViewsJob(t, nil, func(u string) (*ports.FetchResponse, error) {
		detailCalls++
		return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare"}
	})
	if j.Status != domain.JobDone || !j.Result.Complete || !j.Result.DetailsBlocked || j.Result.Details != 0 {
		t.Fatalf("bloqueo de fichas: %+v", j.Result)
	}
	if detailCalls > 3 { // una ficha con sus reintentos, no todas
		t.Errorf("siguió pidiendo fichas: %d pedidos", detailCalls)
	}
}

// opsRecorder guarda los eventos de operación.
type opsRecorder struct {
	mu     sync.Mutex
	events []domain.OpsEvent
}

func (*opsRecorder) Name() string { return "test" }
func (r *opsRecorder) NotifyOps(_ context.Context, e domain.OpsEvent) error {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	return nil
}

func TestWorkerAlertsOnRepeatedFailures(t *testing.T) {
	ctx := context.Background()
	e := newCoverageEnv(t)
	rec := &opsRecorder{}
	run := func(blocked bool) domain.Job {
		site := fakeSite
		if blocked {
			site = func(u string, _ int) (*ports.FetchResponse, error) {
				return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare"}
			}
		}
		d := deps(&funcFetcher{fn: site}, &sleeper{})
		d.Clock = e.clock
		_, _ = usecase.NewScheduler(d, e.db).Check(ctx)
		w := usecase.NewWorker(d, e.db, e.db, e.db,
			func(op domain.Operation) usecase.CoverageSession { return e.db.Exporter(op) },
			usecase.WorkerOptions{Name: "t", MaxPagesPerSearch: 3, MaxConsecutiveChallenges: 1, Heartbeat: time.Hour}).WithOps(rec)
		if ran, _ := w.RunOnce(ctx); !ran {
			t.Fatal("no había job")
		}
		jobs, _ := e.db.Jobs(ctx, 1)
		e.clock.add(24 * time.Hour) // pasado el backoff (1h, 2h, 4h, 8h)
		return jobs[0]
	}
	for i := 1; i <= 4; i++ {
		if j := run(true); j.Status != domain.JobBlocked {
			t.Fatalf("intento %d: %+v", i, j)
		}
	}
	// Una sola alerta: al llegar a la 3ª falla (no en la 1ª, 2ª ni 4ª).
	if len(rec.events) != 1 || rec.events[0].Kind != domain.OpsUnitFailing || rec.events[0].Failures != 3 ||
		rec.events[0].NextRunAt == nil || rec.events[0].Unit != e.unit.Key {
		t.Fatalf("eventos=%+v", rec.events)
	}
	if j := run(false); j.Status != domain.JobDone {
		t.Fatalf("recuperación: %+v", j)
	}
	if len(rec.events) != 2 || rec.events[1].Kind != domain.OpsUnitRecovered {
		t.Fatalf("eventos=%+v", rec.events)
	}
}
