package exporter

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
)

type buf struct {
	bytes.Buffer
	closed bool
}

func (b *buf) Close() error { b.closed = true; return nil }

func sample() []domain.Listing {
	area := 50.0
	return []domain.Listing{
		{
			ID: "1", Title: "Uno, con coma", Prices: []domain.Price{{Amount: 1000000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}},
			Features: domain.Features{TotalAreaM2: &area}, Geo: &domain.GeoPoint{Lat: -34.5, Lon: -58.4},
		},
		{ID: "2", Title: "Dos"},
	}
}

func TestJSONL(t *testing.T) {
	var b buf
	e, _ := New("jsonl", &b, "")
	if err := e.Write(context.Background(), sample()...); err != nil {
		t.Fatal(err)
	}
	_ = e.Close()
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 2 || !b.closed {
		t.Fatalf("%d líneas", len(lines))
	}
	var l domain.Listing
	if err := json.Unmarshal([]byte(lines[0]), &l); err != nil || l.ID != "1" {
		t.Error(err)
	}
}

func TestJSONArray(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		var b buf
		e, _ := New("json", &b, "")
		for _, l := range sample()[:n] {
			_ = e.Write(context.Background(), l)
		}
		_ = e.Close()
		var out []domain.Listing
		if err := json.Unmarshal(b.Bytes(), &out); err != nil || len(out) != n {
			t.Errorf("n=%d: %v %q", n, err, b.String())
		}
	}
}

func TestCSV(t *testing.T) {
	var b buf
	e, _ := New("csv", &b, domain.OperationRent)
	_ = e.Write(context.Background(), sample()...)
	_ = e.Close()
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil || len(rows) != 3 || len(rows[0]) != len(CSVHeader) {
		t.Fatalf("%v %d", err, len(rows))
	}
	col := func(name string) int {
		for i, h := range CSVHeader {
			if h == name {
				return i
			}
		}
		t.Fatalf("no existe %s", name)
		return -1
	}
	r := rows[1]
	if r[col("title")] != "Uno, con coma" || r[col("price")] != "1000000" || r[col("price_per_m2")] != "20000.00" || r[col("lat")] != "-34.5" {
		t.Errorf("fila=%v", r)
	}
}

func TestUnknownFormat(t *testing.T) {
	if _, err := New("xml", &buf{}, ""); err == nil {
		t.Error("debería fallar")
	}
}
