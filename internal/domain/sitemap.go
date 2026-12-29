package domain

import (
	"time"
)

// Sitemap de avisos: algunas fuentes publican un
// índice de sitemaps que lista sus avisos con <lastmod>. Bajarlo cuesta pocos
// pedidos y dice qué se publicó, sin paginar. No trae precio ni zona: eso
// llega cuando alguien busca esa zona.

// SitemapEntry es una URL de aviso del sitemap.
type SitemapEntry struct {
	Source  SourceID  `json:"source"`
	ID      string    `json:"id"`
	URL     string    `json:"url"`
	LastMod time.Time `json:"lastmod"`
}

// Sitemap es un archivo parseado: un índice (Index, solo los archivos que
// listan avisos) o una lista de URLs de avisos.
type Sitemap struct {
	Index   []string
	Entries []SitemapEntry
}

// SitemapResult resume una pasada por el sitemap de una fuente.
type SitemapResult struct {
	Source  SourceID  `json:"source"`
	At      time.Time `json:"at"`
	Files   int       `json:"files"`
	Entries int       `json:"entries"`
	// New son los avisos que no estaban en la base del sitemap.
	New int `json:"new"`
}

// DayCount es una cantidad por día.
type DayCount struct {
	Day   time.Time `json:"day"`
	Count int       `json:"count"`
}

// ZoneFreshness dice qué tan al día está una zona en la base.
type ZoneFreshness struct {
	City         string    `json:"city"`
	Neighborhood string    `json:"neighborhood"`
	Active       int       `json:"active"`
	LastSeen     time.Time `json:"last_seen"`
	// Contributors: aportantes distintos que vieron avisos de la zona en
	// los últimos 30 días.
	Contributors int `json:"contributors"`
	// DetailFresh y DetailStale: avisos activos con la ficha vigente y con
	// la ficha vencida (ver DetailPolicy). El resto solo se vio en listados.
	DetailFresh int `json:"detail_fresh"`
	DetailStale int `json:"detail_stale"`
	// OldestDetail: la ficha leída hace más tiempo (nil si no hay ninguna).
	OldestDetail *time.Time `json:"oldest_detail,omitempty"`
}

// DetailPending son los avisos activos cuya ficha falta leer o releer.
func (z ZoneFreshness) DetailPending() int { return max(z.Active-z.DetailFresh, 0) }

// DetailShare es el porcentaje de avisos activos con la ficha vigente.
func (z ZoneFreshness) DetailShare() float64 {
	if z.Active <= 0 {
		return 0
	}
	return 100 * float64(z.DetailFresh) / float64(z.Active)
}

// FreshnessReport es la página pública de cobertura: qué zonas tienen datos
// recientes, de cuántos aportantes, y cuánto se publica por día en la fuente.
type FreshnessReport struct {
	Zones []ZoneFreshness `json:"zones"`
	// Contributors30d y Contributions30d: aportes aceptados en 30 días.
	Contributors30d  int `json:"contributors_30d"`
	Contributions30d int `json:"contributions_30d"`
	// Sitemaps: lo publicado según el sitemap de cada fuente que lo tiene.
	Sitemaps []SourceSitemap `json:"sitemaps,omitempty"`
}

// SourceSitemap es lo que dice el sitemap de una fuente: avisos publicados
// por día y la última pasada.
type SourceSitemap struct {
	Source SourceID       `json:"source"`
	Days   []DayCount     `json:"days"`
	Last   *SitemapResult `json:"last,omitempty"`
}

// Freshness es el estado de una zona según la antigüedad de su último dato.
type Freshness string

// Estados de frescura.
const (
	FreshnessFresh Freshness = "fresh" // menos de 2 días
	FreshnessAging Freshness = "aging" // menos de 14 días
	FreshnessStale Freshness = "stale" // más
)

// FreshnessAt clasifica la antigüedad de un dato.
func FreshnessAt(last, now time.Time) Freshness {
	switch age := now.Sub(last); {
	case age < 48*time.Hour:
		return FreshnessFresh
	case age < 14*24*time.Hour:
		return FreshnessAging
	}
	return FreshnessStale
}
