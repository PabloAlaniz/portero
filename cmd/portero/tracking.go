package main

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// startTracking registra la corrida si el exportador lo soporta (SQLite) y
// devuelve la función que la cierra. Con otros formatos no hace nada.
func startTracking(ctx context.Context, a *app.App, out ports.ListingExporter, q domain.SearchQuery) (func(complete bool) error, error) {
	rec, ok := out.(ports.RunRecorder)
	if !ok {
		return func(bool) error { return nil }, nil
	}
	key := defaultResumeKey(a.Deps.Sources, q)
	if err := rec.StartRun(ctx, key, time.Now()); err != nil {
		return nil, err
	}
	return func(complete bool) error {
		// Se cierra aunque el contexto se haya cancelado (Ctrl-C).
		sum, err := rec.FinishRun(context.WithoutCancel(ctx), complete, time.Now())
		if err != nil {
			return err
		}
		a.Logger.Info("corrida registrada", "busqueda", key, "completa", complete, "avisos", sum.Seen, "bajas", sum.Delisted)
		if !complete {
			a.Logger.Info("corrida parcial: no se marcan bajas (recorré la búsqueda entera para detectarlas)")
		}
		return nil
	}, nil
}
