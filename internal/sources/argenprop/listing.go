package argenprop

import (
	"bytes"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

const (
	listingParser = "argenprop-card"
	detailParser  = "argenprop-detail"
)

const (
	provinceCABA = "2" // idprovincia de Capital Federal
	cityCABA     = "Capital Federal"
)

var (
	operationIDs = map[string]domain.Operation{"1": domain.OperationSale, "2": domain.OperationRent}
	currencyIDs  = map[string]domain.Currency{"1": domain.CurrencyARS, "2": domain.CurrencyUSD}

	leadingTotal = regexp.MustCompile(`^([0-9][0-9.]*)\s`)
	pageInURL    = regexp.MustCompile(`[?&]pagina-([0-9]+)`)
	number       = regexp.MustCompile(`[0-9][0-9.]*(?:,[0-9]+)?`)
	photoSize    = regexp.MustCompile(`(?:_u)?_(?:small|medium|large)(\.[a-z]+)$`)
)

// ParseListingPage implementa ports.Source.
func (s *Source) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	out := domain.SearchResultPage{URL: pageURL, Parser: listingParser}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	cards := doc.Find("a[data-item-card]")
	seen := map[string]bool{}
	cards.Each(func(_ int, c *goquery.Selection) {
		// Los sugeridos no son de la búsqueda: el sitio los suma abajo.
		if strings.EqualFold(c.AttrOr("esavisosugerido", ""), "true") {
			return
		}
		if l, ok := s.card(c); ok && !seen[l.ID] {
			seen[l.ID] = true
			out.Listings = append(out.Listings, l)
		}
	})
	total, known := pageTotal(doc)
	if len(out.Listings) == 0 && (!known || total > 0) {
		return domain.SearchResultPage{URL: pageURL}, ports.ErrNoData
	}
	out.Paging = domain.Paging{Total: total, TotalPages: (total + PageSize - 1) / PageSize, CurrentPage: 1}
	if m := pageInURL.FindStringSubmatch(pageURL); m != nil {
		out.Paging.CurrentPage, _ = strconv.Atoi(m[1])
	}
	return out, nil
}

// pageTotal lee el total del título: "1.325 Propiedades en alquiler en …".
func pageTotal(doc *goquery.Document) (int, bool) {
	m := leadingTotal.FindStringSubmatch(text(doc.Find("h1").First()) + " ")
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(m[1], ".", ""))
	return n, err == nil
}

// card lee una tarjeta del listado.
func (s *Source) card(c *goquery.Selection) (domain.Listing, bool) {
	href := c.AttrOr("href", "")
	id, ok := s.ListingID(href)
	if !ok || id != c.AttrOr("data-item-card", "") {
		return domain.Listing{}, false
	}
	l := s.newListing(id, href, listingParser)
	l.Title = text(c.Find(".card__title").First())
	l.Description = text(c.Find(".card__info").First())
	l.Publisher = domain.Publisher{ID: c.AttrOr("idanunciante", ""), Name: text(c.Find(".card__agent-name").First())}
	l.Publisher.LogoURL = c.Find(".card__agent img").AttrOr("data-src", "")

	// Un aviso con «Consultar precio» trae igual un monto en los atributos:
	// el anunciante eligió no publicarlo, así que vale lo que se ve.
	if c.Find(".card__noprice").Length() == 0 {
		op := operationIDs[c.AttrOr("idtipooperacion", "")]
		if op == domain.OperationUnknown {
			op = operationInPath(href)
		}
		if p, ok := price(c.AttrOr("montooperacion", ""), currencyIDs[c.AttrOr("idmoneda", "")]); ok {
			p.Operation = op
			l.Prices = []domain.Price{p}
		}
	}
	l.Expenses = expenses(text(c.Find(".card__expenses").First()))

	l.Location.Raw = text(c.Find(".card__address").First())
	addr, zone := l.Location.Raw, ""
	if i := strings.LastIndex(addr, ","); i >= 0 {
		addr, zone = strings.TrimSpace(addr[:i]), strings.TrimSpace(addr[i+1:])
	}
	l.Location.Address = addr
	if c.AttrOr("idprovincia", "") == provinceCABA {
		l.Location.Neighborhood, l.Location.City, l.Location.Province = zone, cityCABA, cityCABA
	} else {
		l.Location.City = zone
	}

	c.Find(".card__main-features li").Each(func(_ int, li *goquery.Selection) {
		icon, _ := li.Find("i").Attr("class")
		setFeature(&l.Features, strings.TrimPrefix(strings.TrimSpace(icon), "basico1-icon-"), text(li))
	})
	if n, err := strconv.Atoi(c.AttrOr("dormitorios", "")); err == nil && n > 0 && l.Features.Bedrooms == nil {
		l.Features.Bedrooms = &n
	}
	c.Find("ul.card__photos img, ul.card__photos-secondary img, template img").Each(func(_ int, img *goquery.Selection) {
		src, ok := img.Attr("data-src")
		if !ok {
			src = img.AttrOr("src", "")
		}
		l.Photos = addPhoto(l.Photos, src)
	})
	l.Summary = summary(l)
	return l, true
}

