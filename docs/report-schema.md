# SpareKeyDB report schema, v1.2

A run produces one JSON report and one HTML page rendered from it. Both describe
a single restore drill: one dump file, one manifest, one throwaway PostgreSQL,
one attempt.

v1.2 splits the completeness verdict's one word into its two stories. A run
whose comparisons ran and contradicted the manifest now carries
`run.completeness: failed`, so a JSON reader can tell it from a run where no
comparison ran, and `run.completeness_outcome` spells out which story it is.
The same value drives the console sentence and the page's subline, so the three
cannot disagree about one run. `run.manifest_path` records the manifest the run
was given even when the file never loaded, which is how "you supplied none" and
"yours was never read" stopped reading the same.

v1.1 added completeness as a verdict. A restore can be faithful to a dump and
the dump can still be missing data, so "the restore worked" and "the backup is
complete" are now two separate answers. Only a manifest, captured on the source
before `pg_dump` ran, can answer the second one.

Design rules behind the shape:

- The verdict is the first thing a reader needs, so `run.result` and
  `run.failure_reasons` sit at the top level.
- Every claim carries the evidence that produced it (`expected` vs `actual`),
  so a reader can check the tool rather than trust it.
- A drill that could not be run (`error`) is separated from a backup that is
  bad (`fail`), and both are separated from a drill that ran clean but could not
  prove completeness (`pass_unverified`).
- Restore time and verification time are separate numbers everywhere.
- Nothing in the report contains credentials. Connection strings are redacted.

## The manifest

`sparekeydb capture` writes this file against the source database, before
`pg_dump` runs. `sparekeydb run --manifest` compares against it.

The manifest carries its own `schema_version`, independent of the report's: it
is the shape `capture` writes and `run` reads, and it moves only when that shape
changes. Bumping the report schema does not make older manifests unreadable, so
a manifest written by 0.1.6 still compares here. <!-- release-check: allow-old-version -->

```json
{
  "schema_version": "1.1",
  "tool": "sparekeydb 0.1.7",
  "captured_at": "2026-12-20T20:15:02Z",
  "source": {
    "dsn_redacted": "postgres://backup:****@db.internal:5432/shop",
    "database": "shop",
    "server_version": "16.4",
    "server_version_num": 160004,
    "encoding": "UTF8"
  },
  "tables": ["public.orders", "public.users"],
  "rows_by_table": { "public.orders": 10432, "public.users": 1180 },
  "rows_total": 11612,
  "schemas": ["public"],
  "extensions": ["pgcrypto", "plpgsql"],
  "sequences": { "public.orders_id_seq": 10432 },
  "digests": { "public.orders": "ab12...", "public.users": "cd34..." },
  "digest_algorithm": "sha256-copy-sorted",
  "digest_skipped": { "public.events": "21474836480 bytes is over the digest cap" }
}
```

| field | meaning |
| --- | --- |
| `captured_at` | When the manifest was taken, UTC. Compared with the dump's own date so a manifest taken after the dump, or long before it, is called out. The dump's date is a wall clock with no zone, so the comparison covers every zone the dump could have been made in. |
| `source` | Where the counts came from: redacted DSN, database name, server version, encoding. |
| `tables` | Every ordinary and partitioned table in the source. This is the list a complete dump must contain. |
| `rows_by_table`, `rows_total` | Exact `count(*)` per table at capture time. |
| `schemas`, `extensions`, `sequences` | What the source had installed; `sequences` holds each sequence's `last_value`. |
| `digests` | Optional. sha256 over the table's rows as sorted PostgreSQL COPY text, computed the same way on the restored side. Catches a dump that has the right number of rows and the wrong contents. |
| `digest_algorithm` | `sha256-copy-sorted`. |
| `digest_skipped` | Tables that were too large to hash, with the reason. |
| `digest_requested` | Optional. The tables `--digest-tables` named, recorded whether or not the source had them, so a reader can see what was asked for. `--digest-tables` implies `--digests`, and a name the source does not have is reported in the log instead of being dropped in silence. |
| `rows_by_table` | Required to prove completeness, per table. A manifest that names a table and carries no count for it can prove the restore but not that the dump held everything the source had; the drill names each such table, reports `pass_unverified`, and records `completeness: unverified`. |

`capture --digests` hashes every table under the size cap; `--digest-tables`
names specific ones; `--digest-max-bytes` moves the cap (default 512 MiB).

