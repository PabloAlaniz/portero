#!/usr/bin/env bash
# Actualiza un servidor de portero (docker compose) al último release.
#
# Pensado para un timer (ver scripts/systemd/): pregunta a GitHub cuál es el
# último release y, si es más nuevo que el instalado, hace un backup, baja la
# imagen de ese tag, levanta la app y verifica /healthz y las páginas
# públicas. Si algo no responde, vuelve a la imagen anterior. Si no hay nada nuevo, termina sin
# tocar nada. Nadie entra al servidor: es el servidor el que sale a preguntar.
#
# Variables (todas opcionales):
#   PORTERO_DIR         carpeta del docker compose        (~/portero)
#   PORTERO_REPO        repo de GitHub                    (PabloAlaniz/portero)
#   PORTERO_IMAGE_REPO  imagen sin tag                    (ghcr.io/pabloalaniz/portero)
#
# Estado: $PORTERO_DIR/.release (tag instalado) y PORTERO_IMAGE en .env.
# Bitácora: $PORTERO_DIR/deploy.log.
set -euo pipefail

dir="${PORTERO_DIR:-$HOME/portero}"
repo="${PORTERO_REPO:-PabloAlaniz/portero}"
image_repo="${PORTERO_IMAGE_REPO:-ghcr.io/pabloalaniz/portero}"

cd "$dir"
exec 9>"$dir/.autoupdate.lock"
flock -n 9 || exit 0 # ya hay otra corrida

log() {
	echo "$(date -u +%FT%TZ) autoupdate: $*" | tee -a "$dir/deploy.log"
}

tag=$(curl -fsS --max-time 30 -H 'Accept: application/vnd.github+json' \
	"https://api.github.com/repos/$repo/releases/latest" | jq -r '.tag_name // empty') || {
	log "no se pudo consultar el último release"
	exit 1
}
if ! [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	log "tag inesperado: '$tag'"
	exit 1
fi

current=$(cat .release 2>/dev/null || true)
[ "$tag" = "$current" ] && exit 0
# Nunca se baja de versión.
if [ -n "$current" ] && [ "$(printf '%s\n%s\n' "$current" "$tag" | sort -V | tail -n 1)" != "$tag" ]; then
	exit 0
fi

new_image="$image_repo:${tag#v}"
old_image=$(sed -n 's/^PORTERO_IMAGE=//p' .env | tail -n 1)
port=$(sed -n 's/^PORTERO_PORT=//p' .env | tail -n 1)
port="${port:-8080}"

# set_image deja PORTERO_IMAGE=<imagen> en .env (vacío: la saca).
set_image() {
	sed -i '/^PORTERO_IMAGE=/d' .env
	if [ -n "$1" ]; then
		echo "PORTERO_IMAGE=$1" >>.env
	fi
}

healthy() {
	for _ in $(seq 1 36); do
		if curl -fs --max-time 5 -o /dev/null "http://127.0.0.1:$port/healthz"; then
			return 0
		fi
		sleep 5
	done
	return 1
}

# pages_ok pide las páginas públicas que consultan la base: /healthz solo
# dice que el proceso está arriba, no que las consultas siguen andando con
# los datos reales (una página puede dar 500 con la app "sana").
pages_ok() {
	local path
	for path in / /estadisticas /barrios; do
		if ! curl -fs --max-time 30 -o /dev/null "http://127.0.0.1:$port$path"; then
			failed_page=$path
			return 1
		fi
	done
	return 0
}

log "hay release nuevo: ${current:-ninguno} -> $tag"

# La imagen puede tardar unos minutos en aparecer después del release: si
# todavía no está, se reintenta en la próxima corrida.
if ! docker pull -q "$new_image" >/dev/null; then
	log "todavía no se puede bajar $new_image; se reintenta después"
	exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/src" "$tmp/prev"
curl -fsSL --max-time 120 "https://github.com/$repo/archive/refs/tags/$tag.tar.gz" |
	tar -xz -C "$tmp/src" --strip-components=1

# Backup antes de tocar nada (las migraciones corren al arrancar la app).
if ! docker compose exec -T backup /scripts/backup.sh >/dev/null; then
	log "falló el backup previo; no se actualiza"
	exit 1
fi

# Del release solo hacen falta el compose y lo que monta: scripts y ejemplos.
cp docker-compose.yml "$tmp/prev/"
cp "$tmp/src/docker-compose.yml" docker-compose.yml
rsync -a --delete "$tmp/src/scripts/" scripts/
rsync -a --delete "$tmp/src/examples/" examples/

set_image "$new_image"
failed_page=/healthz
if docker compose up -d --no-build app >/dev/null 2>&1 && healthy && pages_ok; then
	echo "$tag" >.release
	# Quedan la imagen nueva y la anterior; el resto se borra.
	docker images "$image_repo" --format '{{.Repository}}:{{.Tag}}' |
		grep -v -x -e "$new_image" -e "${old_image:-$new_image}" |
		xargs -r docker rmi >/dev/null 2>&1 || true
	log "ok: $tag ($new_image)"
	exit 0
fi

log "FALLÓ $tag: la app no responde bien en $failed_page; vuelvo a ${old_image:-la imagen anterior}"
cp "$tmp/prev/docker-compose.yml" docker-compose.yml
set_image "$old_image"
if docker compose up -d --no-build app >/dev/null 2>&1 && healthy; then
	log "vuelta atrás ok (si $tag aplicó una migración, revisá la base: el backup previo está en backups/)"
else
	log "la vuelta atrás TAMBIÉN falló: hay que mirar a mano"
fi
exit 1
