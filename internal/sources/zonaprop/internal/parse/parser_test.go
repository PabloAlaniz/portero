package parse_test

import (
	"errors"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcekit"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/dom"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/parse"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/preloaded"
	"github.com/pabloalaniz/portero/internal/testutil"
)

func TestChainUsesPrimaryThenFallback(t *testing.T) {
	c := sourcekit.Chain{Parsers: []sourcekit.ListingParser{preloaded.New(""), dom.New("")}}
	page, err := c.ParseListingPage(testutil.Fixture(t, testutil.ListingP1), "u")
	if err != nil || page.Parser != "preloaded-state" || len(page.Listings) != 30 {
		t.Fatalf("primario: %v %s %d", err, page.Parser, len(page.Listings))
	}
	_, err = c.ParseListingPage(testutil.Fixture(t, testutil.Challenge), "u")
	if !errors.Is(err, ports.ErrNoData) {
		t.Errorf("challenge: %v", err)
	}
}

type fakeParser struct {
	name string
	page domain.SearchResultPage
	err  error
}

func (f fakeParser) Name() string { return f.name }
func (f fakeParser) ParseListingPage([]byte, string) (domain.SearchResultPage, error) {
	return f.page, f.err
}

func TestChainFallbackOnEmpty(t *testing.T) {
	empty := fakeParser{name: "a", page: domain.SearchResultPage{Parser: "a"}}
	full := fakeParser{name: "b", page: domain.SearchResultPage{Parser: "b", Listings: []domain.Listing{{ID: "1"}}}}
	p, err := sourcekit.Chain{Parsers: []sourcekit.ListingParser{empty, full}}.ParseListingPage(nil, "u")
	if err != nil || p.Parser != "b" {
		t.Errorf("%v %s", err, p.Parser)
	}
	p, err = sourcekit.Chain{Parsers: []sourcekit.ListingParser{empty, fakeParser{name: "c", err: ports.ErrNoData}}}.ParseListingPage(nil, "u")
	if err != nil || p.Parser != "a" {
		t.Errorf("página vacía válida: %v %s", err, p.Parser)
	}
}

func TestHelpers(t *testing.T) {
	if v, ok := parse.ParseNumber("$ 1.100.000"); !ok || v != 1100000 {
		t.Error(v)
	}
	if v, _ := parse.ParseNumber("45,5 m²"); v != 45.5 {
		t.Error(v)
	}
	if p, ok := parse.ParsePriceText("USD 1.500"); !ok || p.Currency != domain.CurrencyUSD || p.Amount != 1500 {
		t.Error(p)
	}
	if _, ok := parse.ParsePriceText("Consultar precio"); ok {
		t.Error("consultar precio")
	}
	if parse.OperationFromURL("/casas-alquiler-temporal-x.html") != domain.OperationTempRent ||
		parse.PageFromURL("/x-pagina-7.html") != 7 || parse.PageFromURL("/x.html") != 1 {
		t.Error("url helpers")
	}
	if got := parse.HTMLToText("Hola<br>mundo &amp; <b>más</b>"); got != "Hola\nmundo & más" {
		t.Errorf("%q", got)
	}
}

func TestApplyLocationText(t *testing.T) {
	cases := []struct {
		raw                            string
		zone, neighborhood, city, prov string
	}{
		{"Palermo Hollywood, Palermo", "Palermo Hollywood", "Palermo", "Capital Federal", "Capital Federal"},
		{"Belgrano, Capital Federal", "", "Belgrano", "Capital Federal", "Capital Federal"},
		{"Munro, Vicente López", "", "Munro", "Vicente López", "GBA Norte"},
		{"Los Lagos, Nordelta", "Los Lagos", "Nordelta", "", ""},
		{"Tigre, GBA Norte", "", "", "Tigre", "GBA Norte"},
		{"Ramos Mejía, La Matanza", "", "Ramos Mejía", "La Matanza", "GBA Oeste"},
		{"Caballito", "", "Caballito", "Capital Federal", "Capital Federal"},
		{"", "", "", "", ""},
	}
	for _, c := range cases {
		var l domain.Location
		parse.ApplyLocationText(&l, c.raw)
		if l.Zone != c.zone || l.Neighborhood != c.neighborhood || l.City != c.city || l.Province != c.prov || l.Raw != c.raw {
			t.Errorf("%q => %+v", c.raw, l)
		}
	}
}

func TestApplyLocationTree(t *testing.T) {
	var caba, gba domain.Location
	parse.ApplyLocationTree(&caba, []parse.LocNode{{ID: "V1-D-1", Name: "Palermo Hollywood", Label: "ZONA"}, {ID: "V1-C-2", Name: "Palermo", Label: "BARRIO"}, {ID: "V1-B-6", Name: "Capital Federal", Label: "CIUDAD"}, {ID: "V1-A-1", Name: "Argentina", Label: "PAIS"}})
	if caba.Zone != "Palermo Hollywood" || caba.Neighborhood != "Palermo" || caba.City != "Capital Federal" || caba.Province != "Capital Federal" || len(caba.LocationIDs) != 4 {
		t.Errorf("CABA: %+v", caba)
	}
	parse.ApplyLocationTree(&gba, []parse.LocNode{{Name: "Los Lagos", Label: "SUBZONA"}, {Name: "Nordelta", Label: "ZONA"}, {Name: "Tigre", Label: "CIUDAD"}, {Name: "GBA Norte", Label: "PROVINCIA"}})
	if gba.Zone != "Los Lagos" || gba.Neighborhood != "Nordelta" || gba.City != "Tigre" || gba.Province != "GBA Norte" {
		t.Errorf("GBA: %+v", gba)
	}
	// Los nombres llegan a veces con espacios de más.
	var mza domain.Location
	parse.ApplyLocationTree(&mza, []parse.LocNode{{Name: " Godoy Cruz", Label: "CIUDAD"}, {Name: "Mendoza ", Label: "PROVINCIA"}})
	if mza.City != "Godoy Cruz" || mza.Province != "Mendoza" {
		t.Errorf("espacios: %+v", mza)
	}
}

type stubParser struct {
	name string
	ids  []string
	err  error
}

func (s stubParser) Name() string { return s.name }
func (s stubParser) ParseListingPage([]byte, string) (domain.SearchResultPage, error) {
	page := domain.SearchResultPage{Parser: s.name}
	for _, id := range s.ids {
		page.Listings = append(page.Listings, domain.Listing{Source: "zonaprop", ID: id})
	}
	return page, s.err
}

func TestChainMarksFallback(t *testing.T) {
	primary := stubParser{name: "principal", ids: []string{"1"}}
	backup := stubParser{name: "respaldo", ids: []string{"2"}}
	page, err := sourcekit.Chain{Parsers: []sourcekit.ListingParser{primary, backup}}.ParseListingPage(nil, "")
	if err != nil || page.Fallback || page.Parser != "principal" {
		t.Errorf("principal: %+v %v", page, err)
	}
	broken := stubParser{name: "principal", err: errors.New("sin estado")}
	page, err = sourcekit.Chain{Parsers: []sourcekit.ListingParser{broken, backup}}.ParseListingPage(nil, "")
	if err != nil || !page.Fallback || page.Parser != "respaldo" {
		t.Errorf("respaldo: %+v %v", page, err)
	}
}
