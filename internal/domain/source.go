package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// SourceID identifica una fuente de avisos: "zonaprop", "misitio"… El dominio no conoce
// ninguna en particular; las registra el composition root (internal/app).
type SourceID string

var sourceIDRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Valid indica si el id tiene la forma esperada (minúsculas y dígitos).
func (s SourceID) Valid() bool { return sourceIDRe.MatchString(string(s)) }

// ErrInvalidRef indica una referencia a un aviso mal formada.
var ErrInvalidRef = errors.New("referencia de aviso inválida")

// ListingRef identifica un aviso entre todas las fuentes: el id solo es único
// dentro de su fuente.
type ListingRef struct {
	Source SourceID `json:"source"`
	ID     string   `json:"id"`
}

// String devuelve "zonaprop/48845214"; es la forma que usan la web y la CLI.
func (r ListingRef) String() string { return string(r.Source) + "/" + r.ID }

// IsZero indica una referencia vacía.
func (r ListingRef) IsZero() bool { return r.Source == "" && r.ID == "" }

// ParseListingRef interpreta "zonaprop/48845214".
func ParseListingRef(s string) (ListingRef, error) {
	src, id, ok := strings.Cut(strings.TrimSpace(s), "/")
	r := ListingRef{Source: SourceID(src), ID: id}
	if !ok || !r.Source.Valid() || id == "" || strings.ContainsAny(id, "/ ") {
		return ListingRef{}, fmt.Errorf("%w: %q (usá fuente/id, p. ej. zonaprop/123)", ErrInvalidRef, s)
	}
	return r, nil
}
