# Changelog

Formato: [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/). Versionado:
[SemVer](https://semver.org/lang/es/). Los commits siguen
[Conventional Commits](https://www.conventionalcommits.org/es/v1.0.0/)
(`feat:`, `fix:`, `refactor:`, `test:`, `ci:`, `docs:`); las notas de cada
release en GitHub las arma goreleaser a partir de ellos.

## [Sin publicar]

### Agregado

- **Miranda Bosch como fuente** (`--source mirandabosch`): búsqueda, ficha y
  `--url`. Los avisos salen de la API pública del sitio. Ver
  [docs/fuentes.md](docs/fuentes.md#miranda-bosch).
- **Argenprop como fuente** (`--source argenprop`): búsqueda, ficha,
  `--url`, `crawl` y alertas. Necesita Chrome o Chromium, y sus avisos no se
  aportan a la web compartida. Ver
  [docs/fuentes.md](docs/fuentes.md#argenprop).
- Cada fuente puede pedir su método de descarga: sin `--fetcher` se usa ese.

### Cambiado

- Política con las fuentes: además de páginas HTML, una fuente puede leer la
  API pública de la que la web del sitio saca sus avisos. Sigue afuera todo lo
  que pida login, cuenta o token, y no se extraen datos de contacto.
  `portero fetch` ya no rechaza las rutas `-api/`.

### Arreglado

- Un bloqueo de AWS WAF se informaba como un cambio en la estructura del sitio.
  Ahora es un bloqueo (código 3).
- Fetcher `browser`: después de una verificación, la página siguiente se podía
  leer a medio cargar.

## [0.7.0] - 2026-12-30

### Agregado

- Servidor: consulta el dólar oficial al BCRA una vez por día y lo guarda
  (`--dolar-oficial=false` para no hacerlo).

### Cambiado

- Web: el rango de precio también trae los avisos publicados en la otra moneda,
  convertidos al dólar oficial. «Hasta ARS 1.000.000» incluye los que piden
  menos que eso en dólares. Vale también para las búsquedas guardadas y el CSV.

### Arreglado

- Web: ordenar por precio o por precio/m² mezclaba monedas y dejaba todos los
  avisos en dólares antes que los de pesos (o al revés). Ahora se comparan
  convertidos al dólar oficial, y la página dice con qué cotización.

## [0.6.0] - 2026-12-29

### Agregado

- Servidor: se guarda cuándo se leyó por última vez la ficha de cada aviso.
- `portero app`: «Tus búsquedas» muestra cuántos avisos de cada búsqueda
  tienen la ficha al día y cuántas faltan, con un botón para leer hasta 200
  fichas por vez sin repetir el listado.
- Web: `/zonas` muestra cuántos avisos de cada zona tienen la ficha leída
  en los últimos 30 días y cuál es la ficha más vieja, y se puede ordenar
  por las zonas más viejas o con más fichas por leer. Ya no se corta en 500
  zonas.
- Aportes: quien lee la página de un aviso que subió otra persona completa
  los datos que faltaban y deja su medición de vistas, sin cambiar los que
  ya estaban.

### Arreglado

- `portero app`: después de repetir una búsqueda, la página de un aviso con
  ficha mostraba el precio de cuando se leyó la ficha.
- Servidor: la ficha de un aviso seguido de una fuente que no informa vistas
  se volvía a pedir cada hora; ahora, una vez por día. Una ficha que falla
  (por ejemplo, un aviso que ya no existe) espera antes de pedirse de nuevo.
- Servidor: volver a ver un aviso en un listado ya no borra la descripción
  ni los demás datos que había dado su ficha.

## [0.5.0] - 2026-12-29

### Agregado

- MercadoLibre: `--type quintas` (o `quinta`), el mismo tipo que
  `quintas-vacacionales` en Zonaprop.

### Arreglado

- `portero crawl` y la web local: si la fuente redirige la búsqueda entera
  (ubicación, tipo u operación que no conoce), la corrida falla con un error
  claro en vez de darse por completa y dar de baja los avisos que ya tenía.
- Servidor: la verificación de un aporte contra el sitio dura 45 segundos
  como mucho, hace un solo intento por ficha y corta si el sitio frena al
  servidor. Antes podía pasar varios minutos y el pedido de subida se
  cortaba sin respuesta.

## [0.4.0] - 2026-12-29

### Cambiado

- Web: diseño nuevo en todas las páginas y en la web local de `portero app`.
  La portada (`/`) presenta el proyecto y las últimas novedades; el listado
  de avisos pasa a `/explore`.
- Explorar: los filtros aplicados quedan siempre a la vista y se quitan de a
  uno; los títulos de la tabla siguen visibles al bajar. Una búsqueda sin
  resultados explica cómo sumar esa zona. El orden por defecto es por más
  nuevos.
- La librería de gráficos se descarga solo en las páginas que tienen uno.

### Arreglado

- Web local: la pestaña «Comparar» del tablero fallaba si ningún aviso
  traía tipo de propiedad.

## [0.3.1] - 2026-12-28

### Agregado

- `portero crawl --location palermo,belgrano,nunez`: recorre varias zonas
  en una sola corrida, cada una con su checkpoint, su aporte y su archivo
  (`-o 'datos/{location}.jsonl'`). Una zona que falla se reintenta después
  de una espera (`--zone-retries`, `--zone-retry-wait`) y la cola sigue con
  las demás. `--skip-completed` saltea las búsquedas cuyo checkpoint dice
  que ya se recorrieron enteras.
- `portero serve` revisa sus propias páginas (`/`, `/estadisticas`,
  `/barrios` cada 5 minutos; `--page-check-paths`, `--page-check-every`) y
  avisa por los canales de operación cuando una falla dos veces seguidas y
  cuando se recupera.

### Cambiado

- Web: guardar un aviso en favoritos pide su ficha en el momento, y el
  servidor la vuelve a leer una vez por día, para que tenga vistas medidas
  aunque su zona no se recorra con fichas.
- `--details`: cada ficha leída se informa en el log (`ficha obtenida`).
- `scripts/backup.sh` comprime con zstd en vez de gzip al máximo: el mismo
  tamaño en una fracción del tiempo. `BACKUP_COMPRESS` lo cambia.

### Corregido

- `portero detail <id>` con solo el id del aviso daba 403 en Zonaprop: el
  sitio rechaza esa forma de URL. Ahora usa una que redirige a la ficha.
- Web: `/zonas` y las páginas de barrio contaban distinto los avisos de una
  misma zona (una incluía emprendimientos y la otra no). Ahora ninguna los
  cuenta.
- Zonaprop: los nombres de ubicación con espacios de más («Mendoza ») ya no
  parten una provincia en dos.

## [0.3.0] - 2026-12-28

### Agregado

- MercadoLibre: búsquedas por ubicación en todo el país (zonas y ciudades:
  `--location tigre`, `cordoba`, `villa-carlos-paz`…), no solo en Capital
  Federal.
- MercadoLibre: si la página llega sin sus datos embebidos, el listado se lee
  de las tarjetas (tercera capa de respaldo de la librería).
- La CLI avisa al terminar `search`, `crawl`, `detail` y `doctor` si hay una
  versión publicada más nueva que la instalada. Consulta a lo sumo una vez
  por día y se apaga con `PORTERO_NO_UPDATE_CHECK=1`.

### Cambiado

- Aportes: una corrida se sube en partes de 500 avisos mientras avanza, en
  vez de toda junta al final. Los aportes pendientes de corridas anteriores
  salen al arrancar la siguiente.

### Corregido

- Zonaprop: `--location paternal`, `boca` y `nueva-pompeya` no devolvían
  avisos; ahora se traducen al nombre que usa el sitio (`la-paternal`,
  `la-boca`, `pompeya`).
- MercadoLibre: cuando el sitio manda un pedido a una página de verificación
  (inicio de sesión desde IPs de datacenter, o captcha después de muchos
  pedidos seguidos), se informa como bloqueo anti-bot (`doctor` sale con
  código 3) y no como un error genérico.
- Aportes: una corrida cortada de golpe (proceso matado, corte de luz) ya no
  pierde lo que había leído: se rescata como aporte incompleto.
- Web: los avisos de una corrida que llega en varias partes no se cuentan
  como «nuevos» cuando es la primera carga de esa búsqueda.

## [0.2.2] - 2026-12-28

### Corregido

- Web: `/estadisticas` dejaba de cargar (error 500) con decenas de miles de
  avisos; la consulta de alquileres en pesos o dólares superaba el límite de
  tiempo. Las series semanales ya no dependen de un plan de consulta que
  crece con el cuadrado de los avisos.
- Web: los avisos publicados con un precio simbólico («USD 1», «ARS 1») se
  tratan como avisos sin precio: figuran como «consultar», van al final del
  orden por precio y no entran en medianas ni en series.

### Cambiado

- Web: las medianas, series, facetas y conteos se guardan dos minutos en
  memoria, así que la portada, las páginas de barrio y las estadísticas no
  se recalculan en cada visita. Las conexiones a Postgres van sin JIT, que
  duplicaba el tiempo de esas consultas.
- `scripts/autoupdate.sh`: después de actualizar, además de `/healthz`, pide
  la portada, `/estadisticas` y `/barrios`; si alguna falla vuelve a la
  versión anterior.

## [0.2.1] - 2026-12-28

### Agregado

- `portero serve --tag-manager GTM-XXXXXXX` (o `PORTERO_TAG_MANAGER_ID`):
  medición de visitas de la web pública con Google Tag Manager. Apagado por
  defecto; sin contenedor la web no carga scripts de terceros.

## [0.2.0] - 2026-12-28

### Agregado

- **MercadoLibre como segunda fuente** (`--source mercadolibre`): búsqueda
  por tipo, operación, barrio de CABA, ambientes, dormitorios y precio,
  fichas con características, expensas y ubicación, `--url` y partición por
  precio. La fuente usa la librería `mercadolibre-scraper/go`. Ver
  [docs/fuentes.md](docs/fuentes.md).

## [0.1.2] - 2026-12-27

### Cambiado

- Documentación: la política de fuentes describe el tope de páginas por
  búsqueda que declara cada fuente.

## [0.1.1] - 2026-12-27

### Agregado

- `scripts/autoupdate.sh` y unidades de systemd de ejemplo: un servidor con
  docker compose se actualiza solo al último release (backup, imagen
  publicada, verificación de `/healthz` y vuelta atrás). `docker-compose.yml`
  acepta `PORTERO_IMAGE` para usar la imagen publicada en vez de compilar.

### Corregido

- `scripts/backup.sh` terminaba con un error de `cut` en la línea de resumen
  (el backup se hacía igual).
- La página `/zonas` sugería `--share`, que ya no hace falta.
- La imagen Docker informa la versión sin `v`, igual que los binarios.

## [0.1.0] - 2026-12-27

Primera versión pública.

### Seguridad

- `serve --trust-proxy` toma la IP de la **última** entrada de
  `X-Forwarded-For` (la que agrega el proxy) en vez de la primera, que manda
  el cliente: inventándola se esquivaban los límites de login, de altas y de
  claves de aportante.
- La API de aportes procesa como mucho dos aportes a la vez (el resto recibe
  `503` y se reintenta): cada uno puede ocupar cientos de MB mientras se
  valida.
- Los aportes se verifican también contra el sitio real: el servidor sortea
  3 avisos de cada aporte y baja su ficha; si alguna no existe o tiene otro
  precio, el aporte queda en cuarentena. Antes solo se comparaba con el
  HTML que manda el propio aportante, y los avisos sin página de muestra no
  se verificaban (`serve --contribution-spot-checks`, 0 para apagarlo).
- Un aporte que el servidor no pudo verificar contra el sitio (no se pudo
  leer ninguna de las fichas sorteadas) ya no se acepta: el servidor responde
  `503` y la CLI lo reintenta más tarde. La URL de cada aviso aportado tiene
  que ser la de su ficha (absoluta, del sitio y con el mismo id); con otras
  URLs la verificación no podía bajar nada y el aporte pasaba.
- Un aporte no modifica un aviso que el servidor ya leyó del sitio por su
  cuenta, ni reescribe el que subió otra clave: de ese solo actualiza el
  precio y las expensas.
- La URL de un aviso aportado tiene que tener la forma exacta de una ficha
  (sin parámetros ni fragmento, con el id al final de la ruta): con el id en
  la query, el servidor terminaba pidiéndole al sitio la página que eligiera
  el aportante.
- Las fotos de un aviso aportado se guardan solo si las sirve el CDN de la
  fuente, y la web pública solo carga imágenes de esos dominios
  (`SourceInfo.PhotoHosts`); antes aceptaba cualquier host HTTPS.
- Topes de tamaño en los aportes: por campo, por aviso y por línea.
- El login y el cambio de vista ya no redirigen a otro sitio con un `next`
  que lleva tabs, saltos de línea o barras invertidas.
- Las páginas públicas que se cachean (barrios) no se cachean con sesión
  iniciada: llevan el nombre del usuario y su token CSRF.
- Las acciones de GitHub de CI y release quedan fijadas por SHA.
- Los fixtures de `testdata/` ya no llevan claves de terceros embebidas en
  el HTML del portal (Google Maps, New Relic): quedan reemplazadas por valores
  falsos.

### Cambiado

- El id de la primera fuente es `zonaprop` (antes `f1`). La migración 0002
  renombra los datos de una base anterior; `PORTERO_SOURCE_F1_BASE_URL` pasa
  a `PORTERO_SOURCE_ZONAPROP_BASE_URL`.

### Agregado

- `SECURITY.md`, plantillas de issue (error, mejora) y de PR.
- README con inicio rápido, sección de uso responsable y resumen en inglés;
  `CODEOWNERS` y guía del primer PR en `CONTRIBUTING.md`.
- Los archivos de cada release incluyen `LICENSE`.
- `CONTRIBUTING.md` define qué cuenta como contrato estable en `0.x`.
- El chequeo de drift contra el sitio real también corre cuando un cambio en
  `internal/sources/` o `testdata/` llega a `main`.
- **Páginas públicas por barrio** (`/caba/palermo`, `/tigre/nordelta`,
  índice en `/barrios`): precio por ambientes en alquiler y venta, m², % en
  dólares y más vistos de cada barrio, con título, descripción, canónica y
  JSON-LD para buscadores. Más `/sitemap.xml` y `/robots.txt`; fichas y
  exploraciones con filtros pasan a `noindex`. Ver
  [docs/servidor.md](docs/servidor.md#interfaz-web).
- **Varias fuentes de avisos.** Cada portal o inmobiliaria es una fuente
  que implementa `ports.Source` en `internal/sources/<id>` y
  se registra en `internal/app`. Sumar una no cambia el dominio, los ports ni
  los casos de uso. El id de cada fuente es el nombre de su
  sitio en minúsculas. La primera es **Zonaprop** (`zonaprop`). Ver
  [docs/fuentes.md](docs/fuentes.md).
  - Cada aviso se identifica por fuente e id (`zonaprop/48845214`): así aparece en
    la base, en la web (`/listings/zonaprop/48845214`) y en `compare`. Los
    exportadores suman la columna `source`.
  - `--source` (o `PORTERO_SOURCE`) elige la fuente; `--url` la deduce de la
    URL pegada. `portero fuentes` lista las disponibles y qué sabe hacer
    cada una.
  - `source:` en cada búsqueda de `searches.yaml` y en cada unidad de
    `coverage.yaml`.
  - Cada fuente declara su política: avisos por página, tope de páginas por
    búsqueda, si admite partir por precio e intervalo
    mínimo de `watch`. `portero fuentes` la muestra.
  - Corridas, checkpoints, unidades de cobertura, conteos de mercado,
    sitemaps y aportes llevan su fuente: dos fuentes no se pisan.
  - URL base por fuente: `PORTERO_SOURCE_<ID>_BASE_URL` (p. ej.
    `PORTERO_SOURCE_ZONAPROP_BASE_URL`), o `--base-url` para la fuente elegida.
  - Kit de conformidad `internal/sources/sourcetest`: toda fuente lo pasa con
    sus propios fixtures, y un test de arquitectura impide que una fuente
    importe a otra.
- **Buscar:** `portero search` y `portero crawl` (paginación, partición por
  precio, deduplicación, checkpoint para reanudar), con filtros de operación,
  tipo, ubicación, ambientes, precio, dormitorios, baños, cocheras,
  superficie, antigüedad, publicación reciente y apto crédito. `portero
  detail` lee fichas.
- **Métodos de descarga intercambiables** (`http`, `tls-client`, `browser`,
  `plain`), proxies con rotación, reintentos con backoff, detección de
  challenges y ritmo bajo por defecto.
- **Salidas:** JSONL, JSON, CSV, Parquet, SQLite y Postgres. Con SQLite,
  historial de precios, corridas y bajas; `portero diff` y `portero stats`.
- **`portero app`:** web local para buscar sin terminal, con avance en vivo,
  tablero de resultados y ficha con historial.
- **`portero watch`:** vigila búsquedas y alerta de avisos nuevos, bajas y
  cambios de precio por stdout, webhook (firma HMAC en
  `X-Portero-Signature`), Telegram o Slack.
- **Aportes de la comunidad:** por defecto, los avisos de las búsquedas
  propias se suben a una web compartida (`--share=false` o `portero
  contribute off` para no hacerlo), con una
  muestra del HTML como evidencia. El servidor la vuelve a parsear con la
  misma fuente y pone en cuarentena lo que no coincide. Las claves son
  anónimas.
- **Modo servidor** (`portero serve`, Postgres): plan de cobertura con
  scheduler y workers, sitemap de cada fuente que lo publica, web multiusuario
  (explorar, favoritos, búsquedas guardadas, estadísticas, frescura por
  zona), comparación de un aviso con su zona, vistas por aviso, backups y
  avisos de operación.
- **`portero doctor`:** detecta si cambió la estructura de una fuente
  (código de salida 4). Un workflow semanal abre un issue.
- Imagen Docker con Chromium, releases con goreleaser (binarios para Linux,
  macOS y Windows, checksums, SBOM).
- Calidad: golangci-lint v2 con depguard para las capas, govulncheck,
  fuzzing de parsers, tests de la CLI con testscript, golden files y CI con
  umbral de cobertura.
