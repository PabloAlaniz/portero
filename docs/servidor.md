# Modo servidor: cobertura completa en Postgres (`serve`)

Para tener una fuente entera (o una zona) y seguir su evolución, `serve`
recorre un **plan de cobertura** de forma continua y guarda todo en
Postgres. Cada unidad (operación × tipo × ubicación) se recorre entera cada
`every`, con partición por precio, y queda su historial de precios y bajas.
También es el servidor que recibe los [aportes](aportes.md).

```bash
make pg-up                                   # Postgres local en Docker (puerto 55432)
export PORTERO_DATABASE_URL='postgres://portero:portero@127.0.0.1:55432/portero?sslmode=disable'

portero migrate                             # crea/actualiza el esquema
portero coverage seed --check examples/coverage.yaml   # valida y muestra las URLs
portero coverage seed --verify examples/coverage-caba.yaml  # 1 pedido por barrio: ¿existen en la fuente?
portero coverage seed examples/coverage.yaml           # crea las unidades (Retiro)
portero serve --workers 1                   # scheduler + worker; Ctrl-C para parar
```

Mientras corre, desde otra terminal:

```bash
portero coverage list      # unidades: última vuelta completa, avisos, próxima, fallas
portero coverage jobs      # cola y últimos jobs
portero coverage run departamentos-venta-retiro-orden-precio-ascendente   # correr ya
portero coverage pause <unidad>  /  portero coverage resume <unidad>
portero serve --once       # alternativa a dejarlo corriendo: encola lo vencido, vacía la cola y sale
```

- **Una vuelta, una corrida**: si el anti-bot corta un job o se reinicia el
  servidor, el próximo job sigue desde el checkpoint (guardado en la base)
  dentro de la misma corrida. Las bajas se calculan contra la vuelta entera.
- **Bloqueos**: el job queda `blocked` y la unidad se reintenta en 1h, 2h,
  4h… (sin pasar de `every`). Un job sin heartbeat por 10 min (worker caído)
  vuelve a la cola.
- **Slugs inválidos**: `coverage seed --verify` pide la primera página de una
  unidad por ubicación y lista el total de avisos o el error de cada una,
  sin tocar la base. Si igual se siembra un slug inválido, la unidad queda
  `failed` en `coverage jobs` en vez de marcar todo como baja.
- **Redefinir una unidad**: una entrada de `units` puede pisar una que generó
  `matrix` (p. ej. toda CABA, pero Retiro con `views: true`); cualquier otra
  repetición es un error.
- **Volumen**: departamentos en venta en Retiro son ~1.200 avisos (41 páginas,
  unos 6 min por vuelta). CABA completa (`examples/coverage-caba.yaml`, 288
  unidades) lleva del orden de un día por vuelta con un worker: arrancá por lo
  que necesites y medí. Las unidades no deberían superponerse (Retiro y Capital
  Federal a la vez).
- `--format postgres` también funciona en `search` y `crawl` (`-o postgres://…`
  o `PORTERO_DATABASE_URL`).

## Interfaz web

`serve` levanta también la web (`--addr`, default `:8080`; `--workers 0` para
solo web). **La web es abierta**: explorar, ver fichas, estadísticas y bajar
CSV no requiere cuenta. La cuenta (registro abierto en `/signup`, o
`--signup=false` para cerrarlo) sirve para guardar búsquedas y listas de
avisos favoritos. El primer administrador se crea por CLI.

```bash
portero user add vos@ejemplo.com --admin --name "Vos"   # pide la contraseña (o --password-stdin)
portero serve --addr 127.0.0.1:8080 --workers 1
```

- **Evolución semanal**: cada exploración o búsqueda guardada muestra la
  mediana de precio (con la banda p25–p75), la mediana de precio/m² y los
  avisos activos, nuevos y dados de baja por semana (12, 26 o 52 semanas).
  Se calcula del historial (`price_history` guarda un punto solo cuando el
  monto cambia): el precio de cada aviso al cierre de cada semana es el último
  observado. Los atributos del filtro (barrio, tipo, m²) son los actuales; el
  rango de precio se aplica al precio de cada semana. La primera vuelta de
  cada zona es la línea de base: la serie empieza ahí, y el gráfico aparece
  desde la segunda semana. "Mis búsquedas" muestra la variación de la mediana
  a 4 semanas.
