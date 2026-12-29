package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Store es una sesión de exportación: implementa ports.ListingExporter,
// ports.RunRecorder y ports.ChangeReader sobre un DB compartido. Guarda la
// corrida en curso, así que no se comparte entre goroutines: cada worker
// abre la suya con DB.Exporter.
type Store struct {
	db    *DB
	owned bool // Close cierra el pool (Store abierto con Open)
	op    domain.Operation
	runID int64 // corrida en curso (0 = ninguna)
	// guest: los avisos vienen de un aporte del aportante contributorID.
	// Lo que puede modificar de un aviso que ya existe depende de quién lo
	// escribió primero (ver guestWrite).
	guest         bool
	contributorID int64
}

var (
	_ ports.ListingExporter = (*Store)(nil)
	_ ports.RunRecorder     = (*Store)(nil)
	_ ports.ChangeReader    = (*Store)(nil)
)

// Open conecta, migra y devuelve una sesión que es dueña del pool (uso desde
// la CLI: --format postgres). op indica qué operación tomar como precio
// principal en las columnas planas.
func Open(ctx context.Context, dsn string, op domain.Operation) (*Store, error) {
	d, err := Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return &Store{db: d, owned: true, op: op}, nil
}

// Exporter abre una sesión de exportación sobre el pool compartido. Cerrarla
// no cierra el pool.
func (d *DB) Exporter(op domain.Operation) *Store { return &Store{db: d, op: op} }

// DB devuelve la conexión compartida.
func (s *Store) DB() *DB { return s.db }

// Close implementa ports.ListingExporter. Una corrida que quedó abierta se
// cierra como incompleta (no marca bajas).
func (s *Store) Close() error {
	var err error
	if s.runID != 0 {
		_, err = s.FinishRun(context.Background(), false, s.db.now())
	}
	if s.owned {
		s.db.Close()
	}
	return err
}

const upsertSQL = `INSERT INTO listings (
	id, url, title, property_type, posting_type, operation, price, currency, expenses, expenses_currency,
	total_area_m2, covered_area_m2, rooms, bedrooms, bathrooms, toilets, garages, age_years,
	address, zone, neighborhood, city, province, lat, lon, publisher_id, publisher_name,
	status, reserved, modified_at, published_at, days_online, views, detail_loaded, parser, search_url,
	data, first_seen_at, last_seen_at, scrape_count, first_run_id,
	amenity_tags, amenity_tags_auto, amenity_tags_v, source, source_id, detail_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, $11,$12,$13,$14,$15,$16,$17,$18,
	$19,$20,$21,$22,$23,$24,$25,$26,$27, $28,$29,$30,$31,$32,$33,$34,$35,$36, $37,$38,$38,1,$39,
	$40,$41,$42,$43,$44,$45)
ON CONFLICT (id) DO UPDATE SET
	url=excluded.url, title=excluded.title, property_type=excluded.property_type,
	posting_type=excluded.posting_type, operation=excluded.operation, price=excluded.price,
	currency=excluded.currency, expenses=excluded.expenses, expenses_currency=excluded.expenses_currency,
	total_area_m2=COALESCE(excluded.total_area_m2, listings.total_area_m2),
	covered_area_m2=COALESCE(excluded.covered_area_m2, listings.covered_area_m2),
	rooms=COALESCE(excluded.rooms, listings.rooms), bedrooms=COALESCE(excluded.bedrooms, listings.bedrooms),
	bathrooms=COALESCE(excluded.bathrooms, listings.bathrooms), toilets=COALESCE(excluded.toilets, listings.toilets),
	garages=COALESCE(excluded.garages, listings.garages), age_years=COALESCE(excluded.age_years, listings.age_years),
	address=excluded.address, zone=excluded.zone, neighborhood=excluded.neighborhood, city=excluded.city,
	province=excluded.province, lat=COALESCE(excluded.lat, listings.lat), lon=COALESCE(excluded.lon, listings.lon),
	publisher_id=excluded.publisher_id, publisher_name=excluded.publisher_name, status=excluded.status,
	reserved=excluded.reserved, modified_at=COALESCE(excluded.modified_at, listings.modified_at),
	published_at=COALESCE(excluded.published_at, listings.published_at),
	days_online=COALESCE(excluded.days_online, listings.days_online),
	detail_loaded=(excluded.detail_loaded OR listings.detail_loaded),
	detail_at=GREATEST(listings.detail_at, excluded.detail_at),
	parser=excluded.parser, search_url=excluded.search_url, data=excluded.data,
	amenity_tags=excluded.amenity_tags, amenity_tags_auto=excluded.amenity_tags_auto,
	amenity_tags_v=excluded.amenity_tags_v,
	last_seen_at=GREATEST(excluded.last_seen_at, listings.last_seen_at), scrape_count=listings.scrape_count+1,
	delisted_at=NULL, delisted_run_id=NULL`

