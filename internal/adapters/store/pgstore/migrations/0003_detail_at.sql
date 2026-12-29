-- Cuándo se leyó por última vez la ficha de cada aviso. detail_loaded solo
-- decía que alguna vez se leyó.
ALTER TABLE listings ADD COLUMN detail_at TIMESTAMPTZ;

-- Avisos que ya tenían ficha: la fecha de la última medición de vistas (que
-- sale de la ficha) o, si la fuente no da vistas, la de la lectura guardada.
-- Nunca posterior a la última vez que se vio el aviso. Los que no tienen
-- ninguna de las dos quedan sin fecha y se vuelven a leer.
UPDATE listings l SET detail_at = LEAST(l.last_seen_at, d.at)
FROM (SELECT id, COALESCE(views_at,
		CASE WHEN data->>'detail_loaded' = 'true' AND data->>'scraped_at' >= '1970'
			THEN (data->>'scraped_at')::timestamptz END) AS at
	FROM listings WHERE detail_loaded) d
WHERE d.id = l.id AND d.at IS NOT NULL;
