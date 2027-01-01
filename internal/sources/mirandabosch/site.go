package mirandabosch

import (
	"net/url"
	"regexp"
	"strings"
)

// El sitio tiene dos hosts: la web, donde están las fichas que ve un
// visitante, y la API pública de la que esa web saca los avisos.
const (
	webHost = "www.mirandabosch.com"
	apiHost = "sitemiddle.mirandabosch.com"

	searchPath = "/properties/search"
)

var (
	// webDetailRe es la ruta de una ficha de la web: un solo tramo que
	// termina en "_MB<id>".
	webDetailRe = regexp.MustCompile(`^/[^/]+_MB([1-9][0-9]{0,11})$`)
	// apiDetailRe es la ruta de un aviso en la API.
	apiDetailRe = regexp.MustCompile(`^/properties/([1-9][0-9]{0,11})$`)
)

// site resuelve a qué parte del sitio pertenece una URL. Contra el sitio
// real, la web y la API son hosts distintos; con otra URL base (un sitio de
// prueba) las dos viven en ese host.
type site struct {
	web  string // sin barra final
	api  string // sin barra final
	host string // host de un sitio de prueba, sin www
	real bool
}

func newSite(base, host string) site {
	if base == DefaultBaseURL {
		return site{web: base, api: "https://" + apiHost, real: true}
	}
	return site{web: base, api: base, host: hostKey(host)}
}

// page es una URL del sitio ya clasificada.
type page struct {
	web, api bool // de qué parte del sitio puede ser
	path     string
	query    url.Values
}

// parse clasifica rawURL, o devuelve false si no es del sitio. Una ruta
// relativa ("/…") es de la fuente.
func (s site) parse(rawURL string) (page, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.User != nil {
		return page{}, false
	}
	p := page{path: u.Path, query: u.Query()}
	switch host := hostKey(u.Hostname()); {
	case u.Host == "":
		if u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
			return page{}, false
		}
		p.web, p.api = true, true
	case u.Scheme != "https" && u.Scheme != "http":
		return page{}, false
	case !s.real:
		if host != s.host {
			return page{}, false
		}
		p.web, p.api = true, true
	case host == hostKey(webHost):
		p.web = true
	case host == apiHost:
		p.api = true
	default:
		return page{}, false
	}
	return p, true
}

// listingID devuelve el id si la página es una ficha: la de la web o la del
// aviso en la API.
func (p page) listingID() (string, bool) {
	if p.web {
		if m := webDetailRe.FindStringSubmatch(p.path); m != nil {
			return m[1], true
		}
	}
	if p.api {
		if m := apiDetailRe.FindStringSubmatch(p.path); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// detailURL arma la URL de la ficha p en el sitio configurado, sin query.
func (s site) detailURL(p page) string {
	base := s.api
	if p.web && webDetailRe.MatchString(p.path) {
		base = s.web
	}
	return base + (&url.URL{Path: p.path}).EscapedPath()
}

// fromWeb lleva una URL de la web real (los links que devuelve la API) al
// sitio configurado. Devuelve "" si no es una ficha de la web con ese id.
func (s site) fromWeb(link, id string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "https" || hostKey(u.Hostname()) != hostKey(webHost) {
		return ""
	}
	if m := webDetailRe.FindStringSubmatch(u.Path); m == nil || m[1] != id {
		return ""
	}
	return s.web + u.EscapedPath()
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
