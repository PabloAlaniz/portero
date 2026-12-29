package mercadolibre

import (
	"strconv"
	"strings"

	"github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles"

	"github.com/pabloalaniz/portero/internal/domain"
)

// typeLabels es el nombre visible de cada tipo del sitio.
var typeLabels = map[string]string{
	"departamentos": "Departamentos", "casas": "Casas", "ph": "PH",
	"terrenos-lotes": "Terrenos", "oficinas": "Oficinas",
	"quintas": "Quintas Vacacionales",
}

// listing traduce un aviso de la librería al del dominio de portero.
func (s *Source) listing(l inmuebles.Listing) domain.Listing {
	out := domain.Listing{
		ID:           l.ID,
		URL:          s.site.fromSite(l.URL),
		Title:        l.Title,
		Description:  l.Description,
		PropertyType: typeLabel(l.PropertyType),
		PostingType:  domain.PostingProperty,
		Features: domain.Features{
			TotalAreaM2: l.Features.TotalAreaM2, CoveredAreaM2: l.Features.CoveredAreaM2,
			Rooms: l.Features.Rooms, Bedrooms: l.Features.Bedrooms, Bathrooms: l.Features.Bathrooms,
			Garages: l.Features.ParkingSpaces, AgeYears: l.Features.AgeYears, Extra: l.Features.Other,
		},
		Location: domain.Location{
			Address: l.Location.Address, Neighborhood: l.Location.Neighborhood,
			City: l.Location.City, Province: l.Location.State, Raw: l.Location.Text,
		},
		Photos:    l.Photos,
		Publisher: domain.Publisher{Name: l.Seller},
		Amenities: l.Amenities,
		Source:    ID,
		Parser:    l.Parser,
	}
	if l.Development {
		out.PostingType = domain.PostingDevelopment
	}
	if l.Price != nil {
		out.Prices = []domain.Price{{Amount: l.Price.Amount, Currency: domain.Currency(l.Price.Currency), Operation: operations[l.Operation]}}
	}
	if l.Expenses != nil {
		out.Expenses = &domain.Price{Amount: l.Expenses.Amount, Currency: domain.Currency(l.Expenses.Currency)}
	}
	if l.Location.Lat != nil && l.Location.Lon != nil {
		out.Geo = &domain.GeoPoint{Lat: *l.Location.Lat, Lon: *l.Location.Lon}
	}
	out.Summary = summary(out)
	return out
}

func typeLabel(slug string) string {
	if label, ok := typeLabels[slug]; ok {
		return label
	}
	if slug == "" {
		return ""
	}
	return strings.ToUpper(slug[:1]) + slug[1:]
}

// summary arma el resumen de una línea: "Departamentos · 40 m² · 2 amb.".
func summary(l domain.Listing) string {
	var parts []string
	if l.PropertyType != "" {
		parts = append(parts, l.PropertyType)
	}
	area := l.Features.TotalAreaM2
	if area == nil {
		area = l.Features.CoveredAreaM2
	}
	if area != nil {
		parts = append(parts, strconv.FormatFloat(*area, 'f', -1, 64)+" m²")
	}
	if l.Features.Rooms != nil {
		parts = append(parts, strconv.Itoa(*l.Features.Rooms)+" amb.")
	}
	return strings.Join(parts, " · ")
}
