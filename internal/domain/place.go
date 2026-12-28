package domain

import "time"

// NeighborhoodCount son los avisos activos de un barrio de una ciudad.
type NeighborhoodCount struct {
	City         string    `json:"city"`
	Neighborhood string    `json:"neighborhood"`
	Active       int       `json:"active"`
	LastSeen     time.Time `json:"last_seen"`
}

// cityAliases son los slugs de ciudad que no salen de Slugify: lo que la
// gente escribe y busca, no el nombre formal que traen las fuentes.
var cityAliases = map[string]string{
	"capital-federal": "caba",
}

// CitySlug es el slug público de una ciudad ("Capital Federal" → "caba",
// "Tigre" → "tigre").
func CitySlug(city string) string {
	s := Slugify(city)
	if a, ok := cityAliases[s]; ok {
		return a
	}
	return s
}

// CityLabel es el nombre corto para mostrar ("Capital Federal" → "CABA").
func CityLabel(city string) string {
	if CitySlug(city) == "caba" {
		return "CABA"
	}
	return city
}
