package sitemapxml

import (
	"bytes"
	"compress/gzip"
	"errors"
	"regexp"
	"testing"
	"time"
)

// Mismo formato que publica la fuente (índice + urlset con lastmod), con
// datos inventados.
const index = `<?xml version="1.0" encoding="UTF-8"?>
<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>https://www.portal.test/sitemap_core_https.xml.gz</loc><lastmod>2026-11-06</lastmod></sitemap>
  <sitemap><loc>https://www.portal.test/sitemap_prop_https_1.xml.gz</loc><lastmod>2026-11-06</lastmod></sitemap>
  <sitemap><loc> https://www.portal.test/sitemap_prop_https_2.xml.gz </loc></sitemap>
</sitemapindex>`

const urlset = `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://www.portal.test/propiedades/clasificado/veclapin-depto-2-ambientes-60615045.html</loc><lastmod>2026-11-04</lastmod></url>
  <url><loc>https://www.portal.test/propiedades/emprendimiento/ememhoin-torre-43102711.html</loc><lastmod>2026-11-05T10:30:00-03:00</lastmod></url>
  <url><loc>https://www.portal.test/departamentos-venta.html</loc><lastmod>2026-11-06</lastmod></url>
  <url><loc>https://www.portal.test/propiedades/clasificado/sin-fecha-60615046.html</loc></url>
</urlset>`

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, _ = zw.Write([]byte(s))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestParseIndex(t *testing.T) {
	sm, err := testParser.ParseSitemap([]byte(index))
	if err != nil {
		t.Fatal(err)
	}
	if len(sm.Index) != 3 || sm.Index[2] != "https://www.portal.test/sitemap_prop_https_2.xml.gz" || len(sm.Entries) != 0 {
		t.Fatalf("%+v", sm)
	}
}

func TestParseURLSetGzip(t *testing.T) {
	sm, err := testParser.ParseSitemap(gz(t, urlset))
	if err != nil {
		t.Fatal(err)
	}
	if len(sm.Entries) != 3 {
		t.Fatalf("entradas: %+v", sm.Entries)
	}
	e := sm.Entries[0]
	if e.ID != "60615045" || !e.LastMod.Equal(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("%+v", e)
	}
	if sm.Entries[1].ID != "43102711" || sm.Entries[1].LastMod.IsZero() {
		t.Errorf("con hora: %+v", sm.Entries[1])
	}
	if !sm.Entries[2].LastMod.IsZero() {
		t.Errorf("sin lastmod: %+v", sm.Entries[2])
	}
}

func TestParseNotSitemap(t *testing.T) {
	for name, body := range map[string][]byte{
		"challenge": []byte("<!DOCTYPE html><html><head><title>Just a moment...</title></head></html>"),
		"vacío":     nil,
		"gzip roto": {0x1f, 0x8b, 0x00},
	} {
		if _, err := (Parser{}).ParseSitemap(body); !errors.Is(err, ErrNotSitemap) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// testParser reconoce como aviso las URLs que terminan en -<id>.html.
var testParser = Parser{Source: "zonaprop", ListingID: func(u string) string {
	if m := idRe.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}}

var idRe = regexp.MustCompile(`-(\d{5,})\.html$`)
