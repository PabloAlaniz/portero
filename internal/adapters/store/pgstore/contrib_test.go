package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

func TestContributors(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	c, err := d.CreateContributor(ctx, "hash-1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateContributor(ctx, "hash-1", t0); !errors.Is(err, ports.ErrConflict) {
		t.Errorf("clave repetida: %v", err)
	}
	got, ok, err := d.ContributorByKey(ctx, "hash-1")
	if err != nil || !ok || got.ID != c.ID || got.Disabled {
		t.Fatalf("by key: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := d.ContributorByKey(ctx, "otra"); ok {
		t.Error("clave inexistente encontrada")
	}
	if err := d.SetContributorDisabled(ctx, c.ID, true, t0); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := d.ContributorByKey(ctx, "hash-1"); !got.Disabled {
		t.Error("debería estar deshabilitada")
	}
}

func TestSaveContribution(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	a, _ := d.CreateContributor(ctx, "a", t0)
	b, _ := d.CreateContributor(ctx, "b", t0)
	rec := func(c domain.Contributor, status string) ports.ContributionRecord {
		return ports.ContributionRecord{
			ContributorID: c.ID, Status: status, ReceivedAt: t0,
			Meta: domain.ContributionMeta{SearchKey: "alquiler/departamentos/retiro", Command: "search", StartedAt: t0},
			End:  domain.ContributionEnd{Complete: true, Listings: 2, FinishedAt: t0},
		}
	}
	ls := []domain.Listing{listing(1_000_000, 0, t0), withID(listing(2_000_000, 0, t0), "2")}

	id1, err := d.SaveContribution(ctx, rec(a, domain.ContributionAccepted), ls)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveContribution(ctx, rec(b, domain.ContributionAccepted), ls[:1]); err != nil {
		t.Fatal(err)
	}
	// En cuarentena: se registra pero no escribe avisos.
	if _, err := d.SaveContribution(ctx, rec(b, domain.ContributionQuarantined), nil); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM listings`); n != 2 {
		t.Errorf("listings=%d", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM contributions`); n != 3 {
		t.Errorf("contributions=%d", n)
	}
	// Cuántos aportantes vieron cada aviso, por runs → contributions.
	seenBy := `SELECT COUNT(DISTINCT c.contributor_id) FROM run_listings rl
		JOIN runs r ON r.id=rl.run_id JOIN contributions c ON c.id=r.contribution_id WHERE rl.listing_id=$1`
	if n := count(t, d, seenBy, "zonaprop/48845214"); n != 2 {
		t.Errorf("aportantes del aviso 1: %d", n)
	}
	if n := count(t, d, seenBy, "zonaprop/2"); n != 1 {
		t.Errorf("aportantes del aviso 2: %d", n)
	}
	// Los aportes no marcan bajas: la corrida queda incompleta.
	if n := count(t, d, `SELECT COUNT(*) FROM runs WHERE contribution_id=$1 AND complete`, id1); n != 0 {
		t.Error("la corrida de un aporte no debería quedar completa")
	}
	got, _, _ := d.ContributorByKey(ctx, "b")
	if got.Contributions != 2 || got.Accepted != 1 {
		t.Errorf("conteos de b: %+v", got)
	}
}

