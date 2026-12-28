package web_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/testutil"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

const portalSite = "https://www.portal.test"

func withContributions(t *testing.T) func(*web.Deps) {
	return func(d *web.Deps) {
		db := d.Listings.(*pgstore.DB)
		src, err := zonaprop.New(portalSite)
		if err != nil {
			t.Fatal(err)
		}
		c, err := usecase.NewContributions(db, db, usecase.Deps{
			Sources: sourcetest.Catalog{src}, Clock: timing.System{},
		}, usecase.DefaultContributionLimits)
		if err != nil {
			t.Fatal(err)
		}
		d.Contributions = c
	}
}

func apiDo(t *testing.T, srv, method, path, key string, body []byte, gz bool) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, srv+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func gzipLines(t *testing.T, lines []domain.ContributionLine) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	enc := json.NewEncoder(zw)
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestContributionsAPI(t *testing.T) {
	srv := newEnv(t, withContributions(t)).srv.URL

	// Sin clave: 401.
	if code, _ := apiDo(t, srv, "POST", "/api/v1/contributions", "", nil, false); code != http.StatusUnauthorized {
		t.Fatalf("sin clave: %d", code)
	}
	// Alta de clave anónima.
	code, b := apiDo(t, srv, "POST", "/api/v1/contributors", "", nil, false)
	if code != http.StatusCreated {
		t.Fatalf("alta: %d %s", code, b)
	}
	var reg struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(b, &reg); err != nil || reg.Key == "" {
		t.Fatalf("alta: %s", b)
	}

	// Aporte válido con la página 1 de Palermo como evidencia.
	u := portalSite + "/departamentos-alquiler-palermo.html"
	body := testutil.Fixture(t, testutil.ListingP1)
	src, err := zonaprop.New(portalSite)
	if err != nil {
		t.Fatal(err)
	}
	page, err := src.ParseListingPage(body, u)
	if err != nil {
		t.Fatal(err)
	}
	for i := range page.Listings {
		page.Listings[i].SearchURL = u
	}
	now := time.Now().UTC()
	meta := domain.ContributionMeta{SearchKey: "alquiler/departamentos/palermo", Command: "search", StartedAt: now}
	ev := domain.Evidence{URL: u, Kind: domain.EvidenceListingPage, SHA256: domain.HashBody(body), Body: body, FetchedAt: now}
	lines := []domain.ContributionLine{{Type: domain.LineMeta, Meta: &meta}, {Type: domain.LineEvidence, Evidence: &ev}}
	for i := range page.Listings {
		lines = append(lines, domain.ContributionLine{Type: domain.LineListing, Listing: &page.Listings[i]})
	}
	end := domain.ContributionEnd{Complete: false, Listings: len(page.Listings), Evidence: 1, FinishedAt: now}
	lines = append(lines, domain.ContributionLine{Type: domain.LineEnd, End: &end})

	code, b = apiDo(t, srv, "POST", "/api/v1/contributions", reg.Key, gzipLines(t, lines), true)
	if code != http.StatusOK {
		t.Fatalf("aporte: %d %s", code, b)
	}
	var rc domain.ContributionReceipt
	if err := json.Unmarshal(b, &rc); err != nil || rc.Status != domain.ContributionAccepted || rc.Listings != len(page.Listings) {
		t.Fatalf("recibo: %s", b)
	}
	// El aviso quedó en la base y se ve en la web pública.
	if code, _ := apiDo(t, srv, "GET", "/listings/"+page.Listings[0].Ref().String(), "", nil, false); code != http.StatusOK {
		t.Errorf("ficha del aviso aportado: %d", code)
	}

	// Truncado (sin end): 400.
	code, b = apiDo(t, srv, "POST", "/api/v1/contributions", reg.Key, gzipLines(t, lines[:len(lines)-1]), true)
	if code != http.StatusBadRequest {
		t.Errorf("truncado: %d %s", code, b)
	}
	// Estado de la clave.
	code, b = apiDo(t, srv, "GET", "/api/v1/contributors/me", reg.Key, nil, false)
	var me domain.Contributor
	if code != http.StatusOK || json.Unmarshal(b, &me) != nil || me.Accepted != 1 {
		t.Errorf("me: %d %s", code, b)
	}
}

func TestContributionsAPIDisabled(t *testing.T) {
	e := newEnv(t)
	if code, _ := apiDo(t, e.srv.URL, "POST", "/api/v1/contributors", "", nil, false); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Errorf("API desactivada debería no existir: %d", code)
	}
}

// Con el cupo de aportes simultáneos lleno, uno más recibe 503 (la CLI lo
// reintenta) en vez de sumar otro aporte grande a la memoria.
func TestContributionsAPIConcurrencyLimit(t *testing.T) {
	e := newEnv(t, withContributions(t))
	srv := e.srv.URL
	_, b := apiDo(t, srv, "POST", "/api/v1/contributors", "", nil, false)
	var reg struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(b, &reg); err != nil || reg.Key == "" {
		t.Fatalf("alta: %s", b)
	}

	release := web.FillContributionSlots(e.web)
	code, body := apiDo(t, srv, "POST", "/api/v1/contributions", reg.Key, []byte("{}\n"), false)
	if code != http.StatusServiceUnavailable || !strings.Contains(string(body), "otros aportes") {
		t.Fatalf("con el cupo lleno: %d %s", code, body)
	}
	// Sin clave no se llega a esperar cupo: 401 igual.
	if code, _ := apiDo(t, srv, "POST", "/api/v1/contributions", "", nil, false); code != http.StatusUnauthorized {
		t.Errorf("sin clave con el cupo lleno: %d", code)
	}
	release()
	// Con el cupo libre se procesa (y este cuerpo es inválido).
	if code, _ := apiDo(t, srv, "POST", "/api/v1/contributions", reg.Key, []byte("{}\n"), false); code != http.StatusBadRequest {
		t.Errorf("con el cupo libre: %d", code)
	}
}
