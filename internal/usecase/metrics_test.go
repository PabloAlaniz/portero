package usecase_test

import (
	"context"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func TestMetricsCountRetriesChallengesAndDetails(t *testing.T) {
	f := &funcFetcher{fn: func(u string, call int) (*ports.FetchResponse, error) {
		switch call {
		case 1:
			return nil, &ports.ChallengeError{URL: u, StatusCode: 403}
		case 2:
			return nil, &ports.StatusError{URL: u, StatusCode: 503}
		}
		return ok(u, domain.SearchResultPage{Listings: listings("10000001", "10000002"), Paging: domain.Paging{TotalPages: 1}})
	}}
	d := deps(f, &sleeper{})
	d.Metrics = &usecase.Metrics{}
	_, err := usecase.NewSearchListings(d, nil).Execute(context.Background(), usecase.SearchInput{Query: palermo, Details: 1})
	if err != nil {
		t.Fatal(err)
	}
	m := d.Metrics.Snapshot()
	want := usecase.RunMetrics{Requests: 4, Retries: 2, Challenges: 1, HTTPErrors: 1, Pages: 1, Listings: 2, Details: 1, Bytes: m.Bytes}
	if m != want {
		t.Errorf("métricas=%+v\nwant     %+v", m, want)
	}
}

func TestMetricsNilIsSafe(t *testing.T) {
	var m *usecase.Metrics
	if s := m.Snapshot(); s != (usecase.RunMetrics{}) {
		t.Errorf("%+v", s)
	}
	_, err := usecase.NewSearchListings(deps(&funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return ok(u, domain.SearchResultPage{Listings: listings("10000001")})
	}}, &sleeper{}), nil).Execute(context.Background(), usecase.SearchInput{Query: palermo})
	if err != nil {
		t.Fatal(err)
	}
}
