package ports

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// CoverageRepo guarda el plan de cobertura.
type CoverageRepo interface {
	// SaveUnit crea o actualiza una unidad (consulta, intervalo, activa). Una
	// unidad nueva queda para correr ya; una existente conserva su agenda.
	SaveUnit(ctx context.Context, u domain.CoverageUnit, now time.Time) (created bool, err error)
	Units(ctx context.Context) ([]domain.CoverageUnit, error)
	Unit(ctx context.Context, key string) (domain.CoverageUnit, bool, error)
	SetEnabled(ctx context.Context, key string, enabled bool) error
}

// JobQueue es la cola de jobs de crawl. Varios workers (y varios procesos)
// pueden tomar jobs a la vez: Claim nunca entrega el mismo job dos veces, y
// una unidad tiene a lo sumo un job activo.
type JobQueue interface {
	// EnqueueDue encola las unidades activas vencidas que no tienen un job
	// activo. Devuelve cuántas encoló.
	EnqueueDue(ctx context.Context, now time.Time) (int, error)
	// Enqueue encola una unidad ya (con prioridad). ok=false si ya tenía un
	// job activo.
	Enqueue(ctx context.Context, unitKey, requestedBy string, now time.Time) (jobID int64, ok bool, err error)
	// Claim toma el próximo job y lo marca en curso.
	Claim(ctx context.Context, worker string, now time.Time) (domain.Job, domain.CoverageUnit, bool, error)
	Heartbeat(ctx context.Context, jobID int64, now time.Time) error
	// Complete cierra el job y actualiza la agenda de la unidad.
	Complete(ctx context.Context, o JobOutcome) error
	// RequeueStale devuelve a la cola los jobs en curso sin heartbeat desde
	// before (un worker que murió).
	RequeueStale(ctx context.Context, before time.Time) (int, error)
	Jobs(ctx context.Context, limit int) ([]domain.Job, error)
}

// JobOutcome es el cierre de un job. Con Status = JobQueued el job vuelve a
// la cola (apagado ordenado del worker) y la agenda no cambia.
type JobOutcome struct {
	JobID   int64
	UnitKey string
	Status  domain.JobStatus
	Result  domain.JobResult
	Error   string
	At      time.Time
	// Agenda de la unidad tras el job.
	NextRunAt   time.Time
	OpenRunID   int64 // corrida que sigue abierta (0 = ninguna)
	Failures    int
	CompletedAt *time.Time // fin de una vuelta completa
}

// CountRecorder guarda los totales de las unidades de conteo.
type CountRecorder interface {
	RecordCount(ctx context.Context, unitKey string, c domain.MarketCount) error
}

// RunResumer es un puerto opcional de los exportadores que registran
// corridas: permite que una corrida abarque varios procesos (una vuelta de
// cobertura retomada tras un corte).
type RunResumer interface {
	// ResumeRun retoma una corrida abierta: lo que se escriba queda en ella.
	ResumeRun(ctx context.Context, runID int64) error
	// DetachRun suelta la corrida en curso sin cerrarla y devuelve su id.
	DetachRun() int64
	// CurrentRun devuelve la corrida en curso (0 = ninguna).
	CurrentRun() int64
}
