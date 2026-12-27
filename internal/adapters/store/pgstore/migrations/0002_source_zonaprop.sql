-- El id de la primera fuente pasó de "f1" a "zonaprop". Renombra lo que una
-- base anterior guardó con el id viejo: claves de avisos ("f1/123"), columnas
-- source y el campo "source" de los JSON. En una base nueva no toca nada.

-- Las tablas que referencian listings(id) no tienen ON UPDATE CASCADE: sus
-- claves foráneas se difieren hasta terminar de renombrar a los dos lados.
DO $$
DECLARE c RECORD;
BEGIN
	FOR c IN SELECT conrelid::regclass AS tbl, conname FROM pg_constraint
		WHERE contype = 'f' AND confrelid = 'listings'::regclass LOOP
		EXECUTE format('ALTER TABLE %s ALTER CONSTRAINT %I DEFERRABLE INITIALLY DEFERRED', c.tbl, c.conname);
	END LOOP;
END $$;

UPDATE listings SET id = 'zonaprop/' || source_id, source = 'zonaprop',
	data = replace(data::text, '"source": "f1"', '"source": "zonaprop"')::jsonb
	WHERE source = 'f1';

UPDATE price_history      SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE run_listings       SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE favorite_items     SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE listing_views      SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE comparison_members SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE detail_requests    SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE sitemap_postings   SET listing_id = 'zonaprop/' || substr(listing_id, 4) WHERE listing_id LIKE 'f1/%';
UPDATE comparisons        SET target_id  = 'zonaprop/' || substr(target_id, 4)  WHERE target_id  LIKE 'f1/%';

UPDATE market_counts SET source = 'zonaprop' WHERE source = 'f1';
UPDATE contributions SET source = 'zonaprop' WHERE source = 'f1';
UPDATE sitemap_runs  SET source = 'zonaprop' WHERE source = 'f1';

UPDATE coverage_units    SET query  = replace(query::text,  '"source": "f1"', '"source": "zonaprop"')::jsonb WHERE query::text  LIKE '%"source": "f1"%';
UPDATE crawl_checkpoints SET state  = replace(state::text,  '"source": "f1"', '"source": "zonaprop"')::jsonb WHERE state::text  LIKE '%"source": "f1"%';
UPDATE saved_searches    SET filter = replace(filter::text, '"source": "f1"', '"source": "zonaprop"')::jsonb WHERE filter::text LIKE '%"source": "f1"%';

-- Se validan las claves foráneas y vuelven a ser inmediatas.
SET CONSTRAINTS ALL IMMEDIATE;
DO $$
DECLARE c RECORD;
BEGIN
	FOR c IN SELECT conrelid::regclass AS tbl, conname FROM pg_constraint
		WHERE contype = 'f' AND confrelid = 'listings'::regclass LOOP
		EXECUTE format('ALTER TABLE %s ALTER CONSTRAINT %I NOT DEFERRABLE', c.tbl, c.conname);
	END LOOP;
END $$;
