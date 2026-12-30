-- Dólar oficial, una fila por día de cotización. La última convierte los
-- precios para ordenar y filtrar juntos los avisos en pesos y en dólares.
CREATE TABLE fx_rates (
	day         DATE PRIMARY KEY,
	ars_per_usd DOUBLE PRECISION NOT NULL CHECK (ars_per_usd > 0),
	source      TEXT NOT NULL,
	fetched_at  TIMESTAMPTZ NOT NULL
);
