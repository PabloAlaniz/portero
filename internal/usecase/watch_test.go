package usecase_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/sqlitestore"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type fakeNotifier struct {
	mu     sync.Mutex
	alerts []domain.Alert
	err    error
}

func (*fakeNotifier) Name() string { return "fake" }
func (n *fakeNotifier) Notify(_ context.Context, a domain.Alert) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.alerts = append(n.alerts, a)
	return n.err
}

func priced(id string, amount float64) domain.Listing {
	l := listings(id)[0]
	l.Prices = []domain.Price{{Amount: amount, Currency: domain.CurrencyARS, Operation: domain.OperationRent}}
	return l
}

// Primer ciclo: línea de base (sin alertas). Segundo ciclo: aparece C, se va
// B y A baja 10 % → una alerta con los tres cambios. La búsqueda rota (404)
// falla sin cortar a la otra.
func TestWatchAlertsOnChanges(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "watch.db")
	cycle := 0
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		if strings.Contains(u, "rota") {
			return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 404}, nil
		}
		page := domain.SearchResultPage{Paging: domain.Paging{Total: 2, TotalPages: 1, CurrentPage: 1}}
		if cycle == 0 { // OnCycle lo incrementa al terminar cada ciclo
			page.Listings = []domain.Listing{priced("10000001", 1_000_000), priced("10000002", 800_000)}
		} else {
			page.Listings = []domain.Listing{priced("10000001", 900_000), priced("10000003", 700_000)}
		}
		return ok(u, page)
	}}
	open := func(ctx context.Context, q domain.SearchQuery) (usecase.TrackedStore, error) {
		return sqlitestore.Open(ctx, db, q.Operation)
	}
	n := &fakeNotifier{}
	s := &sleeper{}
	w := usecase.NewWatch(deps(f, s), open, n)
	rules := domain.DefaultAlertRules()
	searches := []usecase.WatchSearch{
		{Name: "palermo", Key: "deptos-palermo", Query: palermo, Pages: 2, Rules: rules},
		{Name: "rota", Key: "rota", Query: domain.SearchQuery{Operation: domain.OperationRent, Location: "rota"}, Pages: 1, Rules: rules},
	}
	var all [][]usecase.WatchResult
	err := w.Run(ctx, searches, usecase.WatchOptions{
		Interval: time.Hour, Cycles: 2,
		OnCycle: func(_ int, r []usecase.WatchResult) { all = append(all, r); cycle++ },
	})
	if err == nil || !strings.Contains(err.Error(), "rota") {
		t.Errorf("err=%v (la búsqueda rota debería fallar)", err)
	}
	if len(all) != 2 || len(s.slept) != 1 || s.slept[0] != time.Hour {
		t.Fatalf("ciclos=%d esperas=%v", len(all), s.slept)
	}
	first, second := all[0][0], all[1][0]
	if !first.Baseline || first.Notified || first.New != 0 || !first.Complete {
		t.Errorf("ciclo 1=%+v", first)
	}
	if second.Baseline || !second.Notified || second.New != 1 || second.Delisted != 1 || second.Prices != 1 {
		t.Errorf("ciclo 2=%+v", second)
	}
	if all[0][1].Error == "" || all[1][1].Error == "" {
		t.Errorf("rota sin error: %+v", all)
	}
	if len(n.alerts) != 1 {
		t.Fatalf("alertas=%d", len(n.alerts))
	}
	a := n.alerts[0]
	if a.Search != "palermo" || a.Changes.New[0].ID != "10000003" || a.Changes.Delisted[0].ID != "10000002" ||
		a.Changes.PriceChanges[0].Pct() != -10 || !strings.HasSuffix(a.SearchURL, "departamentos-alquiler-palermo-orden-precio-ascendente.html") {
		t.Errorf("alerta=%+v", a)
	}
}

func TestWatchNotifierErrorAndRules(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "watch.db")
	calls := 0
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		calls++
		page := domain.SearchResultPage{Paging: domain.Paging{Total: 1, TotalPages: 1}}
		page.Listings = []domain.Listing{priced("10000001", 1_000_000)}
		if calls > 1 {
			page.Listings = append(page.Listings, priced("10000002", 1))
		}
		return ok(u, page)
	}}
	open := func(ctx context.Context, q domain.SearchQuery) (usecase.TrackedStore, error) {
		return sqlitestore.Open(ctx, db, q.Operation)
	}
	bad := &fakeNotifier{err: errors.New("caído")}
	good := &fakeNotifier{}
	w := usecase.NewWatch(deps(f, &sleeper{}), open, bad, good)
	s := []usecase.WatchSearch{{Name: "p", Key: "p", Query: palermo, Rules: domain.AlertRules{New: true}}}
	if _, err := w.Cycle(ctx, s); err != nil {
		t.Fatal(err)
	}
	res, err := w.Cycle(ctx, s)
	if err == nil || !strings.Contains(err.Error(), "notificador fake: caído") {
		t.Errorf("err=%v", err)
	}
	if len(good.alerts) != 1 || res[0].Notified {
		t.Errorf("el canal sano igual recibe la alerta: %d, notified=%v", len(good.alerts), res[0].Notified)
	}
	// Sin reglas que apliquen no se notifica.
	quiet := usecase.NewWatch(deps(f, &sleeper{}), open, good)
	s[0].Rules = domain.AlertRules{Delisted: true}
	if _, err := quiet.Cycle(ctx, s); err != nil || len(good.alerts) != 1 {
		t.Errorf("err=%v alertas=%d", err, len(good.alerts))
	}
	if err := usecase.NewWatch(deps(f, &sleeper{}), open).TestNotify(ctx, domain.Alert{}); err == nil {
		t.Error("TestNotify sin canales debería fallar")
	}
	if err := w.Run(ctx, nil, usecase.WatchOptions{Cycles: 1}); err == nil {
		t.Error("sin búsquedas debería fallar")
	}
	if err := w.Run(ctx, s, usecase.WatchOptions{}); err == nil {
		t.Error("sin intervalo debería fallar")
	}
}
