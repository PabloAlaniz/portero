package domain

import (
	"strings"
	"time"
)

// Features son las características principales de un aviso. Los punteros
// distinguen "no informado" (nil) de cero.
type Features struct {
	TotalAreaM2   *float64 `json:"total_area_m2,omitempty"`
	CoveredAreaM2 *float64 `json:"covered_area_m2,omitempty"`
	Rooms         *int     `json:"rooms,omitempty"`     // ambientes
	Bedrooms      *int     `json:"bedrooms,omitempty"`  // dormitorios
	Bathrooms     *int     `json:"bathrooms,omitempty"` // baños
	Toilets       *int     `json:"toilets,omitempty"`
	Garages       *int     `json:"garages,omitempty"` // cocheras
	AgeYears      *int     `json:"age_years,omitempty"`
	// Extra guarda características no tipadas (disposición, orientación, ...).
	Extra map[string]string `json:"extra,omitempty"`
}

// GeoPoint es una coordenada WGS84.
type GeoPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Valid descarta (0,0) y valores fuera de rango.
func (g GeoPoint) Valid() bool {
	return g.Lat != 0 && g.Lon != 0 && g.Lat >= -90 && g.Lat <= 90 && g.Lon >= -180 && g.Lon <= 180
}

// Location es la ubicación administrativa de un aviso.
type Location struct {
	Address      string   `json:"address,omitempty"`
	Zone         string   `json:"zone,omitempty"`         // sub-barrio (p. ej. Palermo Hollywood)
	Neighborhood string   `json:"neighborhood,omitempty"` // barrio
	City         string   `json:"city,omitempty"`
	Province     string   `json:"province,omitempty"`
	LocationIDs  []string `json:"location_ids,omitempty"`
	// Raw es el texto de ubicación tal como aparece en la tarjeta (fallback DOM).
	Raw string `json:"raw,omitempty"`
}

// Publisher es quien publica el aviso (inmobiliaria o particular).
type Publisher struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	URL     string `json:"url,omitempty"`
	LogoURL string `json:"logo_url,omitempty"`
}

// Tipos de publicación canónicos (Listing.PostingType). Cada fuente traduce
// los suyos a estos; uno que no encaja queda vacío.
const (
	PostingProperty    = "PROPERTY"    // una propiedad
	PostingDevelopment = "DEVELOPMENT" // un emprendimiento (varias unidades)
)

// Listing es un aviso inmobiliario.
type Listing struct {
	ID           string     `json:"id"`
	URL          string     `json:"url"`
	Title        string     `json:"title,omitempty"`
	Summary      string     `json:"summary,omitempty"` // "Departamento · 40m² · 2 Ambientes"
	Description  string     `json:"description,omitempty"`
	PropertyType string     `json:"property_type,omitempty"`
	PostingType  string     `json:"posting_type,omitempty"` // PostingProperty | PostingDevelopment
	Prices       []Price    `json:"prices,omitempty"`
	Expenses     *Price     `json:"expenses,omitempty"`
	Features     Features   `json:"features"`
	Location     Location   `json:"location"`
	Geo          *GeoPoint  `json:"geo,omitempty"`
	Photos       []string   `json:"photos,omitempty"`
	Publisher    Publisher  `json:"publisher"`
	Amenities    []string   `json:"amenities,omitempty"`
	Status       string     `json:"status,omitempty"`
	Reserved     bool       `json:"reserved"`
	ModifiedAt   *time.Time `json:"modified_at,omitempty"`
	PublishedAt  *time.Time `json:"published_at,omitempty"`
	DaysOnline   *int       `json:"days_online,omitempty"`
	Views        *int       `json:"views,omitempty"`
	Source       SourceID   `json:"source"`           // fuente de la que salió (zonaprop…)
	Parser       string     `json:"parser,omitempty"` // parser que lo produjo
	SearchURL    string     `json:"search_url,omitempty"`
	ScrapedAt    time.Time  `json:"scraped_at"`
	DetailLoaded bool       `json:"detail_loaded"`
}

