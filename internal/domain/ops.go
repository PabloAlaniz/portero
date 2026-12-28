package domain

import "time"

// OpsKind es el tipo de un evento de operación del servidor.
type OpsKind string

const (
	// OpsUnitFailing: una unidad de cobertura falló o quedó bloqueada varias
	// veces seguidas.
	OpsUnitFailing OpsKind = "unit_failing"
	// OpsUnitRecovered: una unidad que venía fallando volvió a andar.
	OpsUnitRecovered OpsKind = "unit_recovered"
	// OpsBackupStale: el último backup de la base es demasiado viejo (o no hay).
	OpsBackupStale OpsKind = "backup_stale"
	// OpsBackupRecovered: volvió a haber un backup reciente.
	OpsBackupRecovered OpsKind = "backup_recovered"
	// OpsPageFailing: una página del servidor responde con error (o no
	// responde) varias revisiones seguidas.
	OpsPageFailing OpsKind = "page_failing"
	// OpsPageRecovered: la página volvió a responder.
	OpsPageRecovered OpsKind = "page_recovered"
	// OpsTest: mensaje de prueba de los canales.
	OpsTest OpsKind = "test"
)

// OpsEvent es un aviso para quien opera el servidor (no para los usuarios).
type OpsEvent struct {
	Kind     OpsKind   `json:"kind"`
	At       time.Time `json:"at"`
	Unit     string    `json:"unit,omitempty"`
	Status   JobStatus `json:"status,omitempty"`
	Failures int       `json:"failures,omitempty"`
	Error    string    `json:"error,omitempty"`
	// NextRunAt: cuándo se reintenta la unidad.
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
	// LastBackupAt: último backup encontrado (nil = ninguno).
	LastBackupAt *time.Time `json:"last_backup_at,omitempty"`
	MaxAge       string     `json:"max_age,omitempty"`
	// Page: ruta de la página revisada (eventos de página).
	Page string `json:"page,omitempty"`
}
