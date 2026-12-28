package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v3"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// coverageFile es coverage.yaml: el plan de cobertura. Ver examples/coverage.yaml.
type coverageFile struct {
	Every  string           `yaml:"every"`
	Matrix []coverageMatrix `yaml:"matrix"`
	Units  []coverageEntry  `yaml:"units"`
	// Counts: unidades de conteo (solo el total de avisos; 1 pedido).
	Counts []coverageMatrix `yaml:"counts"`
}

// coverageMatrix genera una unidad por cada operación × tipo × ubicación.
type coverageMatrix struct {
	Source     string   `yaml:"source"` // vacío = la fuente por defecto
	Operations []string `yaml:"operations"`
	Types      []string `yaml:"types"`
	Locations  []string `yaml:"locations"`
	Every      string   `yaml:"every"`
	// Views: medir las vistas de cada aviso (1 pedido más por aviso).
	Views bool `yaml:"views"`
}

// coverageEntry es una unidad suelta (mismos nombres que los flags de crawl).
type coverageEntry struct {
	Source    string `yaml:"source"` // vacío = la fuente por defecto
	Operation string `yaml:"operation"`
	Type      string `yaml:"type"`
	Location  string `yaml:"location"`
	URL       string `yaml:"url"`
	Every     string `yaml:"every"`
	Enabled   *bool  `yaml:"enabled"`
	Views     bool   `yaml:"views"`
	count     bool
	fromUnits bool // entrada explícita de `units` (puede redefinir una de matrix)
}

const (
	defaultCoverageEvery = "7d"
	defaultCountEvery    = "1d"
)

func loadCoverageFile(path string, cat ports.SourceCatalog) ([]domain.CoverageUnit, error) {
	f, err := os.Open(path) //nolint:gosec // G304: archivo de configuración del usuario
	if err != nil {
		return nil, err
	}
	defer f.Close()
	units, err := parseCoverageFile(f, cat)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return units, nil
}

func parseCoverageFile(r io.Reader, cat ports.SourceCatalog) ([]domain.CoverageUnit, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var cf coverageFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cf); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var entries []coverageEntry
	expand := func(block string, ms []coverageMatrix, count bool) error {
		for i, m := range ms {
			if len(m.Operations) == 0 || len(m.Types) == 0 || len(m.Locations) == 0 {
				return fmt.Errorf("%s[%d]: faltan operations, types o locations", block, i)
			}
			every := m.Every
			if count && every == "" {
				every = defaultCountEvery
			}
			if count && m.Views {
				return fmt.Errorf("%s[%d]: views no aplica a un conteo (no visita avisos)", block, i)
			}
			for _, op := range m.Operations {
				for _, typ := range m.Types {
					for _, loc := range m.Locations {
						entries = append(entries, coverageEntry{Source: m.Source, Operation: op, Type: typ, Location: loc, Every: every, Views: m.Views, count: count})
					}
				}
			}
		}
		return nil
	}
	if err := expand("matrix", cf.Matrix, false); err != nil {
		return nil, err
	}
	for _, u := range cf.Units {
		u.fromUnits = true
		entries = append(entries, u)
	}
	if err := expand("counts", cf.Counts, true); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("no hay unidades (matrix, units o counts)")
	}
	// Una entrada de `units` puede redefinir una unidad que generó `matrix`
	// (p. ej. toda CABA, pero Retiro con views: true). Cualquier otra
	// repetición es un error.
	type origin struct {
		idx       int
		fromUnits bool
	}
	seen := map[string]origin{}
	out := make([]domain.CoverageUnit, 0, len(entries))
	for _, e := range entries {
		u, err := e.toUnit(or(cf.Every, defaultCoverageEvery), cat)
		if err != nil {
			return nil, fmt.Errorf("%s %s %s: %w", e.Operation, e.Type, or(e.Location, e.URL), err)
		}
		if prev, dup := seen[u.Key]; dup {
			if !e.fromUnits || prev.fromUnits {
				return nil, fmt.Errorf("unidad repetida: %s", u.Key)
			}
			out[prev.idx] = u
			seen[u.Key] = origin{idx: prev.idx, fromUnits: true}
			continue
		}
		seen[u.Key] = origin{idx: len(out), fromUnits: e.fromUnits}
		out = append(out, u)
	}
	return out, nil
}

func (e coverageEntry) toUnit(defEvery string, cat ports.SourceCatalog) (domain.CoverageUnit, error) {
	if e.URL == "" && e.Location == "" {
		return domain.CoverageUnit{}, errors.New("falta location (o url)")
	}
	// Orden estable: es el que permite paginar y partir por precio sin huecos.
	q := queryFlags{
		source:    e.Source,
		operation: or(e.Operation, "venta"), propType: or(e.Type, "departamentos"),
		location: e.Location, url: e.URL, sort: string(domain.SortPriceAsc),
	}
	sq, err := q.build(cat)
	if err != nil {
		return domain.CoverageUnit{}, err
	}
	every, err := parseInterval(or(e.Every, defEvery))
	if err != nil {
		return domain.CoverageUnit{}, err
	}
	u := domain.CoverageUnit{
		Key: defaultResumeKey(cat, sq), Mode: domain.CoverageCrawl, Views: e.Views,
		Query: sq, Every: every, Enabled: e.Enabled == nil || *e.Enabled,
	}
	if e.count {
		u.Key, u.Mode = domain.CountKeyPrefix+u.Key, domain.CoverageCount
	}
	return u, u.Validate()
}
