# Formatos de salida, bases de datos y análisis

## Formatos

`--format` elige la salida de `search` y `crawl`; `-o/--out` el archivo
(stdout si no se indica).

| Formato | Para qué |
|---|---|
| `jsonl` | Un aviso por línea, en streaming. Default. |
| `json` | Un array JSON. |
| `csv` | Columnas planas, para planillas. |
| `parquet` | Columnas tipadas (zstd), para DuckDB, pandas o polars. |
| `sqlite` | Base local con upsert, historial de precios y bajas (ver abajo). |
| `postgres` | Lo mismo en Postgres (`-o postgres://…` o `PORTERO_DATABASE_URL`); es lo que usa el [modo servidor](servidor.md). |

```bash
# CSV a archivo
portero search --operation venta --type casas --location nordelta \
  --price-min 200000 --price-max 400000 --currency USD --format csv -o casas.csv

# Parquet para DuckDB/pandas/polars
portero search --operation venta --type ph --location villa-crespo --pages 3 --format parquet -o ph.parquet
duckdb -c "select neighborhood, median(price_per_m2) from 'ph.parquet' group by 1"
```

Qué campos trae cada aviso: ver [uso-avanzado.md](uso-avanzado.md#qué-datos-salen).

## Exportar a SQLite

`--format sqlite -o archivo.db` (SQLite en Go puro, sin cgo):

- tabla `listings`: un registro por aviso, upsert por id; guarda `first_seen_at`,
  `last_seen_at`, `scrape_count` y el JSON completo en `data`;
- tabla `price_history`: una fila cada vez que cambia el precio o las expensas
  de un aviso;
- vista `price_changes`: precio anterior contra precio actual;
- migraciones versionadas en `schema_migrations`;
- tablas `runs` y `run_listings`: cada `search`/`crawl` a SQLite registra una
  corrida. Cuando una corrida **completa** de una búsqueda ya no ve un aviso
  que estaba en la corrida completa anterior, se marca `delisted_at` (si
  reaparece, se limpia). Las corridas parciales (`--pages` menor al total,
  crawl truncado o cortado) no marcan bajas.

Correr la misma búsqueda todos los días arma la serie histórica:

```bash
portero search --operation alquiler --type oficinas --location belgrano --format sqlite -o out/portero.db
sqlite3 out/portero.db "select listing_id, previous_amount, amount, observed_at from price_changes order by observed_at desc limit 10"
```

## Cambios y estadísticas (`diff`, `stats`)

```bash
# Qué detectó la última corrida: nuevos, bajas y cambios de precio/expensas
portero diff --db out/portero.db
portero diff --db out/portero.db --since 7d --json

# Precio por m² (p25 / mediana / p75) de los avisos activos
portero stats --db out/portero.db --operation venta --group-by barrio,ambientes
# Mezclar pesos y dólares con un tipo de cambio propio (no se consulta ninguna API)
portero stats --db out/portero.db --operation alquiler --currency USD --fx-rate 1200
# Evolución por mes de alta del aviso
portero stats --db out/portero.db --group-by mes --format csv
```

El tipo de cambio se aplica al consultar, no se guarda en la base: así cada
reporte usa el valor que le pases.
