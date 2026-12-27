package detail

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
)

// decodeCoord acepta coordenadas en base64 (como las publica la ficha) o en claro.
func decodeCoord(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v, true
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	return v, err == nil
}

// DecodeCoord se exporta para tests y otros adaptadores.
func DecodeCoord(s string) (float64, bool) { return decodeCoord(s) }

var daysRe = regexp.MustCompile(`(?i)hace\s+(\d+|un|una)\s+(d[ií]a|mes|a[ñn]o|hora|semana)`)

// parseDaysAgo interpreta "Publicado hace 12 días", "hace 1 mes", "hoy".
func parseDaysAgo(s string) *int {
	ls := strings.ToLower(s)
	if strings.Contains(ls, "hoy") || strings.Contains(ls, "hora") {
		z := 0
		return &z
	}
	m := daysRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	n := 1
	if v, err := strconv.Atoi(m[1]); err == nil {
		n = v
	}
	unit := strings.ToLower(m[2])
	switch {
	case strings.HasPrefix(unit, "sem"):
		n *= 7
	case strings.HasPrefix(unit, "mes"):
		n *= 30
	case strings.HasPrefix(unit, "a"):
		n *= 365
	}
	return &n
}

// ParseDaysAgo se exporta para tests.
func ParseDaysAgo(s string) *int { return parseDaysAgo(s) }
