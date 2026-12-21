<p align="center"><img src="images/logo.svg" width="96" alt="SpareKeyDB"></p>

# About SpareKeyDB

SpareKeyDB answers one question about a PostgreSQL backup: **if this dump were all you had, would your database come back?**

It restores the dump into a throwaway PostgreSQL container, checks that what the source database held is really there, times the restore, and writes a report you can hand to a colleague or keep with the backup. Everything runs on your machine: no account, no upload, no telemetry.

## 🧩 The problem it solves

A backup is only worth what a restore proves. Most teams find out that a backup is broken on the day they need it, because nothing between the nightly `pg_dump` and the disaster ever opens the file and asks whether the data is inside.

SpareKeyDB is the drill you run before that day. Point it at the dump you already have, and it tells you whether the dump restores, whether it is complete, and how long the restore takes.

## ⚠️ Why `pg_restore` exiting 0 is not proof

`pg_restore` returning 0 means it did not fail on the objects it tried. That is a much weaker statement than "your backup is good".

Four real cases pass a naive check:

- A dump taken with `--exclude-table-data` restores cleanly and exits 0. One table is empty, and nothing complains.
- A dump cut off by a full disk or a killed process can still be restored as far as it goes.
- A dump that expects an extension the target does not have restores with errors that a script may not read.
- A dump whose objects are owned by roles that do not exist on the target restores with role errors, or silently drops ownership.

A tool that only looks at the exit status calls every one of these a clean drill. A tool that compares the restored database against the dump calls them clean too, because the dump is all it is comparing against: a dump that never had the rows cannot be missing them relative to itself.

Only counts taken on the **source**, before the dump was written, can show that gap. That is why SpareKeyDB takes two commands, not one.

## 💡 The idea in plain words

Before the backup runs, write down what the database holds: every table, how many rows each one has, the sequence positions, the extensions, and optionally a hash of each table's data. That note is the manifest.

After the backup, restore the dump into a scratch database and compare it against the note.

If the restore works and the manifest matches, the dump is both restorable and complete. If the restore works but there is no manifest, the dump is restorable and nothing more, and SpareKeyDB says so: `PASS (UNVERIFIED)`, never `PASS`.

## 🔧 How it works, step by step

1. **Capture, on the source, immediately before `pg_dump`.** `capture` connects to the source database and records tables, row counts per table, sequence positions, extensions, schemas, and with `--digests` a SHA-256 over each table's rows.
2. **Take the dump as you normally would.** `pg_dump -Fc` is the common case; plain SQL, tar and directory formats work too.
3. **Run the drill, whenever you like.** `run` reads the dump without any external tool (format, archive version, size, SHA-256), starts a PostgreSQL container or a scratch database, restores, and then checks the result against the manifest.
4. **Read the report.** One JSON file for machines, one HTML page for people, both written from the same data. The container is removed afterwards, also when the run fails.

Capture and dump should happen back to back. Rows written in between show up as mismatches that are not the backup's fault, so a manifest captured well before the dump is flagged as `manifest.stale`. The archive records the dump host's local time and no time zone, so the comparison covers every zone the dump could have been made in.

## 📦 Install and run

Download a binary for your platform from the [releases page](../releases), or build from source:

```bash
go build -o sparekeydb .
./sparekeydb version
```

You need `pg_restore` on your PATH for the local target, and Docker for the container target.

Capture the source, then dump, then verify:

```bash
sparekeydb capture \
  --dsn postgres://user:pass@db.internal:5432/shop \
  --out shop-2026-12-20.manifest.json \
  --digests

pg_dump -Fc postgres://user:pass@db.internal:5432/shop -f shop-2026-12-20.dump

sparekeydb run \
  --dump shop-2026-12-20.dump \
  --manifest shop-2026-12-20.manifest.json \
  --target docker --image postgres:16
```

Restoring into a scratch database on a server you already have:

```bash
sparekeydb run --dump shop-2026-12-20.dump \
  --target local --dsn postgres://postgres@127.0.0.1:5432/scratch
```

The database named in `--dsn` has to exist already - it is only how SpareKeyDB reaches the server. The restore itself goes into a scratch database the tool creates and drops next to it, so nothing in `scratch` is touched. If that database is missing the run stops with `environment.target_timeout`, which is the same code you get when a server never answers.

