# multi-input-parsers

An invented parser library for tests of multi-input parsers
(`format_version: 2`). Every address is from a documentation range and every
host name is made up.

- `example-os/1-2-3-a/interfaces-with-version` is a multi-input parser: its
  inputs `interfaces` and `version` are `show interfaces brief` and
  `show version`, and each sample is a folder with one capture per input.
  `edge-1` takes its software version from its `version` capture, passes
  the checks and is approved; `edge-2`'s `interfaces` capture is empty and
  listed under `expect_empty`, and it is unapproved; its software version
  is asserted. The output's elements
  follow the template's top-level groups: `interfaces`, then `version`.
- `example-os/1-2-3-a/show-version` is a single-command parser that passes.

The library is arranged by command (ADR 0005): the parsers above are named
by their ids, `<platform>/<software_version>/<command_stem>`; their files
are in `example-os/commands/<command_stem>/`, and
`example-os/versions/1-2-3-a.yaml` lists them.
