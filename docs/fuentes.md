# Fuentes

portero lee avisos de **fuentes**: portales inmobiliarios, sitios de
inmobiliarias, cualquier lugar que publique avisos en páginas públicas.
Cada fuente es un paquete independiente que implementa el mismo contrato
(`ports.Source`). Los casos de uso, la base, la web, las alertas y los aportes
funcionan igual con cualquiera.

| ID | Nombre | Estado | Capacidades |
|---|---|---|---|
| `zonaprop` | Zonaprop | soportada | búsqueda, ficha, `--url`, sitemap |
| `mercadolibre` | MercadoLibre | soportada | búsqueda, ficha, `--url` |
| `mirandabosch` | Miranda Bosch | soportada | búsqueda, ficha, `--url` |
| `argenprop` | Argenprop | soportada (necesita Chrome) | búsqueda, ficha, `--url` |
| … | ¿la tuya? | | |

`portero fuentes` muestra las registradas en tu versión.

### MercadoLibre

- **Ubicaciones**: las zonas del sitio (`capital-federal`, `gba-norte`,
  `cordoba`, `santa-fe`…) y sus ciudades (`tigre`, `villa-carlos-paz`,
  `rosario`…); en Capital Federal, los barrios (`palermo`, `villa-urquiza`…).
  Si un nombre está en más de una zona gana el barrio de Capital Federal
  (`belgrano`); si no, la búsqueda se rechaza y hay que pegar la URL con
  `--url` (`la-plata` está en GBA Sur y en el interior). Lo mismo para un
  barrio de otra ciudad.
- **Filtros**: tipo (departamentos, casas, ph, terrenos, oficinas, quintas),
  operación,
  ambientes y dormitorios (un valor exacto o «N o más») y precio. Los demás
  filtros, también con `--url`.
- **Orden**: por precio o por relevancia; no ordena por fecha de publicación.
  En `watch` hay que poner `sort: precio-ascendente` en las búsquedas de esta
  fuente.
- **Ids**: el del sitio, `MLA` y el número (`mercadolibre/MLA2293165695`).
- Las búsquedas salen de `inmuebles.mercadolibre.com.ar` y cada ficha del
  host de su tipo (`departamento.`, `casa.`…): todos son de la fuente.
