-- Esquema inicial de portero. Un aviso se identifica por (fuente, id): la
-- clave `id` de listings es "fuente/id" (domain.ListingRef.String()), y las
-- columnas source y source_id la separan. Las demás tablas referencian esa
-- clave. Nunca edites una migración publicada: agregá un archivo nuevo.


-- ===== listings =====
-- Avisos (upsert por clave), historial de precios y expensas, corridas y bajas.
-- Mismo modelo que sqlitestore, con tipos nativos de Postgres.

CREATE TABLE listings (
	id                TEXT PRIMARY KEY,           -- "fuente/id"
	source            TEXT NOT NULL CHECK (source ~ '^[a-z][a-z0-9]*$'),
	source_id         TEXT NOT NULL,              -- id del aviso en su fuente
	url               TEXT NOT NULL DEFAULT '',
	title             TEXT NOT NULL DEFAULT '',
	property_type     TEXT NOT NULL DEFAULT '',
	posting_type      TEXT NOT NULL DEFAULT '',
	operation         TEXT NOT NULL DEFAULT '',
	price             DOUBLE PRECISION,
	currency          TEXT,
	expenses          DOUBLE PRECISION,
	expenses_currency TEXT,
	total_area_m2     DOUBLE PRECISION,
	covered_area_m2   DOUBLE PRECISION,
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
	lat               DOUBLE PRECISION,
	lon               DOUBLE PRECISION,
	publisher_id      TEXT NOT NULL DEFAULT '',
	publisher_name    TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL DEFAULT '',
	reserved          BOOLEAN NOT NULL DEFAULT FALSE,
	modified_at       TIMESTAMPTZ,
	published_at      TIMESTAMPTZ,
	days_online       INTEGER,
	views             INTEGER,
	detail_loaded     BOOLEAN NOT NULL DEFAULT FALSE,
	parser            TEXT NOT NULL DEFAULT '',  -- parser que lo leyó
	search_url        TEXT NOT NULL DEFAULT '',
	data              JSONB NOT NULL,              -- domain.Listing completo
	first_seen_at     TIMESTAMPTZ NOT NULL,
	last_seen_at      TIMESTAMPTZ NOT NULL,
	scrape_count      INTEGER NOT NULL DEFAULT 1,
	delisted_at       TIMESTAMPTZ,
	first_run_id      BIGINT,                      -- corrida en la que apareció
	delisted_run_id   BIGINT                       -- corrida que lo dio de baja
);
CREATE UNIQUE INDEX idx_listings_source ON listings(source, source_id);
CREATE INDEX idx_listings_segment    ON listings(operation, property_type, neighborhood);
CREATE INDEX idx_listings_op_price   ON listings(operation, currency, price);
CREATE INDEX idx_listings_location   ON listings(city, neighborhood);
CREATE INDEX idx_listings_delisted   ON listings(delisted_at);
CREATE INDEX idx_listings_first_seen ON listings(first_seen_at);
CREATE INDEX idx_listings_last_seen  ON listings(last_seen_at);
CREATE INDEX idx_listings_first_run  ON listings(first_run_id);
CREATE INDEX idx_listings_delisted_run ON listings(delisted_run_id);

CREATE TABLE price_history (
	id          BIGSERIAL PRIMARY KEY,
	listing_id  TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
	kind        TEXT NOT NULL,                   -- 'price' | 'expenses'
	operation   TEXT NOT NULL DEFAULT '',
	currency    TEXT NOT NULL DEFAULT '',
	amount      DOUBLE PRECISION NOT NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	run_id      BIGINT
);
CREATE INDEX idx_price_history_listing ON price_history(listing_id, kind, operation, currency, id);
CREATE INDEX idx_price_history_run ON price_history(run_id);
CREATE INDEX idx_price_history_observed ON price_history(observed_at);

-- Cambios de precio: cada observación contra la anterior de la misma serie.
CREATE VIEW price_changes AS
SELECT listing_id, kind, operation, currency, previous_amount, amount,
       previous_observed_at, observed_at, run_id
FROM (
	SELECT h.listing_id, h.kind, h.operation, h.currency, h.amount, h.observed_at, h.run_id,
	       lag(h.amount)      OVER w AS previous_amount,
	       lag(h.observed_at) OVER w AS previous_observed_at
	FROM price_history h
	WINDOW w AS (PARTITION BY h.listing_id, h.kind, h.operation, h.currency ORDER BY h.id)
) x
WHERE previous_amount IS NOT NULL;

