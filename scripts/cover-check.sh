#!/bin/sh
# Falla si la cobertura total (con -coverpkg=./...) baja de COVER_MIN.
set -eu
COVER_MIN="${COVER_MIN:-78}"
PROFILE="${PROFILE:-coverage.out}"
go test -count=1 -coverpkg=./... -coverprofile="$PROFILE" ./... >/dev/null
total=$(go tool cover -func="$PROFILE" | awk '/^total:/ {sub("%", "", $3); print $3}')
echo "cobertura total: ${total}% (mínimo ${COVER_MIN}%)"
awk -v t="$total" -v m="$COVER_MIN" 'BEGIN { exit (t + 0 < m + 0) }' || {
	echo "la cobertura bajó del mínimo" >&2
	exit 1
}
