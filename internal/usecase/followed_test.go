package usecase

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// detailSpy anota las fichas pedidas.
type detailSpy struct {
	ports.DetailQueue
	calls      [][]string
	priorities []int
	freshAfter []time.Time
}

func (d *detailSpy) EnqueueDetails(_ context.Context, ids []string, priority int, freshAfter, _ time.Time) (int, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	d.calls = append(d.calls, ids)
	d.priorities = append(d.priorities, priority)
	d.freshAfter = append(d.freshAfter, freshAfter)
	return len(ids), nil
}

type favRepoStub struct {
	ports.FavoritesRepo
	added []string
}

func (r *favRepoStub) AddFavorite(_ context.Context, _, _ int64, listingID string, _ time.Time) error {
	r.added = append(r.added, listingID)
	return nil
}

type clockAt struct{ t time.Time }

func (c clockAt) Now() time.Time { return c.t }

// Guardar un favorito pide su ficha en el momento, con prioridad.
func TestFavoriteRequestsDetail(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	repo, spy := &favRepoStub{}, &detailSpy{}
	f := NewFavorites(repo, clockAt{now}).WithDetails(spy)
	if err := f.Add(context.Background(), 1, 2, "zonaprop/7"); err != nil {
		t.Fatal(err)
	}
	if len(repo.added) != 1 || len(spy.calls) != 1 || spy.calls[0][0] != "zonaprop/7" {
		t.Fatalf("guardado=%v pedidos=%v", repo.added, spy.calls)
	}
	if spy.priorities[0] != detailPriorityTarget || !spy.freshAfter[0].Equal(now.Add(-detailFresh)) {
		t.Errorf("prioridad=%d fresca_desde=%v", spy.priorities[0], spy.freshAfter[0])
	}

	// Sin cola (servidor sin workers) guardar sigue andando.
	if err := NewFavorites(repo, clockAt{now}).Add(context.Background(), 1, 2, "zonaprop/8"); err != nil {
		t.Fatal(err)
	}
}

// El scheduler pide las fichas de los avisos seguidos, a lo sumo una vez
// por hora (la cola descarta las que ya están frescas).
func TestSchedulerEnqueuesFollowed(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	spy := &detailSpy{}
	asked := 0
	s := NewScheduler(Deps{Clock: clockAt{now}}, nil)
	s.details = spy
	s.WithFollowed(func(context.Context) (map[string]bool, error) {
		asked++
		return map[string]bool{"zonaprop/2": true, "zonaprop/1": true}, nil
	})
	ctx := context.Background()
	for _, at := range []time.Time{now, now.Add(10 * time.Minute), now.Add(59 * time.Minute)} {
		if err := s.enqueueFollowed(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 || len(spy.calls) != 1 || !slices.Equal(spy.calls[0], []string{"zonaprop/1", "zonaprop/2"}) {
		t.Fatalf("dentro de la hora: consultas=%d pedidos=%v", asked, spy.calls)
	}
	if err := s.enqueueFollowed(ctx, now.Add(61*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if asked != 2 || len(spy.calls) != 2 {
		t.Fatalf("pasada la hora: consultas=%d pedidos=%d", asked, len(spy.calls))
	}

	// Sin avisos seguidos no se pide nada.
	empty := NewScheduler(Deps{Clock: clockAt{now}}, nil)
	empty.details = spy
	empty.WithFollowed(func(context.Context) (map[string]bool, error) { return nil, nil })
	if err := empty.enqueueFollowed(ctx, now); err != nil || len(spy.calls) != 2 {
		t.Fatalf("sin seguidos: %v, pedidos=%d", err, len(spy.calls))
	}
}
