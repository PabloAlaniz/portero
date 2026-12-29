package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// locationPlaceholder se reemplaza por la ubicación en -o y --stats-out
// cuando se recorren varias zonas.
const locationPlaceholder = "{location}"

// zoneFlags son las opciones de crawl que no forman parte de la búsqueda.
type zoneFlags struct {
	resume        bool
	resumeKey     string
	skipCompleted bool
	retries       int
	retryWait     time.Duration
}

// errSkipped: la búsqueda ya estaba recorrida y se pidió saltearla.
var errSkipped = errors.New("ya recorrida")

// splitLocations separa "palermo, belgrano,nunez" en ubicaciones, sin
// vacías ni repetidas y en el orden dado.
func splitLocations(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// crawlOne recorre una búsqueda: una corrida, con su checkpoint y su aporte.
func crawlOne(ctx context.Context, g *globalFlags, q queryFlags, in usecase.CrawlInput, z zoneFlags) error {
	cat, err := g.catalog()
	if err != nil {
		return err
	}
	sq, err := q.build(cat)
	if err != nil {
		return err
	}
	in.Query = sq
	a, err := app.New(g.cfg, nil)
	if err != nil {
		return err
	}
	defer a.Close()
	var store ports.CheckpointStore
	if z.resume {
		if store, err = a.Checkpoints(); err != nil {
			return err
		}
		in.ResumeKey = z.resumeKey
		if in.ResumeKey == "" {
			in.ResumeKey = defaultResumeKey(cat, sq)
		}
		if z.skipCompleted {
			if st, ok, err := store.Load(ctx, in.ResumeKey); err != nil {
				return fmt.Errorf("leyendo checkpoint: %w", err)
			} else if ok && st.Completed {
				a.Logger.Info("ya recorrida, se saltea (--skip-completed)", "clave", in.ResumeKey)
				return errSkipped
			}
		}
		a.Logger.Info("checkpoint", "dir", a.Config.CheckpointDir, "clave", in.ResumeKey)
	}
	cr := g.startRun("crawl", a)
	// El exportador abre su salida con un contexto propio: tiene que poder
	// cerrarla aunque la corrida se cancele.
	out, err := a.Exporter(sq.Source, sq.Operation, z.resume) //nolint:contextcheck // ver arriba
	if err != nil {
		return err
	}
	track, err := startTracking(ctx, a, out, sq)
	if err != nil {
		return errors.Join(err, out.Close())
	}
	stats, runErr := usecase.NewCrawl(a.Deps, out, store).Execute(ctx, in)
	if runErr == nil && stats.NothingRead() {
		runErr = usecase.ErrNothingRead
	}
	// Completa: sin cortes ni sub-búsquedas truncadas.
	trackErr := track(runErr == nil && stats.Completed && stats.Truncated == 0)
	return cr.finish(stats, finishCrawl(a, stats, runErr, errors.Join(trackErr, out.Close())))
}

// checkZoneOutputs valida que recorrer varias zonas no pise la salida de
// una con la de otra: un archivo por zona, salvo stdout y las bases (que
// acumulan).
func checkZoneOutputs(g *globalFlags, z zoneFlags) error {
	if z.resumeKey != "" {
		return errors.New("--resume-key nombra un solo checkpoint: con varias ubicaciones cada zona usa el suyo")
	}
	shared := g.cfg.Out == "" || g.cfg.Out == "-" || g.cfg.Format == "sqlite" || g.cfg.Format == "postgres"
	if !shared && !strings.Contains(g.cfg.Out, locationPlaceholder) {
		return fmt.Errorf("con varias ubicaciones -o necesita %s para escribir un archivo por zona (p. ej. -o 'datos/%s.%s')",
			locationPlaceholder, locationPlaceholder, g.cfg.Format)
	}
	if g.statsOut != "" && !strings.Contains(g.statsOut, locationPlaceholder) {
		return fmt.Errorf("con varias ubicaciones --stats-out necesita %s (un resumen por zona)", locationPlaceholder)
	}
	return nil
}

// crawlZones recorre las ubicaciones en orden, cada una como una corrida
// aparte. Una zona que falla se reintenta tras la espera; si sigue fallando
// se anota y se sigue con la próxima. Devuelve los errores de las zonas que
// no se pudieron recorrer.
func crawlZones(ctx context.Context, g *globalFlags, q queryFlags, in usecase.CrawlInput, z zoneFlags, locations []string) error {
	if err := checkZoneOutputs(g, z); err != nil {
		return err
	}
	logger := zoneLogger(g)
	var failed []error
	done, skipped := 0, 0
	for i, loc := range locations {
		zq, zg := q, *g
		zq.location = loc
		slug := strings.ReplaceAll(loc, " ", "-")
		zg.cfg.Out = strings.ReplaceAll(g.cfg.Out, locationPlaceholder, slug)
		zg.statsOut = strings.ReplaceAll(g.statsOut, locationPlaceholder, slug)
		logger.Info("zona", "ubicacion", loc, "n", i+1, "de", len(locations))

		var err error
		for attempt := 0; ; attempt++ {
			err = crawlOne(ctx, &zg, zq, in, z)
			if err == nil || errors.Is(err, errSkipped) || ctx.Err() != nil || attempt >= z.retries {
				break
			}
			logger.Warn("la zona falló; se reintenta después de la espera", "ubicacion", loc, "espera", z.retryWait, "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(z.retryWait):
			}
		}
		switch {
		case err == nil:
			done++
		case errors.Is(err, errSkipped):
			skipped++
		case ctx.Err() != nil:
			return errors.Join(append(failed, err)...)
		default:
			logger.Error("la zona no se pudo recorrer; sigo con la próxima", "ubicacion", loc, "error", err)
			failed = append(failed, fmt.Errorf("%s: %w", loc, err))
		}
	}
	logger.Info("zonas terminadas", "recorridas", done, "salteadas", skipped, "fallidas", len(failed))
	return errors.Join(failed...)
}

// zoneLogger es el logger de la cola de zonas (cada corrida tiene el suyo).
func zoneLogger(g *globalFlags) *slog.Logger {
	return app.NewLogger(os.Stderr, g.cfg.LogLevel, g.cfg.LogFormat)
}
