#!/usr/bin/env bash
# SpareKeyDB smoke test.
#
# Two commands, two halves of the promise:
#   capture  runs on the source before pg_dump and records what a complete
#            dump must contain
#   run      restores the dump and checks it against that manifest
#
#   SPAREKEYDB_DSN=postgres://postgres@127.0.0.1:5432/postgres \
#   SPAREKEYDB_SOURCE_DSN=postgres://postgres@127.0.0.1:5432/postgres \
#       ./test/smoke.sh
#
# With SPAREKEYDB_SOURCE_DSN set the fixtures and the manifest are rebuilt
# from the live source. Without SPAREKEYDB_DSN the docker target is used.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
FIX="$HERE/fixtures"
TMP="$(mktemp -d)"
BIN="$TMP/sparekeydb"
FAILED=0

cd "$ROOT" || exit 1
echo "building"
go build -o "$BIN" . || exit 1

if [ -n "${SPAREKEYDB_SOURCE_DSN:-}" ]; then
  echo "building the fixture database"
  SPAREKEYDB_SOURCE_DSN="$SPAREKEYDB_SOURCE_DSN" "$HERE/fixtures.sh" db >/dev/null || exit 1
fi

if [ -n "${SPAREKEYDB_DSN:-}" ]; then
  TARGET=(--target local --dsn "$SPAREKEYDB_DSN")
  SERVER_DSN="$SPAREKEYDB_DSN"
  echo "target: local server"
else
  TARGET=(--target docker)
  SERVER_DSN=""
  echo "target: docker"
fi

# The fixture database lives next to the server DSN.
MANIFEST_DSN=""
if [ -n "${SPAREKEYDB_SOURCE_DSN:-}" ]; then
  case "$SPAREKEYDB_SOURCE_DSN" in
    */) MANIFEST_DSN="${SPAREKEYDB_SOURCE_DSN}sk_src" ;;
    *)  MANIFEST_DSN="${SPAREKEYDB_SOURCE_DSN%/*}/sk_src" ;;
  esac
fi

