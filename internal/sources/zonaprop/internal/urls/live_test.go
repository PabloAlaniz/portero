package urls_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher/impersonate"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/preloaded"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

// TestGrammarLive vuelve a verificar la gramática contra el sitio real. Hace
// un request por caso con 10 s de espera entre requests. Se activa con
// PORTERO_LIVE_TEST=1; PORTERO_LIVE_FILTER=<texto> corre solo los casos que
// lo contienen. Comprueba que no haya redirección y que haya avisos.
func TestGrammarLive(t *testing.T) {
	if os.Getenv("PORTERO_LIVE_TEST") == "" {
		t.Skip("definí PORTERO_LIVE_TEST=1 para verificar contra el sitio real (hace requests reales)")
	}
	f, err := impersonate.New(impersonate.Options{Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	b := urls.New(zonaprop.DefaultBaseURL)
	filter := os.Getenv("PORTERO_LIVE_FILTER")
	first := true
	cases := grammarCases
	for _, fc := range filterCases {
		cases = append(cases, grammarCase{slug: fc.slug, q: fc.q})
	}
	for _, c := range cases {
		if filter != "" && !strings.Contains(c.slug, filter) {
			continue
		}
		if !first {
			time.Sleep(10 * time.Second) // ritmo bajo para no gatillar bloqueos
		}
		first = false
		page := c.page
		if page == 0 {
			page = 1
		}
		u, _ := b.SearchURL(c.q, page)
		r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: u})
		if err != nil {
			t.Errorf("%s: %v", c.slug, err)
			continue
		}
		if r.FinalURL != u {
			t.Errorf("%s: redirigió a %s", c.slug, r.FinalURL)
			continue
		}
		res, err := preloaded.New(zonaprop.DefaultBaseURL).ParseListingPage(r.Body, u)
		if err != nil || len(res.Listings) == 0 {
			t.Errorf("%s: sin avisos (%v)", c.slug, err)
			continue
		}
		t.Logf("%s: total=%d (fixture: %d)", c.slug, res.Paging.Total, c.total)
	}
}
