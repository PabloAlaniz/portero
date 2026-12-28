package domain

import (
	"slices"
	"testing"
)

func TestDetectAmenities(t *testing.T) {
	cases := map[string][]string{
		"Hermoso PH con patio y parrilla.":                     {"Parrilla", "Patio"},
		"TERRAZA propia de 20 m²":                              {"Terraza"},
		"Balcón aterrazado al frente":                          {"Balcón"},
		"Sin cochera. Luminoso.":                               nil,
		"No tiene balcón":                                      nil,
		"El edificio no cuenta con pileta":                     nil,
		"Sin expensas y con patio":                             {"Patio"},
		"Sin balcón, pero con parrilla en la terraza común":    {"Parrilla", "Terraza"},
		"Cocina con doble pileta de acero":                     nil,
		"A metros del Patio Bullrich y del Jardín Japonés":     nil,
		"Amenities: SUM, gym, piscina y solarium":              {"Pileta", "SUM", "Gimnasio", "Solarium"},
		"Cochera opcional":                                     nil,
		"Amplio balcón con posibilidad de incorporar parrilla": {"Balcón"},
		"En la terraza se puede hacer una pileta":              {"Terraza"},
		"Apto crédito. Se permiten mascotas.":                  {"Permite mascotas", "Apto crédito"},
		"Suma 3 ambientes, baulera y laundry en el edificio":   {"Laundry", "Baulera"},
	}
	for in, want := range cases {
		if got := DetectAmenities(in); !slices.Equal(got, want) {
			t.Errorf("DetectAmenities(%q)=%v, want %v", in, got, want)
		}
	}
}

func TestAmenityTags(t *testing.T) {
	g := 1
	l := Listing{
		Source:      "zonaprop",
		Title:       "Dúplex con terraza",
		Description: "Patio con parrilla.",
		Amenities:   []string{"Parrilla", "Piscina", "Hidromasaje"},
		Features:    Features{Garages: &g},
	}
	tags, fromText := AmenityTags(l)
	if want := []string{"Parrilla", "Patio", "Terraza", "Pileta", "Cochera"}; !slices.Equal(tags, want) {
		t.Errorf("tags=%v, want %v", tags, want)
	}
	if want := []string{"Patio", "Terraza"}; !slices.Equal(fromText, want) {
		t.Errorf("fromText=%v, want %v", fromText, want)
	}
	if tags, fromText := AmenityTags(Listing{}); len(tags) != 0 || len(fromText) != 0 || tags == nil {
		t.Errorf("aviso vacío: %v %v", tags, fromText)
	}
	if !IsAmenityTag("Parrilla") || IsAmenityTag("parrilla") || len(AmenityTagNames()) != len(amenityDefs) {
		t.Error("IsAmenityTag / AmenityTagNames")
	}
}