A plain SQL dump is read as text to learn what it holds. If that text ends
inside a string literal, a quoted identifier or a dollar-quoted body, the run
says the dump could not be read reliably and the checks that use the dump's
own counts and names report that they did not run. That check is lexical: it
catches an open quote or body, not a file truncated between two complete
statements, which leaves nothing open and is caught only by the restore.

## Top-level JSON

```json
{
  "schema_version": "1.2",
  "manifest_path": "/srv/backup/shop-manifest.json",
  "run": {
    "id": "rp-20261220T221530Z-7f3a1c",
    "started_at": "2026-12-20T22:15:30Z",
    "finished_at": "2026-12-20T22:15:52Z",
    "duration_ms": 22140,
    "result": "fail",
    "exit_code": 1,
    "completeness": "verified",
    "completeness_outcome": "matched",
    "failure_reasons": [
      {
        "code": "restore.errors",
        "severity": "fail",
        "message": "the restore reported 3 errors that are not on the ignore list",
        "detail": "EXTENSION postgis: extension \"postgis\" is not available",
        "check": "restore.stderr",
        "object": "EXTENSION postgis"
      },
      {
        "code": "verify.extension_missing",
        "severity": "fail",
        "message": "1 extension in the dump is not installed after restore",
        "detail": "postgis",
        "check": "verify.extensions",
        "object": "postgis"
      }
    ]
  },
  "environment": {
    "tool_version": "0.1.7",
    "go_version": "go1.26.6",
    "os": "linux",
    "arch": "amd64",
    "cpus": 8,
    "memory_bytes": 16777216000,
    "docker_version": "27.3.1",
    "pg_client_version": "16.4",
    "pg_restore_path": "/usr/bin/pg_restore"
  },
  "manifest": {
    "path": "/backups/shop-counts.json",
    "captured_at": "2026-12-20T20:15:02Z",
    "source_version": "16.4",
    "database": "shop",
    "tables": 24,
    "rows_total": 41290,
    "has_digests": true
  },
  "dump": {
    "path": "/backups/shop-2026-12-20.dump",
    "size_bytes": 48213004,
    "sha256": "9f2c...",
    "format": "custom",
    "compression": "gzip",
    "archive_version": "1.14.0",
    "dumped_from_version": "16.4",
    "dumped_by_version": "16.4",
    "dumped_from_version_num": 160004,
    "dump_date": "2026-12-20 20:20:11 (dump host local time)",
    "encoding": "UTF8",
    "toc": {
      "entries_total": 214,
      "tables": 24,
      "sequences": 9,
      "extensions": ["pgcrypto", "postgis"],
      "schemas": ["public", "reporting"],
      "large_objects": 0,
      "functions": 6,
      "indexes": 41
    },
    "expected_source": "manifest",
    "expected": {
      "tables": 24,
      "rows_by_table": { "public.orders": 10432, "public.users": 1180 },
      "rows_total": 41290
    }
  },
  "target": {
    "engine": "docker",
    "image": "postgres:16.4",
    "image_id": "sha256:...",
    "container_name": "sparekeydb-rp-20261220T221530Z-7f3a1c",
    "container_id": "4a9f...",
    "host": "127.0.0.1",
    "port": 55432,
    "database": "sparekeydb",
    "server_version": "16.4",
    "server_version_num": 160004,
    "startup_ms": 2140,
    "kept": false
  },
  "restore": {
    "started_at": "2026-12-20T22:15:32Z",
    "duration_ms": 15300,
    "command": ["pg_restore", "-d", "postgresql://sparekeydb:****@127.0.0.1:55432/sparekeydb", "--no-owner", "--no-acl", "/backups/shop-2026-12-20.dump"],
    "exit_code": 1,
    "status": "failed",
    "jobs": 1,
    "stderr_bytes": 4812,
    "errors_total": 3,
    "errors_ignored": 0,
    "warnings_total": 7,
    "errors": [
      {
        "line_no": 12,
        "code": "pg_restore.error",
        "object": "EXTENSION postgis",
        "message": "extension \"postgis\" is not available",
        "raw": "pg_restore: error: could not execute query: ERROR:  extension \"postgis\" is not available",
        "ignored": false,
        "ignored_by": ""
      }
    ]
  },
  "verification": {
    "started_at": "2026-12-20T22:15:47Z",
    "duration_ms": 5040,
    "summary": { "pass": 6, "warn": 1, "fail": 2, "skip": 0, "total": 9 },
    "checks": [
      {
        "id": "verify.rowcounts",
        "title": "Row counts match the source",
        "status": "fail",
        "expected": 41290,
        "actual": 36884,
        "unit": "rows",
        "detail": "1 of 24 tables has a different row count than the source",
        "items": [
          { "table": "public.orders", "expected": 10432, "actual": 6026, "delta": -4406, "status": "fail" }
        ],
        "duration_ms": 1200
      },
      {
        "id": "verify.completeness",
        "title": "The dump held everything the source database had",
        "status": "pass",
        "expected": "manifest captured 2026-12-20T20:15:02Z",
        "actual": "24 tables, 41290 rows, 9 sequences",
        "detail": "the restored database matches a manifest taken on shop at 2026-12-20T20:15:02Z, with data digests on 24 tables",
        "items": [],
        "duration_ms": 0
      }
    ]
  },
  "timing": {
    "restore_ms": 15300,
    "verify_ms": 5040,
    "total_ms": 22140,
    "note": "restore_ms covers pg_restore only; verify_ms covers every check after it"
  },
  "artifacts": {
    "json": "/reports/shop-2026-12-20.json",
    "html": "/reports/shop-2026-12-20.html"
  },
  "notes": [
    "completeness was checked against a manifest captured at 2026-12-20T20:15:02Z",
    "restore timed separately from verification",
    "pg_restore exit status and stderr were both inspected"
  ]
}
```

