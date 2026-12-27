package contribute

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Tee escribe en la salida local del usuario y, además, en el aporte. Los
// errores del aporte se loguean y no se propagan: la búsqueda local manda.
type Tee struct {
	local   ports.ListingExporter
	contrib *Exporter
	logger  *slog.Logger
	warn    sync.Once
}

var (
	_ ports.ListingExporter = (*Tee)(nil)
	_ ports.RunRecorder     = (*Tee)(nil)
	_ ports.ChangeReader    = (*Tee)(nil)
)

// NewTee combina la salida local con el aporte.
func NewTee(local ports.ListingExporter, contrib *Exporter, logger *slog.Logger) *Tee {
	if logger == nil {
		logger = slog.Default()
	}
	return &Tee{local: local, contrib: contrib, logger: logger}
}

func (t *Tee) contribErr(err error) {
	if err != nil {
		t.warn.Do(func() {
			t.logger.Warn("aportes: falló la copia local del aporte; la búsqueda sigue sin aportar", "error", err)
		})
	}
}

// Write implementa ports.ListingExporter.
func (t *Tee) Write(ctx context.Context, ls ...domain.Listing) error {
	if err := t.local.Write(ctx, ls...); err != nil {
		return err
	}
	t.contribErr(t.contrib.Write(ctx, ls...))
	return nil
}

// Close implementa ports.ListingExporter.
func (t *Tee) Close() error {
	t.contribErr(t.contrib.Close())
	return t.local.Close()
}

// StartRun implementa ports.RunRecorder.
func (t *Tee) StartRun(ctx context.Context, searchKey string, at time.Time) error {
	if rec, ok := t.local.(ports.RunRecorder); ok {
		if err := rec.StartRun(ctx, searchKey, at); err != nil {
			return err
		}
	}
	t.contribErr(t.contrib.StartRun(ctx, searchKey, at))
	return nil
}

// FinishRun implementa ports.RunRecorder. Cierra primero la salida local (la
// subida puede tardar) y devuelve su resumen si registra corridas; si no, el
// del aporte.
func (t *Tee) FinishRun(ctx context.Context, complete bool, at time.Time) (ports.RunSummary, error) {
	var local *ports.RunSummary
	if rec, ok := t.local.(ports.RunRecorder); ok {
		sum, err := rec.FinishRun(ctx, complete, at)
		if err != nil {
			_, cerr := t.contrib.FinishRun(ctx, false, at)
			t.contribErr(cerr)
			return sum, err
		}
		local = &sum
	}
	sum, err := t.contrib.FinishRun(ctx, complete, at)
	t.contribErr(err)
	if local != nil {
		return *local, nil
	}
	return sum, nil
}

// ErrNoChanges indica que la salida local no informa cambios.
var ErrNoChanges = errors.New("la salida local no informa cambios")

// ChangesInRun implementa ports.ChangeReader delegando en la salida local.
func (t *Tee) ChangesInRun(ctx context.Context, runID int64, started time.Time) (domain.Changes, error) {
	if cr, ok := t.local.(ports.ChangeReader); ok {
		return cr.ChangesInRun(ctx, runID, started)
	}
	return domain.Changes{}, ErrNoChanges
}
