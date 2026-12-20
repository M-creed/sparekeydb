#!/usr/bin/env bash
# Builds the fixture database and the dump files the smoke test uses.
#
#   ./test/fixtures.sh db      create the source databases and their data
#   ./test/fixtures.sh dumps   build the dump files from them
#   ./test/fixtures.sh         both
#
# The two halves are separate because capture has to run between them: a
# manifest taken before the dump is what proves the dump complete, and taken
# after it would look stale.
set -euo pipefail

MODE="${1:-all}"
HERE="$(cd "$(dirname "$0")" && pwd)"
OUT="$HERE/fixtures"
DSN="${SPAREKEYDB_SOURCE_DSN:-postgres://postgres@127.0.0.1:55432/postgres}"
SRC_DB="sk_src"
SRC_DSN="${DSN%/*}/$SRC_DB"
EXT_DSN="${DSN%/*}/sk_ext"
ROLES_DSN="${DSN%/*}/sk_roles"

if [ "$MODE" = "all" ] || [ "$MODE" = "db" ]; then
  psql "$DSN" -q -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS $SRC_DB" >/dev/null
  psql "$DSN" -q -v ON_ERROR_STOP=1 -c "CREATE DATABASE $SRC_DB" >/dev/null

  psql "$SRC_DSN" -q -v ON_ERROR_STOP=1 <<'SQL'
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE SCHEMA reporting;

