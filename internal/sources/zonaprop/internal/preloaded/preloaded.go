// Package preloaded implementa el parser principal de listados: lee el JSON
// de window.__PRELOADED_STATE__ embebido en el HTML (listStore.listPostings).
package preloaded

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

const marker = "window.__PRELOADED_STATE__"

// Parser es el adaptador. BaseURL se usa para volver absolutas las URLs.
type Parser struct{ BaseURL string }

var _ sourcekit.ListingParser = Parser{}

// New crea el parser.
func New(baseURL string) Parser { return Parser{BaseURL: baseURL} }

// Name implementa sourcekit.ListingParser.
func (Parser) Name() string { return "preloaded-state" }

type money struct {
	Amount     float64         `json:"amount"`
	Currency   string          `json:"currency"`
	CurrencyID json.RawMessage `json:"currencyId"`
}

type location struct {
	LocationID string    `json:"locationId"`
	Name       string    `json:"name"`
	Label      string    `json:"label"`
	Parent     *location `json:"parent"`
}

type posting struct {
	PostingID           string `json:"postingId"`
	Title               string `json:"title"`
	GeneratedTitle      string `json:"generatedTitle"`
	URL                 string `json:"url"`
	PostingType         string `json:"postingType"`
	Status              string `json:"status"`
	Reserved            bool   `json:"reserved"`
	PriceOperationTypes []struct {
		OperationType struct {
			Name string `json:"name"`
		} `json:"operationType"`
		Prices []money `json:"prices"`
	} `json:"priceOperationTypes"`
	Expenses     *money `json:"expenses"`
	MainFeatures map[string]struct {
		Label string `json:"label"`
		Value string `json:"value"`
	} `json:"mainFeatures"`
	RealEstateType struct {
		Name string `json:"name"`
	} `json:"realEstateType"`
	Publisher *struct {
		PublisherID string `json:"publisherId"`
		Name        string `json:"name"`
		URL         string `json:"url"`
		URLLogo     string `json:"urlLogo"`
	} `json:"publisher"`
	PostingLocation *struct {
		Address *struct {
			Name string `json:"name"`
		} `json:"address"`
		Location           *location `json:"location"`
		PostingGeolocation *struct {
			Geolocation *struct {
				Latitude  float64 `json:"latitude"`
				Longitude float64 `json:"longitude"`
			} `json:"geolocation"`
		} `json:"postingGeolocation"`
	} `json:"postingLocation"`
	VisiblePictures *struct {
		Pictures []struct {
			URL730 string `json:"url730x532"`
			URL360 string `json:"url360x266"`
		} `json:"pictures"`
	} `json:"visiblePictures"`
	DescriptionNormalized string `json:"descriptionNormalized"`
	ModifiedDate          string `json:"modified_date"`
}

type state struct {
	ListStore *struct {
		ListPostings []posting `json:"listPostings"`
		Paging       struct {
			Total       int `json:"total"`
			TotalPages  int `json:"totalPages"`
			CurrentPage int `json:"currentPage"`
		} `json:"paging"`
	} `json:"listStore"`
}

// ParseListingPage implementa sourcekit.ListingParser.
func (p Parser) ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error) {
	i := bytes.Index(body, []byte(marker))
	if i < 0 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	rest := body[i+len(marker):]
	eq := bytes.IndexByte(rest, '=')
	if eq < 0 || eq > 10 {
		return domain.SearchResultPage{}, ports.ErrNoData
	}
	var st state
	// json.Decoder lee un único valor y se detiene al cerrar el objeto.
	if err := json.NewDecoder(bytes.NewReader(rest[eq+1:])).Decode(&st); err != nil {
		return domain.SearchResultPage{}, fmt.Errorf("decodificando %s: %w", marker, err)
	}
	if st.ListStore == nil {
		return domain.SearchResultPage{}, fmt.Errorf("%w: sin listStore", ports.ErrNoData)
	}
	page := domain.SearchResultPage{
		URL:    pageURL,
		Parser: p.Name(),
		Paging: domain.Paging{
			Total:       st.ListStore.Paging.Total,
			TotalPages:  st.ListStore.Paging.TotalPages,
			CurrentPage: st.ListStore.Paging.CurrentPage,
		},
	}
	for _, raw := range st.ListStore.ListPostings {
		if li, ok := p.toListing(raw); ok {
			page.Listings = append(page.Listings, li)
		}
	}
	return page, nil
}