# derive_manifest <sql dump> <out>: write a manifest from the dump's own contents.
# Used only when no source server is available to run capture against.
derive_manifest() {
  local sql="$1" out="$2"
  awk '
    function esc(s) { gsub(/"/, "\\\"", s); return s }
    /^CREATE TABLE / { t=$3; sub(/\(.*/,"",t); tables[++nt]=t; next }
    /^COPY / { t=$2; sub(/\(.*/,"",t); cur=t; incopy=1; next }
    incopy && /^\\\.$/ { incopy=0; cur=""; next }
    incopy { rows[cur]++; next }
    /^CREATE EXTENSION / {
      if (match($0, /IF NOT EXISTS [A-Za-z0-9_]+/)) { e=substr($0, RSTART+14, RLENGTH-14) } else { e=$4 }
      sub(/;.*/,"",e); if (e != "") exts[++ne]=e; next
    }
    /^CREATE SCHEMA / { sc=$3; sub(/;.*/,"",sc); schs[++ns]=sc; next }
    /^SELECT pg_catalog.setval\(/ {
      n=split($0, q, "\047")
      if (n >= 3) { name=q[2]; v=q[3]; gsub(/[^0-9]/, "", v); if (name != "" && v != "") seqs[name]=v }
      next
    }
    END {
      printf "{\n  \"schema_version\": \"1.1\",\n"
      printf "  \"tool\": \"sparekeydb smoke fixture, derived from the dump\",\n"
      printf "  \"captured_at\": \"\",\n"
      printf "  \"source\": {\"dsn_redacted\": \"fixture\", \"database\": \"sk_src\", \"server_version\": \"14\", \"server_version_num\": 140000, \"encoding\": \"UTF8\"},\n"
      printf "  \"tables\": ["
      for (i=1;i<=nt;i++) printf "%s\"%s\"", (i>1?", ":""), esc(tables[i])
      printf "],\n  \"rows_by_table\": {"
      total=0; first=1
      for (t in rows) { if (!first) printf ", "; printf "\"%s\": %d", esc(t), rows[t]; first=0; total+=rows[t] }
      printf "},\n  \"rows_total\": %d,\n", total
      printf "  \"schemas\": ["
      for (i=1;i<=ns;i++) printf "%s\"%s\"", (i>1?", ":""), esc(schs[i])
      printf "],\n  \"extensions\": ["
      for (i=1;i<=ne;i++) printf "%s\"%s\"", (i>1?", ":""), esc(exts[i])
      printf "],\n  \"sequences\": {"
      first=1
      for (k in seqs) { if (!first) printf ", "; printf "\"%s\": %d", esc(k), seqs[k]; first=0 }
      printf "}\n}\n"
    }
  ' "$sql" > "$out"
}

# expect <name> <exit> <reason code or -> <args...>
expect() {
  local name="$1" want_exit="$2" want_code="$3"
  shift 3
  local out code ok=1
  out="$("$BIN" run "$@" --json "$TMP/$name.json" --html "$TMP/$name.html" 2>&1)"
  code=$?
  if [ "$code" != "$want_exit" ]; then
    ok=0
    echo "  exit was $code, expected $want_exit"
  fi
  if [ "$want_code" != "-" ]; then
    if ! jq -e --arg c "$want_code" '.run.failure_reasons | map(.code) | index($c) != null' "$TMP/$name.json" >/dev/null 2>&1; then
      ok=0
      echo "  reason $want_code missing, got: $(jq -c '.run.failure_reasons | map(.code)' "$TMP/$name.json" 2>/dev/null)"
    fi
  fi
  if [ "$ok" = 1 ]; then
    printf 'ok   %s\n' "$name"
  else
    printf 'FAIL %s\n' "$name"
    echo "$out" | sed 's/^/     /'
    FAILED=1
  fi
}

# expect_code <name> <reason code>: the report already on disk carries this code
expect_code() {
  local name="$1" want="$2"
  if jq -e --arg c "$want" '.run.failure_reasons | map(.code) | index($c) != null' "$TMP/$name.json" >/dev/null 2>&1; then
    printf 'ok   %s carries %s\n' "$name" "$want"
  else
    echo "FAIL $name is missing reason $want, got: $(jq -c '.run.failure_reasons | map(.code)' "$TMP/$name.json" 2>/dev/null)"
    FAILED=1
  fi
}

# expect_result <name> <result> <completeness>
expect_result() {
  local name="$1" want="$2" want_c="$3"
  if jq -e --arg r "$want" --arg c "$want_c" '.run.result == $r and .run.completeness == $c' "$TMP/$name.json" >/dev/null 2>&1; then
    printf 'ok   %s is %s with completeness %s\n' "$name" "$want" "$want_c"
  else
    printf 'FAIL %s: result %s, completeness %s\n' "$name" \
      "$(jq -r '.run.result' "$TMP/$name.json" 2>/dev/null)" \
      "$(jq -r '.run.completeness' "$TMP/$name.json" 2>/dev/null)"
    FAILED=1
  fi
}

echo
echo "capture"
MANIFEST="$TMP/manifest.json"
if [ -n "$MANIFEST_DSN" ]; then
  if "$BIN" capture --dsn "$MANIFEST_DSN" --out "$MANIFEST" --digests >"$TMP/capture.log" 2>&1; then
    echo "ok   capture: $(tail -1 "$TMP/capture.log")"
  else
    echo "FAIL capture"
    cat "$TMP/capture.log" | sed 's/^/     /'
    FAILED=1
  fi
  if jq -e '.tables | length > 0' "$MANIFEST" >/dev/null 2>&1 && jq -e '.rows_total > 0' "$MANIFEST" >/dev/null 2>&1; then
    echo "ok   manifest has tables and rows"
  else
    echo "FAIL manifest is empty"
    FAILED=1
  fi
  if jq -e '.digests | length > 0' "$MANIFEST" >/dev/null 2>&1; then
    echo "ok   manifest has data digests"
  else
    echo "FAIL manifest has no digests"
    FAILED=1
  fi
else
  # No source server: derive the manifest from the committed plain-SQL dump, so
  # its numbers come from the fixtures instead of being copied by hand. A
  # hand-written copy went stale once already (order_items 5000 against a dump
  # holding 12000), which made this branch impossible to pass as shipped.
  derive_manifest "$FIX/good.sql" "$MANIFEST"
  if jq -e '.rows_total > 0 and (.tables | length) > 0' "$MANIFEST" >/dev/null 2>&1; then
    echo "ok   manifest derived from the dump: $(jq -r '"\(.tables|length) tables, \(.rows_total) rows"' "$MANIFEST")"
  else
    echo "FAIL could not derive a manifest from $FIX/good.sql"
    FAILED=1
  fi
fi

if [ -n "${SPAREKEYDB_SOURCE_DSN:-}" ]; then
  echo "building the dumps"
  SPAREKEYDB_SOURCE_DSN="$SPAREKEYDB_SOURCE_DSN" "$HERE/fixtures.sh" dumps >/dev/null || exit 1
fi

for f in good.dump good.sql good.dir good.tar missing-data.dump fk-broken.dump \
         truncated.dump truncated.sql empty.sql missing-extension.dump missing-role.dump not-a-dump.dump; do
  if [ ! -e "$FIX/$f" ]; then
    echo "missing fixture $f, run test/fixtures.sh first" >&2
    exit 1
  fi
done

echo
echo "a complete backup, with a manifest"
expect good-verified 0 - --dump "$FIX/good.dump" "${TARGET[@]}" --manifest "$MANIFEST"
expect_result good-verified pass verified

echo
echo "the same backup without one"
expect good-unverified 3 - --dump "$FIX/good.dump" "${TARGET[@]}"
expect_result good-unverified pass_unverified unverified

echo
echo "a pipeline that demands a manifest"
expect good-required 1 manifest.missing --dump "$FIX/good.dump" "${TARGET[@]}" --require-manifest

echo
echo "other dump formats"
expect plain-sql 0 - --dump "$FIX/good.sql" "${TARGET[@]}" --manifest "$MANIFEST"
expect directory 0 - --dump "$FIX/good.dir" "${TARGET[@]}" --manifest "$MANIFEST"
expect tar 0 - --dump "$FIX/good.tar" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "a restore in a different session timezone"
# A timestamptz renders in the session's zone, and a dump records no zone of its
# own. Both sides of a comparison are pinned to UTC, so a drill run anywhere must
# reach the same verdict on the same data.
PGTZ=Asia/Tokyo expect plain-sql-tz 0 - --dump "$FIX/good.sql" "${TARGET[@]}" --manifest "$MANIFEST"
PGTZ=Asia/Tokyo expect good-unverified-tz 3 - --dump "$FIX/good.dump" "${TARGET[@]}"
if jq -e '[.verification.checks[] | select(.id == "verify.checksums")][0].status == "pass"' "$TMP/good-unverified-tz.json" >/dev/null 2>&1; then
  echo "ok   a dump made at +02 compared equal to a restore hashed in another zone"
else
  echo "FAIL the checksums disagreed across session timezones"
  FAILED=1
fi

echo
echo "a dump missing table data"
# The dump is self consistent, so without a manifest it still restores cleanly.
expect missing-data-unverified 3 - --dump "$FIX/missing-data.dump" "${TARGET[@]}"
expect missing-data-caught 1 verify.rowcount_mismatch --dump "$FIX/missing-data.dump" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "a restore that pg_restore carries on past"
expect fk-broken 1 verify.constraints_invalid --dump "$FIX/fk-broken.dump" "${TARGET[@]}" --manifest "$MANIFEST"
expect fk-broken-ignored 1 verify.constraints_invalid --dump "$FIX/fk-broken.dump" "${TARGET[@]}" --manifest "$MANIFEST" --ignore-error "violates foreign key"
if jq -e '.restore.errors_ignored == 1 and .restore.status == "errors_ignored"' "$TMP/fk-broken-ignored.json" >/dev/null 2>&1; then
  echo "ok   ignore-list accepted the restore error, verification still failed the drill"
else
  echo "FAIL ignore-list did not accept the restore error"
  FAILED=1
fi

echo
echo "a truncated dump"
expect truncated 1 dump.truncated --dump "$FIX/truncated.dump" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "not a dump at all"
expect not-a-dump 2 dump.unsupported_format --dump "$FIX/not-a-dump.dump" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "a dump that cannot be found"
expect missing-file 2 dump.unreadable --dump "$TMP/does-not-exist.dump" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "same row counts, different data"
if [ -n "$MANIFEST_DSN" ] && [ -n "$SERVER_DSN" ]; then
  ADMIN="${MANIFEST_DSN%/*}/postgres"
  psql "$ADMIN" -q -c "DROP DATABASE IF EXISTS sk_digest" -c "CREATE DATABASE sk_digest TEMPLATE sk_src" >/dev/null 2>&1
  DIGEST_MANIFEST="$TMP/digest-manifest.json"
  DIGEST_DSN="${MANIFEST_DSN%/*}/sk_digest"
  "$BIN" capture --dsn "$DIGEST_DSN" --out "$DIGEST_MANIFEST" --digests --quiet >/dev/null 2>&1
  psql "$DIGEST_DSN" -q -c "UPDATE users SET email = 'changed@example.com' WHERE id = 7" >/dev/null 2>&1
  pg_dump "$DIGEST_DSN" -Fc -f "$TMP/digest-mismatch.dump" 2>/dev/null
  expect digest-mismatch 1 verify.checksum_mismatch --dump "$TMP/digest-mismatch.dump" "${TARGET[@]}" --manifest "$DIGEST_MANIFEST"
  if jq -e '[.verification.checks[] | select(.id == "verify.rowcounts")][0].status == "pass"' "$TMP/digest-mismatch.json" >/dev/null 2>&1; then
    echo "ok   row counts still matched, only the digests caught the change"
  else
    echo "FAIL row counts should have matched in the digest case"
    FAILED=1
  fi
  psql "$ADMIN" -q -c "DROP DATABASE IF EXISTS sk_digest" >/dev/null 2>&1
else
  echo "skipped, needs a source server"
fi

echo
echo "a plain dump cut off inside a COPY block"
expect truncated-sql 1 dump.truncated --dump "$FIX/truncated.sql" "${TARGET[@]}"
expect truncated-sql-caught 1 verify.rowcount_mismatch --dump "$FIX/truncated.sql" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "schema only: every table present, every table empty"
expect empty-unverified 3 - --dump "$FIX/empty.sql" "${TARGET[@]}"
expect empty-caught 1 verify.rowcount_mismatch --dump "$FIX/empty.sql" "${TARGET[@]}" --manifest "$MANIFEST"

echo
echo "an extension the target does not have"
EXTDIR="${SPAREKEYDB_EXTENSION_DIR:-$(pg_config --sharedir 2>/dev/null || echo /nonexistent)/extension}"
CTRL="$EXTDIR/citext.control"
if [ -f "$CTRL" ] && [ -w "$CTRL" ]; then
  mv "$CTRL" "$CTRL.hidden"
  expect missing-extension 1 verify.extension_missing --dump "$FIX/missing-extension.dump" "${TARGET[@]}"
  mv "$CTRL.hidden" "$CTRL"
else
  echo "skipped, needs a writable $EXTDIR"
fi

echo
echo "roles the target does not have"
# pg_restore carries on past a missing role, and --no-owner hides it entirely.
expect missing-role-owner 1 restore.errors --dump "$FIX/missing-role.dump" "${TARGET[@]}" --preserve-owner
expect_code missing-role-owner restore.missing_role
if jq -e --arg r app_owner '.run.failure_reasons | map(select(.code == "restore.missing_role")) | .[0].message | contains($r)' "$TMP/missing-role-owner.json" >/dev/null 2>&1; then
  echo "ok   the missing role is named in the report: app_owner"
else
  echo "FAIL restore.missing_role does not name app_owner"
  FAILED=1
fi
expect missing-role-hidden 3 - --dump "$FIX/missing-role.dump" "${TARGET[@]}"
expect_result missing-role-hidden pass_unverified unverified
if jq -e '.restore.errors_total == 0' "$TMP/missing-role-hidden.json" >/dev/null 2>&1; then
  echo "ok   without --preserve-owner the missing role is invisible to the restore"
else
  echo "FAIL --no-owner should have kept the missing role out of stderr"
  FAILED=1
fi
# Hidden from pg_restore, but the report must still say the dump expects a role
# the target does not have. Warn severity, so the verdict stays pass_unverified.
expect_code missing-role-hidden restore.roles_missing
if jq -e '.run.failure_reasons[] | select(.code == "restore.roles_missing") | .severity == "warn"' "$TMP/missing-role-hidden.json" >/dev/null 2>&1; then
  echo "ok   restore.roles_missing is a warning and does not change the verdict"
else
  echo "FAIL restore.roles_missing is not warn severity"
  FAILED=1
fi
# The same defect in a plain SQL dump, where the owners are read from OWNER TO.
if [ -f "$FIX/missing-role.sql" ]; then
  # Plain SQL carries its OWNER TO statements, so --no-owner cannot drop them:
  # the role error surfaces either way, and the owners are read from the SQL.
  expect missing-role-sql 1 restore.missing_role --dump "$FIX/missing-role.sql" "${TARGET[@]}"
  expect_code missing-role-sql restore.roles_missing
else
  echo "skipped, no missing-role.sql fixture"
fi

echo
echo "the docker target, through the stand-in docker CLI"
# The stand-in proves the code path (start, readiness, exec, cleanup) and the
# reason codes. It proves nothing about real Docker: only a real daemon does.
if [ -x "$HERE/fake-docker/docker" ] && [ -z "${SPAREKEYDB_SKIP_FAKE_DOCKER:-}" ]; then
  PATH="$HERE/fake-docker:$PATH" FAKE_DOCKER_STATE="$TMP/fake-docker" \
    expect docker-standin 3 - --dump "$FIX/good.dump" --target docker
  # A container that dies during startup is a startup failure, not an image
  # problem: the code must say target.start.
  PATH="$HERE/fake-docker:$PATH" FAKE_DOCKER_STATE="$TMP/fake-docker" FAKE_DOCKER_FAIL=exit \
    expect docker-start-fails 2 target.start --dump "$FIX/good.dump" --target docker
  if jq -e '[.run.failure_reasons[] | select(.code == "environment.image_pull_failed")] | length == 0' "$TMP/docker-start-fails.json" >/dev/null 2>&1; then
    echo "ok   a startup failure is not reported as an image pull failure"
  else
    echo "FAIL a startup failure was blamed on the image"
    FAILED=1
  fi
  # docker run itself fails after the container exists. The report must carry
  # docker's own words, and the container must still be removed: by label, since
  # no name was ever recorded.
  PATH="$HERE/fake-docker:$PATH" FAKE_DOCKER_STATE="$TMP/fake-docker-run" FAKE_DOCKER_FAIL=run \
    expect docker-run-fails 2 target.start --dump "$FIX/good.dump" --target docker
  if jq -e '.run.failure_reasons[0].detail | contains("already in use")' "$TMP/docker-run-fails.json" >/dev/null 2>&1; then
    echo "ok   the startup failure carries docker's stderr, not just an id"
  else
    echo "FAIL the startup failure detail does not quote docker"
    FAILED=1
  fi
  # The container must have no network at all: the drill talks to it through
  # docker exec and the read-only dump mount, never over TCP.
  argvfile="$TMP/fake-docker/run-argv.log"
  if [ -f "$argvfile" ]; then
    argv="$(cat "$argvfile")"
    case "$argv" in
      *"--network none"*) echo "ok   docker run passes --network none" ;;
      *) echo "FAIL docker run does not disable the network: $argv"; FAILED=1 ;;
    esac
    case "$argv" in
      *"/dump:ro"*) echo "ok   the dump is mounted read only" ;;
      *) echo "FAIL the dump mount is not read only"; FAILED=1 ;;
    esac
    case "$argv" in
      *" -p "*|*"--publish"*|*"--expose"*)
        echo "FAIL a host port is published for the container"; FAILED=1 ;;
      *) echo "ok   no host port is published" ;;
    esac
  else
    echo "skipped, the stand-in did not record its arguments"
  fi
  if grep -qx "abc123containerid" "$TMP/fake-docker-run/removed.log" 2>/dev/null; then
    echo "ok   a container from a failed docker run was removed by its label"
  else
    echo "FAIL the container from the failed docker run was left behind"
    FAILED=1
  fi
