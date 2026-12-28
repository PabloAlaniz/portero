package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// PageMonitor pide cada tanto las páginas clave del propio servidor y avisa
// a los canales de operación cuando una deja de responder bien (una vez) y
// cuando se recupera. /healthz solo dice que el proceso vive: una consulta
// que se pasa de tiempo deja una página en error sin que nada más lo note.
type PageMonitor struct {
	d      Deps
	prober ports.PageProber
	ops    []ports.OpsNotifier
	// Paths: las páginas a revisar.
	Paths []string
	// Every: cada cuánto revisar (default 5 min).
	Every time.Duration
	// Threshold: revisiones fallidas seguidas antes de avisar (default 2,
	// para no avisar por un reinicio).
	Threshold int
	failures  map[string]int
	alerted   map[string]bool
}

// NewPageMonitor construye el caso de uso.
func NewPageMonitor(d Deps, prober ports.PageProber, paths []string, ops ...ports.OpsNotifier) *PageMonitor {
	return &PageMonitor{
		d: d, prober: prober, ops: ops, Paths: paths, Every: 5 * time.Minute, Threshold: 2,
		failures: map[string]int{}, alerted: map[string]bool{},
	}
}

// Check revisa todas las páginas una vez. Devuelve cuántas fallaron.
func (m *PageMonitor) Check(ctx context.Context) int {
	failing := 0
	for _, p := range m.Paths {
		status, err := m.prober.Probe(ctx, p)
		if ctx.Err() != nil {
			return failing // apagado: no es una falla de la página
		}
		e := domain.OpsEvent{At: m.d.Clock.Now(), Page: p}
		if err == nil && status < 500 {
			if m.alerted[p] {
				e.Kind = domain.OpsPageRecovered
				NotifyOps(ctx, m.d.logger(), m.ops, e)
			}
			delete(m.failures, p)
			delete(m.alerted, p)
			continue
		}
		failing++
		m.failures[p]++
		e.Failures, e.Error = m.failures[p], fmt.Sprintf("HTTP %d", status)
		if err != nil {
			e.Error = err.Error()
		}
		m.d.logger().Warn("página con error", "pagina", p, "detalle", e.Error, "seguidas", e.Failures)
		if m.failures[p] >= m.Threshold && !m.alerted[p] {
			m.alerted[p] = true
			e.Kind = domain.OpsPageFailing
			NotifyOps(ctx, m.d.logger(), m.ops, e)
		}
	}
	return failing
}

// Run revisa cada Every hasta que se cancele ctx. Espera antes de la primera
// revisión: al arrancar el servidor todavía no escucha.
func (m *PageMonitor) Run(ctx context.Context) error {
	for {
		if err := m.d.Sleeper.Sleep(ctx, m.Every); err != nil {
			return nil //nolint:nilerr // apagado ordenado
		}
		m.Check(ctx)
	}
}
