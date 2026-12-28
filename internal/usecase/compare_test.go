package usecase_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil/pgtest"
	"github.com/pabloalaniz/portero/internal/usecase"
)

const targetURL = "https://www.portal.test/propiedades/clasificado/veclapin-duplex-exclusivo-60024910.html"

// compareParser simula fichas: el aviso comparado bajó a USD 140.000; todas
// traen vistas (las del comparado, 30 en 10 días).
type compareParser struct{ views atomic.Int32 }

func (*compareParser) Name() string { return "compare" }
func (p *compareParser) ParseDetail(_ []byte, u string) (domain.Listing, error) {
	id := idFromURL(u)
	v, days := int(p.views.Add(10)), 10
	l := domain.Listing{Source: "zonaprop", ID: id, URL: u, Views: &v, DaysOnline: &days}
	if id == "60024910" {
		area, rooms := 70.0, 3
		l.Title, l.PropertyType, l.PostingType = "Dúplex exclusivo con terraza", "Departamentos", "PROPERTY"
		l.Prices = []domain.Price{{Amount: 140_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}}
		l.Features = domain.Features{TotalAreaM2: &area, Rooms: &rooms}
		l.Geo = &domain.GeoPoint{Lat: -34.6, Lon: -58.4}
		v = 30
	}
	return l, nil
}

type compareEnv struct {
	db     *pgstore.DB
	clock  *movingClock
	parser *compareParser
	fetch  *funcFetcher
	user   int64
	// blocked hace que las fichas respondan con el anti-bot.
	blocked atomic.Bool
}

func newCompareEnv(t *testing.T) *compareEnv {
	t.Helper()
	ctx := context.Background()
	db, err := pgstore.Connect(ctx, pgtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	e := &compareEnv{db: db, clock: &movingClock{t: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)}, parser: &compareParser{}}
	e.fetch = &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		if e.blocked.Load() {
			return nil, &ports.ChallengeError{URL: u, StatusCode: 403, Provider: "cloudflare"}
		}
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: []byte("ficha")}, nil
	}}
	u, err := db.CreateUser(ctx, domain.User{Email: "ana@x.com", Role: domain.RoleUser, CreatedAt: e.clock.Now()}, "x")
	if err != nil {
		t.Fatal(err)
	}
	e.user = u.ID
	// La zona: el aviso (de una vuelta anterior, a USD 150.000) y tres
	// vecinos; uno es una casa (otro tipo).
	mk := func(id, typ string, lat, price, area float64) domain.Listing {
		rooms := 3
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://www.portal.test/propiedades/clasificado/x-" + id + ".html", Title: "Aviso " + id,
			PropertyType: typ, PostingType: "PROPERTY",
			Prices:    []domain.Price{{Amount: price, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Features:  domain.Features{TotalAreaM2: &area, Rooms: &rooms},
			Geo:       &domain.GeoPoint{Lat: lat, Lon: -58.4},
			ScrapedAt: e.clock.Now().Add(-72 * time.Hour),
		}
	}
	if err := db.Exporter(domain.OperationSale).Write(ctx,
		mk("60024910", "Departamentos", -34.6, 150_000, 70),
		mk("60000001", "Departamentos", -34.605, 120_000, 70),
		mk("60000002", "Departamentos", -34.61, 130_000, 65),
		mk("60000003", "Casas", -34.601, 300_000, 70),
	); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *compareEnv) deps() usecase.Deps {
	d := deps(e.fetch, &sleeper{})
	d.Clock = e.clock
	d = withDetail(d, e.parser)
	d.Retry.MaxAttempts = 1
	return d
}

