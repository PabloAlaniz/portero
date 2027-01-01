package usecase_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/sources/sourcetest"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// policySource es la fuente de prueba con otra política.
type policySource struct {
	ports.Source
	p ports.SourcePolicy
}

func (s policySource) Policy() ports.SourcePolicy { return s.p }

// Una fuente puede partir en otra moneda y contestar 404 a un rango sin
// avisos: el crawl sigue con el resto. Un 404 a la búsqueda entera sí es un
// error.
func TestCrawlSplitCurrencyAndEmptyRange(t *testing.T) {
	run := func(p ports.SourcePolicy, rootFails bool) (usecase.CrawlStats, []string, error) {
		f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
			switch {
			case !strings.Contains(u, "-dolar"):
				if rootFails {
					return nil, &ports.StatusError{URL: u, StatusCode: 404}
				}
				return ok(u, domain.SearchResultPage{Listings: listings("10000001"), Paging: domain.Paging{Total: 99, TotalPages: 9}})
			case strings.Contains(u, "-1-"):
				return ok(u, domain.SearchResultPage{Listings: listings("10000001", "10000002"), Paging: domain.Paging{Total: 2, TotalPages: 1}})
			}
			return nil, &ports.StatusError{URL: u, StatusCode: 404}
		}}
		d := deps(f, &sleeper{})
		d.Sources = sourcetest.Catalog{policySource{newFakeSource(jsonParser{}, detailParser{}), p}}
		st, err := usecase.NewCrawl(d, &exporter.Memory{}, nil).Execute(context.Background(), usecase.CrawlInput{Query: palermo, SplitByPrice: true})
		return st, f.calls, err
	}
	p := ports.SourcePolicy{PageSize: 20, MaxPagesPerSearch: 3, PriceSplit: true, SplitCurrency: domain.CurrencyUSD, NotFoundIsEmpty: true}
	st, calls, err := run(p, false)
	if err != nil || !st.Completed || st.Truncated != 0 || st.NewListings != 2 || len(calls) != 3 {
		t.Errorf("%+v, %v, %v", st, err, calls)
	}
	if _, _, err := run(p, true); err == nil {
		t.Error("un 404 de la búsqueda entera es un error")
	}
	p.NotFoundIsEmpty = false
	if _, _, err := run(p, false); err == nil {
		t.Error("sin NotFoundIsEmpty, un 404 corta")
	}
}

// El servidor tampoco acepta avisos de una fuente que no se aporta.
func TestContributionsRejectPrivateSource(t *testing.T) {
	m := newMemContrib()
	d := usecase.Deps{Clock: clock{}, Sources: sourcetest.Catalog{policySource{newFakeSource(jsonParser{}, detailParser{}), ports.SourcePolicy{PageSize: 20, Private: true}}}}
	c, err := usecase.NewContributions(m, m, d, usecase.ContributionLimits{})
	if err != nil {
		t.Fatal(err)
	}
	lines := contribution(domain.ContributionMeta{SearchKey: "k"}, listings("10000001"), nil, false)
	if _, err := c.Ingest(context.Background(), domain.Contributor{ID: 1}, encode(t, lines...)); err == nil || len(m.records) != 0 || !strings.Contains(err.Error(), "no se aportan") {
		t.Errorf("err = %v", err)
	}
}

// Un crawl completo usa el orden estable de la fuente; con un tope, el pedido.
func TestCrawlStableSort(t *testing.T) {
	for maxPages, want := range map[int]string{0: "orden-publicado-descendente", 1: "orden-precio-ascendente"} {
		f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
			return ok(u, domain.SearchResultPage{Listings: listings("10000001"), Paging: domain.Paging{Total: 1, TotalPages: 1}})
		}}
		d := deps(f, &sleeper{})
		p := ports.SourcePolicy{PageSize: 20, StableSort: domain.SortNewest}
		d.Sources = sourcetest.Catalog{policySource{newFakeSource(jsonParser{}, detailParser{}), p}}
		if _, err := usecase.NewCrawl(d, &exporter.Memory{}, nil).Execute(context.Background(), usecase.CrawlInput{Query: palermo, MaxPages: maxPages}); err != nil {
			t.Fatal(err)
		}
		if len(f.calls) != 1 || !strings.Contains(f.calls[0], want) {
			t.Errorf("tope %d: %v, quería %s", maxPages, f.calls, want)
		}
	}
}
