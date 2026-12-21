<p align="center"><img src="logo.svg" width="96" alt="SpareKeyDB"></p>

# SpareKeyDB

**Verify the backup on your disk. No account. No cloud. Your data never leaves your machine.**

SpareKeyDB restores your existing PostgreSQL backup into a temporary Docker container on your own machine, checks that the data is really there, measures how long the restore took, and writes a report you can hand to anyone: PASS, PASS (UNVERIFIED), FAIL, or COULD NOT RUN — never a green light the backup did not earn.

```
sparekeydb run --dump prod-2026-12-20.dump --target docker --image postgres:16
```

Generated locally. No data left this machine.

New to SpareKeyDB? [Read the explainer](docs/ABOUT.md): what it proves, how it works, and what it does not claim.

## Why it exists

`pg_restore` exiting 0 does not mean your backup is good. It means it did not fail on the objects it tried. A dump made with `--exclude-table-data`, a truncated file, a missing extension or a role that does not exist on the target can all leave you with a database that looks restored and is not.

SpareKeyDB restores the backup for real, then asks the restored database whether the data is actually there.

## Install

Download a binary for your platform from the releases page, or build from source:

```
go build -o sparekeydb .
./sparekeydb version
```

You need `pg_restore` on your PATH, and Docker if you use the Docker target.

## Quick start

Two steps, and the order matters.

**1. Capture what the source holds, at backup time:**

```
sparekeydb capture --dsn postgres://user:pass@host:5432/prod --out prod-2026-12-20.manifest.json --digests
```

**2. Restore and verify, whenever you want to know:**

```
sparekeydb run --dump prod-2026-12-20.dump --manifest prod-2026-12-20.manifest.json --target docker --image postgres:16
```

Run `capture` immediately before `pg_dump`, not hours earlier and not after. The report warns you (`manifest.stale`, `manifest.after_dump`) if the gap is large enough to make the comparison misleading.

If you already have a database to restore into:

```
sparekeydb run --dump backup.dump --target local --dsn postgres://postgres@127.0.0.1:5432/scratch
```

The database in `--dsn` must already exist: it is the connection SpareKeyDB uses to reach the server, and the restore goes into a scratch database it creates next to it. A missing database shows up as `environment.target_timeout`, because the tool cannot tell a missing database from a server that never answered.

## The four verdicts

| Verdict | Exit | Meaning |
| --- | --- | --- |
| `pass` | 0 | The restore succeeded **and** the manifest proves the dump held everything the source held. |
| `pass_unverified` | 3 | The restore succeeded and everything in the dump landed, but nothing proves the dump was complete. |
| `fail` | 1 | The backup itself is bad, or did not restore fully. |
| `error` | 2 | SpareKeyDB could not run the drill at all. Not a verdict about your backup. |

`--require-manifest` turns `pass_unverified` into a failure, for CI that will not accept an unproven backup.

## What gets checked

Nine checks, each with its own status and its own reason code:

`verify.connect` · `verify.version` · `verify.tables` · `verify.rowcounts` · `verify.sequences` · `verify.extensions` · `verify.checksums` · `verify.constraints` · `verify.completeness`

The check titles tell the truth about what was compared. With a manifest, row counts match **the source**. Without one, they match **the dump**, which cannot show data the dump never had.

## Reports

Every run writes JSON and a self-contained HTML page — no external CSS, fonts or scripts, and the JSON is embedded in the page, so the human report and the machine report are one document.

`run.duration_ms` is the total. `timing` breaks it into restore, verify and total. `target.startup_ms` is the container or server startup.

Warnings (`manifest.stale`, `manifest.after_dump`, `version.major_mismatch`, `restore.roles_missing`) appear in `run.failure_reasons` with severity `warn` and never change the verdict or the exit code. If you parse that array, filter on `severity`.

## Limitations, stated plainly

- **PostgreSQL only.** The MVP targets Postgres dumps.
- **A dump cannot prove its own completeness.** Only `capture` can, which is why the manifest exists. Without it you get `pass_unverified` and that is the honest answer.
- **`--no-owner` hides role problems.** Restoring without ownership makes a missing role invisible; SpareKeyDB warns (`restore.roles_missing`) even then. Plain SQL dumps are the exception — ownership statements are inside the file and run anyway.
- **Docker target tested on Linux only.** Verified on postgres:16 on Linux with Docker. Docker Desktop for macOS and Windows, Podman and rootless Docker are untested, and they behave differently.
- **Checksums are sampled.** They compare a sample of tables, not every byte of a large database.
- **A manifest from an older build will not match.** Digests are computed in UTC; re-capture after upgrading.

## Licence

AGPL-3.0. See `LICENSE`.
