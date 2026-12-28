package domain

import (
	"strings"
	"testing"
)

// FuzzSlugify: el slug es idempotente y solo contiene [a-z0-9-], sin guiones
// al borde ni dobles.
func FuzzSlugify(f *testing.F) {
	for _, s := range []string{"Villa Urquiza", " Núñez ", "Capital Federal", "--a--b--", "ÁÉÍÓÚ ñ", "", "日本"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Slugify(s)
		if again := Slugify(got); again != got {
			t.Fatalf("no idempotente: %q -> %q -> %q", s, got, again)
		}
		if strings.HasPrefix(got, "-") || strings.HasSuffix(got, "-") || strings.Contains(got, "--") {
			t.Fatalf("Slugify(%q) = %q: guiones mal puestos", s, got)
		}
		for _, r := range got {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				t.Fatalf("Slugify(%q) = %q: caracter %q", s, got, r)
			}
		}
	})
}

// FuzzParseRoomsRange: todo lo que se acepta es un rango válido.
func FuzzParseRoomsRange(f *testing.F) {
	for _, s := range []string{"2", "2-3", "3+", "0", "21", "3-2", "+", "-", "1-1", " 4+ "} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := ParseRoomsRange(s)
		if err == nil && !r.Valid() {
			t.Fatalf("ParseRoomsRange(%q) = %+v inválido sin error", s, r)
		}
	})
}

// FuzzPriceSplit: las dos mitades cubren el rango original sin huecos ni
// solapamiento, y cada una es más chica (el crawl recursivo termina).
func FuzzPriceSplit(f *testing.F) {
	f.Add(int64(1), int64(999_999_999))
	f.Add(int64(0), int64(1))
	f.Add(int64(100_000), int64(100_001))
	f.Add(int64(5), int64(5))
	f.Fuzz(func(t *testing.T, minV, maxV int64) {
		r := PriceRange{Min: minV, Max: maxV, Currency: CurrencyUSD}
		lo, hi, ok := r.Split()
		if !ok {
			return
		}
		if lo.Min != r.Min || hi.Max != r.Max || lo.Max+1 != hi.Min {
			t.Fatalf("Split(%d-%d) = %d-%d / %d-%d: no es una partición", minV, maxV, lo.Min, lo.Max, hi.Min, hi.Max)
		}
		if lo.Max < lo.Min || hi.Max < hi.Min {
			t.Fatalf("Split(%d-%d): mitad vacía %+v %+v", minV, maxV, lo, hi)
		}
	})
}