- **Código**: la fuente es un adaptador fino. La gramática de URLs y la
  lectura de listados y fichas están en la librería
  [`mercadolibre-scraper/go`](https://github.com/PabloAlaniz/MercadoLibre-Scraper/tree/main/go),
  que lee cada página por capas (JSON embebido, JSON-LD, HTML). Un cambio del
  sitio se arregla ahí y acá se actualiza la versión.

### Miranda Bosch

Una inmobiliaria de Buenos Aires: unos cientos de avisos, casi todos en
Capital Federal y GBA Norte.

- **De dónde salen los avisos**: de la API pública del sitio
  (`sitemiddle.mirandabosch.com`), la misma que usa su web. Las búsquedas son
  `/properties/search` y un aviso, `/properties/<id>`. La ficha de la web
  (`www.mirandabosch.com/…_MB<id>`) trae los mismos datos embebidos y también
  se lee: es la URL que se guarda de cada aviso.
- **Ubicaciones**: los barrios de Capital Federal (`palermo`, `recoleta`,
  `belgrano`…), sus zonas (`palermo-chico`, `las-canitas`, `barrio-norte`…),
  `capital-federal`, `gba-norte`, `gba-oeste`, `gba-sur` y algunos lugares de
  GBA Norte. `palermo` es la zona entera, con Palermo Chico, Hollywood y Soho.
  Cualquier otra ubicación del sitio se busca por su id: `ubicacion-<id>`.
- **Filtros**: tipo (departamentos, casas, ph, terrenos, quintas, cocheras,
  oficinas, locales), operación, ambientes y dormitorios (un valor o un rango
  hasta 8; no hay «N o más») y precio. Oficinas y locales salen de la búsqueda
  comercial del sitio, que está aparte: una búsqueda sin tipo trae solo lo
  residencial.
- **Precios**: el sitio publica y filtra todo en dólares, también los
  alquileres. Un rango en pesos se rechaza.
- **Orden**: por precio o por fecha de publicación.
- **`--url`**: una búsqueda de la web (`/residencial/venta-palermo-de-2-ambientes`,
  `/comercial/oficinas-alquiler`) o de la API. De la web se leen tipo,
  operación, ubicaciones, ambientes, dormitorios, precio y orden; los demás
  filtros (baños, cocheras, superficie), pegando la URL de la API.
- **Ids**: el número del sitio (`mirandabosch/2874461`).
- **Sin datos de contacto**: como en todas las fuentes, no se leen datos de
  contacto; el anunciante es siempre «Miranda Bosch» y la dirección, la
  redondeada que muestra la web. Los fixtures se guardan sin esos datos:
  después de `portero fetch`, pasales
  `python3 scripts/scrub-fixtures-mirandabosch.py testdata/mirandabosch/<archivo>.gz`
  (un test lo controla).
- **Fixtures**: `portero fetch` completa las rutas con la URL de la web; para
  guardar una respuesta de la API, pasale la URL entera.

### Argenprop

- **Necesita Chrome o Chromium**: la fuente usa el fetcher `browser` sin que
  haya que pedirlo. Si aparece un captcha, portero corta con código 3.
- **No se aporta**: los avisos quedan en tu salida local. Antes de usarla,
  revisá los términos de uso y el `robots.txt` del sitio.
- **Páginas**: hasta 3 por búsqueda; lo que no entra se parte por precio en
  dólares.
- **Ubicaciones**: el slug del sitio. En CABA, los barrios (`recoleta`,
  `palermo`…); en GBA casi siempre es `partido-de-<nombre>` (`tigre` y `pilar`
  se traducen solos). Con un nombre que no conoce, el sitio redirige a una
  búsqueda más amplia y portero la descarta.
- **Filtros**: tipo (departamentos, casas, ph, terrenos, oficinas, locales,
  quintas, cocheras, galpones, campos, hoteles, negocios-especiales),
  operación, ambientes y dormitorios (de 1 a 4 exactos, o `5+`),
  `--cocheras 1` y precio con `--currency USD`, que también trae los avisos en
  pesos, convertidos por el sitio. Los demás, con `--url`.
- **Búsquedas sin resultados**: el sitio contesta 404 y portero lo informa como
  error `HTTP 404`.
- **Precio**: un aviso con «Consultar precio» queda sin precio.
- **Orden**: ordenado por precio, los avisos que empatan cambian de página y
  algunos no aparecen. `crawl` recorre por fecha de publicación, salvo que le pongas un tope de páginas o de avisos.
- **Páginas incompletas**: a veces el sitio sirve menos de 20 avisos en una
  página, así que se leen algunos menos que el total que anuncia.

## Ids y nombres

Cada fuente tiene un id corto y estable, el nombre del sitio en minúsculas (`zonaprop`), que es el que va en los
datos (`zonaprop/48845214`), la CLI (`--source zonaprop`) y la config, y un nombre visible:
el del sitio («Zonaprop»). portero es un proyecto independiente, sin relación
con ninguno de los sitios que lee.

## Sumar una fuente

Una fuente nueva **no cambia el contrato base**: ni `internal/domain`, ni
`internal/ports`, ni `internal/usecase`, ni la base, ni la web. Si para sumarla
necesitás tocar alguno, abrí un issue antes: es un cambio de contrato y se
discute aparte.

### 0. Proponela

Abrí un issue con la plantilla **Proponer una fuente**. Antes de escribir
código hay que confirmar que la fuente cumple la política:

- **Solo páginas y endpoints públicos**: lo que el sitio le sirve al
  navegador de cualquier visitante, sea HTML o la API de la que su web saca
  los avisos. No se usa nada que pida login, cuenta o token.
- **Tope de páginas por búsqueda**: cada fuente declara en su código cuántas
  páginas de una misma búsqueda se piden como máximo; lo que no entra se
  parte por precio.
- **Ritmo bajo**: el mismo de siempre (4–9 s entre pedidos por defecto) y
  corte ante bloqueos repetidos. Los pedidos se presentan como los de un
  navegador (el método por defecto imita a Chrome, y `--fetcher browser` usa
  Chrome de verdad). Vale dejar que Chrome corra la verificación automática que
  pasa cualquier visitante; no se resuelven captchas, no se usan cuentas y una
  fuente no puede depender de cambiar de IP para saltar un bloqueo.
- **Sin datos personales de contacto** de los anunciantes (teléfonos,
  WhatsApp, emails).

### 1. Elegí el id

El nombre del sitio en minúsculas, solo letras y dígitos, sin puntos ni guiones (para `www.mi-sitio.com.ar`, `misitio`). Tiene que estar libre en `portero fuentes`.
El nombre visible es el del sitio.

### 2. Creá el paquete

```text
internal/sources/misitio/
├── misitio.go            # ID, Name, DefaultBaseURL, New y los métodos de ports.Source
├── misitio_test.go       # sourcetest.Run con tus fixtures
└── internal/        # lo propio de la fuente: URLs, parsers… (nadie más lo importa)
testdata/misitio/         # páginas reales guardadas con `portero fetch`
```

El contrato (`internal/ports/source.go`):

```go
type Source interface {
    Info() SourceInfo     // ID "misitio", Name "<Sitio>", BaseURL, PhotoHosts (dominios de sus fotos)
    Policy() SourcePolicy // avisos por página, tope de páginas, partición por precio, intervalo de watch
    SearchURL(q domain.SearchQuery, page int) (string, error)
    DetailURL(idOrURL string) (string, error)
    ListingID(rawURL string) (id string, ok bool) // ¿es una ficha mía? ¿qué id tiene?
    Owns(rawURL string) bool                      // ¿es una URL de mi sitio?
    ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error)
    ParseDetail(body []byte, pageURL string) (domain.Listing, error)
}
```

Un esqueleto:

```go
// Package misitio es <Sitio>: <qué tipo de sitio es>.
package misitio

const (
    ID             domain.SourceID = "misitio"
    Name                           = "<Sitio>"
    DefaultBaseURL                 = "https://…"
)

func New(baseURL string) (*Source, error) { … }
```

Algunas reglas:

- **Traducí el vocabulario canónico.** `domain.SearchQuery` trae operación,
  tipo (`departamentos`, `casas`, `ph`…, ver `domain.NormalizePropertyType`),
  ubicación (`domain.Slugify`), ambientes, precio y filtros. Tu `SearchURL`
  los traduce al formato del sitio. Si el sitio no admite algún filtro o
  valor, devolvé un error que envuelva `domain.ErrInvalidQuery`, en vez de
  ignorarlo.
- **Marcá cada aviso** con `Source = ID` y `Parser` = el parser que lo leyó.
  `ID` es el id del aviso **en tu fuente**; portero lo combina con la fuente
  (`misitio/123`) para que no choque con otras.
- **Política (`SourcePolicy`).** `PageSize` (avisos por página),
  `MaxPagesPerSearch` (el tope de páginas por búsqueda; los casos de uso
  nunca piden más), `PriceSplit` (si partir una
  búsqueda en dos rangos de precio la cubre entera: la fuente filtra por
  precio y convierte entre monedas; si no, las búsquedas largas se truncan)
  y `MinWatchInterval`. Si el sitio lo necesita, también `Fetcher` (el método
  de descarga, p. ej. `browser`), `SplitCurrency` (la moneda en que se parte),
  `StableSort` (el orden que no
  saltea avisos al paginar), `NotFoundIsEmpty` (contesta 404 a una búsqueda sin resultados) y `Private`
  (sus avisos no se aportan a la web compartida).
- **Informá el total.** `ParseListingPage` tiene que llenar
  `Paging.TotalPages` (0 solo si no hay resultados): con eso se sabe si una
  vuelta fue completa y se pueden marcar bajas. Sin total, nunca se marcan.
- **Sin datos que reconocer, `ports.ErrNoData`.** Si una página no tiene
  avisos reconocibles, devolvé ese error (o uno que lo envuelva) y no una
  página vacía.
- **Usá `sourcekit` para lo genérico:** `Chain` (parser principal con
  respaldos), `jsobject` (objetos JS embebidos) y `sitemapxml`. Si escribís
  algo que le sirve a más de una fuente, va ahí, no en tu paquete.
- **Una fuente no importa a otra.** `internal/sources/arch_test.go` lo
  controla (depguard, por su parte, impide que el resto del código importe
  una fuente concreta).

Capacidades opcionales (se detectan solas):

- `ports.SearchURLParser`: aceptar una URL de búsqueda pegada del navegador
  (`portero search --url …`).
- `ports.BlockDetector`: reconocer la página a la que el sitio manda un
  pedido que no quiere responder, para informarlo como bloqueo y no como
  cambio de estructura.
- `ports.SitemapSource`: si el sitio publica un sitemap de avisos, `serve` lo
  lee para saber qué se publicó sin paginar.

### 3. Registrala

En `internal/app/sources.go`, el import y una línea en `init`:

```go
import "github.com/pabloalaniz/portero/internal/sources/misitio"

RegisterSource(misitio.ID, func(base string) (ports.Source, error) { return misitio.New(base) })
```

Hacelo antes de guardar fixtures: `portero fetch` solo baja páginas de
fuentes registradas. Eso es todo el cableado: la CLI (`--source misitio`), los YAML (`source: misitio`), la
web, las alertas, los aportes y el servidor la usan sin más cambios. La URL
base se puede pisar con `PORTERO_SOURCE_MISITIO_BASE_URL`.

### 4. Guardá fixtures

```bash
portero fetch --source misitio --base-url https://… /una-busqueda -o testdata/misitio/listing_<zona>_$(date +%F).html.gz
portero fetch --source misitio --base-url https://… /un-aviso     -o testdata/misitio/detail_<id>_$(date +%F).html.gz
```

Usá `.gz` y poné la fecha en el nombre.

### 5. Pasá el kit de conformidad

```go
func TestConformance(t *testing.T) {
    src, _ := misitio.New("https://www.portal.test")
    sourcetest.Run(t, src, sourcetest.Fixtures{
        ListingPage:    testutil.Fixture(t, "misitio/listing_….html.gz"),
        ListingPageURL: "https://www.portal.test/…",
        MinListings:    20,
        Detail:         testutil.Fixture(t, "misitio/detail_….html.gz"),
        DetailURL:      "https://www.portal.test/…",
        WantDetailID:   "…",
        Queries:        []domain.SearchQuery{ /* búsquedas que tu fuente sabe armar */ },
        Sitemap:        nil, // un archivo de sitemap, si implementás ports.SitemapSource
    })
}
```

El kit verifica que las URLs sean de la fuente y que la página 2 sea otra URL,
que la página informe el total, que cada aviso tenga fuente, parser, id y una
URL que la fuente reconozca, que la ficha coincida con su id y que el HTML
basura dé error sin entrar en pánico. Sumá también tus propios tests de parser con los fixtures (ver
`internal/sources/zonaprop` como ejemplo).

### 6. Documentala y abrí el PR

- Sumá la fila a la tabla de arriba y a la del README.
- Una línea en `CHANGELOG.md` (**Sin publicar → Agregado**).
- Sumá el id a la matriz de `.github/workflows/drift.yml`, para que el
  chequeo semanal de `doctor` también la cubra.
- Verificá: `make all`, `portero fuentes`, una búsqueda real chica
  (`portero search --source misitio … --pages 1`) y `portero doctor --source misitio`.

## Cuando una fuente cambia su HTML

Ver [cambio-html.md](cambio-html.md).
