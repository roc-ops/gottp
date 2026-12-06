# old-layout-library

An invented parser library in the layout **before ADR 0005** (a folder per
software version, each holding parser folders), the input of the one-off
migration (`library.MigrateLayout`, #661). It is deleted with the migration.

- `example-os/1-0/show-arp` and `example-os/1-1/show-arp` have the same
  template, provenance and schema; `2-0` has its own (one more field,
  `age`). Migrated, they become two templates and two schema revisions.
- Every version's notes name the lab router's (private) address, and
  every version accepts it in parser scope, so it stays command-wide.
- Only 1.0 accepts the jump host's address (in its own
  `samples/README.md`) in parser scope; migrated, that becomes file-scope
  acceptances on 1.0's own files.
- The root `guard.yaml` accepts a spare address in 1.1's sample notes, a
  file scope that moves with the file.

Sample addresses are from documentation ranges; the private addresses in
notes are there for the sample guard to find.
