package argenprop

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var (
	lineBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	cssURL    = regexp.MustCompile(`url\(["']?(https://[^"')]+)["']?\)`)
)

// ParseDetail implementa ports.Source.
func (s *Source) ParseDetail(body []byte, pageURL string) (domain.Listing, error) {
	none := domain.Listing{Source: ID}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return none, err
	}
	// Los datos del aviso van en los atributos de un campo oculto.
	data := doc.Find("#ga-dimension-ficha").First()
	id := data.AttrOr("data-id-aviso", "")
	if !digits.MatchString(id) {
		return none, ports.ErrNoData
	}
	href := doc.Find(`link[rel="canonical"]`).AttrOr("href", "")
	if u := s.canonical(href); u == "" || !s.isDetailOf(u, id) {
		if href = pageURL; !s.isDetailOf(href, id) {
			href, _ = s.DetailURL(id)
		}
	}
	l := s.newListing(id, href, detailParser)
	l.DetailLoaded = true
	l.Title = text(doc.Find(".section-description--title-main").First())
	l.Description = description(doc.Find(".section-description--content").First())
	l.Publisher = domain.Publisher{ID: data.AttrOr("data-id-vendedor", "")}
	if img := doc.Find(".form-widget-footer .img-container img").First(); img.Length() > 0 {
		l.Publisher.Name = strings.TrimSpace(img.AttrOr("alt", ""))
	}

	// El monto de los atributos vale solo si el precio está a la vista.
	if _, ok := parseNumber(text(doc.Find(".titlebar__price").First())); ok {
		if p, ok := price(data.AttrOr("data-price", ""), currencyIDs[data.AttrOr("data-id-moneda", "")]); ok {
			if p.Operation = operationIDs[data.AttrOr("data-id-tipo-operacion", "")]; p.Operation == domain.OperationUnknown {
				p.Operation = domain.ParseOperation(data.AttrOr("data-tipo-operacion", ""))
			}
			l.Prices = []domain.Price{p}
		}
	}
	l.Expenses = expenses(text(doc.Find(".titlebar__expenses").First()))

	l.Location = domain.Location{
		Address:      text(doc.Find(".titlebar__address").First()),
		Zone:         data.AttrOr("data-sub-barrio", ""),
		Neighborhood: data.AttrOr("data-barrio", ""),
		City:         data.AttrOr("data-localidad", ""),
		Province:     data.AttrOr("data-provincia", ""),
	}
	if data.AttrOr("data-id-provincia", "") == provinceCABA {
		l.Location.City = cityCABA
	}
	m := doc.Find("[data-location-map]").First()
	if lat, lon, ok := coords(m.AttrOr("data-latitude", ""), m.AttrOr("data-longitude", "")); ok {
		l.Geo = &domain.GeoPoint{Lat: lat, Lon: lon}
	}

	doc.Find(".property-main-features li").Each(func(_ int, li *goquery.Selection) {
		icon, _ := li.Find("i").Attr("class")
		setFeature(&l.Features, strings.TrimPrefix(strings.TrimSpace(icon), "basico1-icon-"), text(li))
	})
	readSections(doc, &l)
	doc.Find("[data-open-gallery]").Each(func(_ int, g *goquery.Selection) {
		if u := cssURL.FindStringSubmatch(g.AttrOr("style", "")); u != nil {
			l.Photos = addPhoto(l.Photos, u[1])
		}
	})
	l.Summary = summary(l)
	return l, nil
}

func (s *Source) isDetailOf(rawURL, id string) bool {
	got, ok := s.ListingID(rawURL)
	return ok && got == id
}

// readSections lee las listas de la ficha: "Sup. Total: 100 m2" es un dato y
// un ítem sin valor ("Parrilla") es un amenity.
func readSections(doc *goquery.Document, l *domain.Listing) {
	doc.Find("ul.property-features li").Each(func(_ int, li *goquery.Selection) {
		value := text(li.Find("strong").First())
		if value == "" {
			if name := strings.TrimSuffix(text(li), ":"); name != "" {
				l.Amenities = append(l.Amenities, name)
			}
			return
		}
		name, _, _ := strings.Cut(text(li), ":")
		switch strings.ToLower(name) {
		case "sup. cubierta":
			l.Features.CoveredAreaM2 = area(value)
		case "sup. total":
			l.Features.TotalAreaM2 = area(value)
		}
	})
}

// description conserva los saltos de línea.
func description(s *goquery.Selection) string {
	h, err := s.Html()
	if err != nil || h == "" {
		return ""
	}
	d, err := goquery.NewDocumentFromReader(strings.NewReader(lineBreak.ReplaceAllString(h, "\n")))
	if err != nil {
		return text(s)
	}
	var lines []string
	for line := range strings.SplitSeq(d.Text(), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// coords lee coordenadas con coma decimal ("-34,59985").
func coords(lat, lon string) (float64, float64, bool) {
	la, err1 := parseCoord(lat)
	lo, err2 := parseCoord(lon)
	g := domain.GeoPoint{Lat: la, Lon: lo}
	return la, lo, err1 == nil && err2 == nil && g.Valid()
}

func parseCoord(s string) (float64, error) {
	return strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", "."), 64)
}
