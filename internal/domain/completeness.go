package domain

import "time"

// DetailLevel dice cuánto se sabe de un aviso: solo lo que muestra el
// listado, o también su ficha, y si esa ficha sigue vigente.
type DetailLevel string

// Niveles de un aviso.
const (
	// DetailCard: solo se leyó la tarjeta del listado.
	DetailCard DetailLevel = "card"
	// DetailStale: la ficha se leyó, pero el aviso cambió después o pasó
	// demasiado tiempo.
	DetailStale DetailLevel = "stale"
	// DetailFresh: la ficha leída sigue vigente.
	DetailFresh DetailLevel = "fresh"
)

// DetailPolicy define cuándo vence una ficha leída.
type DetailPolicy struct {
	// MaxAge: antigüedad a partir de la cual hay que releerla aunque el
	// aviso no informe cambios (0 = no vence por tiempo). Hace falta para
	// las fuentes que no dicen cuándo se modificó un aviso.
	MaxAge time.Duration
}

// DefaultDetailPolicy es la política de portero: una ficha vale 30 días.
var DefaultDetailPolicy = DetailPolicy{MaxAge: 30 * 24 * time.Hour}

// Level clasifica un aviso según cuándo se leyó su ficha (detailAt, nil si
// nunca) y cuándo se modificó por última vez (modifiedAt, nil si la fuente
// no lo dice).
func (p DetailPolicy) Level(detailAt, modifiedAt *time.Time, now time.Time) DetailLevel {
	switch {
	case detailAt == nil:
		return DetailCard
	case modifiedAt != nil && modifiedAt.After(*detailAt):
		return DetailStale
	case detailAt.Before(p.StaleBefore(now)):
		return DetailStale
	}
	return DetailFresh
}

// StaleBefore es el corte por antigüedad: una ficha leída antes venció. Sin
// MaxAge devuelve la fecha cero, anterior a cualquier lectura. Las consultas
// agregadas lo usan para aplicar la misma regla que Level.
func (p DetailPolicy) StaleBefore(now time.Time) time.Time {
	if p.MaxAge <= 0 {
		return time.Time{}
	}
	return now.Add(-p.MaxAge)
}
