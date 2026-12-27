// Package detail implementa sourcekit.DetailParser para las fichas de Zonaprop.
// Fuentes, en orden: `const avisoInfo = {...}` (objeto JS, no JSON estricto),
// `const dataLayerInfo`, variables sueltas (mapLatOf/mapLngOf en base64,
// usersViews, antiquity) y, como respaldo, los bloques JSON-LD.
package detail

import (
	"encoding/json"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit/jsobject"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
)

// Parser es el adaptador.
type Parser struct{ BaseURL string }

var _ sourcekit.DetailParser = Parser{}

// New crea el parser.
func New(baseURL string) Parser { return Parser{BaseURL: baseURL} }

// Name implementa sourcekit.DetailParser.
func (Parser) Name() string { return "detail-avisoinfo" }

type loc struct {
	LocationID string `json:"locationId"`
	Name       string `json:"name"`
	Label      string `json:"label"`
	Parent     *loc   `json:"parent"`
}

type avisoInfo struct {
	IDAviso        string          `json:"idAviso"`
	URL            string          `json:"url"`
	PostingTitle   string          `json:"postingTitle"`
	GeneratedTitle string          `json:"generatedTitle"`
	PostingType    string          `json:"postingType"`
	Status         string          `json:"status"`
	Reserved       json.RawMessage `json:"reserved"`
	PricesData     []struct {
		OperationType struct {
			Name string `json:"name"`
		} `json:"operationType"`
		Prices []struct {
			IsoCode  string  `json:"isoCode"`
			Currency string  `json:"currency"`
			Amount   float64 `json:"amount"`
		} `json:"prices"`
	} `json:"pricesData"`
	Expenses        json.RawMessage                                     `json:"expenses"`
	GeneralFeatures map[string]map[string]struct{ Label, Value string } `json:"generalFeatures"`
	MainFeatures    map[string]struct{ Label, Value string }            `json:"mainFeatures"`
	Location        *loc                                                `json:"location"`
	Description     string                                              `json:"description"`
	Address         *struct{ Name string }                              `json:"address"`
	MapLat          string                                              `json:"mapLat"`
	MapLng          string                                              `json:"mapLng"`
	Publisher       *struct{ PublisherID, Name, URL, URLLogo string }   `json:"publisher"`
	Pictures        []struct {
		URL1200 string `json:"url1200x1200"`
		URL730  string `json:"url730x532"`
	} `json:"pictures"`
	RealEstateType  *struct{ Name string } `json:"realEstateType"`
	PublicationDate string                 `json:"publicationDateFormatted"`
}

// ParseDetail implementa sourcekit.DetailParser.
func (p Parser) ParseDetail(body []byte, pageURL string) (domain.Listing, error) {
	vars := map[string]string{}
	for _, v := range []string{"mapLatOf", "mapLngOf", "urlMapOf"} {
		if s, ok := jsobject.StringVar(body, v); ok {
			vars[v] = s
		}
	}
	li := domain.Listing{Source: urls.SourceID, Parser: p.Name(), DetailLoaded: true}
	found := false
	if raw, err := jsobject.Extract(body, "avisoInfo", vars); err == nil {
		var ai avisoInfo
		if err := json.Unmarshal(raw, &ai); err == nil && ai.IDAviso != "" {
			p.fromAvisoInfo(&li, ai)
			found = true
		}
	}
	if raw, err := jsobject.Extract(body, "dataLayerInfo", nil); err == nil {
		var dl map[string]any
		if json.Unmarshal(raw, &dl) == nil {
			if li.Location.City == "" {
				li.Location.City = str(dl["city"])
			}
			if li.Location.Province == "" {
				li.Location.Province = str(dl["province"])
			}
			if li.PropertyType == "" {
				li.PropertyType = listingTypeName(str(dl["propertyType"]))
			}
		}
	}
	if v, ok := jsobject.NumberVar(body, "usersViews"); ok {
		n := int(v)
		li.Views = &n
	}
	if s, ok := jsobject.StringVar(body, "antiquity"); ok {
		li.DaysOnline = parseDaysAgo(s)
	}
	if !found {
		if !p.fromJSONLD(&li, body) {
			return domain.Listing{}, ports.ErrNoData
		}
	}
	if li.ID == "" {
		li.ID = urls.ListingID(pageURL)
	}
	if li.URL == "" {
		li.URL = urls.Canonical(p.BaseURL, pageURL)
	}
	return li, li.Validate()
}

