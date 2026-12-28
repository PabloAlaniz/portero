package domain

import (
	"errors"
	"fmt"
	"time"
)

// CoverageUnit es una porción de la fuente que se recorre entera cada cierto
// tiempo (p. ej. departamentos en venta en Retiro). El conjunto de unidades
// es el plan de cobertura: cuanto más unidades, más de la fuente queda en la
// base. Las unidades no deberían superponerse (Retiro y Capital Federal a la
// vez): un aviso visto por una unidad no cuenta como visto para la otra al
// detectar bajas.
type CoverageUnit struct {
	// Key identifica la unidad y sus corridas (runs.search_key).
	Key string `json:"key"`
	// Mode: recorrer la búsqueda entera (crawl) o solo contar sus avisos.
	Mode CoverageMode `json:"mode"`
	// Views: en cada vuelta se visita la ficha de cada aviso para medir sus
	// vistas (1 pedido más por aviso).
	Views bool          `json:"views"`
	Query SearchQuery   `json:"query"`
	Every time.Duration `json:"every"`
	// Enabled: una unidad pausada no se encola sola (sí a mano).
	Enabled   bool      `json:"enabled"`
	NextRunAt time.Time `json:"next_run_at"`
	// OpenRunID es la corrida en curso de la vuelta actual. Una vuelta puede
	// llevar varios jobs (bloqueos, reinicios): todos escriben en la misma
	// corrida, así las bajas se calculan contra la vuelta entera.
	OpenRunID int64 `json:"open_run_id,omitempty"`
	// Failures son los jobs fallidos o bloqueados seguidos (para el backoff).
	Failures       int        `json:"failures"`
	LastJobID      int64      `json:"last_job_id,omitempty"`
	LastCompleteAt *time.Time `json:"last_complete_at,omitempty"`
	// LastCompleteListings: avisos de la última vuelta completa (informativo).
	LastCompleteListings int `json:"last_complete_listings"`
}

// CoverageMode es qué hace una unidad en cada vuelta.
type CoverageMode string

const (
	// CoverageCrawl recorre la búsqueda entera (avisos, precios, bajas).
	CoverageCrawl CoverageMode = "crawl"
	// CoverageCount lee solo el total de avisos de la primera página.
	CoverageCount CoverageMode = "count"
)

// CountKeyPrefix distingue la clave de una unidad de conteo de la de crawl
// de la misma búsqueda.
const CountKeyPrefix = "conteo:"

// MarketCount es el total de avisos de una búsqueda en un momento, según la
// fuente que lo informa.
type MarketCount struct {
	Source       SourceID  `json:"source"`
	Operation    Operation `json:"operation"`
	PropertyType string    `json:"property_type"`
	Location     string    `json:"location"`
	Total        int       `json:"total"`
	At           time.Time `json:"at"`
}

// CountPoint es un punto de la serie de conteos.
type CountPoint struct {
	At    time.Time `json:"at"`
	Total int       `json:"total"`
}

// MinCoverageEvery es el intervalo mínimo entre vueltas de una unidad.
const MinCoverageEvery = time.Hour

// Validate verifica que la unidad sea recorrible.
func (u CoverageUnit) Validate() error {
	if u.Key == "" {
		return errors.New("unidad de cobertura sin clave")
	}
	if u.Mode != "" && u.Mode != CoverageCrawl && u.Mode != CoverageCount {
		return fmt.Errorf("unidad %s: modo %q (crawl | count)", u.Key, u.Mode)
	}
	if u.Every < MinCoverageEvery {
		return fmt.Errorf("unidad %s: every %s, el mínimo es %s", u.Key, u.Every, MinCoverageEvery)
	}
	if err := u.Query.Validate(); err != nil {
		return fmt.Errorf("unidad %s: %w", u.Key, err)
	}
	return nil
}

// Backoff devuelve cuándo reintentar tras failures fallas seguidas: 1 h, 2 h,
// 4 h… sin pasar del intervalo normal de la unidad.
func (u CoverageUnit) Backoff(now time.Time, failures int) time.Time {
	d := time.Hour << min(max(failures-1, 0), 10)
	if u.Every > 0 && d > u.Every {
		d = u.Every
	}
	return now.Add(d)
}

// JobStatus es el estado de un job de crawl.
type JobStatus string

const (
	JobQueued  JobStatus = "queued"
	JobRunning JobStatus = "running"
	JobDone    JobStatus = "done"
	// JobBlocked: lo cortó el anti-bot; se reintenta con backoff.
	JobBlocked JobStatus = "blocked"
	JobFailed  JobStatus = "failed"
)

// Job es un intento de recorrer una unidad de cobertura.
type Job struct {
	ID          int64      `json:"id"`
	UnitKey     string     `json:"unit_key"`
	Status      JobStatus  `json:"status"`
	Priority    int        `json:"priority"`
	Attempts    int        `json:"attempts"`
	Worker      string     `json:"worker,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	EnqueuedAt  time.Time  `json:"enqueued_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	HeartbeatAt *time.Time `json:"heartbeat_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Result      *JobResult `json:"result,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// JobResult resume lo que hizo un job.
type JobResult struct {
	RunID     int64 `json:"run_id,omitempty"`
	Pages     int   `json:"pages"`
	Listings  int   `json:"listings"` // avisos nuevos en este job (sin duplicados)
	Splits    int   `json:"splits"`
	Truncated int   `json:"truncated"`
	Resumed   bool  `json:"resumed"`
	// Finished: la vuelta terminó (la corrida se cerró en este job).
	Finished bool `json:"finished"`
	// Complete: la vuelta recorrió la unidad entera (marca bajas).
	Complete bool `json:"complete"`
	Seen     int  `json:"seen,omitempty"`
	Delisted int  `json:"delisted,omitempty"`
	// Total: avisos que informa la fuente (unidades de conteo).
	Total int `json:"total,omitempty"`
	// Details: fichas visitadas (vistas medidas).
	Details int `json:"details,omitempty"`
	// DetailsBlocked: el anti-bot frenó las fichas a mitad de la vuelta.
	DetailsBlocked bool `json:"details_blocked,omitempty"`
}

// CountSummary es el último conteo de una operación × tipo, con los de hace
// 7 y 30 días (0 = sin dato).
type CountSummary struct {
	Operation    Operation `json:"operation"`
	PropertyType string    `json:"property_type"`
	Total        int       `json:"total"`
	At           time.Time `json:"at"`
	Total7d      int       `json:"total_7d,omitempty"`
	Total30d     int       `json:"total_30d,omitempty"`
}

// ChangePct es la variación contra prev (ok=false sin dato).
func (c CountSummary) ChangePct(prev int) (float64, bool) {
	if prev <= 0 {
		return 0, false
	}
	return float64(c.Total-prev) / float64(prev) * 100, true
}
