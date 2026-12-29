package querycache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// fakeQuery cuenta las consultas que llegan a la base.
type fakeQuery struct {
	ports.ListingQuery
	stats, series, top atomic.Int32
	err                error
	gate               chan struct{}
}

func (f *fakeQuery) FilterStats(_ context.Context, fl domain.ListingFilter) ([]domain.FilterStats, error) {
	f.stats.Add(1)
	if f.gate != nil {
		<-f.gate
	}
	if f.err != nil {
		return nil, f.err
	}
	return []domain.FilterStats{{Currency: domain.Currency(fl.Operation)}}, nil
}

func (f *fakeQuery) Series(_ context.Context, _ domain.ListingFilter, cur domain.Currency, _ int, _ time.Time) (domain.Series, error) {
	f.series.Add(1)
	return domain.Series{Currency: cur}, nil
}

func (f *fakeQuery) TopViewed(context.Context, domain.ListingFilter, int) ([]domain.ListingRow, int, error) {
	f.top.Add(1)
	return []domain.ListingRow{{ID: "zonaprop/1"}}, 7, nil
}

func TestCacheReusesResultUntilTTL(t *testing.T) {
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	q := &fakeQuery{}
	c := New(q, time.Minute, func() time.Time { return now })
	ctx := context.Background()
	rent := domain.ListingFilter{Operation: domain.OperationRent}

	for range 3 {
		if _, err := c.FilterStats(ctx, rent); err != nil {
			t.Fatal(err)
		}
	}
	if got := q.stats.Load(); got != 1 {
		t.Fatalf("consultas con el mismo filtro = %d, quiero 1", got)
	}

	// Otro filtro es otra entrada.
	st, err := c.FilterStats(ctx, domain.ListingFilter{Operation: domain.OperationSale})
	if err != nil || len(st) != 1 || st[0].Currency != domain.Currency(domain.OperationSale) {
		t.Fatalf("filtro distinto: %v, %v", st, err)
	}
	if got := q.stats.Load(); got != 2 {
		t.Fatalf("consultas = %d, quiero 2", got)
	}

	now = now.Add(time.Minute)
	if _, err := c.FilterStats(ctx, rent); err != nil {
		t.Fatal(err)
	}
	if got := q.stats.Load(); got != 3 {
		t.Fatalf("vencido el TTL se vuelve a consultar: %d, quiero 3", got)
	}
}

func TestCacheIgnoresNowInSeriesKey(t *testing.T) {
	q := &fakeQuery{}
	c := New(q, time.Minute, nil)
	f := domain.ListingFilter{Operation: domain.OperationSale}
	for i := range 3 {
		s, err := c.Series(context.Background(), f, domain.CurrencyUSD, 26, time.Now().Add(time.Duration(i)*time.Second))
		if err != nil || s.Currency != domain.CurrencyUSD {
			t.Fatalf("serie: %v, %v", s, err)
		}
	}
	if _, err := c.Series(context.Background(), f, domain.CurrencyUSD, 52, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := q.series.Load(); got != 2 {
		t.Fatalf("consultas = %d, quiero 2 (una por cantidad de semanas)", got)
	}
}

func TestCacheKeepsBothTopViewedResults(t *testing.T) {
	q := &fakeQuery{}
	c := New(q, time.Minute, nil)
	for range 2 {
		rows, base, err := c.TopViewed(context.Background(), domain.ListingFilter{Operation: domain.OperationRent}, 10)
		if err != nil || len(rows) != 1 || base != 7 {
			t.Fatalf("más vistos: %v, %d, %v", rows, base, err)
		}
	}
	if got := q.top.Load(); got != 1 {
		t.Fatalf("consultas = %d, quiero 1", got)
	}
}

func TestCacheDoesNotStoreErrors(t *testing.T) {
	q := &fakeQuery{err: errors.New("sin base")}
	c := New(q, time.Minute, nil)
	f := domain.ListingFilter{Operation: domain.OperationRent}
	if _, err := c.FilterStats(context.Background(), f); err == nil {
		t.Fatal("quiero el error de la base")
	}
	q.err = nil
	if _, err := c.FilterStats(context.Background(), f); err != nil {
		t.Fatalf("después del error se vuelve a consultar: %v", err)
	}
	if got := q.stats.Load(); got != 2 {
		t.Fatalf("consultas = %d, quiero 2", got)
	}
}

func TestCacheSharesConcurrentLoad(t *testing.T) {
	q := &fakeQuery{gate: make(chan struct{})}
	c := New(q, time.Minute, nil)
	f := domain.ListingFilter{Operation: domain.OperationRent}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.FilterStats(context.Background(), f); err != nil {
				t.Error(err)
			}
		}()
	}
	// Con la primera consulta frenada, las demás esperan su resultado.
	for q.stats.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(q.gate)
	wg.Wait()
	if got := q.stats.Load(); got != 1 {
		t.Fatalf("consultas simultáneas iguales = %d, quiero 1", got)
	}
}

func TestCacheBoundsEntries(t *testing.T) {
	q := &fakeQuery{}
	c := New(q, time.Minute, nil)
	for i := range maxEntries + 10 {
		f := domain.ListingFilter{Operation: domain.OperationRent, PriceMin: float64(i + 1), Currency: domain.CurrencyUSD}
		if _, err := c.FilterStats(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(c.entries); n > maxEntries {
		t.Fatalf("entradas = %d, tope %d", n, maxEntries)
	}
}

type fakeFreshness struct{ calls atomic.Int32 }

func (f *fakeFreshness) Freshness(context.Context, time.Time) (domain.FreshnessReport, error) {
	return domain.FreshnessReport{Contributions30d: int(f.calls.Add(1))}, nil
}

func TestFreshnessReusesReportUntilTTL(t *testing.T) {
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	q := &fakeFreshness{}
	c := NewFreshness(q, 0, func() time.Time { return now })
	ctx := context.Background()
	for range 3 {
		if rep, err := c.Freshness(ctx, now); err != nil || rep.Contributions30d != 1 {
			t.Fatalf("informe = %+v, %v", rep, err)
		}
		now = now.Add(4 * time.Minute)
	}
	now = now.Add(FreshnessTTL)
	if rep, _ := c.Freshness(ctx, now); rep.Contributions30d != 2 {
		t.Errorf("vencido el plazo no se recalculó: %+v", rep)
	}
}
