# gottp

A Go implementation of TTP (Template Text Parser) that turns CLI output from network devices into structured data, with optional YANG validation of the result.

## Language

### Parsing

**Template**:
A TTP template that turns one command's CLI output into structured data.
_Avoid_: parser (on its own), TTP file

**Sample**:
One captured CLI output for a single command on a single software version, used to build or check a template. A multi-input parser's sample is a set of captures from one device, one per input.
_Avoid_: fixture (outside tests), raw file

**Multi-input parser**:
A self-validating parser that reads several commands' output from one device together into one output document. Each of its inputs has a name and the full command its capture comes from, and a person names the parser.
_Avoid_: composite parser, join parser

**Capture**:
One command's output within a multi-input parser's sample, stored as one file per input.
_Avoid_: sub-sample, input file

**Software version**:
The version string a device reports for its operating software. It never names a schema: through its version list it selects which revision of each command's schema applies, because output changes between software versions without the version string predicting when.
_Avoid_: version (when it could mean a schema revision), firmware, release

**Record**:
One result entry a group produces from the lines between one start pattern match and the next (or an end pattern).
_Avoid_: match (for the whole entry), row

**Start pattern**:
A template line whose match begins a new record of its group: the group's first line, every line of a table group, or a line marked `_start_`.
_Avoid_: start line (for the template side)

**End pattern**:
A template line whose match closes the current record of its group.
_Avoid_: end line (for the template side)

**Unmatched line**:
A non-blank line of a sample that no template pattern matched and that the template did not mark as ignored. Any unmatched line is a failure.
_Avoid_: missed line, dropped row

**Ignored line**:
A line the template deliberately skips, such as a banner, a column header or a separator.
_Avoid_: skipped line

**Header line**:
The line of a table's column headers that a row is read under: the nearest one above the row that names the row's checked columns.
_Avoid_: title line, banner

