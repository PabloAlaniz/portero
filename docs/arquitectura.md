# Arquitectura

portero sigue Clean Architecture: el dominio y los casos de uso no saben
nada de HTTP, Chrome, SQLite **ni de ningún sitio en particular**. Por eso se
puede sumar una fuente de avisos, cambiar el método de descarga o el formato
de salida sin tocar la lógica.

Las **fuentes** (portales, inmobiliarias) son la pieza que más va a crecer.
Cada una implementa `ports.Source` en su propio paquete
(`internal/sources/<id>`) y se registra en `internal/app`. Los casos de uso
reciben un catálogo de fuentes (`ports.SourceCatalog`) y nunca una concreta.
Ver [fuentes.md](fuentes.md).

```mermaid
flowchart LR
  CLI["cmd/portero<br/>(cobra)"] --> APP["internal/app<br/>composition root + registry"]
  APP --> UC["internal/usecase<br/>SearchListings · GetListingDetail · Crawl · Doctor · Watch"]
  UC --> P["internal/ports<br/>Source · SourceCatalog · Fetcher · …"]
  UC --> D["internal/domain<br/>Listing · ListingRef · SearchQuery · Price"]
  P --> D
  subgraph SOURCES["internal/sources (implementan ports.Source)"]
    S1["zonaprop<br/>Zonaprop"]
    S2["las próximas"]
    SK["sourcekit<br/>Chain · jsobject · sitemapxml"]
    ST["sourcetest<br/>kit de conformidad"]
  end
  APP --> SOURCES
  SOURCES -. implementan .-> P
  subgraph ADAPTERS["internal/adapters (genéricos, implementan los ports)"]
    F["fetcher/<br/>http · tls-client · browser · plain"]
    E["exporter<br/>jsonl · json · csv · parquet · sqlite"]
    N["notifier<br/>stdout · webhook · telegram · slack"]
    X["proxy · fetcher/rotating"]
    C["checkpoint · ratelimit · timing"]
  end
  APP --> ADAPTERS
  ADAPTERS -. implementan .-> P
```

## Reglas de dependencia

Las hace cumplir `depguard` en `make lint` (ver `.golangci.yml`):

- `domain` no importa nada externo (solo stdlib) y no conoce ninguna fuente.
- `usecase` depende **solo** de `domain` y de las interfaces de `ports`.
- Cada fuente (`sources/<id>`) usa `domain`, `ports` y `sourcekit`; no
  importa adapters, casos de uso, la web ni otra fuente
  (`internal/sources/arch_test.go`).
- Los `adapters` implementan los `ports` y son genéricos: no conocen ninguna
  fuente. Nunca se importan desde `usecase`.
- `app` es el único lugar que conoce todo y arma las piezas (inyección de
  dependencias, registro de fuentes). `cmd/` llega a las fuentes por el
  catálogo.

## Paquetes

| Paquete | Responsabilidad |
|---|---|
| `internal/domain` | Entidades y reglas puras, sin ninguna fuente: `Listing` (con `Source` e id en su fuente), `ListingRef` (`zonaprop/48845214`), `SearchQuery` con un vocabulario canónico (operación, tipo, ubicación, filtros), `PriceRange.Split` (media geométrica), `CrawlState`. |
| `internal/ports` | Interfaces: `Source` (+ opcionales `SearchURLParser` y `SitemapSource`) y `SourceCatalog`, `Fetcher`, `ListingExporter` (+ opcionales `RunRecorder` y `ChangeReader`), `Notifier`, `CheckpointStore`, `RateLimiter`, `Sleeper`, `Clock`; errores tipados `ChallengeError`, `StatusError`, `ErrNoData`. |
| `internal/sources/<id>` | Una fuente: URLs, parsers y reglas del sitio detrás de `ports.Source`. Lo propio va en `internal/sources/<id>/internal`. |
| `internal/sources/sourcekit` | Piezas genéricas para armar fuentes: `Chain` (parser principal con respaldos), `jsobject` (objetos JS → JSON), `sitemapxml`. |
| `internal/sources/sourcetest` | Kit de conformidad que toda fuente pasa con sus fixtures, y un catálogo para tests. |
| `internal/usecase` | Orquestación: paginado, dedup por id, enriquecimiento con ficha, partición por precio, checkpoint por página, reintentos con backoff exponencial + jitter, circuit breaker ante challenges, detección de redirecciones. |
| `internal/adapters/fetcher/*` | Transportes. Todos comparten `challenge.Classify` para devolver los mismos errores tipados. |
| `internal/adapters/exporter` | JSONL (streaming), JSON (array en streaming), CSV (columnas planas); `parquetfile` (Parquet tipado, zstd); `sqlitestore` (upsert, migraciones, historial de precios, corridas y bajas, reportes). |
| `internal/adapters/notifier` | Canales de alerta de `watch`: stdout, webhook (firma HMAC), Telegram, Slack; texto común en `Text`. |
| `internal/adapters/proxy` | Parseo y validación de proxies, listas, `Pool` sticky con cooldown. |
| `internal/adapters/fetcher/rotating` | Decorador de `ports.Fetcher`: un fetcher por proxy, rota ante bloqueo. No requirió un port nuevo. |

