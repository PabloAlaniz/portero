# Cómo contribuir

Las vulnerabilidades se reportan en privado, como dice [SECURITY.md](SECURITY.md).

¡Gracias por sumarte! Hay varias formas de aportar:

- **Sumar una fuente** (un portal o el sitio de una inmobiliaria): es lo que
  más valor le agrega al proyecto. Cada fuente es un paquete independiente y
  sumarla no cambia el núcleo. Guía paso a paso en
  [docs/fuentes.md](docs/fuentes.md). Empezá abriendo un issue con la
  plantilla **Proponer una fuente**.
- **Arreglar una fuente que cambió su HTML:** ver
  [docs/cambio-html.md](docs/cambio-html.md).
- **Aportar datos:** cada búsqueda que corrés suma, por defecto, a la web
  compartida (ver [docs/aportes.md](docs/aportes.md)).
- Métodos de descarga, formatos de salida, canales de alerta, la web y la
  documentación: ver [Arquitectura](#arquitectura).

## Entorno

```bash
make build    # bin/portero
make test     # tests unitarios (sin red, con -race)
make hooks    # pre-commit: formato + lint
make all      # lo mismo que CI: fmt-check, lint, vuln, test, build
make help     # todos los targets
```

Requiere Go 1.27 (ver `go.mod`; el `toolchain` fija el parche con fixes de
seguridad y se descarga solo). El fetcher `browser` necesita Chrome o
Chromium instalado.

### Tu primer PR

1. Buscá un issue con la etiqueta `good first issue` (o abrí uno contando qué
   querés cambiar) y comentá que lo tomás.
2. `git clone`, `make build` y `make test`: sin Postgres ni Chrome, los tests
   que los necesitan se saltean solos.
3. Si tocás el servidor, la web o la base, corré también los de Postgres:
   `make pg-up` (levanta uno en Docker) y `make test-pg`. Si tocás el
   fetcher `browser`, `make test-browser` (necesita Chrome).
4. `make all` antes de abrir el PR; la plantilla del PR tiene el checklist.

### Calidad de código

Las herramientas están fijadas en el bloque `tool` de `go.mod`: no hace falta
instalar nada global.

```bash
make fmt        # gofumpt + goimports (vía golangci-lint)
make lint       # golangci-lint v2 con la config de .golangci.yml
make lint-fix   # aplica los fixes automáticos
make vuln       # govulncheck (código + dependencias + stdlib)
make hooks      # pre-commit con fmt-check + lint (scripts/githooks)
```

`.golangci.yml` incluye linters de bugs (staticcheck, errcheck, errorlint,
bodyclose, sqlclosecheck…), estilo (revive, gocritic, perfsprint), complejidad,
gosec y **depguard**, que hace cumplir las reglas de dependencia de la
arquitectura. Cada `//nolint` lleva su motivo.

## Flujo

1. Una rama por cambio y un PR contra `main`. CI tiene que quedar en verde.
2. Commits con [Conventional Commits](https://www.conventionalcommits.org/es/v1.0.0/):
   `feat:`, `fix:`, `refactor:`, `test:`, `docs:`, `ci:`, `build:`, con scope
   opcional (`fix(parser): …`). goreleaser arma las notas del release a partir
   de ellos.
3. Si el cambio se nota desde afuera, sumá una línea en `CHANGELOG.md`, en
   **Sin publicar**.
4. Si cambia el uso (flags, comandos, formato de salida), actualizá el doc
   que corresponda: el README es para usuarios finales y queda corto; el
   detalle va en `docs/` (uso-avanzado, datos, alertas, aportes, servidor,
   arquitectura).

## Arquitectura

Diagrama, paquetes y decisiones de diseño en
[docs/arquitectura.md](docs/arquitectura.md). Las reglas de dependencia las hace cumplir `depguard` (`make lint`):

- `internal/domain`: solo la stdlib.
- `internal/usecase`: `domain` y `ports`; nunca adapters, fuentes ni `app`.
- `internal/sources/<id>`: cada fuente implementa `ports.Source` con
  `domain`, `ports` y `sourcekit`; no importa adapters, casos de uso ni otra
  fuente (esto último lo controla `internal/sources/arch_test.go`).
- `internal/adapters/*`: implementan `ports` y son genéricos (no conocen
  ninguna fuente); no importan `usecase` ni `app`.
- `internal/app`: arma todo (composition root) y registra las fuentes. Lo usa
  solo `cmd/`, que habla con las fuentes a través del catálogo.

Para extender:

| Qué | Interfaz | Registro |
|---|---|---|
| **Fuente de avisos** | `ports.Source` (+ `SearchURLParser`, `SitemapSource` opcionales) | `RegisterSource` en `internal/app/sources.go`; tiene que pasar `sourcetest.Run`. Ver [docs/fuentes.md](docs/fuentes.md) |
| Método de descarga | `ports.Fetcher` | `RegisterFetcher` en `internal/app/registry.go`; sumarlo a `fetcher/contract/contract_test.go` |
| Formato de salida | `ports.ListingExporter` | `RegisterExporter` |
| Canal de alertas | `ports.Notifier` | `RegisterNotifier`, con la lista de opciones que acepta en `searches.yaml` |
| Parser de una fuente | `sourcekit.ListingParser` / `sourcekit.DetailParser` | dentro del paquete de la fuente (p. ej. la `Chain` de `internal/sources/zonaprop/zonaprop.go`) |

## Tests

```bash
make test           # go test -race ./...
make test-browser   # integración con Chrome (PORTERO_BROWSER_TEST=1), incluye proxies locales
make pg-up && make test-pg   # incluye los tests contra Postgres (PORTERO_PG_TEST_DSN)
make cover          # cobertura total (-coverpkg=./...)
make cover-check    # falla si baja de COVER_MIN (default 78 %)
make fuzz           # cada fuzzer FUZZTIME (default 10s)
```

- Cada fuente pasa el kit de conformidad (`internal/sources/sourcetest`) con
  sus fixtures, en `testdata/<id>/`.
- `testdata/zonaprop/grammar/` tiene 16 páginas reales de Zonaprop (gzip,
  recortadas) que cubren barrios de CABA, GBA, las tres operaciones, seis
  tipos, ambientes y rangos de precio. El test de tabla verifica que el
  builder genere exactamente esa URL y que el parser saque total, ubicación,
  tipo y ambientes coherentes.
- `testdata/zonaprop/` tiene además páginas reales guardadas el 18/10/2026 (listado,
  listado con rango de precio y ficha), y `testdata/` la página de challenge
  de Cloudflare. Los tests de casos de uso usan una fuente y fetchers falsos:
  no tocan la red. `internal/app` registra una segunda fuente de prueba y la
  usa con los casos de uso reales.
- Los tests de proxies levantan proxies HTTP (con y sin auth) y SOCKS5 locales
  (`internal/testutil/proxytest`) y pasan cada fetcher por ellos, incluida la
  rotación cuando el primero responde 429.
- Los tests unitarios **no tocan la red**. Usan los fixtures reales de
  `testdata/` (gzip, con la fecha en el nombre), fetchers falsos o `httptest`.
- Los tests de la CLI son scripts `cmd/portero/testdata/script/*.txtar`
  ([testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript))
  que corren el binario contra un `httptest` local que sirve los fixtures
  reales (`--base-url` + fetcher `plain`). Para un comando o flag nuevo, sumá un
  script. `exitcode N portero …` verifica el código de salida exacto y
  `hooklog /ruta` muestra los POST que recibió el sitio falso (webhooks).
- Los golden files de los exportadores (`internal/adapters/exporter/testdata/`)
  se regeneran con `go test ./internal/adapters/exporter/ -run TestGolden -update`
  y el diff se revisa antes de commitear.
- Fuzzing: parsers (`jsobject`, `preloaded`, `detail`), round-trip de URLs de
  búsqueda, proxies (`Redact` nunca filtra la clave), `Slugify`, ambientes y
  `PriceRange.Split` (partición sin huecos). Si tocás un parser, corré
  `FUZZTIME=30s make fuzz`. Si un fuzzer encuentra una falla, Go guarda la
  entrada en `testdata/fuzz/`: commitearla junto con el fix.
- Cobertura mínima en CI: 78 % (`make cover-check`).

CI (`.github/workflows/ci.yml`) corre lint, tests en Linux y macOS, cobertura
mínima, govulncheck, fuzz corto, la integración con Chrome y un release de
prueba (`goreleaser --snapshot` + build de la imagen Docker). Renovate
actualiza dependencias, actions y la imagen base una vez por semana.

### Tests contra las fuentes reales

Son opt-in, con variables de entorno, y van despacio a propósito:

```bash
PORTERO_LIVE_TEST=1 PORTERO_LIVE_FILTER=palermo go test -run TestGrammarLive ./internal/sources/zonaprop/internal/urls/
PORTERO_BROWSER_TEST=1 make test-browser
portero doctor --source zonaprop
```

Usalos poco: un puñado de requests y no en loop.

## Política con las fuentes

Vale para todas las fuentes y no se negocia en un PR:

- Solo páginas HTML públicas. No se consultan APIs internas, endpoints
  privados ni nada que requiera login; `portero fetch` rechaza las rutas
  `-api/`.
- Se respeta `robots.txt` de cada fuente (en Zonaprop, máximo 5 páginas por
  búsqueda; lo que no entra se parte por precio).
- Ritmo bajo por defecto (4–9 s entre requests) y corte ante challenges
  repetidos. `watch` respeta el intervalo mínimo de cada fuente (en Zonaprop, 10 minutos), y ninguna búsqueda pide más páginas que las que permite el robots.txt de la fuente.
- No se extraen datos de contacto de los anunciantes (teléfonos, WhatsApp,
  emails).

## Sumar una fuente

Ver [docs/fuentes.md](docs/fuentes.md).

## Cuando cambia el HTML de una fuente

Ver [docs/cambio-html.md](docs/cambio-html.md).

## Qué es contrato

Mientras portero esté en `0.x`, una versión menor (`0.2.0`) puede romper
compatibilidad y una de parche (`0.1.1`) no. Lo que cuenta como contrato, y
por lo tanto va en el CHANGELOG con **Cambiado** o **Quitado** si se rompe:

- Los comandos y flags de la CLI, y sus códigos de salida.
- El formato de `searches.yaml` y `coverage.yaml`.
- Las columnas y campos de las salidas (JSONL, JSON, CSV, Parquet).
- Los esquemas de SQLite y Postgres. Solo cambian con una migración nueva
  (`internal/adapters/exporter/sqlitestore/migrations.go`,
  `internal/adapters/store/pgstore/migrations/`): nunca se edita una que ya
  se publicó.
- Los ids de las fuentes (`zonaprop`…) y las claves de aviso (`zonaprop/48845214`).
- El cuerpo de los webhooks y su firma (`X-Portero-Signature`).
- La API de aportes entre la CLI y la web compartida.

Lo que está en `internal/` no es una API de Go para terceros: se puede
cambiar en cualquier versión.

## Releases

1. Mover lo de **Sin publicar** en `CHANGELOG.md` a una sección con la versión
   y la fecha.
2. `git tag v0.X.Y && git push origin v0.X.Y`.
3. `release.yml` corre los tests, goreleaser (binarios estáticos para Linux,
   macOS y Windows en amd64/arm64, checksums, SBOM) y publica la imagen en
   `ghcr.io` (con Chromium; ver [docs/servidor.md](docs/servidor.md#la-imagen-docker)). El release queda en **borrador**: revisalo
   y publicalo a mano desde GitHub.

El job `release-snapshot` de CI prueba goreleaser y el Dockerfile en cada PR,
así un tag no descubre problemas de empaquetado.
