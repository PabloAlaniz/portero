package usecase

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// BackupMonitor revisa que haya un backup reciente de la base y avisa a los
// canales de operación cuando se atrasa (una vez) y cuando se recupera.
type BackupMonitor struct {
	d       Deps
	backups ports.BackupInspector
	ops     []ports.OpsNotifier
	// MaxAge: antigüedad máxima aceptable del último backup (default 26 h:
	// un backup diario con margen).
	MaxAge time.Duration
	// Every: cada cuánto revisar (default 1 h).
	Every time.Duration
	stale bool
}

// NewBackupMonitor construye el caso de uso.
func NewBackupMonitor(d Deps, backups ports.BackupInspector, ops ...ports.OpsNotifier) *BackupMonitor {
	return &BackupMonitor{d: d, backups: backups, ops: ops, MaxAge: 26 * time.Hour, Every: time.Hour}
}

// Check revisa una vez. Devuelve si el backup está atrasado.
func (m *BackupMonitor) Check(ctx context.Context) (bool, error) {
	at, ok, err := m.backups.LatestBackup(ctx)
	if err != nil {
		return m.stale, err
	}
	now := m.d.Clock.Now()
	stale := !ok || now.Sub(at) > m.MaxAge
	e := domain.OpsEvent{At: now, MaxAge: m.MaxAge.String()}
	if ok {
		e.LastBackupAt = &at
	}
	switch {
	case stale && !m.stale:
		e.Kind = domain.OpsBackupStale
		m.d.logger().Warn("backup atrasado", "ultimo", at, "max", m.MaxAge)
		NotifyOps(ctx, m.d.logger(), m.ops, e)
	case !stale && m.stale:
		e.Kind = domain.OpsBackupRecovered
		NotifyOps(ctx, m.d.logger(), m.ops, e)
	}
	m.stale = stale
	return stale, nil
}

// Run revisa cada Every hasta que se cancele ctx.
func (m *BackupMonitor) Run(ctx context.Context) error {
	for {
		if _, err := m.Check(ctx); err != nil && ctx.Err() == nil {
			m.d.logger().Error("revisando backups", "error", err)
		}
		if err := m.d.Sleeper.Sleep(ctx, m.Every); err != nil {
			return nil //nolint:nilerr // apagado ordenado
		}
	}
}
