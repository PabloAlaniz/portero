package web

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Páginas públicas por ciudad y barrio (/caba/palermo, /tigre/nordelta):
// el contenido indexable de la web. Se arman con los mismos datos que
// /estadisticas, acotados a la ubicación, y crecen solas con los aportes.

// barrioMinListings es el mínimo de avisos activos para que un barrio se
// indexe: con menos, la página existe (invita a aportar) pero con noindex,
// para no llenar el índice de páginas casi vacías. Variable para los tests.
var barrioMinListings = 20

// publicCache es el Cache-Control de las páginas públicas indexables.
const publicCache = "public, max-age=3600"

// place es un barrio de una ciudad. Names/Cities son los valores tal como
// los guardan las fuentes (más de uno si difieren solo en tildes).
type place struct {
	Name     string // el de más avisos, para mostrar
	Slug     string
	Names    []string
	City     *cityGroup
	Active   int
	LastSeen time.Time
	best     int // avisos de la variante de Name
}

// Path es la URL pública del barrio.
func (p *place) Path() string { return "/" + p.City.Slug + "/" + p.Slug }

// Indexable: tiene avisos suficientes para que la página diga algo.
func (p *place) Indexable() bool { return p.Active >= barrioMinListings }

// Label es "Palermo, CABA".
func (p *place) Label() string { return p.Name + ", " + p.City.Label }

// cityGroup es una ciudad con sus barrios (más avisos primero).
type cityGroup struct {
	Label    string
	Slug     string
	Cities   []string
	Places   []*place
	Active   int
	LastSeen time.Time
}

// Path es la URL pública de la ciudad.
func (c *cityGroup) Path() string { return "/" + c.Slug }

// Indexed son los barrios indexables de la ciudad.
func (c *cityGroup) Indexed() []*place {
	var out []*place
	for _, p := range c.Places {
		if p.Indexable() {
			out = append(out, p)
		}
	}
	return out
}

// places agrupa los avisos activos por ciudad y barrio, sin las ciudades
// cuya URL tapa una ruta de la web (p. ej. una ciudad "estadisticas"). CABA
// primero; el resto por cantidad de avisos.
func (s *Server) places(ctx context.Context) ([]*cityGroup, error) {
	counts, err := s.d.Listings.Neighborhoods(ctx)
	if err != nil {
		return nil, err
	}
	cities := map[string]*cityGroup{}
	var out []*cityGroup
	for _, n := range counts {
		cs, ps := domain.CitySlug(n.City), domain.Slugify(n.Neighborhood)
		if cs == "" || ps == "" {
			continue
		}
		c, ok := cities[cs]
		if !ok {
			if s.routeShadows(ctx, cs) {
				s.d.Logger.Warn("ciudad sin página: su URL coincide con una ruta de la web", "ciudad", n.City, "slug", cs)
				cities[cs] = nil
				continue
			}
			c = &cityGroup{Label: domain.CityLabel(n.City), Slug: cs}
			cities[cs] = c
			out = append(out, c)
		}
		if c == nil {
			continue
		}
		if !slices.Contains(c.Cities, n.City) {
			c.Cities = append(c.Cities, n.City)
		}
		c.Active += n.Active
		c.LastSeen = maxTime(c.LastSeen, n.LastSeen)
		i := slices.IndexFunc(c.Places, func(p *place) bool { return p.Slug == ps })
		if i < 0 {
			c.Places = append(c.Places, &place{Name: n.Neighborhood, Slug: ps, City: c})
			i = len(c.Places) - 1
		}
		p := c.Places[i]
		if !slices.Contains(p.Names, n.Neighborhood) {
			p.Names = append(p.Names, n.Neighborhood)
		}
		// Con variantes ("Nuñez"/"Núñez"), se muestra la de más avisos.
		if n.Active > p.best {
			p.Name, p.best = n.Neighborhood, n.Active
		}
		p.Active += n.Active
		p.LastSeen = maxTime(p.LastSeen, n.LastSeen)
	}
	for _, c := range out {
		slices.SortStableFunc(c.Places, func(a, b *place) int { return cmp.Compare(b.Active, a.Active) })
	}
	slices.SortStableFunc(out, func(a, b *cityGroup) int {
		switch {
		case a.Slug == "caba":
			return -1
		case b.Slug == "caba":
			return 1
		}
		return cmp.Compare(b.Active, a.Active)
	})
	return out, nil
}

