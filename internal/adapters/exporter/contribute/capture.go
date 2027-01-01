// Package contribute sube a una web compartida los avisos que el usuario
// encontró en sus propias búsquedas, si eligió aportar (--share).
//
// La corrida se escribe primero en disco (JSONL con gzip) y se sube al
// terminar; si la subida falla queda pendiente y se reintenta en la próxima
// corrida o con `portero contribute flush`. Aportar nunca hace fallar la
// búsqueda local ni pide nada a la fuente aparte de lo que el usuario buscó.
package contribute

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Recorder junta las páginas que bajó el fetcher para adjuntarlas como
// evidencia. Lo comparten el fetcher y el exportador de la corrida.
type Recorder struct {
	mu      sync.Mutex
	pending []domain.Evidence
}

// NewRecorder crea un Recorder vacío.
func NewRecorder() *Recorder { return &Recorder{} }

// maxPending acota la memoria si un comando baja páginas sin escribir avisos
// (nadie vacía el Recorder): se descartan las más viejas.
const maxPending = 200

func (r *Recorder) add(ev domain.Evidence) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) >= maxPending {
		r.pending = append(r.pending[:0], r.pending[1:]...)
	}
	r.pending = append(r.pending, ev)
}

// drain devuelve y vacía las páginas pendientes.
func (r *Recorder) drain() []domain.Evidence {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.pending
	r.pending = nil
	return out
}

// captureFetcher es un decorador de ports.Fetcher que anota cada página
// bajada con éxito en el Recorder. No cambia qué ni cuánto se pide.
type captureFetcher struct {
	ports.Fetcher
	rec  *Recorder
	kind func(rawURL string) string
	now  func() time.Time
}

// CaptureFetcher envuelve f para registrar las páginas en rec. kind dice si
// una URL es una ficha (domain.EvidenceDetail) o un listado, o "" si no se
// registra; nil = listado.
func CaptureFetcher(f ports.Fetcher, rec *Recorder, kind func(rawURL string) string) ports.Fetcher {
	if kind == nil {
		kind = func(string) string { return domain.EvidenceListingPage }
	}
	return &captureFetcher{Fetcher: f, rec: rec, kind: kind, now: time.Now}
}

// Fetch implementa ports.Fetcher.
func (c *captureFetcher) Fetch(ctx context.Context, req ports.FetchRequest) (*ports.FetchResponse, error) {
	resp, err := c.Fetcher.Fetch(ctx, req)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK || len(resp.Body) == 0 {
		return resp, err
	}
	kind := c.kind(req.URL)
	if kind == "" {
		return resp, nil
	}
	// La URL pedida es la que queda en SearchURL de los avisos.
	c.rec.add(domain.Evidence{
		URL: req.URL, Kind: kind, SHA256: domain.HashBody(resp.Body),
		FetchedAt: c.now().UTC(), Body: resp.Body,
	})
	return resp, err
}
