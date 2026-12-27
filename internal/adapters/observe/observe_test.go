package observe_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/observe"
	"github.com/pabloalaniz/portero/internal/ports"
)

type stubFetcher struct {
	resp *ports.FetchResponse
	err  error
}

func (stubFetcher) Name() string { return "stub" }
func (stubFetcher) Close() error { return nil }
func (s stubFetcher) Fetch(context.Context, ports.FetchRequest) (*ports.FetchResponse, error) {
	return s.resp, s.err
}

func TestFetcherReportsStartAndEnd(t *testing.T) {
	var evs []observe.FetchEvent
	f := observe.Fetcher(stubFetcher{resp: &ports.FetchResponse{StatusCode: 200}}, func(e observe.FetchEvent) { evs = append(evs, e) })
	if f.Name() != "stub" {
		t.Error("debería delegar Name")
	}
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Done || evs[0].URL != "u" || !evs[1].Done || evs[1].Status != 200 {
		t.Errorf("%+v", evs)
	}
}

func TestFetcherReportsErrorStatus(t *testing.T) {
	for _, err := range []error{
		&ports.StatusError{URL: "u", StatusCode: 404},
		&ports.ChallengeError{URL: "u", StatusCode: 403},
	} {
		var last observe.FetchEvent
		f := observe.Fetcher(stubFetcher{err: err}, func(e observe.FetchEvent) { last = e })
		_, got := f.Fetch(context.Background(), ports.FetchRequest{URL: "u"})
		if !errors.Is(got, err) || last.Err == nil || last.Status == 0 {
			t.Errorf("%v: %+v", err, last)
		}
	}
}

type nopSleeper struct{ n int }

func (s *nopSleeper) Sleep(context.Context, time.Duration) error { s.n++; return nil }

func TestSleeperReportsPositiveWaits(t *testing.T) {
	var waits []time.Duration
	inner := &nopSleeper{}
	s := observe.Sleeper(inner, func(d time.Duration) { waits = append(waits, d) })
	_ = s.Sleep(context.Background(), 0)
	_ = s.Sleep(context.Background(), 5*time.Second)
	if inner.n != 2 || len(waits) != 1 || waits[0] != 5*time.Second {
		t.Errorf("inner=%d waits=%v", inner.n, waits)
	}
}
