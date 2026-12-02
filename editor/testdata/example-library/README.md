# example-parsers

An invented parser library for the editor's bridge tests and for checking the
editor by hand. Every address is from a documentation range and every hostname
is made up.

- `example-os/1-2-3-a/show-interfaces-brief` passes on `edge-1` and has an
  unapproved sample, `edge-2`.
- `example-os/1-2-3-a/show-arp` fails the compare: its approved output is stale.
- `other-os/9-0/show-arp` passes.
- `other-os/unknown/show-clock` has no samples yet.
