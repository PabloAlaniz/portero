package sqlitestore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func withID(l domain.Listing, id string) domain.Listing {
	l.ID, l.URL = id, "https://x/"+id+".html"
	return l
}

// Tres corridas de la misma búsqueda: la segunda es parcial (no marca bajas),
// la tercera es completa y no ve al aviso B → B queda dado de baja. En una
// cuarta corrida B reaparece y se limpia la baja.
func TestRunsDetectDelistings(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	a, b := withID(listing(1_000_000, 0, t0), "10000001"), withID(listing(2_000_000, 0, t0), "10000002")
	area := 50.0
	a.Features.TotalAreaM2, b.Features.TotalAreaM2 = &area, &area
	run := func(day int, complete bool, ls ...domain.Listing) int {
		at := t0.Add(time.Duration(day) * 24 * time.Hour)
		if err := s.StartRun(ctx, "departamentos-alquiler-palermo", at); err != nil {
			t.Fatal(err)
		}
		for i := range ls {
			ls[i].ScrapedAt = at
		}
		if err := s.Write(ctx, ls...); err != nil {
			t.Fatal(err)
		}
		sum, err := s.FinishRun(ctx, complete, at)
		if err != nil {
			t.Fatal(err)
		}
		if sum.Seen != len(ls) {
			t.Errorf("día %d: seen=%d", day, sum.Seen)
		}
		if sum.Baseline != (day == 0) || sum.RunID != int64(day+1) {
			t.Errorf("día %d: baseline=%v run=%d", day, sum.Baseline, sum.RunID)
		}
		return sum.Delisted
	}
	if n := run(0, true, a, b); n != 0 {
		t.Errorf("primera corrida: bajas=%d", n)
	}
	if n := run(1, false, a); n != 0 {
		t.Errorf("corrida parcial no marca bajas: %d", n)
	}
	a2 := a
	a2.Prices = []domain.Price{{Amount: 900_000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}}
	if n := run(2, true, a2); n != 1 {
		t.Errorf("bajas=%d, want 1", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM listings WHERE delisted_at IS NOT NULL`); n != 1 {
		t.Errorf("listings con baja=%d", n)
	}

	// diff de la última corrida: una baja (B) y una baja de precio (A).
	id, started, ok, err := s.LastRun(ctx)
	if err != nil || !ok || id != 3 || !started.Equal(t0.Add(48*time.Hour)) {
		t.Fatalf("última corrida=%d %v %v %v", id, started, ok, err)
	}
	ch, err := s.ChangesInRun(ctx, id, started)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.New) != 0 || len(ch.Delisted) != 1 || ch.Delisted[0].ID != "10000002" || len(ch.PriceChanges) != 1 {
		t.Fatalf("cambios=%+v", ch)
	}
	if pc := ch.PriceChanges[0]; pc.ID != "10000001" || pc.Previous != 1_000_000 || pc.Current != 900_000 || pc.Pct() != -10 {
		t.Errorf("cambio=%+v", pc)
	}
	// Solo el activo entra en las estadísticas.
	ms, err := s.MarketSamples(ctx, domain.OperationRent)
	if err != nil || len(ms) != 1 || ms[0].AreaM2 != 50 {
		t.Errorf("muestras=%+v err=%v", ms, err)
	}
	// El mismo diff por tiempo da lo mismo (las corridas están a días).
	byTime, err := s.ChangesSince(ctx, t0.Add(48*time.Hour))
	if err != nil || len(byTime.New) != 0 || len(byTime.Delisted) != 1 || len(byTime.PriceChanges) != 1 {
		t.Errorf("por tiempo=%+v err=%v", byTime, err)
	}
	// La primera corrida trae los dos avisos como nuevos.
	first, _ := s.ChangesInRun(ctx, 1, t0)
	if len(first.New) != 2 {
		t.Errorf("nuevos en la 1ra corrida=%d", len(first.New))
	}

	// B reaparece: se limpia la baja.
	run(3, true, a2, b)
	if n := count(t, s, `SELECT COUNT(*) FROM listings WHERE delisted_at IS NOT NULL`); n != 0 {
		t.Errorf("la baja debería limpiarse al reaparecer: %d", n)
	}
}

func TestRunsAreScopedBySearch(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i, c := range []struct {
		key string
		ids []string
	}{{"palermo", []string{"10000001"}}, {"belgrano", []string{"20000001"}}} {
		at := t0.Add(time.Duration(i) * time.Hour)
		_ = s.StartRun(ctx, c.key, at)
		_ = s.Write(ctx, withID(listing(1, 0, at), c.ids[0]))
		sum, err := s.FinishRun(ctx, true, at)
		if err != nil || sum.Delisted != 0 {
			t.Errorf("%s: otra búsqueda no genera bajas: %+v %v", c.key, sum, err)
		}
	}
}
