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
}