CREATE TABLE runs (
	id          BIGSERIAL PRIMARY KEY,
	search_key  TEXT NOT NULL,                   -- unidad de cobertura o slug de la búsqueda
	started_at  TIMESTAMPTZ NOT NULL,
	finished_at TIMESTAMPTZ,
	complete    BOOLEAN NOT NULL DEFAULT FALSE,  -- recorrió la búsqueda entera
	listings    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_runs_key ON runs(search_key, complete, id);

CREATE TABLE run_listings (
	run_id     BIGINT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	listing_id TEXT NOT NULL,
	PRIMARY KEY (run_id, listing_id)
);


-- ===== coverage_jobs =====
-- Plan de cobertura, cola de jobs de crawl y checkpoints compartidos.

CREATE TABLE coverage_units (
	key              TEXT PRIMARY KEY,           -- también runs.search_key
	query            JSONB NOT NULL,             -- domain.SearchQuery
	every_seconds    BIGINT NOT NULL CHECK (every_seconds >= 3600),
	enabled          BOOLEAN NOT NULL DEFAULT TRUE,
	next_run_at      TIMESTAMPTZ NOT NULL,
	open_run_id      BIGINT REFERENCES runs(id) ON DELETE SET NULL, -- vuelta en curso
	failures         INTEGER NOT NULL DEFAULT 0,
	last_job_id      BIGINT,
	last_complete_at TIMESTAMPTZ,
	created_at       TIMESTAMPTZ NOT NULL,
	updated_at       TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_units_due ON coverage_units(next_run_at) WHERE enabled;

CREATE TABLE jobs (
	id           BIGSERIAL PRIMARY KEY,
	unit_key     TEXT NOT NULL REFERENCES coverage_units(key) ON DELETE CASCADE,
	status       TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'blocked', 'failed')),
	priority     INTEGER NOT NULL DEFAULT 0,
	attempts     INTEGER NOT NULL DEFAULT 0,
	worker       TEXT NOT NULL DEFAULT '',
	requested_by TEXT NOT NULL DEFAULT '',
	enqueued_at  TIMESTAMPTZ NOT NULL,
	started_at   TIMESTAMPTZ,
	heartbeat_at TIMESTAMPTZ,
	finished_at  TIMESTAMPTZ,
	result       JSONB,
	error        TEXT NOT NULL DEFAULT ''
);
-- A lo sumo un job activo por unidad (el scheduler y "correr ahora" no duplican).
CREATE UNIQUE INDEX jobs_one_active ON jobs(unit_key) WHERE status IN ('queued', 'running');
CREATE INDEX idx_jobs_queue ON jobs(priority DESC, id) WHERE status = 'queued';
CREATE INDEX idx_jobs_running ON jobs(heartbeat_at) WHERE status = 'running';
CREATE INDEX idx_jobs_unit ON jobs(unit_key, id DESC);

CREATE TABLE crawl_checkpoints (
	key        TEXT PRIMARY KEY,
	state      JSONB NOT NULL,                   -- domain.CrawlState
	updated_at TIMESTAMPTZ NOT NULL
);


-- ===== users =====
-- Usuarios locales, sesiones y búsquedas guardadas.

CREATE TABLE users (
	id            BIGSERIAL PRIMARY KEY,
	email         TEXT NOT NULL,                 -- en minúsculas
	name          TEXT NOT NULL DEFAULT '',
	password_hash TEXT NOT NULL,                 -- bcrypt
	role          TEXT NOT NULL CHECK (role IN ('admin', 'user')),
	created_at    TIMESTAMPTZ NOT NULL,
	disabled_at   TIMESTAMPTZ
);
CREATE UNIQUE INDEX users_email ON users(email);

