package sqlitestore

// migrations se aplican en orden y una sola vez (tabla schema_migrations).
// Nunca edites una migración ya publicada: agregá una nueva al final.
//
// La 1 es el esquema inicial de portero. Un aviso se identifica por (fuente,
// id): la clave `id` de listings es "fuente/id" (domain.ListingRef.String())
// y las columnas source y source_id la separan.
var migrations = []string{
	`CREATE TABLE listings (
		id                TEXT PRIMARY KEY,           -- "fuente/id"
		source            TEXT NOT NULL CHECK (source <> ''),
		source_id         TEXT NOT NULL,              -- id del aviso en su fuente
		url               TEXT NOT NULL DEFAULT '',
		title             TEXT NOT NULL DEFAULT '',
		property_type     TEXT NOT NULL DEFAULT '',
		posting_type      TEXT NOT NULL DEFAULT '',
		operation         TEXT NOT NULL DEFAULT '',
		price             REAL,
		currency          TEXT,
		expenses          REAL,
		expenses_currency TEXT,
		total_area_m2     REAL,
		covered_area_m2   REAL,
		rooms             INTEGER,
		bedrooms          INTEGER,
		bathrooms         INTEGER,
		toilets           INTEGER,
		garages           INTEGER,
		age_years         INTEGER,
		address           TEXT NOT NULL DEFAULT '',
		zone              TEXT NOT NULL DEFAULT '',
		neighborhood      TEXT NOT NULL DEFAULT '',
		city              TEXT NOT NULL DEFAULT '',
		province          TEXT NOT NULL DEFAULT '',
		lat               REAL,
		lon               REAL,
		publisher_id      TEXT NOT NULL DEFAULT '',
		publisher_name    TEXT NOT NULL DEFAULT '',
		status            TEXT NOT NULL DEFAULT '',
		reserved          INTEGER NOT NULL DEFAULT 0,
		modified_at       TEXT,
		published_at      TEXT,
		days_online       INTEGER,
		views             INTEGER,
		detail_loaded     INTEGER NOT NULL DEFAULT 0,
		parser            TEXT NOT NULL DEFAULT '',  -- parser que lo leyó
		search_url        TEXT NOT NULL DEFAULT '',
		data              TEXT NOT NULL,           -- domain.Listing completo en JSON
		first_seen_at     TEXT NOT NULL,
		last_seen_at      TEXT NOT NULL,
		scrape_count      INTEGER NOT NULL DEFAULT 1
	);
	CREATE UNIQUE INDEX idx_listings_source ON listings(source, source_id);
	CREATE INDEX idx_listings_location ON listings(city, neighborhood);
	CREATE INDEX idx_listings_op_price ON listings(operation, currency, price);
	CREATE TABLE price_history (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		listing_id  TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
		kind        TEXT NOT NULL,                 -- 'price' | 'expenses'
		operation   TEXT NOT NULL DEFAULT '',
		currency    TEXT NOT NULL DEFAULT '',
		amount      REAL NOT NULL,
		observed_at TEXT NOT NULL
	);
	CREATE INDEX idx_price_history_listing ON price_history(listing_id, kind, operation, currency, id);

	CREATE VIEW price_changes AS
	SELECT h.listing_id, h.kind, h.operation, h.currency,
	       prev.amount AS previous_amount, h.amount AS amount,
	       prev.observed_at AS previous_observed_at, h.observed_at AS observed_at
	FROM price_history h
	JOIN price_history prev ON prev.id = (
		SELECT p.id FROM price_history p
		WHERE p.listing_id = h.listing_id AND p.kind = h.kind
		  AND p.operation = h.operation AND p.currency = h.currency AND p.id < h.id
		ORDER BY p.id DESC LIMIT 1);

	CREATE TABLE runs (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		search_key  TEXT NOT NULL,            -- slug de la búsqueda raíz
		started_at  TEXT NOT NULL,
		finished_at TEXT,
		complete    INTEGER NOT NULL DEFAULT 0, -- 1 si recorrió la búsqueda entera
		listings    INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX idx_runs_key ON runs(search_key, complete, id);
	CREATE TABLE run_listings (
		run_id     INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
		listing_id TEXT NOT NULL,
		PRIMARY KEY (run_id, listing_id)
	) WITHOUT ROWID;
	ALTER TABLE listings ADD COLUMN delisted_at TEXT;
	ALTER TABLE listings ADD COLUMN first_run_id INTEGER;    -- corrida en la que apareció
	ALTER TABLE listings ADD COLUMN delisted_run_id INTEGER; -- corrida que lo dio de baja
	ALTER TABLE price_history ADD COLUMN run_id INTEGER;
	CREATE INDEX idx_listings_delisted ON listings(delisted_at);
	CREATE INDEX idx_listings_first_seen ON listings(first_seen_at);
	CREATE INDEX idx_listings_first_run ON listings(first_run_id);
	CREATE INDEX idx_listings_delisted_run ON listings(delisted_run_id);
	CREATE INDEX idx_price_history_run ON price_history(run_id);

	ALTER TABLE listings ADD COLUMN detail_at TEXT;`,

	// 4: último intento fallido de leer la ficha (para no insistir siempre
	// con las mismas).
	`ALTER TABLE listings ADD COLUMN detail_tried_at TEXT;`,
}
