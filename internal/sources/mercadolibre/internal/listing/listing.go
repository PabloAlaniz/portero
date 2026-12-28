// Package listing lee las páginas de resultados de MercadoLibre Inmuebles:
// el estado embebido de la página (_n.ctx.r) y, como respaldo, su JSON-LD.
package listing

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/mercadolibre/internal/urls"
)

// PhotoURL arma la URL de una foto a partir de su id.
func PhotoURL(id string) string { return "https://http2.mlstatic.com/D_NQ_NP_" + id + "-O.webp" }

// State lee el estado embebido (el parser principal).
type State struct{ URLs *urls.Builder }

// Name implementa sourcekit.ListingParser.
func (State) Name() string { return "estado" }

var stateMarker = []byte("_n.ctx.r=")

type component struct {
	Type     string `json:"type"`
	Headline *text  `json:"headline"`
	Title    *text  `json:"title"`
	Seller   *text  `json:"seller"`
	Location *text  `json:"location"`
	Pill     *text  `json:"pill"`
	Price    *struct {
		Current struct {
			Value    float64 `json:"value"`
			Currency string  `json:"currency"`
		} `json:"current_price"`
	} `json:"price"`
	Attributes *struct {
		Texts []string `json:"texts"`
	} `json:"attributes_list"`
}

type text struct {
	Text string `json:"text"`
}

