package parquetfile

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/adapters/fetcher/fixture"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
)

type buf struct{ bytes.Buffer }

func (*buf) Close() error { return nil }

func realListings(t *testing.T) []domain.Listing {
	t.Helper()
	body, err := fixture.ReadFile("../../../../testdata/zonaprop/listing_palermo_p1_2026-10-18.html.gz")
	if err != nil {
		t.Fatal(err)
	}
	src, err := zonaprop.New("https://www.portal.test")
	if err != nil {
		t.Fatal(err)
	}
	page, err := src.ParseListingPage(body, "https://www.portal.test/x.html")
	if err != nil {
		t.Fatal(err)
	}
	for i := range page.Listings {
		page.Listings[i].ScrapedAt = time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	}
	return page.Listings
}

// Ida y vuelta: lo que se lee del archivo coincide, columna por columna, con
// lo que sale en el CSV (mismo aplanado, con tipos).
func TestRoundTripMatchesCSV(t *testing.T) {
	ls := realListings(t)
	var b buf
	e := New(&b, domain.OperationRent)
	ctx := context.Background()
	// En dos tandas, como llegan las páginas.
	if err := e.Write(ctx, ls[:10]...); err != nil {
		t.Fatal(err)
	}
	if err := e.Write(ctx, ls[10:]...); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal("Close debería ser idempotente:", err)
	}
	if err := e.Write(ctx, ls[0]); err == nil {
		t.Error("Write después de Close debería fallar")
	}
	if !bytes.HasPrefix(b.Bytes(), []byte("PAR1")) {
		t.Fatal("no es un archivo Parquet")
	}
	rows, err := parquet.Read[Row](bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(ls) {
		t.Fatalf("filas=%d, want %d", len(rows), len(ls))
	}
	col := map[string]int{}
	for i, h := range exporter.CSVHeader {
		col[h] = i
	}
	fstr := func(v *float64, prec int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', prec, 64)
	}
	istr := func(v *int32) string {
		if v == nil {
			return ""
		}
		return strconv.Itoa(int(*v))
	}
	for i, r := range rows {
		want := exporter.Row(ls[i], domain.OperationRent)
		got := map[string]string{
			"id": r.ID, "url": r.URL, "title": r.Title, "operation": r.Operation, "currency": r.Currency,
			"price": fstr(r.Price, -1), "price_per_m2": fstr(r.PricePerM2, 2), "expenses": fstr(r.Expenses, -1),
			"total_area_m2": fstr(r.TotalAreaM2, -1), "rooms": istr(r.Rooms), "bathrooms": istr(r.Bathrooms),
			"neighborhood": r.Neighborhood, "lat": fstr(r.Lat, -1), "reserved": strconv.FormatBool(r.Reserved),
			"scraped_at": r.ScrapedAt.UTC().Format(time.RFC3339),
		}
		for k, v := range got {
			if want[col[k]] != v {
				t.Errorf("fila %d, %s: parquet=%q csv=%q", i, k, v, want[col[k]])
			}
		}
		if len(r.Photos) != len(ls[i].Photos) {
			t.Errorf("fila %d: fotos=%d, want %d", i, len(r.Photos), len(ls[i].Photos))
		}
	}
}

func TestEmptyFileIsValid(t *testing.T) {
	var b buf
	if err := New(&b, "").Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := parquet.Read[Row](bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil || len(rows) != 0 {
		t.Errorf("filas=%d err=%v", len(rows), err)
	}
}

func TestOptionalColumnsAreNull(t *testing.T) {
	r := ToRow(domain.Listing{Source: "zonaprop", ID: "1", URL: "u"}, domain.OperationSale)
	if r.Price != nil || r.Rooms != nil || r.Lat != nil || r.PricePerM2 != nil || r.ModifiedAt != nil {
		t.Errorf("fila=%+v", r)
	}
}
