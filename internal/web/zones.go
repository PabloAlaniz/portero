package web

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/pabloalaniz/portero/internal/domain"
)

// zoneRow es una fila de /zonas.
type zoneRow struct {
	domain.ZoneFreshness
	State domain.Freshness
	Slug  string
}

type zonesData struct {
	Report domain.FreshnessReport
	Rows   []zoneRow
	Fresh  int // zonas al día
	// Active, DetailFresh y DetailStale suman los avisos de todas las zonas.
	Active, DetailFresh, DetailStale int
	Sort                             string
	Sitemaps                         []zoneSitemap
	Example                          string
}

// zoneSitemap es lo publicado según el sitemap de una fuente.
type zoneSitemap struct {
	domain.SourceSitemap
	DayMax int // para el ancho de las barras de altas por día
}

// DetailCard son los avisos que solo se vieron en un listado.
func (d zonesData) DetailCard() int { return max(d.Active-d.DetailFresh-d.DetailStale, 0) }

// zoneSorts son los órdenes de la tabla de zonas. Sin pedido, la de dato
// más reciente primero.
var zoneSorts = map[string]func(a, b zoneRow) int{
	"recientes": func(a, b zoneRow) int { return b.LastSeen.Compare(a.LastSeen) },
	"viejas":    func(a, b zoneRow) int { return a.LastSeen.Compare(b.LastSeen) },
	"fichas":    func(a, b zoneRow) int { return cmp.Compare(b.DetailPending(), a.DetailPending()) },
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
	d := zonesData{Report: rep, Example: "palermo", Sort: r.URL.Query().Get("orden")}
	if _, ok := zoneSorts[d.Sort]; !ok {
		d.Sort = "recientes"
	}
	for _, z := range rep.Zones {
		row := zoneRow{ZoneFreshness: z, State: domain.FreshnessAt(z.LastSeen, now), Slug: domain.Slugify(z.Neighborhood)}
		if row.State == domain.FreshnessFresh {
			d.Fresh++
		}
		d.Active += z.Active
		d.DetailFresh += z.DetailFresh
		d.DetailStale += z.DetailStale
		d.Rows = append(d.Rows, row)
	}
	slices.SortStableFunc(d.Rows, zoneSorts[d.Sort])
	for _, sm := range rep.Sitemaps {
		zs := zoneSitemap{SourceSitemap: sm}
		for _, dc := range sm.Days {
			zs.DayMax = max(zs.DayMax, dc.Count)
		}
		d.Sitemaps = append(d.Sitemaps, zs)
	}
	s.render(w, r, http.StatusOK, "zones", "Zonas", d)
}