// ownerSQL dice de quién es un aviso que ya existe: del servidor (su primera
// corrida no fue un aporte, o no tuvo corrida, p. ej. una ficha leída para
// una comparación) o del aportante que lo subió primero. Toma el lock de la
// fila, como el upsert.
const ownerSQL = `SELECT l.data, r.contribution_id IS NULL, COALESCE(c.contributor_id, 0),
		COALESCE(ct.disabled_at IS NOT NULL, false)
	FROM listings l
	LEFT JOIN runs r ON r.id = l.first_run_id
	LEFT JOIN contributions c ON c.id = r.contribution_id
	LEFT JOIN contributors ct ON ct.id = c.contributor_id
	WHERE l.id = $1 FOR UPDATE OF l`

// storedDetailSQL trae el aviso guardado si ya tiene su ficha. Toma el lock
// de la fila, como el upsert.
const storedDetailSQL = `SELECT data FROM listings WHERE id = $1 AND detail_loaded FOR UPDATE`

const lastAmountSQL = `SELECT amount FROM price_history
	WHERE listing_id=$1 AND kind=$2 AND operation=$3 AND currency=$4 ORDER BY id DESC LIMIT 1`

const insertHistorySQL = `INSERT INTO price_history(listing_id, kind, operation, currency, amount, observed_at, run_id)
	VALUES ($1,$2,$3,$4,$5,$6,$7)`

