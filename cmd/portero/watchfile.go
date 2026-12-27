package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// watchFile es searches.yaml. Ver examples/searches.yaml.
type watchFile struct {
	DB       string        `yaml:"db"`
	Interval string        `yaml:"interval"`
	Notify   []notifyEntry `yaml:"notify"`
	Defaults watchDefaults `yaml:"defaults"`
	Searches []searchEntry `yaml:"searches"`
}

type notifyEntry struct {
	Type    string            `yaml:"type"`
	Options map[string]string `yaml:",inline"`
}

type watchDefaults struct {
	Pages   int         `yaml:"pages"`
	Details int         `yaml:"details"`
	Sort    string      `yaml:"sort"`
	Alert   *alertEntry `yaml:"alert"`
}

// alertEntry usa punteros para distinguir "no dicho" (hereda) de false.
type alertEntry struct {
	New          *bool    `yaml:"new"`
	Delisted     *bool    `yaml:"delisted"`
	PriceDrops   *bool    `yaml:"price_drops"`
	PriceRises   *bool    `yaml:"price_rises"`
	Expenses     *bool    `yaml:"expenses"`
	MinChangePct *float64 `yaml:"min_change_pct"`
}

func (a *alertEntry) apply(r domain.AlertRules) domain.AlertRules {
	if a == nil {
		return r
	}
	set := func(dst, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&r.New, a.New)
	set(&r.Delisted, a.Delisted)
	set(&r.PriceDrops, a.PriceDrops)
	set(&r.PriceRises, a.PriceRises)
	set(&r.Expenses, a.Expenses)
	if a.MinChangePct != nil {
		r.MinChangePct = *a.MinChangePct
	}
	return r
}

// searchEntry usa los mismos nombres que los flags de `portero search`.
type searchEntry struct {
	Name        string      `yaml:"name"`
	Source      string      `yaml:"source"` // vacío = la fuente por defecto
	URL         string      `yaml:"url"`
	Operation   string      `yaml:"operation"`
	Type        string      `yaml:"type"`
	Location    string      `yaml:"location"`
	PriceMin    int64       `yaml:"price_min"`
	PriceMax    int64       `yaml:"price_max"`
	Currency    string      `yaml:"currency"`
	Ambientes   string      `yaml:"ambientes"`
	Dormitorios string      `yaml:"dormitorios"`
	Banos       int         `yaml:"banos"`
	Cocheras    int         `yaml:"cocheras"`
	Superficie  string      `yaml:"superficie"`
	Cubierta    bool        `yaml:"cubierta"`
	Publicado   int         `yaml:"publicado_dias"`
	Antiguedad  string      `yaml:"antiguedad"`
	AptoCredito bool        `yaml:"apto_credito"`
	Sort        string      `yaml:"sort"`
	Pages       int         `yaml:"pages"`
	Details     int         `yaml:"details"`
	Alert       *alertEntry `yaml:"alert"`
}

// watchConfig es searches.yaml ya validado.
type watchConfig struct {
	DB       string
	Interval time.Duration
	Notify   []notifyEntry // opciones con ${VARIABLES} expandidas
	Searches []usecase.WatchSearch
}

