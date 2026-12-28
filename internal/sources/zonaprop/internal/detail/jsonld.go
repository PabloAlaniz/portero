package detail

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
)

var ldRe = regexp.MustCompile(`(?s)<script[^>]+type="application/ld\+json"[^>]*>(.*?)</script>`)

func (p Parser) fromJSONLD(li *domain.Listing, body []byte) bool {
	ok := false
	for _, m := range ldRe.FindAllSubmatch(body, -1) {
		var obj map[string]any
		if json.Unmarshal(bytes.TrimSpace(m[1]), &obj) != nil {
			continue
		}
		switch str(obj["@type"]) {
		case "WebSite", "Organization", "BreadcrumbList", "":
			continue
		}
		ok = true
		if li.Title == "" {
			li.Title = trimSiteSuffix(str(obj["name"]), p.BaseURL)
		}
		if li.Description == "" {
			li.Description = str(obj["description"])
		}
		switch img := obj["image"].(type) {
		case string:
			li.Photos = append(li.Photos, parse.StripQuery(img))
		case []any:
			for _, v := range img {
				if s := str(v); s != "" {
					li.Photos = append(li.Photos, parse.StripQuery(s))
				}
			}
		}
		if geo, okg := obj["geo"].(map[string]any); okg && li.Geo == nil {
			lat, _ := strconv.ParseFloat(str(geo["latitude"]), 64)
			lon, _ := strconv.ParseFloat(str(geo["longitude"]), 64)
			if g := (domain.GeoPoint{Lat: lat, Lon: lon}); g.Valid() {
				li.Geo = &g
			}
		}
	}
	return ok
}

func str(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

// trimSiteSuffix saca el " - <Sitio>" que Zonaprop agrega al nombre del aviso
// en el JSON-LD. El nombre del sitio sale del host de baseURL
// (https://www.ejemplo.com.ar → "ejemplo"), sin distinguir mayúsculas.
func trimSiteSuffix(name, baseURL string) string {
	site := siteLabel(baseURL)
	i := strings.LastIndex(name, " - ")
	if site == "" || i < 0 || !strings.EqualFold(name[i+len(" - "):], site) {
		return name
	}
	return name[:i]
}

// siteLabel devuelve la primera etiqueta del host sin "www.".
func siteLabel(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	label, _, _ := strings.Cut(host, ".")
	return label
}