Useful flags on `run`: `--require-manifest` turns an unverified pass into a failure for a pipeline that will not accept an unproven backup, `--timeout` bounds the whole drill (15 minutes by default), `--keep-container` leaves the container for inspection, and `--ignore-error REGEX` silences one class of restore error without silencing the checks.

## 🚦 The four verdicts

| Verdict | Exit | Meaning |
| --- | --- | --- |
| `pass` | 0 | The restore worked and the manifest proves the dump held everything the source held. |
| `fail` | 1 | The drill ran to the end, but the backup, the dump or the restore is not sound. |
| `error` | 2 | The drill could not run at all: Docker missing, image pull failed, dump unreadable, manifest unreadable, timeout. |
| `pass_unverified` | 3 | The restore worked and everything in the dump landed, but no manifest proves the dump was complete. |

`pass_unverified` gets its own exit code on purpose. It is the honest answer for a drill run without `capture`, and it is never reported as a pass.

<p align="center"><img src="images/report-pass-unverified-sample.png" width="720" alt="Report design sample for the pass_unverified state"></p>

*Design sample, not a real run: this image is a mockup of the `pass_unverified` report and carries a "SAMPLE DATA" banner.*

## ✅ The nine checks

Every run reports all nine, in this order. A check that cannot run is reported as `skip` with the reason, never dropped.

| Check | What it proves |
| --- | --- |
| `verify.connect` | The restored database answers queries. |
| `verify.version` | The dump and the server are version-compatible; a mismatch has its own reason code. |
| `verify.tables` | Every table the source had exists after the restore. |
| `verify.rowcounts` | Per-table row counts match the manifest, or the dump when there is no manifest. |
| `verify.sequences` | Sequence positions match, and are not behind the data they serve. |
| `verify.extensions` | Every extension the source had is installed after the restore. |
| `verify.checksums` | Sampled tables hold the same data: SHA-256 over sorted COPY rows, against the manifest's digests when it has them. |
| `verify.constraints` | No invalid indexes or constraints, and every index and constraint the dump names landed. |
| `verify.completeness` | The dump held everything the source database had. |

A check can pass, warn, fail or skip. A warning never changes the verdict on its own.

## 📄 What the reports contain

Each run writes two files, defaulting to `./sparekeydb-<run id>.json` and `./sparekeydb-<run id>.html`. The HTML page is one self-contained file with no external CSS, fonts, scripts or images, and it embeds the JSON, so the page and the machine report are the same document.

Both contain: the verdict and exit code, the failure reasons with their codes, the dump (path, size, SHA-256, format, compression, the version that produced it), the target (engine, image and image id or host and database, server version, startup time), the restore (status, duration, errors, which of them were ignored), the nine checks with their items, the timings (startup, restore, verification, total), and notes.

<p align="center"><img src="images/report-warn-roles.png" width="720" alt="A real SpareKeyDB report for a dump whose roles are missing on the target"></p>

*A real run: `missing-role.dump` restored in 20 ms, reported as `PASS (UNVERIFIED)` with a warning that the dump expects a role the target does not have.*

## 🚧 Limitations

- **Plain SQL dumps** are restored with `psql -f`, and errors are parsed from its stderr, which is less precise than `pg_restore`'s output.
- **Row counts are exact.** `count(*)` on both sides is the price of a real comparison, and it is slower than an estimate on a very large database.
- **Without `--digests`**, a manifest proves the row counts, not the row contents. A dump with the right counts and the wrong values passes.
- **Checksums are sampled.** They cover the manifest's digests, or at most three tables under 64 MiB when there is no manifest.
- **The dump is decompressed twice**, once for expectations and once for the restore.
- **Ownership and ACLs are off by default** (`--no-owner --no-acl`), because a fresh server has no roles; pass `--preserve-owner` when you want them restored and their errors reported.
- **The Docker target needs the image**, so the first run pulls `postgres:16` over the network. After that, the drill makes no network calls.
- **A version mismatch between dump and server is reported, not prevented.** Cross-major restores may produce warnings rather than a clean pass.