// MainPrice devuelve el precio de la operación pedida, o el primero informado.
func (l Listing) MainPrice(op Operation) (Price, bool) {
	for _, p := range l.Prices {
		if op != OperationUnknown && p.Operation == op && !p.IsZero() {
			return p, true
		}
	}
	for _, p := range l.Prices {
		if !p.IsZero() {
			return p, true
		}
	}
	return Price{}, false
}

// PricePerM2 calcula el precio por m² (total, o cubierto si falta el total).
func (l Listing) PricePerM2(op Operation) (float64, Currency, bool) {
	p, ok := l.MainPrice(op)
	if !ok {
		return 0, "", false
	}
	area := l.Features.TotalAreaM2
	if area == nil || *area <= 0 {
		area = l.Features.CoveredAreaM2
	}
	if area == nil || *area <= 0 {
		return 0, "", false
	}
	return p.Amount / *area, p.Currency, true
}

// FillDaysOnline completa los días publicado desde la fecha de publicación
// cuando la ficha no los dice (p. ej. una fuente que solo pone "hace más de
// 1 año"). Se cuentan hasta ScrapedAt.
func (l *Listing) FillDaysOnline() {
	if l.DaysOnline != nil || l.PublishedAt == nil || l.ScrapedAt.IsZero() || l.ScrapedAt.Before(*l.PublishedAt) {
		return
	}
	d := int(l.ScrapedAt.Sub(*l.PublishedAt).Hours() / 24)
	l.DaysOnline = &d
}

// Validate verifica invariantes mínimas de un aviso: id en su fuente y fuente.
func (l Listing) Validate() error {
	if strings.TrimSpace(l.ID) == "" || strings.Contains(l.ID, "/") || !l.Source.Valid() {
		return ErrInvalidListing
	}
	return nil
}

// MergeDetail completa el aviso del listado con los datos de su ficha.
// Los datos de la ficha tienen prioridad cuando están informados.
func (l Listing) MergeDetail(d Listing) Listing {
	pick := func(a, b string) string {
		if b != "" {
			return b
		}
		return a
	}
	l.Title = pick(l.Title, d.Title)
	l.Summary = pick(l.Summary, d.Summary)
	l.Description = pick(l.Description, d.Description)
	// El tipo se nombra distinto en el listado ("Departamentos") y en la
	// ficha ("Apartamento"): manda el del listado, que es el de los filtros.
	if l.PropertyType == "" {
		l.PropertyType = d.PropertyType
	}
	l.Status = pick(l.Status, d.Status)
	if len(d.Prices) > 0 {
		l.Prices = d.Prices
	}
	if d.Expenses != nil {
		l.Expenses = d.Expenses
	}
	l.Features = mergeFeatures(l.Features, d.Features)
	l.Location.Address = pick(l.Location.Address, d.Location.Address)
	l.Location.Zone = pick(l.Location.Zone, d.Location.Zone)
	l.Location.Neighborhood = pick(l.Location.Neighborhood, d.Location.Neighborhood)
	l.Location.City = pick(l.Location.City, d.Location.City)
	l.Location.Province = pick(l.Location.Province, d.Location.Province)
	if d.Geo != nil && d.Geo.Valid() {
		l.Geo = d.Geo
	}
	if len(d.Photos) > len(l.Photos) {
		l.Photos = d.Photos
	}
	l.Publisher.ID = pick(l.Publisher.ID, d.Publisher.ID)
	l.Publisher.Name = pick(l.Publisher.Name, d.Publisher.Name)
	l.Publisher.URL = pick(l.Publisher.URL, d.Publisher.URL)
	l.Publisher.LogoURL = pick(l.Publisher.LogoURL, d.Publisher.LogoURL)
	if len(d.Amenities) > 0 {
		l.Amenities = d.Amenities
	}
	if d.PublishedAt != nil {
		l.PublishedAt = d.PublishedAt
	}
	if d.DaysOnline != nil {
		l.DaysOnline = d.DaysOnline
	}
	if d.Views != nil {
		l.Views = d.Views
	}
	l.Reserved = l.Reserved || d.Reserved
	l.DetailLoaded = true
	return l
}