- **Estadísticas** (`/estadisticas`, pública):
  - *Cantidad de avisos en CABA* por operación (venta, alquiler permanente,
    temporario) y tipo, un punto por día, con la variación a 7 días. Sale de
    **unidades de conteo** (bloque `counts:` de `coverage.yaml`): en vez de
    recorrer la búsqueda se lee el total que informa su primera página, así
    que todo CABA son 18 pedidos por día. La serie empieza con el primer
    conteo: la fuente no muestra el pasado.
  - *Alquileres en pesos o dólares* y *precio por ambientes* (1, 2, 3, 4+):
    salen de los avisos crawleados, así que cubren las zonas con vuelta
    completa (la página dice cuántas). Zonaprop convierte monedas en sus
    filtros, por eso estos indicadores no se pueden contar con un pedido.
- **Páginas por barrio** (`/barrios`, `/{ciudad}`, `/{ciudad}/{barrio}`,
  públicas): una página por barrio con avisos activos, p. ej. `/caba/palermo`
  o `/tigre/nordelta` (la ciudad sale del aviso; "Capital Federal" se publica
  como `caba`). Muestran el precio por ambientes en alquiler y en venta, el
  m² en venta, el % de alquileres en dólares y los más vistos, con los mismos
  cálculos de Estadísticas acotados al barrio. Son el contenido indexable de
  la web: título y descripción con las cifras del barrio, URL canónica y
  JSON-LD `Dataset`. Un barrio con menos de 20 avisos activos tiene página
  pero con `noindex`. Se sirven desde la ruta comodín `GET /`, así que
  cualquier otra ruta tiene prioridad; una ciudad cuyo slug coincide con una
  ruta (p. ej. `estadisticas`) no tiene página y queda en el log.
- **Buscadores**: `/sitemap.xml` lista la home, Estadísticas, `/barrios`, las
  ciudades y los barrios indexables; `/robots.txt` excluye las rutas de cuenta,
  admin y API. Las URLs del sitemap usan el host del pedido: detrás de un
  proxy, que pase `Host` y `X-Forwarded-Proto`. Las fichas de avisos y las
  exploraciones con filtros llevan `X-Robots-Tag: noindex` (son copia de avisos
  de terceros o combinaciones infinitas de filtros).
