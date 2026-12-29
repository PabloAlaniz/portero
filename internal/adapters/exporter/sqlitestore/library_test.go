package sqlitestore

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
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

// Los conteos de fichas de una búsqueda y la cola de las más viejas aplican
// la misma regla que domain.DetailPolicy.Level: cada caso se clasifica con
// las dos.
func TestDetailCountsAndOldest(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ago := func(days int) *time.Time {
		at := now.Add(-time.Duration(days) * 24 * time.Hour)
		return &at
	}
	cases := []struct{ detailAt, modifiedAt *time.Time }{
		{nil, nil},         // 1: solo listado
		{nil, ago(1)},      // 2: solo listado, modificado
		{ago(1), nil},      // 3: ficha vigente
		{ago(1), ago(5)},   // 4: vigente, se modificó antes de leerla
		{ago(1), ago(1)},   // 5: vigente, modificada en el mismo instante
		{ago(5), ago(1)},   // 6: vencida, se modificó después
		{ago(29), nil},     // 7: vigente por poco
		{ago(31), nil},     // 8: vencida por antigüedad
		{ago(40), ago(50)}, // 9: vencida, la más vieja
	}
	_ = s.StartRun(ctx, "retiro", now)
	want := map[domain.DetailLevel]int{}
	for i, c := range cases {
		id := strconv.Itoa(i + 1)
		l := withID(listing(1_000_000, 0, now.Add(-time.Hour)), id)
		if err := s.Write(ctx, l); err != nil {
			t.Fatal(err)
		}
		var detailAt, modifiedAt any
		if c.detailAt != nil {
			detailAt = c.detailAt.Format(time.RFC3339)
		}
		if c.modifiedAt != nil {
			modifiedAt = c.modifiedAt.Format(time.RFC3339)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE listings SET detail_at=?, modified_at=? WHERE id=?`, detailAt, modifiedAt, "zonaprop/"+id); err != nil {
			t.Fatal(err)
		}
		want[domain.DefaultDetailPolicy.Level(c.detailAt, c.modifiedAt, now)]++
	}
	_, _ = s.FinishRun(ctx, true, now)

	recent, err := s.RecentSearches(ctx, 5)
	if err != nil || len(recent) != 1 {
		t.Fatalf("búsquedas: %+v %v", recent, err)
	}
	r := recent[0]
	if r.Active != len(cases) || r.DetailFresh != want[domain.DetailFresh] || r.DetailStale != want[domain.DetailStale] {
		t.Errorf("activos=%d vigentes=%d vencidas=%d, se esperaba %d, %d y %d",
			r.Active, r.DetailFresh, r.DetailStale, len(cases), want[domain.DetailFresh], want[domain.DetailStale])
	}
	if r.DetailPending() != want[domain.DetailCard]+want[domain.DetailStale] {
		t.Errorf("pendientes = %d", r.DetailPending())
	}

	oldest := func(limit int) []string {
		t.Helper()
		ls, err := s.OldestDetails(ctx, "retiro", limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range ls {
			out = append(out, l.ID)
		}
		return out
	}
	// Primero las que nunca se leyeron, después de la más vieja a la más nueva.
	if got := strings.Join(oldest(10), ","); got != "1,2,9,8,6" {
		t.Errorf("cola = %s", got)
	}
	if got := strings.Join(oldest(2), ","); got != "1,2" {
		t.Errorf("tope = %s", got)
	}
	// Una ficha que falló pasa al final según la fecha del intento.
	if err := s.MarkDetailTried(ctx, "zonaprop/1", now); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(oldest(10), ","); got != "2,9,8,6,1" {
		t.Errorf("cola después del intento = %s", got)
	}
	// Un aviso dado de baja no se cuenta ni se pide.
	if _, err := s.db.ExecContext(ctx, `UPDATE listings SET delisted_at=? WHERE id='zonaprop/2'`, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(oldest(10), ","); got != "9,8,6,1" {
		t.Errorf("cola sin la baja = %s", got)
	}
}

// La tarjeta de un listado conserva lo que dio la ficha, pero su precio
// también queda en el aviso guardado.
func TestCardKeepsDetailAndUpdatesPrice(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "portero.db"), domain.OperationRent)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	full := listing(1_000_000, 0, t0)
	full.DetailLoaded, full.Description = true, "Al frente"
	if err := s.Write(ctx, full); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, listing(1_200_000, 0, t0.Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	l, _, _, err := s.ListingWithHistory(ctx, "zonaprop/48845214")
	if err != nil {
		t.Fatal(err)
	}
	if l.Description != "Al frente" || !l.DetailLoaded {
		t.Errorf("la tarjeta borró la ficha: %+v", l)
	}
	if p, _ := l.MainPrice(domain.OperationRent); p.Amount != 1_200_000 {
		t.Errorf("precio guardado = %v", p.Amount)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM listings WHERE detail_at = ?`, t0.Format(time.RFC3339)); n != 1 {
		t.Error("la tarjeta movió la fecha de la ficha")
	}
}
