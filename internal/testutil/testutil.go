// Package testutil ayuda a los tests a leer los fixtures de testdata/.
package testutil

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Root devuelve la raíz del módulo.
func Root() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// Path devuelve la ruta absoluta de un fixture.
func Path(name string) string { return filepath.Join(Root(), "testdata", name) }

// Fixture lee un fixture (descomprime .gz).
func Fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(Path(name))
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	if strings.HasSuffix(name, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		b, err = io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
	}
	return b
}

const (
	ListingP1    = "zonaprop/listing_palermo_p1_2026-10-18.html.gz"
	ListingRange = "zonaprop/listing_palermo_range_p2_2026-10-18.html.gz"
	Detail       = "zonaprop/detail_48845214_2026-10-18.html.gz"
	Challenge    = "challenge_cloudflare_2026-10-18.html"
)
