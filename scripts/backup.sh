#!/bin/sh
# Backup de la base con retención: los 7 más recientes y, de los domingos,
# 4 semanales. Corre en el servicio `backup` del docker compose (imagen de
# postgres, con PGHOST/PGUSER/PGPASSWORD/PGDATABASE en el entorno).
#
# El dump se escribe con otro nombre y se renombra al terminar: `serve
# --backup-dir` nunca ve un archivo a medias.
set -eu
dir="${BACKUP_DIR:-/backups}"
mkdir -p "$dir"
stamp=$(date -u +%Y%m%d-%H%M)
tmp="$dir/.portero-$stamp.dump.tmp"
trap 'rm -f "$tmp"' EXIT
# zstd comprime tanto como gzip al máximo en una fracción del tiempo, y el
# backup previo a cada actualización deja de ser la parte lenta.
pg_dump --format=custom --compress="${BACKUP_COMPRESS:-zstd:3}" --file="$tmp"
mv "$tmp" "$dir/portero-$stamp.dump"
if [ "$(date -u +%u)" = 7 ]; then
	cp "$dir/portero-$stamp.dump" "$dir/semanal-$stamp.dump"
fi
# Retención (los nombres llevan la fecha: el orden alfabético es el temporal).
ls -1 "$dir"/portero-*.dump | sort -r | tail -n +8 | while read -r f; do rm -f "$f"; done
ls -1 "$dir"/semanal-*.dump 2>/dev/null | sort -r | tail -n +5 | while read -r f; do rm -f "$f"; done
echo "backup ok: $dir/portero-$stamp.dump ($(du -h "$dir/portero-$stamp.dump" | cut -f1))"