CREATE TABLE users (
    id          serial PRIMARY KEY,
    email       text NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE orders (
    id        bigserial PRIMARY KEY,
    user_id   integer NOT NULL REFERENCES users(id),
    total     numeric(10,2) NOT NULL,
    note      text
);

CREATE TABLE order_items (
    order_id integer NOT NULL REFERENCES orders(id),
    sku      text NOT NULL,
    qty      integer NOT NULL,
    PRIMARY KEY (order_id, sku)
);

CREATE TABLE audit (
    id      serial PRIMARY KEY,
    payload jsonb NOT NULL,
    digest  bytea
);

CREATE TABLE reporting.daily_totals (
    day    date PRIMARY KEY,
    amount numeric(14,2) NOT NULL
);

CREATE INDEX orders_user_idx ON orders (user_id);
CREATE INDEX orders_note_idx ON orders (note) WHERE note IS NOT NULL;

INSERT INTO users (email, created_at)
SELECT 'user' || i || '@example.com', now() - (i || ' hours')::interval
FROM generate_series(1, 1200) AS i;

INSERT INTO orders (user_id, total, note)
SELECT 1 + (i % 1200), (i % 900) + 0.99,
       CASE WHEN i % 97 = 0 THEN E'tab\there\nand a newline \\ backslash'
            WHEN i % 89 = 0 THEN 'عميل جديد'
            ELSE NULL END
FROM generate_series(1, 5000) AS i;

INSERT INTO order_items (order_id, sku, qty)
SELECT 1 + (i % 5000), 'SKU-' || (i % 300), 1 + (i % 4)
FROM generate_series(1, 12000) AS i
ON CONFLICT DO NOTHING;

INSERT INTO audit (payload, digest)
SELECT jsonb_build_object('n', i, 'kind', 'login'), digest('row' || i, 'sha256')
FROM generate_series(1, 300) AS i;

INSERT INTO reporting.daily_totals (day, amount)
SELECT current_date - i, i * 12.5 FROM generate_series(1, 30) AS i;
SQL

  # A database that needs an extension, for the missing-extension case.
  psql "$DSN" -q -c "DROP DATABASE IF EXISTS sk_ext" >/dev/null
  psql "$DSN" -q -c "CREATE DATABASE sk_ext" >/dev/null
  psql "$EXT_DSN" -q -v ON_ERROR_STOP=1 <<'SQL'
CREATE EXTENSION citext;
CREATE TABLE contacts (
    id    serial PRIMARY KEY,
    email citext UNIQUE
);
INSERT INTO contacts (email) VALUES ('A@Example.com'), ('b@example.com');
SQL

  # A database whose objects belong to a role the target will not have.
  psql "$DSN" -q -c "DROP ROLE IF EXISTS app_owner" >/dev/null 2>&1 || true
  psql "$DSN" -q -c "CREATE ROLE app_owner" >/dev/null
  psql "$DSN" -q -c "DROP DATABASE IF EXISTS sk_roles" >/dev/null
  psql "$DSN" -q -c "CREATE DATABASE sk_roles" >/dev/null
  psql "$ROLES_DSN" -q -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE app_data (id serial PRIMARY KEY, note text NOT NULL);
ALTER TABLE app_data OWNER TO app_owner;
INSERT INTO app_data (note) VALUES ('a'), ('b'), ('c');
SQL

  echo "source rows:"
  psql "$SRC_DSN" -tA -c "SELECT 'users='||count(*) FROM users UNION ALL SELECT 'orders='||count(*) FROM orders UNION ALL SELECT 'items='||count(*) FROM order_items UNION ALL SELECT 'audit='||count(*) FROM audit"
fi

if [ "$MODE" = "all" ] || [ "$MODE" = "dumps" ]; then
  mkdir -p "$OUT"

  # 1. A healthy custom-format dump.
  pg_dump "$SRC_DSN" -Fc -f "$OUT/good.dump"

  # 2. Same database, but one table's data was left out. Restores cleanly and
  #    exits 0, which is exactly the backup a naive drill calls healthy.
  pg_dump "$SRC_DSN" -Fc --exclude-table-data=public.audit -f "$OUT/missing-data.dump"

  # 3. orders data left out but order_items kept: the restore reports foreign
  #    key violations, carries on, and pg_restore exits 1.
  pg_dump "$SRC_DSN" -Fc --exclude-table-data=public.orders -f "$OUT/fk-broken.dump"

  # 4. A custom dump cut off in the middle, the way a failed copy leaves one.
  head -c 4000 "$OUT/good.dump" > "$OUT/truncated.dump"

  # 5. Directory and tar formats.
  rm -rf "$OUT/good.dir"
  pg_dump "$SRC_DSN" -Fd -f "$OUT/good.dir"
  pg_dump "$SRC_DSN" -Ft -f "$OUT/good.tar"

  # 6. A plain SQL dump.
  pg_dump "$SRC_DSN" -Fp -f "$OUT/good.sql"

  # 7. A plain SQL dump cut off inside a COPY block, no terminator.
  awk 'BEGIN{copy=0;n=0} /^COPY /{copy=1; print; next} copy==1{n++; print; if(n>=50) exit} {print}' \
    "$OUT/good.sql" > "$OUT/truncated.sql"

  # 8. Schema only: every table present, every table empty.
  pg_dump "$SRC_DSN" -Fp --schema-only -f "$OUT/empty.sql"

  # 9. A dump that needs an extension the target may not have.
  pg_dump "$EXT_DSN" -Fc -f "$OUT/missing-extension.dump"

  # 10. Objects owned by a role, dumped and then dropped, so the target cannot
  #     satisfy the ownership.
  pg_dump "$ROLES_DSN" -Fc -f "$OUT/missing-role.dump"
  pg_dump "$ROLES_DSN" -Fp -f "$OUT/missing-role.sql"
  psql "$ROLES_DSN" -q -c "REASSIGN OWNED BY app_owner TO postgres" >/dev/null 2>&1 || true
  psql "$ROLES_DSN" -q -c "DROP OWNED BY app_owner" >/dev/null 2>&1 || true
  psql "$DSN" -q -c "DROP ROLE IF EXISTS app_owner" >/dev/null 2>&1 || true

  # 11. Dumps from a newer major, when a PostgreSQL 17 install is available.
  if [ -n "${SPAREKEYDB_PG17_BIN:-}" ]; then
    SPAREKEYDB_PG17_BIN="$SPAREKEYDB_PG17_BIN" "$HERE/newer-major.sh" >/dev/null
  fi

  # 12. Not a dump at all.
  echo "this is a log file, not a backup" > "$OUT/not-a-dump.dump"

  ls -la "$OUT"
fi
