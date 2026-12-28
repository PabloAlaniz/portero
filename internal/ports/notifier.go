package ports

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Notifier es el puerto de salida de las alertas de `portero watch`
// (stdout, webhook, Telegram, Slack, ...).
type Notifier interface {
	Name() string
	Notify(ctx context.Context, a domain.Alert) error
}

// OpsNotifier avisa a quien opera el servidor: unidades que fallan, backups
// atrasados. Los mismos canales que Notifier (stdout, webhook, Telegram,
// Slack) lo implementan.
type OpsNotifier interface {
	Name() string
	NotifyOps(ctx context.Context, e domain.OpsEvent) error
}

// PageProber pide una página del propio servidor.
type PageProber interface {
	// Probe devuelve el código HTTP de la respuesta; err si no la hubo.
	Probe(ctx context.Context, path string) (status int, err error)
}

// BackupInspector dice cuándo se hizo el último backup de la base.
type BackupInspector interface {
	// LatestBackup devuelve la fecha del backup más reciente; ok=false si
	// no hay ninguno.
	LatestBackup(ctx context.Context) (at time.Time, ok bool, err error)
}