// routeShadows indica si alguna ruta de la web atiende /{slug} o
// /{slug}/x antes que el catch-all de las páginas por ciudad.
func (s *Server) routeShadows(ctx context.Context, slug string) bool {
	for _, p := range []string{"/" + slug, "/" + slug + "/x"} {
		// Solo se consulta el mux: el pedido nunca sale ni se atiende.
		r, _ := http.NewRequestWithContext(ctx, http.MethodGet, p, nil)
		if _, pattern := s.mux.Handler(r); pattern != "" && pattern != placesPattern {
			return true
		}
	}
	return false
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// placesPattern es el catch-all: todo GET que no atiende otra ruta.
const placesPattern = "GET /"

// placeRoute atiende /{ciudad} y /{ciudad}/{barrio}; cualquier otra cosa es
// 404, como sin el catch-all.
func (s *Server) placeRoute(w http.ResponseWriter, r *http.Request) {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(segs) > 2 || segs[0] == "" || strings.HasSuffix(r.URL.Path, "/") {
		s.renderError(w, r, http.StatusNotFound, "No existe esta página.")
		return
	}
	cities, err := s.places(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	i := slices.IndexFunc(cities, func(c *cityGroup) bool { return c.Slug == segs[0] })
	if i < 0 {
		s.renderError(w, r, http.StatusNotFound, "No existe esta página.")
		return
	}
	if len(segs) == 1 {
		s.renderPlaces(w, r, cities, cities[i])
		return
	}
	c := cities[i]
	j := slices.IndexFunc(c.Places, func(p *place) bool { return p.Slug == segs[1] })
	if j < 0 {
		s.renderError(w, r, http.StatusNotFound, "No hay avisos de ese barrio en "+c.Label+".")
		return
	}
	s.barrioPage(w, r, c.Places[j])
}

// --- índice ------------------------------------------------------------------

type placesData struct {
	Cities      []*cityGroup
	City        *cityGroup // nil en /barrios
	Description string
	Canonical   string
	Min         int
}

func (s *Server) barriosIndex(w http.ResponseWriter, r *http.Request) {
	cities, err := s.places(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPlaces(w, r, cities, nil)
}

func (s *Server) renderPlaces(w http.ResponseWriter, r *http.Request, cities []*cityGroup, city *cityGroup) {
	d := placesData{Cities: cities, City: city, Min: barrioMinListings}
	title := "Precios de alquiler y venta por barrio"
	d.Description = "Precio de alquiler y de venta de departamentos por barrio en Argentina, según los avisos publicados: mediana por ambientes, precio por m² y evolución semanal."
	d.Canonical = absURL(r, "/barrios")
	if city != nil {
		d.Cities = []*cityGroup{city}
		title = "Precios de alquiler y venta por barrio en " + city.Label
		d.Description = fmt.Sprintf("Precio de alquiler y de venta de departamentos en los barrios de %s: mediana por ambientes, precio por m² y evolución, con %s avisos activos.",
			city.Label, formatNumber(float64(city.Active)))
		d.Canonical = absURL(r, city.Path())
		if len(city.Indexed()) == 0 {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
	}
	w.Header().Set("Cache-Control", publicCache)
	s.render(w, r, http.StatusOK, "barrios", title, d)
}

// --- barrio ------------------------------------------------------------------

type barrioData struct {
	Place       *place
	Related     []*place
	Description string
	Canonical   string
	Updated     time.Time
	Min         int
	// Precio por ambientes, alquiler (ARS) y venta (USD).
	Rent, Sale           []roomStat
	HasRent, HasSale     bool // algún tile con datos
	RentChart, SaleChart *chartSpec
	RentCur, SaleCur     domain.Currency
	// Departamentos en venta: precio por m² en USD.
	SaleM2  domain.FilterStats
	HasM2   bool
	USDPct  float64
	HasUSD  bool
	USDBase int
	// Los más vistos en alquiler.
	TopViewed []domain.ListingRow
	SearchURL string
	LD        map[string]any
}

func (s *Server) barrioPage(w http.ResponseWriter, r *http.Request, p *place) {
	ctx, now := r.Context(), s.d.Clock.Now()
	d := barrioData{Place: p, Updated: p.LastSeen, Min: barrioMinListings, Canonical: absURL(r, p.Path())}
	deptos := func(op domain.Operation) domain.ListingFilter {
		return domain.ListingFilter{Operation: op, PropertyTypes: []string{"Departamentos"}, Neighborhoods: p.Names, Cities: p.City.Cities}
	}
	var err error
	d.RentCur, d.SaleCur = domain.OperationRent.DefaultCurrency(), domain.OperationSale.DefaultCurrency()
	if d.Rent, d.RentChart, err = s.roomsSection(ctx, deptos(domain.OperationRent), now); err != nil {
		s.serverError(w, r, err)
		return
	}
	if d.Sale, d.SaleChart, err = s.roomsSection(ctx, deptos(domain.OperationSale), now); err != nil {
		s.serverError(w, r, err)
		return
	}
	st, err := s.d.Listings.FilterStats(ctx, deptos(domain.OperationSale))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, x := range st {
		if x.Currency == d.SaleCur && x.M2Count > 0 {
			d.SaleM2, d.HasM2 = x, true
		}
	}
	share, err := s.d.Listings.CurrencyShare(ctx, deptos(domain.OperationRent), 1, now)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if n := len(share); n > 0 {
		d.USDPct, d.HasUSD = share[n-1].USDPct()
		d.USDBase = share[n-1].ARS + share[n-1].USD
	}
	if d.TopViewed, _, err = s.d.Listings.TopViewed(ctx, deptos(domain.OperationRent), 5); err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, o := range p.City.Places {
		if o != p && o.Indexable() && len(d.Related) < 6 {
			d.Related = append(d.Related, o)
		}
	}
	d.HasRent, d.HasSale = anyRoom(d.Rent), anyRoom(d.Sale)
	op := domain.OperationRent
	if !d.HasRent && d.HasSale {
		op = domain.OperationSale
	}
	q := url.Values{"op": {string(op)}, "barrio": {p.Name}, "tipo": {"Departamentos"}}
	d.SearchURL = "/explore?" + q.Encode()
	d.Description = barrioDescription(d)
	d.LD = map[string]any{
		"@context":     "https://schema.org",
		"@type":        "Dataset",
		"name":         "Precios de departamentos en " + p.Label(),
		"description":  d.Description,
		"url":          d.Canonical,
		"dateModified": d.Updated.Format("2006-01-02"),
		"spatialCoverage": map[string]any{
			"@type": "Place",
			"name":  p.Label() + ", Argentina",
		},
		"isAccessibleForFree": true,
	}
	if !p.Indexable() {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	w.Header().Set("Cache-Control", publicCache)
	title := fmt.Sprintf("Precio de alquiler y venta en %s (%s)", p.Label(), monthYear(now))
	s.render(w, r, http.StatusOK, "barrio", title, d)
}

func anyRoom(rs []roomStat) bool {
	return slices.ContainsFunc(rs, func(r roomStat) bool { return r.Has })
}

// barrioDescription es la meta description: las cifras del barrio, no una
// plantilla vacía.
func barrioDescription(d barrioData) string {
	s := "Precios de departamentos en " + d.Place.Label() + "."
	if len(d.Rent) > 1 && d.Rent[1].Has {
		s += " Alquiler de 2 ambientes: " + domain.FormatMoney(d.Rent[1].Stats.PriceP50, d.Rent[1].Stats.Currency) + " por mes (mediana)."
	}
	if d.HasM2 {
		s += " Venta: " + string(d.SaleCur) + " " + formatNumber(d.SaleM2.M2P50) + " por m²."
	}
	return s + fmt.Sprintf(" Basado en %s avisos activos, con su evolución semanal.", formatNumber(float64(d.Place.Active)))
}

var monthNames = [...]string{
	"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio",
	"agosto", "septiembre", "octubre", "noviembre", "diciembre",
}

// monthYear es "noviembre 2026".
func monthYear(t time.Time) string { return monthNames[t.Month()-1] + " " + t.Format("2006") }

// absURL arma la URL absoluta de un path con el host del pedido (no hay una
// URL pública configurada).
func absURL(r *http.Request, path string) string {
	scheme := "http"
	if secureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}

// --- sitemap y robots ------------------------------------------------------

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	NS      string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

// sitemap lista las páginas públicas indexables: home, estadísticas, el
// índice de barrios, las ciudades y los barrios con avisos suficientes.
func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	cities, err := s.places(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	day := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02")
	}
	set := sitemapURLSet{NS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	for _, p := range []string{"/", "/estadisticas", "/barrios"} {
		set.URLs = append(set.URLs, sitemapURL{Loc: absURL(r, p)})
	}
	for _, c := range cities {
		idx := c.Indexed()
		if len(idx) == 0 {
			continue
		}
		set.URLs = append(set.URLs, sitemapURL{Loc: absURL(r, c.Path()), LastMod: day(c.LastSeen)})
		for _, p := range idx {
			set.URLs = append(set.URLs, sitemapURL{Loc: absURL(r, p.Path()), LastMod: day(p.LastSeen)})
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", publicCache)
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(set)
}

// robotsDisallow son las rutas privadas o sin valor para buscadores.
var robotsDisallow = []string{
	"/login", "/signup", "/logout", "/mis-busquedas", "/searches/",
	"/favoritos", "/comparar", "/c/", "/admin/", "/api/", "/explore/export.csv",
}

func (s *Server) robots(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	for _, p := range robotsDisallow {
		b.WriteString("Disallow: " + p + "\n")
	}
	b.WriteString("\nSitemap: " + absURL(r, "/sitemap.xml") + "\n")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", publicCache)
	_, _ = w.Write([]byte(b.String()))
}