func currencyOf(m money) domain.Currency {
	if c := domain.ParseCurrency(m.Currency); c != domain.CurrencyUnknown {
		return c
	}
	// currencyId de la fuente: 1 = pesos, 2 = dólares.
	switch strings.Trim(string(m.CurrencyID), `"`) {
	case "1":
		return domain.CurrencyARS
	case "2":
		return domain.CurrencyUSD
	}
	return domain.CurrencyUnknown
}

func (p Parser) toListing(r posting) (domain.Listing, bool) {
	if r.PostingID == "" {
		return domain.Listing{}, false
	}
	li := domain.Listing{
		ID:           r.PostingID,
		URL:          urls.Canonical(p.BaseURL, r.URL),
		Title:        strings.TrimSpace(html.UnescapeString(r.Title)), // el sitio manda "m&sup2;", "L&#039;..."
		Summary:      html.UnescapeString(r.GeneratedTitle),
		Description:  strings.TrimSpace(r.DescriptionNormalized),
		PropertyType: r.RealEstateType.Name,
		PostingType:  r.PostingType,
		Status:       r.Status,
		Reserved:     r.Reserved,
		Source:       urls.SourceID,
		Parser:       p.Name(),
	}
	for _, pot := range r.PriceOperationTypes {
		op := domain.ParseOperation(pot.OperationType.Name)
		for _, m := range pot.Prices {
			li.Prices = append(li.Prices, domain.Price{Amount: m.Amount, Currency: currencyOf(m), Operation: op})
		}
	}
	if r.Expenses != nil && r.Expenses.Amount > 0 {
		c := currencyOf(*r.Expenses)
		if c == domain.CurrencyUnknown {
			c = domain.CurrencyARS
		}
		li.Expenses = &domain.Price{Amount: r.Expenses.Amount, Currency: c}
	}
	for id, f := range r.MainFeatures {
		parse.ApplyFeature(&li.Features, id, f.Label, f.Value)
	}
	if pl := r.PostingLocation; pl != nil {
		if pl.Address != nil {
			li.Location.Address = strings.TrimSpace(pl.Address.Name)
		}
		applyLocationTree(&li.Location, pl.Location)
		if g := pl.PostingGeolocation; g != nil && g.Geolocation != nil {
			pt := domain.GeoPoint{Lat: g.Geolocation.Latitude, Lon: g.Geolocation.Longitude}
			if pt.Valid() {
				li.Geo = &pt
			}
		}
	}
	if r.Publisher != nil {
		li.Publisher = domain.Publisher{
			ID: r.Publisher.PublisherID, Name: r.Publisher.Name,
			URL: urls.Canonical(p.BaseURL, r.Publisher.URL), LogoURL: r.Publisher.URLLogo,
		}
	}
	if vp := r.VisiblePictures; vp != nil {
		for _, pic := range vp.Pictures {
			u := pic.URL730
			if u == "" {
				u = pic.URL360
			}
			if u != "" {
				li.Photos = append(li.Photos, parse.StripQuery(u))
			}
		}
	}
	if t, err := time.Parse("2006-01-02T15:04:05-0700", r.ModifiedDate); err == nil {
		li.ModifiedAt = &t
	}
	return li, true
}

// applyLocationTree recorre ZONA → BARRIO → CIUDAD → PROVINCIA → PAIS.
func applyLocationTree(dst *domain.Location, l *location) {
	var nodes []parse.LocNode
	for n := l; n != nil; n = n.Parent {
		nodes = append(nodes, parse.LocNode{ID: n.LocationID, Name: n.Name, Label: n.Label})
	}
	parse.ApplyLocationTree(dst, nodes)
}
