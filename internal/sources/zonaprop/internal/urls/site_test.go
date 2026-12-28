package urls

import (
	"net/url"
	"testing"
)

func TestListingID(t *testing.T) {
	for u, want := range map[string]string{
		"https://www.portal.test/propiedades/clasificado/alclapin-depto-48845214.html":           "48845214",
		"https://www.portal.test/propiedades/clasificado/alclapin-depto-48845214.html?n_src=x#f": "48845214",
		"/propiedades/clasificado/-48845214.html":                                                "48845214",
		// El id va al final de la ruta: en la query o el fragmento no cuenta.
		"https://www.portal.test/redir?x=-48845214.html":                 "",
		"https://www.portal.test/otra#x-48845214.html":                   "",
		"https://www.portal.test/x-48845214.html/otra":                   "",
		"https://www.portal.test/departamentos-alquiler-palermo.html":    "",
		"https://www.portal.test/propiedades/clasificado/depto-123.html": "",
	} {
		if got := ListingID(u); got != want {
			t.Errorf("ListingID(%q) = %q, want %q", u, got, want)
		}
	}
}

func TestIsDetailPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/propiedades/clasificado/alclapin-depto-48845214.html":              true,
		"/propiedades/clasificado/alclapin-2-amb.-exte.-aa.-48845214.html":   true,
		"/propiedades/clasificado/alclapin-duplex-en-palermo!-48845214.html": true,
		"/propiedades/emprendimiento/ememvein-torre-48845214.html":           true,
		"/propiedades/depto-48845214.html":                                   true,
		"/propiedades/clasificado/-48845214.html":                            true,
		"/propiedades/clasificado/caba%C3%B1a-48845214.html":                 true,
		"/redir/x-48845214.html":                                             false,
		"/propiedades/a/b/x-48845214.html":                                   false,
		"/propiedades/../x-48845214.html":                                    false,
		"/propiedades/x%2Fy-48845214.html":                                   false, // barra codificada
		"/propiedades/x%5Cy-48845214.html":                                   false,
		"/propiedades/x%0Ay-48845214.html":                                   false,
		"/propiedades/clasificado/depto-48845214.html/":                      false,
		"/departamentos-alquiler-palermo.html":                               false,
	} {
		u, err := url.Parse("https://www.portal.test" + p)
		if err != nil {
			t.Fatal(err)
		}
		if got := IsDetailPath(u); got != want {
			t.Errorf("IsDetailPath(%q) = %v, want %v", p, got, want)
		}
	}
}