## Field reference

### `run`

| field | type | meaning |
| --- | --- | --- |
| `id` | string | Unique drill id, `rp-<UTC timestamp>-<6 hex>`. Also the container name suffix. |
| `started_at` / `finished_at` | string | RFC 3339, UTC, second precision. |
| `duration_ms` | int | Wall clock for the whole drill: startup, restore, verification, cleanup. Always equals `timing.total_ms`. |
| `result` | enum | `pass`, `pass_unverified`, `fail`, `error`. See verdicts below. |
| `exit_code` | int | `0` pass, `1` fail, `2` error, `3` restored but completeness unverified. |
| `toc` | object or null | The archive listing's own counts. `null` when the listing was never read: a listing that failed is not a dump with zero tables, and a zero there would be a measurement the run never took. A plain SQL dump has no listing, so its counts come from its own statements and the object is present. Older reports always carry an object; a reader that assumes that must handle `null`. |
| `completeness` | enum | `verified` when a manifest was compared against and matched, `failed` when a comparison ran and contradicted the manifest, `unverified` otherwise. |
| `completeness_outcome` | enum | The same verdict read as a story: `matched`, `mismatch`, `not_run`, `no_manifest`. The console sentence and the page's subline are built from this, and the JSON carries it so the three agree by construction. `unverified` alone could not say which story it meant. |
| `failure_reasons[]` | object[] | Ordered as the list below is: the order the drill detects them in, which is not the same as severity (`verify.check_skipped` is a warn and sorts before `restore.errors`). Reasons with the same code keep the order they were added. Empty on a pass. |

`failure_reasons[]`: `code` (stable, see the list below), `severity` (`fail`,
`error` or `warn`), `message` (one sentence, plain language), `detail` (the
evidence), `check` (which stage produced it), `object` (the database object,
when there is one).

A `warn` entry does not change `result` or `exit_code`. Filter on `severity`
when you want only the reasons that stopped the drill: a warning is something
the report should say out loud, not a verdict.

### Verdicts

- `pass`: the restore ran, no unignored errors, every check passed or warned,
  **and a manifest proved the dump held everything the source had**.
- `pass_unverified`: everything above except the manifest. The restore is
  faithful to the dump; nothing proves the dump is complete. This is the honest
  answer for a drill run without `capture`, and it is never reported as `pass`.
  It is also the answer when a check the verdict rests on could not run
  (`verify.check_skipped`): a drill that did not take the measurement has not
  earned the green light. Checks that skip by configuration (no extensions in
  the source, no sequences, checksums turned off) do not change the verdict.
- `fail`: the drill ran to the end but the backup, the dump or the restore is
  not sound.
- `error`: the drill could not run at all: Docker missing, image pull failed,
  dump unreadable, manifest unreadable, timeout. Checks that never ran are
  present with `status: skip`, not absent.

A `warn` check never changes the verdict on its own.

### `manifest`

Present only when `--manifest` was supplied and read. `manifest_path` at the top
level records the file the run was asked to compare against, whether or not it
loaded: a run that stops before reading it still says which file the reader
meant to check.