else
  echo "skipped, needs the stand-in docker CLI"
fi

echo
echo "a dump from a newer major"
if [ -f "$FIX/newer.sql" ] && [ -f "$FIX/newer.dump" ]; then
  expect newer-plain 1 version.dump_newer_than_server --dump "$FIX/newer.sql" "${TARGET[@]}"
  expect newer-custom 2 version.pg_restore_too_old --dump "$FIX/newer.dump" "${TARGET[@]}"
else
  echo "skipped, needs a PostgreSQL 17 install (SPAREKEYDB_PG17_BIN)"
fi

echo
echo "a manifest that cannot be used"
printf 'not json at all\n' > "$TMP/bad-manifest.json"
expect bad-manifest 2 manifest.invalid --dump "$FIX/good.dump" "${TARGET[@]}" --manifest "$TMP/bad-manifest.json"
jq '.schema_version = "0.9"' "$MANIFEST" > "$TMP/old-manifest.json"
expect wrong-manifest-schema 2 manifest.invalid --dump "$FIX/good.dump" "${TARGET[@]}" --manifest "$TMP/old-manifest.json"
printf '{}\n' > "$TMP/empty-manifest.json"
expect empty-manifest 2 manifest.invalid --dump "$FIX/good.dump" "${TARGET[@]}" --manifest "$TMP/empty-manifest.json"

