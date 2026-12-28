package checkpoint

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestFileRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, err := NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Load(ctx, "x"); ok || err != nil {
		t.Fatal("no debería existir")
	}
	st := domain.NewCrawlState(domain.SearchQuery{
		Operation: domain.OperationRent, Location: "palermo",
		Price: &domain.PriceRange{Min: 1, Max: 10, Currency: domain.CurrencyARS},
	})
	st.MarkSeen("123")
	st.Frontier[0].NextPage = 4
	key := "alquiler/palermo precio:1-10"
	if err := s.Save(ctx, key, st); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Load(ctx, key)
	if err != nil || !ok || !got.Seen["123"] || got.Frontier[0].NextPage != 4 || got.Frontier[0].Query.Price.Max != 10 {
		t.Errorf("%+v %v %v", got, ok, err)
	}
}

func TestFileEdgeCases(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, _ := NewFile(filepath.Join(dir, "sub", "dir")) // crea directorios anidados

	// claves con caracteres raros quedan dentro del directorio
	key := "../../etc/passwd venta?x=1"
	if err := s.Save(ctx, key, domain.CrawlState{}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 1 || strings.ContainsAny(entries[0].Name(), "/ ?=") || !strings.HasSuffix(entries[0].Name(), ".json") {
		t.Fatalf("archivo: %v", entries)
	}
	// Seen nil al guardar → mapa vacío utilizable al cargar
	st, ok, err := s.Load(ctx, key)
	if err != nil || !ok || st.Seen == nil {
		t.Fatalf("%+v %v %v", st, ok, err)
	}
	st.MarkSeen("1")

	// sobrescribir no deja temporales
	for range 3 {
		if err := s.Save(ctx, key, st); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ = os.ReadDir(s.Dir); len(entries) != 1 {
		t.Errorf("quedaron temporales: %v", entries)
	}

	// archivo corrupto
	os.WriteFile(s.path("roto"), []byte("{no es json"), 0o644)
	if _, _, err := s.Load(ctx, "roto"); err == nil || !strings.Contains(err.Error(), "corrupto") {
		t.Errorf("corrupto: %v", err)
	}

	// error de lectura distinto de "no existe" (un directorio con ese nombre)
	os.Mkdir(s.path("esdir"), 0o755)
	if _, _, err := s.Load(ctx, "esdir"); err == nil {
		t.Error("leer un directorio debería fallar")
	}
	// Save que no puede renombrar sobre un directorio
	if err := s.Save(ctx, "esdir", st); err == nil {
		t.Error("renombrar sobre un directorio debería fallar")
	}

	// contexto cancelado
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := s.Load(cctx, key); err == nil {
		t.Error("Load con ctx cancelado")
	}
	if err := s.Save(cctx, key, st); err == nil {
		t.Error("Save con ctx cancelado")
	}
}

func TestFileSaveFailsWhenDirIsGone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ck")
	s, _ := NewFile(dir)
	os.RemoveAll(dir)
	if err := s.Save(context.Background(), "k", domain.CrawlState{}); err == nil {
		t.Error("sin directorio debería fallar")
	}
	// NewFile sobre un archivo existente falla
	f := filepath.Join(t.TempDir(), "archivo")
	os.WriteFile(f, nil, 0o644)
	if _, err := NewFile(filepath.Join(f, "x")); err == nil {
		t.Error("NewFile debajo de un archivo debería fallar")
	}
}

func TestFileConcurrentSaves(t *testing.T) {
	s, _ := NewFile(t.TempDir())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st := domain.CrawlState{Seen: map[string]bool{strconv.Itoa(i): true}}
			if err := s.Save(context.Background(), "k", st); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if st, ok, err := s.Load(context.Background(), "k"); !ok || err != nil || len(st.Seen) != 1 {
		t.Errorf("%+v %v %v", st, ok, err)
	}
}

func TestMemoryStoreIsolatesCopies(t *testing.T) {
	ctx := context.Background()
	m := &Memory{}
	if _, ok, _ := m.Load(ctx, "k"); ok {
		t.Fatal("vacío")
	}
	st := domain.CrawlState{}
	st.Seen = map[string]bool{"a": true}
	m.Save(ctx, "k", st)
	st.Seen["b"] = true // mutar el original no afecta lo guardado
	got, ok, err := m.Load(ctx, "k")
	if !ok || err != nil || len(got.Seen) != 1 || m.Saves != 1 {
		t.Fatalf("%+v", got)
	}
	got.Seen["c"] = true // ni mutar lo cargado
	again, _, _ := m.Load(ctx, "k")
	if len(again.Seen) != 1 {
		t.Error("Load debe devolver una copia")
	}
	m.Save(ctx, "nil", domain.CrawlState{})
	if n, _, _ := m.Load(ctx, "nil"); n.Seen == nil {
		t.Error("Seen nil → mapa vacío")
	}
}