`path`, `captured_at`, `path`, `captured_at`,
`source_version`, `database`, `tables`, `rows_total`, `has_digests`, and
`digest_skipped`, an integer omitted when zero, counting the tables the manifest
could not hash. The full manifest stays in its own file; the report only records
which one it used.

### `environment`

Tool and host facts a support conversation would otherwise need. No hostname, no
username, no paths outside the dump and the artifacts.

### `dump`

| field | meaning |
| --- | --- |
| `path`, `size_bytes`, `sha256` | The file, hashed before the restore. The hash ties the report to one file. When the file could not be read at all, `path` still names it and `size_bytes` is its size on disk when the file can be stat'ed; `sha256` stays empty because nothing was hashed. |
| `format` | `custom`, `directory`, `tar`, `plain`. Detected from the bytes. |
| `compression` | `none`, `gzip`, `lz4`, `zstd`, `unknown`. |
| `dumped_from_version` / `dumped_by_version` | Server and pg_dump versions from the archive header. |
| `archive_version` | The pg_dump archive format version: the three bytes after the `PGDMP` magic, written as `major.minor.revision` (for example `1.14.0`). It describes the container the dump is stored in, not the server that made it, and it is the format version a `pg_restore` has to be new enough to read. Empty for a plain SQL dump, which has no archive header to carry it. |
| `dump_date` | When the dump was taken, as the archive records it: the dump host's local wall clock, marked as such. The archive stores no time zone, and `pg_restore` prints that value with the zone of whichever machine reads it, so the report does not claim one. |
| `toc` | Counts from the dump's table of contents: entries, tables, sequences, extensions, schemas, large objects, functions, indexes. The dump's own statement of what it holds. `null` when the listing was never read; see the note in the top-level table. |
| `expected_source` | `manifest` or `dump`: what `expected` was derived from. |
| `expected` | What should land: table count, rows per table, rows total. |

### `target`

`engine` (`docker`/`local`), `image` and `image_id` (the digest proves which
image ran), `container_name`/`container_id`, `host`, `port`, `database`,
`server_version`, `server_version_num`, `startup_ms` (docker run to first
accepted connection), `kept` (true when `--keep-container` left it running).

### `restore`

| field | meaning |
| --- | --- |
| `started_at`, `duration_ms` | The restore's own clock. Nothing else is inside this number. `started_at` is an empty string and `duration_ms` is 0 when the restore never started (`status` `not_run`), because no clock ever ran. |
| `command` | The exact argv, password redacted to `****`. |
| `exit_code` | `pg_restore`'s exit status, or `-1` if it did not exit normally. A plain SQL dump is replayed with `ON_ERROR_STOP=0`, so `psql` exits 0 however many errors it printed; when errors were parsed and the command still exited 0, `exit_code` is recorded as 1 and a note says why, so the code never disagrees with `status`. |
| `status` | `clean`, `errors_ignored`, `failed`, `timeout`, `not_run`. |
| `jobs`, `stderr_bytes` | `--jobs` value, and the size of the captured stderr. |
| `errors_total` / `errors_ignored` / `warnings_total` | Counts. `errors_total` includes ignored ones. |
| `errors[]` | Every error line parsed from stderr: `line_no`, `code`, `object`, `message`, `raw`, `ignored`, `ignored_by`. |

### `verification`

`summary` counts checks by status. `checks[]` is a fixed ordered list; a check
that could not run is present with `status: skip` and the reason.

| `id` | title | what it proves |
| --- | --- | --- |
| `verify.connect` | The restored database accepts queries | The server is alive and the scratch database exists. |
| `verify.version` | Dump version is compatible with the restore server | Dump and server versions, and whether a mismatch explains other failures. |
| `verify.tables` | Every table the source had exists after restore | The manifest's or the dump's table list vs `pg_class`. |
| `verify.rowcounts` | Row counts match the source | Per-table counts vs the manifest, or vs the dump when there is none. |
| `verify.sequences` | Sequence positions match the source | `last_value` vs the manifest or the dump's setval entries, and vs the owning table's max id. |
| `verify.extensions` | Every extension the source had is installed | Manifest or dump extensions vs `pg_extension`. |
| `verify.checksums` | Table data matches the source | sha256 over sorted COPY text. Against the manifest's digests when it has them, otherwise against the dump. |
| `verify.constraints` | Constraints and indexes are valid after restore | No invalid indexes or unvalidated constraints, and every index and constraint the dump names exists. |
| `verify.completeness` | The dump held everything the source database had | The summary of the comparison checks: it takes the worst status among `verify.tables`, `rowcounts`, `sequences`, `extensions`, `checksums` and `constraints`, and names the ones that were not clean. `skip` without a manifest. |

