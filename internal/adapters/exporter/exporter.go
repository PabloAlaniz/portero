// Package exporter implementa ports.ListingExporter en JSONL, JSON y CSV.
package exporter

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Formatos soportados.
const (
	FormatJSONL = "jsonl"
	FormatJSON  = "json"
	FormatCSV   = "csv"
)

// Formats lista los formatos válidos.
var Formats = []string{FormatJSONL, FormatJSON, FormatCSV}

// New crea un exportador para el formato pedido sobre w. Close cierra w.
// op indica qué operación usar para las columnas de precio del CSV.
func New(format string, w io.WriteCloser, op domain.Operation) (ports.ListingExporter, error) {
	switch strings.ToLower(format) {
	case "", FormatJSONL, "ndjson":
		return &JSONL{w: w, enc: json.NewEncoder(w)}, nil
	case FormatJSON:
		return &JSONArray{w: w}, nil
	case FormatCSV:
		return NewCSV(w, op), nil
	}
	return nil, fmt.Errorf("formato %q no soportado (opciones: %s)", format, strings.Join(Formats, ", "))
}

// JSONL escribe un aviso por línea; ideal para streaming y crawls largos.
type JSONL struct {
	mu  sync.Mutex
	w   io.WriteCloser
	enc *json.Encoder
}

// Write implementa ports.ListingExporter.
func (e *JSONL) Write(ctx context.Context, ls ...domain.Listing) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range ls {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.enc.Encode(l); err != nil {
			return err
		}
	}
	return nil
}

// Close implementa ports.ListingExporter.
func (e *JSONL) Close() error { return e.w.Close() }

// JSONArray escribe un array JSON válido, en streaming.
type JSONArray struct {
	mu     sync.Mutex
	w      io.WriteCloser
	n      int
	closed bool
}

// Write implementa ports.ListingExporter.
func (e *JSONArray) Write(ctx context.Context, ls ...domain.Listing) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range ls {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := json.MarshalIndent(l, "  ", "  ")
		if err != nil {
			return err
		}
		sep := ",\n  "
		if e.n == 0 {
			sep = "[\n  "
		}
		if _, err := io.WriteString(e.w, sep); err != nil {
			return err
		}
		if _, err := e.w.Write(b); err != nil {
			return err
		}
		e.n++
	}
	return nil
}

// Close implementa ports.ListingExporter.
func (e *JSONArray) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	end := "\n]\n"
	if e.n == 0 {
		end = "[]\n"
	}
	if _, err := io.WriteString(e.w, end); err != nil {
		_ = e.w.Close()
		return err
	}
	return e.w.Close()
}

// CSVHeader son las columnas del CSV (planas, pensadas para planillas).
var CSVHeader = []string{
	"source", "id", "url", "title", "property_type", "posting_type", "operation", "price", "currency",
	"expenses", "expenses_currency", "price_per_m2", "total_area_m2", "covered_area_m2",
	"rooms", "bedrooms", "bathrooms", "toilets", "garages", "age_years",
	"address", "zone", "neighborhood", "city", "province", "lat", "lon",
	"publisher_id", "publisher_name", "status", "reserved", "modified_at", "published_at",
	"days_online", "views", "photos", "amenities", "parser", "scraped_at", "search_url",
}

// CSV escribe una fila por aviso.
type CSV struct {
	mu     sync.Mutex
	w      io.WriteCloser
	cw     *csv.Writer
	op     domain.Operation
	header bool
}

// NewCSV crea el exportador CSV.
func NewCSV(w io.WriteCloser, op domain.Operation) *CSV {
	return &CSV{w: w, cw: csv.NewWriter(w), op: op}
}

// SkipHeader evita escribir la cabecera (append sobre un CSV existente).
func (e *CSV) SkipHeader() { e.header = true }

// Write implementa ports.ListingExporter.
func (e *CSV) Write(ctx context.Context, ls ...domain.Listing) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.header {
		if err := e.cw.Write(CSVHeader); err != nil {
			return err
		}
		e.header = true
	}
	for _, l := range ls {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.cw.Write(Row(l, e.op)); err != nil {
			return err
		}
	}
	e.cw.Flush()
	return e.cw.Error()
}

// Close implementa ports.ListingExporter.
func (e *CSV) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.header {
		_ = e.cw.Write(CSVHeader)
	}
	e.cw.Flush()
	if err := e.cw.Error(); err != nil {
		_ = e.w.Close()
		return err
	}
	return e.w.Close()
}

// Row aplana un aviso en una fila de CSV.
func Row(l domain.Listing, op domain.Operation) []string {
	var price, cur, opS, ppm string
	if p, ok := l.MainPrice(op); ok {
		price, cur, opS = num(p.Amount), string(p.Currency), string(p.Operation)
		if v, _, ok := l.PricePerM2(p.Operation); ok {
			ppm = strconv.FormatFloat(v, 'f', 2, 64)
		}
	}
	var exp, expCur string
	if l.Expenses != nil {
		exp, expCur = num(l.Expenses.Amount), string(l.Expenses.Currency)
	}
	var lat, lon string
	if l.Geo != nil {
		lat = strconv.FormatFloat(l.Geo.Lat, 'f', -1, 64)
		lon = strconv.FormatFloat(l.Geo.Lon, 'f', -1, 64)
	}
	f := l.Features
	return []string{
		string(l.Source), l.ID, l.URL, l.Title, l.PropertyType, l.PostingType, opS, price, cur,
		exp, expCur, ppm, fptr(f.TotalAreaM2), fptr(f.CoveredAreaM2),
		iptr(f.Rooms), iptr(f.Bedrooms), iptr(f.Bathrooms), iptr(f.Toilets), iptr(f.Garages), iptr(f.AgeYears),
		l.Location.Address, l.Location.Zone, l.Location.Neighborhood, l.Location.City, l.Location.Province, lat, lon,
		l.Publisher.ID, l.Publisher.Name, l.Status, strconv.FormatBool(l.Reserved), tptr(l.ModifiedAt), tptr(l.PublishedAt),
		iptr(l.DaysOnline), iptr(l.Views), strings.Join(l.Photos, " "), strings.Join(l.Amenities, "; "),
		l.Parser, tval(l.ScrapedAt), l.SearchURL,
	}
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func fptr(v *float64) string {
	if v == nil {
		return ""
	}
	return num(*v)
}

func iptr(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func tptr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

func tval(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// Memory guarda los avisos en memoria (útil para tests y como librería).
type Memory struct {
	mu       sync.Mutex
	Listings []domain.Listing
	Closed   bool
}

// Write implementa ports.ListingExporter.
func (m *Memory) Write(_ context.Context, ls ...domain.Listing) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Listings = append(m.Listings, ls...)
	return nil
}

// Close implementa ports.ListingExporter.
func (m *Memory) Close() error { m.Closed = true; return nil }

// NopCloser envuelve un io.Writer (p. ej. os.Stdout) para no cerrarlo.
func NopCloser(w io.Writer) io.WriteCloser { return nopCloser{w} }

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
