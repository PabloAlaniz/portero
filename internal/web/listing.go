package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// --- ficha ------------------------------------------------------------------

func (s *Server) listingPage(w http.ResponseWriter, r *http.Request) {
	l, row, hist, ok, err := s.d.Listings.ListingDetail(r.Context(), listingKey(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese aviso no está en la base.")
		return
	}
	end := time.Now()
	if row.DelistedAt != nil {
		end = *row.DelistedAt
	}
	charts := historyCharts(hist, end)
	photos := l.Photos
	if len(photos) > 8 {
		photos = photos[:8]
	}
	views, err := s.d.Listings.ListingViews(r.Context(), row.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	type amenity struct {
		Tag      string
		FromText bool // detectado en la descripción, no en la ficha
	}
	var amenities []amenity
	tags, fromText := domain.AmenityTags(l)
	for _, t := range tags {
		amenities = append(amenities, amenity{t, slices.Contains(fromText, t)})
	}
	data := map[string]any{
		"Listing": l, "Row": row, "History": hist, "Charts": charts, "Photos": photos,
		"Views": views, "ViewsChart": viewsChart(views), "Amenities": amenities,
		"AmenitiesFromText": len(fromText) > 0,
	}
	if si, ok := currentSession(r); ok && s.d.Favorites != nil {
		lists, err := s.d.Favorites.Lists(r.Context(), si.user.ID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		in, err := s.d.Favorites.Marked(r.Context(), si.user.ID, []string{row.ID})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		saved := map[int64]bool{}
		for _, id := range in[row.ID] {
			saved[id] = true
		}
		data["Lists"], data["Saved"] = lists, saved
	}
	// Copia de un aviso de terceros: contenido duplicado, no se indexa.
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, r, http.StatusOK, "listing", row.Title, data)
}

// desde la ruta /listings/{source}/{id}.
func listingKey(r *http.Request) string { return r.PathValue("source") + "/" + r.PathValue("id") }

// listingPath es la página de un aviso a partir de su clave "fuente/id".
func listingPath(key string) string {
	src, id, _ := strings.Cut(key, "/")
	return "/listings/" + url.PathEscape(src) + "/" + url.PathEscape(id)
}
