# shared-library

An invented parser library in the layout by command (ADR 0005). Every
address is from a documentation range.

- `example-os/commands/show-arp` has two templates and two schema
  revisions. Software versions 1.0 and 1.1 both use template 1 and
  revision 1; 2.0 uses template 2 (one more field, `age`) and revision 2.
- Each sample records its hardware (`EX-9000-48`), for information only.