CREATE TABLE sessions (
	token_hash   BYTEA PRIMARY KEY,              -- sha256 del token de la cookie
	user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf         TEXT NOT NULL,
	user_agent   TEXT NOT NULL DEFAULT '',
	created_at   TIMESTAMPTZ NOT NULL,
	expires_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expires ON sessions(expires_at);

CREATE TABLE saved_searches (
	id         BIGSERIAL PRIMARY KEY,
	user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	filter     JSONB NOT NULL,                   -- domain.ListingFilter
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX saved_searches_user ON saved_searches(user_id, id);

-- Consultas por barrio/tipo sobre avisos activos.
CREATE INDEX idx_listings_active_segment ON listings(operation, neighborhood, property_type) WHERE delisted_at IS NULL;


-- ===== favorites =====
-- Listas de avisos favoritos de cada usuario.

CREATE TABLE favorite_lists (
	id         BIGSERIAL PRIMARY KEY,
	user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	UNIQUE (user_id, name)
);

CREATE TABLE favorite_items (
	list_id        BIGINT NOT NULL REFERENCES favorite_lists(id) ON DELETE CASCADE,
	listing_id     TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
	added_at       TIMESTAMPTZ NOT NULL,
	added_price    DOUBLE PRECISION,             -- precio al guardarlo
	added_currency TEXT,
	note           TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (list_id, listing_id)
);
CREATE INDEX favorite_items_listing ON favorite_items(listing_id);


-- ===== counts =====
-- Unidades de conteo: en vez de recorrer la búsqueda, se lee el total de
-- avisos de su primera página (1 pedido) y se guarda la serie.

ALTER TABLE coverage_units ADD COLUMN mode TEXT NOT NULL DEFAULT 'crawl' CHECK (mode IN ('crawl', 'count'));

CREATE TABLE market_counts (
	id            BIGSERIAL PRIMARY KEY,
	unit_key      TEXT NOT NULL REFERENCES coverage_units(key) ON DELETE CASCADE,
	source        TEXT NOT NULL,              -- la fuente que informa el total
	operation     TEXT NOT NULL,
	property_type TEXT NOT NULL,              -- slug de la búsqueda (departamentos, ph…)
	location      TEXT NOT NULL,              -- slug (capital-federal)
	total         INTEGER NOT NULL,
	observed_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_market_counts_series ON market_counts(source, location, property_type, operation, observed_at);


-- ===== views =====
-- Vistas de cada aviso (se leen de su ficha): historial y las dos últimas
-- mediciones en la fila del aviso para ordenar y comparar rápido.

ALTER TABLE listings ADD COLUMN views_at TIMESTAMPTZ;
ALTER TABLE listings ADD COLUMN prev_views INTEGER;
ALTER TABLE listings ADD COLUMN prev_views_at TIMESTAMPTZ;

CREATE TABLE listing_views (
	listing_id  TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
	views       INTEGER NOT NULL,
	days_online INTEGER,
	observed_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (listing_id, observed_at)
);

CREATE INDEX idx_listings_views ON listings(views DESC NULLS LAST) WHERE delisted_at IS NULL;

ALTER TABLE coverage_units ADD COLUMN views BOOLEAN NOT NULL DEFAULT FALSE;


-- ===== comparisons =====
-- Comparaciones: un aviso contra los similares de su zona, seguidos en el
-- tiempo, y la cola de fichas a leer (vistas, días publicado, precio).


-- Prefiltro por rectángulo para buscar avisos cerca de un punto (la
-- distancia exacta se calcula después, sobre pocos avisos).
CREATE INDEX idx_listings_geo ON listings(lat, lon) WHERE lat IS NOT NULL AND lon IS NOT NULL;

CREATE TABLE comparisons (
	id                    BIGSERIAL PRIMARY KEY,
	user_id               BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	target_id             TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
	criteria              JSONB NOT NULL,        -- domain.CompareCriteria
	created_at            TIMESTAMPTZ NOT NULL,
	refresh_every_seconds BIGINT NOT NULL DEFAULT 86400 CHECK (refresh_every_seconds >= 3600),
	next_refresh_at       TIMESTAMPTZ NOT NULL,
	last_refreshed_at     TIMESTAMPTZ,
	enabled               BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX idx_comparisons_user ON comparisons(user_id, id DESC);
CREATE INDEX idx_comparisons_due ON comparisons(next_refresh_at) WHERE enabled;

-- El grupo queda fijo (para que la historia sea comparable); cada refresco
-- suma los avisos nuevos de la zona que cumplen los criterios.
CREATE TABLE comparison_members (
	comparison_id BIGINT NOT NULL REFERENCES comparisons(id) ON DELETE CASCADE,
	listing_id    TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
	added_at      TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (comparison_id, listing_id)
);
CREATE INDEX idx_comparison_members_listing ON comparison_members(listing_id);

-- Fichas pendientes de leer, una fila por aviso (pedirla de nuevo solo sube
-- la prioridad). Los workers las toman cuando no hay jobs de cobertura.
CREATE TABLE detail_requests (
	listing_id   TEXT PRIMARY KEY REFERENCES listings(id) ON DELETE CASCADE,
	status       TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed')),
	priority     INTEGER NOT NULL DEFAULT 0,
	attempts     INTEGER NOT NULL DEFAULT 0,
	worker       TEXT NOT NULL DEFAULT '',
	requested_at TIMESTAMPTZ NOT NULL,
	not_before   TIMESTAMPTZ NOT NULL,           -- reintento con espera
	heartbeat_at TIMESTAMPTZ,
	finished_at  TIMESTAMPTZ,
	error        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_detail_requests_queue ON detail_requests(priority DESC, requested_at) WHERE status = 'queued';


-- ===== comparison_share =====
-- Link de solo lectura de una comparación (/c/<token>): se abre sin cuenta.
-- NULL = no compartida; revocar vuelve a NULL.
ALTER TABLE comparisons ADD COLUMN share_token TEXT;
CREATE UNIQUE INDEX idx_comparisons_share ON comparisons(share_token) WHERE share_token IS NOT NULL;


-- ===== amenity_tags =====
-- Amenities canónicos de cada aviso (domain.AmenityTags): los de la ficha más
-- los detectados en la descripción. amenity_tags_auto son los que salen solo
-- de la descripción. amenity_tags_v es la versión del diccionario con que se
-- calcularon (domain.AmenityTagsVersion): al arrancar se re-etiquetan las
-- filas atrasadas, en Go (el detector no se puede expresar en SQL).
ALTER TABLE listings
	ADD COLUMN amenity_tags      TEXT[]   NOT NULL DEFAULT '{}',
	ADD COLUMN amenity_tags_auto TEXT[]   NOT NULL DEFAULT '{}',
	ADD COLUMN amenity_tags_v    SMALLINT NOT NULL DEFAULT 0;
CREATE INDEX idx_listings_amenity_tags ON listings USING GIN (amenity_tags);


-- ===== contributions =====
-- Aportes de la comunidad: quien corre la herramienta en su computadora sube
-- los avisos de sus propias búsquedas. Las claves son anónimas: se guarda
-- solo su hash.
CREATE TABLE contributors (
	id          BIGSERIAL PRIMARY KEY,
	key_hash    TEXT NOT NULL UNIQUE,
	created_at  TIMESTAMPTZ NOT NULL,
	disabled_at TIMESTAMPTZ
);

CREATE TABLE contributions (
	id             BIGSERIAL PRIMARY KEY,
	contributor_id BIGINT NOT NULL REFERENCES contributors(id),
	source         TEXT NOT NULL,                   -- la fuente de los avisos (zonaprop…)
	search_key     TEXT NOT NULL,
	command        TEXT NOT NULL DEFAULT '',
	client_version TEXT NOT NULL DEFAULT '',
	started_at     TIMESTAMPTZ,
	finished_at    TIMESTAMPTZ,
	complete       BOOLEAN NOT NULL DEFAULT FALSE,  -- lo que dice el cliente
	listings       INTEGER NOT NULL DEFAULT 0,
	evidence       INTEGER NOT NULL DEFAULT 0,
	status         TEXT NOT NULL,                   -- accepted | quarantined
	reason         TEXT NOT NULL DEFAULT '',
	checked        INTEGER NOT NULL DEFAULT 0,
	mismatched     INTEGER NOT NULL DEFAULT 0,
	received_at    TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_contributions_contributor ON contributions(contributor_id, id);
CREATE INDEX idx_contributions_key ON contributions(search_key, received_at);

-- La corrida que escribió los avisos de un aporte aceptado. Por run_listings
-- se sabe qué aportes vieron cada aviso.
ALTER TABLE runs ADD COLUMN contribution_id BIGINT REFERENCES contributions(id);
CREATE INDEX idx_runs_contribution ON runs(contribution_id) WHERE contribution_id IS NOT NULL;


-- ===== sitemap =====
-- Avisos vistos en el sitemap del sitio (todo el país, ventana de ~7 días).
-- No traen precio ni zona: dicen qué se publicó y cuándo.
CREATE TABLE sitemap_postings (
	listing_id    TEXT PRIMARY KEY,
	url           TEXT NOT NULL,
	lastmod       DATE,
	first_seen_at TIMESTAMPTZ NOT NULL,
	last_seen_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_sitemap_postings_lastmod ON sitemap_postings(lastmod);

CREATE TABLE sitemap_runs (
	id      BIGSERIAL PRIMARY KEY,
	source  TEXT NOT NULL,
	at      TIMESTAMPTZ NOT NULL,
	files   INTEGER NOT NULL,
	entries INTEGER NOT NULL,
	new     INTEGER NOT NULL
);

-- Frescura por zona: aportes aceptados recientes.
CREATE INDEX idx_contributions_received ON contributions(received_at) WHERE status = 'accepted';