// Write implementa ports.ListingExporter: upsert + historial, en una
// transacción. Los avisos se escriben ordenados por id para que dos workers
// que tocan los mismos avisos tomen los locks en el mismo orden.
func (s *Store) Write(ctx context.Context, ls ...domain.Listing) error {
	valid := make([]domain.Listing, 0, len(ls))
	for _, l := range ls {
		if l.Validate() == nil {
			valid = append(valid, l)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	slices.SortFunc(valid, func(a, b domain.Listing) int { return strings.Compare(a.Ref().String(), b.Ref().String()) })
	return pgx.BeginFunc(ctx, s.db.pool, func(tx pgx.Tx) error {
		for _, l := range valid {
			if err := s.writeOne(ctx, tx, l); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) writeOne(ctx context.Context, tx pgx.Tx, l domain.Listing) error {
	key := l.Ref().String()
	seen := l.ScrapedAt
	if seen.IsZero() {
		seen = s.db.now()
	}
	seen = seen.UTC().Truncate(time.Second)
	// fresh: llega una ficha recién leída. views: la medición que trae.
	fresh, views, whole := l.DetailLoaded, l.Views, true
	if s.guest {
		var skip bool
		var err error
		if l, whole, skip, err = s.guestWrite(ctx, tx, key, l); err != nil || skip {
			return err
		}
	}
	// detailAt: solo si lo que se escribe es una ficha recién leída. La fecha
	// la pone quien leyó, así que no puede quedar en el futuro.
	var detailAt *time.Time
	switch {
	case fresh:
		at := seen
		if now := s.db.now().UTC(); at.After(now) {
			at = now
		}
		detailAt = &at
	case !whole:
		// Lo guardado con el precio nuevo: sin vistas de ahora.
		views = nil
	default:
		// Una tarjeta del listado no borra lo que dio la ficha.
		var err error
		if l, err = keepDetail(ctx, tx, key, l); err != nil {
			return err
		}
	}
	args, err := s.args(l, seen, detailAt)
	if err != nil {
		return err
	}
	// El upsert toma el lock de la fila: la lectura del último monto que
	// sigue queda serializada con cualquier otro escritor del mismo aviso.
	if _, err := tx.Exec(ctx, upsertSQL, args...); err != nil {
		return fmt.Errorf("upsert %s: %w", key, err)
	}
	if s.runID != 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO run_listings(run_id, listing_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			s.runID, key); err != nil {
			return err
		}
	}
	if views != nil {
		if err := recordViews(ctx, tx, key, *views, l.DaysOnline, seen); err != nil {
			return fmt.Errorf("vistas %s: %w", key, err)
		}
	}
	for _, o := range observations(l) {
		var prev float64
		err := tx.QueryRow(ctx, lastAmountSQL, key, o.kind, o.op, o.cur).Scan(&prev)
		if err == nil && prev == o.amount {
			continue
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, insertHistorySQL, key, o.kind, o.op, o.cur, o.amount, seen, s.runOrNil()); err != nil {
			return err
		}
	}
	return nil
}

// guestWrite decide qué escribe un aporte sobre el aviso key. Lo que manda un
// aportante no está verificado campo por campo, así que no puede reescribir
// lo que escribió otro:
//
//   - aviso nuevo, propio o de una clave deshabilitada: se escribe entero;
//   - aviso que el servidor leyó del sitio: no se toca, solo queda anotado
//     que el aportante también lo vio (skip);
//   - aviso de otro aportante: se actualizan precio y expensas, que es lo que
//     el spot-check compara contra el sitio. Sin esto el historial de precios
//     dependería de que vuelva quien lo subió primero. Si además trae la
//     ficha, completa lo que el aviso guardado no tenía y deja su medición
//     de vistas, pero no cambia ningún dato que ya estaba.
//
// whole indica que se escribe el aviso recibido, y no el guardado con lo
// que se le acepta al aporte.
func (s *Store) guestWrite(ctx context.Context, tx pgx.Tx, key string, l domain.Listing) (out domain.Listing, whole, skip bool, err error) {
	var data []byte
	var server, disabled bool
	var owner int64
	err = tx.QueryRow(ctx, ownerSQL, key).Scan(&data, &server, &owner, &disabled)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return l, true, false, nil
	case err != nil:
		return l, true, false, fmt.Errorf("origen %s: %w", key, err)
	case server:
		_, err := tx.Exec(ctx, `INSERT INTO run_listings(run_id, listing_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			s.runID, key)
		return l, true, true, err
	case owner == s.contributorID || disabled:
		return l, true, false, nil
	}
	var stored domain.Listing
	if err := json.Unmarshal(data, &stored); err != nil {
		return l, true, false, fmt.Errorf("aviso guardado %s: %w", key, err)
	}
	stored.Prices, stored.Expenses, stored.ScrapedAt = l.Prices, l.Expenses, l.ScrapedAt
	if l.DetailLoaded {
		measured := l.Views != nil
		stored = stored.CompleteWith(l)
		if measured {
			stored.Views, stored.DaysOnline = l.Views, l.DaysOnline
		}
		stored.DetailLoaded = true
	}
	return stored, false, false, nil
}

// keepDetail completa la tarjeta l con lo que su ficha, ya guardada, sabe y
// el listado no trae.
func keepDetail(ctx context.Context, tx pgx.Tx, key string, l domain.Listing) (domain.Listing, error) {
	var data []byte
	err := tx.QueryRow(ctx, storedDetailSQL, key).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, fmt.Errorf("ficha guardada %s: %w", key, err)
	}
	var stored domain.Listing
	if err := json.Unmarshal(data, &stored); err != nil {
		return l, fmt.Errorf("aviso guardado %s: %w", key, err)
	}
	return l.KeepDetail(stored), nil
}

type observation struct {
	kind, op, cur string
	amount        float64
}

// observations son los montos de un aviso que se siguen en el historial:
// cada precio (por operación y moneda) y las expensas.
func observations(l domain.Listing) []observation {
	var out []observation
	for _, p := range l.Prices {
		if !p.IsZero() {
			out = append(out, observation{"price", string(p.Operation), string(p.Currency), p.Amount})
		}
	}
	if l.Expenses != nil && !l.Expenses.IsZero() {
		out = append(out, observation{"expenses", "", string(l.Expenses.Currency), l.Expenses.Amount})
	}
	return out
}

func (s *Store) args(l domain.Listing, seen time.Time, detailAt *time.Time) ([]any, error) {
	var cur *string
	var amount *float64
	op := string(s.op)
	if p, ok := l.MainPrice(s.op); ok {
		a, c := p.Amount, string(p.Currency)
		amount, cur, op = &a, &c, string(p.Operation)
	}
	var exp *float64
	var expCur *string
	if l.Expenses != nil {
		e, c := l.Expenses.Amount, string(l.Expenses.Currency)
		exp, expCur = &e, &c
	}
	var lat, lon *float64
	if l.Geo != nil {
		lat, lon = &l.Geo.Lat, &l.Geo.Lon
	}
	data, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("serializando el aviso %s: %w", l.Ref(), err)
	}
	f := l.Features
	tags, auto := domain.AmenityTags(l)
	return []any{
		l.Ref().String(), l.URL, l.Title, l.PropertyType, l.PostingType, op, amount, cur, exp, expCur,
		f.TotalAreaM2, f.CoveredAreaM2, f.Rooms, f.Bedrooms, f.Bathrooms,
		f.Toilets, f.Garages, f.AgeYears,
		l.Location.Address, l.Location.Zone, l.Location.Neighborhood, l.Location.City, l.Location.Province,
		lat, lon, l.Publisher.ID, l.Publisher.Name,
		l.Status, l.Reserved, utcPtr(l.ModifiedAt), utcPtr(l.PublishedAt), l.DaysOnline, (*int)(nil), // views: ver recordViews
		l.DetailLoaded, l.Parser, l.SearchURL,
		data, seen, s.runOrNil(),
		tags, auto, domain.AmenityTagsVersion, string(l.Source), l.ID, detailAt,
	}, nil
}

// runOrNil devuelve el id de la corrida en curso, o NULL si no hay.
func (s *Store) runOrNil() *int64 {
	if s.runID == 0 {
		return nil
	}
	id := s.runID
	return &id
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// recordViews guarda una medición de vistas: un punto en el historial y,
// en la fila del aviso, la medición actual y la anterior. La anterior solo
// se corre si la actual es de otro día, así dos mediciones el mismo día no
// pisan la referencia para calcular cuántas vistas sumó.
func recordViews(ctx context.Context, tx pgx.Tx, id string, views int, days *int, at time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO listing_views(listing_id, views, days_online, observed_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT (listing_id, observed_at) DO UPDATE SET views = excluded.views`,
		id, views, days, at); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE listings SET
			prev_views    = CASE WHEN views_at IS NOT NULL AND (views_at AT TIME ZONE 'UTC')::date < ($3::timestamptz AT TIME ZONE 'UTC')::date THEN views ELSE prev_views END,
			prev_views_at = CASE WHEN views_at IS NOT NULL AND (views_at AT TIME ZONE 'UTC')::date < ($3::timestamptz AT TIME ZONE 'UTC')::date THEN views_at ELSE prev_views_at END,
			views = $2, views_at = $3
		WHERE id = $1 AND (views_at IS NULL OR views_at <= $3)`, id, views, at)
	return err
}