- **Vistas**: Zonaprop muestra en la ficha de cada aviso cuántas veces se vio
  y hace cuántos días se publicó. Se miden en la vuelta de crawl de las zonas
  con `views: true` en `coverage.yaml` (1 pedido más por aviso) y en todo
  aviso que alguien tenga en favoritos. La tabla muestra vistas, vistas por
  día publicado y cuántas sumó desde la medición anterior (órdenes "Más
  vistos", "Más vistas por día", "Más vistas recientes"); la ficha, el
  historial de mediciones; Estadísticas, el ranking de los que más suben. Si
  el anti-bot frena las fichas, la vuelta sigue sin ellas (precios y bajas
  se registran igual).
- **Favoritos**: con ☆ en la tabla o en la ficha, cada usuario arma listas
  de avisos ("Favoritos", "Para visitar"…) y ve cuánto cambió cada precio
  desde que lo guardó y cuáles se dieron de baja.
- **Explorar** y **Mis búsquedas**: cada usuario guarda filtros (operación,
  tipos, barrios, ambientes, dormitorios, precio, m²) sobre la base
  compartida; no disparan scraping propio. Cada búsqueda muestra avisos
  activos, mediana de precio y de precio/m² (p25–p75), la tabla paginada y
  ordenable, y pestañas de nuevos, bajas y cambios de precio (7/30/90 días),
  con descarga CSV.
- **Pesos y dólares juntos**: para ordenar por precio o precio/m² y para el
  rango de precio, los montos se convierten con el dólar oficial del BCRA. Se consulta una vez
  por día (1 pedido) y se guarda en `fx_rates`; si el BCRA no responde se
  reintenta cada hora y mientras tanto vale la última. Sin ninguna guardada
  se usa un valor fijo de referencia. Cada aviso muestra su precio
  publicado; las medianas siguen por moneda, y la evolución semanal cuenta
  solo los avisos en la moneda del rango. `serve --dolar-oficial=false` apaga la consulta.
- **Ficha de aviso**: datos, fotos, historial de precio y expensas.
- **Comparar con la zona** (`/comparar`): pegás la URL de un aviso y se lee
  su ficha al momento; los competidores son los avisos guardados en un radio
  (2 km, mismo tipo, ±1 ambiente, ±30 % de superficie por defecto). Muestra
  en qué percentil queda en precio, precio/m², expensas, vistas por día y
  días publicado, cuántos competidores subieron o bajaron el precio,
  gráficos (superficie vs precio, precio/m² semanal del aviso vs la mediana,
  subas y bajas por semana, vistas por día) y conclusiones; exporta CSV.
  Los competidores salen de la base: la zona tiene que estar en la cobertura.
  Sus fichas (vistas) se leen en segundo plano y el grupo se revisa cada día
  mientras la comparación exista. Precios en la moneda del aviso: los
  publicados en otra se informan pero no se convierten.
  Para compartirla: «Imprimir / PDF» arma un informe en A4, y «Crear link
  para compartir» da un link de solo lectura (`/c/<token>`) que se abre sin
  cuenta y se revoca con «Dejar de compartir».
- No se verifica el email (no hay servicio de correo): la cuenta solo guarda
  preferencias propias.
- **Administración** (rol admin): cobertura (correr ahora, pausar), cola de
  jobs en vivo y usuarios.
- Seguridad: contraseñas con bcrypt, sesión en cookie `HttpOnly`/`SameSite=Lax`
  (y `Secure` por HTTPS, también detrás de un proxy con `X-Forwarded-Proto`),
  token CSRF por sesión y chequeo de origen en todo POST, límite de intentos
  de login y de altas por IP, `statement_timeout` de 10 s en Postgres para las consultas públicas, CSP sin
  scripts inline. htmx y Chart.js van embebidos en el binario (sin CDN).
- **Medición de visitas (opcional)**: `--tag-manager GTM-XXXXXXX` (o
  `PORTERO_TAG_MANAGER_ID` en `.env`) carga ese contenedor de Google Tag
  Manager en todas las páginas, para medir con Google Analytics. Apagado por
  defecto: sin contenedor, la web no carga nada de terceros. Con contenedor,
  la CSP suma solo los hosts de Tag Manager y Analytics; los scripts inline
  siguen prohibidos, así que las etiquetas de «HTML personalizado» no corren
  (la etiqueta de Google Analytics sí). La CLI y `portero app` nunca miden.
- `portero user list|passwd|disable|enable|role` para mantener usuarios.
- **Detrás de un reverse proxy** agregá `--trust-proxy`: la IP de los límites
  sale de la **última** entrada de `X-Forwarded-For`, la que agrega el proxy
  (las anteriores las puede inventar el cliente). Supone un solo proxy
  adelante (nginx, Caddy, Traefik) que agrega la IP al header; no lo uses si
  `serve` queda expuesto sin proxy, porque cualquiera podría elegir su IP.
- La API de aportes valida como mucho dos aportes a la vez; el resto recibe
  `503` y la CLI los reintenta más tarde.

Comparar con la zona desde la terminal, sin guardar nada (o con
`--save --user` para que lo siga `serve`):

```bash
portero compare /propiedades/clasificado/...-60024910.html
portero compare 60024910 --radius 1.5km --rooms-delta 0 --area-tol 0.2 --fetch-details
portero compare 60024910 --format csv > competencia.csv
```

## Producción con Docker

`docker-compose.yml` levanta Postgres, `serve` (web + scheduler + 1 worker) y
un servicio de backup; la configuración va en `.env` (ver `.env.example`):

```bash
cp .env.example .env && $EDITOR .env      # contraseña de la base, puerto, Telegram
docker compose up -d --build
docker compose exec app portero alert test   # ¿llegan los avisos?
docker compose watch                          # desarrollo: recompila y reinicia al cambiar el código
```

Con `watch`, cada cambio en `cmd/`, `internal/` o `go.mod` reconstruye la
imagen (con caché, unos segundos) y reinicia la app; el job en curso se
corta y se retoma desde su checkpoint.

- **Backups**: `scripts/backup.sh` corre al arrancar y cada 24 h; deja los 7
  más recientes y 4 semanales en `./backups` (comprimidos con zstd;
  `BACKUP_COMPRESS` lo cambia). Probar uno sin tocar la base en
  uso: `docker compose exec backup /scripts/restore.sh --check /backups/<archivo>.dump`.
  Restaurar de verdad: `docker compose stop app` y
  `docker compose exec backup /scripts/restore.sh /backups/<archivo>.dump portero`.
- **Avisos de operación** (salida estándar y, con `PORTERO_ALERT_TELEGRAM_TOKEN`
  y `PORTERO_ALERT_TELEGRAM_CHAT`, Telegram): una unidad que falla o queda
  bloqueada `--alert-after` veces seguidas (default 3; un solo aviso, no uno
  por intento), cuando se recupera, y cuando el último backup de
  `--backup-dir` tiene más de `--backup-max-age` (26 h). También cuando una
  página de la web falla dos revisiones seguidas: el servidor se pide a sí
  mismo `/`, `/estadisticas` y `/barrios` cada 5 minutos
  (`--page-check-paths`, `--page-check-every`; con 0 no revisa). `/healthz`
  solo dice que el proceso vive; esto detecta una página que da error.
- En una Mac, si el equipo se suspende el crawler se frena y retoma solo.

### Actualizar solo con cada release

`scripts/autoupdate.sh` deja el servidor en el último release sin compilar
nada y sin abrir ningún puerto: es el servidor el que sale a preguntar.
Cada corrida hace un pedido a GitHub; si no hay release nuevo, termina ahí.
Si lo hay:

1. baja la imagen de ese tag de `ghcr.io/pabloalaniz/portero` (nunca `latest`);
2. hace un backup de la base;
3. trae del release el `docker-compose.yml`, `scripts/` y `examples/`;
4. levanta la app, espera a que responda `/healthz` y pide las páginas
   públicas (`/`, `/estadisticas`, `/barrios`);
5. si no responde, vuelve a la imagen anterior.

Todo queda anotado en `deploy.log`. La versión instalada está en `.release`
y la imagen en uso, en `PORTERO_IMAGE` de `.env`. Nunca baja de versión.

```bash
cp scripts/autoupdate.sh ./autoupdate.sh     # copia fuera de scripts/, que se pisa en cada release
sudo cp scripts/systemd/portero-autoupdate.* /etc/systemd/system/
sudoedit /etc/systemd/system/portero-autoupdate.service   # User y ruta
sudo systemctl daemon-reload && sudo systemctl enable --now portero-autoupdate.timer
systemctl list-timers portero-autoupdate.timer            # próxima corrida
```

Necesita `curl`, `jq`, `rsync` y que el usuario pueda usar Docker. La
vuelta atrás cambia la imagen, no la base: si el release aplicó una
migración, el backup previo queda en `backups/`.

### La imagen Docker

La imagen de `ghcr.io/pabloalaniz/portero` trae Chromium para el fetcher
`browser` y corre como usuario sin privilegios en `/data`. Adentro del
contenedor Chrome va sin sandbox (`PORTERO_BROWSER_NO_SANDBOX=1`): el sandbox
necesita namespaces que Docker no da por defecto, y el contenedor ya aísla el
proceso. Fuera de Docker no se usa.

```bash
docker build -t portero . && docker run --rm portero search --location palermo --fetcher browser
```
