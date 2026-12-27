package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ErrDrift indica que la fuente respondió bien pero su estructura ya no es la
// que esperan los parsers (cambió el HTML o el JSON embebido).
var ErrDrift = errors.New("la estructura de la fuente cambió")

// DoctorInput configura el chequeo.
type DoctorInput struct {
	Query domain.SearchQuery
	// Detail además pide la ficha del primer aviso (un request más).
	Detail bool
}

// Check es una verificación individual.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// DoctorReport es el resultado del chequeo.
type DoctorReport struct {
	Source   domain.SourceID `json:"source"`
	URL      string          `json:"url"`
	Parser   string          `json:"parser"`
	Listings int             `json:"listings"`
	Checks   []Check         `json:"checks"`
	Healthy  bool            `json:"healthy"`
}

// Doctor descarga una página real (y opcionalmente una ficha) y verifica que
// los parsers sigan extrayendo los datos esperados. Pensado para correr
// periódicamente con un único request.
type Doctor struct{ loader pageLoader }

// NewDoctor construye el caso de uso.
func NewDoctor(d Deps) *Doctor { return &Doctor{loader: pageLoader{d: d}} }

// Umbrales: algunos avisos legítimamente no informan precio ("Consultar") o
// fotos, pero si la mayoría no los trae, el parser dejó de encontrarlos.
const (
	minPriceRatio    = 0.7
	minLocationRatio = 0.9
	minPhotoRatio    = 0.7
)

// Execute corre el chequeo. Devuelve el reporte y, si algo falló, ErrDrift
// (estructura) o el error de descarga (challenge, red, HTTP).
func (uc *Doctor) Execute(ctx context.Context, in DoctorInput) (DoctorReport, error) {
	if err := in.Query.Validate(); err != nil {
		return DoctorReport{}, err
	}
	src, err := uc.loader.source(in.Query.Source)
	if err != nil {
		return DoctorReport{}, err
	}
	u, err := src.SearchURL(in.Query, 1)
	if err != nil {
		return DoctorReport{}, err
	}
	rep := DoctorReport{Source: src.Info().ID, URL: u}
	page, err := uc.loader.loadListingPage(ctx, src, u)
	if err != nil {
		var pe *ParseError
		if !errors.As(err, &pe) {
			return rep, err // challenge, red o HTTP: no dice nada de la estructura
		}
		rep.Checks = append(rep.Checks, Check{Name: "parseo del listado", Detail: pe.Err.Error()})
		return rep, fmt.Errorf("%w: %w", ErrDrift, err)
	}
	rep.Parser, rep.Listings = page.Parser, len(page.Listings)
	n := len(page.Listings)
	ratio := func(ok func(domain.Listing) bool) (float64, string) {
		c := 0
		for _, li := range page.Listings {
			if ok(li) {
				c++
			}
		}
		if n == 0 {
			return 0, "0/0"
		}
		return float64(c) / float64(n), fmt.Sprintf("%d/%d", c, n)
	}
	add := func(name string, ok bool, detail string) {
		rep.Checks = append(rep.Checks, Check{Name: name, OK: ok, Detail: detail})
	}

	add("parser principal", !page.Fallback, "parser="+page.Parser)
	add("avisos en la página", n > 0, fmt.Sprintf("%d avisos", n))
	add("paginación", page.Paging.Total > 0 && page.Paging.TotalPages > 0,
		fmt.Sprintf("total=%d páginas=%d", page.Paging.Total, page.Paging.TotalPages))
	r, d := ratio(func(l domain.Listing) bool { return l.Validate() == nil && l.URL != "" })
	add("id y URL", n > 0 && r == 1, d)
	r, d = ratio(func(l domain.Listing) bool { _, ok := l.MainPrice(in.Query.Operation); return ok })
	add("precio", r >= minPriceRatio, d)
	r, d = ratio(func(l domain.Listing) bool { return l.Location.Neighborhood != "" || l.Location.City != "" })
	add("ubicación", r >= minLocationRatio, d)
	r, d = ratio(func(l domain.Listing) bool { return len(l.Photos) > 0 })
	add("fotos", r >= minPhotoRatio, d)

	if in.Detail && n > 0 {
		if err := uc.checkDetail(ctx, page.Listings[0], add); err != nil {
			return rep, err
		}
	}
	rep.Healthy = true
	for _, c := range rep.Checks {
		rep.Healthy = rep.Healthy && c.OK
	}
	if !rep.Healthy {
		return rep, ErrDrift
	}
	return rep, nil
}

func (uc *Doctor) checkDetail(ctx context.Context, li domain.Listing, add func(string, bool, string)) error {
	src, err := uc.loader.source(li.Source)
	if err != nil {
		return err
	}
	d, err := uc.loader.loadDetail(ctx, src, li.URL)
	if err != nil {
		var pe *ParseError
		if !errors.As(err, &pe) {
			return err
		}
		add("ficha: parseo", false, pe.Err.Error())
		return nil
	}
	add("ficha: id", d.ID == li.ID, fmt.Sprintf("listado=%s ficha=%s", li.ID, d.ID))
	add("ficha: descripción", d.Description != "", fmt.Sprintf("%d caracteres", len(d.Description)))
	add("ficha: coordenadas", d.Geo != nil, fmt.Sprintf("geo=%v", d.Geo != nil))
	return nil
}
