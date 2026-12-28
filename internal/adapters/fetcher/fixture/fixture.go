// Package fixture implementa ports.Fetcher leyendo HTML desde disco (archivos
// .html o .html.gz). Sirve para desarrollar parsers y correr la CLI offline.
package fixture

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Fetcher mapea URLs a archivos. Si una URL no está en Routes se usa Default.
type Fetcher struct {
	mu      sync.Mutex
	Routes  map[string]string
	Default string
	Calls   []string
}

var _ ports.Fetcher = (*Fetcher)(nil)

// Name implementa ports.Fetcher.
func (f *Fetcher) Name() string { return "fixture" }

// Fetch implementa ports.Fetcher.
func (f *Fetcher) Fetch(ctx context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.Calls = append(f.Calls, r.URL)
	path, ok := f.Routes[r.URL]
	if !ok {
		path = f.Default
	}
	f.mu.Unlock()
	if path == "" {
		return nil, &ports.StatusError{URL: r.URL, StatusCode: 404}
	}
	body, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &ports.FetchResponse{RequestedURL: r.URL, FinalURL: r.URL, StatusCode: 200, Body: body}, nil
}

// Close implementa ports.Fetcher.
func (f *Fetcher) Close() error { return nil }

// ReadFile lee un archivo, descomprimiendo si termina en .gz.
func ReadFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: ruta de fixture provista por el llamador
	if err != nil {
		return nil, err
	}
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("gunzip %s: %w", path, err)
		}
		defer zr.Close()
		return io.ReadAll(zr)
	}
	return b, nil
}
