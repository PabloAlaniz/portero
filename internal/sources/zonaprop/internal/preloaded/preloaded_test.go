package preloaded

import (
	"errors"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop/internal/urls"
	"github.com/pabloalaniz/portero/internal/testutil"
)

const pageURL = "https://www.portal.test/departamentos-alquiler-palermo.html"

func TestParseListingPage(t *testing.T) {
	page, err := New("https://www.portal.test").ParseListingPage(testutil.Fixture(t, testutil.ListingP1), pageURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Listings) != 30 {
		t.Fatalf("avisos=%d, want 30", len(page.Listings))
	}
	if page.Paging.Total != 3392 || page.Paging.TotalPages != 114 || page.Paging.CurrentPage != 1 {
		t.Errorf("paging=%+v", page.Paging)
	}
	var l domain.Listing
	for _, x := range page.Listings {
		if x.ID == "48845214" {
			l = x
		}
	}
	if l.ID == "" {
		t.Fatal("no está el aviso 48845214")
	}
	p, ok := l.MainPrice(domain.OperationRent)
	if !ok || p.Amount != 1_100_000 || p.Currency != domain.CurrencyARS {
		t.Errorf("precio=%+v", p)
	}
	if l.Expenses == nil || l.Expenses.Amount != 300_000 {
		t.Errorf("expensas=%+v", l.Expenses)
	}
	f := l.Features
	if *f.TotalAreaM2 != 49 || *f.CoveredAreaM2 != 40 || *f.Rooms != 2 || *f.Bedrooms != 1 || *f.Bathrooms != 1 || *f.AgeYears != 4 {
		t.Errorf("features=%+v", f)
	}
	if f.Extra["Disposición"] != "Frente" {
		t.Errorf("extra=%v", f.Extra)
	}
	if l.Geo == nil || l.Geo.Lat > -34.577 || l.Geo.Lat < -34.578 {
		t.Errorf("geo=%+v", l.Geo)
	}
	if l.Location.Neighborhood != "Palermo" || l.Location.Zone != "Palermo Hollywood" || l.Location.City != "Capital Federal" {
		t.Errorf("location=%+v", l.Location)
	}
	if l.Publisher.Name != "GRUMAN PROPIEDADES" || len(l.Photos) == 0 || l.ModifiedAt == nil {
		t.Errorf("publisher/fotos/fecha: %+v", l)
	}
	if l.URL == "" || urls.ListingID(l.URL) != l.ID {
		t.Errorf("url=%q", l.URL)
	}
}

func TestParseRangeFixture(t *testing.T) {
	u := "https://www.portal.test/departamentos-alquiler-palermo-1000000-1200000-pesos-orden-precio-ascendente-pagina-2.html"
	page, err := New("").ParseListingPage(testutil.Fixture(t, testutil.ListingRange), u)
	if err != nil {
		t.Fatal(err)
	}
	if page.Paging.CurrentPage != 2 || len(page.Listings) == 0 {
		t.Fatalf("paging=%+v n=%d", page.Paging, len(page.Listings))
	}
	prev := 0.0
	for _, l := range page.Listings {
		p, ok := l.MainPrice(domain.OperationRent)
		if !ok || p.Currency != domain.CurrencyARS {
			continue
		}
		if p.Amount < prev {
			t.Errorf("no está ordenado por precio ascendente: %v < %v", p.Amount, prev)
		}
		prev = p.Amount
	}
}

func TestNoData(t *testing.T) {
	_, err := New("").ParseListingPage(testutil.Fixture(t, testutil.Challenge), pageURL)
	if !errors.Is(err, ports.ErrNoData) {
		t.Errorf("err=%v", err)
	}
}

func TestTitlesAreUnescaped(t *testing.T) {
	body := []byte(`<script>window.__PRELOADED_STATE__ = {"listStore":{"listPostings":[{"postingId":"12345678",
		"url":"/propiedades/clasificado/x-12345678.html","title":"Casa 260 m&sup2; en L&#039;Avenue","generatedTitle":"Casa &middot; 260m&sup2;"}],
		"paging":{"total":1,"totalPages":1,"currentPage":1}}};</script>`)
	page, err := New("https://www.portal.test").ParseListingPage(body, "u")
	if err != nil || len(page.Listings) != 1 {
		t.Fatalf("%v %+v", err, page)
	}
	if l := page.Listings[0]; l.Title != "Casa 260 m² en L'Avenue" || l.Summary != "Casa · 260m²" {
		t.Errorf("title=%q summary=%q", l.Title, l.Summary)
	}
}
