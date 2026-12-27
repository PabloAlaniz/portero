// Package sourcekit tiene piezas genéricas para armar fuentes: interfaces de
// parser, una cadena con fallback y lectores de formatos comunes. No conoce
// ninguna fuente en particular.
package sourcekit

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// ListingParser lee una página de resultados.
type ListingParser interface {
	Name() string
	ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error)
}

// DetailParser lee la ficha de un aviso.
type DetailParser interface {
	Name() string
	ParseDetail(body []byte, pageURL string) (domain.Listing, error)
}

// Chain prueba parsers en orden y devuelve el primer resultado con avisos.
// Implementa ListingParser (patrón Composite / Chain of Responsibility).
type Chain struct{ Parsers []ListingParser }

var _ ListingParser = Chain{}

// Name implementa ListingParser.
func (c Chain) Name() string {
	names := make([]string, len(c.Parsers))
	for i, p := range c.Parsers {
		names[i] = p.Name()
	}
	return "chain(" + strings.Join(names, ",") + ")"
}

// ParseListingPage implementa ListingParser.
func (c Chain) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	var errs []error
	var best *domain.SearchResultPage
	for i, p := range c.Parsers {
		page, err := p.ParseListingPage(body, pageURL)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.Name(), err))
			continue
		}
		page.Fallback = i > 0
		if len(page.Listings) > 0 {
			return page, nil
		}
		if best == nil {
			pg := page
			best = &pg
		}
	}
	if best != nil {
		return *best, nil // página válida pero sin avisos (búsqueda vacía)
	}
	if len(errs) == 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	return domain.SearchResultPage{}, errors.Join(errs...)
}
