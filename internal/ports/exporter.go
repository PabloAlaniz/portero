package ports

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ListingExporter es el puerto de salida/repositorio: persiste avisos a medida
// que se obtienen (JSONL, CSV, JSON, base de datos, ...).
type ListingExporter interface {
	Write(ctx context.Context, listings ...domain.Listing) error
	Close() error
}

// RunRecorder es un puerto opcional para exportadores que registran corridas
// (hoy, SQLite). Permite detectar avisos dados de baja: los que estaban en la
// corrida completa anterior de la misma búsqueda y ya no aparecen.
type RunRecorder interface {
	StartRun(ctx context.Context, searchKey string, at time.Time) error
	// FinishRun cierra la corrida; complete indica que se recorrió la
	// búsqueda entera (sin cortes ni truncamientos).
	FinishRun(ctx context.Context, complete bool, at time.Time) (RunSummary, error)
}

// RunSummary resume una corrida registrada.
type RunSummary struct {
	RunID    int64 `json:"run_id"`
	Seen     int   `json:"seen"`
	Delisted int   `json:"delisted"`
	// Baseline indica que es la primera corrida de esa búsqueda en la base:
	// todos sus avisos son "nuevos" y no conviene alertar por ellos.
	Baseline bool `json:"baseline"`
}

// ChangeReader es un puerto opcional para exportadores que pueden decir qué
// cambió en una corrida (hoy, SQLite).
type ChangeReader interface {
	ChangesInRun(ctx context.Context, runID int64, started time.Time) (domain.Changes, error)
}
