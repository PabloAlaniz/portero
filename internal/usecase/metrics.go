package usecase

import (
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Metrics acumula contadores de una corrida. Es seguro para uso concurrente y
// todos los métodos aceptan un receptor nil (métricas desactivadas).
type Metrics struct {
	mu sync.Mutex
	s  RunMetrics
}

// RunMetrics es una foto de las métricas, lista para loguear o serializar.
type RunMetrics struct {
	Requests      int   `json:"requests"`
	Retries       int   `json:"retries"`
	Challenges    int   `json:"challenges"`
	HTTPErrors    int   `json:"http_errors"`
	Pages         int   `json:"pages"`
	Listings      int   `json:"listings_parsed"`
	FallbackPages int   `json:"fallback_pages"`
	Details       int   `json:"details"`
	DetailErrors  int   `json:"detail_errors"`
	Bytes         int64 `json:"bytes"`
	FetchMS       int64 `json:"fetch_ms"`
}

func (m *Metrics) update(fn func(*RunMetrics)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	fn(&m.s)
	m.mu.Unlock()
}

// Snapshot devuelve una copia de los contadores.
func (m *Metrics) Snapshot() RunMetrics {
	if m == nil {
		return RunMetrics{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s
}

func (m *Metrics) fetched(resp *ports.FetchResponse, err error) {
	m.update(func(s *RunMetrics) {
		s.Requests++
		switch {
		case ports.IsChallenge(err):
			s.Challenges++
		case err != nil:
			s.HTTPErrors++
		case resp != nil:
			s.Bytes += int64(len(resp.Body))
			s.FetchMS += resp.Elapsed.Milliseconds()
		}
	})
}

func (m *Metrics) retried() { m.update(func(s *RunMetrics) { s.Retries++ }) }

func (m *Metrics) page(listings int, fallback bool) {
	m.update(func(s *RunMetrics) {
		s.Pages++
		s.Listings += listings
		if fallback {
			s.FallbackPages++
		}
	})
}

func (m *Metrics) detail(err error) {
	m.update(func(s *RunMetrics) {
		if err != nil {
			s.DetailErrors++
		} else {
			s.Details++
		}
	})
}

// FetchTime es el tiempo total de descarga.
func (r RunMetrics) FetchTime() time.Duration { return time.Duration(r.FetchMS) * time.Millisecond }
