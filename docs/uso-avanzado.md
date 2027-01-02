# Uso avanzado de la CLI

Referencia de comandos, flags, proxies y diagnóstico. Para empezar, mirá el
[README](../README.md).

## Ejemplos

```bash
# 2 páginas de departamentos en alquiler en Palermo, JSONL a stdout
portero search --operation alquiler --type departamentos --location palermo --pages 2 --fetcher http --format jsonl

# Casas en venta en San Isidro, 4 o más ambientes, USD 300k–600k
portero search --operation venta --type casas --location san-isidro --ambientes 4+ \
  --price-min 300000 --price-max 600000 --currency USD

# Pegar una búsqueda armada en la fuente (filtros que la CLI no modela)
portero search --url '/departamentos-venta-belgrano-2-ambientes.html' --pages 3

# Completar los primeros 5 avisos con datos de la ficha (vistas, amenities, fotos grandes…)
portero search --location palermo --details 5

# Crawl completo: parte por precio lo que no entra en el tope de páginas de la fuente, deduplica y
# guarda checkpoint; si se corta, se vuelve a correr igual y sigue donde quedó
portero crawl --operation alquiler --type departamentos --location palermo --resume -o palermo.jsonl

# Varias zonas en una sola corrida: una después de la otra, cada una con su
# checkpoint, su aporte y su archivo ({location}). Si una falla se reintenta
# después de una espera (--zone-retries, --zone-retry-wait) y la cola sigue
# con las demás; al volver a correrlo, --skip-completed saltea las ya hechas
portero crawl --operation venta --type inmuebles --location palermo,belgrano,nunez \
  --resume --skip-completed -o 'datos/{location}.jsonl'

# Ficha individual (id o URL)
portero detail 48845214 --format json

# HTML crudo de una página de una fuente (fixtures para tests; ver cambio-html.md)
portero fetch /departamentos-alquiler-palermo.html -o pagina.html.gz

# Cambiar de método de descarga sin tocar nada más
portero search --location palermo --fetcher browser --browser-tabs 2
portero fetchers   # lista los disponibles

# Salir por un proxy propio (http, https o socks5; usuario:clave opcional)
portero search --location palermo --proxy socks5://127.0.0.1:1080
```

Formatos de salida, SQLite, `diff` y `stats`: [datos.md](datos.md).
Alertas: [alertas.md](alertas.md).

## Flags globales y variables de entorno

Flags útiles: `--source zonaprop` (fuente; ver `portero fuentes`), `--fetcher http|tls-client|browser|plain`,
`--delay-min/--delay-max` (espera aleatoria entre requests, default 4–9 s),
`--retries`, `--profile chrome|firefox|safari`, `--format jsonl|json|csv|parquet|sqlite`,
`-o/--out`, `--log-level`, `--log-format json`, `--browser-tabs`,
`--challenge-wait`, `--proxy`, `--proxies`, `--proxy-file`, `--proxy-cooldown`.
También se pueden usar variables de entorno `PORTERO_SOURCE`, `PORTERO_FETCHER`,
`PORTERO_PROXY`, `PORTERO_PROXIES`, `PORTERO_PROXY_FILE`, `PORTERO_DELAY_MIN`, etc.

Cada fuente lee su sitio de siempre. Para apuntarla a otro (un sitio local
de prueba), usá `PORTERO_SOURCE_<ID>_BASE_URL` (p. ej.
`PORTERO_SOURCE_ZONAPROP_BASE_URL`) o `--base-url`, que aplica a la fuente elegida.

Sin `--fetcher`, cada fuente usa el método que necesita (`http`; `browser` en
Argenprop). El fetcher `browser` necesita Chrome o Chromium instalado.

## Filtros: orden canónico de la URL (Zonaprop)

Los filtros de dormitorios en adelante (ver la tabla del README) se
verificaron el 02/11/2026: Zonaprop aplica cada uno (según su propio estado)
y, combinados, los acepta en este orden canónico (una URL desordenada
redirige a este orden):
`…-<ubicación>-con-apto-credito-<baños>-<habitaciones>-<ambientes>-<cocheras>-<m²>-<publicado>-<antigüedad>-<precio>-<orden>`.
Se pueden volver a verificar con `PORTERO_LIVE_TEST=1` (ver
[CONTRIBUTING.md](../CONTRIBUTING.md#tests-contra-las-fuentes-reales)).

## Proxies

- `--proxy URL`: un proxy único.
- `--proxies a,b,c` o `--proxy-file lista.txt` (un proxy por línea, `#` para
  comentarios): rotación. Se usa un proxy por vez ("sticky"). Se rota ante un
  challenge, un 429/403 o una falla del proxy, y el proxy que falló descansa
  `--proxy-cooldown` (default 10 min).
- Esquemas: `http://`, `https://`, `socks5://`, `socks5h://`, con `usuario:clave@`
  opcional.
- Funciona con los fetchers `http`, `tls-client`, `plain` y `browser`. En
  `browser`, la autenticación se resuelve por CDP. Chrome no soporta SOCKS5 con
  usuario y clave.
- No incluye proxies ni servicios pagos: es solo el mecanismo.

## Códigos de salida

| Código | Significado |
|---|---|
| `0` | ok |
| `1` | error |
| `3` | bloqueado por el anti-bot (challenge de Cloudflare o AWS WAF) |
| `4` | cambió la estructura de la fuente (`doctor`) |
| `130` | cancelado con Ctrl-C |

## Diagnóstico y métricas

```bash
# ¿Siguen funcionando los parsers? 2 requests (listado + ficha)
portero doctor
portero doctor --location belgrano --operation venta --json

# Resumen JSON de cualquier corrida (requests, reintentos, challenges,
# páginas con parser de respaldo, resultado, error y código de salida)
portero search --location palermo --stats-out stats.json
```

Al terminar, cada comando loguea sus métricas. Si una página la lee el
parser de respaldo (`dom`) en vez del principal, queda un warning: suele ser
la primera señal de que cambió el HTML (ver [cambio-html.md](cambio-html.md)).
El workflow `drift.yml` corre `doctor` los lunes y abre un issue si la
estructura cambió.

## Qué datos salen

Cada aviso (`domain.Listing`) trae: id, URL canónica, título, tipo, precios por
operación y moneda, expensas, superficie total/cubierta, ambientes, dormitorios,
baños, cocheras, antigüedad, características extra, dirección, zona/barrio/
ciudad, ids de ubicación, lat/lon, fotos, inmobiliaria, estado, reservado,
fecha de modificación y metadatos de scraping. Con `--details` o `detail` se
suman descripción completa, amenities, fecha de publicación, días online y
vistas. No se extraen teléfonos ni WhatsApp de los anunciantes (no están en el
HTML del listado; requieren el flujo de contacto).
