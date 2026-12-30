# What a library's format version promises

Other projects now contain a parser library and need to know when it may stop loading; until now nothing written said what `format_version` in `library.yaml` stands for. We decided that it promises one thing: a library that loads cleanly as format version N with a gottp release loads with every later release that reads N, and means the same. The number rises only when that would stop being true. Additions do not raise it, so a project that depends on the format names two things, the format version and a minimum gottp release, and nothing else. The promise holds from the release after v0.5.5, for format version 1 as v0.5.5 reads it.

## The promise

1. **What the number covers.** The layout of a library's folders and every file the loader reads in it: names, required and optional fields, allowed values, the name cleanup rule, and how a software version's parser is put together from its version list.
2. **Loads and means the same.** "Means the same" is: the same parsers under the same parser ids, the same samples and approved outputs judged, and the same schema module names and namespaces.
3. **What raises it.** Any change after which some library that loaded cleanly would stop loading, or would load and mean something else: a field removed, renamed or made required; a folder moved; a changed cleanup rule; a changed default; a file that was ignored becoming read.
4. **What does not raise it.**
   - *An addition* that every existing library still satisfies: a new optional field, file or folder, a new allowed value, a new kind of parser. The loader decodes strictly, so a release from before the addition fails on a library that uses it. The promise runs one way: a newer gottp reads an older library, not the reverse.
   - *A correction*: the loader starting to refuse what the written format already forbade. It is announced as a correction.
   - *What the engine does with a loaded library*: gate 1 and the template allowlist's versions, gate 2, how a template parses, how the test runner classifies. A library's own approved outputs and `gottp test` catch those changes. The format version does not speak for them.
   - *What gottp writes out*: the result format, a schema bundle's `bundle.yaml` and the zip have their own versions or rules.
5. **How long an older version stays readable.** The release that introduces format version N+1 still reads N. Version N stays readable for at least 12 months after that release, and its removal is announced in the changelog at least one release before. A command converts a library from N to N+1, as a person step. gottp never converts a library silently: a write to a version N library keeps it at N, or is refused with a message that names the convert command.
6. **How a change is announced.** Every release's section in `CHANGELOG.md` has a "Library format" heading with one of three statements: "no change"; an addition, with what it is and the release a library that uses it needs; or a new format version, with the convert command and the date until which the old one stays readable. `docs/PARSER_LIBRARY.md` lists the additions and the release each needs.

## The version numbers and how they relate

| Number | What it versions | Where it is written | Does a dependant name it? |
|---|---|---|---|
| Library format version (now 1) | The library's folders and files (point 1) | `format_version` in `library.yaml` | **Yes** |
| gottp release | The engine and the loader | Release tags; `gottp version`; `gottp_version` in provenance and sample records | **Yes**, as a minimum |
| Parser folder format version (1; 2 for a multi-input parser) | A standalone parser folder's `manifest.yaml` | `format_version` in `manifest.yaml`. A library stores no manifest: its multi-input parsers are commands with a `name` and `inputs` | No. A new kind of parser is an addition under the library format version |
| `guard.yaml` format version (now 1) | The accepted-findings file | `format_version` in `guard.yaml` | No. It is a file of the library, so a change that breaks it raises the library format version |
| Template allowlist version (now 6) | The features a generated template may use | `allowlist_version` in a generated template's provenance | No. Engine behaviour (point 4) |
| Anonymizer rules version (now 4) | How the anonymizer made its fakes | `anonymizer_rules_version` on an anonymized sample | No. Engine behaviour |
| Schema revision number, date and revision label | One command's schema | `schema.yaml`; the schema bundle | No. They are a library's content (ADR 0004, ADR 0006) |
| Result format version (now 1) | The JSON results gottp prints | `format_version` in each result | Only by a project that reads results |
| `bundle.yaml` format version (now 1) | A schema bundle export | `format_version` in `bundle.yaml` | Only by a project that reads bundles |
| Library digest | Nothing: it is the identity of a library's exact contents | Computed; never stored in the library | No. Its `sha256:` prefix names how it is computed; another way of computing it gets another prefix, not a new format version |

## Considered options

- **A minimum gottp release, or a list of the additions used, inside `library.yaml`.** An older gottp could then say "this library needs release x" instead of failing on a field it doesn't know. It is itself a change to the format, so it was not made with this decision. It is the first thing to add if tracking the minimum release by hand proves hard.
- **Reading past unknown fields.** Older releases would read libraries that use an addition, and a misspelt field would pass silently. Rejected: strict decoding is how a library's mistakes are found.
- **Raising the format version on every addition.** Every library would be "old" after each addition and need converting. Rejected.

## Consequences

- v0.5.5 is the baseline a dependant can name. Additions made to format version 1 before v0.5.5 are not reconstructed.
- gottp being before 1.0 does not weaken this promise. Being before 1.0 still applies to the Go API, which this decision says nothing about.
- A change to the loader now has to be classed as an addition, a correction or a new format version before it merges, and the changelog says which.
- The first format version 2 brings two things that do not exist today: a loader that reads two versions, and the convert command.
- The parser id, the module name and a published revision keep their own rules (ADR 0004, ADR 0005). This decision adds that changing how any of them is derived raises the format version.
