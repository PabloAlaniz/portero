package sqlitestore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestLibrary(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	area := 50.0
	a, b := withID(listing(1_000_000, 0, t0), "10000001"), withID(listing(800_000, 0, t0), "10000002")
	a.Features.TotalAreaM2 = &area
	a.Photos = []string{"https://img/1.jpg", "https://img/2.jpg"}
	age := 12
	a.Features.AgeYears = &age
	a.Publisher.Name = "Inmobiliaria Uno"
	a.Amenities = []string{"Pileta"}
	a.DetailLoaded = true
	run := func(key string, day int, ls ...domain.Listing) {
		at := t0.Add(time.Duration(day) * 24 * time.Hour)
		if err := s.StartRun(ctx, key, at); err != nil {
			t.Fatal(err)
		}
		for i := range ls {
			ls[i].ScrapedAt = at
		}
		if err := s.Write(ctx, ls...); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishRun(ctx, true, at); err != nil {
			t.Fatal(err)
		}
	}
	run("palermo", 0, a, b)
	a2 := a
	a2.Prices = []domain.Price{{Amount: 900_000, Currency: domain.CurrencyARS, Operation: domain.OperationRent}}
	run("palermo", 1, a2) // b no aparece
	run("retiro", 2, b)

	recent, err := s.RecentSearches(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || recent[0].Key != "retiro" || recent[1].Key != "palermo" || recent[1].Runs != 2 || recent[1].Listings != 1 {
		t.Fatalf("recientes: %+v", recent)
	}

	rows, err := s.SearchResults(ctx, "palermo")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("la última corrida de palermo tiene 1 aviso: %+v", rows)
	}
	r := rows[0]
	if r.ID != "zonaprop/10000001" || r.Price != 900_000 || r.FirstPrice != 1_000_000 || r.Photo != "https://img/1.jpg" || r.PricePerM2 != 18_000 {
		t.Errorf("fila: %+v", r)
	}
	items, err := s.SearchDashboard(ctx, "palermo")
	if err != nil || len(items) != 1 {
		t.Fatalf("tablero: %+v %v", items, err)
	}
	if it := items[0]; it.ID != "zonaprop/10000001" || it.FirstPrice != 1_000_000 || it.AgeYears == nil || *it.AgeYears != 12 ||
		it.Publisher != "Inmobiliaria Uno" || !it.DetailLoaded || len(it.Amenities) != 1 || it.Amenities[0] != "Pileta" {
		t.Errorf("ítem del tablero: %+v", it)
	}
	if none, err := s.SearchDashboard(ctx, "nada"); err != nil || none != nil {
		t.Errorf("tablero de búsqueda inexistente: %v %v", none, err)
	}
	// Una búsqueda frenada y retomada: dos corridas parciales después de la
	// última completa; se ve la unión.
	partial := func(day int, ls ...domain.Listing) {
		at := t0.Add(time.Duration(day) * 24 * time.Hour)
		_ = s.StartRun(ctx, "palermo", at)
		for i := range ls {
			ls[i].ScrapedAt = at
		}
		_ = s.Write(ctx, ls...)
		_, _ = s.FinishRun(ctx, false, at)
	}
	partial(3, withID(listing(500_000, 0, t0), "10000003"))
	partial(4, withID(listing(600_000, 0, t0), "10000004"))
	if rows, _ := s.SearchResults(ctx, "palermo"); len(rows) != 3 {
		t.Errorf("unión desde la última completa: %d", len(rows))
	}
	if none, err := s.SearchResults(ctx, "nada"); err != nil || none != nil {
		t.Errorf("búsqueda inexistente: %v %v", none, err)
	}

	l, hist, ok, err := s.ListingWithHistory(ctx, "zonaprop/10000001")
	if err != nil || !ok || l.ID != "10000001" || len(l.Photos) != 2 {
		t.Fatalf("ficha: %+v %v %v", l.ID, ok, err)
	}
	prices := 0
	for _, p := range hist {
		if p.Kind == "price" {
			prices++
		}
	}
	if prices != 2 {
		t.Errorf("historial: %+v", hist)
	}
	if _, _, ok, _ := s.ListingWithHistory(ctx, "x"); ok {
		t.Error("aviso inexistente")
	}
}

func TestPendingDetails(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	mod := func(l domain.Listing, at time.Time) domain.Listing { l.ModifiedAt = &at; return l }
	a := mod(withID(listing(1_000_000, 0, t0), "10000001"), t0.Add(-48*time.Hour))
	b := mod(withID(listing(2_000_000, 0, t0), "10000002"), t0.Add(-24*time.Hour))
	a.ScrapedAt, b.ScrapedAt = t0, t0
	_ = s.StartRun(ctx, "retiro", t0)
	if err := s.Write(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	_, _ = s.FinishRun(ctx, true, t0)

	ids := func() []string {
		ls, err := s.PendingDetails(ctx, "retiro")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range ls {
			out = append(out, l.ID)
		}
		return out
	}
	// Sin fichas: las dos, la modificada más recientemente primero.
	if got := ids(); len(got) != 2 || got[0] != "10000002" {
		t.Fatalf("pendientes: %v", got)
	}
	// Se lee la ficha de a (con descripción).
	ad := a
	ad.DetailLoaded, ad.Description, ad.ScrapedAt = true, "Al frente", t0.Add(time.Hour)
	if err := s.Write(ctx, ad); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 1 || got[0] != "10000002" {
		t.Fatalf("después de la ficha de a: %v", got)
	}
	// Una búsqueda repetida trae la tarjeta de a sin cambios: no pisa la ficha.
	a.ScrapedAt = t0.Add(2 * time.Hour)
	if err := s.Write(ctx, a); err != nil {
		t.Fatal(err)
	}
	if l, _, _, _ := s.ListingWithHistory(ctx, "zonaprop/10000001"); l.Description != "Al frente" {
		t.Errorf("la tarjeta pisó la ficha: %q", l.Description)
	}
	if got := ids(); len(got) != 1 {
		t.Fatalf("sin cambios no se vuelve a pedir: %v", got)
	}
	// a se modifica en la fuente después de leer su ficha: vuelve a estar pendiente.
	a = mod(a, t0.Add(3*time.Hour))
	a.ScrapedAt = t0.Add(4 * time.Hour)
	if err := s.Write(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 2 || got[0] != "10000002" {
		t.Fatalf("modificado: %v (primero los que nunca se leyeron)", got)
	}
}
