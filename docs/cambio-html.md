# Qué hacer cuando cambia el HTML de una fuente

Las fuentes no tienen una API pública: todo sale de sus páginas HTML. Cuando
una cambia su estructura, portero no se cae con un panic. Lo que pasa es que
empieza a traer menos datos o datos vacíos. Esta guía cubre cómo detectarlo,
capturar el HTML nuevo y arreglar el parser con tests.

Los ejemplos son de **Zonaprop** (`internal/sources/zonaprop`). En otra fuente
cambian los archivos y los fixtures (`internal/sources/<id>`,
`testdata/<id>/`), y el procedimiento es el mismo. Para sumar una fuente
nueva, ver [fuentes.md](fuentes.md).

## 1. Síntomas

| Señal | Dónde aparece | Qué suele significar |
|---|---|---|
| `portero doctor` sale con código **4** | CI: el workflow `drift.yml` abre un issue los lunes | Cambió la estructura: faltan campos o bajó el porcentaje de avisos con precio, ubicación o fotos. |
| Warning `el parser principal no pudo leer la página; usé uno de respaldo` | Log de cualquier corrida; `paginas_con_fallback` en `--stats-out` | El parser principal (`preloaded`) ya no encuentra `__PRELOADED_STATE__`, y el de respaldo (`dom`) lee las tarjetas con menos datos. |
| `el parser no encontró datos en la página` | Error de `search`/`crawl` | Ningún parser reconoce la página. Puede ser un cambio grande o un challenge que no se detectó como tal. |
| Código **3** | Cualquier comando | **No** es un cambio de HTML: es el anti-bot (Cloudflare o AWS WAF). Ver [Ritmo y límites](../README.md#ritmo-y-límites-por-defecto) y probá `--fetcher browser`. |
| Campos vacíos en la salida (sin precio, sin barrio) con código 0 | JSONL/CSV/SQLite | Cambió el nombre de un campo dentro del JSON y el parser lo ignora en silencio. `doctor` debería marcarlo si afecta a precio, ubicación o fotos. |

## 2. Diagnóstico

```bash
portero doctor --json                          # listado + ficha (2 requests)
portero doctor --location belgrano --operation venta --no-detail
```

La salida dice qué control falló:
- **Listado**: que lo haya leído el parser principal, que tenga avisos y
  paginación, id y URL en todos los avisos, y precio (mínimo 70 %), ubicación
  (90 %) y fotos (70 %).
- **Ficha**: que se pueda parsear y que tenga el mismo id, descripción y
  coordenadas.

## 3. Capturar el HTML nuevo

`portero fetch` guarda la página **tal como la recibe el parser**, con el
mismo fetcher, los mismos headers y la misma detección de challenges. No
sirven `curl` (Cloudflare lo bloquea) ni "Guardar como" del navegador (guarda
el DOM ya hidratado, sin `__PRELOADED_STATE__`).

```bash
FECHA=$(date +%F)
portero fetch --source zonaprop /departamentos-alquiler-palermo.html \
  -o testdata/zonaprop/listing_palermo_p1_$FECHA.html.gz
portero fetch --source zonaprop /propiedades/-48845214.html \
  -o testdata/zonaprop/detail_48845214_$FECHA.html.gz
```

- Usá `.gz`: los tests leen los fixtures comprimidos (`fixture.ReadFile`).
- Poné la fecha en el nombre y **no borres los fixtures viejos**. Mientras sea
  razonable, el parser tiene que seguir leyendo los dos formatos.
- Si `fetch` da código 3, probá con `--fetcher browser`. El fetcher browser
  captura `__PRELOADED_STATE__` antes de que la página lo borre.

## 4. Encontrar qué cambió

```bash
# ¿Sigue el estado embebido?
gzcat testdata/zonaprop/listing_palermo_p1_$FECHA.html.gz | grep -c '__PRELOADED_STATE__'

# Nombres de campos de un aviso, para comparar con los que usa el parser
gzcat testdata/zonaprop/listing_palermo_p1_$FECHA.html.gz | grep -o '"postingId":"[0-9]*"' | head -3
```

Dónde mira cada parser de Zonaprop:

| Parser | Archivo | Lee |
|---|---|---|
| `preloaded` (principal) | `internal/sources/zonaprop/internal/preloaded/preloaded.go` | `window.__PRELOADED_STATE__` → `listStore.listPostings[]` y `listStore.paging`. Los nombres de cada campo están en el struct `posting`; las características, por id (`CFT*`). |
| `dom` (respaldo) | `internal/sources/zonaprop/internal/dom/dom.go` | Tarjetas `[data-qa^="posting "][data-id]` y sus `data-qa` internos (`POSTING_CARD_FEATURES`, `POSTING_CARD_GALLERY`, ...). |
| `detail` (ficha) | `internal/sources/zonaprop/internal/detail/` | `const avisoInfo = {...}` (objeto JS, se convierte con `jsobject`), `mapLatOf`/`mapLngOf` en base64 y, como respaldo, el JSON-LD. |
| URLs de búsqueda | `internal/sources/zonaprop/internal/urls/` | Si cambió la gramática de las URLs (la fuente redirige o da 404), ver `TestGrammarLive`. |

## 5. Arreglar con un test primero

1. Sumá el fixture nuevo a los tests del parser que corresponda, **sin sacar el
   viejo**. Por ejemplo, en `preloaded_test.go` agregá un caso con el archivo
   nuevo y lo que esperás leer de él: total, cantidad de avisos y un aviso
   concreto con precio, barrio y superficie.
2. Corré el test y miralo fallar:
   `go test ./internal/sources/zonaprop/internal/preloaded/ -run TestParseListingPage -v`.
3. Ajustá el parser. Si un campo cambió de nombre, aceptá los dos. Si cambió
   la estructura entera, mantené el camino viejo detrás de un respaldo, como
   hace `sourcekit.Chain`.
4. Si cambió la salida de los exportadores a propósito, regenerá los golden:
   `go test ./internal/adapters/exporter/ -run TestGolden -update`, y revisá el
   diff de `testdata/*.golden` antes de commitear.
5. Si el cambio tocó la gramática de URLs, verificala contra la fuente real
   con pocas búsquedas: `PORTERO_LIVE_TEST=1 PORTERO_LIVE_FILTER=palermo go test -run TestGrammarLive ./internal/sources/zonaprop/internal/urls/`.
6. Corré el kit de conformidad de la fuente: `go test ./internal/sources/zonaprop/`.
7. Corré un fuzz corto de los parsers que tocaste: `FUZZTIME=30s make fuzz`.
   Si encuentra algo, Go guarda la entrada en `testdata/fuzz/`; commiteala con el fix.

## 6. Cerrar

```bash
make all                # formato, lint, vulnerabilidades, tests y build
portero doctor --source zonaprop   # contra la fuente real: tiene que salir con 0
```

- Sumá una línea en `CHANGELOG.md`, sección **Corregido**.
- Cerrá el issue que abrió `drift.yml`, con el link al PR.
- Si el cambio afectó a datos guardados en SQLite (por ejemplo, precios que
  quedaron vacíos unos días), mencionalo en el PR. `diff` puede mostrar falsos
  "cambios de precio" en las corridas de esos días.
