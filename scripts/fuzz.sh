#!/bin/sh
# Corre cada Fuzz* del repo durante FUZZTIME (default 10s).
# `go test -fuzz` acepta un solo target por paquete, por eso el loop.
set -eu
FUZZTIME="${FUZZTIME:-10s}"
grep -rl --include='*_test.go' '^func Fuzz' . | while read -r file; do
	pkg="./$(dirname "${file#./}")"
	grep -o '^func Fuzz[A-Za-z0-9_]*' "$file" | sed 's/^func //' | while read -r fn; do
		echo "== $pkg $fn ($FUZZTIME)"
		go test -run '^$' -fuzz "^${fn}\$" -fuzztime "$FUZZTIME" "$pkg"
	done
done