Each check carries `status` (`pass`, `warn`, `fail`, `skip`), `expected`,
`actual`, `unit` when numeric, `detail` (one sentence), `items[]` (the per-object
rows behind a failure), and `duration_ms`. A check that skipped because it could
not run also carries `failed_to_run: true`; a skip by configuration (no
sequences in the source, checksums turned off) does not, and only the first kind
moves the verdict.

`items[]` shapes:

- rowcounts: `{table, expected, actual, delta, status}`
- sequences: `{sequence, table, expected_last_value, actual_last_value, table_max, status}`
- extensions: `{extension, status}`
- tables/constraints: `{table, status}`
- checksums: `{table, algorithm, expected, actual, rows, status}`

### `timing`, `artifacts`, `notes`

`preflight_ms`, `startup_ms`, `restore_ms`, `verify_ms` and `cleanup_ms` are
the phases the drill spends time in; `total_ms` is the whole drill and equals
`run.duration_ms`. The phases add up to it, and `overhead_ms` carries whatever is
left (starting the process, assembling the report), so no second belongs to no
row. Target startup is reported once, as `target.startup_ms`, and `timing.startup_ms`
repeats it so the rows sum. `artifacts` says where the JSON and HTML were written. `notes` records
how this particular drill was run: sampling limits, ignored error rules, the
completeness reference, cross-version caveats.

## Failure reason codes

Stable list. New codes are added, existing ones are not renamed.

