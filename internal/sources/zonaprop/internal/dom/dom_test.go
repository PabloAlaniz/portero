package dom

import (
	"errors"
	"regexp"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/testutil"
)

// stripState quita el JSON embebido para simular que el sitio dejó de mandarlo.
func stripState(b []byte) []byte {
	re := regexp.MustCompile(`(?s)<script[^>]*id="preloadedData"[^>]*>.*?</script>`)
	return re.ReplaceAll(b, nil)
}

func TestParseWithoutPreloadedState(t *testing.T) {
	body := stripState(testutil.Fixture(t, testutil.ListingP1))
	if regexp.MustCompile(`__PRELOADED_STATE__`).Match(body) {
		t.Fatal("no se pudo quitar el estado")
	}
	u := "https://www.portal.test/departamentos-alquiler-palermo-pagina-3.html"
	page, err := New("https://www.portal.test").ParseListingPage(body, u)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Listings) != 30 || page.Paging.Total != 3392 || page.Paging.TotalPages != 114 || page.Paging.CurrentPage != 3 {
		t.Fatalf("n=%d paging=%+v", len(page.Listings), page.Paging)
	}
	l := page.Listings[0]
	if l.ID != "48845214" {
		t.Fatalf("id=%s", l.ID)
	}
	p, _ := l.MainPrice("")
	if p.Amount != 1_100_000 || p.Currency != domain.CurrencyARS || p.Operation != domain.OperationRent {
		t.Errorf("precio=%+v", p)
	}
	if l.Expenses == nil || l.Expenses.Amount != 300_000 {
		t.Errorf("expensas=%+v", l.Expenses)
	}
	if *l.Features.TotalAreaM2 != 49 || *l.Features.Rooms != 2 || *l.Features.Bedrooms != 1 || *l.Features.Bathrooms != 1 {
		t.Errorf("features=%+v", l.Features)
	}
	if l.Location.Address != "Guatemala 5820 - Caba." || l.Location.Raw != "Palermo Hollywood, Palermo" {
		t.Errorf("location=%+v", l.Location)
	}
	if l.URL == "" || l.Description == "" || len(l.Photos) == 0 || l.Publisher.LogoURL == "" {
		t.Errorf("campos vacíos: %+v", l)
	}
}

func TestFeatureTokens(t *testing.T) {
	var f domain.Features
	for _, tok := range []string{"1.200 m² tot.", "45 m² cub.", "3 amb.", "2 dorm.", "2 baños", "1 toilette", "1 coch.", "basura"} {
		applyFeatureToken(&f, tok)
	}
	if *f.TotalAreaM2 != 1200 || *f.CoveredAreaM2 != 45 || *f.Rooms != 3 || *f.Bedrooms != 2 || *f.Bathrooms != 2 || *f.Toilets != 1 || *f.Garages != 1 {
		t.Errorf("%+v", f)
	}
}

func TestNoCards(t *testing.T) {
	if _, err := New("").ParseListingPage([]byte("<html><h1>nada</h1></html>"), "u"); !errors.Is(err, ports.ErrNoData) {
		t.Error(err)
	}
}
