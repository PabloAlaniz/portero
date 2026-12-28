// Package dom implementa el parser de respaldo de listados: lee las tarjetas
// del HTML usando los atributos data-qa (que Zonaprop usa para sus propios
// tests y cambian poco), nunca las clases CSS-module. Sirve cuando el JSON
// embebido no está (A/B tests, cambios de frontend, DOM ya hidratado).
package dom

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

// Parser es el adaptador.
type Parser struct{ BaseURL string }

var _ sourcekit.ListingParser = Parser{}

// New crea el parser.
func New(baseURL string) Parser { return Parser{BaseURL: baseURL} }

// Name implementa sourcekit.ListingParser.
func (Parser) Name() string { return "dom-data-qa" }

var totalRe = regexp.MustCompile(`^\s*([\d.]+)`)

// ParseListingPage implementa sourcekit.ListingParser.
func (p Parser) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return domain.SearchResultPage{}, err
	}
	cards := doc.Find(`[data-qa^="posting "][data-id]`)
	if cards.Length() == 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	page := domain.SearchResultPage{URL: pageURL, Parser: p.Name()}
	if m := totalRe.FindStringSubmatch(doc.Find("h1").First().Text()); m != nil {
		if v, ok := parse.ParseNumber(m[1]); ok {
			page.Paging.Total = int(v)
			page.Paging.TotalPages = domain.TotalPagesFor(int(v), urls.PageSize)
		}
	}
	page.Paging.CurrentPage = parse.PageFromURL(pageURL)
	op := parse.OperationFromURL(pageURL)

	cards.Each(func(_ int, c *goquery.Selection) {
		id, _ := c.Attr("data-id")
		if id == "" {
			return
		}
		href, _ := c.Attr("data-to-posting")
		if href == "" {
			href, _ = c.Find(`[data-qa="POSTING_CARD_DESCRIPTION"] a`).Attr("href")
		}
		li := domain.Listing{
			ID:          id,
			URL:         urls.Canonical(p.BaseURL, href),
			PostingType: attr(c, "data-posting-type"),
			Source:      urls.SourceID,
			Parser:      p.Name(),
		}
		if li.PostingType == "" {
			li.PostingType = strings.TrimPrefix(attr(c, "data-qa"), "posting ")
		}
		qa := func(name string) string {
			return clean(c.Find(`[data-qa="` + name + `"]`).First().Text())
		}
		if pr, ok := parse.ParsePriceText(qa("POSTING_CARD_PRICE")); ok {
			pr.Operation = op
			li.Prices = []domain.Price{pr}
		}
		if ex, ok := parse.ParsePriceText(qa("expensas")); ok {
			li.Expenses = &ex
		}
		c.Find(`[data-qa="POSTING_CARD_FEATURES"] span`).Each(func(_ int, s *goquery.Selection) {
			applyFeatureToken(&li.Features, clean(s.Text()))
		})
		li.Location.Address = clean(c.Find(`[class*="location-address"]`).First().Text())
		parse.ApplyLocationText(&li.Location, qa("POSTING_CARD_LOCATION"))
		li.Description = qa("POSTING_CARD_DESCRIPTION")
		gallery := c.Find(`[data-qa="POSTING_CARD_GALLERY"] img`)
		if alt := attr(gallery.First(), "alt"); alt != "" {
			parts := strings.Split(alt, " · ")
			switch {
			case len(parts) > 3: // "Departamento · 40m² · 2 Ambientes · Título"
				li.Summary = strings.Join(parts[:3], " · ")
				li.Title = strings.Join(parts[3:], " · ")
			case len(parts) >= 2: // "Departamento de 2 ambientes, Palermo · Título"
				li.Summary = parts[0]
				li.Title = strings.Join(parts[1:], " · ")
			default:
				li.Summary = alt
			}
		}
		seen := map[string]bool{}
		gallery.Each(func(_ int, img *goquery.Selection) {
			for _, a := range []string{"src", "data-src", "data-flickity-lazyload"} {
				if u := attr(img, a); strings.HasPrefix(u, "http") {
					u = parse.StripQuery(u)
					if !seen[u] {
						seen[u] = true
						li.Photos = append(li.Photos, u)
					}
					break
				}
			}
		})
		pub := c.Find(`[data-qa="POSTING_CARD_PUBLISHER"]`).First()
		if !pub.Is("img") {
			pub = pub.Find("img").First()
		}
		if u := attr(pub, "src"); strings.HasPrefix(u, "http") {
			li.Publisher.LogoURL = u
		}
		if alt := attr(pub, "alt"); alt != "" && !strings.EqualFold(alt, "logo publisher") {
			li.Publisher.Name = alt
		}
		page.Listings = append(page.Listings, li)
	})
	return page, nil
}

var tokenRe = regexp.MustCompile(`(?i)^([\d.,]+)\s*(m²\s*tot|m²\s*cub|m2\s*tot|m2\s*cub|amb|dorm|baño|bano|toil|coch)`)

// applyFeatureToken interpreta "49 m² tot.", "2 amb.", "1 dorm.", "1 baño", "1 coch.".
func applyFeatureToken(f *domain.Features, tok string) {
	m := tokenRe.FindStringSubmatch(tok)
	if m == nil {
		return
	}
	unit := strings.ToLower(strings.ReplaceAll(m[2], " ", ""))
	ids := map[string]string{
		"m²tot": parse.FeatTotalArea, "m2tot": parse.FeatTotalArea,
		"m²cub": parse.FeatCoveredArea, "m2cub": parse.FeatCoveredArea,
		"amb": parse.FeatRooms, "dorm": parse.FeatBedrooms, "baño": parse.FeatBathrooms,
		"bano": parse.FeatBathrooms, "toil": parse.FeatToilets, "coch": parse.FeatGarages,
	}
	if id, ok := ids[unit]; ok {
		parse.ApplyFeature(f, id, "", m[1])
	}
}

func attr(s *goquery.Selection, name string) string {
	v, _ := s.Attr(name)
	return strings.TrimSpace(v)
}

var spaceRe = regexp.MustCompile(`\s+`)

func clean(s string) string { return strings.TrimSpace(spaceRe.ReplaceAllString(s, " ")) }
