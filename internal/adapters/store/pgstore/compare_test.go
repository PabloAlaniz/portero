package pgstore

import (
	"context"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

var center = domain.GeoPoint{Lat: -34.6, Lon: -58.4}

// north es el punto a m metros al norte del centro.
func north(m float64) *domain.GeoPoint {
	return &domain.GeoPoint{Lat: center.Lat + m/111_195, Lon: center.Lon}
}

type seed struct {
	id     string
	geo    *domain.GeoPoint
	typ    string
	op     domain.Operation
	rooms  int
	area   float64
	price  float64
	search string
}

func (s seed) listing(at time.Time) domain.Listing {
	area, rooms := s.area, s.rooms
	typ, op := s.typ, s.op
	if typ == "" {
		typ = "Departamentos"
	}
	if op == "" {
		op = domain.OperationSale
	}
	return domain.Listing{
		Source: "zonaprop",
		ID:     s.id, URL: "https://x/-" + s.id + ".html", Title: "Aviso " + s.id, PropertyType: typ, PostingType: "PROPERTY",
		Prices:   []domain.Price{{Amount: s.price, Currency: domain.CurrencyUSD, Operation: op}},
		Expenses: &domain.Price{Amount: 100_000, Currency: domain.CurrencyARS},
		Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms},
		Location: domain.Location{Neighborhood: "Palermo"}, Geo: s.geo, SearchURL: s.search, ScrapedAt: at,
	}
}

func seedZone(t *testing.T, d *DB, at time.Time) {
	t.Helper()
	seeds := []seed{
		{id: "20000000", geo: &center, rooms: 2, area: 60, price: 150_000, search: "https://x/busqueda"}, // el comparado
		{id: "20000001", geo: north(500), rooms: 2, area: 60, price: 120_000},
		{id: "20000002", geo: north(1900), rooms: 3, area: 70, price: 160_000},
		{id: "20000003", geo: north(2500), rooms: 2, area: 60, price: 100_000},                    // lejos
		{id: "20000004", geo: north(300), rooms: 5, area: 60, price: 100_000},                     // ambientes
		{id: "20000005", geo: north(400), rooms: 2, area: 120, price: 100_000},                    // superficie
		{id: "20000006", geo: north(600), typ: "PH", rooms: 2, area: 60, price: 100_000},          // tipo
		{id: "20000007", geo: north(700), op: domain.OperationRent, rooms: 2, area: 60, price: 1}, // operación
		{id: "20000008", rooms: 2, area: 60, price: 100_000},                                      // sin mapa
		{id: "20000009", geo: north(1000), rooms: 2, area: 60, price: 130_000},                    // dado de baja
	}
	for _, s := range seeds {
		l := s.listing(at)
		op := domain.OperationSale
		if s.op != "" {
			op = s.op
		}
		if err := d.Exporter(op).Write(context.Background(), l); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Pool().Exec(context.Background(), `UPDATE listings SET delisted_at = $1 WHERE id = 'zonaprop/20000009'`, at); err != nil {
		t.Fatal(err)
	}
}

func ids(cs []domain.Comparable) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Row.ID
	}
	return out
}

