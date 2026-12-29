// Package sqlitestore implementa ports.ListingExporter sobre SQLite (driver
// modernc.org/sqlite, Go puro, sin cgo). Hace upsert por id de aviso y guarda
// un historial de precios y expensas: cada re-scrape agrega una fila solo si
// el monto cambió respecto del último observado.
package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // registra el driver "sqlite"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Store es el exportador SQLite.
type Store struct {
	db    *sql.DB
	op    domain.Operation
	now   func() time.Time
	runID int64 // corrida en curso (0 = ninguna)
}

var (
	_ ports.ListingExporter = (*Store)(nil)
	_ ports.RunRecorder     = (*Store)(nil)
	_ ports.ChangeReader    = (*Store)(nil)
)

// Open abre (o crea) la base en path y aplica las migraciones pendientes.
// op indica qué operación usar para las columnas planas de precio.
func Open(ctx context.Context, path string, op domain.Operation) (*Store, error) {
	if path == "" || path == "-" {
		return nil, errors.New("sqlite necesita un archivo: usá --out datos.db")
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: un escritor
	s := &Store{db: db, op: op, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// DB expone la conexión (consultas ad hoc, tests).
func (s *Store) DB() *sql.DB { return s.db }

// SchemaVersion devuelve la última migración aplicada.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v)
	return v, err
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("creando schema_migrations: %w", err)
	}
	cur, err := s.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if cur > len(migrations) {
		return fmt.Errorf("la base tiene el esquema %d y esta versión conoce hasta el %d: es de una versión anterior de portero (sin fuentes); borrala y volvé a buscar", cur, len(migrations))
	}
	for i := cur; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migración %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`,
			i+1, s.now().UTC().Format(time.RFC3339)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

const upsertSQL = `INSERT INTO listings (
	id, url, title, property_type, posting_type, operation, price, currency, expenses, expenses_currency,
	total_area_m2, covered_area_m2, rooms, bedrooms, bathrooms, toilets, garages, age_years,
	address, zone, neighborhood, city, province, lat, lon, publisher_id, publisher_name,
	status, reserved, modified_at, published_at, days_online, views, detail_loaded, parser, search_url,
	data, first_seen_at, last_seen_at, scrape_count, first_run_id, source, source_id
) VALUES (?,?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?,?,?, ?,?,?,1,?,?,?)
ON CONFLICT(id) DO UPDATE SET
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
	views=COALESCE(excluded.views, listings.views),
	detail_loaded=MAX(excluded.detail_loaded, listings.detail_loaded),
	parser=excluded.parser, search_url=excluded.search_url,
	data=excluded.data,
	last_seen_at=excluded.last_seen_at, scrape_count=listings.scrape_count+1,
	delisted_at=NULL, delisted_run_id=NULL`

// Write implementa ports.ListingExporter: upsert + historial, en una transacción.
func (s *Store) Write(ctx context.Context, ls ...domain.Listing) error {
	if len(ls) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op tras Commit
	up, err := tx.PrepareContext(ctx, upsertSQL)
	if err != nil {
		return err
	}
	defer up.Close()
	last, err := tx.PrepareContext(ctx, `SELECT amount FROM price_history
		WHERE listing_id=? AND kind=? AND operation=? AND currency=? ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return err
	}
	defer last.Close()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO price_history(listing_id, kind, operation, currency, amount, observed_at, run_id)
		VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	mark, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO run_listings(run_id, listing_id) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer mark.Close()
	detailAt, err := tx.PrepareContext(ctx, `UPDATE listings SET detail_at=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer detailAt.Close()
	stored, err := tx.PrepareContext(ctx, `SELECT data FROM listings WHERE id=? AND detail_loaded=1`)
	if err != nil {
		return err
	}
	defer stored.Close()

	for _, l := range ls {
		if l.Validate() != nil {
			continue
		}
		key := l.Ref().String()
		// fresh: lo que entra es una ficha recién leída. Una tarjeta del
		// listado conserva lo que dio la ficha guardada (descripción,
		// vistas, amenities) y manda en precio, título y estado.
		fresh := l.DetailLoaded
		if !fresh {
			if l, err = keepStoredDetail(ctx, stored, key, l); err != nil {
				return err
			}
		}
		seen := l.ScrapedAt
		if seen.IsZero() {
			seen = s.now()
		}
		ts := seen.UTC().Format(time.RFC3339)
		if _, err := up.ExecContext(ctx, s.args(l, ts)...); err != nil {
			return fmt.Errorf("upsert %s: %w", key, err)
		}
		if s.runID != 0 {
			if _, err := mark.ExecContext(ctx, s.runID, key); err != nil {
				return err
			}
		}
		if fresh {
			if _, err := detailAt.ExecContext(ctx, ts, key); err != nil {
				return err
			}
		}
		if err := s.recordAmounts(ctx, last, ins, key, l, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// recordAmounts suma al historial los precios y expensas de l que cambiaron
// desde la última vez.
func (s *Store) recordAmounts(ctx context.Context, last, ins *sql.Stmt, key string, l domain.Listing, ts string) error {
	type obs struct {
		kind, op, cur string
		amount        float64
	}
	var points []obs
	for _, p := range l.Prices {
		if !p.IsZero() {
			points = append(points, obs{"price", string(p.Operation), string(p.Currency), p.Amount})
		}
	}
	if l.Expenses != nil && !l.Expenses.IsZero() {
		points = append(points, obs{"expenses", "", string(l.Expenses.Currency), l.Expenses.Amount})
	}
	for _, o := range points {
		var prev float64
		err := last.QueryRowContext(ctx, key, o.kind, o.op, o.cur).Scan(&prev)
		if err == nil && prev == o.amount {
			continue
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := ins.ExecContext(ctx, key, o.kind, o.op, o.cur, o.amount, ts, s.runOrNil()); err != nil {
			return err
		}
	}
	return nil
}

// keepStoredDetail completa la tarjeta l con la ficha guardada del mismo
// aviso, si la hay (domain.Listing.KeepDetail).
func keepStoredDetail(ctx context.Context, stored *sql.Stmt, key string, l domain.Listing) (domain.Listing, error) {
	var data string
	err := stored.QueryRowContext(ctx, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, fmt.Errorf("ficha guardada %s: %w", key, err)
	}
	var prev domain.Listing
	if err := json.Unmarshal([]byte(data), &prev); err != nil {
		return l, fmt.Errorf("aviso guardado %s: %w", key, err)
	}
	return l.KeepDetail(prev), nil
}

func (s *Store) args(l domain.Listing, ts string) []any {
	var price, cur, op any
	if p, ok := l.MainPrice(s.op); ok {
		price, cur, op = p.Amount, string(p.Currency), string(p.Operation)
	} else {
		op = string(s.op)
	}
	var exp, expCur any
	if l.Expenses != nil {
		exp, expCur = l.Expenses.Amount, string(l.Expenses.Currency)
	}
	var lat, lon any
	if l.Geo != nil {
		lat, lon = l.Geo.Lat, l.Geo.Lon
	}
	data, _ := json.Marshal(l)
	f := l.Features
	return []any{
		l.Ref().String(), l.URL, l.Title, l.PropertyType, l.PostingType, op, price, cur, exp, expCur,
		fptr(f.TotalAreaM2), fptr(f.CoveredAreaM2), iptr(f.Rooms), iptr(f.Bedrooms), iptr(f.Bathrooms),
		iptr(f.Toilets), iptr(f.Garages), iptr(f.AgeYears),
		l.Location.Address, l.Location.Zone, l.Location.Neighborhood, l.Location.City, l.Location.Province,
		lat, lon, l.Publisher.ID, l.Publisher.Name,
		l.Status, boolInt(l.Reserved), tptr(l.ModifiedAt), tptr(l.PublishedAt), iptr(l.DaysOnline), iptr(l.Views),
		boolInt(l.DetailLoaded), l.Parser, l.SearchURL,
		string(data), ts, ts, s.runOrNil(), string(l.Source), l.ID,
	}
}

// runOrNil devuelve el id de la corrida en curso, o NULL si no hay.
func (s *Store) runOrNil() any {
	if s.runID == 0 {
		return nil
	}
	return s.runID
}

// Close implementa ports.ListingExporter.
func (s *Store) Close() error { return s.db.Close() }

func fptr(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func iptr(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func tptr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
