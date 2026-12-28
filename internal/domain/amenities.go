package domain

import (
	"regexp"
	"slices"
	"strings"
)

// AmenityTagsVersion versiona el diccionario de amenities: al cambiar
// patrones, alias o tags hay que subirlo para que la base re-etiquete los
// avisos ya guardados.
const AmenityTagsVersion = 1

// amenityDef es un amenity canónico: cómo se llama en la ficha (alias, ya
// normalizados con normText) y cómo se lo reconoce en la descripción.
type amenityDef struct {
	Tag     string
	aliases []string
	text    *regexp.Regexp
	// skip descarta un match cuando el contexto cercano lo contradice
	// ("pileta de cocina", "Patio Bullrich").
	skip *regexp.Regexp
}

// amenityDefs es el diccionario curado, en el orden en que se muestran.
// Los patrones se aplican sobre el texto normalizado (minúsculas, sin tildes).
var amenityDefs = []amenityDef{
	{Tag: "Parrilla", aliases: []string{"parrilla"}, text: regexp.MustCompile(`\bparrill`)},
	{
		Tag: "Patio", aliases: []string{"patio"}, text: regexp.MustCompile(`\bpatio`),
		skip: regexp.MustCompile(`patio (bullrich|de luz|de aire|interno del edificio)`),
	},
	{Tag: "Terraza", aliases: []string{"terraza"}, text: regexp.MustCompile(`\bterraz`)},
	{Tag: "Balcón", aliases: []string{"balcon"}, text: regexp.MustCompile(`\bbalcon`)},
	{
		Tag: "Jardín", aliases: []string{"jardin"}, text: regexp.MustCompile(`\bjardin`),
		skip: regexp.MustCompile(`jardin(es)? (de infantes|maternal|botanico|japones|zoologico)`),
	},
	{Tag: "Quincho", aliases: []string{"quincho"}, text: regexp.MustCompile(`\bquincho`)},
	{
		Tag: "Pileta", aliases: []string{"pileta", "piscina"}, text: regexp.MustCompile(`\b(pileta|piscina)`),
		skip: regexp.MustCompile(`(pileta|piscina)s? de (cocina|lavar|lavadero|acero)|doble pileta`),
	},
	{Tag: "SUM", aliases: []string{"sum"}, text: regexp.MustCompile(`\bs\.?u\.?m\b|\bsalon de usos multiples`)},
	{Tag: "Gimnasio", aliases: []string{"gimnasio"}, text: regexp.MustCompile(`\b(gimnasio|gym)\b`)},
	{Tag: "Solarium", aliases: []string{"solarium"}, text: regexp.MustCompile(`\bsolarium`)},
	{Tag: "Laundry", aliases: []string{"laundry"}, text: regexp.MustCompile(`\b(laundry|lavanderia)\b`)},
	{Tag: "Baulera", aliases: []string{"baulera"}, text: regexp.MustCompile(`\bbauler`)},
	{
		Tag: "Cochera", aliases: []string{"cochera"}, text: regexp.MustCompile(`\b(cochera|garage|garaje)`),
		skip: regexp.MustCompile(`(cochera|garage|garaje)s? (opcional|a convenir|aparte|en alquiler)|opcion(al)? (de |a )?(cochera|garage|garaje)`),
	},
	{
		Tag: "Permite mascotas", aliases: []string{"permite mascotas"},
		text: regexp.MustCompile(`\b(permite|acepta|aceptan|se permiten|apto) mascotas|\bpet friendly`),
	},
	{Tag: "Apto crédito", aliases: []string{"apto credito"}, text: regexp.MustCompile(`\bapto (a )?(credito|banco)`)},
}

// AmenityTagNames son los tags canónicos, en el orden del diccionario.
func AmenityTagNames() []string {
	out := make([]string, len(amenityDefs))
	for i, d := range amenityDefs {
		out[i] = d.Tag
	}
	return out
}

// IsAmenityTag dice si s es un tag canónico.
func IsAmenityTag(s string) bool {
	return slices.ContainsFunc(amenityDefs, func(d amenityDef) bool { return d.Tag == s })
}

var accentFold = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

// normText pasa a minúsculas y saca tildes (los patrones están en ASCII).
func normText(s string) string { return accentFold.Replace(strings.ToLower(s)) }

// DetectAmenities devuelve los tags que menciona un texto (descripción),
// en el orden del diccionario. Ignora menciones negadas ("sin cochera") y
// las que el contexto descarta ("pileta de cocina").
func DetectAmenities(text string) []string {
	t := normText(text)
	var out []string
	for _, d := range amenityDefs {
		for _, m := range d.text.FindAllStringIndex(t, -1) {
			if negated(t[:m[0]]) {
				continue
			}
			if d.skip != nil && d.skip.MatchString(t[max(m[0]-20, 0):min(m[1]+30, len(t))]) {
				continue
			}
			out = append(out, d.Tag)
			break
		}
	}
	return out
}

var (
	clauseBreak = regexp.MustCompile(`[,.;:!?()\n]`)
	negVerbs    = map[string]bool{"tiene": true, "posee": true, "cuenta": true, "dispone": true, "hay": true, "incluye": true}
	// hypothetical: lo que se podría agregar no es un amenity ("con
	// posibilidad de incorporar parrilla", "se puede hacer pileta").
	hypothetical = regexp.MustCompile(`(posibilidad|opcion|factibilidad|proyecto) de( (incorporar|hacer|construir|instalar|agregar|armar))?( (una?|la|el))? $|` +
		`(se puede|se podria|podria|puede|apto para) (incorporar|hacer|construir|instalar|agregar|armar)( (una?|la|el))? $`)
)

// negated mira las palabras previas a una mención, dentro de la misma
// frase: "sin balcón", "no tiene cochera", "no cuenta con patio". Un "con"
// o una "y" en el medio cortan la negación ("sin expensas y con patio").
func negated(before string) bool {
	if loc := clauseBreak.FindAllStringIndex(before, -1); len(loc) > 0 {
		before = before[loc[len(loc)-1][1]:]
	}
	if hypothetical.MatchString(before) {
		return true
	}
	w := strings.Fields(before)
	for i := len(w) - 1; i >= 0 && i >= len(w)-4; i-- {
		switch {
		case w[i] == "sin":
			return true
		case w[i] == "no":
			return i+1 < len(w) && negVerbs[w[i+1]]
		case w[i] == "con" && (i == 0 || w[i-1] != "cuenta"), w[i] == "y", w[i] == "e":
			return false
		}
	}
	return false
}

// AmenityTags devuelve los tags canónicos de un aviso: los de la ficha
// (amenities y cocheras) más los detectados en la descripción. fromText son
// los que salen solo de la descripción (pueden ser falsos positivos).
func AmenityTags(l Listing) (tags, fromText []string) {
	have := map[string]bool{}
	for _, a := range l.Amenities {
		n := normText(strings.TrimSpace(a))
		for _, d := range amenityDefs {
			if slices.Contains(d.aliases, n) {
				have[d.Tag] = true
			}
		}
	}
	if g := l.Features.Garages; g != nil && *g > 0 {
		have["Cochera"] = true
	}
	detected := map[string]bool{}
	for _, t := range DetectAmenities(l.Title + ". " + l.Description) {
		detected[t] = true
	}
	tags, fromText = []string{}, []string{}
	for _, d := range amenityDefs {
		switch {
		case have[d.Tag]:
			tags = append(tags, d.Tag)
		case detected[d.Tag]:
			tags = append(tags, d.Tag)
			fromText = append(fromText, d.Tag)
		}
	}
	return tags, fromText
}
