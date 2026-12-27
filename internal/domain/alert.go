package domain

import (
	"math"
	"time"
)

// AlertRules decide qué cambios de una corrida merecen una alerta.
type AlertRules struct {
	New        bool `json:"new"`         // avisos que aparecen por primera vez
	Delisted   bool `json:"delisted"`    // avisos dados de baja
	PriceDrops bool `json:"price_drops"` // bajas de precio
	PriceRises bool `json:"price_rises"` // subas de precio
	// Expenses incluye los cambios de expensas (además de los de precio).
	Expenses bool `json:"expenses"`
	// MinChangePct ignora cambios de precio menores a este porcentaje (en
	// valor absoluto). 0 = cualquier cambio.
	MinChangePct float64 `json:"min_change_pct,omitempty"`
}

// DefaultAlertRules avisa de nuevos, bajas y bajas de precio.
func DefaultAlertRules() AlertRules {
	return AlertRules{New: true, Delisted: true, PriceDrops: true}
}

// Apply devuelve solo los cambios que cumplen las reglas.
func (r AlertRules) Apply(c Changes) Changes {
	out := Changes{Since: c.Since, RunID: c.RunID}
	if r.New {
		out.New = c.New
	}
	if r.Delisted {
		out.Delisted = c.Delisted
	}
	for _, pc := range c.PriceChanges {
		if pc.Kind == "expenses" && !r.Expenses {
			continue
		}
		pct := pc.Pct()
		if (pct < 0 && !r.PriceDrops) || (pct > 0 && !r.PriceRises) || pct == 0 {
			continue
		}
		if math.Abs(pct) < r.MinChangePct {
			continue
		}
		out.PriceChanges = append(out.PriceChanges, pc)
	}
	return out
}

// Alert es lo que se notifica cuando una búsqueda vigilada tiene cambios.
type Alert struct {
	Search    string    `json:"search"`               // nombre de la búsqueda
	SearchURL string    `json:"search_url,omitempty"` // primera página en la fuente
	RunID     int64     `json:"run_id,omitempty"`
	At        time.Time `json:"at"`
	Changes   Changes   `json:"changes"`
}
