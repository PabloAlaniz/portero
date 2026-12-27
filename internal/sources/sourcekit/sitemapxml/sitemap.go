// Package sitemapxml lee sitemaps XML (índices y listas de URLs), comprimidos
// con gzip o no. Es genérico: cada fuente dice qué URLs son avisos.
package sitemapxml

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// maxUncompressed acota un sitemap descomprimido (el protocolo permite 50 MB).
const maxUncompressed = 64 << 20

// Parser lee sitemaps. ListingID devuelve el id del aviso de una URL, o ""
// si la URL no es un aviso (esas entradas se descartan).
type Parser struct {
	Source    domain.SourceID
	ListingID func(rawURL string) string
}

// ErrNotSitemap indica que el cuerpo no es un sitemap (p. ej. un challenge).
var ErrNotSitemap = errors.New("no es un sitemap XML")

// ParseSitemap lee un índice o una lista de URLs.
func (p Parser) ParseSitemap(body []byte) (domain.Sitemap, error) {
	var out domain.Sitemap
	r, err := reader(body)
	if err != nil {
		return out, err
	}
	dec := xml.NewDecoder(io.LimitReader(r, maxUncompressed))
	var root string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("%w: %w", ErrNotSitemap, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "sitemapindex", "urlset":
			root = se.Name.Local
		case "sitemap":
			var e struct {
				Loc string `xml:"loc"`
			}
			if err := dec.DecodeElement(&e, &se); err != nil {
				return out, err
			}
			if loc := strings.TrimSpace(e.Loc); loc != "" {
				out.Index = append(out.Index, loc)
			}
		case "url":
			var e struct {
				Loc     string `xml:"loc"`
				LastMod string `xml:"lastmod"`
			}
			if err := dec.DecodeElement(&e, &se); err != nil {
				return out, err
			}
			loc := strings.TrimSpace(e.Loc)
			id := p.ListingID(loc)
			if id == "" {
				continue // páginas que no son avisos
			}
			out.Entries = append(out.Entries, domain.SitemapEntry{Source: p.Source, ID: id, URL: loc, LastMod: parseLastMod(e.LastMod)})
		}
	}
	if root == "" {
		return out, ErrNotSitemap
	}
	return out, nil
}

func reader(body []byte) (io.Reader, error) {
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("%w: gzip: %w", ErrNotSitemap, err)
		}
		return zr, nil
	}
	return bytes.NewReader(body), nil
}

// parseLastMod acepta fecha sola (2026-11-06) o fecha y hora W3C.
func parseLastMod(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
