# example-parsers

An invented parser library for the editor's bridge tests and for checking the
editor by hand. Every address is from a documentation range and every hostname
is made up.

- `example-os/1-2-3-a/show-interfaces-brief` passes on `edge-1` and has an
  unapproved sample, `edge-2`.
- `example-os/1-2-3-a/show-arp` fails the compare: its approved output is stale.
- `other-os/9-0/show-arp` passes.
- `other-os/unknown/show-clock` has no samples yet.

The library is arranged by command (ADR 0005): each platform's
`commands/<command_stem>/` holds a command's templates, schema revisions and
samples by software version, and `versions/<software_version>.yaml` names the
template and revision each software version uses. The parsers above are
named by their ids, `<platform>/<software_version>/<command_stem>`.

Its schema revision has the version-free module name ADR 0004 gives it,
`example-os-show-interfaces-brief` (renamed with `gottp schema
rename-modules`, #666).
