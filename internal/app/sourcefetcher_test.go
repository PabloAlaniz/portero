package app

import (
	"context"
	"testing"

	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// namedFetcher cuenta cuántos se abrieron y cerraron.
type namedFetcher struct {
	name   string
	closed *int
}

func (f namedFetcher) Name() string { return f.name }
func (f namedFetcher) Fetch(context.Context, ports.FetchRequest) (*ports.FetchResponse, error) {
	return &ports.FetchResponse{Body: []byte(f.name)}, nil
}
func (f namedFetcher) Close() error { *f.closed++; return nil }

// TestSourceFetcher: cada fuente se baja con su método, que se abre recién al
// usarlo; --fetcher manda para todas.
func TestSourceFetcher(t *testing.T) {
	cat, err := NewCatalog(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	f, err := newSourceFetcher(config.Default().Fetcher, cat)
	if err != nil {
		t.Fatal(err)
	}
	sf, ok := f.(*sourceFetcher)
	if !ok {
		t.Fatalf("%T", f)
	}
	closed := 0
	var opened []string
	_ = sf.opened[DefaultFetcher].Close()
	sf.opened[DefaultFetcher] = namedFetcher{DefaultFetcher, &closed}
	sf.open = func(name string) (ports.Fetcher, error) {
		opened = append(opened, name)
		return namedFetcher{name, &closed}, nil
	}
	get := func(u string) string {
		r, err := f.Fetch(context.Background(), ports.FetchRequest{URL: u})
		if err != nil {
			t.Fatal(err)
		}
		return string(r.Body)
	}
	if got := get("https://www.zonaprop.com.ar/x.html"); got != "http" || len(opened) != 0 || f.Name() != "http" {
		t.Errorf("zonaprop con %q (abiertos: %v)", got, opened)
	}
	for range 2 {
		if got := get("https://www.argenprop.com/departamentos/alquiler/recoleta"); got != "browser" {
			t.Errorf("argenprop con %q", got)
		}
	}
	if len(opened) != 1 || f.Name() != "browser+http" {
		t.Errorf("abiertos: %v, nombre %q", opened, f.Name())
	}
	if err := f.Close(); err != nil || closed != 2 {
		t.Errorf("cerrados: %d, %v", closed, err)
	}
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: "https://www.argenprop.com/"}); err == nil {
		t.Error("cerrado no tiene que volver a abrir Chrome")
	}

	cfg := config.Default().Fetcher
	cfg.Name = "plain"
	f, err = newSourceFetcher(cfg, cat)
	if err != nil {
		t.Fatal(err)
	}
	if _, perSource := f.(*sourceFetcher); perSource || f.Name() != "plain" {
		t.Errorf("--fetcher plain: %T %s", f, f.Name())
	}
}

func TestPrivateSourceIsNotShared(t *testing.T) {
	cfg := config.Default()
	cfg.Share, cfg.ContributeConfig = true, t.TempDir()+"/contribute.json"
	a, err := New(cfg, NewLogger(t.Output(), "error", "text"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if !a.Sharing() {
		t.Fatal("la corrida tendría que aportar")
	}
	for src, want := range map[domain.SourceID]bool{"argenprop": false, "zonaprop": true, "": true} {
		out := nopExporter{}
		if got := a.Share(out, src) != ports.ListingExporter(out); got != want {
			t.Errorf("%q: aporta=%v", src, got)
		}
	}
}

type nopExporter struct{}

func (nopExporter) Write(context.Context, ...domain.Listing) error { return nil }
func (nopExporter) Close() error                                   { return nil }
