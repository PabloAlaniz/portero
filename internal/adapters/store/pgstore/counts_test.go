package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestCurrencyShare(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }
	rent := func(id string, amount float64, cur domain.Currency, at time.Time) domain.Listing {
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://x/" + id + ".html", PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:   []domain.Price{{Amount: amount, Currency: cur, Operation: domain.OperationRent}},
			Location: domain.Location{Neighborhood: "Palermo", City: "Capital Federal"}, ScrapedAt: at,
		}
	}
	vuelta := func(at time.Time, ls ...domain.Listing) {
		s := d.Exporter(domain.OperationRent)
		_ = s.StartRun(ctx, "alquiler-palermo", at)
		if err := s.Write(ctx, ls...); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishRun(ctx, true, at); err != nil {
			t.Fatal(err)
		}
	}
	// Semana 1: 3 en pesos, 1 en dólares. Semana 2: uno pasa de pesos a
	// dólares. Semana 3: se da de baja uno en pesos.
	vuelta(day(3), rent("1", 900_000, "ARS", day(3)), rent("2", 800_000, "ARS", day(3)), rent("3", 700_000, "ARS", day(3)), rent("4", 900, "USD", day(3)))
	vuelta(day(10), rent("1", 900_000, "ARS", day(10)), rent("2", 800_000, "ARS", day(10)), rent("3", 750, "USD", day(10)), rent("4", 900, "USD", day(10)))
	vuelta(day(17), rent("1", 900_000, "ARS", day(17)), rent("3", 750, "USD", day(17)), rent("4", 900, "USD", day(17)))

	pts, err := d.CurrencyShare(ctx, domain.ListingFilter{Operation: domain.OperationRent}, 3, day(18))
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]int{{3, 1}, {2, 2}, {1, 2}}
	for i, w := range want {
		if pts[i].ARS != w[0] || pts[i].USD != w[1] {
			t.Errorf("semana %d: ARS=%d USD=%d, want %v", i, pts[i].ARS, pts[i].USD, w)
		}
	}
	if pct, ok := pts[2].USDPct(); !ok || int(pct+0.5) != 67 {
		t.Errorf("%% en USD=%v", pct)
	}
}

func TestCounts(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	u := domain.CoverageUnit{
		Key: "conteo:departamentos-alquiler-capital-federal", Mode: domain.CoverageCount, Every: 24 * time.Hour, Enabled: true,
		Query: domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "capital-federal", Sort: domain.SortPriceAsc},
	}
	if _, err := d.SaveUnit(ctx, u, now); err != nil {
		t.Fatal(err)
	}
	temp := u
	temp.Key, temp.Query.Operation = "conteo:departamentos-alquiler-temporal-capital-federal", domain.OperationTempRent
	if _, err := d.SaveUnit(ctx, temp, now); err != nil {
		t.Fatal(err)
	}
	rec := func(op domain.Operation, total int, at time.Time) {
		key := u.Key
		if op == domain.OperationTempRent {
			key = temp.Key
		}
		if err := d.RecordCount(ctx, key, domain.MarketCount{Source: "zonaprop", Operation: op, PropertyType: "departamentos", Location: "capital-federal", Total: total, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	rec(domain.OperationRent, 15_000, now.AddDate(0, 0, -31))
	rec(domain.OperationRent, 16_000, now.AddDate(0, 0, -8))
	rec(domain.OperationRent, 16_500, now.Add(-2*time.Hour)) // dos conteos el mismo día:
	rec(domain.OperationRent, 17_000, now.Add(-time.Hour))   // vale el último
	rec(domain.OperationTempRent, 4_000, now.Add(-time.Hour))

	series, err := d.CountSeries(ctx, "zonaprop", "capital-federal", "departamentos", now.AddDate(0, 0, -90))
	if err != nil {
		t.Fatal(err)
	}
	if r := series[domain.OperationRent]; len(r) != 3 || r[2].Total != 17_000 || len(series[domain.OperationTempRent]) != 1 {
		t.Fatalf("serie=%+v", series)
	}
	latest, err := d.LatestCounts(ctx, "zonaprop", "capital-federal", now)
	if err != nil || len(latest) != 2 {
		t.Fatalf("últimos=%+v %v", latest, err)
	}
	for _, c := range latest {
		if c.Operation == domain.OperationRent {
			if c.Total != 17_000 || c.Total7d != 16_000 || c.Total30d != 15_000 {
				t.Errorf("alquiler=%+v", c)
			}
			if pct, ok := c.ChangePct(c.Total7d); !ok || pct != 6.25 {
				t.Errorf("variación 7d=%v", pct)
			}
		}
	}
	got, ok, _ := d.Unit(ctx, u.Key)
	if !ok || got.Mode != domain.CoverageCount || got.LastCompleteListings != 17_000 {
		t.Errorf("unidad=%+v", got)
	}
	if n, err := d.CoveredNeighborhoods(ctx, domain.OperationRent); err != nil || n != 0 {
		t.Errorf("barrios cubiertos=%d %v (una unidad de conteo no cuenta)", n, err)
	}
}

// Con decenas de miles de avisos la consulta tiene que seguir entrando en el
// límite de tiempo por sentencia: un plan cuadrático (aviso × tramo × semana)
// lo supera y la página de estadísticas deja de cargar.
func TestCurrencyShareScales(t *testing.T) {
	if testing.Short() {
		t.Skip("carga 20.000 avisos")
	}
	ctx := context.Background()
	d, _ := openTest(t)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if _, err := d.Pool().Exec(ctx, `INSERT INTO listings(id, source, source_id, property_type, posting_type, operation,
			price, currency, neighborhood, city, data, first_seen_at, last_seen_at)
		SELECT 'zonaprop/' || g, 'zonaprop', g::text, 'Departamentos', 'PROPERTY', 'alquiler',
			CASE WHEN g % 3 = 0 THEN 900 ELSE 800000 END, CASE WHEN g % 3 = 0 THEN 'USD' ELSE 'ARS' END,
			'Palermo', 'Capital Federal', '{}', $1::timestamptz - interval '2 days', $1
		FROM generate_series(1, 20000) g`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool().Exec(ctx, `INSERT INTO price_history(listing_id, kind, operation, currency, amount, observed_at)
		SELECT id, 'price', operation, currency, price, first_seen_at FROM listings`); err != nil {
		t.Fatal(err)
	}
	pts, err := d.CurrencyShare(ctx, domain.ListingFilter{Operation: domain.OperationRent, PropertyTypes: []string{"Departamentos"}}, 26, now)
	if err != nil {
		t.Fatalf("con 20.000 avisos: %v", err)
	}
	last := pts[len(pts)-1]
	if last.ARS+last.USD != 20000 || last.USD != 6666 {
		t.Errorf("última semana: ARS=%d USD=%d, quiero 13.334 y 6.666", last.ARS, last.USD)
	}
}
