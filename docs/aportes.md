# Aportar a una web compartida (`contribute`)

Cada quien busca sus propiedades en su computadora. Por defecto esas
búsquedas se suman a una web compartida, donde cada aviso va juntando historia
que una sola persona no tiene: precio en el tiempo, días publicado, vistas y
bajas. Si dos personas buscan Retiro, Retiro se actualiza dos veces; lo que
nadie busca no está en la web, pero cualquiera lo puede bajar con la CLI.

```bash
portero search --location retiro           # aporta esta corrida (la clave se crea sola)
portero search --location retiro --share=false   # esta corrida no se aporta
portero contribute off                     # no aportar nunca (on vuelve a aportar)
portero contribute status                  # aportes aceptados y pendientes
portero contribute flush                   # reintentar pendientes
portero contribute logout                  # borra la clave y deja de aportar
```

Aportar es el valor por defecto en `search`, `crawl`, `detail` y `watch`, y
se puede apagar: `--share=false` (o `PORTERO_SHARE=0`) para una corrida,
`portero contribute off` para todas. La primera corrida que aporta lo avisa
por pantalla. Las fuentes marcadas como privadas (hoy, `argenprop`) no se
aportan nunca. Un `--share` explícito aporta esa corrida aunque esté apagado.
En `portero app`, la casilla «Aportar esta búsqueda» viene marcada:
desmarcala para que la búsqueda quede solo en tu computadora.

La web compartida es una constante del código
(`config.DefaultContributeServer`); `PORTERO_CONTRIBUTE_SERVER` la cambia
(p. ej. `http://127.0.0.1:8081` para probar con un `serve` local). La
primera vez que se aporta se pide ahí una clave anónima y se guarda; si el
servidor no responde, la búsqueda sigue igual sin aportar.

## Qué se envía y cómo

- **Qué se envía:** los avisos encontrados, la búsqueda (operación, tipo,
  zona, filtros), si se recorrió entera, la versión y una muestra del HTML
  de las páginas (el resto, solo su hash). **No** se envía nombre, email,
  cookies ni nada de la computadora; la clave es anónima y el servidor
  guarda solo su hash.
- **El servidor nunca pide nada:** la herramienta solo sube lo que el
  usuario eligió buscar, al ritmo de siempre (mismos delays, mismo tope
  de páginas de la fuente). No hay tareas ni URLs asignadas desde el servidor.
- **Nunca rompe la búsqueda local:** la corrida se escribe primero en disco
  (`~/.config/portero/spool` o el equivalente del sistema) y se sube al
  terminar; si no hay red queda pendiente.
- **Verificación:** el servidor vuelve a parsear el HTML de muestra con su
  propio parser y compara: cada aviso que dice venir de una página
  verificada tiene que estar en ella con el mismo precio. Si más del 5 % no
  coincide, el aporte queda en cuarentena y no se escribe.
- **Un aporte no reescribe lo que escribió otro:** el texto, las fotos y la
  ubicación de un aviso los fija quien lo subió primero. Si después lo sube
  otra clave, solo se actualizan el precio y las expensas, y queda anotado
  que también lo vio. Si esa clave además leyó la página del aviso, completa
  los datos que faltaban (sin cambiar ninguno de los que ya estaban) y deja
  su medición de vistas. Un aviso que el servidor bajó del sitio por su cuenta
  no se modifica. Si un administrador deshabilita una clave, sus avisos
  dejan de estar protegidos y el próximo aporte los corrige.
- **Fotos:** solo se guardan las fotos servidas por el CDN de la fuente; las
  de cualquier otro host se descartan y la web tampoco las cargaría.
- Cada aviso y cada línea del aporte tienen un tope de tamaño.
- **Verificación contra el sitio:** como la muestra de HTML la elige y la
  manda quien aporta, el servidor además sortea 3 avisos de **todo** el
  aporte (con o sin página de muestra) y baja su ficha del sitio real, al
  ritmo de siempre. Si alguna no existe o tiene otro precio, el aporte
  queda en cuarentena (si justo cambió el precio de un aviso sorteado, ese
  aporte se pierde; la clave sigue sirviendo). Una ficha que no se puede
  leer (anti-bot, red) no cuenta para ningún lado, pero si no se pudo leer
  ninguna el aporte no se acepta: el servidor responde `503` y tu compu lo
  reintenta más tarde. La verificación hace un solo intento por ficha y
  dura 45 segundos como mucho; si el sitio frena al servidor, corta ahí y
  vale lo que haya comparado. La URL de cada aviso tiene que ser exactamente la de
  su ficha en el sitio, sin parámetros: es la única página que el servidor
  baja por un aporte. `serve --contribution-spot-checks` cambia cuántos
  avisos se verifican (`0` apaga esta verificación y el servidor no le pide
  nada al sitio por los aportes).
- Una corrida se sube en partes de 500 avisos, a medida que avanza: cada
  parte sale en segundo plano apenas se cierra y la última al terminar, así
  que una corrida larga se ve en la web mientras corre. Cada parte es un
  aporte completo y se verifica por separado. Si el servidor no responde,
  las partes quedan en la carpeta de pendientes y salen en la corrida
  siguiente; si el proceso se corta de golpe, lo que llegó a escribirse se
  rescata como aporte incompleto unas horas después. Por ahora
  los aportes no marcan bajas (eso queda para cuando haya consenso entre
  varios aportantes).

## Del lado del servidor

`serve` (ver [servidor.md](servidor.md)) recibe aportes en `/api/v1` por
defecto (`--contributions=false` para apagarlo). El servidor
no se aporta a sí mismo aunque la máquina tenga una clave guardada.

La página pública **`/zonas`** muestra qué tan al día está cada zona:
último dato, avisos activos, cuántos tienen la ficha leída en los últimos
30 días y cuántos aportantes la vieron en 30 días, con el comando exacto
para sumarla (`portero search --location <zona>`). Se puede ordenar por
las zonas más viejas o por las que tienen más fichas por leer.

Lo único que el servidor baja por su cuenta es barato:

- **Sitemap de avisos** (`--sitemap-every`, default 12 h; `0` = nunca), de
  cada fuente que lo publica (hoy Zonaprop): el índice y sus archivos de
  avisos, unos pocos pedidos. Listan los avisos
  publicados recientemente con su fecha, sin precio ni zona. Se guardan
  en `sitemap_postings` y `/zonas` muestra cuántos se publican por día.
- **Conteos** (`counts:` en el plan de cobertura): 1 pedido por búsqueda.
  `examples/coverage-gba.yaml` cuenta venta y alquiler de departamentos y
  casas en 24 partidos del GBA (96 pedidos por día); sus slugs no están
  verificados, corré `coverage seed --verify` antes de sembrarlo.
