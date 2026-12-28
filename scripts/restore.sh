#!/bin/sh
# Restaura un backup de scripts/backup.sh. Usa PGHOST/PGUSER/PGPASSWORD del
# entorno (dentro del contenedor db o backup del compose).
#
#   restore.sh --check /backups/portero-AAAAMMDD-HHMM.dump
#       lo restaura en una base temporal, muestra los conteos y la borra:
#       prueba el backup sin tocar la base en uso.
#   restore.sh /backups/portero-AAAAMMDD-HHMM.dump portero
#       pisa la base indicada. Pará antes la app (docker compose stop app).
set -eu
check=false
if [ "${1:-}" = "--check" ]; then
	check=true
	shift
fi
file="${1:?uso: restore.sh [--check] <archivo.dump> [base]}"
[ -s "$file" ] || { echo "no existe o está vacío: $file" >&2; exit 1; }

if $check; then
	db="portero_restore_check"
	dropdb --if-exists "$db"
	createdb "$db"
	trap 'dropdb --if-exists "$db"' EXIT
	pg_restore --no-owner --dbname="$db" "$file"
	psql -X -q -d "$db" -c "SELECT
		(SELECT MAX(version) FROM schema_migrations) AS esquema,
		(SELECT COUNT(*) FROM listings) AS avisos,
		(SELECT COUNT(*) FROM price_history) AS historial,
		(SELECT COUNT(*) FROM coverage_units) AS unidades,
		(SELECT COUNT(*) FROM users) AS usuarios"
	echo "backup ok: se restauró completo en una base temporal (ya borrada)"
	exit 0
fi

db="${2:?falta la base destino (p. ej. portero)}"
pg_restore --clean --if-exists --no-owner --dbname="$db" "$file"
echo "restaurado $file en $db"
