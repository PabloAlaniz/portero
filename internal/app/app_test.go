package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

func TestRegistry(t *testing.T) {
	want := []string{"browser", "http", "plain", "tls-client"}
	if got := strings.Join(FetcherNames(), ","); got != strings.Join(want, ",") {
		t.Errorf("fetchers=%s", got)
	}
	if _, err := NewFetcher(config.FetcherConfig{Name: "nope"}); err == nil {
		t.Error("fetcher desconocido debería fallar")
	}
}

type dummy struct{}

func (dummy) Name() string { return "dummy" }
func (dummy) Fetch(context.Context, ports.FetchRequest) (*ports.FetchResponse, error) {
	return nil, ports.ErrNoData
}
func (dummy) Close() error { return nil }

func TestRegisterNewFetcherWithoutTouchingUsecases(t *testing.T) {
	RegisterFetcher("dummy", "de prueba", func(config.FetcherConfig) (ports.Fetcher, error) { return dummy{}, nil })
	cfg := config.Default()
	cfg.Fetcher.Name = "dummy"
	a, err := New(cfg, NewLogger(os.Stderr, "error", "text"))
	if err != nil || a.Deps.Fetcher.Name() != "dummy" {
		t.Fatalf("%v", err)
	}
}

func TestExporterAppendCSV(t *testing.T) {
	cfg := config.Default()
	cfg.Fetcher.Name = "plain"
	cfg.Format = "csv"
	cfg.Out = filepath.Join(t.TempDir(), "out.csv")
	a, err := New(cfg, NewLogger(os.Stderr, "error", "text"))
	if err != nil {
		t.Fatal(err)
	}
	for i, app := range []bool{false, true} {
		e, err := a.Exporter("zonaprop", domain.OperationRent, app)
		if err != nil {
			t.Fatal(err)
		}
		_ = e.Write(context.Background(), domain.Listing{Source: "zonaprop", ID: string(rune('1' + i))})
		_ = e.Close()
	}
	b, _ := os.ReadFile(cfg.Out)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || strings.Count(string(b), "id,url") != 1 {
		t.Errorf("csv con append:\n%s", b)
	}
	cfg.Format = "json"
	a.Config = cfg
	if _, err := a.Exporter("", "", true); err == nil {
		t.Error("json no admite append")
	}
}

func TestExporterSQLiteViaRegistry(t *testing.T) {
	out := filepath.Join(t.TempDir(), "portero.db")
	for i := range 2 {
		e, err := NewExporter(context.Background(), "sqlite", ExportTarget{Out: out, Append: i == 1, Operation: domain.OperationRent})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Write(context.Background(), domain.Listing{Source: "zonaprop", ID: "1"}); err != nil {
			t.Fatal(err)
		}
		_ = e.Close()
	}
	if _, err := NewExporter(context.Background(), "sqlite", ExportTarget{Out: "-"}); err == nil {
		t.Error("sqlite a stdout debería fallar")
	}
	if !strings.Contains(strings.Join(ExporterNames(), ","), "sqlite") {
		t.Error("sqlite no registrado")
	}
}
