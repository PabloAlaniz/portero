# portero

[![CI](https://github.com/PabloAlaniz/portero/actions/workflows/ci.yml/badge.svg)](https://github.com/PabloAlaniz/portero/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/PabloAlaniz/portero?include_prereleases&sort=semver)](https://github.com/PabloAlaniz/portero/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/pabloalaniz/portero.svg)](https://pkg.go.dev/github.com/pabloalaniz/portero)
[![Licencia: MIT](https://img.shields.io/badge/licencia-MIT-blue.svg)](LICENSE)

*[English summary below](#in-english).*

Scraper inmobiliario y alertas de propiedades para Argentina:
seguimiento de precios de alquiler y venta, historial de cada aviso y avisos
cuando un departamento baja de precio. Código abierto, en Go.

**portero** sigue el mercado inmobiliario como el portero de un edificio: ve
lo que entra, lo que sale y lo que cambia. Buscá departamentos, casas y
oficinas en portales inmobiliarios desde tu computadora, guardalos en una
planilla o base de datos, seguí cómo cambian los precios y recibí un aviso por
Telegram, Slack o webhook cuando aparece algo nuevo, se da de baja o baja de
precio.

Sitio: [portero.ar](https://portero.ar). Proyecto independiente, sin relación
con ningún portal.

> Estado: uso local / experimental. Probado contra Zonaprop el 26/12/2026.

## En un minuto

```bash
go install github.com/pabloalaniz/portero/cmd/portero@latest   # o bajá un binario de Releases
portero app                                                     # una web en tu compu para buscar sin terminal
portero search --operation alquiler --location palermo --ambientes 2 --format csv -o palermo.csv
```

Para recibir un aviso cuando aparece algo nuevo o baja un precio, mirá
[Recibir alertas](#recibir-alertas-watch).

## Fuentes

portero lee avisos de varias **fuentes** (portales inmobiliarios, sitios de
inmobiliarias) a través de un mismo contrato. Búsquedas, base de datos,
alertas, la web y los aportes funcionan igual con cualquiera. Cada fuente
tiene un id corto (`zonaprop`) y el nombre del sitio.

| ID | Nombre | Estado |
|---|---|---|
| `zonaprop` | Zonaprop | soportada |
| `mercadolibre` | MercadoLibre | soportada (CABA; otras zonas con `--url`) |
| `mirandabosch` | Miranda Bosch | soportada (inmobiliaria; todo en dólares) |
| `argenprop` | Argenprop | soportada (necesita Chrome; no se aporta) |

**¿Querés sumar otra?** Cada fuente es un paquete independiente y sumarla no
toca el núcleo. Está todo explicado en [docs/fuentes.md](docs/fuentes.md);
empezá abriendo un issue con la plantilla «Proponer una fuente».

```bash
portero fuentes                            # las fuentes disponibles
portero search --source zonaprop --location palermo
portero search --source mercadolibre --location palermo
```

Sin `--source` se usa la fuente por defecto (hoy `zonaprop`), y con `--url` la
fuente sale de la URL que pegás.

## Instalación

**Con Go 1.27 o más nuevo:**

```bash
go install github.com/pabloalaniz/portero/cmd/portero@latest
```

**Binarios listos:** cada versión publica binarios para Linux, macOS y Windows
en [Releases](https://github.com/PabloAlaniz/portero/releases): bajá el de
tu sistema, descomprimilo y dejá `portero` en tu `PATH`.

**Con Docker** (trae Chromium incluido):

```bash
docker run --rm -v "$PWD/out:/data" ghcr.io/pabloalaniz/portero search --location palermo -o /data/palermo.jsonl
docker run --rm -v "$PWD:/data" ghcr.io/pabloalaniz/portero watch -c /data/searches.yaml
```

Si una fuente te bloquea y querés usar el método de descarga con navegador
(`--fetcher browser`), necesitás Chrome o Chromium instalado. Para compilar
desde el código, ver [CONTRIBUTING.md](CONTRIBUTING.md).

## Empezar sin terminal: `portero app`

```bash
portero app            # abre http://127.0.0.1:7878 en el navegador
portero app --no-open --db ~/portero.db
```

Abre una web en tu computadora con un formulario de búsqueda (operación,
tipo, ubicación, ambientes, precio, o una URL pegada de una fuente). Muestra el avance, los resultados con la variación de precio desde la
primera vez que viste cada aviso, y la ficha de cada uno con su historial.

Cada búsqueda corre como un `portero search` (mismo ritmo, una por vez) y
queda en una base SQLite en tu directorio de configuración. La casilla **«Aportar esta
búsqueda»** viene marcada: la búsqueda se suma a una web compartida (ver
[Aportar](#aportar-a-la-web-compartida)). Desmarcala para que quede
solo en tu compu.

«Tus búsquedas» muestra, de cada una, cuántos avisos tienen la ficha leída
en los últimos 30 días y cuántas faltan. El botón **«Leer»** trae hasta 200
fichas por vez, de la más vieja a la más nueva, sin repetir el listado.

La web escucha solo en tu máquina (127.0.0.1): nadie más de tu red la ve.

## Buscar desde la terminal

```bash
# Departamentos en alquiler en Palermo, 2 páginas
portero search --operation alquiler --type departamentos --location palermo --pages 2

# Casas en venta en San Isidro, 4 o más ambientes, USD 300k–600k, a un CSV
portero search --operation venta --type casas --location san-isidro --ambientes 4+ \
  --price-min 300000 --price-max 600000 --currency USD --format csv -o casas.csv

# Pegar una búsqueda armada en la fuente (la fuente sale de la URL)
portero search --url 'https://www.zonaprop.com.ar/departamentos-venta-belgrano-2-ambientes.html' --pages 3

# Completar los primeros 5 avisos con datos de la ficha (vistas, amenities, fotos grandes…)
portero search --location palermo --details 5

# Traer una búsqueda entera, por grande que sea; si se corta, se retoma
portero crawl --operation alquiler --type departamentos --location palermo --resume -o palermo.jsonl
```

### Filtros

| Filtro | Flag | Valores |
|---|---|---|
| Operación | `--operation` | `venta`, `alquiler`, `alquiler-temporal` |
| Tipo | `--type` | `departamentos`, `casas`, `ph`, `terrenos`, `oficinas` (→ `oficinas-comerciales`), `locales` (→ `locales-comerciales`); también se acepta el slug de la fuente |
| Ubicación | `--location` | barrios de CABA (`palermo`, `belgrano`, `recoleta`, `caballito`, `villa-urquiza`…), `capital-federal`, localidades de GBA (`san-isidro`, `vicente-lopez`, `tigre`…) y cualquier otra ubicación que publique la fuente (`cordoba`, `rosario`, `mendoza`…). Lo más probado es CABA y GBA |
| Ambientes | `--ambientes` | `2` (exacto), `2-3` (rango), `3+` (3 o más) |
| Precio | `--price-min/--price-max --currency ARS\|USD` | rango en pesos o dólares |
| Orden | `--sort` | `precio-ascendente` (default; orden estable para paginar) |
| Dormitorios | `--dormitorios` | `2`, `1-2`, `3+` |
| Baños | `--banos` | mínimo: `1`, `2`… |
| Cocheras | `--cocheras` | mínimo: `1`, `2`… |
| Superficie | `--superficie [--cubierta]` | `50-100` o `50+` m² (total, o cubierta con `--cubierta`) |
| Publicación | `--publicado-dias` | `7` o `15` (últimos N días) |
| Antigüedad | `--antiguedad` | `a-estrenar`, `5`, `10`, `20`, `50` (años como máximo) |
| Apto crédito | `--apto-credito` | solo avisos aptos para crédito hipotecario |

Los flags son los mismos para todas las fuentes; los valores de la tabla son
los de Zonaprop (verificados: operación a precio el 18/10/2026, el resto el
02/11/2026). Cada fuente acepta los que su sitio ofrece. Para lo que no está
en la tabla, armá la búsqueda en la fuente y
pegala con `--url`.

### Dónde quedan los resultados

`--format` elige la salida y `-o` el archivo: `jsonl` (default), `json`, `csv`
(para planillas), `parquet` (DuckDB, pandas) o `sqlite`. Con SQLite, correr la
misma búsqueda todos los días arma el historial de precios y bajas, y
`portero diff` / `portero stats` te muestran qué cambió y el precio por m².
Detalle en [docs/datos.md](docs/datos.md).

## Recibir alertas (`watch`)

Escribí tus búsquedas en un `searches.yaml` (ejemplo comentado en
[`examples/searches.yaml`](examples/searches.yaml)):

```yaml
db: portero-watch.db
interval: 6h
notify:
  - type: telegram
    token: ${PORTERO_TELEGRAM_TOKEN}   # los secretos, por variable de entorno
    chat_id: "${PORTERO_TELEGRAM_CHAT}"
searches:
  - name: 2amb-palermo
    operation: alquiler
    location: palermo
    ambientes: 2
    price_max: 900000
    alert: {price_drops: true, min_change_pct: 3}
```

```bash
portero watch -c searches.yaml --check        # revisa el archivo, sin conectarse
portero watch -c searches.yaml --test-notify  # manda una alerta de prueba
portero watch -c searches.yaml                # queda vigilando cada `interval`
portero watch -c searches.yaml --once         # un solo ciclo (para cron)
```

Canales: Telegram, Slack, webhook o la terminal. La primera vuelta de cada
búsqueda no avisa (todo sería "nuevo"). Más en [docs/alertas.md](docs/alertas.md).

## Aportar a la web compartida

Por defecto, tus búsquedas se suman a una web compartida
([portero.ar](https://portero.ar)) donde cada aviso junta historia que una
sola persona no tiene: precio en el tiempo, días publicado, vistas y bajas.
La primera vez se avisa por pantalla. Si preferís no aportar:

```bash
portero search --location retiro --share=false   # esta búsqueda no se aporta
portero contribute off                           # no aportar nunca (on para volver)
portero contribute status                        # qué se aportó
```

- **Qué se envía:** los avisos encontrados, la búsqueda y una muestra del HTML
  para verificarlos. **No** se envía nombre, email, cookies ni nada de tu
  computadora; la clave que se crea es anónima.
- **El servidor nunca te pide nada:** solo se sube lo que vos elegiste buscar.
- **Nunca rompe tu búsqueda:** si no hay red, queda pendiente y se sube después.

Detalle completo en [docs/aportes.md](docs/aportes.md).

## Si algo falla

| Qué ves | Qué hacer |
|---|---|
| Código de salida `3` o "challenge" | El anti-bot de la fuente te frenó. Esperá un rato, probá `--fetcher browser` (necesita Chrome) o un proxy (`--proxy`). Ver [docs/uso-avanzado.md](docs/uso-avanzado.md#proxies). |
| Código `4` en `portero doctor`, o resultados sin precio o barrio | Probablemente cambió la fuente. Abrí un issue con la salida de `portero doctor`. |
| Código `1` | Error común: revisá el mensaje (flag mal escrito, archivo sin permiso…). |

`portero doctor` hace 2 pedidos a la fuente y te dice si la herramienta sigue
leyendo bien los avisos.

## Ritmo y límites por defecto

La herramienta está hecha para no molestar a las fuentes:

- Espera aleatoria de 4–9 s entre requests (`--delay-min/--delay-max`),
  reintentos con backoff y corte automático tras `--max-challenges` páginas
  bloqueadas seguidas.
- Cada fuente declara un tope de páginas por búsqueda (en Zonaprop, 5;
  `portero fuentes` muestra el de cada una). Las búsquedas más grandes se parten por precio en vez de paginar más
  hondo. `--max-pages-per-search` baja ese tope, nunca lo sube.
- `watch` respeta los mismos delays, el tope de páginas y el intervalo mínimo
  de cada fuente (en Zonaprop, 10 minutos).
- Solo se leen páginas y endpoints públicos, los que el sitio le sirve al
  navegador de cualquier visitante. Nada que pida login, cuenta o token.
- No se extraen teléfonos, WhatsApp ni emails de los anunciantes.

Estas reglas valen para cualquier fuente; las que se sumen tienen que
cumplirlas (ver [docs/fuentes.md](docs/fuentes.md)).

## Uso responsable

portero lee las mismas páginas públicas que ve cualquier persona con un
navegador, a un ritmo bajo. Para eso
sus pedidos se presentan como los de un navegador Chrome, y hay un modo que
usa Chrome de verdad (`--fetcher browser`). Si un sitio verifica el navegador
con un script que corre solo, como a cualquier visitante, ese modo lo deja
correr. No resuelve captchas, no usa cuentas y no cambia de IP para saltar un
bloqueo por su cuenta. Aun así, cada sitio
tiene sus propios términos de uso: **sos responsable de cómo usás la
herramienta y los datos que obtenés**. Está pensada para uso personal
(seguir tu búsqueda, armar tu planilla), no para republicar avisos ni para
cargar a las fuentes. Si un sitio te frena, portero corta: esperá antes de
volver a intentar y no insistas contra un bloqueo.

## Más documentación

- [Uso avanzado](docs/uso-avanzado.md): todos los comandos y flags, proxies, códigos de salida, diagnóstico, qué datos trae cada aviso.
- [Formatos y datos](docs/datos.md): SQLite, Parquet, Postgres, `diff` y `stats`.
- [Alertas](docs/alertas.md): `watch` en detalle.
- [Aportes](docs/aportes.md): cómo funciona la web compartida y su verificación.
- [Modo servidor](docs/servidor.md): cobertura completa en Postgres, interfaz web multiusuario, producción con Docker.
- [Arquitectura](docs/arquitectura.md): diseño interno y cómo extenderlo.
- [Cómo contribuir](CONTRIBUTING.md): compilar, tests, calidad de código, releases.
- [Fuentes](docs/fuentes.md): las disponibles y cómo sumar una.
- [Cuando cambia el HTML de una fuente](docs/cambio-html.md).
- [CHANGELOG](CHANGELOG.md).

## Licencia

[MIT](LICENSE).

## In English

**portero** is an open-source real-estate scraper and price tracker for
Argentina, written in Go. It reads public
listing pages from property portals (today: Zonaprop, MercadoLibre, Miranda Bosch and Argenprop), stores them in
CSV/JSON/Parquet/SQLite/Postgres, keeps the price history of every listing,
and alerts you via Telegram, Slack or webhook when something new shows up,
gets delisted or drops in price.

```bash
go install github.com/pabloalaniz/portero/cmd/portero@latest
portero app        # local web UI at http://127.0.0.1:7878
portero search --operation alquiler --location palermo --format csv -o palermo.csv
```

It is polite by default (4–9 s between requests, per-source page caps, no
internal APIs, no contact data). The CLI and docs are in Spanish; issues and
pull requests in English are welcome too. See [CONTRIBUTING.md](CONTRIBUTING.md)
and [docs/fuentes.md](docs/fuentes.md) to add a new source.
