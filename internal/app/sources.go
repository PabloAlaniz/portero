package app

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/argenprop"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre"
	"github.com/pabloalaniz/portero/internal/sources/mirandabosch"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
)

// DefaultSource es la fuente que usan los comandos cuando no se elige otra.
const DefaultSource = zonaprop.ID

// SourceFactory construye una fuente contra una URL base (vacío = la suya).
type SourceFactory func(baseURL string) (ports.Source, error)

var (
	srcMu      sync.RWMutex
	srcFactory = map[domain.SourceID]SourceFactory{}
)

// RegisterSource agrega una fuente. Para sumar una alcanza con escribir el
// paquete internal/sources/<id> (que implemente ports.Source y pase
// sourcetest.Run) y registrarlo acá: el dominio, los ports y los casos de uso
// no cambian. Ver docs/fuentes.md.
func RegisterSource(id domain.SourceID, f SourceFactory) {
	if !id.Valid() {
		panic(fmt.Sprintf("fuente con id inválido %q", id))
	}
	srcMu.Lock()
	defer srcMu.Unlock()
	if _, dup := srcFactory[id]; dup {
		panic(fmt.Sprintf("fuente %q registrada dos veces", id))
	}
	srcFactory[id] = f
}

func init() {
	RegisterSource(zonaprop.ID, func(base string) (ports.Source, error) { return zonaprop.New(base) })
	RegisterSource(mercadolibre.ID, func(base string) (ports.Source, error) { return mercadolibre.New(base) })
	RegisterSource(mirandabosch.ID, func(base string) (ports.Source, error) { return mirandabosch.New(base) })
	RegisterSource(argenprop.ID, func(base string) (ports.Source, error) { return argenprop.New(base) })
}

// SourceIDs devuelve los ids registrados, ordenados.
func SourceIDs() []domain.SourceID {
	srcMu.RLock()
	defer srcMu.RUnlock()
	ids := make([]domain.SourceID, 0, len(srcFactory))
	for id := range srcFactory {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Catalog implementa ports.SourceCatalog sobre las fuentes registradas.
type Catalog struct {
	byID  map[domain.SourceID]ports.Source
	order []ports.Source
	def   ports.Source
}

var _ ports.SourceCatalog = (*Catalog)(nil)

// ErrUnknownSource indica un id de fuente que no está registrado.
var ErrUnknownSource = errors.New("fuente desconocida")

// NewCatalog arma todas las fuentes registradas con la config: la URL base de
// cada una (PORTERO_SOURCE_<ID>_BASE_URL) y --base-url para la elegida.
func NewCatalog(cfg config.Config) (*Catalog, error) {
	def := cfg.Source
	if def == "" {
		def = DefaultSource
	}
	c := &Catalog{byID: map[domain.SourceID]ports.Source{}}
	hosts := map[string]domain.SourceID{}
	srcMu.RLock()
	defer srcMu.RUnlock()
	for _, id := range sortedIDs(srcFactory) {
		base := cfg.SourceBaseURLs[id]
		if id == def && cfg.BaseURL != "" {
			base = cfg.BaseURL
		}
		s, err := srcFactory[id](base)
		if err != nil {
			return nil, fmt.Errorf("fuente %s: %w", id, err)
		}
		info := s.Info()
		if info.ID != id {
			return nil, fmt.Errorf("fuente registrada como %q dice ser %q", id, info.ID)
		}
		if h := hostOf(info.BaseURL); h != "" {
			if other, dup := hosts[h]; dup {
				return nil, fmt.Errorf("las fuentes %s y %s usan el mismo sitio (%s)", other, id, h)
			}
			hosts[h] = id
		}
		c.byID[id] = s
		c.order = append(c.order, s)
	}
	d, ok := c.byID[def]
	if !ok {
		return nil, c.unknown(def)
	}
	c.def = d
	return c, nil
}

// Get implementa ports.SourceCatalog.
func (c *Catalog) Get(id domain.SourceID) (ports.Source, error) {
	if id == "" {
		return c.def, nil
	}
	if s, ok := c.byID[id]; ok {
		return s, nil
	}
	return nil, c.unknown(id)
}

// Default implementa ports.SourceCatalog.
func (c *Catalog) Default() ports.Source { return c.def }

// ByURL implementa ports.SourceCatalog. Una ruta relativa ("/…") es de la
// fuente por defecto.
func (c *Catalog) ByURL(rawURL string) (ports.Source, bool) {
	if strings.HasPrefix(strings.TrimSpace(rawURL), "/") {
		return c.def, true
	}
	for _, s := range c.order {
		if s.Owns(rawURL) {
			return s, true
		}
	}
	return nil, false
}

// All implementa ports.SourceCatalog.
func (c *Catalog) All() []ports.Source { return c.order }

func (c *Catalog) unknown(id domain.SourceID) error {
	ids := make([]string, len(c.order))
	for i, s := range c.order {
		ids[i] = string(s.Info().ID)
	}
	if len(ids) == 0 {
		for _, k := range sortedIDs(srcFactory) {
			ids = append(ids, string(k))
		}
	}
	return fmt.Errorf("%w: %q (opciones: %s)", ErrUnknownSource, id, strings.Join(ids, ", "))
}

func sortedIDs(m map[domain.SourceID]SourceFactory) []domain.SourceID {
	ids := make([]domain.SourceID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
