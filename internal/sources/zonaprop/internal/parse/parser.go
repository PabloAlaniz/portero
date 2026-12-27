// Package parse tiene las utilidades que comparten los parsers de Zonaprop:
// mapeo de características por id estable (CFT*), parseo de números con
// formato argentino, árbol de ubicaciones y datos que salen de la URL.
package parse

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// IDs estables de características principales de Zonaprop. Las etiquetas
// cambian (singular/plural, "tot." vs "Superficie total"), los ids no.
const (
	FeatTotalArea   = "CFT100"
	FeatCoveredArea = "CFT101"
	FeatRooms       = "CFT1"
	FeatBedrooms    = "CFT2"
	FeatBathrooms   = "CFT3"
	FeatToilets     = "CFT4"
	FeatAge         = "CFT5"
	FeatGarages     = "CFT7"
)

// ApplyFeature vuelca una característica (id, etiqueta, valor) en Features.
func ApplyFeature(f *domain.Features, id, label, value string) {
	switch id {
	case FeatTotalArea:
		f.TotalAreaM2 = floatPtr(value)
	case FeatCoveredArea:
		f.CoveredAreaM2 = floatPtr(value)
	case FeatRooms:
		f.Rooms = intPtr(value)
	case FeatBedrooms:
		f.Bedrooms = intPtr(value)
	case FeatBathrooms:
		f.Bathrooms = intPtr(value)
	case FeatToilets:
		f.Toilets = intPtr(value)
	case FeatAge:
		f.AgeYears = intPtr(value)
	case FeatGarages:
		f.Garages = intPtr(value)
	default:
		label = strings.TrimSpace(label)
		if label == "" {
			return
		}
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra[label] = strings.TrimSpace(value)
	}
}

var numRe = regexp.MustCompile(`\d[\d.]*(?:,\d+)?`)

// ParseNumber interpreta números con formato argentino ("1.100.000", "45,5").
func ParseNumber(s string) (float64, bool) {
	m := numRe.FindString(s)
	if m == "" {
		return 0, false
	}
	m = strings.ReplaceAll(m, ".", "")
	m = strings.ReplaceAll(m, ",", ".")
	v, err := strconv.ParseFloat(m, 64)
	return v, err == nil
}

func floatPtr(s string) *float64 {
	if v, ok := ParseNumber(s); ok {
		return &v
	}
	return nil
}

func intPtr(s string) *int {
	if v, ok := ParseNumber(s); ok {
		i := int(v)
		return &i
	}
	return nil
}

// IntPtr es la versión exportada de intPtr.
func IntPtr(s string) *int { return intPtr(s) }

// ParsePriceText interpreta "USD 1.500", "$ 1.100.000", "Consultar precio".
func ParsePriceText(s string) (domain.Price, bool) {
	s = strings.TrimSpace(s)
	v, ok := ParseNumber(s)
	if !ok {
		return domain.Price{}, false
	}
	cur := domain.CurrencyARS
	up := strings.ToUpper(s)
	if strings.Contains(up, "USD") || strings.Contains(up, "U$S") {
		cur = domain.CurrencyUSD
	}
	return domain.Price{Amount: v, Currency: cur}, true
}

var (
	brRe  = regexp.MustCompile(`(?i)<br\s*/?>`)
	tagRe = regexp.MustCompile(`<[^>]+>`)
	wsRe  = regexp.MustCompile(`[ \t]+`)
)

// HTMLToText convierte una descripción HTML en texto plano.
func HTMLToText(s string) string {
	s = brRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = wsRe.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// OperationFromURL deduce la operación desde el slug de una URL de búsqueda.
func OperationFromURL(u string) domain.Operation {
	switch {
	case strings.Contains(u, "-alquiler-temporal"):
		return domain.OperationTempRent
	case strings.Contains(u, "-alquiler"):
		return domain.OperationRent
	case strings.Contains(u, "-venta"):
		return domain.OperationSale
	}
	return domain.OperationUnknown
}

var pageRe = regexp.MustCompile(`-pagina-(\d+)\.html`)

// PageFromURL devuelve el número de página de una URL de búsqueda (1 si no tiene).
func PageFromURL(u string) int {
	if m := pageRe.FindStringSubmatch(u); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 1
}

// StripQuery quita "?..." de una URL (p. ej. ?isFirstImage=true).
func StripQuery(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}
