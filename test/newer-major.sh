#!/usr/bin/env bash
# Builds dumps from a newer PostgreSQL major, for the version-mismatch cases.
#
#   SPAREKEYDB_PG17_BIN=/usr/lib/postgresql/17/bin ./test/newer-major.sh
#
# A dump from a newer major cannot be produced by the target server itself, so
# this starts a throwaway cluster, dumps from it, and stops it again.
set -euo pipefail

BIN="${SPAREKEYDB_PG17_BIN:?set SPAREKEYDB_PG17_BIN to a PostgreSQL 17 bin directory}"
OUT="$(cd "$(dirname "$0")" && pwd)/fixtures"
PORT="${SPAREKEYDB_PG17_PORT:-55439}"
DATA="$(mktemp -d)"

cleanup() {
  "$BIN/pg_ctl" -D "$DATA" -m immediate stop >/dev/null 2>&1 || true
  rm -rf "$DATA"
}
trap cleanup EXIT

"$BIN/initdb" -D "$DATA" -U postgres --auth=trust -E UTF8 --locale=C >/dev/null
"$BIN/pg_ctl" -D "$DATA" -l "$DATA/log" -o "-p $PORT -k /tmp -c listen_addresses=127.0.0.1" start >/dev/null
sleep 1

DSN="postgres://postgres@127.0.0.1:$PORT/postgres"
psql "$DSN" -q -c "CREATE DATABASE newer" >/dev/null
psql "${DSN%/*}/newer" -q -v ON_ERROR_STOP=1 \
  -c "CREATE TABLE widgets (id serial PRIMARY KEY, name text NOT NULL)" \
  -c "INSERT INTO widgets (name) VALUES ('a'), ('b'), ('c')" >/dev/null

mkdir -p "$OUT"
"$BIN/pg_dump" "${DSN%/*}/newer" -Fp -f "$OUT/newer.sql"
"$BIN/pg_dump" "${DSN%/*}/newer" -Fc -f "$OUT/newer.dump"

echo "built newer.sql and newer.dump from $("$BIN/postgres" --version | cut -d' ' -f1-2)"
