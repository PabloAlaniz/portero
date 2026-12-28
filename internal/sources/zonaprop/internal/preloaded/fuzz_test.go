package preloaded

import (
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/fixture"
)

// FuzzParseListingPage: HTML arbitrario (o un estado corrupto) nunca hace
// entrar en pánico al parser; a lo sumo devuelve error.
func FuzzParseListingPage(f *testing.F) {
	if b, err := fixture.ReadFile("../../../../../testdata/zonaprop/listing_palermo_p1_2026-10-18.html.gz"); err == nil {
		f.Add(b)
	}
	f.Add([]byte(`<script>window.__PRELOADED_STATE__ = {"listStore":{"listPostings":[{}]}};</script>`))
	f.Add([]byte(`<script>window.__PRELOADED_STATE__ = {"listStore":{"listPostings":[{"postingId":"1","priceOperationTypes":[{"prices":[null]}]}]}};</script>`))
	f.Add([]byte(`window.__PRELOADED_STATE__ = `))
	p := New("https://www.portal.test")
	f.Fuzz(func(t *testing.T, body []byte) {
		_, _ = p.ParseListingPage(body, "https://www.portal.test/x.html")
	})
}
