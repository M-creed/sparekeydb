# Security

## Reporting

Write to security@fs.kg. If you would rather not use email, open a
[private security advisory](https://github.com/M-creed/sparekeydb/security/advisories/new)
on this repository.

Please do not open a public issue for a vulnerability, and please do not attach
a dump or a connection string with a live password. A short description, the
version from `sparekeydb version`, and what you saw is enough to start.

You can expect an answer within a few days. There is no bounty: this is one
maintainer and a tool that runs on your machine.

## In scope

- The report: a password or other secret appearing in the JSON, the HTML page
  or the manifest when it should have been redacted.
- A drill that reports PASS, or exits 0, when the restored database does not
  match the dump or the manifest.
- The container: anything that lets the restored data leave the machine, or
  lets the container reach the network.
- The release: a binary that does not match its published `SHA256SUMS` or its
  build-provenance attestation.

## Out of scope

- Anything that needs an attacker who can already write to the dump, the
  manifest or the machine running the drill.
- PostgreSQL itself, Docker itself, and the images they pull.
- The example reports under `docs/examples/`, which are generated artefacts.
