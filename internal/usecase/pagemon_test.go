package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

type fakeProber struct {
	status map[string]int
	err    map[string]error
}

func (f *fakeProber) Probe(_ context.Context, path string) (int, error) {
	return f.status[path], f.err[path]
}

func TestPageMonitor(t *testing.T) {
	ctx := context.Background()
	clk := &movingClock{t: time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)}
	p := &fakeProber{status: map[string]int{"/": 200, "/estadisticas": 500}, err: map[string]error{}}
	rec := &opsRecorder{}
	m := usecase.NewPageMonitor(usecase.Deps{Clock: clk, Sleeper: &sleeper{}}, p, []string{"/", "/estadisticas"}, rec)

	// Una falla sola no avisa (puede ser un reinicio).
	if n := m.Check(ctx); n != 1 || len(rec.events) != 0 {
		t.Fatalf("primera falla: fallan=%d eventos=%+v", n, rec.events)
	}
	// La segunda seguida avisa, una sola vez.
	for range 3 {
		m.Check(ctx)
	}
	if len(rec.events) != 1 {
		t.Fatalf("eventos=%+v", rec.events)
	}
	if e := rec.events[0]; e.Kind != domain.OpsPageFailing || e.Page != "/estadisticas" || e.Failures != 2 || e.Error != "HTTP 500" {
		t.Errorf("aviso: %+v", e)
	}
	// Se recupera: avisa y vuelve a contar desde cero.
	p.status["/estadisticas"] = 200
	if n := m.Check(ctx); n != 0 || len(rec.events) != 2 || rec.events[1].Kind != domain.OpsPageRecovered {
		t.Fatalf("recuperación: fallan=%d eventos=%+v", n, rec.events)
	}
	// Sin respuesta (timeout, conexión rechazada) también es una falla.
	p.err["/"] = errors.New("context deadline exceeded")
	m.Check(ctx)
	m.Check(ctx)
	if len(rec.events) != 3 || rec.events[2].Page != "/" || rec.events[2].Error != "context deadline exceeded" {
		t.Fatalf("sin respuesta: %+v", rec.events)
	}
	// Un 404 o una redirección son respuestas: la página anda.
	delete(p.err, "/")
	p.status["/"] = 404
	if n := m.Check(ctx); n != 0 {
		t.Errorf("404 contado como falla")
	}
}

// Al apagar el servidor las revisiones en curso no cuentan como fallas.
func TestPageMonitorShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &fakeProber{err: map[string]error{"/": context.Canceled}}
	rec := &opsRecorder{}
	m := usecase.NewPageMonitor(usecase.Deps{Clock: &movingClock{}, Sleeper: &sleeper{}}, p, []string{"/"}, rec)
	m.Threshold = 1
	if n := m.Check(ctx); n != 0 || len(rec.events) != 0 {
		t.Errorf("apagado: fallan=%d eventos=%+v", n, rec.events)
	}
}