echo
echo "the postgres client tools are missing"
NOBIN="$TMP/nobin"
mkdir -p "$NOBIN"
for b in bash sh ls cat; do
  src="$(command -v "$b" 2>/dev/null)" && ln -sf "$src" "$NOBIN/$b"
done
# The harness itself needs jq and sed, so the restricted PATH applies to the
# binary only, not to this function.
PATH="$NOBIN" "$BIN" run --dump "$FIX/good.dump" --target local \
  --dsn "${SPAREKEYDB_DSN:-postgres://127.0.0.1:5432/postgres}" \
  --json "$TMP/no-client-tools.json" --html "$TMP/no-client-tools.html" >/dev/null 2>&1
nocode=$?
if [ "$nocode" = 2 ] && jq -e '.run.failure_reasons | map(.code) | index("environment.tool_missing") != null' "$TMP/no-client-tools.json" >/dev/null 2>&1; then
  echo "ok   no-client-tools"
else
  echo "FAIL no-client-tools: exit $nocode, reasons $(jq -c '.run.failure_reasons|map(.code)' "$TMP/no-client-tools.json" 2>/dev/null)"
  FAILED=1
fi

echo
echo "reports"
for f in good-verified good-unverified missing-data-caught fk-broken truncated; do
  if [ -s "$TMP/$f.json" ] && [ -s "$TMP/$f.html" ]; then
    echo "ok   $f wrote json and html"
  else
    echo "FAIL $f did not write both reports"
    FAILED=1
  fi
