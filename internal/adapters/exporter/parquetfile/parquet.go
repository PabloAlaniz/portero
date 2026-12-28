// Package parquetfile implementa ports.ListingExporter en Apache Parquet
// (columnar, comprimido con zstd), para leer con DuckDB, pandas, polars o
// Spark sin pasar por CSV:
//
//	duckdb -c "select neighborhood, median(price_per_m2) from 'avisos.parquet' group by 1"
//
// Las columnas son las mismas que las del CSV, con tipos: números como
// DOUBLE/INT, fechas como TIMESTAMP y fotos/amenities como listas.
package parquetfile

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/zstd"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Row es una fila del archivo. Los punteros son columnas opcionales (NULL
// cuando el aviso no informa el dato).
type Row struct {
	Source           string     `parquet:"source"`
	ID               string     `parquet:"id"`
	URL              string     `parquet:"url"`
	Title            string     `parquet:"title,optional"`
	PropertyType     string     `parquet:"property_type,optional"`
	PostingType      string     `parquet:"posting_type,optional"`
	Operation        string     `parquet:"operation,optional"`
	Price            *float64   `parquet:"price,optional"`
	Currency         string     `parquet:"currency,optional"`
	Expenses         *float64   `parquet:"expenses,optional"`
	ExpensesCurrency string     `parquet:"expenses_currency,optional"`
	PricePerM2       *float64   `parquet:"price_per_m2,optional"`
	TotalAreaM2      *float64   `parquet:"total_area_m2,optional"`
	CoveredAreaM2    *float64   `parquet:"covered_area_m2,optional"`
	Rooms            *int32     `parquet:"rooms,optional"`
	Bedrooms         *int32     `parquet:"bedrooms,optional"`
	Bathrooms        *int32     `parquet:"bathrooms,optional"`
	Toilets          *int32     `parquet:"toilets,optional"`
	Garages          *int32     `parquet:"garages,optional"`
	AgeYears         *int32     `parquet:"age_years,optional"`
	Address          string     `parquet:"address,optional"`
	Zone             string     `parquet:"zone,optional"`
	Neighborhood     string     `parquet:"neighborhood,optional"`
	City             string     `parquet:"city,optional"`
	Province         string     `parquet:"province,optional"`
	Lat              *float64   `parquet:"lat,optional"`
	Lon              *float64   `parquet:"lon,optional"`
	PublisherID      string     `parquet:"publisher_id,optional"`
	PublisherName    string     `parquet:"publisher_name,optional"`
	Status           string     `parquet:"status,optional"`
	Reserved         bool       `parquet:"reserved"`
	ModifiedAt       *time.Time `parquet:"modified_at,optional,timestamp(millisecond)"`
	PublishedAt      *time.Time `parquet:"published_at,optional,timestamp(millisecond)"`
	DaysOnline       *int32     `parquet:"days_online,optional"`
	Views            *int32     `parquet:"views,optional"`
	Photos           []string   `parquet:"photos,list"`
	Amenities        []string   `parquet:"amenities,list"`
	Parser           string     `parquet:"parser,optional"`
	ScrapedAt        time.Time  `parquet:"scraped_at,timestamp(millisecond)"`
	SearchURL        string     `parquet:"search_url,optional"`
}

// ToRow aplana un aviso. op elige el precio principal (como en el CSV).
func ToRow(l domain.Listing, op domain.Operation) Row {
	f := l.Features
	r := Row{
		Source: string(l.Source), ID: l.ID, URL: l.URL, Title: l.Title, PropertyType: l.PropertyType, PostingType: l.PostingType,
		TotalAreaM2: f.TotalAreaM2, CoveredAreaM2: f.CoveredAreaM2,
		Rooms: i32(f.Rooms), Bedrooms: i32(f.Bedrooms), Bathrooms: i32(f.Bathrooms), Toilets: i32(f.Toilets),
		Garages: i32(f.Garages), AgeYears: i32(f.AgeYears),
		Address: l.Location.Address, Zone: l.Location.Zone, Neighborhood: l.Location.Neighborhood,
		City: l.Location.City, Province: l.Location.Province,
		PublisherID: l.Publisher.ID, PublisherName: l.Publisher.Name, Status: l.Status, Reserved: l.Reserved,
		ModifiedAt: l.ModifiedAt, PublishedAt: l.PublishedAt, DaysOnline: i32(l.DaysOnline), Views: i32(l.Views),
		Photos: l.Photos, Amenities: l.Amenities, Parser: l.Parser, ScrapedAt: l.ScrapedAt, SearchURL: l.SearchURL,
	}
	if p, ok := l.MainPrice(op); ok {
		r.Price, r.Currency, r.Operation = &p.Amount, string(p.Currency), string(p.Operation)
		if v, _, ok := l.PricePerM2(p.Operation); ok {
			r.PricePerM2 = &v
		}
	}
	if l.Expenses != nil {
		r.Expenses, r.ExpensesCurrency = &l.Expenses.Amount, string(l.Expenses.Currency)
	}
	if l.Geo != nil {
		r.Lat, r.Lon = &l.Geo.Lat, &l.Geo.Lon
	}
	return r
}

func i32(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v) //nolint:gosec // G115: ambientes, baños, vistas… entran de sobra en int32
	return &n
}

// Exporter escribe los avisos en un archivo Parquet. El archivo queda
// completo recién en Close (el footer lleva el esquema y los índices).
type Exporter struct {
	mu     sync.Mutex
	w      io.WriteCloser
	pw     *parquet.GenericWriter[Row]
	op     domain.Operation
	closed bool
}

var _ ports.ListingExporter = (*Exporter)(nil)

// New crea el exportador sobre w.
func New(w io.WriteCloser, op domain.Operation) *Exporter {
	pw := parquet.NewGenericWriter[Row](w,
		parquet.Compression(&zstd.Codec{}),
		parquet.CreatedBy("portero", "", ""),
	)
	return &Exporter{w: w, pw: pw, op: op}
}

// Write implementa ports.ListingExporter.
func (e *Exporter) Write(ctx context.Context, ls ...domain.Listing) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("parquet: exportador cerrado")
	}
	rows := make([]Row, 0, len(ls))
	for _, l := range ls {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows = append(rows, ToRow(l, e.op))
	}
	_, err := e.pw.Write(rows)
	return err
}

// Close escribe el footer y cierra el archivo.
func (e *Exporter) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	if err := e.pw.Close(); err != nil {
		_ = e.w.Close()
		return err
	}
	return e.w.Close()
}