| code | severity | meaning |
| --- | --- | --- |
| `environment.docker_unavailable` | error | `docker` missing or the daemon is not reachable. |
| `environment.image_pull_failed` | error | The image could not be pulled: pull access denied, manifest unknown, no such image. |
| `target.start` | error | The container started but its server never became ready, or exited on the way up. |
| `environment.target_timeout` | error | The target never accepted a connection. |
| `environment.tool_missing` | error | `pg_restore` or `psql` is not installed, or not on PATH. |
| `dump.database_mismatch` | fail | The dump records a different database than the manifest describes, or than `--expect-database` named. The detail names both: `manifest: shop, dump: h1_src`. A manifest captured on another database cannot prove anything about this dump, so the drill stops before restoring. Plain SQL dumps record no database name; for those the drill adds a note that the pairing could not be checked instead of failing. |
| `manifest.invalid` | error | The manifest cannot be used: unreadable, not JSON, an unknown manifest schema, or it lists no tables and does not record when and from which database it was captured. A manifest from a source that really held no tables is accepted, and `capture` warns when it writes one. |
| `verify.check_skipped` | warn | A check the verdict rests on could not run. The detail lists each one with the reason it gave. Covers `verify.connect`, `verify.tables`, `verify.rowcounts`, `verify.constraints`, and any check that skipped with `failed_to_run`. The drill steps down from `pass` to `pass_unverified`, and this reason is what tells a reader why the run exited 3. |
| `verify.rowcounts_uncounted` | warn | The manifest names one or more tables and carries no row count for them. Each one is named, with what it was compared with instead: the dump's own count when the dump has one, or nothing. `verify.rowcounts` becomes a skip that could not run, `verify.completeness` becomes a skip, `run.completeness` is `unverified`, and the drill steps down to `pass_unverified`. A manifest without a per-table count can prove the restore but not the completeness of the dump. |
| `verify.digest_skipped` | warn | The manifest could not hash some tables: they are over the digest cap, or the digest query failed on them. The detail names each table with the reason capture recorded. Their contents were not compared, so equal row counts do not prove equal contents and the drill steps down to `pass_unverified`. |
| `verify.checksum_unverified` | warn | Table data did not match byte for byte and the dump and server are different major versions, where a difference can be formatting rather than lost data. Allowed, but the contents are not proven, so the drill steps down to `pass_unverified`. |
| `dump.unreadable` | error | The file is missing, empty, or not a dump pg_restore can read. |
| `dump.unsupported_format` | error | Recognised as none of custom, tar, directory, plain SQL. |
| `dump.truncated` | fail | The dump ends mid-section; the restore is still attempted so the report shows how much survived. |
| `dump.corrupt` | fail | The archive could not be read to the end for some other reason. |
| `version.dump_newer_than_server` | fail | The dump comes from a newer PostgreSQL major than the target. |
| `version.pg_restore_too_old` | fail | The local `pg_restore` cannot read this dump's archive version. |
| `version.major_mismatch` | warn | Older dump into a newer server. Allowed, flagged. |
| `manifest.missing` | fail | `--require-manifest` was set and no manifest was supplied. |
| `manifest.after_dump` | warn | The manifest was captured after the dump, so its counts may include rows the dump cannot have. Fires only when the ordering holds for every time zone the dump host could have been in. |
| `manifest.stale` | warn | The manifest was captured more than an hour before the dump, counting the widest range of time zones the dump host could have been in. |
| `restore.interrupted` | error | The run was interrupted (Ctrl-C) before the restore finished. Not an internal fault: the tool did what it was told, and the report says so instead of blaming itself. |
| `restore.timeout` | error | The run reached its deadline before the restore finished. One event gets one code: a cancellation is `restore.interrupted`, a deadline is this one. |
| `verify.interrupted` | error | The run was interrupted before the checks finished. The checks that had not run report a skip that could not run, so an interrupt never reads as a broken backup. |
| `target.create_database` | error | The scratch database could not be created on the local target. Named on its own rather than reported as a target timeout, because the server answered and said no. |
| `restore.exit_nonzero` | fail | `pg_restore` exited non-zero with no parsed error line. |
| `restore.errors` | fail | `pg_restore` reported errors not covered by the ignore list. |
| `restore.missing_role` | fail | `pg_restore` said the target does not have a role the dump's objects belong to. Emitted alongside `restore.errors`, naming the role. |
| `restore.roles_missing` | warn | The dump's objects belong to roles the target does not have. Emitted even under `--no-owner --no-acl`, where `pg_restore` stays silent, so the report says what was not restored. The count comes from the roles named as object owners in the dump; a role named only in a grant is not counted, and the message says so. |
| `verify.connect_failed` | fail | The restored database refused queries. |
| `verify.table_missing` | fail | A table the source had is absent after restore. |
| `verify.table_count_mismatch` | fail | Table count differs. |
| `verify.table_extra` | warn | The restored database holds tables the manifest does not name, which is what a manifest captured on another database looks like. The tables are named and the message ends with the remedy: capture the manifest against the same database this dump came from. The check warns, so the drill steps down to `pass_unverified`. |
| `verify.rowcount_mismatch` | fail | A table has a different row count than the manifest or the dump. |
| `verify.sequence_mismatch` | fail | A sequence's position is behind the data. |
| `verify.extension_missing` | fail | An extension is not installed after restore. |
| `verify.checksum_mismatch` | fail | Sampled table data differs from the manifest or the dump. |
| `verify.constraints_invalid` | fail | An index or constraint is invalid, or one the dump contains did not land. |
| `internal.error` | error | Anything unexpected. Always carries the Go error text. |

## The HTML page

One self-contained file. No external CSS, fonts, scripts or images, so it opens
offline and leaks nothing. The JSON is embedded in a
`<script type="application/json" id="sparekeydb-report">` block, so the page
and the machine report are the same document.

Layout, top to bottom:

1. **Verdict banner.** Green `PASS`, blue `PASS, UNVERIFIED`, red `FAIL`, amber
   `COULD NOT RUN`, with the one-line headline: dump file name, restore time,
   and whether completeness was verified. On `PASS, UNVERIFIED` the banner adds
   one line saying how to prove completeness. A reader who stops here has the
   answer and knows what is missing.
2. **Failure reasons.** Only when there are any: severity chip, code in
   monospace, message, detail.
3. **Timing strip.** Restore, verification, total. Restore is the primary
   number.
4. **Dump panel.** Path, size, sha256, format, versions, dump date, TOC counts,
   what it was compared against (the manifest, or "the dump's own contents"),
   and what should land.
5. **Checks table.** One row per check in the fixed order: status chip, title,
   expected, actual, duration. Failing rows expand to their `items[]`.
6. **Restore stderr.** Errors with line numbers; ignored errors dimmed and
   tagged with the rule that matched; warning count. Collapsed when clean.
7. **Footer.** Tool version, run id, start time, the exact command line, and
   "Generated locally by SpareKeyDB. No data left this machine."

Style: light background, system font stack, monospace for identifiers, numbers
and hashes, colour only for status chips and the banner, print friendly (status
is always text, never colour alone).

