// Package backup implementa ports.BackupInspector sobre una carpeta de
// backups (la que escribe el servicio backup del docker compose).
package backup

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Dir lee los backups (*.dump) de una carpeta.
type Dir struct{ Path string }

var _ ports.BackupInspector = Dir{}

// LatestBackup implementa ports.BackupInspector: el *.dump más reciente por
// fecha de modificación. Los archivos vacíos (un pg_dump que falló a medias)
// no cuentan.
func (d Dir) LatestBackup(_ context.Context) (time.Time, bool, error) {
	entries, err := os.ReadDir(d.Path)
	if err != nil {
		return time.Time{}, false, err
	}
	var latest time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".dump") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest, !latest.IsZero(), nil
}