type state struct {
	AppProps struct {
		PageProps struct {
			InitialState *struct {
				Pagination struct {
					PageCount    int `json:"page_count"`
					SelectedPage int `json:"selected_page"`
					ResultsLimit int `json:"results_limit"`
				} `json:"pagination"`
				Results []struct {
					Polycard *struct {
						Metadata struct {
							ID       string `json:"id"`
							URL      string `json:"url"`
							DomainID string `json:"domain_id"`
						} `json:"metadata"`
						Pictures struct {
							Pictures []struct {
								ID string `json:"id"`
							} `json:"pictures"`
						} `json:"pictures"`
						Components []component `json:"components"`
					} `json:"polycard"`
				} `json:"results"`
				Sidebar struct {
					Components []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"components"`
				} `json:"sidebar"`
			} `json:"initialState"`
		} `json:"pageProps"`
	} `json:"appProps"`
}

// ParseListingPage implementa sourcekit.ListingParser.
func (p State) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	i := bytes.Index(body, stateMarker)
	if i < 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	var st state
	if err := json.NewDecoder(bytes.NewReader(body[i+len(stateMarker):])).Decode(&st); err != nil {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	is := st.AppProps.PageProps.InitialState
	if is == nil {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	page := domain.SearchResultPage{URL: pageURL, Parser: p.Name()}
	seen := map[string]bool{}
	for _, r := range is.Results {
		pc := r.Polycard
		if pc == nil || pc.Metadata.ID == "" || seen[pc.Metadata.ID] {
			continue
		}
		u := p.URLs.Canonical(pc.Metadata.URL)
		id, ok := p.URLs.ListingID(u)
		if !ok {
			continue // un producto que no es un aviso de inmuebles
		}
		seen[pc.Metadata.ID] = true
		li := domain.Listing{ID: id, URL: u, Parser: p.Name(), PostingType: domain.PostingProperty}
		var headline string
		var attrs []string
		var price *domain.Price
		for _, c := range pc.Components {
			switch {
			case c.Headline != nil:
				headline = clean(c.Headline.Text)
			case c.Title != nil:
				li.Title = clean(c.Title.Text)
			case c.Seller != nil:
				li.Publisher.Name = clean(placeholderRe.ReplaceAllString(c.Seller.Text, ""))
			case c.Location != nil:
				li.Location = ParseLocation(c.Location.Text)
			case c.Pill != nil:
				if strings.EqualFold(clean(c.Pill.Text), "emprendimiento") {
					li.PostingType = domain.PostingDevelopment
				}
			case c.Price != nil:
				price = &domain.Price{Amount: c.Price.Current.Value, Currency: domain.ParseCurrency(c.Price.Current.Currency)}
			case c.Attributes != nil:
				attrs = c.Attributes.Texts
			}
		}
		typ, op := ParseHeadline(headline)
		if op == domain.OperationUnknown {
			op = operationFromDomain(pc.Metadata.DomainID)
		}
		li.PropertyType = typ
		if price != nil && !price.IsZero() {
			price.Operation = op
			li.Prices = []domain.Price{*price}
		}
		for _, a := range attrs {
			ApplyAttribute(&li.Features, a)
		}
		li.Summary = strings.Join(append([]string{headline}, attrs...), " · ")
		for _, pic := range pc.Pictures.Pictures {
			if pic.ID != "" {
				li.Photos = append(li.Photos, PhotoURL(pic.ID))
			}
		}
		page.Listings = append(page.Listings, li)
	}
	total := is.Pagination.ResultsLimit
	if total == 0 {
		for _, c := range is.Sidebar.Components {
			if c.Type == "TOTAL_RESULTS" {
				total = leadingInt(c.Text)
			}
		}
	}
	if total < len(page.Listings) {
		total = len(page.Listings)
	}
	page.Paging = domain.Paging{Total: total, TotalPages: is.Pagination.PageCount, CurrentPage: is.Pagination.SelectedPage}
	if min := domain.TotalPagesFor(total, urls.PageSize); page.Paging.TotalPages < min {
		page.Paging.TotalPages = min
	}
	if page.Paging.CurrentPage == 0 {
		page.Paging.CurrentPage = 1
	}
	return page, nil
}

var (
	placeholderRe = regexp.MustCompile(`\{[a-z_]+\}`)
	spacesRe      = regexp.MustCompile(`\s+`)
	numberRe      = regexp.MustCompile(`\d[\d.]*(?:,\d+)?`)
)

func clean(s string) string {
	return strings.TrimSpace(spacesRe.ReplaceAllString(strings.ReplaceAll(s, "\u00a0", " "), " "))
}

// ParseNumber lee "1.200", "45,5" o "400 m²".
func ParseNumber(s string) (float64, bool) {
	m := numberRe.FindString(s)
	if m == "" {
		return 0, false
	}
	m = strings.ReplaceAll(strings.ReplaceAll(m, ".", ""), ",", ".")
	v, err := strconv.ParseFloat(m, 64)
	return v, err == nil
}

func leadingInt(s string) int {
	v, _ := ParseNumber(s)
	return int(v)
}

// typeNames lleva el tipo del encabezado ("Departamento en venta") al nombre
// en plural que usan los filtros.
var typeNames = map[string]string{
	"departamento": "Departamentos", "casa": "Casas", "ph": "PH",
	"terreno": "Terrenos", "lote": "Terrenos", "oficina": "Oficinas",
	"local": "Locales", "cochera": "Cocheras", "galpón": "Galpones",
	"quinta": "Quintas", "campo": "Campos",
}

// ParseHeadline separa "Departamento en alquiler" en tipo y operación.
func ParseHeadline(h string) (typ string, op domain.Operation) {
	h = clean(h)
	low := strings.ToLower(h)
	name := h
	if i := strings.Index(low, " en "); i >= 0 {
		name = h[:i]
		rest := low[i+4:]
		switch {
		case strings.Contains(rest, "tempor"):
			op = domain.OperationTempRent
		case strings.Contains(rest, "alquiler"):
			op = domain.OperationRent
		case strings.Contains(rest, "venta"):
			op = domain.OperationSale
		}
	}
	if n, ok := typeNames[strings.ToLower(name)]; ok {
		name = n
	}
	return name, op
}

func operationFromDomain(d string) domain.Operation {
	switch {
	case strings.Contains(d, "TEMPORARY") || strings.Contains(d, "VACATION"):
		return domain.OperationTempRent
	case strings.Contains(d, "FOR_RENT"):
		return domain.OperationRent
	case strings.Contains(d, "FOR_SALE"):
		return domain.OperationSale
	}
	return domain.OperationUnknown
}

// ApplyAttribute lee una característica de la tarjeta: "5 ambs.", "2 baños",
// "400 m² totales", "35 m² cubiertos", "3 dorms.".
func ApplyAttribute(f *domain.Features, s string) {
	low := strings.ToLower(clean(s))
	v, ok := ParseNumber(low)
	if !ok {
		return
	}
	n := int(v)
	switch {
	case strings.Contains(low, "m²") && strings.Contains(low, "cubiert"):
		f.CoveredAreaM2 = &v
	case strings.Contains(low, "m²"):
		f.TotalAreaM2 = &v
	case strings.Contains(low, "amb"):
		f.Rooms = &n
	case strings.Contains(low, "dorm"):
		f.Bedrooms = &n
	case strings.Contains(low, "baño"):
		f.Bathrooms = &n
	case strings.Contains(low, "cochera"):
		f.Garages = &n
	}
}

// ParseLocation separa "Gascón al 1100, Palermo, Capital Federal" en
// dirección, barrio y ciudad. Con dos partes no hay dirección.
func ParseLocation(s string) domain.Location {
	raw := clean(s)
	loc := domain.Location{Raw: raw}
	var parts []string
	for _, p := range strings.Split(raw, ",") {
		if p = clean(p); p != "" {
			parts = append(parts, p)
		}
	}
	// "…, Capital Federal, Capital Federal": ciudad y provincia repetidas.
	if n := len(parts); n >= 2 && parts[n-1] == parts[n-2] {
		parts = parts[:n-1]
	}
	switch n := len(parts); {
	case n >= 3:
		loc.Address = strings.Join(parts[:n-2], ", ")
		loc.Neighborhood, loc.City = parts[n-2], parts[n-1]
	case n == 2:
		loc.Neighborhood, loc.City = parts[0], parts[1]
	case n == 1:
		loc.City = parts[0]
	}
	return loc
}

// JSONLD lee los avisos del JSON-LD de la página (parser de respaldo: trae
// menos datos que el estado embebido).
type JSONLD struct{ URLs *urls.Builder }

// Name implementa sourcekit.ListingParser.
func (JSONLD) Name() string { return "jsonld" }

var (
	ldRe    = regexp.MustCompile(`(?s)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
	totalRe = regexp.MustCompile(`(\d[\d.]*) resultados`)
)

type ldItem struct {
	Type   string `json:"@type"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	Offers struct {
		Price    float64 `json:"price"`
		Currency string  `json:"priceCurrency"`
		URL      string  `json:"url"`
	} `json:"offers"`
	Address struct {
		Locality string `json:"addressLocality"`
		Region   string `json:"addressRegion"`
	} `json:"address"`
}

// ParseListingPage implementa sourcekit.ListingParser.
func (p JSONLD) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	page := domain.SearchResultPage{URL: pageURL, Parser: p.Name()}
	seen := map[string]bool{}
	for _, m := range ldRe.FindAllSubmatch(body, -1) {
		var doc struct {
			Graph []ldItem `json:"@graph"`
		}
		if json.Unmarshal(m[1], &doc) != nil {
			continue
		}
		for _, it := range doc.Graph {
			u := p.URLs.Canonical(it.Offers.URL)
			id, ok := p.URLs.ListingID(u)
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			li := domain.Listing{ID: id, URL: u, Parser: p.Name(), Title: clean(it.Name), PostingType: domain.PostingProperty}
			if it.Offers.Price > 0 {
				li.Prices = []domain.Price{{Amount: it.Offers.Price, Currency: domain.ParseCurrency(it.Offers.Currency)}}
			}
			li.Location = domain.Location{City: clean(it.Address.Locality), Province: clean(it.Address.Region)}
			if strings.HasPrefix(it.Image, "http") {
				li.Photos = []string{strings.Replace(it.Image, "http://", "https://", 1)}
			}
			page.Listings = append(page.Listings, li)
		}
	}
	if len(page.Listings) == 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	total := len(page.Listings)
	if m := totalRe.FindSubmatch(body); m != nil {
		if n := leadingInt(string(m[1])); n > total {
			total = n
		}
	}
	page.Paging = domain.Paging{Total: total, TotalPages: domain.TotalPagesFor(total, urls.PageSize), CurrentPage: 1}
	return page, nil
}
