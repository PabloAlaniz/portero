package mercadolibre

import (
	"net/url"
	"strings"

	"github.com/pabloalaniz/mercadolibre-scraper/go/inmuebles"
)

// site traduce URLs entre el sitio real, que es el que conoce la librería, y
// la URL base configurada. Contra el sitio real no cambia nada; contra un
// sitio de prueba, todas las páginas viven en su host.
type site struct {
	base string // sin barra final
	host string // host de base, sin www
	real bool   // base es el sitio real
}

func newSite(base, host string) site {
	return site{base: base, host: hostKey(host), real: base == DefaultBaseURL}
}

// toSite devuelve la URL del sitio real que corresponde a rawURL, o "" si
// rawURL no es de la fuente. Una ruta relativa ("/…") es de la fuente.
func (s site) toSite(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch {
	case u.Host == "":
		if u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
			return ""
		}
	case s.real:
		if !inmuebles.IsSiteURL(raw) {
			return ""
		}
		return raw
	case hostKey(u.Host) != s.host:
		return ""
	}
	return DefaultBaseURL + u.EscapedPath()
}

// fromSite lleva una URL del sitio real a la URL base configurada.
func (s site) fromSite(siteURL string) string {
	if s.real || siteURL == "" {
		return siteURL
	}
	u, err := url.Parse(siteURL)
	if err != nil {
		return ""
	}
	return s.base + u.EscapedPath()
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
