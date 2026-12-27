package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func healthyListings(n int) []domain.Listing {
	ls := listings(func() []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = string(rune('1'+i%9)) + "0000000"
		}
		return ids
	}()...)
	for i := range ls {
		ls[i].Prices = []domain.Price{{Amount: 1000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}}
		ls[i].Location = domain.Location{Neighborhood: "Palermo"}
		ls[i].Photos = []string{"f.jpg"}
	}
	return ls
}

func doctorWith(page domain.SearchResultPage) (usecase.DoctorReport, error) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) { return ok(u, page) }}
	return usecase.NewDoctor(deps(f, &sleeper{})).Execute(context.Background(), usecase.DoctorInput{Query: palermo})
}

func TestDoctorHealthy(t *testing.T) {
	rep, err := doctorWith(domain.SearchResultPage{Listings: healthyListings(10), Paging: domain.Paging{Total: 10, TotalPages: 1}})
	if err != nil || !rep.Healthy || rep.Listings != 10 {
		t.Errorf("rep=%+v err=%v", rep, err)
	}
}

func TestDoctorDetectsMissingPrices(t *testing.T) {
	ls := healthyListings(10)
	for i := range 4 { // 60 % con precio: debajo del umbral de 70 %
		ls[i].Prices = nil
	}
	rep, err := doctorWith(domain.SearchResultPage{Listings: ls, Paging: domain.Paging{Total: 10, TotalPages: 1}})
	if !errors.Is(err, usecase.ErrDrift) || rep.Healthy {
		t.Fatalf("err=%v", err)
	}
	for _, c := range rep.Checks {
		if c.Name == "precio" && (c.OK || c.Detail != "6/10") {
			t.Errorf("check precio=%+v", c)
		}
	}
}

func TestDoctorFallbackIsDrift(t *testing.T) {
	_, err := doctorWith(domain.SearchResultPage{Listings: healthyListings(3), Paging: domain.Paging{Total: 3, TotalPages: 1}, Fallback: true})
	if !errors.Is(err, usecase.ErrDrift) {
		t.Errorf("err=%v", err)
	}
}

func TestDoctorParseErrorIsDrift(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return &ports.FetchResponse{RequestedURL: u, FinalURL: u, StatusCode: 200, Body: []byte("html nuevo")}, nil
	}}
	_, err := usecase.NewDoctor(deps(f, &sleeper{})).Execute(context.Background(), usecase.DoctorInput{Query: palermo})
	var pe *usecase.ParseError
	if !errors.Is(err, usecase.ErrDrift) || !errors.As(err, &pe) {
		t.Errorf("err=%v", err)
	}
}

func TestDoctorChallengeIsNotDrift(t *testing.T) {
	f := &funcFetcher{fn: func(u string, _ int) (*ports.FetchResponse, error) {
		return nil, &ports.ChallengeError{URL: u, StatusCode: 403}
	}}
	_, err := usecase.NewDoctor(deps(f, &sleeper{})).Execute(context.Background(), usecase.DoctorInput{Query: palermo})
	if errors.Is(err, usecase.ErrDrift) || !ports.IsChallenge(err) {
		t.Errorf("err=%v", err)
	}
}
