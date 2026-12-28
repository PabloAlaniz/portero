package usecase_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/sources/zonaprop"
	"github.com/pabloalaniz/portero/internal/testutil"
	"github.com/pabloalaniz/portero/internal/usecase"
)

const contribSite = "https://www.portal.test"

// memContrib implementa ContributorRepo y ContributionRepo en memoria.
type memContrib struct {
	mu       sync.Mutex
	byHash   map[string]domain.Contributor
	records  []ports.ContributionRecord
	written  [][]domain.Listing
	nextID   int64
	disabled bool
}

func newMemContrib() *memContrib { return &memContrib{byHash: map[string]domain.Contributor{}} }

func (m *memContrib) CreateContributor(_ context.Context, keyHash string, at time.Time) (domain.Contributor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	c := domain.Contributor{ID: m.nextID, CreatedAt: at}
	m.byHash[keyHash] = c
	return c, nil
}

func (m *memContrib) ContributorByKey(_ context.Context, keyHash string) (domain.Contributor, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.byHash[keyHash]
	c.Disabled = m.disabled
	return c, ok, nil
}

func (m *memContrib) SaveContribution(_ context.Context, rec ports.ContributionRecord, ls []domain.Listing) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, rec)
	m.written = append(m.written, ls)
	return int64(len(m.records)), nil
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func newContributions(t *testing.T) (*usecase.Contributions, *memContrib) {
	t.Helper()
	m := newMemContrib()
	src, err := zonaprop.New(contribSite)
	if err != nil {
		t.Fatal(err)
	}
	d := usecase.Deps{
		Sources: sourcetest.Catalog{src},
		Clock:   fixedClock{time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)},
	}
	c, err := usecase.NewContributions(m, m, d, usecase.ContributionLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return c, m
}

// palermoPage devuelve la URL, el HTML y los avisos de la página 1 de Palermo.
func palermoPage(t *testing.T) (string, []byte, []domain.Listing) {
	t.Helper()
	u := contribSite + "/departamentos-alquiler-palermo.html"
	body := testutil.Fixture(t, testutil.ListingP1)
	src, err := zonaprop.New(contribSite)
	if err != nil {
		t.Fatal(err)
	}
	page, err := src.ParseListingPage(body, u)
	if err != nil {
		t.Fatal(err)
	}
	for i := range page.Listings {
		page.Listings[i].SearchURL = u // lo pone el loader al bajar la página
	}
	return u, body, page.Listings
}

// encode arma un aporte en JSONL.
func encode(t *testing.T, lines ...domain.ContributionLine) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			t.Fatal(err)
		}
	}
	return &buf
}

func contribution(meta domain.ContributionMeta, ls []domain.Listing, ev []domain.Evidence, complete bool) []domain.ContributionLine {
	out := []domain.ContributionLine{{Type: domain.LineMeta, Meta: &meta}}
	for i := range ev {
		out = append(out, domain.ContributionLine{Type: domain.LineEvidence, Evidence: &ev[i]})
	}
	for i := range ls {
		out = append(out, domain.ContributionLine{Type: domain.LineListing, Listing: &ls[i]})
	}
	end := domain.ContributionEnd{Complete: complete, Listings: len(ls), Evidence: len(ev)}
	return append(out, domain.ContributionLine{Type: domain.LineEnd, End: &end})
}