**Column check**:
A check, in gottp only, that a captured value sits under the header cell its template names: it overlaps that cell and no other cell of the header line. A value under another column, or touching another column's header, fails the match instead of being read under the wrong name.
_Avoid_: position check (Generate's own position-doubt is a different thing), header check

**Python TTP export**:
A copy of a gottp template for Python TTP, with every gottp-only check removed and a warning for each.
_Avoid_: TTP export (ambiguous with exporting results)

**Catch-all capture**:
A pattern that captures a whole line or arbitrary text without structure, which matches every line and so defeats the unmatched-line check.
_Avoid_: wildcard line

**Template allowlist**:
The versioned list of template features a generated template may use. Any feature not on it fails the check for generated templates; a person may go beyond it in a human-edited template.
_Avoid_: denylist, safe subset

### Validation

**Schema**:
An ad hoc YANG module, generated for one command on one platform, that describes the structured output a template should produce. Its name and namespace never change; it gets a new revision only when the output's shape changes. Optional.
_Avoid_: YANG model (for a generated schema), model (ambiguous with the LLM)

**Schema inferrer**:
The deterministic step that derives a schema from a template and its outputs over every sample. It is the only source of generated schemas (a parser bound to a standard YANG model has none); a schema it writes claims only what the template and samples show.
_Avoid_: schema generator (ambiguous with the model)

**Standard YANG model**:
A YANG module published by a vendor or standards body, as distinct from a generated schema.

**Revision**:
The revision of a schema file, in the YANG sense. It is a draft, unlabelled and changeable, until a schema bundle export publishes it; a published revision never changes.
_Avoid_: version (reserved for software version)

**Revision label**:
The semantic version (`MAJOR.MINOR.PATCH`, after YANG Semver) a revision gets when it is published: a major step for an incompatible change, a minor step for a compatible addition, a patch step for a change to descriptions only. Every revision in one major line is compatible with all the earlier ones in it.
_Avoid_: version (reserved for software version), revision date (a separate thing)

**Incompatible change**:
A schema change that can break a consumer of the earlier revision, such as a removed node, a narrowed type or a changed list key: anything RFC 7950's update rules do not allow. A person confirms it before it is published.
_Avoid_: breaking change (fine in speech, not in docs)

**Self-validating parser**:
A template, optionally paired with a schema, plus its samples, the approved output for each sample, how it was produced, and the platform, software version and command it applies to. Its format belongs to no single consumer.
_Avoid_: validated template

**Version evidence**:
The captured output of the command that reports a device's software version (such as `show version`), stored with a sample to confirm which software version produced it. A sample without it has a software version that is only asserted, or unknown.
_Avoid_: version sample, version file

**Drift**:
Output from a newer sample that fails a self-validating parser built from earlier samples of the same command and software version. The test runner classifies a failing sample as drift only when the library's own records prove it: the sample has no approved output and no approval record, no parser-level failure fails it, and its `added_with` record shows the template and schema it was added under are the ones now, and the gottp version that added it is the one running.
_Avoid_: regression (for device output changes)

**Regression**:
A sample whose output was already approved and now fails, after a template edit or a gottp upgrade; the device output did not change. The test runner classifies a failing sample as a regression when it has an approved output and an `approved_with` record, and the template's or schema's digest, or the running gottp version, differs from that record.
_Avoid_: drift (for template or engine changes)

**Classification**:
What the test runner says of each failing sample: regression, drift or unknown. Unknown is everything the library's records can't prove: a library written before the records existed, a never-approved sample that may have passed before (the template, schema or gottp version changed since it was added), and records that contradict the files. A failure is never guessed to be drift, since drift sends the problem to the device side.
_Avoid_: verdict, triage

**Test case**:
One sample together with its approved output; a self-validating parser is checked by running each of its test cases.
_Avoid_: fixture, golden file

**Approval**:
A person accepting a parser's current output for a sample as its approved output; never done by an LLM.
_Avoid_: accept (used for findings), bless

**Failure report**:
The structured record a self-validating parser emits when it fails: enough input, template, schema and failing rule to reproduce the failure.

### Library

**Parser library**:
A versioned collection of self-validating parsers, arranged by platform, then command; each software version's version list says which of a command's templates and schema revisions apply to it, and its parser is put together from them. Its version identity is its library digest; its format version names the folder format it follows, not the library's version.
_Avoid_: repo, catalog, collection

**Format version**:
The number in a parser library that names the folder format it follows. A library that loads cleanly under a format version keeps loading, and keeps its meaning, in every later gottp that reads that version; the number rises only when that would stop being true.
_Avoid_: library version (a library's version identity is its library digest), schema version

**Library digest**:
The fingerprint of a parser library's exact contents, and the library's only version identity: the same contents always give the same digest, and any change gives a new one.
_Avoid_: library version, release, revision

**Parser id**:
The name of one self-validating parser inside a parser library: its platform, software version and command stem, each in its cleaned form. It stays the same while those three keep their names, whichever template or revision the software version uses.
_Avoid_: parser path (for the name), parser name (a multi-input parser has a name of its own)

**Parser address**:
What names one parser from outside its library: the library's id and the parser id, and, to pin it to one exact state of the library, the library digest.
_Avoid_: parser URL, parser reference

**Command stem**:
The name a command has in a parser library: its full keywords with abbreviations expanded, each argument value replaced by the name of its type, the keywords that change the output's shape kept and output filters dropped, in cleaned form. A multi-input parser's command stem is its name, cleaned.
_Avoid_: command name, command key, slug

**Platform**:
The device operating-system family a self-validating parser is keyed to, such as Cisco IOS; the top level of a parser library.
_Avoid_: vendor (a vendor has several platforms), OS (on its own)

**Hardware**:
The device model a sample was captured on, such as a chassis or line-card type. It is recorded with the sample for information only, and never selects a template, a schema revision or a version list.
_Avoid_: model (clashes with YANG model), platform (an OS family), SKU

**Schema bundle**:
The YANG modules generated from a parser library's schemas for one platform: one module per command (or multi-input parser), with a revision for each distinct schema, a version list for each software version, and the templates rewritten to point into it. It is always regenerated from the library, never edited or stored in it.
_Avoid_: YANG model, schema (for the whole bundle)

**Version list**:
For one software version of a platform, which template and which revision of each command's schema apply.
_Avoid_: manifest, module-set (for ours), build list

**Working copy**:
The editor's own stored copy of a parser library opened from a zip, kept in the browser until it is exported again.
_Avoid_: draft, cache, local copy

**Engine**:
gottp's Go code that parses, checks, guards and exports; the editor, the command line and the MCP server are front ends that call it and make no pass or fail decision of their own.
_Avoid_: core, backend

### Privacy

**Sample guard**:
The check that runs whenever parser data leaves the machine and blocks it while it holds unaccepted findings.
_Avoid_: scrubber, PII filter

**Finding**:
A value the sample guard flags as possibly identifying a real network, such as an address, hostname, serial or secret.
_Avoid_: hit, leak

**Accepted finding**:
A finding a person has declared safe to publish, so the sample guard no longer blocks on it.
_Avoid_: whitelisted value, exception

**Anonymizer**:
The step that replaces findings in samples and approved outputs with consistent, same-shaped fake values, and proves the parser still produces the same output.
_Avoid_: scrubber, redactor

### Generation

**Reference doc**:
Vendor documentation for a command, supplied as optional input to template generation.
_Avoid_: manual, spec
