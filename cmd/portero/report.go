package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// runReport es lo que escribe --stats-out.
type runReport struct {
	Command   string             `json:"command"`
	Version   string             `json:"version"`
	Fetcher   string             `json:"fetcher"`
	StartedAt time.Time          `json:"started_at"`
	ElapsedMS int64              `json:"elapsed_ms"`
	OK        bool               `json:"ok"`
	ExitCode  int                `json:"exit_code"`
	Error     string             `json:"error,omitempty"`
	Metrics   usecase.RunMetrics `json:"metrics"`
	Result    any                `json:"result,omitempty"`
}

type searchSummary struct {
	Pages       int `json:"pages"`
	Listings    int `json:"listings"`
	TotalOnSite int `json:"total_on_site"`
	PagesOnSite int `json:"pages_on_site"`
}

// cmdRun acompaña a un comando para cerrar con métricas y el reporte opcional.
type cmdRun struct {
	g       *globalFlags
	a       *app.App
	command string
	start   time.Time
}

func (g *globalFlags) startRun(command string, a *app.App) *cmdRun {
	a.Identify(command, version)
	return &cmdRun{g: g, a: a, command: command, start: time.Now()}
}

// finish loguea las métricas, escribe --stats-out si se pidió y devuelve
// runErr (unido al error de escritura del reporte, si lo hubo).
func (r *cmdRun) finish(result any, runErr error) error {
	m := r.a.Deps.Metrics.Snapshot()
	elapsed := time.Since(r.start)
	r.a.Logger.Info("métricas", "requests", m.Requests, "reintentos", m.Retries, "challenges", m.Challenges,
		"errores_http", m.HTTPErrors, "paginas", m.Pages, "avisos_parseados", m.Listings,
		"paginas_con_fallback", m.FallbackPages, "fichas", m.Details, "fichas_con_error", m.DetailErrors,
		"kb", m.Bytes/1024, "duracion", elapsed.Round(time.Millisecond))
	if r.g.statsOut == "" {
		return runErr
	}
	rep := runReport{
		Command: r.command, Version: version, Fetcher: r.a.Deps.Fetcher.Name(),
		StartedAt: r.start.UTC(), ElapsedMS: elapsed.Milliseconds(),
		OK: runErr == nil, Metrics: m, Result: result,
	}
	if runErr != nil {
		rep.Error = runErr.Error()
		rep.ExitCode = exitCode(runErr)
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return errors.Join(runErr, err)
	}
	if err := os.WriteFile(r.g.statsOut, append(b, '\n'), 0o644); err != nil { //nolint:gosec // G306: reporte del usuario
		return errors.Join(runErr, fmt.Errorf("escribiendo --stats-out: %w", err))
	}
	return runErr
}
