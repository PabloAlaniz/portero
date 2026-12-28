package usecase_test

import (
	"context"
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/checkpoint"
	"github.com/pabloalaniz/portero/internal/adapters/exporter"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// Tests de caracterización del crawl: fijan el comportamiento de los topes y
// de los caminos de error menos comunes antes de refactorizar Execute.

func TestCrawlStopsAtMaxListings(t *testing.T) {
	store := &checkpoint.Memory{}
	mem := &exporter.Memory{}
	stats, err := usecase.NewCrawl(deps(&funcFetcher{fn: fakeSite}, &sleeper{}), mem, store).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: true, ResumeKey: "k", MaxListings: 3})
	if err != nil || stats.Completed {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	// Página 1 se parte (no exporta); la primera sub-búsqueda trae 3 avisos
	// nuevos y alcanza el tope: se corta antes de pedir otra página.
	if stats.NewListings != 3 || len(mem.Listings) != 3 || stats.Pages != 2 || stats.Splits != 1 {
		t.Errorf("stats=%+v exportados=%d", stats, len(mem.Listings))
	}
	if st, ok, _ := store.Load(context.Background(), "k"); !ok || st.Completed || len(st.Frontier) == 0 {
		t.Errorf("debería dejar checkpoint para reanudar: %+v", st)
	}
}

func TestCrawlSkipsSubsearchWithoutData(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: []byte("no es json")}, nil
	}}
	stats, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(context.Background(), usecase.CrawlInput{Query: palermo})
	if err != nil || !stats.Completed || stats.Pages != 0 || len(f.calls) != 1 {
		t.Errorf("ErrNoData no se reintenta y saltea la búsqueda: stats=%+v err=%v calls=%d", stats, err, len(f.calls))
	}
}

func TestCrawlChallengeCounterResets(t *testing.T) {
	// Un challenge aislado (ya reintentado) no corta el crawl si la página
	// siguiente sale bien.
	f := &funcFetcher{fn: func(u string, call int) (*ports.FetchResponse, error) {
		if call <= 3 { // los 3 intentos de la primera vuelta
			return nil, &ports.ChallengeError{URL: u, StatusCode: 403}
		}
		return ok(u, domain.SearchResultPage{Listings: listings("10000001"), Paging: domain.Paging{TotalPages: 1}})
	}}
	stats, err := usecase.NewCrawl(deps(f, &sleeper{}), &exporter.Memory{}, nil).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, MaxConsecutiveChallenges: 2})
	if err != nil || !stats.Completed || stats.NewListings != 1 {
		t.Errorf("stats=%+v err=%v", stats, err)
	}
}

func TestCrawlEnrichesFirstNDetails(t *testing.T) {
	mem := &exporter.Memory{}
	_, err := usecase.NewCrawl(deps(&funcFetcher{fn: fakeSite}, &sleeper{}), mem, nil).Execute(context.Background(),
		usecase.CrawlInput{Query: palermo, MaxPagesPerSearch: 3, SplitByPrice: true, Details: 2})
	if err != nil {
		t.Fatal(err)
	}
	enriched := 0
	for _, l := range mem.Listings {
		if l.Description == "desde la ficha" {
			enriched++
		}
	}
	if enriched != 2 {
		t.Errorf("fichas visitadas=%d, want 2", enriched)
	}
}
