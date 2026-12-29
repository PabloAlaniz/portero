package pgstore

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

func TestSaveSitemap(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return time.Date(2026, 11, n, 0, 0, 0, 0, time.UTC) }
	e := func(id string, lm time.Time) domain.SitemapEntry {
		return domain.SitemapEntry{Source: "zonaprop", ID: id, URL: "https://x/" + id + ".html", LastMod: lm}
	}
	n, err := d.SaveSitemap(ctx, []domain.SitemapEntry{e("1", day(4)), e("2", day(5)), e("3", time.Time{})},
		domain.SitemapResult{Source: "zonaprop", At: t0, Files: 2})
	if err != nil || n != 3 {
		t.Fatalf("primera pasada: %d %v", n, err)
	}
	// Segunda pasada: 1 sigue, 4 es nuevo, 3 conserva su lastmod (vacío).
	n, err = d.SaveSitemap(ctx, []domain.SitemapEntry{e("1", day(4)), e("4", day(6))}, domain.SitemapResult{Source: "zonaprop", At: t0.Add(12 * time.Hour), Files: 2})
	if err != nil || n != 1 {
		t.Fatalf("segunda pasada: %d %v", n, err)
	}
	if c := count(t, d, `SELECT COUNT(*) FROM sitemap_postings`); c != 4 {
		t.Errorf("postings=%d", c)
	}
	rep, err := d.Freshness(ctx, t0.Add(13*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Sitemaps) != 1 || rep.Sitemaps[0].Source != "zonaprop" {
		t.Fatalf("sitemaps: %+v", rep.Sitemaps)
	}
	sm := rep.Sitemaps[0]
	if sm.Last == nil || sm.Last.New != 1 || sm.Last.Entries != 2 {
		t.Errorf("última pasada: %+v", sm.Last)
	}
	if len(sm.Days) != 3 || sm.Days[0].Count != 1 || !sm.Days[2].Day.Equal(day(6)) {
		t.Errorf("días: %+v", sm.Days)
	}
}

func TestFreshnessZones(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	a, _ := d.CreateContributor(ctx, "a", t0)
	b, _ := d.CreateContributor(ctx, "b", t0)
	retiro := func(id string) domain.Listing {
		l := withID(listing(1_000_000, 0, t0), id)
		l.Location = domain.Location{Neighborhood: "Retiro", City: "Capital Federal"}
		return l
	}
	rec := func(c domain.Contributor, at time.Time) ports.ContributionRecord {
		return ports.ContributionRecord{
			ContributorID: c.ID, Status: domain.ContributionAccepted, ReceivedAt: at,
			Meta: domain.ContributionMeta{SearchKey: "retiro"},
		}
	}
	if _, err := d.SaveContribution(ctx, rec(a, t0), []domain.Listing{retiro("1"), retiro("2")}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveContribution(ctx, rec(b, t0), []domain.Listing{retiro("1")}); err != nil {
		t.Fatal(err)
	}
	// Palermo: escrito por el crawler propio, sin aportes.
	if err := d.Exporter("").Write(ctx, listing(2_000_000, 0, t0.Add(-72*time.Hour))); err != nil {
		t.Fatal(err)
	}
	// Un emprendimiento no cuenta como aviso de la zona (tampoco en las
	// páginas de barrio).
	dev := retiro("9")
	dev.PostingType = domain.PostingDevelopment
	if err := d.Exporter("").Write(ctx, dev); err != nil {
		t.Fatal(err)
	}
	rep, err := d.Freshness(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Contributors30d != 2 || rep.Contributions30d != 2 {
		t.Errorf("totales: %+v", rep)
	}
	got := map[string]domain.ZoneFreshness{}
	for _, z := range rep.Zones {
		got[z.Neighborhood] = z
	}
	if z := got["Retiro"]; z.Active != 2 || z.Contributors != 2 || !z.LastSeen.Equal(t0) {
		t.Errorf("Retiro: %+v", z)
	}
	if z := got["Palermo"]; z.Active != 1 || z.Contributors != 0 {
		t.Errorf("Palermo: %+v", z)
	}
	if rep.Zones[0].Neighborhood != "Retiro" {
		t.Errorf("la zona más reciente va primero: %+v", rep.Zones)
	}
}

// Los conteos de fichas por zona aplican la misma regla que
// domain.DetailPolicy.Level: cada caso se clasifica con las dos.
func TestFreshnessDetailLevels(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	ago := func(days int) *time.Time {
		at := now.Add(-time.Duration(days) * 24 * time.Hour)
		return &at
	}
	cases := []struct{ detailAt, modifiedAt *time.Time }{
		{nil, nil},        // solo listado
		{nil, ago(1)},     // solo listado, modificado
		{ago(1), nil},     // ficha vigente
		{ago(1), ago(5)},  // vigente: se modificó antes de leerla
		{ago(1), ago(1)},  // vigente: modificada en el mismo instante
		{ago(5), ago(1)},  // vencida: se modificó después
		{ago(29), nil},    // vigente por poco
		{ago(31), nil},    // vencida por antigüedad
		{ago(31), ago(1)}, // vencida por las dos
		{ago(40), ago(50)},
	}
	want := map[domain.DetailLevel]int{}
	var oldest *time.Time
	for i, c := range cases {
		l := withID(listing(1_000_000, 0, now.Add(-time.Hour)), strconv.Itoa(i+1))
		l.Location = domain.Location{Neighborhood: "Retiro", City: "Capital Federal"}
		if err := d.Exporter("").Write(ctx, l); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool().Exec(ctx, `UPDATE listings SET detail_at = $2, modified_at = $3 WHERE id = $1`,
			"zonaprop/"+strconv.Itoa(i+1), c.detailAt, c.modifiedAt); err != nil {
			t.Fatal(err)
		}
		want[domain.DefaultDetailPolicy.Level(c.detailAt, c.modifiedAt, now)]++
		if c.detailAt != nil && (oldest == nil || c.detailAt.Before(*oldest)) {
			oldest = c.detailAt
		}
	}
	rep, err := d.Freshness(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Zones) != 1 {
		t.Fatalf("zonas: %+v", rep.Zones)
	}
	z := rep.Zones[0]
	if z.Active != len(cases) || z.DetailFresh != want[domain.DetailFresh] || z.DetailStale != want[domain.DetailStale] {
		t.Errorf("activos=%d vigentes=%d vencidas=%d, se esperaba %d, %d y %d",
			z.Active, z.DetailFresh, z.DetailStale, len(cases), want[domain.DetailFresh], want[domain.DetailStale])
	}
	if want[domain.DetailFresh] == 0 || want[domain.DetailStale] == 0 || want[domain.DetailCard] == 0 {
		t.Fatalf("los casos no cubren los tres niveles: %v", want)
	}
	if z.OldestDetail == nil || !z.OldestDetail.Equal(*oldest) {
		t.Errorf("ficha más vieja = %v, se esperaba %v", z.OldestDetail, oldest)
	}
	if z.DetailPending() != len(cases)-want[domain.DetailFresh] {
		t.Errorf("pendientes = %d", z.DetailPending())
	}
}