// KeepDetail devuelve la tarjeta l (un aviso recién leído del listado)
// completada con lo que prev, el mismo aviso ya guardado con su ficha, sabe
// y la tarjeta no trae. Lo que informa la tarjeta manda: es más nuevo. Así
// volver a ver un aviso en un listado no borra lo que dio su ficha.
func (l Listing) KeepDetail(prev Listing) Listing {
	if !prev.DetailLoaded || l.DetailLoaded {
		return l
	}
	photos := l.Photos
	l = l.CompleteWith(prev)
	// La ficha trae la galería entera; la tarjeta, unas pocas fotos.
	if len(prev.Photos) > len(photos) {
		l.Photos = prev.Photos
	}
	l.DetailLoaded = true
	return l
}

// CompleteWith llena lo que l no informa con lo que dice other, sin pisar
// ningún dato de l.
func (l Listing) CompleteWith(other Listing) Listing {
	keep := func(cur, old string) string {
		if cur != "" {
			return cur
		}
		return old
	}
	l.Summary = keep(l.Summary, other.Summary)
	l.Description = keep(l.Description, other.Description)
	l.Features = mergeFeatures(other.Features, l.Features)
	l.Location.Address = keep(l.Location.Address, other.Location.Address)
	l.Location.Zone = keep(l.Location.Zone, other.Location.Zone)
	l.Location.Neighborhood = keep(l.Location.Neighborhood, other.Location.Neighborhood)
	l.Location.City = keep(l.Location.City, other.Location.City)
	l.Location.Province = keep(l.Location.Province, other.Location.Province)
	if l.Geo == nil || !l.Geo.Valid() {
		l.Geo = other.Geo
	}
	if len(l.Photos) == 0 {
		l.Photos = other.Photos
	}
	l.Publisher.ID = keep(l.Publisher.ID, other.Publisher.ID)
	l.Publisher.Name = keep(l.Publisher.Name, other.Publisher.Name)
	l.Publisher.URL = keep(l.Publisher.URL, other.Publisher.URL)
	l.Publisher.LogoURL = keep(l.Publisher.LogoURL, other.Publisher.LogoURL)
	if len(l.Amenities) == 0 {
		l.Amenities = other.Amenities
	}
	if l.ModifiedAt == nil {
		l.ModifiedAt = other.ModifiedAt
	}
	if l.PublishedAt == nil {
		l.PublishedAt = other.PublishedAt
	}
	if l.DaysOnline == nil {
		l.DaysOnline = other.DaysOnline
	}
	if l.Views == nil {
		l.Views = other.Views
	}
	return l
}

func mergeFeatures(a, b Features) Features {
	if b.TotalAreaM2 != nil {
		a.TotalAreaM2 = b.TotalAreaM2
	}
	if b.CoveredAreaM2 != nil {
		a.CoveredAreaM2 = b.CoveredAreaM2
	}
	for _, p := range []struct{ dst, src **int }{
		{&a.Rooms, &b.Rooms},
		{&a.Bedrooms, &b.Bedrooms},
		{&a.Bathrooms, &b.Bathrooms},
		{&a.Toilets, &b.Toilets},
		{&a.Garages, &b.Garages},
		{&a.AgeYears, &b.AgeYears},
	} {
		if *p.src != nil {
			*p.dst = *p.src
		}
	}
	if len(b.Extra) > 0 {
		if a.Extra == nil {
			a.Extra = map[string]string{}
		}
		for k, v := range b.Extra {
			a.Extra[k] = v
		}
	}
	return a
}

// Ref identifica el aviso entre todas las fuentes.
func (l Listing) Ref() ListingRef { return ListingRef{Source: l.Source, ID: l.ID} }
