# shared-library

An invented parser library in the layout by command (ADR 0005). Every
address is from a documentation range.

- `example-os/commands/show-arp` has two templates and two schema
  revisions. Software versions 1.0 and 1.1 both use template 1 and
  revision 1; 2.0 uses template 2 (one more field, `age`) and revision 2.
- Each sample records its hardware (`EX-9000-48`), for information only.
- Its revisions keep the module names the schema inferrer gave before
  #666 (`example-os-1-0-show-arp`, `example-os-2-0-show-arp`), on purpose:
  it is the library that `gottp schema rename-modules` and the schema
  bundle export of a library not yet renamed are tested on.