// newListing arma lo que sale de la URL de la ficha.
func (s *Source) newListing(id, href, parser string) domain.Listing {
	l := domain.Listing{ID: id, URL: s.canonical(href), Source: ID, Parser: parser, PostingType: domain.PostingProperty}
	slug := strings.Trim(strings.TrimPrefix(l.URL, s.base), "/")
	if rest, ok := strings.CutPrefix(slug, "emprendimientos/"); ok {
		l.PostingType, slug = domain.PostingDevelopment, rest
	}
	for _, t := range propertyTypes {
		if t.detail != "" && strings.HasPrefix(slug, t.detail+"-en-") {
			l.PropertyType = t.label
		}
	}
	return l
}

func operationInPath(href string) domain.Operation {
	switch {
	case strings.Contains(href, "-en-alquiler-temporal"):
		return domain.OperationTempRent
	case strings.Contains(href, "-en-alquiler"):
		return domain.OperationRent
	case strings.Contains(href, "-en-venta"):
		return domain.OperationSale
	}
	return domain.OperationUnknown
}

// setFeature interpreta una característica por el nombre de su ícono.
func setFeature(f *domain.Features, icon, value string) {
	switch icon {
	case "superficie_cubierta":
		f.CoveredAreaM2 = area(value)
	case "superficie_total":
		f.TotalAreaM2 = area(value)
	case "cantidad_ambientes":
		f.Rooms = count(value)
	case "cantidad_dormitorios":
		f.Bedrooms = count(value)
	case "cantidad_banos":
		f.Bathrooms = count(value)
	case "cantidad_toilettes":
		f.Toilets = count(value)
	case "ambiente_cochera":
		f.Garages = count(value)
	case "antiguedad":
		if strings.EqualFold(value, "a estrenar") {
			zero := 0
			f.AgeYears = &zero
			return
		}
		f.AgeYears = count(value)
	case "disposicion":
		setExtra(f, "Disposición", value)
	case "orientacion":
		setExtra(f, "Orientación", value)
	case "estado_propiedad":
		setExtra(f, "Estado", value)
	}
}

func setExtra(f *domain.Features, k, v string) {
	if v == "" {
		return
	}
	if f.Extra == nil {
		f.Extra = map[string]string{}
	}
	f.Extra[k] = v
}

// count lee "2 dorm.", "1 baño" o "Monoam.".
func count(s string) *int {
	if strings.HasPrefix(strings.ToLower(s), "monoam") {
		one := 1
		return &one
	}
	v, ok := parseNumber(s)
	if !ok || v != math.Trunc(v) || v > 1000 {
		return nil
	}
	n := int(v)
	return &n
}

// area lee "31,21 m² cubie.".
func area(s string) *float64 {
	v, ok := parseNumber(s)
	if !ok || v <= 0 {
		return nil
	}
	return &v
}

// parseNumber lee el primer número de s, con punto de miles y coma decimal.
func parseNumber(s string) (float64, bool) {
	m := number.FindString(s)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.ReplaceAll(m, ".", ""), ",", "."), 64)
	return v, err == nil
}

func price(amount string, cur domain.Currency) (domain.Price, bool) {
	v, ok := parseNumber(amount)
	if !ok || v <= 0 || cur == domain.CurrencyUnknown {
		return domain.Price{}, false
	}
	return domain.Price{Amount: v, Currency: cur}, true
}

// expenses lee "+ $420.000 expensas".
func expenses(s string) *domain.Price {
	cur := domain.CurrencyARS
	if strings.Contains(s, "USD") {
		cur = domain.CurrencyUSD
	}
	p, ok := price(s, cur)
	if !ok {
		return nil
	}
	return &p
}

// addPhoto suma la foto en su tamaño original, sin repetir.
func addPhoto(photos []string, src string) []string {
	if !strings.HasPrefix(src, "https://") || !strings.Contains(src, "/static-content/") {
		return photos
	}
	src = photoSize.ReplaceAllString(src, "$1")
	for _, p := range photos {
		if p == src {
			return photos
		}
	}
	return append(photos, src)
}

// summary arma el resumen de una línea: "Departamentos · 40 m² · 2 amb.".
func summary(l domain.Listing) string {
	var parts []string
	if l.PropertyType != "" {
		parts = append(parts, l.PropertyType)
	}
	m2 := l.Features.TotalAreaM2
	if m2 == nil {
		m2 = l.Features.CoveredAreaM2
	}
	if m2 != nil {
		parts = append(parts, strconv.FormatFloat(*m2, 'f', -1, 64)+" m²")
	}
	if l.Features.Rooms != nil {
		parts = append(parts, strconv.Itoa(*l.Features.Rooms)+" amb.")
	}
	return strings.Join(parts, " · ")
}

// text es el texto de la selección con los espacios colapsados.
func text(s *goquery.Selection) string { return strings.Join(strings.Fields(s.Text()), " ") }
