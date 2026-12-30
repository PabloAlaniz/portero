package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type fakeRates struct {
	calls int
	err   error
	saved *domain.ExchangeRate
}

func (f *fakeRates) OfficialRate(context.Context) (domain.ExchangeRate, error) {
	f.calls++
	return domain.ExchangeRate{ARSPerUSD: 1600 + float64(f.calls), Source: "BCRA"}, f.err
}

func (f *fakeRates) SaveExchangeRate(_ context.Context, r domain.ExchangeRate) error {
	f.saved = &r
	return nil
}

func (f *fakeRates) ExchangeRate(context.Context) (domain.ExchangeRate, bool, error) {
	if f.saved == nil {
		return domain.ExchangeRate{}, false, nil
	}
	return *f.saved, true, nil
}

func TestExchangeRatesOncePerDay(t *testing.T) {
	ctx := context.Background()
	c := &movingClock{t: time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)}
	f := &fakeRates{}
	refresh := func(wantUpdated bool, wantRate float64, wantCalls int) {
		t.Helper()
		// Un caso de uso nuevo cada vez: reiniciar no repite la consulta.
		r, updated, err := usecase.NewExchangeRates(usecase.Deps{Clock: c}, f, f).Refresh(ctx)
		if (err != nil) != (f.err != nil && f.calls == wantCalls && !wantUpdated) || updated != wantUpdated || r.ARSPerUSD != wantRate || f.calls != wantCalls {
			t.Fatalf("%s: %+v updated=%v err=%v calls=%d", c.t, r, updated, err, f.calls)
		}
	}
	refresh(true, 1601, 1)
	c.t = time.Date(2026, 12, 31, 2, 59, 0, 0, time.UTC) // 23:59 en Argentina: sigue siendo el 30
	refresh(false, 1601, 1)
	c.t = c.t.Add(2 * time.Minute) // ya es 31, pero el BCRA no responde
	f.err = errors.New("sin red")
	refresh(false, 1601, 2)
	f.err = nil
	refresh(true, 1603, 3)
	refresh(false, 1603, 3)
}

func TestExchangeRatesRunStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fakeRates{}
	d := usecase.Deps{Clock: clock{}, Sleeper: &sleeper{}}
	if err := usecase.NewExchangeRates(d, f, f).Run(ctx); err != nil {
		t.Fatal(err)
	}
}
