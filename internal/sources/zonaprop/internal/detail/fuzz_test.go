package detail

import (
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/fixture"
)

// FuzzParseDetail: la ficha (avisoInfo + JSON-LD) nunca entra en pánico.
func FuzzParseDetail(f *testing.F) {
	if b, err := fixture.ReadFile("../../../../../testdata/zonaprop/detail_48845214_2026-10-18.html.gz"); err == nil {
		f.Add(b)
	}
	f.Add([]byte(`<script>const avisoInfo = {idAviso: '1', mapLatOf: x};</script>`))
	f.Add([]byte(`<script type="application/ld+json">{"@type":"Offer","price":null}</script>`))
	p := New("https://www.portal.test")
	f.Fuzz(func(t *testing.T, body []byte) {
		_, _ = p.ParseDetail(body, "https://www.portal.test/propiedades/x-1.html")
	})
}

// FuzzDecoders: coordenadas base64 y "publicado hace N días".
func FuzzDecoders(f *testing.F) {
	for _, s := range []string{"LTM0LjU=", "", "!!", "hace 3 días", "hoy", "ayer", "hace más de 1 año", "hace 99999999999999999999 días"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = DecodeCoord(s)
		if d := ParseDaysAgo(s); d != nil && *d < 0 {
			t.Fatalf("ParseDaysAgo(%q) = %d, negativo", s, *d)
		}
	})
}
