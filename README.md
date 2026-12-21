# SpareKeyDB

Proves two things about a PostgreSQL backup: that it restores, and that it held
everything the source database had.

Two commands do the work:

- `capture` runs against the source database **before** `pg_dump` and records
  what a complete dump must contain.
- `run` restores the dump into a throwaway PostgreSQL, checks it against that
  manifest, times the restore, and writes a JSON report plus a one page HTML
  report.

Everything runs locally. No account, no upload, no telemetry, no network call
except pulling the Postgres image when Docker needs it.

## Why it takes two commands

`pg_restore` carries on after an error, and its exit code alone cannot tell a
half-loaded restore from a clean one: it reports errors and keeps going. A tool
that only looks at the exit status will call a broken backup a clean drill.

Worse, a dump can be missing data and still look perfect: taken with
`--exclude-table-data`, or cut short by a backup script that swallowed its own
failure. It restores cleanly, exits 0, and matches its own contents exactly,
because the dump is all it is compared against. Only counts taken on the source
before the dump ran can show the gap.

So SpareKeyDB never claims a backup is complete from dump data alone. Without
a manifest a clean run is reported as `PASS, UNVERIFIED`: the restore is proven,
completeness is not.

## Download

Prebuilt binaries for Linux, macOS and Windows (amd64 and arm64) are attached
to each [release](https://github.com/M-creed/sparekeydb/releases/latest), along
with a `SHA256SUMS` file.

Check the download against `SHA256SUMS` from the same release before running it:

    sha256sum -c SHA256SUMS

Every binary also carries a build-provenance attestation, which records the
commit and the workflow it was built from:

    gh attestation verify sparekeydb_v0.1.7_linux_amd64 --repo M-creed/sparekeydb

The binaries are not code-signed. Windows may warn about them. macOS blocks the
darwin binaries the first time they run: right-click the file, choose **Open**
and confirm, or clear the quarantine flag yourself:

    xattr -d com.apple.quarantine ./sparekeydb_v0.1.7_darwin_arm64

## Build

    go build -o sparekeydb .

Go 1.26 or newer, no third party modules. `pg_restore`, `psql` and `pg_dump`
must be on PATH for the local target; the docker target uses the client inside
the image.

## Use

    # 1. before the backup, on the source database
    ./sparekeydb capture --dsn postgres://user:pass@db/shop --out shop-counts.json

    # 2. pg_dump as usual
    pg_dump -Fc postgres://user:pass@db/shop -f shop.dump

    # 3. any time later, prove it
    ./sparekeydb run --dump shop.dump --manifest shop-counts.json

Capture and dump should happen back to back. Rows written between the two show
up as mismatches that are not the backup's fault, so a manifest captured well
before the dump is flagged as `manifest.stale`. The archive records the dump
host's local time and no time zone, so the comparison covers every zone the
dump could have been made in and only fires when the gap holds for all of
them.

`capture --digests` also hashes each table's data, which catches a dump with the
right number of rows and the wrong contents:

    ./sparekeydb capture --dsn ... --out shop-counts.json --digests

### Where to restore

    # throwaway postgres:16 container (default)
    ./sparekeydb run --dump shop.dump --manifest shop-counts.json

    # a scratch database on an existing server
    ./sparekeydb run --dump shop.dump --manifest shop-counts.json \
        --target local --dsn postgres://user:pass@127.0.0.1:5432/postgres

### Exit status

| code | meaning |
| --- | --- |
| `0` | pass: the restore worked and a manifest proved the dump was complete |
| `1` | fail: the backup, the dump or the restore is not sound |
| `2` | error: the drill could not be run (no Docker, unreadable file, bad manifest) |
| `3` | restored, but not proven: no manifest was supplied, or a check the verdict rests on could not run |

`--require-manifest` turns that last case into a failure, for a pipeline that
will not accept an unproven backup.

Both report paths default to `./sparekeydb-<run id>.json` and `.html`.

### Options

`capture`:

| flag | meaning |
| --- | --- |
| `--dsn DSN` | source database |
| `--out FILE` | where to write the manifest, default `sparekeydb-manifest.json` |
| `--digests` | also hash each table's data |
| `--digest-tables LIST` | hash only these tables |
| `--digest-max-bytes N` | skip hashing tables bigger than this (default 512 MiB) |

`run`:

| flag | meaning |
| --- | --- |
| `--dump PATH` | custom, tar, directory, or plain SQL dump |
| `--manifest PATH` | manifest from `capture`; without it completeness is unverified |
| `--require-manifest` | treat a missing manifest as a failure |
| `--target docker\|local` | where to restore, default `docker` |
| `--image TAG` | Postgres image, default `postgres:16` |
| `--dsn DSN` | server for the local target |
| `--ignore-error REGEX` | repeatable, matched against each stderr line |
| `--checksum-tables LIST` | tables to checksum, default the manifest's digests or 3 sampled tables |
| `--no-checksum` | skip data checksums |
| `--jobs N` | `pg_restore --jobs`, 1 to 8 |
| `--timeout DURATION` | whole drill, default 15m; written as 15m, 90s or 1h30m |
| `--keep-container` | leave the container running for inspection (docker target only; the local target has no container to keep) |
| `--preserve-owner` | restore ownership and ACLs instead of `--no-owner --no-acl` |
| `--expect-database NAME` | fail unless the dump records this database name |
| `--json PATH` | where to write the JSON report, default `./sparekeydb-<run>.json` |
| `--html PATH` | where to write the HTML page, default next to the JSON with the same name |
| `--quiet` | print only the verdict and the reason codes, no progress and no details |

`--ignore-error REGEX` matches each stderr line from `pg_restore`, and only
that: a matched line is removed from `restore.errors` and the run continues.
It does not cover errors the drill finds itself (a missing table, a row count
that disagrees, an invalid index), and it cannot turn a failed restore into a
pass; a `pg_restore` exit code other than 0 still fails the run.

## What a run does

1. Reads the dump without any external tool: format from the bytes, archive
   version from the `PGDMP` header, sha256, size. A file that is not a dump is
   rejected before anything is started.
2. Loads the manifest, if one was given. That is what makes the verdict a pass
   rather than a pass unverified.
3. Starts the target: `docker run --network none` with the dump's directory
   mounted read only and no published port. The container has no network at
   all: the drill talks to it only through `docker exec` and the mount, never
   over TCP, so the restored data cannot leave the machine and the image cannot
   reach out. It then waits for the entrypoint to announce that init finished.
4. Reads the dump's own contents through `pg_restore -f -`: table list, rows per
   table from the COPY blocks, sequence positions, extensions, schemas.
5. Runs the restore, timed on its own.
6. Parses stderr into structured errors, applying the ignore list.
7. Runs the checks, timed separately from the restore.
8. Removes the container (also when the run fails or is interrupted, unless
   `--keep-container`), then writes both reports.

The container is always cleaned up: cleanup is registered before the container
starts, and it removes containers by the run's label rather than by a name held
in memory, so a container that a failed `docker run` created before it could be
recorded is removed too. When `docker run` itself fails, the report quotes
docker's own error rather than the container id.

## The checks

| check | proves |
| --- | --- |
| `verify.connect` | the restored database answers queries |
| `verify.version` | dump and server versions are compatible, with the mismatch as its own reason code |
| `verify.tables` | every table the source had exists after restore |
| `verify.rowcounts` | per-table row counts match the manifest, or the dump when there is none |
| `verify.sequences` | sequence positions match, and are not behind the data they serve |
| `verify.extensions` | every extension the source had is installed |
| `verify.checksums` | sampled tables hold the same data: sha256 over sorted COPY rows, against the manifest's digests when it has them |
| `verify.constraints` | no invalid indexes or constraints, and every index and constraint the dump names landed |
| `verify.completeness` | the dump held everything the source database had |

A check that cannot run is reported as `skip` with the reason, never dropped.

## Design decisions worth knowing

- **Expectations come from the manifest, not from the dump.** The dump's own
  contents are still read, and still compared, because that is what catches a
  restore that lost data. But a dump-against-dump comparison cannot prove
  completeness, and the report says so.
- **The digests compare like with like.** Both sides are PostgreSQL COPY text,
  sorted, hashed with sha256, so row order does not matter and the source and
  the restored database are computed the same way. Across major versions a
  difference is reported as `warn`, not `fail`, because type output can change
  between versions.
- **Both sides hash in UTC.** A timestamptz renders in the session's zone, and a
  dump records no zone of its own, so the same rows would otherwise hash
  differently in Cairo and in a UTC container. Every hashing session is pinned
  to UTC and the dump's timestamps are normalised to UTC before hashing, so the
  same data compares equal wherever the drill runs.
- **Readiness is not `pg_isready`.** The official postgres image answers that
  from the temporary server initdb runs, which is shut down before the real one
  starts. The drill waits for the entrypoint's own "init process complete"
  announcement, then requires a query that still answers a moment later.
- **Version mismatch is its own reason.** `version.dump_newer_than_server` is
  checked before the restore is attempted; `version.pg_restore_too_old` covers a
  client that cannot read the archive.
- **An ignored error is not a hidden problem.** `--ignore-error` silences the
  stderr reason only. The checks run regardless, so an ignored foreign key error
  still shows up as a missing constraint.
- **Ownership and ACLs are off by default.** A fresh server has no roles, so
  `--no-owner --no-acl` avoids a wall of role errors that say nothing about the
  backup. The report notes it.

## Limitations

- The docker target expects an image whose entrypoint announces that init
  finished, as the official `postgres` image does. A custom image that never
  prints that line is refused with a clear error after 90s rather than guessed
  at from a port that answers.
- Plain SQL dumps are restored with `psql -f`; errors are parsed from stderr,
  which is less precise than `pg_restore`'s output.
- Row counts are exact `count(*)` per table, on both sides. On a very large
  database that is slower than an estimate, and it is the price of a real
  comparison.
- Without `--digests`, a manifest proves the row counts, not the row contents.
  A dump with the right counts and wrong values passes.
- Checksums cover the manifest's digests, or at most 3 sampled tables under
  64 MiB when there is no manifest.
- The dump stream is read once for expectations and once for the restore, so a
  large dump is decompressed twice.

## Reports

`docs/report-schema.md` documents the manifest, every JSON field, the failure
reason codes and the HTML page. The HTML is one self-contained file with no
external CSS, fonts, scripts or images, and it embeds the JSON, so the page and
the machine report are the same document.

`docs/examples/` holds real reports from the fixture database, generated by the
published 0.1.7 binary. `pass.html`,
`unverified.html`, `fail-rowcount.html` (a dump missing one table's data),
`fail-constraint.html` (a restore that pg_restore carried on past), `error.html`
(the drill could not run) and `warn-roles.html` (the dump expects a role the
target does not have, reported as a warning under `--no-owner`).

## Feedback

Bug reports and questions go in the repository, not in a private inbox:
[open an issue](https://github.com/M-creed/sparekeydb/issues/new/choose) or
[start a discussion](https://github.com/M-creed/sparekeydb/discussions). Both
are read. If you would rather not write in public, the address in
[SECURITY.md](SECURITY.md) takes anything you would not put on a public page.

## Releasing

1. Bump `ToolVersion` in `internal/core/drill.go` and the version strings the
   docs and the site name, then run `python3 scripts/release-check.py`. It
   refuses a doc that names an older version, an example generated by an older
   binary, a page whose embedded report differs from the JSON beside it, and a
   file committed under a staged-upload name.
2. Publish a release for the new tag. The release workflow refuses a tag whose
   name does not match `ToolVersion`, builds the six binaries on real runners,
   attests each one, writes `SHA256SUMS`, and uploads the seven assets.
3. Regenerate `docs/examples/` and `site/example-report.html` with the binary
   from that release, so the pages a reader is pointed at were made by the
   version they can download.

## Tests

    # unit tests, no database needed
    go test ./...

    # full smoke test against a real server
    SPAREKEYDB_DSN=postgres://postgres@127.0.0.1:5432/postgres \
    SPAREKEYDB_SOURCE_DSN=postgres://postgres@127.0.0.1:5432/postgres \
        ./test/smoke.sh

    # refuses a stale release: an old version string in the docs or the site, an
    # example generated by an older binary, a page whose embedded report differs
    # from the JSON beside it, or a file committed under a staged-upload name
    python3 scripts/release-check.py

`test/fixtures.sh` builds three source databases and the dump files:

- `sk_src`, the main one: a healthy dump in custom, plain, directory and tar
  form; a dump missing one table's data; a dump whose restore trips a foreign
  key; a custom dump cut off mid-file; a plain dump cut off inside a COPY block;
  and a schema-only dump where every table is empty.
- `sk_ext`, which needs an extension (`citext`) the target may not have.
- `sk_roles`, whose objects belong to a role that is dropped right after the
  dump, so the target cannot satisfy the ownership.

The smoke test runs 61 assertions. It captures a manifest from `sk_src` before the dumps are built,
then runs every case with and without one, including a dump that changed a
single row so the digests, not the counts, catch it. With no source server to
capture from, it derives the manifest from the committed plain-SQL dump instead
of using hand-copied numbers, so the two cannot drift apart. It also runs two
cases with `PGTZ` set to another zone, because a checksum that depends on where
the drill runs is a checksum that cries wolf.

Two optional environment variables enable the cases that need more than a plain
server:

| variable | enables |
| --- | --- |
| `SPAREKEYDB_PG17_BIN` | dumps from a newer major, built by `test/newer-major.sh` |
| `SPAREKEYDB_EXTENSION_DIR` | the missing-extension case, which hides one control file for the duration of the restore |

Both cases skip, with a printed reason, when the variable or the file is not
there.

Without `SPAREKEYDB_DSN` the smoke test uses the docker target. With no Docker
daemon available, `test/fake-docker/docker` can be put on PATH to exercise the
docker code path against a local server; it is a stand-in for the CLI, not a
Docker emulator, and proves nothing about real Docker behaviour.

