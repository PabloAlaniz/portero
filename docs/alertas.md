# Vigilar búsquedas y alertas (`watch`)

`portero watch` corre las búsquedas de un `searches.yaml` cada cierto
intervalo, guarda todo en una base SQLite (la misma que leen `diff` y `stats`,
ver [datos.md](datos.md)) y manda una alerta cuando una búsqueda tiene avisos
nuevos, bajas o cambios de precio. Ejemplo completo y comentado:
[`examples/searches.yaml`](../examples/searches.yaml).

```yaml
db: portero-watch.db
interval: 6h
notify:
  - type: telegram
    token: ${PORTERO_TELEGRAM_TOKEN}   # los secretos, por variable de entorno
    chat_id: "${PORTERO_TELEGRAM_CHAT}"
searches:
  - name: 2amb-palermo
    source: zonaprop          # opcional: la fuente (ver `portero fuentes`)
    operation: alquiler
    location: palermo
    ambientes: 2
    price_max: 900000
    alert: {price_drops: true, min_change_pct: 3}
```

```bash
portero watch -c searches.yaml --check        # valida y muestra las URLs, sin red
portero watch -c searches.yaml --test-notify  # manda una alerta de ejemplo por cada canal
portero watch -c searches.yaml --once         # un ciclo y sale (para cron / systemd timer)
portero watch -c searches.yaml                # loop cada `interval` (±10 %)
portero notifiers                             # canales disponibles
```

## Canales

- `stdout`: imprime la alerta.
- `webhook`: POST JSON con la alerta completa y el texto. Con `secret`, manda
  el header `X-Portero-Signature: sha256=<HMAC del cuerpo>`.
- `telegram`: bot creado con @BotFather + `chat_id`.
- `slack`: incoming webhook.

Un canal que falla no impide los demás. Los errores nunca muestran la URL del
canal (lleva el token).

## Cómo decide qué avisar

- **Línea de base**: la primera corrida de cada búsqueda no alerta avisos
  nuevos (serían todos).
- **Qué cuenta como nuevo**: por defecto las búsquedas de `watch` se ordenan
  por `publicado-descendente`, así un aviso "nuevo" es uno recién publicado y
  no uno que entró a las primeras páginas porque bajó de precio. MercadoLibre
  no ordena por fecha: en sus búsquedas poné `sort: precio-ascendente`.
- **Bajas**: solo si la búsqueda entra entera en sus páginas (en Zonaprop, máximo
  5). Para vigilar bajas, usá búsquedas acotadas.

## Otros detalles

- **Archivo estricto**: una clave desconocida o una `${VARIABLE}` sin definir
  es un error al arrancar, no una alerta que nunca llega.
- Intervalo mínimo contra Zonaprop: 10 minutos (cada fuente fija el suyo). Con `--once` el código de
  salida sigue la convención (`3` si alguna búsqueda quedó bloqueada).
- Si un canal falla, la alerta de ese ciclo no se reintenta: los cambios ya
  quedaron registrados en la base (`portero diff` los sigue mostrando).
