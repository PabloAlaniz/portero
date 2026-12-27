// Package checkpoint implementa ports.CheckpointStore sobre archivos JSON.
package checkpoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// File guarda un archivo <Dir>/<key>.json por crawl, con escritura atómica
// (archivo temporal + rename) para no corromper el estado si se corta.
type File struct {
	Dir string
	mu  sync.Mutex
}

var _ ports.CheckpointStore = (*File)(nil)

// NewFile crea el store y el directorio si no existe.
func NewFile(dir string) (*File, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &File{Dir: dir}, nil
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (f *File) path(key string) string {
	return filepath.Join(f.Dir, unsafe.ReplaceAllString(key, "_")+".json")
}

// Load implementa ports.CheckpointStore.
func (f *File) Load(ctx context.Context, key string) (domain.CrawlState, bool, error) {
	if err := ctx.Err(); err != nil {
		return domain.CrawlState{}, false, err
	}
	b, err := os.ReadFile(f.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return domain.CrawlState{}, false, nil
	}
	if err != nil {
		return domain.CrawlState{}, false, err
	}
	var st domain.CrawlState
	if err := json.Unmarshal(b, &st); err != nil {
		return domain.CrawlState{}, false, fmt.Errorf("checkpoint %s corrupto: %w", f.path(key), err)
	}
	if st.Seen == nil {
		st.Seen = map[string]bool{}
	}
	return st, true, nil
}

// Save implementa ports.CheckpointStore.
func (f *File) Save(ctx context.Context, key string, st domain.CrawlState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	dst := f.path(key)
	tmp, err := os.CreateTemp(f.Dir, ".ckpt-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// Memory es un store en memoria (tests).
type Memory struct {
	mu     sync.Mutex
	States map[string]domain.CrawlState
	Saves  int
}

// Load implementa ports.CheckpointStore.
func (m *Memory) Load(_ context.Context, key string) (domain.CrawlState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.States[key]
	if !ok {
		return domain.CrawlState{}, false, nil
	}
	return clone(st), true, nil
}

// Save implementa ports.CheckpointStore.
func (m *Memory) Save(_ context.Context, key string, st domain.CrawlState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.States == nil {
		m.States = map[string]domain.CrawlState{}
	}
	m.States[key] = clone(st)
	m.Saves++
	return nil
}

func clone(st domain.CrawlState) domain.CrawlState {
	b, _ := json.Marshal(st)
	var out domain.CrawlState
	_ = json.Unmarshal(b, &out)
	if out.Seen == nil {
		out.Seen = map[string]bool{}
	}
	return out
}