func (p Parser) fromAvisoInfo(li *domain.Listing, ai avisoInfo) {
	li.ID = ai.IDAviso
	li.URL = urls.Canonical(p.BaseURL, ai.URL)
	li.Title = strings.TrimSpace(html.UnescapeString(ai.PostingTitle))
	li.Summary = html.UnescapeString(ai.GeneratedTitle)
	li.PostingType = ai.PostingType
	li.Status = ai.Status
	li.Reserved = strings.Trim(string(ai.Reserved), `"`) == "true"
	li.Description = parse.HTMLToText(ai.Description)
	if ai.RealEstateType != nil {
		li.PropertyType = listingTypeName(ai.RealEstateType.Name)
	}
	for _, pd := range ai.PricesData {
		op := domain.ParseOperation(pd.OperationType.Name)
		for _, pr := range pd.Prices {
			cur := domain.ParseCurrency(pr.IsoCode)
			if cur == domain.CurrencyUnknown {
				cur = domain.ParseCurrency(pr.Currency)
			}
			li.Prices = append(li.Prices, domain.Price{Amount: pr.Amount, Currency: cur, Operation: op})
		}
	}
	if v, ok := parse.ParseNumber(strings.Trim(string(ai.Expenses), `"`)); ok && v > 0 {
		li.Expenses = &domain.Price{Amount: v, Currency: domain.CurrencyARS}
	}
	for id, f := range ai.MainFeatures {
		parse.ApplyFeature(&li.Features, id, f.Label, f.Value)
	}
	for _, group := range ai.GeneralFeatures {
		for _, f := range group {
			if f.Label == "" {
				continue
			}
			if f.Value != "" {
				parse.ApplyFeature(&li.Features, "", f.Label, f.Value)
			} else {
				li.Amenities = append(li.Amenities, f.Label)
			}
		}
	}
	sort.Strings(li.Amenities)
	if ai.Address != nil {
		li.Location.Address = strings.TrimSpace(ai.Address.Name)
	}
	var nodes []parse.LocNode
	for n := ai.Location; n != nil; n = n.Parent {
		nodes = append(nodes, parse.LocNode{ID: n.LocationID, Name: n.Name, Label: n.Label})
	}
	parse.ApplyLocationTree(&li.Location, nodes)
	if lat, ok1 := decodeCoord(ai.MapLat); ok1 {
		if lon, ok2 := decodeCoord(ai.MapLng); ok2 {
			g := domain.GeoPoint{Lat: lat, Lon: lon}
			if g.Valid() {
				li.Geo = &g
			}
		}
	}
	if ai.Publisher != nil {
		li.Publisher = domain.Publisher{
			ID: ai.Publisher.PublisherID, Name: ai.Publisher.Name,
			URL: urls.Canonical(p.BaseURL, ai.Publisher.URL), LogoURL: ai.Publisher.URLLogo,
		}
	}
	for _, pic := range ai.Pictures {
		u := pic.URL1200
		if u == "" {
			u = pic.URL730
		}
		if u != "" {
			li.Photos = append(li.Photos, parse.StripQuery(u))
		}
	}
	if t, err := time.Parse(time.RFC3339, ai.PublicationDate); err == nil {
		li.PublishedAt = &t
	}
}

// detailTypeNames traduce los nombres de tipo de la ficha a los del listado
// (el mismo realEstateTypeId se llama distinto en cada página): así un aviso
// leído solo desde su ficha entra en los mismos filtros.
var detailTypeNames = map[string]string{
	"Apartamento": "Departamentos", // realEstateTypeId 2 (fixture detail_48845214)
}

func listingTypeName(s string) string {
	if n, ok := detailTypeNames[s]; ok {
		return n
	}
	return s
}