func TestContributionsRegisterAndAuthenticate(t *testing.T) {
	c, m := newContributions(t)
	ctx := context.Background()
	key, ct, err := c.Register(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, usecase.ContributorKeyPrefix) || len(key) < 40 {
		t.Fatalf("clave rara: %q", key)
	}
	if _, stored := m.byHash[key]; stored {
		t.Fatal("la clave no se guarda en claro")
	}
	got, err := c.Authenticate(ctx, key)
	if err != nil || got.ID != ct.ID {
		t.Fatalf("authenticate: %+v %v", got, err)
	}
	for _, bad := range []string{"", "ptc_otra", "sin-prefijo"} {
		if _, err := c.Authenticate(ctx, bad); !errors.Is(err, domain.ErrContributorUnknown) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	m.disabled = true
	if _, err := c.Authenticate(ctx, key); !errors.Is(err, domain.ErrContributorUnknown) {
		t.Errorf("deshabilitada: %v", err)
	}
}

func TestContributionsIngestAccepted(t *testing.T) {
	c, m := newContributions(t)
	u, body, ls := palermoPage(t)
	meta := domain.ContributionMeta{SearchKey: "alquiler/departamentos/palermo", Command: "search"}
	ev := []domain.Evidence{{URL: u, Kind: domain.EvidenceListingPage, SHA256: domain.HashBody(body), Body: body}}
	r, err := c.Ingest(context.Background(), domain.Contributor{ID: 7}, encode(t, contribution(meta, ls, ev, true)...))
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != domain.ContributionAccepted || r.Checked != len(ls) || r.Mismatched != 0 {
		t.Fatalf("receipt: %+v", r)
	}
	if len(m.written) != 1 || len(m.written[0]) != len(ls) {
		t.Fatalf("no escribió los avisos: %d", len(m.written))
	}
	if rec := m.records[0]; rec.ContributorID != 7 || !rec.End.Complete || rec.Meta.SearchKey != meta.SearchKey {
		t.Errorf("registro: %+v", rec)
	}
}

func TestContributionsIngestQuarantine(t *testing.T) {
	u, body, ls := palermoPage(t)
	meta := domain.ContributionMeta{SearchKey: "k"}
	good := []domain.Evidence{{URL: u, SHA256: domain.HashBody(body), Body: body}}

	t.Run("precios inventados", func(t *testing.T) {
		c, m := newContributions(t)
		forged := make([]domain.Listing, len(ls))
		copy(forged, ls)
		for i := range forged[:10] {
			forged[i].Prices = []domain.Price{{Amount: 1, Currency: domain.CurrencyUSD}}
		}
		r, err := c.Ingest(context.Background(), domain.Contributor{ID: 1}, encode(t, contribution(meta, forged, good, true)...))
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != domain.ContributionQuarantined || r.Mismatched != 10 {
			t.Fatalf("receipt: %+v", r)
		}
		if m.written[0] != nil {
			t.Error("un aporte en cuarentena no escribe avisos")
		}
	})

	t.Run("sin HTML", func(t *testing.T) {
		c, _ := newContributions(t)
		onlyHash := []domain.Evidence{{URL: u, SHA256: domain.HashBody(body)}}
		r, err := c.Ingest(context.Background(), domain.Contributor{ID: 1}, encode(t, contribution(meta, ls, onlyHash, true)...))
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != domain.ContributionQuarantined {
			t.Fatalf("receipt: %+v", r)
		}
	})
}

func TestContributionsIngestInvalid(t *testing.T) {
	u, body, ls := palermoPage(t)
	meta := domain.ContributionMeta{SearchKey: "k"}
	ev := []domain.Evidence{{URL: u, SHA256: domain.HashBody(body), Body: body}}
	full := contribution(meta, ls, ev, true)

	otherSite := make([]domain.Listing, 1)
	otherSite[0] = ls[0]
	otherSite[0].URL = "https://evil.example/propiedades/x-1.html"

	badHash := []domain.Evidence{{URL: u, SHA256: "00", Body: body}}

	cases := map[string][]domain.ContributionLine{
		"sin meta":          full[1:],
		"truncado":          full[:len(full)-1],
		"conteo distinto":   append(append([]domain.ContributionLine{}, full[:len(full)-2]...), full[len(full)-1]),
		"aviso de otro":     contribution(meta, otherSite, ev, false),
		"hash adulterado":   contribution(meta, ls, badHash, false),
		"después del end":   append(append([]domain.ContributionLine{}, full...), full[0]),
		"meta sin búsqueda": contribution(domain.ContributionMeta{}, ls, ev, false),
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			c, m := newContributions(t)
			_, err := c.Ingest(context.Background(), domain.Contributor{ID: 1}, encode(t, lines...))
			if !errors.Is(err, domain.ErrContributionInvalid) {
				t.Fatalf("err = %v", err)
			}
			if len(m.records) != 0 {
				t.Error("un aporte inválido no se registra")
			}
		})
	}
}
