package domain

import "time"

// LocalSearch es una búsqueda que el usuario corrió en su computadora (web
// local, `portero app`), resumida por su última corrida.
type LocalSearch struct {
	Key        string     `json:"key"`
	Runs       int        `json:"runs"`
	LastRunID  int64      `json:"last_run_id"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Complete   bool       `json:"complete"`
	Listings   int        `json:"listings"`
	// Active: avisos de la búsqueda que siguen publicados. DetailFresh y
	// DetailStale: los que tienen la ficha vigente y vencida (DetailPolicy).
	Active      int `json:"active"`
	DetailFresh int `json:"detail_fresh"`
	DetailStale int `json:"detail_stale"`
}

// DetailPending son los avisos activos cuya ficha falta leer o releer.
func (s LocalSearch) DetailPending() int { return max(s.Active-s.DetailFresh, 0) }