// loadWatchFile lee y valida searches.yaml.
func loadWatchFile(path string, cat ports.SourceCatalog) (watchConfig, error) {
	f, err := os.Open(path) //nolint:gosec // G304: archivo de configuración del usuario
	if err != nil {
		return watchConfig{}, err
	}
	defer f.Close()
	cfg, err := parseWatchFile(f, cat)
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func parseWatchFile(r io.Reader, cat ports.SourceCatalog) (watchConfig, error) {
	var wf watchFile
	b, err := io.ReadAll(r)
	if err != nil {
		return watchConfig{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true) // un typo en una clave es un error, no un filtro ignorado
	if err := dec.Decode(&wf); err != nil {
		return watchConfig{}, err
	}
	var cfg watchConfig
	if cfg.DB, err = expandEnv(wf.DB); err != nil {
		return cfg, fmt.Errorf("db: %w", err)
	}
	if cfg.DB == "" {
		return cfg, errors.New("falta db (archivo SQLite donde se guarda el historial)")
	}
	cfg.Interval = 6 * time.Hour
	if wf.Interval != "" {
		if cfg.Interval, err = parseInterval(wf.Interval); err != nil {
			return cfg, err
		}
	}
	for i, n := range wf.Notify {
		if n.Type == "" {
			return cfg, fmt.Errorf("notify[%d]: falta type", i)
		}
		opts := make(map[string]string, len(n.Options))
		for k, v := range n.Options {
			if opts[k], err = expandEnv(v); err != nil {
				return cfg, fmt.Errorf("notify[%d] (%s) %s: %w", i, n.Type, k, err)
			}
		}
		cfg.Notify = append(cfg.Notify, notifyEntry{Type: n.Type, Options: opts})
	}
	if len(wf.Searches) == 0 {
		return cfg, errors.New("no hay búsquedas (searches)")
	}
	names := map[string]bool{}
	for i, s := range wf.Searches {
		ws, err := s.toWatch(wf.Defaults, cat)
		if err != nil {
			return cfg, fmt.Errorf("searches[%d] %s: %w", i, s.Name, err)
		}
		if names[ws.Name] {
			return cfg, fmt.Errorf("searches[%d]: nombre %q repetido", i, ws.Name)
		}
		names[ws.Name] = true
		cfg.Searches = append(cfg.Searches, ws)
	}
	return cfg, nil
}

func (s searchEntry) toWatch(d watchDefaults, cat ports.SourceCatalog) (usecase.WatchSearch, error) {
	if strings.TrimSpace(s.Name) == "" {
		return usecase.WatchSearch{}, errors.New("falta name")
	}
	q := queryFlags{
		source:    s.Source,
		operation: or(s.Operation, "alquiler"), propType: or(s.Type, "departamentos"), location: s.Location, url: s.URL,
		currency: s.Currency, rooms: s.Ambientes, priceMin: s.PriceMin, priceMax: s.PriceMax,
		// Por defecto, los más nuevos primero: con pocas páginas, "nuevo" es
		// un aviso recién publicado y no uno que entró a la ventana por precio.
		sort:     or(s.Sort, d.Sort, string(domain.SortNewest)),
		bedrooms: s.Dormitorios, area: s.Superficie, age: s.Antiguedad,
		bathrooms: s.Banos, garages: s.Cocheras, publishedDays: s.Publicado,
		covered: s.Cubierta, mortgage: s.AptoCredito,
	}
	sq, err := q.build(cat)
	if err != nil {
		return usecase.WatchSearch{}, err
	}
	pages := firstPositive(s.Pages, d.Pages, 1)
	if src, err := cat.Get(sq.Source); err == nil {
		if limit := src.Policy().MaxPagesPerSearch; limit > 0 && pages > limit {
			return usecase.WatchSearch{}, fmt.Errorf("pages %d: %s permite hasta %d por búsqueda (robots.txt)", pages, src.Info().Name, limit)
		}
	}
	return usecase.WatchSearch{
		Name: s.Name, Key: defaultResumeKey(cat, sq), Query: sq, Pages: pages,
		Details: firstPositive(s.Details, d.Details, 0),
		Rules:   s.Alert.apply(d.Alert.apply(domain.DefaultAlertRules())),
	}, nil
}

// parseInterval acepta duraciones de Go y días ("1d").
func parseInterval(s string) (time.Duration, error) {
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days int
		if _, err := fmt.Sscanf(n, "%d", &days); err == nil && days > 0 {
			return time.Duration(days) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("interval %q: usá 30m, 6h o 1d", s)
	}
	return d, nil
}

// expandEnv reemplaza ${VAR} y $VAR; una variable sin definir es un error
// (un token vacío fallaría recién al mandar la primera alerta).
func expandEnv(s string) (string, error) {
	var missing []string
	out := os.Expand(s, func(k string) string {
		v, ok := os.LookupEnv(k)
		if !ok || v == "" {
			missing = append(missing, k)
		}
		return v
	})
	if len(missing) > 0 {
		slices.Sort(missing)
		return "", fmt.Errorf("variable de entorno sin definir: %s", strings.Join(slices.Compact(missing), ", "))
	}
	return out, nil
}

func or(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}