func TestCompareEndToEnd(t *testing.T) {
	ctx := context.Background()
	e := newCompareEnv(t)
	cmp := usecase.NewCompare(e.deps(), e.db)

	res, err := cmp.Create(ctx, usecase.CompareRequest{
		Listing: targetURL, Criteria: domain.DefaultCompareCriteria(), UserID: e.user, QueueDetails: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Comparison.Members != 2 || res.Queued != 2 || res.FetchErr != nil {
		t.Fatalf("resultado = %+v", res)
	}

	// Los workers leen las fichas cuando no hay jobs de cobertura.
	d := e.deps()
	w := usecase.NewWorker(d, e.db, e.db, e.db,
		func(op domain.Operation) usecase.CoverageSession { return e.db.Exporter(op) },
		usecase.WorkerOptions{Name: "test/1"}).
		WithDetails(usecase.NewDetailRefresher(d, e.db, e.db, "test/1"), 10)
	if ran, err := w.RunOnce(ctx); !ran || err != nil {
		t.Fatalf("RunOnce = %v %v", ran, err)
	}
	if ran, _ := w.RunOnce(ctx); ran {
		t.Error("la cola debería estar vacía")
	}

	v, err := cmp.Get(ctx, e.user, res.Comparison.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pending != 0 || len(v.Members) != 2 || v.Target.Row.Price != 140_000 || len(v.TargetChanges) != 1 {
		t.Fatalf("vista = pendientes %d, miembros %d, precio %v, cambios %d", v.Pending, len(v.Members), v.Target.Row.Price, len(v.TargetChanges))
	}
	if v.Members[0].Row.ID != "zonaprop/60000001" || v.Members[0].DistanceM < 500 || v.Members[0].DistanceM > 600 {
		t.Errorf("más cercano = %s a %.0f m", v.Members[0].Row.ID, v.Members[0].DistanceM)
	}
	m, _ := v.Summary.Metric(domain.MetricPricePerM2)
	if m.N != 2 || m.Target != 2000 || m.Rank != 75 { // 1.714 y 2.000 (empate: cuenta la mitad)
		t.Errorf("precio/m² = %+v", m)
	}
	if vpd, _ := v.Summary.Metric(domain.MetricViewsPerDay); vpd.N != 2 || !vpd.HasTarget || vpd.Target != 3 {
		t.Errorf("vistas/día = %+v", vpd)
	}
	if _, err := cmp.Get(ctx, e.user+1, res.Comparison.ID); !errors.Is(err, usecase.ErrNotFound) {
		t.Errorf("la de otro usuario: %v", err)
	}

	// Al día siguiente el scheduler refresca: aparece un vecino nuevo y se
	// vuelven a pedir las fichas.
	area, rooms := 72.0, 3
	if err := e.db.Exporter(domain.OperationSale).Write(ctx, domain.Listing{
		Source: "zonaprop",
		ID:     "60000004", URL: "https://www.portal.test/propiedades/clasificado/x-60000004.html", PropertyType: "Departamentos",
		Prices:   []domain.Price{{Amount: 125_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
		Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms}, Geo: &domain.GeoPoint{Lat: -34.598, Lon: -58.4},
		ScrapedAt: e.clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	e.clock.add(25 * time.Hour)
	sched := usecase.NewScheduler(e.deps(), e.db).WithComparisons(usecase.NewCompare(e.deps(), e.db), e.db)
	if _, err := sched.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := cmp.Pending(ctx, e.user, res.Comparison.ID); n != 4 {
		t.Errorf("pendientes tras refrescar = %d (aviso + 3)", n)
	}

	// Anti-bot: la ficha vuelve a la cola y el worker deja de pedir.
	e.blocked.Store(true)
	before := len(e.fetch.calls)
	if _, err := w.RunOnce(ctx); !ports.IsChallenge(err) {
		t.Fatalf("err = %v", err)
	}
	if ran, _ := w.RunOnce(ctx); ran || len(e.fetch.calls) != before+1 {
		t.Errorf("tras el bloqueo no debería pedir más (pedidos %d)", len(e.fetch.calls)-before)
	}
	if n, _ := cmp.Pending(ctx, e.user, res.Comparison.ID); n != 4 {
		t.Errorf("la bloqueada sigue pendiente: %d", n)
	}
}

func TestCompareErrors(t *testing.T) {
	ctx := context.Background()
	e := newCompareEnv(t)
	cmp := usecase.NewCompare(e.deps(), e.db)
	crit := domain.DefaultCompareCriteria()

	if _, err := cmp.Create(ctx, usecase.CompareRequest{Listing: targetURL, Criteria: domain.CompareCriteria{RadiusM: 50}}); !errors.Is(err, domain.ErrInvalidCompare) {
		t.Errorf("radio inválido: %v", err)
	}
	if _, err := cmp.Create(ctx, usecase.CompareRequest{Listing: "  ", Criteria: crit}); err == nil {
		t.Error("vacío debería fallar")
	}
	// Ficha bloqueada pero el aviso está en la base: sigue con lo guardado.
	e.blocked.Store(true)
	res, err := cmp.Create(ctx, usecase.CompareRequest{Listing: targetURL, Criteria: crit, UserID: e.user})
	if err != nil || !ports.IsChallenge(res.FetchErr) || res.Comparison.Members != 2 {
		t.Fatalf("con lo guardado: %+v %v", res, err)
	}
	// Bloqueada y no está en la base: error.
	_, err = cmp.Create(ctx, usecase.CompareRequest{Listing: "https://www.portal.test/propiedades/clasificado/x-61111111.html", Criteria: crit, UserID: e.user})
	if !errors.Is(err, usecase.ErrListingNotStored) {
		t.Errorf("no guardado: %v", err)
	}
	// Sin coordenadas no hay comparación.
	e.blocked.Store(false)
	if _, err := e.db.Pool().Exec(ctx, `UPDATE listings SET lat = NULL, lon = NULL, data = data - 'geo' WHERE id = 'zonaprop/60000001'`); err != nil {
		t.Fatal(err)
	}
	_, err = cmp.Create(ctx, usecase.CompareRequest{Listing: "60000001", Criteria: crit, UserID: e.user, SkipFetch: true})
	if !errors.Is(err, domain.ErrNoGeo) || !strings.Contains(err.Error(), "mapa") {
		t.Errorf("sin mapa: %v", err)
	}
}

// Con jobs de cobertura y fichas en cola a la vez, el worker alterna: una
// cola larga de crawls no deja las fichas esperando horas.
func TestWorkerAlternatesJobsAndDetails(t *testing.T) {
	ctx := context.Background()
	e := newCompareEnv(t)
	cmp := usecase.NewCompare(e.deps(), e.db)
	res, err := cmp.Create(ctx, usecase.CompareRequest{
		Listing: targetURL, Criteria: domain.DefaultCompareCriteria(), UserID: e.user, QueueDetails: true, SkipFetch: true,
	})
	if err != nil || res.Queued != 2 {
		t.Fatalf("Create = %+v %v", res, err)
	}
	for _, loc := range []string{"palermo", "belgrano"} {
		q := palermo
		q.Location = loc
		if _, err := e.db.SaveUnit(ctx, domain.CoverageUnit{Key: loc, Query: q, Every: 7 * 24 * time.Hour, Enabled: true}, e.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	d := e.deps()
	if n, err := usecase.NewScheduler(d, e.db).Check(ctx); err != nil || n != 2 {
		t.Fatalf("encoladas = %d %v", n, err)
	}
	w := usecase.NewWorker(d, e.db, e.db, e.db,
		func(op domain.Operation) usecase.CoverageSession { return e.db.Exporter(op) },
		usecase.WorkerOptions{Name: "test/1", Heartbeat: time.Hour}).
		WithDetails(usecase.NewDetailRefresher(d, e.db, e.db, "test/1"), 1)
	pending := func() int {
		n, err := cmp.Pending(ctx, e.user, res.Comparison.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	jobsLeft := func() int {
		jobs, _ := e.db.Jobs(ctx, 10)
		n := 0
		for _, j := range jobs {
			if j.Status == domain.JobQueued {
				n++
			}
		}
		return n
	}
	// job, ficha, job, ficha.
	want := []struct{ jobs, details int }{{1, 2}, {1, 1}, {0, 1}, {0, 0}}
	for i, st := range want {
		if ran, _ := w.RunOnce(ctx); !ran {
			t.Fatalf("paso %d: no corrió nada", i)
		}
		if j, p := jobsLeft(), pending(); j != st.jobs || p != st.details {
			t.Fatalf("paso %d: jobs en cola %d, fichas %d; want %d y %d", i, j, p, st.jobs, st.details)
		}
	}
}
