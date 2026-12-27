package web

import (
	"net/http"

	"github.com/pabloalaniz/portero/internal/domain"
)

// zoneRow es una fila de /zonas.
type zoneRow struct {
	domain.ZoneFreshness
	State domain.Freshness
	Slug  string
}

type zonesData struct {
	Report   domain.FreshnessReport
	Rows     []zoneRow
	Fresh    int // zonas al día
	Sitemaps []zoneSitemap
	Example  string
}

// zoneSitemap es lo publicado según el sitemap de una fuente.
type zoneSitemap struct {
	domain.SourceSitemap
	DayMax int // para el ancho de las barras de altas por día
}

// zonesPage muestra qué zonas tienen datos recientes y de cuántos
// aportantes: la web se alimenta de lo que busca la gente, así que una zona
// sin datos es una invitación a buscarla y aportar.
func (s *Server) zonesPage(w http.ResponseWriter, r *http.Request) {
	now := s.d.Clock.Now()
	rep, err := s.d.Freshness.Freshness(r.Context(), now)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := zonesData{Report: rep, Example: "palermo"}
	for _, z := range rep.Zones {
		row := zoneRow{ZoneFreshness: z, State: domain.FreshnessAt(z.LastSeen, now), Slug: domain.Slugify(z.Neighborhood)}
		if row.State == domain.FreshnessFresh {
			d.Fresh++
		}
		d.Rows = append(d.Rows, row)
	}
	for _, sm := range rep.Sitemaps {
		zs := zoneSitemap{SourceSitemap: sm}
		for _, dc := range sm.Days {
			zs.DayMax = max(zs.DayMax, dc.Count)
		}
		d.Sitemaps = append(d.Sitemaps, zs)
	}
	s.render(w, r, http.StatusOK, "zones", "Zonas", d)
}
