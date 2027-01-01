package mirandabosch

import (
	"net/url"
	"strconv"
	"strings"
)

// Las búsquedas de la web son /residencial/<slug> o /comercial/<slug>, y el
// slug es una lista de palabras separadas por guiones, en este orden:
//
//	<tipos>-<operación>-<ubicaciones>-de-N-dormitorios-de-N-ambientes-<precio>-dolar-orden-<orden>-pagina-N
//
// Este archivo lee ese slug y lo lleva a los filtros de la API.

const (
	webResidential = "/residencial"
	webCommercial  = "/comercial"
	// maxSlugWords es la cantidad de palabras del nombre más largo de las tablas.
	maxSlugWords = 8
)

// webTypes son los tipos de propiedad como los escribe la web, con su id.
var webTypes = map[string]int{
	"casas": 1, "departamentos": 2, "ph": 3, "countries-barrios-cerrados": 4,
	"quintas": 5, "terrenos-lotes": 6, "campos-chacras": 7,
	"galpones-depositos-edificios-industriales": 8, "locales-comerciales": 9,
	"negocios-fondos-comercio": 10, "oficinas": 11, "consultorios": 12,
	"cocheras": 13, "bovedas-nichos-parcelas": 14, "edificios-block": 15,
	"cama-nautica": 16,
}

// webOperations son las operaciones como las escribe la web.
var webOperations = map[string]string{
	"venta": "sale", "alquiler": "rent", "alquiler-temporal": "temporary_rent",
}

// webSorts son los órdenes como los escribe la web.
var webSorts = map[string]string{
	"precio-mas-bajo": "by_price_low", "precio-mas-alto": "by_price_high", "mas-recientes": "most_recent",
}

// longest busca en table el nombre más largo que empieza en words[i] y
// devuelve su valor y cuántas palabras ocupa (0 si no hay ninguno).
func longest[T any](words []string, i int, table map[string]T) (T, int) {
	for n := min(len(words)-i, maxSlugWords); n >= 1; n-- {
		if v, ok := table[strings.Join(words[i:i+n], "-")]; ok {
			return v, n
		}
	}
	var zero T
	return zero, 0
}

// webFilters lee la ruta de una búsqueda de la web.
func webFilters(path string) (url.Values, error) {
	var slug string
	v := url.Values{}
	switch {
	case path == webResidential || strings.HasPrefix(path, webResidential+"/"):
		slug = strings.TrimPrefix(path, webResidential)
	case path == webCommercial || strings.HasPrefix(path, webCommercial+"/"):
		slug = strings.TrimPrefix(path, webCommercial)
		v.Set(pCommercial, "true")
	default:
		return nil, invalid("%q no es una búsqueda (tienen la forma /residencial/… o /comercial/…)", path)
	}
	slug = strings.Trim(slug, "/")
	if slug == "" || strings.Contains(slug, "/") {
		return nil, invalid("%q no es una búsqueda con operación (p. ej. /residencial/venta-palermo)", path)
	}
	p := slugParser{words: strings.Split(slug, "-"), out: v}
	if err := p.parse(); err != nil {
		return nil, err
	}
	return cleanFilters(v)
}

type slugParser struct {
	words []string
	i     int
	out   url.Values
}

func (p *slugParser) add(key string, id int) {
	s := strconv.Itoa(id)
	if cur := p.out.Get(key); cur != "" {
		s = cur + "," + s
	}
	p.out.Set(key, s)
}

// number lee words[i] como un número positivo.
func (p *slugParser) number(i int) (string, bool) {
	if i >= len(p.words) || !numberRe.MatchString(p.words[i]) {
		return "", false
	}
	return p.words[i], true
}

func (p *slugParser) parse() error {
	for p.i < len(p.words) {
		if id, n := longest(p.words, p.i, webTypes); n > 0 {
			p.add(pType, id)
			p.i += n
			continue
		}
		break
	}
	op, n := longest(p.words, p.i, webOperations)
	if n == 0 {
		return invalid("la búsqueda no dice la operación (venta, alquiler o alquiler-temporal)")
	}
	p.out.Set(pOperation, op)
	p.i += n
	for p.i < len(p.words) {
		if err := p.filter(); err != nil {
			return err
		}
	}
	return nil
}

// filter lee el filtro que empieza en la palabra actual.
func (p *slugParser) filter() error {
	w := p.words[p.i]
	next, hasNext := p.number(p.i + 1)
	switch {
	case w == "ubicacion" && hasNext:
		id, _ := strconv.Atoi(next)
		p.add(pLocation, id)
		p.i += 2
	case w == "de":
		return p.counts()
	case w == "menos" && hasNext && p.word(p.i+2) == "dolar":
		p.out.Set(pPriceTo, next)
		p.i += 3
	case w == "mas" && hasNext && p.word(p.i+2) == "dolar":
		p.out.Set(pPriceFrom, next)
		p.i += 3
	case numberRe.MatchString(w) && hasNext && p.word(p.i+2) == "dolar":
		p.out.Set(pPriceFrom, w)
		p.out.Set(pPriceTo, next)
		p.i += 3
	case w == "orden":
		sort, n := longest(p.words, p.i+1, webSorts)
		if n == 0 {
			return invalid("orden desconocido en la URL")
		}
		p.out.Set(pSort, sort)
		p.i += 1 + n
	case w == "pagina" && hasNext:
		p.i += 2 // la página la pone la fuente
	default:
		id, n := longest(p.words, p.i, siteLocations)
		if n == 0 {
			return invalid("no reconozco %q en la URL: la fuente lee tipo, operación, ubicaciones de su tabla (o ubicacion-<id>), ambientes, dormitorios, precio y orden", strings.Join(p.words[p.i:], "-"))
		}
		p.add(pLocation, id)
		p.i += n
	}
	return nil
}

func (p *slugParser) word(i int) string {
	if i >= len(p.words) {
		return ""
	}
	return p.words[i]
}

// counts lee "de-2-3-ambientes" o "de-1-dormitorio".
func (p *slugParser) counts() error {
	j := p.i + 1
	var vals []string
	for ; j < len(p.words); j++ {
		if _, ok := p.number(j); !ok {
			break
		}
		vals = append(vals, p.words[j])
	}
	var key string
	switch p.word(j) {
	case "ambiente", "ambientes":
		key = pRooms
	case "dormitorio", "dormitorios":
		key = pBedrooms
	}
	if key == "" || len(vals) == 0 {
		return invalid("no reconozco %q en la URL", strings.Join(p.words[p.i:], "-"))
	}
	p.out.Set(key, strings.Join(vals, ","))
	p.i = j + 1
	return nil
}