func compareTarget(t *testing.T, d *DB) domain.CompareTarget {
	t.Helper()
	l, row, _, ok, err := d.ListingDetail(context.Background(), "zonaprop/20000000")
	if err != nil || !ok {
		t.Fatalf("aviso: %v %v", ok, err)
	}
	tg, err := domain.NewCompareTarget(l, row)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func TestNearby(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	tg := compareTarget(t, d)

	got, err := d.Nearby(ctx, tg, domain.DefaultCompareCriteria(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"zonaprop/20000001", "zonaprop/20000002"}; !slices.Equal(ids(got), want) {
		t.Fatalf("competidores = %v, want %v", ids(got), want)
	}
	if math.Abs(got[0].DistanceM-500) > 2 || math.Abs(got[1].DistanceM-1900) > 5 {
		t.Errorf("distancias = %.1f, %.1f", got[0].DistanceM, got[1].DistanceM)
	}
	if got[0].Row.PricePerM2 != 2000 {
		t.Errorf("precio/m² = %v", got[0].Row.PricePerM2)
	}

	wide := domain.CompareCriteria{RadiusM: 3000, RoomsDelta: -1, AnyType: true, IncludeDelisted: true}
	got, err = d.Nearby(ctx, tg, wide, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"zonaprop/20000004", "zonaprop/20000005", "zonaprop/20000001", "zonaprop/20000006", "zonaprop/20000009", "zonaprop/20000002", "zonaprop/20000003"}
	if !slices.Equal(ids(got), want) {
		t.Errorf("sin filtros = %v, want %v", ids(got), want)
	}
	if got, _ := d.Nearby(ctx, tg, wide, 2); len(got) != 2 {
		t.Errorf("límite: %d", len(got))
	}
}

func TestComparisonsAndMembers(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	u, err := d.CreateUser(ctx, domain.User{Email: "ana@x.com", Role: domain.RoleUser, CreatedAt: at}, "x")
	if err != nil {
		t.Fatal(err)
	}
	crit := domain.DefaultCompareCriteria()
	id, err := d.CreateComparison(ctx, domain.Comparison{UserID: u.ID, TargetID: "zonaprop/20000000", Criteria: crit, CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := d.AddMembers(ctx, id, []string{"zonaprop/20000001", "zonaprop/20000002", "zonaprop/20000009"}, at); err != nil || n != 3 {
		t.Fatalf("AddMembers = %d, %v", n, err)
	}
	if n, _ := d.AddMembers(ctx, id, []string{"zonaprop/20000001"}, at); n != 0 {
		t.Errorf("repetido sumó %d", n)
	}
	c, ok, err := d.Comparison(ctx, u.ID, id)
	if err != nil || !ok || c.Members != 3 || c.Criteria != crit || c.TargetTitle != "Aviso 20000000" ||
		!c.NextRefreshAt.Equal(at.Add(24*time.Hour)) {
		t.Fatalf("comparación = %+v %v %v", c, ok, err)
	}
	if _, ok, _ := d.Comparison(ctx, u.ID+1, id); ok {
		t.Error("la comparación de otro usuario no debería verse")
	}
	if list, _ := d.UserComparisons(ctx, u.ID); len(list) != 1 {
		t.Errorf("lista = %d", len(list))
	}
	members, err := d.MemberRows(ctx, id, center)
	if err != nil || !slices.Equal(ids(members), []string{"zonaprop/20000001", "zonaprop/20000009", "zonaprop/20000002"}) {
		t.Fatalf("miembros = %v %v", ids(members), err)
	}
	if members[1].Row.DelistedAt == nil {
		t.Error("el dado de baja sigue en el grupo, marcado")
	}

	followed, err := d.FollowedListingIDs(ctx)
	if err != nil || !followed["zonaprop/20000000"] || !followed["zonaprop/20000001"] || followed["zonaprop/20000003"] {
		t.Errorf("seguidos = %v %v", followed, err)
	}

	if due, _ := d.DueComparisons(ctx, at.Add(time.Hour)); len(due) != 0 {
		t.Errorf("todavía no vence: %d", len(due))
	}
	if due, _ := d.DueComparisons(ctx, at.Add(25*time.Hour)); len(due) != 1 {
		t.Errorf("vencidas: %d", len(due))
	}
	if err := d.MarkRefreshed(ctx, id, at.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := d.Comparison(ctx, 0, id); !c.NextRefreshAt.Equal(at.Add(49*time.Hour)) || c.LastRefreshedAt == nil {
		t.Errorf("agenda = %+v", c)
	}

	if err := d.DeleteComparison(ctx, u.ID+1, id); err == nil {
		t.Error("borrar la de otro debería fallar")
	}
	if err := d.DeleteComparison(ctx, u.ID, id); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM comparison_members`); n != 0 {
		t.Errorf("miembros huérfanos: %d", n)
	}
}

func TestPriceChangesAndViewsOf(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	l := seed{id: "20000001", geo: north(500), rooms: 2, area: 60, price: 110_000}.listing(at.Add(48 * time.Hour))
	views, days := 300, 12
	l.Views, l.DaysOnline = &views, &days
	if err := d.Exporter(domain.OperationSale).Write(ctx, l); err != nil {
		t.Fatal(err)
	}
	ch, err := d.PriceChangesOf(ctx, []string{"zonaprop/20000001", "zonaprop/20000002"}, at)
	if err != nil || len(ch["zonaprop/20000001"]) != 1 || len(ch["zonaprop/20000002"]) != 0 {
		t.Fatalf("cambios = %+v %v", ch, err)
	}
	if c := ch["zonaprop/20000001"][0]; c.Previous != 120_000 || c.Current != 110_000 || c.Currency != domain.CurrencyUSD {
		t.Errorf("cambio = %+v", c)
	}
	v, err := d.ViewsOf(ctx, []string{"zonaprop/20000001", "zonaprop/20000002"}, at)
	if err != nil || len(v["zonaprop/20000001"]) != 1 || v["zonaprop/20000001"][0].Views != 300 {
		t.Errorf("vistas = %+v %v", v, err)
	}
}

func TestSaveListingMergesWithStored(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	views, days := 50, 3
	// La ficha no trae la búsqueda de origen ni el mapa.
	detail := domain.Listing{
		Source: "zonaprop",
		ID:     "20000000", URL: "https://x/-20000000.html", Title: "Dúplex con terraza",
		Prices: []domain.Price{{Amount: 145_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
		Views:  &views, DaysOnline: &days, DetailLoaded: true, ScrapedAt: at.Add(24 * time.Hour),
	}
	if err := d.SaveListing(ctx, detail); err != nil {
		t.Fatal(err)
	}
	l, row, hist, _, err := d.ListingDetail(ctx, "zonaprop/20000000")
	if err != nil {
		t.Fatal(err)
	}
	if l.SearchURL != "https://x/busqueda" || l.Geo == nil || row.Title != "Dúplex con terraza" || row.Price != 145_000 ||
		row.AreaM2 != 60 || *row.Views != 50 || len(hist) != 3 {
		t.Fatalf("aviso = %+v fila = %+v hist = %d", l, row, len(hist))
	}
	// Una segunda ficha sin vistas no repite la medición anterior.
	detail.Views, detail.DaysOnline, detail.ScrapedAt = nil, nil, at.Add(48*time.Hour)
	if err := d.SaveListing(ctx, detail); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listing_views WHERE listing_id = 'zonaprop/20000000'`); n != 1 {
		t.Errorf("mediciones = %d", n)
	}
	// Un aviso nuevo (no estaba en la base) también se guarda.
	if err := d.SaveListing(ctx, withID(detail, "29999999")); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings WHERE id = 'zonaprop/29999999' AND first_run_id IS NULL`); n != 1 {
		t.Error("el aviso nuevo no quedó guardado")
	}
}

func TestDetailQueue(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	fresh := at.Add(-20 * time.Hour)
	// 20000002 tiene la ficha recién leída: no se pide. 20000009 está de baja.
	l := seed{id: "20000002", geo: north(1900), rooms: 3, area: 70, price: 160_000}.listing(at)
	l.DetailLoaded = true
	if err := d.Exporter(domain.OperationSale).Write(ctx, l); err != nil {
		t.Fatal(err)
	}
	n, err := d.EnqueueDetails(ctx, []string{"zonaprop/20000001", "zonaprop/20000002", "zonaprop/20000003", "zonaprop/20000009"}, 0, fresh, at)
	if err != nil || n != 2 {
		t.Fatalf("encoladas = %d %v", n, err)
	}
	if n, _ := d.EnqueueDetails(ctx, []string{"zonaprop/20000003"}, 10, fresh, at); n != 1 {
		t.Errorf("repetir sube la prioridad: %d", n)
	}
	if p, _ := d.PendingDetails(ctx, []string{"zonaprop/20000001", "zonaprop/20000003", "zonaprop/20000002"}); p != 2 {
		t.Errorf("pendientes = %d", p)
	}

	// Dos workers a la vez nunca toman la misma ficha.
	var mu sync.Mutex
	got := map[string]int{}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, ok, err := d.ClaimDetail(ctx, "w"+string(rune('a'+w)), at)
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				got[id]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(got) != 2 || got["zonaprop/20000001"] != 1 || got["zonaprop/20000003"] != 1 {
		t.Fatalf("tomadas = %v", got)
	}

	// Anti-bot: vuelve a la cola con espera.
	retry := at.Add(15 * time.Minute)
	if err := d.FinishDetail(ctx, "zonaprop/20000003", "bloqueado", &retry, at); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.ClaimDetail(ctx, "w", at.Add(time.Minute)); ok {
		t.Error("no debería tomarse antes de la espera")
	}
	if id, ok, _ := d.ClaimDetail(ctx, "w", retry); !ok || id != "zonaprop/20000003" {
		t.Errorf("tras la espera: %q %v", id, ok)
	}
	if err := d.FinishDetail(ctx, "zonaprop/20000003", "", nil, retry); err != nil {
		t.Fatal(err)
	}
	// La otra quedó en curso sin heartbeat: vuelve a la cola.
	if n, _ := d.RequeueStaleDetails(ctx, at.Add(time.Minute)); n != 1 {
		t.Errorf("rescatadas = %d", n)
	}
	if p, _ := d.PendingDetails(ctx, []string{"zonaprop/20000001", "zonaprop/20000003"}); p != 1 {
		t.Errorf("pendientes = %d", p)
	}
	// Una hecha se puede volver a pedir.
	if n, _ := d.EnqueueDetails(ctx, []string{"zonaprop/20000003"}, 0, fresh, retry); n != 1 {
		t.Errorf("re-pedida = %d", n)
	}
	// Una que falló (el aviso ya no existe) espera antes de pedirse otra vez.
	if _, ok, _ := d.ClaimDetail(ctx, "w", retry); !ok {
		t.Fatal("no se tomó la ficha re-pedida")
	}
	if err := d.FinishDetail(ctx, "zonaprop/20000003", "HTTP 404", nil, retry); err != nil {
		t.Fatal(err)
	}
	later := retry.Add(time.Hour)
	if n, _ := d.EnqueueDetails(ctx, []string{"zonaprop/20000003"}, 10, later.Add(-20*time.Hour), later); n != 0 {
		t.Errorf("una ficha que acaba de fallar se pidió de nuevo: %d", n)
	}
	next := retry.Add(21 * time.Hour)
	if n, _ := d.EnqueueDetails(ctx, []string{"zonaprop/20000003"}, 0, next.Add(-20*time.Hour), next); n != 1 {
		t.Errorf("pasada la espera se tiene que poder pedir: %d", n)
	}
}

func TestComparisonShareToken(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	seedZone(t, d, at)
	u, err := d.CreateUser(ctx, domain.User{Email: "ana@x.com", Role: domain.RoleUser, CreatedAt: at}, "x")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.CreateComparison(ctx, domain.Comparison{UserID: u.ID, TargetID: "zonaprop/20000000", Criteria: domain.DefaultCompareCriteria(), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.ComparisonByToken(ctx, ""); ok {
		t.Error("el token vacío no encuentra nada")
	}
	tok := "abc123"
	if err := d.SetShareToken(ctx, u.ID+1, id, &tok); err == nil {
		t.Error("otro usuario no puede compartirla")
	}
	if err := d.SetShareToken(ctx, u.ID, id, &tok); err != nil {
		t.Fatal(err)
	}
	c, ok, err := d.ComparisonByToken(ctx, tok)
	if err != nil || !ok || c.ID != id || c.ShareToken != tok {
		t.Fatalf("por token = %+v %v %v", c, ok, err)
	}
	// Un token repetido en otra comparación choca con el índice único.
	id2, _ := d.CreateComparison(ctx, domain.Comparison{UserID: u.ID, TargetID: "zonaprop/20000001", Criteria: domain.DefaultCompareCriteria(), CreatedAt: at})
	if err := d.SetShareToken(ctx, u.ID, id2, &tok); err == nil {
		t.Error("el token debería ser único")
	}
	if err := d.SetShareToken(ctx, u.ID, id, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.ComparisonByToken(ctx, tok); ok {
		t.Error("revocado, no debería encontrarse")
	}
}
