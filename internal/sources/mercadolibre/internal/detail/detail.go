// Package detail lee la ficha de un aviso de MercadoLibre Inmuebles: el
// JSON-LD del aviso, la tabla de características y los datos de ubicación.
// No lee datos de contacto del anunciante.
package detail

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/listing"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/urls"
)

// Parser lee fichas.
type Parser struct{ URLs *urls.Builder }

// Name implementa sourcekit.DetailParser.
func (Parser) Name() string { return "ficha" }

var (
	ldRe       = regexp.MustCompile(`(?s)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
	geoRe      = regexp.MustCompile(`center=(-?\d+\.\d+)%2C(-?\d+\.\d+)`)
	locationRe = regexp.MustCompile(`"id":"LOCATION_RE"[^}]*\},"title":\{"text":"((?:[^"\\]|\\.)*)"`)
	sellerRe   = regexp.MustCompile(`"seller_name":\{"title":\{"text":"((?:[^"\\]|\\.)*)"`)
	galleryRe  = regexp.MustCompile(`"id":"(\d+-MLA\d+_\d+)","src":"https:`)
	spacesRe   = regexp.MustCompile(`[ \t\x{00a0}]+`)
)

type product struct {
	Type   string `json:"@type"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	SKU    string `json:"sku"`
	Offers struct {
		Price    float64 `json:"price"`
		Currency string  `json:"priceCurrency"`
	} `json:"offers"`
}

// ParseDetail implementa sourcekit.DetailParser.
func (p Parser) ParseDetail(body []byte, pageURL string) (domain.Listing, error) {
	li := domain.Listing{Source: urls.SourceID, Parser: p.Name(), DetailLoaded: true, PostingType: domain.PostingProperty}
	var prod product
	for _, m := range ldRe.FindAllSubmatch(body, -1) {
		var it product
		if json.Unmarshal(m[1], &it) == nil && it.Type == "Product" && it.SKU != "" {
			prod = it
			break
		}
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return domain.Listing{}, ports.ErrNoData
	}
	li.Title = clean(doc.Find("h1.ui-pdp-title").First().Text())
	if li.Title == "" {
		li.Title = clean(prod.Name)
	}
	if li.Title == "" || (prod.SKU == "" && doc.Find(".ui-pdp-subtitle").Length() == 0) {
		return domain.Listing{}, ports.ErrNoData
	}
	if id, ok := p.URLs.ListingID(pageURL); ok {
		li.ID = id
		li.URL = p.URLs.Canonical(pageURL)
	} else {
		li.ID = prod.SKU
		if u, err := p.URLs.DetailURL(prod.SKU); err == nil {
			li.URL = u
		}
	}
	// "Departamento en Alquiler | Publicado hace 7 meses"
	headline, _, _ := strings.Cut(doc.Find(".ui-pdp-subtitle").First().Text(), "|")
	typ, op := listing.ParseHeadline(headline)
	li.PropertyType = typ
	if prod.Offers.Price > 0 {
		li.Prices = []domain.Price{{Amount: prod.Offers.Price, Currency: domain.ParseCurrency(prod.Offers.Currency), Operation: op}}
	}
	li.Description = cleanText(doc.Find(".ui-pdp-description__content").First())
	p.features(&li, doc)
	if m := locationRe.FindSubmatch(body); m != nil {
		li.Location = listing.ParseLocation(unquote(m[1]))
	}
	if m := geoRe.FindSubmatch(body); m != nil {
		lat, _ := strconv.ParseFloat(string(m[1]), 64)
		lon, _ := strconv.ParseFloat(string(m[2]), 64)
		if g := (domain.GeoPoint{Lat: lat, Lon: lon}); g.Valid() {
			li.Geo = &g
		}
	}
	if m := sellerRe.FindSubmatch(body); m != nil {
		li.Publisher.Name = clean(unquote(m[1]))
	}
	li.Photos = photos(body, prod.Image)
	return li, li.Validate()
}

// features lee la tabla de características: las medidas van a Features, los
// "Sí" a Amenities y el resto a Features.Extra.
func (p Parser) features(li *domain.Listing, doc *goquery.Document) {
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		label := clean(tr.Find("th").First().Text())
		value := clean(tr.Find("td").First().Text())
		if label == "" || value == "" {
			return
		}
		f := &li.Features
		num, isNum := listing.ParseNumber(value)
		n := int(num)
		switch low := strings.ToLower(label); {
		case low == "superficie total" && isNum:
			f.TotalAreaM2 = &num
		case low == "superficie cubierta" && isNum:
			f.CoveredAreaM2 = &num
		case low == "ambientes" && isNum:
			f.Rooms = &n
		case low == "dormitorios" && isNum:
			f.Bedrooms = &n
		case low == "baños" && isNum:
			f.Bathrooms = &n
		case low == "cocheras" && isNum:
			f.Garages = &n
		case low == "antigüedad" && isNum:
			f.AgeYears = &n
		case low == "antigüedad" && strings.Contains(strings.ToLower(value), "estrenar"):
			zero := 0
			f.AgeYears = &zero
		case low == "expensas" && isNum && num > 0:
			cur := domain.CurrencyARS
			if strings.Contains(value, "USD") || strings.Contains(value, "US$") {
				cur = domain.CurrencyUSD
			}
			li.Expenses = &domain.Price{Amount: num, Currency: cur}
		case strings.EqualFold(value, "sí"):
			if low == "toilette" {
				one := 1
				f.Toilets = &one
			}
			li.Amenities = append(li.Amenities, label)
		case strings.EqualFold(value, "no"):
		default:
			if f.Extra == nil {
				f.Extra = map[string]string{}
			}
			f.Extra[label] = value
		}
	})
	sort.Strings(li.Amenities)
}

// photos junta las fotos de la galería del aviso, en orden (no las de avisos
// sugeridos); si no hay galería, queda la del JSON-LD.
func photos(body []byte, fallback string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range galleryRe.FindAllSubmatch(body, -1) {
		if id := string(m[1]); !seen[id] {
			seen[id] = true
			out = append(out, listing.PhotoURL(id))
		}
	}
	if len(out) == 0 && strings.HasPrefix(fallback, "https://") {
		out = append(out, fallback)
	}
	return out
}

func clean(s string) string {
	return strings.TrimSpace(spacesRe.ReplaceAllString(strings.ReplaceAll(s, "\n", " "), " "))
}

// cleanText conserva los saltos de línea de un bloque de texto.
func cleanText(sel *goquery.Selection) string {
	sel.Find("br").ReplaceWithHtml("\n")
	var lines []string
	for _, l := range strings.Split(sel.Text(), "\n") {
		if l = clean(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// unquote decodifica el contenido de un string JSON.
func unquote(b []byte) string {
	var s string
	if json.Unmarshal(append(append([]byte{'"'}, b...), '"'), &s) != nil {
		return string(b)
	}
	return s
}
