# Parser library: arranged by command, with a version list per software version

Amends the layout decided in #434. A platform's parsers are stored per command, not per software version: `<platform>/commands/<command_stem>/` holds the command's numbered templates (`templates/<n>.ttp`), numbered schema revisions (`schema/<n>.yang`) and its samples and approved outputs in one subfolder per software version. `<platform>/versions/<software_version>.yaml` is the library's version list: for each command, which template number and which revision number that software version uses. A self-validating parser for one software version is put together in memory from those pointers and checked like any parser folder. The standalone parser folder is still a valid format, but the library no longer stores one. We chose this over keeping one folder per software version with "same as" pointers, because ADR 0004 makes the command the identity (one module, many revisions): a per-version tree scatters a module's revisions across folders, and pointer chains can break. We decided this before `parser-library` merges to `main`, so no released library has the old layout.

## Consequences

- Template and revision numbers are per command, never renumbered or reused. Draft revisions have no date. `gottp export bundle` records each revision's publication date and sha256 in `schema.yaml` through an opt-in write. After that, changing the file is a load error, and you make the next numbered revision.
- A change to a shared template or draft revision must pass gate 1, gate 2 and the approved-output compare for every software version that points at it. Otherwise it is saved as a new number and only the versions that need it are repointed.
- The library's version list is YAML and names revisions by number. It is not RFC 8525. Export generates the RFC 8525 version lists from it.
- `unknown` may point at the same template and revision as a known software version. Its samples are checked only in its own schema context, and it is never exported or published.
- Sharing stays within one platform. The module identity is `<platform>-<command_stem>`.