## Decisiones de diseño

- **Fuentes detrás de un contrato**: `ports.Source` es chico (URLs, ids,
  parseo y política) y las capacidades extra son interfaces opcionales
  (`SearchURLParser`, `SitemapSource`) que se detectan por type assertion
  (ISP). Sumar una fuente es abrir el sistema sin modificarlo (OCP): un
  paquete nuevo, una línea de registro y el kit de conformidad.
- **Identidad (fuente, id)**: el id de un aviso solo es único en su fuente.
  `domain.ListingRef` (`zonaprop/48845214`) es la clave en la base, en la web
  (`/listings/zonaprop/48845214`) y en las comparaciones. `Listing.ID` sigue siendo
  el id en la fuente.
- **El dominio de cada sitio, una sola vez**: vive en el `DefaultBaseURL` de
  su paquete. Se pisa por fuente (`PORTERO_SOURCE_<ID>_BASE_URL`) o con
  `--base-url` para la fuente elegida, que es como los tests apuntan a un
  sitio falso.
- **Orden determinista**: por defecto se ordena por `precio-ascendente`. En
  Zonaprop, el orden "relevantes" es aleatorio por sesión y produce
  duplicados y huecos al paginar.
- **Partición por precio**: si una búsqueda tiene más de `--max-pages-per-search`
  páginas (por defecto, el tope de la fuente; en Zonaprop, 5), se parte en dos rangos usando la media geométrica y se
  recorre cada mitad; recursivo hasta `--max-split-depth`.
- **Redirecciones**: ante un filtro inválido, una fuente puede dar 404 o
  redirigir a una búsqueda más amplia. El caso de uso compara la URL final con la pedida y
  descarta la sub-búsqueda (`ErrRedirected`) en vez de guardar datos de otra búsqueda.
- **Anti-bot (Cloudflare, AWS WAF)**: cualquier fetcher devuelve `*ports.ChallengeError`. Los
  reintentos esperan más ante un challenge (20 s base) y el crawl corta tras N
  páginas bloqueadas seguidas, dejando el checkpoint listo para reanudar.
- **Método de descarga por fuente**: sin `--fetcher`, cada página se baja con
  el que pide su fuente (`SourcePolicy.Fetcher`; `http` si no pide ninguno).
  `app.sourceFetcher` elige por la URL y abre cada método recién al usarlo.
- **Fetcher browser**: Chrome headless "new" con UA sin `HeadlessChrome`;
  instala un hook que captura `__PRELOADED_STATE__` antes de que la SPA lo
  borre al hidratar, así el parser principal funciona igual que con HTTP.
  Toma el status HTTP real de los eventos de red (CDP), maneja un pool de
  pestañas (`--browser-tabs`), espera hasta `--challenge-wait` a que un
  challenge se resuelva solo, recicla pestañas rotas y cierra Chrome
  ordenadamente.
- **Web local cerrada**: `portero app` escucha solo en 127.0.0.1, rechaza
  pedidos con otro `Host` (DNS rebinding) y exige un token por proceso en
  cada formulario.
- **Rotación de proxies como decorador**: `rotating.Fetcher` envuelve cualquier
  fetcher, así que ni los casos de uso ni los ports cambiaron.

## Cómo agregar una fuente

Ver [fuentes.md](fuentes.md): paquete en `internal/sources/<id>`,
`RegisterSource` en `internal/app/sources.go` y `sourcetest.Run` con
fixtures propios.

## Cómo agregar un fetcher nuevo

1. Crear un paquete en `internal/adapters/fetcher/<nombre>/` con un tipo que
   implemente `ports.Fetcher`:

   ```go
   type Fetcher interface {
       Name() string
       Fetch(ctx context.Context, req FetchRequest) (*FetchResponse, error)
       Close() error
   }
   ```

   Respetá el contrato: completá `FinalURL` (tras redirecciones), y pasá la
   respuesta por `challenge.Classify(url, status, header, body)` para devolver
   `*ports.ChallengeError` / `*ports.StatusError`. Respetá la cancelación de `ctx`.
2. Registrarlo en `internal/app/registry.go`:

   ```go
   RegisterFetcher("mi-fetcher", "descripción corta", func(c config.FetcherConfig) (ports.Fetcher, error) {
       return mifetcher.New(mifetcher.Options{Timeout: c.Timeout, Proxy: c.Proxy})
   })
   ```
3. Si es HTTP, sumalo a la lista de `internal/adapters/fetcher/contract/contract_test.go`
   para que pase los mismos tests de contrato que el resto.
4. Listo: `portero search --fetcher mi-fetcher …`. Los casos de uso no se tocan.

Lo mismo vale para exportadores (`ports.ListingExporter`,
`RegisterExporter`) y canales de alerta (`ports.Notifier`, `RegisterNotifier`
con la lista de opciones que acepta en `searches.yaml`). Más detalles en
[CONTRIBUTING.md](../CONTRIBUTING.md).