done

echo
echo "an interrupted drill"
# Cleanup must survive a signal: a cancelled run can leave its own sessions open,
# and DROP DATABASE refuses while any of them is connected.
"$BIN" run --dump "$FIX/good.dump" "${TARGET[@]}" --manifest "$MANIFEST" \
  --json "$TMP/sig.json" --html "$TMP/sig.html" >/dev/null 2>&1 &
sigpid=$!
sleep 0.4
kill -TERM "$sigpid" 2>/dev/null || true
wait "$sigpid" 2>/dev/null || true
sleep 0.6
if [ -n "$SERVER_DSN" ]; then
  left="$(psql "$SERVER_DSN" -tA -c "SELECT count(*) FROM pg_database WHERE datname LIKE 'sparekeydb_%'" 2>/dev/null)"
  if [ "${left:-0}" = "0" ]; then
    echo "ok   a drill killed mid-run left no scratch database"
  else
    echo "FAIL $left scratch databases left by the interrupted drill"
    FAILED=1
  fi
fi

echo
echo "cleanup"
if [ -n "$SERVER_DSN" ]; then
  left="$(psql "$SERVER_DSN" -tA -c "SELECT count(*) FROM pg_database WHERE datname LIKE 'sparekeydb_%'" 2>/dev/null)"
  if [ "${left:-0}" = "0" ]; then
    echo "ok   no scratch databases left behind"
  else
    echo "FAIL $left scratch databases left behind"
    FAILED=1
  fi
fi

echo
echo "reports are in $TMP"
if [ "$FAILED" = 0 ]; then
  echo "all checks passed"
else
  echo "some checks failed"
fi
exit "$FAILED"