// Un aporte no pisa un aviso que el servidor leyó del sitio por su cuenta,
// pero sí puede actualizar uno que entró por otro aporte.
func TestSaveContributionKeepsServerListings(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	c, _ := d.CreateContributor(ctx, "a", t0)
	rec := ports.ContributionRecord{
		ContributorID: c.ID, Status: domain.ContributionAccepted, ReceivedAt: t0.Add(time.Hour),
		Meta: domain.ContributionMeta{SearchKey: "k", Command: "search", StartedAt: t0},
		End:  domain.ContributionEnd{Complete: true, Listings: 2, FinishedAt: t0},
	}
	// El servidor crawlea el aviso 48845214; el aviso 2 entra por un aporte.
	s := d.Exporter("")
	if err := s.StartRun(ctx, "k", t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, listing(1_000_000, 0, t0)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishRun(ctx, true, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveContribution(ctx, rec, []domain.Listing{withID(listing(2_000_000, 0, t0), "2")}); err != nil {
		t.Fatal(err)
	}

	fake := func(id string) domain.Listing {
		l := withID(listing(1, 0, t0.Add(time.Hour)), id)
		l.Title = "pisado"
		return l
	}
	id, err := d.SaveContribution(ctx, rec, []domain.Listing{fake("48845214"), fake("2")})
	if err != nil {
		t.Fatal(err)
	}
	title := func(key string) (s string) {
		if err := d.Pool().QueryRow(ctx, `SELECT title FROM listings WHERE id=$1`, key).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := title("zonaprop/48845214"); got != "Depto" {
		t.Errorf("el aporte pisó un aviso del servidor: título %q", got)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM price_history WHERE listing_id=$1 AND kind='price'`, "zonaprop/48845214"); n != 1 {
		t.Errorf("el aporte sumó precios a un aviso del servidor: %d puntos", n)
	}
	if got := title("zonaprop/2"); got != "pisado" {
		t.Errorf("un aviso aportado se tiene que poder actualizar: título %q", got)
	}
	// Igual queda anotado que el aportante vio los dos avisos.
	if n := count(t, d, `SELECT COUNT(*) FROM run_listings rl JOIN runs r ON r.id=rl.run_id WHERE r.contribution_id=$1`, id); n != 2 {
		t.Errorf("avisos vistos en el aporte: %d", n)
	}
}

// Un aporte no reescribe el aviso que subió otra clave: solo le actualiza el
// precio. La clave que lo subió sí puede, y también cualquiera si esa clave
// quedó deshabilitada.
func TestSaveContributionKeepsOtherContributorsListings(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	a, _ := d.CreateContributor(ctx, "a", t0)
	b, _ := d.CreateContributor(ctx, "b", t0)
	n := 0
	save := func(c domain.Contributor, l domain.Listing) {
		t.Helper()
		n++
		l.ScrapedAt = t0.Add(time.Duration(n) * time.Hour)
		rec := ports.ContributionRecord{
			ContributorID: c.ID, Status: domain.ContributionAccepted, ReceivedAt: l.ScrapedAt,
			Meta: domain.ContributionMeta{SearchKey: "k", Command: "search", StartedAt: t0},
			End:  domain.ContributionEnd{Complete: true, Listings: 1, FinishedAt: t0},
		}
		if _, err := d.SaveContribution(ctx, rec, []domain.Listing{l}); err != nil {
			t.Fatal(err)
		}
	}
	const key = "zonaprop/48845214"
	stored := func() (title string, price float64, photos, points int) {
		t.Helper()
		if err := d.Pool().QueryRow(ctx, `SELECT title, price, COALESCE(jsonb_array_length(data->'photos'), 0),
			(SELECT COUNT(*) FROM price_history WHERE listing_id=l.id AND kind='price')
			FROM listings l WHERE id=$1`, key).Scan(&title, &price, &photos, &points); err != nil {
			t.Fatal(err)
		}
		return
	}
	vandal := func(price float64) domain.Listing {
		l := listing(price, 0, t0)
		l.Title, l.Description = "pisado", "texto de otro"
		l.Photos = []string{"https://attacker.example/pixel.png"}
		l.Location.Neighborhood = "Otro barrio"
		return l
	}

	orig := listing(1_000_000, 0, t0)
	orig.Photos = []string{"https://imgar.cdn.portal.test/1.jpg", "https://imgar.cdn.portal.test/2.jpg"}
	save(a, orig)

	save(b, vandal(900_000))
	title, price, photos, points := stored()
	if title != "Depto" || photos != 2 {
		t.Errorf("otra clave pisó el aviso: título %q, %d fotos", title, photos)
	}
	if price != 900_000 || points != 2 {
		t.Errorf("el precio nuevo no quedó: %v con %d puntos de historial", price, points)
	}
	var hood string
	if err := d.Pool().QueryRow(ctx, `SELECT neighborhood FROM listings WHERE id=$1`, key).Scan(&hood); err != nil || hood == "Otro barrio" {
		t.Errorf("otra clave cambió el barrio: %q %v", hood, err)
	}
	if n := count(t, d, `SELECT COUNT(DISTINCT c.contributor_id) FROM run_listings rl
		JOIN runs r ON r.id=rl.run_id JOIN contributions c ON c.id=r.contribution_id WHERE rl.listing_id=$1`, key); n != 2 {
		t.Errorf("aportantes que vieron el aviso: %d", n)
	}

	// La ficha de otra clave completa lo que faltaba y deja sus vistas, sin
	// cambiar lo que ya estaba.
	views, baths := 80, 2
	ficha := vandal(900_000)
	ficha.Views, ficha.Features.Bathrooms, ficha.Amenities, ficha.DetailLoaded = &views, &baths, []string{"Pileta"}, true
	save(b, ficha)
	if title, _, photos, _ := stored(); title != "Depto" || photos != 2 {
		t.Errorf("la ficha de otra clave pisó el aviso: título %q, %d fotos", title, photos)
	}
	var desc string
	var gotViews, gotBaths *int
	var detailAt *time.Time
	if err := d.Pool().QueryRow(ctx, `SELECT data->>'description', views, bathrooms, detail_at FROM listings
		WHERE id=$1 AND neighborhood='Palermo' AND data->'amenities' ? 'Pileta'`, key).
		Scan(&desc, &gotViews, &gotBaths, &detailAt); err != nil {
		t.Fatalf("la ficha de otra clave no completó el aviso: %v", err)
	}
	if desc != "texto de otro" || gotViews == nil || *gotViews != 80 || gotBaths == nil || *gotBaths != 2 {
		t.Errorf("faltan datos de la ficha: %q vistas=%v baños=%v", desc, gotViews, gotBaths)
	}
	if detailAt == nil || !detailAt.Equal(t0.Add(3*time.Hour)) {
		t.Errorf("fecha de ficha: %v", detailAt)
	}
	// Una tarjeta posterior de esa clave no mueve la fecha ni repite vistas.
	save(b, vandal(900_000))
	if n := count(t, d, `SELECT COUNT(*) FROM listing_views WHERE listing_id=$1`, key); n != 1 {
		t.Errorf("mediciones de vistas=%d", n)
	}

	// La clave que lo subió lo puede actualizar entero.
	upd := listing(950_000, 0, t0)
	upd.Title = "Depto reciclado"
	save(a, upd)
	if title, price, _, _ := stored(); title != "Depto reciclado" || price != 950_000 {
		t.Errorf("la clave dueña no pudo actualizar: %q %v", title, price)
	}

	// Con la clave dueña deshabilitada, el aviso deja de estar protegido.
	if err := d.SetContributorDisabled(ctx, a.ID, true, t0); err != nil {
		t.Fatal(err)
	}
	fix := listing(950_000, 0, t0)
	fix.Title = "Depto corregido"
	save(b, fix)
	if title, _, _, _ := stored(); title != "Depto corregido" {
		t.Errorf("no se pudo corregir el aviso de una clave deshabilitada: %q", title)
	}
}

// Una corrida que llega en varias partes es una sola carga inicial: los
// avisos de la segunda parte no son "nuevos". Los de una corrida posterior sí.
func TestPartsOfFirstRunAreNotNew(t *testing.T) {
	ctx := context.Background()
	d, _ := openTest(t)
	t0 := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) // lunes
	a, _ := d.CreateContributor(ctx, "a", t0)
	part := func(started, received time.Time, ids ...string) {
		t.Helper()
		var ls []domain.Listing
		for _, id := range ids {
			ls = append(ls, withID(listing(1_000_000, 0, received), id))
		}
		rec := ports.ContributionRecord{
			ContributorID: a.ID, Status: domain.ContributionAccepted, ReceivedAt: received,
			Meta: domain.ContributionMeta{SearchKey: "alquiler/departamentos/palermo", Command: "crawl", StartedAt: started},
			End:  domain.ContributionEnd{Listings: len(ls), FinishedAt: received},
		}
		if _, err := d.SaveContribution(ctx, rec, ls); err != nil {
			t.Fatal(err)
		}
	}
	part(t0, t0.Add(5*time.Minute), "1", "2")
	part(t0, t0.Add(10*time.Minute), "3", "4") // misma corrida, segunda parte
	next := t0.Add(24 * time.Hour)
	part(next, next.Add(5*time.Minute), "1", "2", "3", "4", "5") // otra corrida: el 5 es nuevo

	f := domain.ListingFilter{Operation: domain.OperationRent}
	ser, err := d.Series(ctx, f, domain.CurrencyARS, 1, next.Add(time.Hour))
	if err != nil || len(ser.Points) != 1 {
		t.Fatalf("serie: %+v, %v", ser, err)
	}
	if got := ser.Points[0].New; got != 1 {
		t.Errorf("nuevos de la semana = %d, quiero 1 (solo el de la segunda corrida)", got)
	}
	ch, err := d.FilterChanges(ctx, f, t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.New) != 1 || ch.New[0].ID != "5" {
		t.Errorf("avisos nuevos = %+v, quiero solo el 5", ch.New)
	}
}
