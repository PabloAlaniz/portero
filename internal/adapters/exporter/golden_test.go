package exporter

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/fixture"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
)

var update = flag.Bool("update", false, "regenera los archivos golden de testdata/")

// realListings parsea el listado real de testdata/ y fija los campos que
// dependen del momento de la corrida.
func realListings(t *testing.T) []domain.Listing {
	t.Helper()
	body, err := fixture.ReadFile("../../../testdata/zonaprop/listing_palermo_p1_2026-10-18.html.gz")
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
	at := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	for i := range page.Listings {
		page.Listings[i].ScrapedAt = at
	}
	return page.Listings
}

// TestGolden congela la salida de cada formato. Si un cambio es intencional:
//
//	go test ./internal/adapters/exporter/ -run TestGolden -update
func TestGolden(t *testing.T) {
	listings := realListings(t)
	for _, format := range []string{"jsonl", "json", "csv"} {
		t.Run(format, func(t *testing.T) {
			var b buf
			e, err := New(format, &b, domain.OperationRent)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Write(context.Background(), listings...); err != nil {
				t.Fatal(err)
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "palermo."+format+".golden")
			if *update {
				if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (generalo con -update)", err)
			}
			if !bytes.Equal(b.Bytes(), want) {
				t.Errorf("la salida %s cambió respecto de %s; si es intencional, correr con -update", format, path)
			}
		})
	}
}
