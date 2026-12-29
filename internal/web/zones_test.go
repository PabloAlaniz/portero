package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/web"
)

func withZones(d *web.Deps) { d.Freshness = d.Listings.(*pgstore.DB) }

func TestZonesPage(t *testing.T) {
	e := newEnv(t, withZones)
	db := e.db
	ctx := context.Background()
	if _, err := db.SaveSitemap(ctx, []domain.SitemapEntry{
		{Source: "zonaprop", ID: "60000001", URL: "https://www.portal.test/propiedades/x-60000001.html", LastMod: time.Now().UTC().Truncate(24 * time.Hour)},
	}, domain.SitemapResult{Source: "zonaprop", At: time.Now(), Files: 2}); err != nil {
		t.Fatal(err)
	}
	code, body, _ := e.client().do("GET", "/zonas", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("/zonas: %d", code)
	}
	for _, want := range []string{
		"Retiro", // avisos sembrados por newEnv
		"portero search --location palermo</code>",
		"Aportar esta búsqueda",
		"portero app",
		`href="/zonas" aria-current="page"`,
		"Avisos publicados por día",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q", want)
		}
	}
}

func TestZonesPageDisabled(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if code, _, _ := c.do("GET", "/zonas", nil, nil); code != http.StatusNotFound {
		t.Errorf("/zonas sin Freshness: %d", code)
	}
	if _, body, _ := c.do("GET", "/estadisticas", nil, nil); strings.Contains(body, `href="/zonas"`) {
		t.Error("el menú no debería mostrar Zonas")
	}
}
