package rotating

import (
	"context"
	"errors"
	"testing"

	"github.com/pabloalaniz/portero/internal/adapters/proxy"
	"github.com/pabloalaniz/portero/internal/ports"
)

type fake struct {
	proxy  string
	err    error
	calls  int
	closed bool
}

func (f *fake) Name() string { return "fake" }
func (f *fake) Close() error { f.closed = true; return nil }
func (f *fake) Fetch(_ context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &ports.FetchResponse{RequestedURL: r.URL, FinalURL: r.URL, StatusCode: 200, Body: []byte(f.proxy)}, nil
}

func TestRotatesOnBlockAndKeepsHealthyProxy(t *testing.T) {
	pool, _ := proxy.NewPool([]string{"http://a:1", "http://b:2", "http://c:3"}, 0)
	clients := map[string]*fake{
		"http://a:1": {proxy: "a", err: &ports.StatusError{URL: "u", StatusCode: 429}},
		"http://b:2": {proxy: "b", err: &ports.ChallengeError{URL: "u", StatusCode: 403, Provider: "cloudflare"}},
		"http://c:3": {proxy: "c"},
	}
	f := New("http", pool, func(p string) (ports.Fetcher, error) { return clients[p], nil }, Options{})
	ctx := context.Background()
	if _, err := f.Fetch(ctx, ports.FetchRequest{URL: "u"}); err == nil {
		t.Fatal("a está bloqueado")
	}
	if _, err := f.Fetch(ctx, ports.FetchRequest{URL: "u"}); !ports.IsChallenge(err) {
		t.Fatal("b devuelve challenge")
	}
	for range 3 {
		r, err := f.Fetch(ctx, ports.FetchRequest{URL: "u"})
		if err != nil || string(r.Body) != "c" {
			t.Fatalf("debería quedarse en c: %v %v", r, err)
		}
	}
	if clients["http://c:3"].calls != 3 || f.Name() != "http+proxies(3)" {
		t.Errorf("calls=%d name=%s", clients["http://c:3"].calls, f.Name())
	}
	f.Close()
	if !clients["http://a:1"].closed || !clients["http://c:3"].closed {
		t.Error("Close debe cerrar los fetchers creados")
	}
}

func TestNotFoundDoesNotRotate(t *testing.T) {
	pool, _ := proxy.NewPool([]string{"http://a:1", "http://b:2"}, 0)
	a := &fake{err: &ports.StatusError{URL: "u", StatusCode: 404}}
	f := New("http", pool, func(p string) (ports.Fetcher, error) { return a, nil }, Options{})
	f.Fetch(context.Background(), ports.FetchRequest{URL: "u"})
	if pool.Current() != "http://a:1" {
		t.Error("un 404 no es culpa del proxy")
	}
}

func TestNetworkErrorRotationIsOptional(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		pool, _ := proxy.NewPool([]string{"http://a:1", "http://b:2"}, 0)
		f := New("http", pool, func(p string) (ports.Fetcher, error) { return &fake{err: errors.New("connection refused")}, nil },
			Options{RotateOnNetworkError: rotate})
		f.Fetch(context.Background(), ports.FetchRequest{URL: "u"})
		if moved := pool.Current() == "http://b:2"; moved != rotate {
			t.Errorf("rotate=%v moved=%v", rotate, moved)
		}
	}
}

func TestFactoryErrorRotates(t *testing.T) {
	pool, _ := proxy.NewPool([]string{"http://a:1", "http://b:2"}, 0)
	f := New("x", pool, func(p string) (ports.Fetcher, error) {
		if p == "http://a:1" {
			return nil, errors.New("no arranca")
		}
		return &fake{proxy: "b"}, nil
	}, Options{})
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: "u"}); err == nil {
		t.Fatal("esperaba error")
	}
	if r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: "u"}); err != nil || string(r.Body) != "b" {
		t.Errorf("%v %v", r, err)
	}
}
