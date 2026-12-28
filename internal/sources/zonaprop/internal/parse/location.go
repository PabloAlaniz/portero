package parse

import (
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// LocNode es un nivel del árbol de ubicación de Zonaprop
// (SUBZONA → ZONA → BARRIO → CIUDAD → PROVINCIA → PAIS).
type LocNode struct {
	ID, Name, Label string
}

// CABA es el nombre que usa el sitio para la Ciudad de Buenos Aires.
const CABA = "Capital Federal"

// ApplyLocationTree vuelca el árbol (del nivel más específico al más general)
// en domain.Location con un criterio único para CABA y GBA:
//
//	CABA: ZONA:Palermo Hollywood > BARRIO:Palermo > CIUDAD:Capital Federal
//	      → Zone=Palermo Hollywood, Neighborhood=Palermo, City=Province=Capital Federal
//	GBA:  SUBZONA:Los Lagos > ZONA:Nordelta > CIUDAD:Tigre > PROVINCIA:GBA Norte
//	      → Zone=Los Lagos, Neighborhood=Nordelta, City=Tigre, Province=GBA Norte
func ApplyLocationTree(dst *domain.Location, nodes []LocNode) {
	var subzona, zona, barrio string
	for _, n := range nodes {
		if n.ID != "" {
			dst.LocationIDs = append(dst.LocationIDs, n.ID)
		}
		// El sitio a veces manda los nombres con espacios de más ("Mendoza "),
		// que después parten una misma provincia en dos.
		n.Name = strings.TrimSpace(n.Name)
		switch strings.ToUpper(n.Label) {
		case "SUBZONA", "SUBBARRIO":
			subzona = n.Name
		case "ZONA":
			zona = n.Name
		case "BARRIO", "LOCALIDAD":
			barrio = n.Name
		case "CIUDAD", "PARTIDO":
			dst.City = n.Name
		case "PROVINCIA":
			dst.Province = n.Name
		}
	}
	switch {
	case barrio != "": // CABA: la ZONA es un sub-barrio
		dst.Neighborhood, dst.Zone = barrio, firstNonEmpty(zona, subzona)
	case zona != "": // GBA: la ZONA es la localidad
		dst.Neighborhood, dst.Zone = zona, subzona
	default:
		dst.Neighborhood = subzona
	}
	if dst.Province == "" && dst.City == CABA {
		dst.Province = CABA
	}
}

// ApplyLocationText interpreta el texto de ubicación de las tarjetas
// ("Palermo Hollywood, Palermo", "Munro, Vicente López", "Belgrano, Capital
// Federal") cuando no hay JSON. El segundo término es el padre del primero en
// el árbol; para saber qué nivel es usamos listas de barrios de CABA y
// partidos del GBA.
func ApplyLocationText(dst *domain.Location, raw string) {
	dst.Raw = raw
	var parts []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	switch len(parts) {
	case 0:
		return
	case 1:
		dst.Neighborhood = parts[0]
		applyKnownCity(dst, parts[0])
		return
	}
	a, b := parts[len(parts)-2], parts[len(parts)-1]
	switch {
	case strings.EqualFold(b, CABA) || strings.EqualFold(b, "CABA"):
		dst.Neighborhood, dst.City, dst.Province = a, CABA, CABA
	case strings.HasPrefix(strings.ToUpper(b), "GBA") || strings.EqualFold(b, "Buenos Aires"):
		// "Tigre, GBA Norte": aviso ubicado solo a nivel partido
		dst.City, dst.Province = a, b
	case isCABABarrio(b):
		dst.Zone, dst.Neighborhood, dst.City, dst.Province = a, b, CABA, CABA
	case gbaPartidos[norm(b)] != "":
		dst.Neighborhood, dst.City, dst.Province = a, b, gbaPartidos[norm(b)]
	default: // b es una localidad (p. ej. Nordelta) y a un barrio dentro de ella
		dst.Zone, dst.Neighborhood = a, b
	}
}

func applyKnownCity(dst *domain.Location, name string) {
	if isCABABarrio(name) {
		dst.City, dst.Province = CABA, CABA
	} else if z := gbaPartidos[norm(name)]; z != "" {
		dst.City, dst.Province = name, z
	}
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func norm(s string) string { return domain.Slugify(s) }

func isCABABarrio(s string) bool { return cabaBarrios[norm(s)] }

// cabaBarrios: los 48 barrios oficiales más las variantes que usa el sitio.
var cabaBarrios = func() map[string]bool {
	m := map[string]bool{}
	for _, b := range []string{
		"Agronomía", "Almagro", "Balvanera", "Barracas", "Belgrano", "Boedo", "Caballito", "Chacarita",
		"Coghlan", "Colegiales", "Constitución", "Flores", "Floresta", "La Boca", "Boca", "La Paternal", "Paternal",
		"Liniers", "Mataderos", "Monte Castro", "Montserrat", "Monserrat", "Nueva Pompeya", "Pompeya", "Núñez",
		"Palermo", "Parque Avellaneda", "Parque Chacabuco", "Parque Chas", "Parque Patricios", "Puerto Madero",
		"Recoleta", "Retiro", "Saavedra", "San Cristóbal", "San Nicolás", "San Telmo", "Vélez Sarsfield",
		"Versalles", "Villa Crespo", "Villa del Parque", "Villa Devoto", "Villa General Mitre", "Villa Lugano",
		"Villa Luro", "Villa Ortúzar", "Villa Pueyrredón", "Villa Real", "Villa Riachuelo", "Villa Santa Rita",
		"Villa Soldati", "Villa Urquiza", "Centro / Microcentro", "Microcentro", "Once", "Abasto", "Barrio Norte",
		"Congreso", "Tribunales", "Las Cañitas", "Catalinas",
	} {
		m[norm(b)] = true
	}
	return m
}()

// gbaPartidos mapea partidos del Gran Buenos Aires a la "provincia" que usa
// Zonaprop (GBA Norte / Oeste / Sur).
var gbaPartidos = func() map[string]string {
	m := map[string]string{}
	add := func(zone string, names ...string) {
		for _, n := range names {
			m[norm(n)] = zone
		}
	}
	add("GBA Norte", "Vicente López", "San Isidro", "San Fernando", "Tigre", "Escobar", "Pilar",
		"General San Martín", "San Martín", "San Miguel", "José C. Paz", "Malvinas Argentinas", "Campana", "Zárate", "Exaltación de la Cruz")
	add("GBA Oeste", "Tres de Febrero", "Hurlingham", "Ituzaingó", "Morón", "La Matanza", "Merlo", "Moreno",
		"General Rodríguez", "Marcos Paz", "Luján")
	add("GBA Sur", "Avellaneda", "Lanús", "Lomas de Zamora", "Quilmes", "Berazategui", "Florencio Varela",
		"Almirante Brown", "Esteban Echeverría", "Ezeiza", "Presidente Perón", "San Vicente", "Cañuelas", "La Plata", "Berisso", "Ensenada")
	return m
}()
