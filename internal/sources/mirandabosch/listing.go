package mirandabosch

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Los parsers de la fuente.
const (
	// ParserAPI lee el JSON de la API (búsquedas y avisos).
	ParserAPI = "mirandabosch-api"
	// ParserNextData lee los datos embebidos en la ficha de la web.
	ParserNextData = "mirandabosch-nextdata"
)

// buenosAires es el huso de las fechas del sitio, que vienen sin zona.
var buenosAires = time.FixedZone("ART", -3*60*60)

// text es un valor que la API manda como texto, como número o vacío.
type text string

// UnmarshalJSON acepta un texto, un número, un booleano o null; un objeto o
// una lista quedan vacíos.
func (t *text) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0, b[0] == 'n', b[0] == '{', b[0] == '[':
		*t = ""
	case b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = text(strings.TrimSpace(s))
	default:
		*t = text(b)
	}
	return nil
}

func (t text) float() (float64, bool) {
	f, err := strconv.ParseFloat(string(t), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// count lee una cantidad entera no negativa ("2", "2.00").
func (t text) count() (int, bool) {
	f, ok := t.float()
	if !ok || f < 0 || f > 10_000 || f != math.Trunc(f) {
		return 0, false
	}
	return int(f), true
}

// property es un aviso como lo manda la API: un item de una búsqueda o un
// aviso entero. La ficha de la web embebe el mismo objeto. Los datos de
// contacto del vendedor que también vienen ahí no se leen.
type property struct {
	ID             text   `json:"id"`
	ShowPrice      *bool  `json:"show_price"`
	Link           text   `json:"link"`
	Title          text   `json:"title"`
	Description    text   `json:"description"`
	LocationName   text   `json:"location_name"`
	LocationChain  []text `json:"location_chain"`
	RoundedAddress text   `json:"rounded_address"`
	Latitude       text   `json:"latitude"`
	Longitude      text   `json:"longitude"`
	Operation      struct {
		Code text `json:"code"`
		Name text `json:"name"`
	} `json:"operation"`
	ProductName text `json:"product_name"`
	Price       struct {
		Value    text `json:"value"`
		Currency text `json:"currency"`
	} `json:"price"`
	HighlightedPhotos     []photo     `json:"highlighted_photos"`
	Photos                []photo     `json:"photos"`
	HighlightedAttributes []attribute `json:"highlighted_attributes"`
	Attributes            []attribute `json:"attributes"`
	Services              []text      `json:"services"`
	Additionals           []text      `json:"additionals"`
	Ambients              []text      `json:"ambients"`
	Rooms                 text        `json:"rooms"`
	Bedrooms              text        `json:"bedrooms"`
	Restrooms             text        `json:"restrooms"`
	Status                text        `json:"status"`
	StatusName            text        `json:"status_name"`
	CreatedAt             text        `json:"created_at"`
	UpdatedAt             text        `json:"updated_at"`
}

type photo struct {
	Big    text `json:"big"`
	Medium text `json:"medium"`
	Small  text `json:"small"`
}

type attribute struct {
	Code          text `json:"code"`
	Title         text `json:"title"`
	ShortLabel    text `json:"short_label"`
	Value         text `json:"value"`
	ValueWithUnit text `json:"value_with_unit"`
	Unit          text `json:"unit"`
}

// searchResponse es la respuesta de /properties/search.
type searchResponse struct {
	Total *int        `json:"total"`
	Items *[]property `json:"items"`
}

// decodeSearch lee la respuesta de una búsqueda. Sin `total` o sin `items`
// no es una respuesta de búsqueda: ports.ErrNoData.
func decodeSearch(body []byte) (total int, items []property, err error) {
	var r searchResponse
	if json.Unmarshal(body, &r) != nil || r.Total == nil || r.Items == nil || *r.Total < 0 {
		return 0, nil, ports.ErrNoData
	}
	return *r.Total, *r.Items, nil
}

// decodeDetail lee un aviso entero: el JSON de la API o la ficha de la web,
// que lo trae embebido. Devuelve también el parser que lo leyó.
func decodeDetail(body []byte) (property, string, error) {
	var p property
	parser := ParserAPI
	raw := bytes.TrimSpace(body)
	if len(raw) == 0 || raw[0] != '{' {
		parser = ParserNextData
		var next struct {
			Props struct {
				PageProps struct {
					PropertyData json.RawMessage `json:"propertyData"`
				} `json:"pageProps"`
			} `json:"props"`
		}
		if json.Unmarshal(nextData(body), &next) != nil {
			return p, "", ports.ErrNoData
		}
		raw = next.Props.PageProps.PropertyData
	}
	if json.Unmarshal(raw, &p) != nil || !validID(string(p.ID)) {
		return p, "", ports.ErrNoData
	}
	return p, parser, nil
}

// nextData devuelve el JSON que Next.js embebe en la página, o nil.
func nextData(body []byte) []byte {
	i := bytes.Index(body, []byte(`id="__NEXT_DATA__"`))
	if i < 0 {
		return nil
	}
	rest := body[i:]
	start := bytes.IndexByte(rest, '>')
	end := bytes.Index(rest, []byte("</script>"))
	if start < 0 || end < start {
		return nil
	}
	return rest[start+1 : end]
}

// validID indica si id es un id de aviso del sitio: un número positivo.
func validID(id string) bool {
	return numberRe.MatchString(id) && id[0] != '0'
}

// listing traduce un aviso del sitio al del dominio de portero.
func (s *Source) listing(p property, parser string) domain.Listing {
	id := string(p.ID)
	out := domain.Listing{
		ID:           id,
		URL:          s.site.fromWeb(string(p.Link), id),
		Title:        string(p.Title),
		Description:  strings.TrimSpace(string(p.Description)),
		PropertyType: string(p.ProductName),
		PostingType:  domain.PostingProperty,
		Publisher:    domain.Publisher{Name: Name, URL: s.site.web},
		Status:       string(p.StatusName),
		Source:       ID,
		Parser:       parser,
	}
	if out.URL == "" {
		out.URL = s.site.api + "/properties/" + id
	}
	if out.Status == "" {
		out.Status = string(p.Status)
	}
	out.Reserved = strings.Contains(strings.ToLower(out.Status), "reserv")
	if amount, ok := p.Price.Value.float(); ok && amount > 0 && (p.ShowPrice == nil || *p.ShowPrice) {
		op := domain.ParseOperation(string(p.Operation.Code))
		if op == domain.OperationUnknown {
			op = domain.ParseOperation(string(p.Operation.Name))
		}
		out.Prices = []domain.Price{{Amount: amount, Currency: domain.ParseCurrency(string(p.Price.Currency)), Operation: op}}
	}
	applyAttributes(&out, p.HighlightedAttributes)
	applyAttributes(&out, p.Attributes)
	for _, c := range []struct {
		dst **int
		v   text
	}{{&out.Features.Rooms, p.Rooms}, {&out.Features.Bedrooms, p.Bedrooms}, {&out.Features.Bathrooms, p.Restrooms}} {
		if n, ok := c.v.count(); ok && n > 0 {
			*c.dst = &n
		}
	}
	out.Location = location(p)
	if lat, ok := p.Latitude.float(); ok {
		if lon, ok := p.Longitude.float(); ok {
			if g := (domain.GeoPoint{Lat: lat, Lon: lon}); g.Valid() {
				out.Geo = &g
			}
		}
	}
	out.Photos = s.photos(p)
	for _, group := range [][]text{p.Services, p.Additionals, p.Ambients} {
		for _, a := range group {
			if a != "" {
				out.Amenities = append(out.Amenities, string(a))
			}
		}
	}
	out.PublishedAt, out.ModifiedAt = siteTime(p.CreatedAt), siteTime(p.UpdatedAt)
	out.Summary = summary(out)
	return out
}

// applyAttributes pasa los atributos del aviso a las características. Los
// que portero no modela quedan en Extra con el nombre que les da el sitio.
func applyAttributes(l *domain.Listing, attrs []attribute) {
	f := &l.Features
	for _, a := range attrs {
		if a.Value == "" {
			continue
		}
		switch a.Code {
		case "superficie_total":
			setArea(&f.TotalAreaM2, a.Value)
		case "superficie_cubierta":
			setArea(&f.CoveredAreaM2, a.Value)
		case "cantidad_ambientes":
			setCount(&f.Rooms, a.Value)
		case "cantidad_dormitorios":
			setCount(&f.Bedrooms, a.Value)
		case "cantidad_banios":
			setCount(&f.Bathrooms, a.Value)
		case "cantidad_toilettes":
			setCount(&f.Toilets, a.Value)
		case "cantidad_cocheras":
			setCount(&f.Garages, a.Value)
		case "antiguedad":
			setCount(&f.AgeYears, a.Value)
		case "expensas":
			// La moneda viene en la unidad ("$") o delante del valor ("$ 796054").
			cur := domain.ParseCurrency(string(a.Unit))
			if symbol, _, ok := strings.Cut(string(a.ValueWithUnit), " "); ok && cur == domain.CurrencyUnknown {
				cur = domain.ParseCurrency(symbol)
			}
			if amount, ok := a.Value.float(); ok && amount > 0 && cur != domain.CurrencyUnknown {
				l.Expenses = &domain.Price{Amount: amount, Currency: cur}
			}
		case "fecha_expensa":
		default:
			name := a.Title
			if name == "" {
				name = a.ShortLabel
			}
			if name == "" {
				name = a.Code
			}
			value := a.ValueWithUnit
			if value == "" {
				value = a.Value
			}
			if name == "" {
				continue
			}
			if f.Extra == nil {
				f.Extra = map[string]string{}
			}
			f.Extra[string(name)] = string(value)
		}
	}
}

func setArea(dst **float64, v text) {
	if m2, ok := v.float(); ok && m2 > 0 {
		*dst = &m2
	}
}

func setCount(dst **int, v text) {
	if n, ok := v.count(); ok {
		*dst = &n
	}
}

// capitalFederal es el primer nivel de las ubicaciones de la ciudad.
const capitalFederal = "Capital Federal"

// location arma la ubicación. La cadena del sitio va de lo general a lo
// particular: ["Capital Federal", "Palermo", "Palermo Chico"] en la ciudad,
// ["GBA Norte", "San Isidro", "San Isidro", "Lomas de San Isidro"] afuera.
// Un item de búsqueda solo trae el último nombre.
func location(p property) domain.Location {
	loc := domain.Location{Address: string(p.RoundedAddress), Neighborhood: string(p.LocationName)}
	if loc.Address == "" {
		loc.Address = string(p.Title)
	}
	var chain []string
	for _, c := range p.LocationChain {
		if c != "" {
			chain = append(chain, string(c))
		}
	}
	if len(chain) == 0 {
		loc.Raw = loc.Neighborhood
		return loc
	}
	loc.Raw = strings.Join(chain, " > ")
	loc.Province = chain[0]
	rest := chain[1:]
	if chain[0] == capitalFederal {
		loc.City = capitalFederal
	} else if len(rest) > 0 {
		loc.City, rest = rest[0], rest[1:]
	}
	if len(rest) > 0 {
		loc.Neighborhood = rest[0]
		if last := rest[len(rest)-1]; last != loc.Neighborhood {
			loc.Zone = last
		}
	}
	return loc
}

// photos devuelve las fotos del aviso, en el tamaño más grande, sin
// repetidas y solo las que sirve el sitio.
func (s *Source) photos(p property) []string {
	list := p.Photos
	if len(list) == 0 {
		list = p.HighlightedPhotos
	}
	info := s.Info()
	seen := map[string]bool{}
	var out []string
	for _, ph := range list {
		u := string(ph.Big)
		if u == "" {
			u = string(ph.Medium)
		}
		if u == "" {
			u = string(ph.Small)
		}
		if seen[u] || !info.OwnsPhoto(u) {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

// siteTime lee una fecha del sitio ("2026-08-19 16:29:43", hora argentina).
func siteTime(v text) *time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", string(v), buenosAires)
	if err != nil || t.Year() < 1990 {
		return nil
	}
	return &t
}

// summary arma el resumen de una línea: "Departamentos · 40 m² · 2 amb.".
func summary(l domain.Listing) string {
	var parts []string
	if l.PropertyType != "" {
		parts = append(parts, l.PropertyType)
	}
	area := l.Features.TotalAreaM2
	if area == nil {
		area = l.Features.CoveredAreaM2
	}
	if area != nil {
		parts = append(parts, strconv.FormatFloat(*area, 'f', -1, 64)+" m²")
	}
	if l.Features.Rooms != nil {
		parts = append(parts, strconv.Itoa(*l.Features.Rooms)+" amb.")
	}
	return strings.Join(parts, " · ")
}
