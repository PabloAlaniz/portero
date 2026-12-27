package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type fakeBackups struct {
	at time.Time
	ok bool
}

func (f *fakeBackups) LatestBackup(context.Context) (time.Time, bool, error) { return f.at, f.ok, nil }

func TestBackupMonitor(t *testing.T) {
	ctx := context.Background()
	clk := &movingClock{t: time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)}
	b := &fakeBackups{}
	rec := &opsRecorder{}
	m := usecase.NewBackupMonitor(usecase.Deps{Clock: clk, Sleeper: &sleeper{}}, b, rec)

	// Sin ningún backup: avisa una vez, no en cada revisión.
	for range 3 {
		if stale, err := m.Check(ctx); !stale || err != nil {
			t.Fatalf("sin backup: stale=%v err=%v", stale, err)
		}
	}
	if len(rec.events) != 1 || rec.events[0].Kind != domain.OpsBackupStale || rec.events[0].LastBackupAt != nil {
		t.Fatalf("eventos=%+v", rec.events)
	}
	// Aparece un backup reciente: avisa la recuperación.
	b.at, b.ok = clk.Now().Add(-time.Hour), true
	if stale, _ := m.Check(ctx); stale || len(rec.events) != 2 || rec.events[1].Kind != domain.OpsBackupRecovered {
		t.Fatalf("recuperación: %+v", rec.events)
	}
	// Pasan 27 h sin otro backup: atrasado de nuevo, con la fecha del último.
	clk.add(27 * time.Hour)
	if stale, _ := m.Check(ctx); !stale || len(rec.events) != 3 || rec.events[2].LastBackupAt == nil {
		t.Fatalf("atraso: %+v", rec.events)
	}
}
