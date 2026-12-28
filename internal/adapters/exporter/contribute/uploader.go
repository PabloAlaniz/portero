package contribute

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

const (
	pendingExt = ".jsonl.gz"
	partExt    = ".part"
	// staleParts: un .part de una corrida que se cortó sin cerrar (proceso
	// matado) no se puede subir; se borra pasado este tiempo.
	staleParts = 7 * 24 * time.Hour
)

// Uploader sube los aportes pendientes de la carpeta de spool.
type Uploader struct {
	dir    string
	client *Client
	logger *slog.Logger
	mu     sync.Mutex
	// credsPath: si el cliente no tiene clave, se pide una al servidor antes
	// de subir y se guarda acá (aportar sin pasos previos).
	credsPath string
}

// WithRegistration hace que el Uploader pida y guarde una clave anónima la
// primera vez que sube, si el cliente no tiene.
func (u *Uploader) WithRegistration(credsPath string) *Uploader {
	u.credsPath = credsPath
	return u
}

// ensureKey pide la clave si hace falta.
func (u *Uploader) ensureKey(ctx context.Context) error {
	if u.client.Key != "" || u.credsPath == "" {
		return nil
	}
	key, _, err := u.client.Register(ctx)
	if err != nil {
		return err
	}
	// Se conserva "off": un --share explícito no deshace `contribute off`.
	prev, _ := LoadCredentials(u.credsPath)
	if err := SaveCredentials(u.credsPath, Credentials{Server: u.client.Server, Key: key, Off: prev.Off}); err != nil {
		return err
	}
	u.client.Key = key
	u.logger.Info("aportes: clave de aportante creada", "servidor", u.client.Server)
	return nil
}

// NewUploader crea un Uploader sobre dir.
func NewUploader(dir string, client *Client, logger *slog.Logger) *Uploader {
	if logger == nil {
		logger = slog.Default()
	}
	return &Uploader{dir: dir, client: client, logger: logger}
}

// FlushResult resume una pasada de subida.
type FlushResult struct {
	Uploaded int `json:"uploaded"`
	Rejected int `json:"rejected"`
	Pending  int `json:"pending"`
	// Accepted y Quarantined cuentan los estados que devolvió el servidor.
	Accepted    int `json:"accepted"`
	Quarantined int `json:"quarantined"`
}

// Pending lista los aportes listos para subir, del más viejo al más nuevo.
func (u *Uploader) Pending() ([]string, error) {
	entries, err := os.ReadDir(u.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, pendingExt):
			out = append(out, filepath.Join(u.dir, name))
		case strings.HasSuffix(name, partExt):
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleParts {
				_ = os.Remove(filepath.Join(u.dir, name))
			}
		}
	}
	sort.Strings(out) // el nombre empieza con la fecha
	return out, nil
}

// Flush sube los pendientes. Un error que vale reintentar (red, 429, 5xx,
// clave) corta la pasada y deja el resto para después; un aporte que el
// servidor rechaza por inválido se mueve a rejected/ para no reintentarlo.
// Nunca devuelve error: aportar no hace fallar la corrida.
func (u *Uploader) Flush(ctx context.Context) FlushResult {
	u.mu.Lock()
	defer u.mu.Unlock()
	var res FlushResult
	files, err := u.Pending()
	if err != nil {
		u.logger.Warn("aportes: no pude leer la carpeta de pendientes", "dir", u.dir, "error", err)
		return res
	}
	if len(files) == 0 {
		return res
	}
	if err := u.ensureKey(ctx); err != nil {
		res.Pending = len(files)
		u.logger.Warn("aportes: no se pudo pedir la clave, queda pendiente para la próxima", "pendientes", res.Pending, "error", err)
		return res
	}
	for i, path := range files {
		b, err := os.ReadFile(path) //nolint:gosec // G304: archivo listado del spool del usuario
		if err != nil {
			u.logger.Warn("aportes: no pude leer un pendiente", "archivo", path, "error", err)
			continue
		}
		receipt, err := u.client.Upload(ctx, b)
		var apiErr *APIError
		switch {
		case err == nil:
			_ = os.Remove(path)
			res.Uploaded++
			if receipt.Status == domain.ContributionAccepted {
				res.Accepted++
			} else {
				res.Quarantined++
			}
			u.logger.Info("aporte subido", "id", receipt.ID, "estado", receipt.Status, "avisos", receipt.Listings,
				"verificados", receipt.Checked, "motivo", receipt.Reason)
		case errors.As(err, &apiErr) && !apiErr.Retryable():
			res.Rejected++
			u.reject(path)
			u.logger.Warn("aporte rechazado por el servidor (no se reintenta)", "archivo", filepath.Base(path), "error", err)
		default:
			res.Pending = len(files) - i
			u.logger.Warn("aportes: no se pudo subir, queda pendiente para la próxima", "pendientes", res.Pending, "error", err)
			return res
		}
	}
	return res
}

func (u *Uploader) reject(path string) {
	dir := filepath.Join(u.dir, "rejected")
	if err := os.MkdirAll(dir, 0o700); err == nil {
		if os.Rename(path, filepath.Join(dir, filepath.Base(path))) == nil {
			return
		}
	}
	_ = os.Remove(path)
}
