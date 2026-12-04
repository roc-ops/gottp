# Parser libraries

A **parser library** is a folder of self-validating parsers arranged by platform, then software version, then command. A **self-validating parser** is a template, an optional schema, its samples, the approved output for each sample, and a manifest saying what it is for and how it was made. Terms are defined in [GLOSSARY.md](../GLOSSARY.md).

This page describes format version 1 of the folders and files (and format version 2, the [multi-input parsers](#multi-input-parsers)), the rules the loader enforces, the library digest, and the `gottp` command. The Go API is in the packages `github.com/roc-ops/gottp/parser`, `github.com/roc-ops/gottp/library` and `github.com/roc-ops/gottp/guard` (the sample guard).

## Layout

```
<library>/
  library.yaml
  guard.yaml                       # optional: accepted findings for the whole library
  <platform>/
    platform.yaml
    <software_version>/            # "unknown" is an ordinary software version
      <command_stem>/              # a parser folder
        manifest.yaml
        template.ttp
        schema.yang                # optional
        guard.yaml                 # optional: accepted findings for this parser
        samples/<name>.txt         # each sample has an entry in the manifest
        expected/<name>.json       # the approved output for samples/<name>.txt
        evidence/<file>.txt        # version evidence, named by a sample's version_evidence
```

A multi-input parser's folder holds `samples/<name>/<input>.txt` in place of `samples/<name>.txt`; see [Multi-input parsers](#multi-input-parsers).

A parser folder is also valid on its own, without a library around it (`parser.Load`).

Dotfiles and dot folders (such as `.git`) and `*.md` files are allowed anywhere and ignored by the loader. Any other file the loader doesn't expect is an error. Symlinks are an error.

## Names: the cleanup rule

The manifests and `platform.yaml` files are the truth; folder names are derived from them with one rule (`parser.CleanName`):

1. lowercase everything;
2. replace each run of characters outside `[a-z0-9]` with one `-`;
3. trim leading and trailing dashes.

`15.2(4)M3` becomes `15-2-4-m3`, and `Cisco IOS-XE` becomes `cisco-ios-xe`. A field with no ASCII letter or digit has no folder name and is an error.

| Folder | Must be |
|---|---|
| `<platform>` | the cleaned `platform` of its `platform.yaml` |
| `<software_version>` | the cleaned `software_version` of every manifest in it |
| `<command_stem>` | the manifest's `command_stem`, which must already be clean |

## `library.yaml`

```yaml
description: Parsers for our lab devices.
format_version: 1
id: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10
name: lab-parsers
schema:
  namespace_base: urn:example:parsers
```

| Field | Required | Meaning |
|---|---|---|
| `format_version` | yes | The folder format version, `1`. It is not the library's version. |
| `id` | yes | A random lowercase UUID written when the library is created. It ties the library to its anonymizer key, which is kept outside the library. |
| `name` | yes | The library's name. |
| `description` | no | Free text. |
| `schema.namespace_base` | no | Base of schema namespaces. Default `urn:gottp:parser`. A `schema:` block must set it. |

A library has no version field. Its version identity is its library digest.

## `platform.yaml`

```yaml
display_name: Example OS (lab)
platform: Example OS
schema:
  namespace_base: urn:example:os
```

| Field | Required | Meaning |
|---|---|---|
| `platform` | yes | The exact string every manifest under this platform must hold. |
| `display_name` | no | A name to show. |
| `schema.namespace_base` | no | Overrides the library's namespace base for this platform. |

## `manifest.yaml`

```yaml
format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: human
  gottp_version: v0.4.0
  created: 2026-12-01T10:00:00Z
  human_edited: true
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: evidence
    version_evidence: evidence/edge-1-version.txt
  edge-2:
    software_version: unknown
    version_source: unknown
sensitive:
  interfaces.description: description
```

Identity:

| Field | Required | Meaning |
|---|---|---|
| `format_version` | yes | `1` (`2` for a [multi-input parser](#multi-input-parsers)), written as a number: a quoted `"2"` is one problem, and the parser's samples aren't judged under either layout. |
| `platform` | yes | Must equal the `platform` of the platform's `platform.yaml` exactly. |
| `software_version` | yes | The software version, or `unknown`. |
| `command` | yes, for a single-command parser | The full command, with no alias expansion. A [multi-input parser](#multi-input-parsers) has `name` and `inputs` in its place and may not have `command`. |
| `command_stem` | yes | The cleaned form of `command` (the cleanup rule below); the parser folder is named after it. |

`provenance` (required, with `generator`):

| Field | Meaning |
|---|---|
| `generator` | `heuristic`, `model`, `hybrid` or `human`. |
| `model_id`, `model_version` | The model that generated the template. |
| `generator_version` | The generator or prompt version. |
| `gottp_version` | The gottp version that last checked the parser. |
| `created`, `accepted` | RFC 3339 timestamps. |
| `human_edited` | Whether a person edited the template. |
| `reference_doc` | `name` and `hash` (`sha256:<hex>`) of the vendor documentation used; never its text. |
| `allowlist_version` | The template allowlist version the template was accepted under (`1`, `2` or `3`). Required when `generator` is `heuristic`, `model` or `hybrid`. Gate 1 re-checks the template against this version, so a later allowlist never quietly changes the verdict on an older parser. A human-made parser without it is checked against the latest version. |
| `previous` | The earlier revision's provenance, kept when a parser is replaced. |

`samples` holds one entry per `samples/<name>.txt`, keyed by `<name>` (a lowercase letter or digit, then lowercase letters, digits, `.`, `_` or `-`; lowercase only, so two names can never clash on a case-insensitive file system):

| Field | Required | Meaning |
|---|---|---|
| `software_version` | yes | The sample's software version. |
| `version_source` | yes | How it is known: `evidence` (confirmed by version evidence), `asserted` (a person said so; unconfirmed) or `unknown` (then `software_version` is `unknown`). |
| `version_evidence` | with `evidence` only | `evidence/<file>.txt`, the captured `show version` style output. |
| `anonymized` | no | `true` once the anonymizer has rewritten the sample. |
| `anonymizer_rules_version` | exactly when `anonymized` is true | The anonymizer rules version used. |
| `expect_empty` | no | `true` when the sample's command legitimately prints nothing to record (for example "no neighbors"). Gate 2 then wants output with no record and fails output with records. Without it, output with no record fails gate 2. |

`sensitive` maps a variable path to a finding kind for the sample guard: `asn`, `description`, `domain`, `email`, `hostname`, `ipv4`, `ipv6`, `mac`, `secret`, `serial` or `username` adds a tag, and `none` removes a default one. A variable's path is its groups' names, outermost first and without a trailing `*`, then its name: `interfaces.description`. A key matches the variable path it equals or ends (on a `.`), so `peer_as` matches `bgp.neighbors.peer_as`; the longest matching key wins. See [The sample guard](#the-sample-guard).

The template alone holds ignored lines (as `void` groups) and the schema binding (`yang=`); the manifest repeats neither.

## Loading

The YAML files are decoded strictly. Each of these is an error:

- a field gottp doesn't know, a duplicate key, an anchor or alias, or more than one YAML document;
- a value of the wrong YAML type. A string field needs a string, so quote values YAML reads as numbers: `software_version: "9.0"`;
- a missing required field, or a value outside its allowed set or pattern.

The loader also fails on:

- a folder name that isn't the cleaned form of its field;
- a manifest whose `platform` differs from its `platform.yaml`;
- a parser in the wrong software version folder;
- two different software versions in one folder that clean to the same name (a collision after cleanup);
- a `command_stem` that isn't the cleaned form of `command` (so two parsers for one command can never sit under one software version);
- an unexpected file or folder;
- a missing `library.yaml`, `platform.yaml`, `manifest.yaml` or `template.ttp`;
- a sample without a manifest entry, or an entry without its sample; an approved output without its sample; version evidence that is missing or that no sample names;
- a sample with `version_source: evidence` whose `software_version` disagrees with the parser's;
- a manifest `format_version` this gottp doesn't read. Only that parser fails: the rest of the library loads.

Every error names its file, relative to the library root. `library.Load` checks every parser it can, so one broken parser doesn't hide another; it returns all the problems together with the parsers that loaded cleanly.

## Multi-input parsers

Multi-input parsers are complete: all eight slices of [#477](https://github.com/roc-ops/gottp/issues/477) are in (#477 closes when `parser-library` reaches `main`). gottp loads multi-input parsers, checks them (gate 1, gate 2 and the compare), parses a set of captures with them, takes the person steps on them (approve, stamp, `sample add` and `parser new`); the sample guard and the anonymizer work over their sample sets, so exports carry them; it infers their schema and carries them in schema bundles; MCP serves them ([MCP and multi-input parsers](#mcp-and-multi-input-parsers)); the editor opens, edits, saves and approves them ([The editor and multi-input parsers](#the-editor-and-multi-input-parsers)); and a consumer finds the parsers it can run, of either kind, with the lookup index ([Finding the parsers for a device's captures](#finding-the-parsers-for-a-devices-captures)).

A multi-input parser reads the output of several commands from one device, together, into one output document. Its template routes each top-level group to exactly one input with the group attribute `input="<name>"`. The output holds one element per input, in the order the template's top-level groups first name the inputs (as gottp and Python TTP both order them; it is not the input names' order). So moving a group above another reorders the output, and the approved outputs must be approved again.

```yaml
format_version: 2
platform: Example OS
software_version: 1.2(3)A
name: interfaces with version          # in place of command
command_stem: interfaces-with-version  # the cleaned form of name
inputs:                                # input name: full command; at least two
  interfaces: show interfaces brief
  version: show version
provenance:
  generator: human
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: input              # the sample's own version capture
    version_input: version
  edge-2:
    software_version: unknown
    version_source: unknown
    expect_empty: [interfaces]         # a list of inputs, not true
```

```
<group name="interfaces*" input="interfaces">
{{ name }} {{ ip }} {{ status }}
</group>
<group name="ver" input="version">
Example OS Software, Version {{ version }}
</group>
```

gives `[{"interfaces": [...]}, {"ver": {...}}]`: the `interfaces` capture's records, then the `version` capture's.

```
interfaces-with-version/
  manifest.yaml  template.ttp
  samples/edge-1/interfaces.txt        # one capture per declared input
  samples/edge-1/version.txt
  samples/edge-2/interfaces.txt        # empty: listed under expect_empty
  samples/edge-2/version.txt
  expected/edge-1.json                 # one approved output per sample
```

What differs from a single-command parser's manifest:

| Field | Meaning |
|---|---|
| `format_version` | `2`. `library.yaml` stays at `1`: a library can hold both kinds, and a gottp that doesn't read `2` fails only those parsers. |
| `name` | Required, in place of `command`, which a multi-input parser may not have. A person chooses it. `command_stem` is its cleaned form, and the parser folder is named after it, in the same namespace as command stems. The name may not clean to the cleaned form of one of its own inputs' commands, so it can't be taken for that command's single-command parser. |
| `inputs` | Required: input name to the full command its capture comes from, at least two, no two with the same command once cleaned (so `show version` and `Show  Version` are one command). An input name follows the sample name rule; it names the capture files and the template's `input=`. |
| `samples.<name>.version_source` | May also be `input`, with `version_input` naming a declared input: that capture in the sample is its version evidence, so `show version` isn't stored twice. Its `software_version` must equal the parser's, as with `evidence`. `evidence`, `asserted` and `unknown` work as before. |
| `samples.<name>.expect_empty` | A list of the inputs whose capture legitimately has nothing to record. `true` is for a single-command parser's sample only; each kind refuses the other's form. |

Each kind refuses the other's fields by their presence, even with an empty value: a single-command parser may not have `name`, `inputs` or a sample's `version_input` (so `name: ""` is refused), and a multi-input parser may not have `command` (so `command: ""` is refused).

The loader also fails on, for a multi-input parser: a file directly under `samples/`; a sample folder with no manifest entry, or an entry with no folder; a missing capture of a declared input (a command that printed nothing is an empty capture listed under `expect_empty`); a capture of an undeclared input, a non-`.txt` file or a folder inside a sample folder. A single-command parser still refuses a folder under `samples/`.

### Checking a multi-input parser

`Check`, `Gate1`, `Gate2` and the test runner run on a multi-input parser as on any other, over its sample sets:

- **Gate 1** parses each sample set as one parse, each capture under its input's name, and runs every line rule on each capture's own lines. A failure seen in a capture carries `input` (the input's name) with `sample`, and its `lines` are that capture's.
- **`input-routing`** (gate 1, every template, generated or not): every top-level group, `void` included, has exactly one `input=` naming a declared input; every declared input is read by at least one top-level group; no nested group has `input=` (TTP ignores it there); and the template has no `<input>` tag. A group with no `input=` would parse every capture, so it's refused. These are parser-level failures, at the group's `<group>` line (an unread input has no template line). The rule applies only to multi-input parsers: on a single-command parser `input=` is a template allowlist breach, as it was before version 3 (a failure for a generated template, a warning for a person-made one).
- **Gate 2** judges each input's element of the output: an input not listed under the sample's `expect_empty` whose element has no record fails `empty-output`, and a listed one with records fails `expect-empty`; each failure carries `input`. `yang=` binding coverage is judged over every top-level group, whatever its input. `input-group-name`: two top-level data groups that read different inputs may not share a name (the first segment of the group's path, without `*`), so one name in the schema can't stand for two inputs' records. Void groups don't count. `input-output-shape`: when a sample set's output isn't one element per input (for example `<template results="per_template">`, or an `<input>` tag), gate 2 can't tell which input made which records, so it fails the sample rather than judging the output as a whole.
- **The compare** is unchanged: one approved output per sample set, `expected/<name>.json`, compared with the set's one output document.
- **Failure reports** carry the set as `inputs` (input name to capture text, an empty capture kept as `""`) in place of `input`, and `expect_empty_inputs` in place of `expect_empty`. A context sample is a set too: `inputs` with `input` empty.
- **`(*parser.Parser).ParseInputs(name, inputs, opts)`** is `Parse` for a set of captures: `inputs` maps every declared input's name to its capture (no other, and none missing; an empty capture is a command that printed nothing), and `opts.ExpectEmptyInputs` lists the inputs whose capture legitimately has nothing to record. `Parse` refuses a multi-input parser (`parser.ErrMultiInputParse`), and `ParseInputs` a single-command one (`parser.ErrNotMultiInput`). On the command line: `gottp parse <parser> --input interfaces=intf.txt --input version=ver.txt [--name <set>] [--expect-empty-input <input>]...`. The editor's engine has `engineParseInputs`.

### Person steps on a multi-input parser

- **Approve** runs over sample sets: gate 1 and gate 2 on each set being approved, then one approved output per set (`expected/<name>.json`, the set's one output document), with its diff against the current one, and the stamped manifest, exactly as for a single-command parser (see [Approve](#approve)). `gottp approve <parser>[/samples/<set>]` names a set as it names a sample. A generated template's capture warnings run over every capture of the set: the set is parsed once (`(*parser.Parser).CaptureInputs`, which labels each captured value with its input), and each warning names the variable and the kind, as always, never the capture or a value.
- **`gottp approve`, `gottp test`, `gottp stamp` and an export's proof show a multi-input parser exactly as a single-command one**: approve's diffs and, with `--format json`, its full changes (through the sample guard, as for any parser), and each failure and warning with its message. A failure names the sample set, and the capture's input when it was seen in one: `FAIL yang-error (set edge-1, input interfaces line 1, template line 1): …`. A compare failure's diff names the set's folder as its output: `+++ <parser>/samples/edge-1/ (output)`. A YANG failure on a multi-input parser's sample names the input whose capture holds its line (the bound group's `input=`).
- **Stamp** works on a multi-input parser as on any other: it re-stamps when every selected test passes.
- **`sample add`** adds a sample set (see [Adding a sample](#adding-a-sample)): `gottp sample add <parser> --name <set> --input <input>=<file>... [--version-input <input> | --version <v> (--evidence <file> | --asserted)] [--expect-empty-input <input>]...`.
- **`parser new`** makes a multi-input parser: `gottp parser new --platform <p> --version <v> --name <name> --input <input>="<command>"... --template <file>`, with an optional first sample set (`--sample <set> --sample-input <input>=<file>...`).
- Both print the sample guard's findings for the new files, as for a single sample: by pattern in each capture, and by variable through the template over the set. They exit 0, as for a raw single sample. With `--format json`, `guard` is the guard's result.

### The guard and the anonymizer over sample sets

- **The sample guard's field layer** parses each sample set as one parse through the template, each capture under its input's name (`(*parser.Parser).CaptureInputs`), as the check parses it. A finding carries its capture's file (`samples/<set>/<input>.txt`) and its line and column there. `sensitive:` keys are variable paths, as for any parser, and a set's approved output (`expected/<set>.json`) is checked by key, as a single-command parser's is. Selecting one capture parses the whole set and reports what is in that capture; selecting the set's folder reports every capture. A set the template can't read is a problem on each selected capture, which blocks. The pattern layer scans each capture as a file, as before. A device name in a capture's prompt is a host name value, as in a sample.
- **Capture warnings** run over the whole set, by variable and kind, never a value (see [Person steps on a multi-input parser](#person-steps-on-a-multi-input-parser)).
- **Failure reports** that carry a set (`inputs`, and context samples with `inputs`) are checked as a single sample's: the set is parsed as one through the report's template, and each value is found in its capture's string, scoped to that capture's file (an acceptance for `samples/edge-1/version.txt` covers a value in `inputs.version`). The report's output is scoped to the set's captures and its approved output. So `gottp test --reports`, every `--format json` output holding a report, and a failing proof's reports go through the guard as a single-command parser's do.
- **The anonymizer** anonymizes a sample set whole: selecting its folder, or any one of its captures, selects the set. One mapping covers the set's captures, its version evidence and its approved output, so a host name in `version.txt` and in `interfaces.txt` gets one fake. A version taken from a capture (`version_source: input`) is that capture, anonymized once. The self-check parses the anonymized set (`ParseInputs`, with its `expect_empty` inputs) and must reproduce the approved output with the values mapped. `anonymized: true` and `anonymizer_rules_version` mark the set in the manifest. Each capture is rewritten byte for byte but for its values (CRLF line ends and a byte order mark stay). A refusal names the capture (a `leftover`) or the set's folder (a `baseline` or `parse` failure); the local failure report holds the set's captures by input (`original_inputs`, `anonymized_inputs`). The rules version is still 2: no fake of a single-command parser's value changed.
- **Exports:** `gottp zip export` carries a multi-input parser's sets through the guard, and `--anonymize` anonymizes them with the rest. `gottp mcp --anonymize` anonymizes them too, and serves them anonymized (a set the anonymizer can't prove, because one of its captures can't be, is withheld whole; see [MCP and multi-input parsers](#mcp-and-multi-input-parsers)).

### Schemas and bundles of a multi-input parser

- **The schema inferrer** (`(*parser.Parser).InferSchema`, `gottp schema infer <parser>`) infers a multi-input parser's schema as a single-command parser's, from its template and every sample set, each parsed as one set of captures (each under its input's name, as the check parses it). The schema's one `container <command_stem>` holds every input's top-level groups, each a list, and each outermost data group is bound with `yang=` (its `input=` is kept). Top-level groups of different inputs are never merged: before inferring anything, it refuses (an `*InferError`) a template whose top-level groups aren't each routed to exactly one declared input (gate 1's `input-routing`), or whose top-level data groups of different inputs share a name (gate 2's `input-group-name`). Groups of one input with one name are one list, as in a single-command parser. The proof is gate 2 on every sample set, so its `yang=` coverage and per-input empty checks are judged over every input's groups.
- **Schema bundles** carry it as they carry a single-command parser ([ADR 0002](adr/0002-schema-bundle-module-per-software-version.md) holds): one submodule `<module>-<command_stem>` of its software version's module, with its one `container <command_stem>`, and its rewritten template at `templates/<platform>/<software_version>/<command_stem>.ttp` (its `input=` kept). Its folder name, the command stem, shares a namespace with single-command parsers' stems (the loader refuses a clash), so its submodule's name doesn't clash with theirs. The bundle's proof re-runs each of its sample sets against the bundle: gate 2 and the exact compare with the set's approved output. Its entry in `bundle.yaml`'s `included` (and the result's) adds its `name` and `inputs`, each input name its template routes with `input=` mapped to the full command, so a consumer knows it is a multi-input parser and which command's captured output feeds each input:

  ```yaml
  included:
    - inputs:
        interfaces: show interfaces brief
        version: show version
      module: example-os-1-2-3-a
      name: interfaces with version
      parser: example-os/1-2-3-a/interfaces-with-version
      submodule: example-os-1-2-3-a-interfaces-with-version
      template: templates/example-os/1-2-3-a/interfaces-with-version.ttp
  ```

  A single-command parser's entry has neither key, so a bundle without a multi-input parser is byte for byte what it was, and `format_version` stays 1.

### Finding the parsers for a device's captures

A consumer that holds the captured output of some commands from one device, and knows the device's platform and software version, asks the library which parsers it can run, and builds each one's inputs, with two read-only calls:

```go
// ParsersFor returns the parsers of platform/softwareVersion runnable with the
// captures the caller has: each single-command parser whose command is in have,
// and each multi-input parser whose every input command is in have.
func (l *library.Library) ParsersFor(platform, softwareVersion string, have []string) []*parser.Parser
// InputsFrom builds the Inputs map for p from captures keyed by full command.
func (p *parser.Parser) InputsFrom(captures map[string]string) (gottp.Inputs, error)
```

- **Platform and software version** match by their cleaned form ([the cleanup rule](#names-the-cleanup-rule), as `parser new` names the folders): `"Example OS"` and `"1.2(3)A"`, the folder names `example-os` and `1-2-3-a`, or any spelling that cleans to them find the same parsers. The loader refuses two spellings that clean to one folder, so the cleaned form is unambiguous. Only that version's folder is searched: a parser filed under `unknown` isn't returned for a known version, nor the other way round.
- **Commands** match exactly as the manifest writes them (`command`, and each command under `inputs`): no case folding, no whitespace trimming, no abbreviation or alias expansion, so `Show Version`, `show  version` and `show version\n` are not `show version`. Normalising what a device was sent is the consumer's job. Commands in `have` that no parser reads, and repeats, are ignored.
- **What is returned:** each single-command parser whose `command` is in `have`, and each multi-input parser whose every input's command is in `have` (one missing input and it isn't returned). Both kinds can be returned for one command: `show version` alone finds the `show-version` parser, and with `show interfaces brief` too it finds `interfaces-with-version` as well. They come sorted by parser folder, whatever order `have` is in; `nil` when none match. Parsers that failed to load, or whose `platform.yaml` is broken, are never returned.
- **`InputsFrom`** maps a single-command parser's capture to the engine's default input (`parser.DefaultInput`, `Default_Input`), and each of a multi-input parser's declared inputs to its command's capture, under the input's name (the name the template's `input=` routes by). An empty capture is kept: a command that printed nothing. Captures of other commands are ignored. A missing capture is a `*parser.MissingCapturesError` naming every missing command, sorted.
- The map is what `(*gottp.CompiledTemplate).Parse` takes. `InputsFrom` doesn't parse or run the gates; compile `p.Template` with `gottp.CompileOptions{Sandbox: true}`, as the gates do, and parse. Both calls only read the loaded library.

```go
lib, err := library.Load(os.DirFS("parsers"))
if err != nil {
	return err
}
// captures: full command -> captured output, from one device.
have := make([]string, 0, len(captures))
for cmd := range captures {
	have = append(have, cmd)
}
for _, p := range lib.ParsersFor(platform, softwareVersion, have) {
	inputs, err := p.InputsFrom(captures)
	if err != nil {
		return err
	}
	ct, err := gottp.CompileTemplateWithOptions(string(p.Template), &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return err
	}
	out, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		return err
	}
	use(p, out) // p.Dir names the parser; p.Manifest.Title() is its command or name
}
```

The runnable version is `ExampleLibrary_ParsersFor` in `library/example_lookup_test.go`, over `testdata/multi-input-library`.

### The editor and multi-input parsers

The editor opens a multi-input parser as it opens any other, through the same engine calls:

- **The tree** lists it once, by its `name`, with how many inputs it reads (hover for each input's command).
- **The Input pane**: a **sample-set picker** (a drop-down at the start of the tab strip, each set marked ✓, ○ or ✗ from the test run) and, as the tabs, the open set's **captures**, one per declared input in the engine's order (input names sorted). Each capture tab is marked from the engine's check of the set (`engineParseInputs`): ✗ when a failure names it (`Failure.input`), ✓ when none does, and no mark while a failure outside every capture stands; warnings don't mark a capture. The verdict lists each failure with its capture and lines (`interfaces line 2`), the shown capture's lines are marked, and a Problems row opens its capture. The editor's own parse is of the whole set (every capture under its input's name), so source-map decorations, unmatched counts and click-to-source work per capture, and clicking an output value shows the capture it came from. A capture the text area can't hold byte for byte (a byte order mark, invalid UTF-8) is shown read-only, as a sample is.
- **Save parser** writes the template, a schema bound by Infer schema (below), and each edited capture as one change set, with the unedited captures of each edited set as the change set's reads: they aren't rewritten, but the save is refused (nothing written) when any capture of the set changed on disk since the editor read it, as when the gottp command holds the library's write lock (`.gottp.lock`, [#486](https://github.com/roc-ops/gottp/issues/486)). After **Reload from disk** (or a rescan on tab focus) the set's new captures are what the save is made from, and the edit saves.
- **Approve sample** approves the open set (`<parser>/samples/<set>`) and **Approve parser** every set, with the engine's diff first, as for a single-command parser. Approving stamps the manifest; there is no separate Stamp in the editor (use `gottp stamp`). The test run behind the tree's marks covers it as any parser.
- **Add sample** (**+** after the capture tabs, or Library → Add sample…) adds a sample set, as `gottp sample add <parser> --name <set> --input <input>=<file>...`: the set's name, one text box per declared input (pasted, or loaded from a file and kept byte for byte), each with **expect empty**, and how the version is known: **from the `<input>` capture** (`version_source: input`, the version the parser's; offered for each input, and chosen at first for an input whose name holds `version`), asserted, an evidence file, or unknown. The form refuses at once what the engine would (an empty capture not marked expect empty, a capture with NUL, a version input whose capture is empty), and the engine decides the rest.
- **New parser…** asks what the parser reads: **one command** (as before) or **several commands from one device**. For several, it takes a **name** and **Inputs** rows (input name → full command, **+ Add input**, **×** to remove one; at least two), each row with an optional capture for the first sample set, whose name and version source (unknown, a capture, asserted or an evidence file) follow. The form refuses what `gottp parser new` refuses before writing: a bad or repeated input name, two inputs with one command once cleaned, and a name that cleans to one of its own commands' cleaned forms; the engine also refuses a platform, software version, name or input name the sample guard flags, dashed forms included, as `gottp parser new` does (a version's dashed form keeps the version folder's exemption from the address rule; [#487](https://github.com/roc-ops/gottp/issues/487)).
- **Save scratch pad as parser…** (Library panel, or the ⌘K palette) opens New parser from the scratch pad (put aside while the library is open): its template, and with one input tab a single-command parser whose first sample is the tab's text; with several, a multi-input parser with one input per tab, named after the tab (lowercased, with characters the input name rule doesn't allow made `-`, and a repeat suffixed `-2`, `-3`, … within the name length limit; the template's `input=` attributes renamed to match, and no other attribute, and the dialog says which), its command asked for, and the tabs' texts as the first sample set.
- **The Generate panel** stays single-input: on a multi-input parser Generate, Refine and its Save are off, with a note that multi-input generation waits for [#37](https://github.com/roc-ops/gottp/issues/37). **Infer schema** still works on it (`engineInferSchema` over the parser as edited and every sample set): the schema is bound, the template gets its `yang=` bindings, library mode's verdict checks gate 2 against the bound schema, and Save parser writes it as `schema.yang` with the template. The bound schema is kept with the parser's unsaved edits, as the template's are, so opening another parser and coming back keeps both (and the panel shows it bound again); Unbind drops it, and a template left with `yang=` bindings and no schema at all gets a note in the verdict. A single-command parser's bound schema is kept and saved the same way ([#536](https://github.com/roc-ops/gottp/issues/536)).
- **The guard's marks** are the shown capture's (the guard parses the whole set), and a finding in a capture can be accepted or anonymized from Problems: anonymizing one capture anonymizes its set.
- The engine's load result gives a multi-input parser `inputs` (input name to command) and each sample set `inputs` (input name to capture path), `expect_empty_inputs` and `version_input`; a set's `path` stays empty, so nothing written as "the sample" lands on a set's folder. The bridge's Add sample and New parser take a set as `inputs` (with `version_input` and `expect_empty_inputs`), and New parser a `name` and `inputs` in place of `command`.

What gottp doesn't do with one yet:

- `Captures` (one text) returns `parser.ErrMultiInputUnsupported`; use `CaptureInputs` for a set.
- **The library digest and zip import** treat sample folders as ordinary files.
- **The Generate panel** doesn't generate templates for it ([#37](https://github.com/roc-ops/gottp/issues/37)).

## JSON Schemas

The published JSON Schemas (draft 2020-12) let a text editor check the files as you type:

- [`library/schemas/library.schema.json`](../library/schemas/library.schema.json)
- [`library/schemas/platform.schema.json`](../library/schemas/platform.schema.json)
- [`parser/schemas/manifest.schema.json`](../parser/schemas/manifest.schema.json)

The engine's result format has its own schema, [`parser/schemas/result.schema.json`](../parser/schemas/result.schema.json) (see [Result format](#result-format)).

They follow the strict decoders, which are what gottp uses at run time; gottp doesn't evaluate the schemas itself. The folder and cross-file rules above are checked only by the loader.

Known gaps, where a schema accepts something the decoder rejects:

- An integer written with a fraction, such as `format_version: 1.0`. JSON Schema counts `1.0` as the integer `1`; the decoder rejects it as a float.
- An impossible day of the month, such as `2026-02-30T10:00:00Z`. The schemas check each part's range; the decoder also checks the calendar.
- In a multi-input manifest, rules that compare fields: a `name` that cleans to an input command's cleaned form, two inputs with one command once cleaned, and a `version_input` or `expect_empty` entry that isn't a declared input.

`guard.yaml` has its own JSON Schema, [`guard/schemas/guard.schema.json`](../guard/schemas/guard.schema.json) (see [`guard.yaml`](#guardyaml-accepted-findings)). The loader allows it and leaves it to the sample guard, which decodes it strictly. Known gap: the schema can't say that a scope, kind and value appear once; the decoder does.

## Gate 1 and the template allowlist

`(*parser.Parser).Gate1()` runs gate 1 over every sample of a loaded parser and returns a `*parser.Gate1Result`. It reads only and never writes.

Gate 1 compiles the template with `CompileOptions.Sandbox`, parses each sample with the source map on, and checks these rules. Any sample failing a rule fails the template. Each rule has an id, the `rule` of a failure:

| Rule | Fails when |
|---|---|
| `compile` | The template doesn't compile with `Sandbox`, or compiles with a warning (other than the warning about text outside a group, which `outside-group` reports). |
| `parse` | Parsing a sample fails. |
| `unmatched-line` | A sample line that isn't blank or whitespace-only is matched by no template line and ignored by no `void` group. |
| `ignore-outside-void` | An `ignore` variable sits outside a `void` group. Only `void` groups ignore lines: a line is ignored when only `void` group lines matched it. Whether a match is a `void` group's is decided by the group that actually matched, never by its name, so a `void` and a data group with one name, or unnamed groups, are told apart. A group is `void` only by its own `void` attribute: a data group inside a `void` group is a data group, whose data TTP outputs. |
| `ignore-pattern` | A `void` group line has no variable (it would never match), or has a variable other than `_start_`, `_end_`, `_exact_` or `ignore("<literal text or separator regex>")`. A header is ignored with its literal words ending in `{{ _start_ }}`; a separator with `{{ ignore("-+") }}`. A bare `{{ ignore }}`, a capture, `_line_`, a regex such as `\S+`, or a pattern name (`ignore("WORD")`, `ignore("DIGIT")`, any name in gottp's pattern registry, which gottp and Python TTP read as that pattern) would ignore anything. |
| `catch-all` | Every capturing variable on a template line is a catch-all and no literal word anchors the line. A capture is a catch-all when the regex gottp compiles for it fully matches a run of words and spaces, with or without punctuation (`foo bar baz`, `Foo Bar 12`, `FOO BAR`, `foo/bar baz`, `foo-bar baz`, `foo bar-baz x/y, z`, ...), or the empty string: `ROW`, `PHRASE`, `ORPHRASE`, `_line_`, and any `re()` that behaves like them (`.*`, `[\w ]+`, `[^-]+`, `\w+(?: \w+)*`, `(\S+\s?)+`, `\s*`). The regex is tested, not read; `WORD`, `DIGIT`, `IP`, `MAC` and `re("Gi\S+")` are not catch-alls. A literal word anchors the line only when it has two or more letters and no digit, whitespace separates it from every variable, and it doesn't sit between two captures. `description {{ d \| ORPHRASE }}` and `{{ name }} {{ d \| ORPHRASE }}` pass; `{{ a \| ORPHRASE }} {{ b \| ORPHRASE }}`, `{{ a \| ROW }}{{ b \| re("\\s*") }}`, `Gi0/0 {{ rest \| ORPHRASE }}`, `Gi{{ a \| ROW }}` and `{{ a \| ORPHRASE }} up {{ b \| ORPHRASE }}` fail. |
| `uncaptured-digits` | A token holding a digit, on a line a data group matched, has a digit outside every captured variable. This also catches values written into the template as literals (`slot 1/0`). |
| `outside-group` | A template line is outside any `<group>`, which gottp and Python TTP both drop. Each such line is a failure of its own. A template with no tags at all fails too. |
| `double-match` | A sample line is matched by more than one group, `void` or data. A match `exclude` invalidates doesn't count; a match TTP drops does. This catches the fake header record (a data row that also matches a header a `void` group ignores) and a nested data row that also matches its parent's start line (`Section 1` captured as `{a: Section, b: 1}`, which loses the parent's own value). |
| `dropped-match` | A sample line a data group matched has captured values that never reach the output. TTP keeps a record's first value of each name, so a second ` ip address {{ ip \| IP }} {{ mask \| IP }}` line under one `interface {{ name }}` is matched and silently dropped, in gottp and Python TTP alike. |
| `allowlist` | The template uses a feature outside the template allowlist (below). |
| `input-routing` | The template's `input=` routing doesn't fit the parser. A [multi-input parser](#multi-input-parsers)'s template routes every top-level group, `void` included, to exactly one declared input with `input=`, reads every declared input, has no `input=` on a nested group and no `<input>` tag. It fails every template, generated or not. It applies only to multi-input parsers; a single-command parser's `input=` is an `allowlist` breach. |

Each failure carries the rule, a message, the sample's name, the 1-based sample line numbers, and the 1-based line of `template.ttp` with its text (when a template line applies). A failure seen in one capture of a multi-input parser's sample also carries `input`, the input's name; its line numbers are that capture's. Failures are sorted: template failures first by template line, then sample failures by sample, line and rule.

```json
{"rule": "uncaptured-digits", "message": "digit-bearing token \"1/0\" is not inside a captured variable",
 "sample": "edge-1", "lines": [1], "template_line": 2, "template_text": "slot 1/0 {{ status }}"}
```

### Template allowlist

The template allowlist is versioned data owned by gottp ([`parser/allowlists/`](../parser/allowlists/)), read with `parser.TemplateAllowlist(version)`. `parser.AllowlistVersions()` lists the versions and `parser.LatestAllowlistVersion()` gives the newest.

| | Allowed |
|---|---|
| Tags | `<template>` (one optional wrapper, with no attributes) and `<group>`. Not `<vars>`, `<lookup>`, `<input>`, `<output>`, `<macro>`, `<extend>`, `<doc>`, or a `<template>` inside a `<template>`. |
| Group attributes | `name`, `void` (empty: `void=""`), `method="table"`, `yang`. Version 3 adds `input="<one declared input>"`, only on a multi-input parser's top-level groups; gate 1's `input-routing` rule enforces where, for every template, so the allowlist doesn't repeat it as a breach. On a single-command parser `input=` stays a breach under version 3, as under 1 and 2. |
| Nesting | At most 3 levels of groups. |
| Indicators | `_start_`, `_end_`, `_exact_`. (Version 1 also lists `_line_`, but gate 1's `ignore-pattern` and `catch-all` rules forbid it everywhere, so version 2 drops it.) |
| Patterns | `DIGIT`, `WORD`, `PHRASE`, `ORPHRASE`, `ROW`, `IP`, `IPV6`, `PREFIX`, `PREFIXV6`, `MAC`, and `re("<regex>")` with the regex quoted inline. |
| Ignoring | `ignore("<literal or separator regex>")`, only in `void` groups (gate 1). |
| Collecting | `joinmatches`, `to_list`. |
| Typing | `to_int`, `to_float`. |
| Header exception (version 2) | `exclude("<literal text>")` on a data-group variable, only when the text is in a line a `void` group of the same template ignores, in at least one sample. |

Everything else is outside it: value rewriting (`replace`, `resub`, `sformat`, `set`, `strip`, ...), every other filter (`contains`, `equal`, ...), macros, `_headers_`.

**No regex alternation.** A generated template can't use `|` in a regex: `|` splits a variable's function chain, so `re("up|down")` is read as `re("up` and `down")`, and the usual escape, a named regex in `<vars>`, is not allowed. Write one regex per template line, or a class that covers the values (`re("[a-z]+")`).

Version 1 is the allowlist as first decided, with no filters. Version 2 adds the header exception and drops `_line_`. Version 3 adds `input=` for [multi-input parsers](#multi-input-parsers) and is otherwise version 2: a single-command template gets the same verdict under either, and a template accepted under version 2 stays strict under it. `<input>` tags stay out. A human-made parser that records no allowlist version is checked against the latest, now 3. A template whose data row also matches the header line gets a fake header record, which gate 1 fails (`double-match`). `exclude("Interface")` on the data row's first variable drops it:

```
<group void="">
Interface              IP-Address      OK? Method Status    Protocol {{ _start_ }}
</group>
<group name="interfaces*">
{{ interface | exclude("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>
```

Prefer a data row the header can't match (a typed pattern such as `IP` or `DIGIT`) and use `exclude` only when there is none. A real data line holding the excluded text (`InterfaceVlan10 ...`) is then matched by nothing, so it is an unmatched line and gate 1 fails: nothing is dropped silently.

**Strictness follows provenance.** For a generated template (`generator` `heuristic`, `model` or `hybrid`, not `human_edited`), leaving the allowlist is a gate 1 failure. For a human-made or human-edited template it is a warning in `Gate1Result.Warnings`, and the template can still pass. The other gate 1 rules apply to every template.

Every allowed feature except `yang` gives the same output in gottp and Python TTP. `test/comparison/allowlist_parity_test.go` holds a case for each feature of every allowlist version and fails when a feature has none.

## Gate 2

`(*parser.Parser).Gate2()` parses every sample with the template (compiled with `Sandbox`) and validates the output against the parser's own `schema.yang`, through the template's `yang=` bindings. It returns a `*parser.Gate2Result`, or `parser.ErrNoSchema` for a parser without a schema. A YANG warning is a failure, the same as a YANG error: gate 2 has no warnings list.

| Rule | Fails when |
|---|---|
| `schema-module` | `schema.yang` doesn't load on its own: a syntax error, an unknown type, an import (a standalone schema imports nothing), or anything but exactly one `module` statement. Gate 2 then validates no sample. |
| `schema-binding` | No group binds to the schema's module with `yang="<module>:<path>"`, a `yang=` names another module, or a data group is neither bound with `yang=` nor inside a bound group (so some output would go unchecked). Void groups make no output and don't count. Only the outermost uncovered group is reported. |
| `yang-error` | The output breaks the schema: a missing mandatory leaf, a value outside its type, a path that names no node. |
| `yang-warning` | YANG validation warns about the output: a field the schema doesn't define, a list entry without its key. |
| `empty-output` | No bound group made a record from the sample (the output is `[{}]`), so nothing in it was checked, and the sample isn't marked `expect_empty`. For a multi-input parser it is judged per input: an input's element of the output has no record and the sample's `expect_empty` doesn't list the input (the failure carries `input`). |
| `expect-empty` | The sample is marked `expect_empty`, but the output has records. For a multi-input parser: an input the sample's `expect_empty` lists has records in its element. |
| `input-group-name` | A multi-input parser's top-level data groups that read different inputs share a name (the first segment of the group's path, without `*`). Void groups don't count. |
| `input-output-shape` | A multi-input parser's output for a sample set isn't one element per input (`results="per_template"`, or an `<input>` tag), so gate 2 can't judge each input's records. |
| `non-finite-number` | The output holds NaN or an infinity (for example `to_float` of `nan`), which JSON can't hold. Python TTP writes `NaN` and `Infinity`, which aren't JSON, so gottp fails loudly instead. This is a gate 2 failure when gate 2 runs, otherwise a gate 1 failure. |

The output is written as Python TTP writes JSON: a float that is a whole number keeps its `.0` (`to_float` of `3` is `3.0`, `to_int` is `3`), other floats are written as Python's `repr` writes them (`1e+20`), and `&`, `<` and `>` are written as they are. Keys are sorted and the output is compact (no spaces). A non-ASCII character is written as a `\uXXXX` escape, as Python's `json.dumps` writes it.

A `yang-error` or `yang-warning` failure carries gottp's validation error (`parser.ValidationError`: severity, message, module, group, YANG path, field, and the sample line and column) and the template line of the bound group. No type from gottp's internal YANG packages appears in the API.

`parser.CheckYANGModule(name, content, loaded)` is the YANG module check the editor's YANG modules section (🧩 Context panel) runs (it was the editor's internal `yangcheck`). It resolves a module against the other loaded ones and returns a `*parser.ValidationError` saying whether the module has a syntax error, imports a module that isn't loaded, or has another problem.

## Compare

`parser.Compare(expected, actual)` compares a sample's output with its approved output, both JSON, and lists each difference with a JSON Pointer (RFC 6901: `""` is the whole output, and `~` and `/` in a key are written `~0` and `~1`), its kind, and the expected and actual values:

```json
{"path": "/0/interface/1/ip", "kind": "changed", "expected": "198.51.100.3", "actual": "198.51.100.2"}
```

`kind` is `changed`, `missing` (only the approved output has the value; no `actual`) or `extra` (only the output has it; no `expected`). Differences come in walk order: object keys sorted, array elements by index. The compare is exact. Key order and whitespace don't matter, but every value does: `1` and `1.0` differ, as do `"1"` and `1`. An approved output that isn't one JSON value, or has a repeated object key, can't be compared and fails loudly.

## Check

`(*parser.Parser).Check()` runs every test case of a parser: for each sample, gate 1, gate 2 when the parser has a schema, and the exact compare with its approved output. It reads only and never writes. A sample's status is:

- `fail`: a check failed, or a parser-level failure fails every sample;
- `unapproved`: the gates passed but the sample has no approved output. It counts as a failure, shown apart from real ones;
- `pass`.

The check passes only when there is at least one sample and every sample passes. Besides gate 1's and gate 2's rules, the check has these:

| Rule | Fails when |
|---|---|
| `no-samples` | The parser has no samples, so nothing shows it works. |
| `schema-missing` | The template binds a group with `yang=`, but the parser has no `schema.yang`. |
| `output-mismatch` | The output differs from the approved output; the failure's `differences` list how. |
| `approved-output` | The approved output isn't one JSON value, or has a repeated object key. |

Parser-level failures (gate 1 template failures, gate 2 `schema-module` and `schema-binding`, `schema-missing`, `no-samples`) are listed once, in the check result's `failures`, and fail every sample.

### Parse

`(*parser.Parser).Parse(name, text, opts)` runs gate 1 and gate 2 on any sample text and returns a `parse` result with the output. It never compares. The name must not be empty. Gate 1's template-level rules (the `exclude` header exception, which looks for the excluded text in lines the samples ignore) are judged over the parser's own samples and the new text together, as `Check` judges them. Only the new sample's own sample failures are kept, so another sample's failure never fails it, and its name may equal a library sample's.

An ad-hoc sample has no manifest entry, so nothing marks it `expect_empty`: output with no record fails gate 2 unless `opts.ExpectEmpty` is set (`gottp parse --expect-empty`).

A multi-input parser parses a set of captures with `(*parser.Parser).ParseInputs(name, inputs, opts)` instead, with `opts.ExpectEmptyInputs` (`gottp parse <parser> --input <name>=<file>... --expect-empty-input <input>`); see [Multi-input parsers](#checking-a-multi-input-parser).

### Failure reports

Every failing sample gets a failure report: enough to reproduce the failure without the parser folder. It holds:

- the parser's identity;
- the sample's name and text, and `expect_empty` when the sample was marked. A multi-input parser's report carries the set in `inputs` (input name to capture text) and the marked inputs in `expect_empty_inputs`;
- the template and the schema;
- the template allowlist version, and the provenance that decides whether an allowlist breach fails or warns: `generator`, `human_edited` and the resulting `strict_allowlist`;
- `context_samples`: the parser's other samples whose lines a template-level gate 1 rule needs. For each `exclude()` text that the sample's own ignored lines don't hold, it carries one sample whose ignored lines do. A sample without the table header needs one to keep the exclude exception. A multi-input parser's context sample is a set (`inputs`, with `input` empty);
- the approved output and the output;
- every failing rule: the parser-level failures first, then the sample's gate 1, gate 2 and compare failures.

Running the report's template and schema again, with a provenance made from the report and the context samples in the parser, on the report's input gives the same failures. A parser with no samples and a parser-level failure gets one report with no sample. An unapproved sample with no failure gets none.

The report carries the sample's text in full, so it holds real device data. Reports are written only by front ends, and only through the sample guard: `guard.ExportFailureReports` is the one way to export them (`gottp test --reports <file>`), and it has no unguarded variant. See [Guarded failure-report export](#guarded-failure-report-export).

## Result format

`parser.CheckResult`, `parser.ParseResult`, `parser.FailureReport`, `library.TestResult` (see [The test runner](#the-test-runner)), `parser.ApproveResult` and `library.StampResult` (see [Approve and stamp](#approve-and-stamp-person-steps)) `guard.Result` (see [The sample guard](#the-sample-guard)) and `guard.AnonymizeResult` (see [The anonymizer](#the-anonymizer)) are the engine's one published result format. Their JSON is the only format for `--format json`, and later for MCP and the WebAssembly bridge. Each document has `kind` (`check`, `parse`, `failure-report`, `test`, `approve`, `stamp`, `guard`, `anonymize` or `bundle`) and `format_version` (`parser.ResultFormatVersion`, now 1).

A result run over a library carries the library's `library_id` (the `id` in `library.yaml`) and `library_digest`, so it says which library state was tested. A check result and every failure report in it carry both, as does a `gottp parse` result and its report (`SetLibrary`). A result of a standalone parser has neither. Both fields are optional, so the format version stays 1. The JSON Schema, versioned with gottp, is [`parser/schemas/result.schema.json`](../parser/schemas/result.schema.json) (`parser.ResultSchema()`). Its `$defs` also describe `parser.Gate1Result`, `parser.Gate2Result` and a difference.

Every failure, of any gate or the compare, is one `parser.Failure`: `rule`, `message`, and when they apply `sample`, `input` (a multi-input parser's capture), `lines`, `template_line`, `template_text`, `validation` (gate 2) and `differences` (`output-mismatch`). Gate 1's failures keep their JSON field names; `validation` and `differences` are new optional fields.

```json
{
  "kind": "check", "format_version": 1,
  "parser": {"path": "example-os/1-2-3-a/show-interfaces-brief", "platform": "Example OS",
             "software_version": "1.2(3)A", "command": "show interfaces brief", "command_stem": "show-interfaces-brief"},
  "passed": false, "allowlist_version": 2, "failures": [], "warnings": [],
  "samples": [
    {"sample": "edge-1", "status": "fail",
     "gate1": {"passed": true, "failures": []},
     "gate2": {"passed": true, "failures": []},
     "compare": {"passed": false, "failures": [{"rule": "output-mismatch", "message": "...", "sample": "edge-1",
       "differences": [{"path": "/0/interface/0/status", "kind": "changed", "expected": "down", "actual": "up"}]}]}},
    {"sample": "edge-2", "status": "unapproved", "unapproved": true,
     "gate1": {"passed": true, "failures": []}, "gate2": {"passed": true, "failures": []}}
  ],
  "reports": [{"kind": "failure-report", "format_version": 1, "sample": "edge-1", "input": "...", "template": "...", "...": "..."}]
}
```

`gate2` is left out when the parser has no schema, or when its schema or template failed (see `failures`). `compare` is left out when the sample is unapproved or the parse failed.

## Schema inferrer

`(*parser.Parser).InferSchema(opts)` is the schema inferrer. It derives a standalone schema for a parser from its template and the output of every sample, writes the template's `yang=` bindings, and returns both files (`schema.yang` and `template.ttp`, as `parser.File` path + bytes, paths relative to the root of the `fs.FS` the parser was loaded from). It writes nothing. It never reads sample values to choose a type: types come from the template, and the samples decide only which leaves are mandatory.

**Names.** The module is `<platform>-<software_version>-<command_stem>` and the namespace `<base>:<platform>:<software_version>:<command_stem>`, each part after the base cleaned by the folder-name rule, so a dot becomes a dash (gottp reads `.` in a `yang=` path as a separator): `Example OS` `17.3.4a` `show interfaces` gives `example-os-17-3-4a-show-interfaces`. `parser.SchemaModuleName` and `parser.SchemaNamespace` give them. The base is `InferOptions.NamespaceBase`: in a library, `(*library.Library).NamespaceBase(p)` reads it from the platform's `platform.yaml`, else `library.yaml`, else `urn:gottp:parser`. The prefix is the module name. `InferOptions.Revision` (`YYYY-MM-DD`) adds a `revision` statement; empty leaves it out. When the parser's existing `schema.yang` differs from the inferred one only in its revision, the existing revision is kept, so re-inferring an unchanged parser leaves the file as it was.

**Structure.** The data sits in one `config false` container named after the command stem, so lists need no key. A [multi-input parser](#schemas-and-bundles-of-a-multi-input-parser)'s container holds every input's top-level groups, never merging two inputs' groups:

| Template | Schema |
|---|---|
| a data group `name="x"` or `name="x*"` | `list x`, with no key; a nested group is a nested list |
| several groups with one name at one place | one list holding all their variables |
| a `void` group | nothing |
| `to_int` | `int64` |
| `to_float` | `decimal64` with `fraction-digits 6` (gottp doesn't enforce fraction digits) |
| `to_list`, or `joinmatches` with `to_int` or `to_float` | a `leaf-list` of that type (`joinmatches` of numbers gives one number, or a list of them) |
| `joinmatches` of text, without `to_list` | `string`: TTP joins the matches into one string with newlines |
| `set(True)` / `set(False)`, `set(<integer>)`, `set(<float>)`, `set(<any other literal>)` | `boolean`, `int64`, `decimal64`, `string`: the literal as TTP outputs it |
| `IP`, `IPV6`, `PREFIX`, `PREFIXV6`, `MAC` (or `re("IP")`, ...) as the variable's only regex, with no function that changes the text | a local typedef (`ipv4-address`, `ipv6-address`, `ipv4-prefix`, `ipv6-prefix`, `mac-address`): a `string` with a `pattern` matching every value gottp's pattern can capture. Only the typedefs used are written. With any other regex as well (`{{ nh \| IP \| WORD }}`, a second pattern, a custom `re`), the variable can capture other values, so it is a `string`. |
| anything else | `string` |

A leaf is `mandatory true` when it is in every record of its group across every sample; otherwise it is optional. A group with no record in any sample still gets its list, every leaf optional. No key, enumeration, range or length is written: they would be guesses from a few samples. Statements are sorted: typedefs by name, then each list's leaves by name, then its child lists by name.

**The binding.** Each outermost data group gets `yang="<module>:<command_stem>/<list>"`, so every data group is bound or inside a bound group, as gate 2 requires. Every other `yang=` (on a nested group or a `void` group) is removed. Only these attributes change: comments, spacing and every other byte of the template are kept. An existing `yang=` keeps its quote character.

**The proof.** The inferrer runs gate 2 with the new template and schema on every sample. A sample marked `expect_empty` adds no record, but must still pass. If any sample fails, it returns no files and a `*parser.InferError` with the gate 2 failures. For example, `to_int` leaves a value it can't convert (`auto`) as text, which fails the `int64` the template claims.

**Fails loudly** (`*parser.InferError`) on what it can't describe: a template that doesn't compile, a parser with no samples, a sample whose parse fails, a data group with no `name`, or one whose name isn't a plain identifier (a path such as `a.b`, a dynamic `{{ name }}`, `**`), a data group inside a `void` group, a data group that captures no variable and has no child group (its list would be empty, which YANG forbids: make it `void`), a group that converts values with the group function `to_int` (as `to_int=`, or in `functions=` or `chain=`: use `to_int` on the variables), `set(None)` (null) or `set(<template variable>)`, `set()` together with another function, a variable that is `to_int` on one line and something else on another, a module or container name that isn't a YANG identifier (it starts with a digit), and output it can't trace to a group or variable (a key a macro added). Writing the same input twice gives the same bytes, and inferring again from the inferred files changes nothing.

## The test runner

`library.Test(fsys, opts)` runs every test case of a library: for each selected parser, `(*parser.Parser).Check()` (gate 1, gate 2 when the parser has a schema, and the exact compare of each sample's output with its approved output). It reads only, through `io/fs.FS`, and never writes. Approving output and stamping a parser are separate steps a person takes.

`library.TestOptions`:

| Field | Meaning |
|---|---|
| `Paths` | What to test, each a library-relative folder: a platform, `<platform>/<software_version>`, or a parser `<platform>/<software_version>/<command_stem>`. Empty tests the whole library. A path that isn't a cleaned library path, names a sample, or isn't a folder of the library is a `*library.PathError`, and nothing runs. |
| `GottpVersion` | The version of the gottp running the tests. A parser whose stamp (`provenance.gottp_version`, the gottp version that last vouched for it) differs, or that has none, is reported as information. Empty compares no stamps. |
| `Parallelism` | How many parsers are checked at once; 0 means `GOMAXPROCS`. It never changes the result. |

A broken library doesn't stop the run. The load problems (for the whole library, whatever the selection) go in `problems`, and every parser that loads is still checked. That includes parsers under a missing or broken `platform.yaml`: each is loaded and checked against its folders, and checked like any other; only whether its manifest's `platform` matches can't be told until `platform.yaml` is fixed. A parser that doesn't load is a problem at its own path, never dropped silently. A folder holding only a broken parser can be selected: it checks nothing, and its problem is reported.

Paths that match no parser that loads check nothing, so `selection_empty` is true and the run fails. A whole-library run is never an empty selection: a library with no parsers passes.

The library is read once, into memory, and `library_digest` is the digest of exactly the bytes the checks read.

The result, `kind: test`:

```json
{
  "kind": "test", "format_version": 1,
  "library_id": "0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10", "library_digest": "sha256:...",
  "gottp_version": "v0.5.0", "paths": [], "selection_empty": false, "passed": false,
  "summary": {"parsers": 2, "parsers_passed": 1, "parsers_failed": 1, "parsers_unapproved": 0, "samples": 3, "samples_passed": 2,
              "samples_failed": 0, "samples_unapproved": 1, "problems": 0, "information": 1},
  "parsers": [{"kind": "check", "format_version": 1, "library_id": "...", "library_digest": "...", "...": "..."}],
  "problems": [],
  "information": [{"kind": "stamp", "parser": "example-os/1-2-3-a/show-arp", "stamp": "v0.4.0", "gottp_version": "v0.5.0",
                   "message": "last stamped by gottp v0.4.0; this is gottp v0.5.0"}]
}
```

- `parsers` holds a check result per selected parser that loaded, sorted by path. `problems` are sorted by path, and `information` by parser. Parsers run in parallel, but the result is the same for the same library.
- `passed` is true when the library has no problem, every checked parser passed (no sample failed and none is unapproved, and no parser is generated and unapproved), and the selection isn't empty.
- An unapproved sample is counted in `samples_unapproved`, apart from `samples_failed`, and fails the run. Its parser counts as failed.
- **A generated parser no person has approved is unapproved, never pass or fail.** `library.ModelMadeUnapproved(manifest)` is true when the template's `provenance.generator` is `heuristic`, `model` or `hybrid` (anything but `human`), `human_edited` isn't true, and `provenance.accepted` is empty (`gottp approve` sets it; saving a generated parser clears it). A heuristic template counts exactly as a model's: every generated save needs a person's approval, and approved outputs from an earlier template never make it pass. The runner marks such a parser's check result `"unapproved": true` with `passed` false, sets every sample's `status` to `unapproved`, and drops its failure reports (there is no failure until a person approved an output); the gates' details stay, as evidence for the person who approves it. It is counted in `parsers_unapproved` (not passed or failed), its samples in `samples_unapproved`, and it fails the run, as an unapproved sample does, so `gottp stamp` refuses it too. `gottp test` shows it as `--   <parser> (unapproved: its template was generated, …)`, the editor's tree as a hollow amber mark, and MCP reports it as `unapproved` (the same function). `gottp check` on the parser alone still gives the gates' verdict.
- `TestOptions.SkipUnapproved` (opt-in; the command line and the editor leave it off) reports such a parser from its manifest alone, without running its template: the same `unapproved` status and counts, each sample `unapproved` with no gate details. A front end that serves the result to the model that wrote the template sets it (the MCP server does), so neither the run's time nor a limit's error says anything of the samples.
- A stamp from a different gottp version, or no stamp, is information and never fails the run. Re-running after a gottp upgrade or a template edit is a normal run.
- The runner checks each parser on its own and never builds schema bundles.

## Approve and stamp (person steps)

Approving output and stamping a parser are **person steps**: a person takes them, from the command line or the editor, and no front end that serves an LLM or another automated caller (the MCP server first of all) may offer them. `library.PersonSteps()` returns (a copy of) every person step (`approve`, `stamp`, `init`, `guard accept`, `anonymize`, `export bundle`, `zip export`, `zip import`, `sample add`, `parser new`), and `library.IsPersonStep` checks one. The engine returns the files these steps write and never writes them itself.

### Approve

`(*parser.Parser).Approve(opts)` approves one sample (`opts.Sample`) or every sample of a parser. For a [multi-input parser](#multi-input-parsers) a sample is a sample set: the gates run on the set, and it gets one approved output. `library.Approve(fsys, id, opts)` does the same for the parser, or the sample, that a library-relative id names; the library must load cleanly.

1. It runs gate 1, and gate 2 when the parser has a schema, on the samples being approved. It never compares, since the output is what's being approved. If any parser-level failure or any of those samples fails, it returns the failures and failure reports, and **no file**. When one sample is approved, only that sample's own failures count; another failing sample doesn't stop it.
2. If the gates pass, each sample's **approved output** is the parse's output written as Python TTP's json formatter writes it (`json.dumps(data, sort_keys=True, indent=4)`): keys sorted, four-space indentation, a whole float kept as `3.0`, characters past U+007E as `\u` escapes, nothing HTML-escaped, and a final newline. It is the same JSON the compare reads, so `gottp test` straight after an approval passes. An `expect_empty` sample gets its (empty) approved output like any other: `[{}]`, laid out the same way.
3. It returns the diff of each approved output against the file there now: `new`, `changed` (with the differences by JSON Pointer, as the compare lists them, and both texts), or `unchanged` (exactly the same bytes, and not written).
4. It returns the manifest with `provenance.gottp_version` set to the approving gottp's version and `provenance.accepted` to the time of approval (RFC 3339, UTC, to the second).
5. When one sample is approved, `gottp_version` is set only if every other sample of the parser passes its full test (gates and compare). Otherwise the old stamp stays, and `stamp_kept` says why (which samples fail or have no approved output). So approving one sample never stamps a parser that stamp would refuse to stamp.

Approve changes nothing else in `provenance`. `generator`, `human_edited`, `allowlist_version`, `created` and `previous` stay as they were: approval vouches for the output, not for who wrote the template, and changing `human_edited` would loosen the template allowlist. When no approved output changes and the stamp's gottp version is already current (or kept), there is nothing to write.

The result is an `approve` document in the result format (`parser.ApproveResult`): the gates' results, the failure reports and the `changes`, each with its `path`, `status`, `differences`, `previous` and new `data`.

**Capture warnings.** The sample guard's field layer and the anonymizer find values through the template's variable names, and a generator (a model, or gottp's heuristic) chose those in a generated template: a host name captured into a variable named `x` is invisible to both. So when the gates pass on a parser whose `provenance.generator` is `heuristic`, `model` or `hybrid`, `library.Approve` also returns `capture_warnings` (`guard.CaptureWarnings`): one `{variable, kind}` entry for each captured variable of the samples being approved whose values the guard's pattern layer flags (an IPv4 or IPv6 address, a MAC, an email address, a secret) or that look like a host name, when the variable has neither a name the field layer recognises (`guard.DefaultSensitive()`) nor a `sensitive:` tag (any tag, `none` included). It names the variable path and the kind, never a value, and never blocks: the person can add a tag, or approve anyway. A person-made parser gets none. A value looks like a host name when any of its whitespace-separated words (trimmed of punctuation) is a single word of letters and digits holding both (`NYCCORE01`, `rtr01`, `SW01`), a name of letters and digits joined by `-`, `.` or `_` with a digit or an underscore in it (`core-rtr1`, `edge_sw2`), or a dotted name, and is not a documentation domain; so `uplink to core-rtr1` warns. A pure number never does, and a word the pattern layer finds whole (an address, a MAC) keeps its own kind. Interface names (`Ethernet1`, `Port-channel1`) warn too: some noise is accepted, since the warning never blocks. `gottp approve` prints them on stderr before `Type yes to approve`, and the editor's approve dialog shows them above the diff. (The result's `warnings` stay gate 1's warnings, as in a check result.)

### Stamp

`library.Stamp(fsys, opts)` re-stamps `provenance.gottp_version` on the selected parsers, single-command and [multi-input](#multi-input-parsers) alike, after a test run over the same selection (`library.Test`, same paths) shows that every test case still passes unchanged. If anything fails (a check, an unapproved sample, a library problem, or paths that match no parser), it refuses and returns no file. Otherwise it returns the manifest of each parser whose stamp differs, with only `gottp_version` changed. `accepted` stays, since no output is newly approved. Parsers already stamped with this version are listed as current. The library is read once, so the manifests written are the ones the run checked. The result is a `stamp` document (`library.StampResult`) holding the test run.

### Manifest edits

Approve and stamp edit `manifest.yaml` with `parser.StampManifest`. It sets only `gottp_version` (and, for approve, `accepted`). Keys keep their order, comments are kept, and a field the manifest doesn't have yet goes in its place in `provenance`'s field order (`generator`, `model_id`, `model_version`, `generator_version`, `gottp_version`, `created`, `accepted`, ...). The file is written again with two-space indentation, so other layout may be normalised: other indentation, blank lines (dropped), flow style, CRLF line endings (written as LF), a byte order mark (dropped) and document markers (`---`, `...`, dropped). A two-space-indented manifest with none of these keeps every other line as it was. A replaced value keeps its quoting style; a new value YAML would read as another type is quoted. The result must load with the strict decoder as the same manifest with the new stamp, or the edit fails loudly.

## Adding a sample

Adding a sample and creating a parser are person steps too: `gottp sample add` and `gottp parser new` (see [The `gottp` command](#the-gottp-command)). As with the other steps, the engine returns the files and writes nothing.

`library.AddSample(fsys, id, req)` (or `(*parser.Parser).AddSample` for a loaded parser) returns three things:

- `samples/<name>.txt`, with the text byte for byte;
- `evidence/<name>-version.txt`, when version evidence is given;
- the manifest with one more `samples` entry.

For a [multi-input parser](#multi-input-parsers) the request is a sample set (`AddSampleRequest.Inputs`, input name to capture, with `Text` nil), and the files are `samples/<name>/<input>.txt`, one per declared input, each byte for byte (CRLF line ends and a byte order mark are kept). Every declared input's capture is required and no other is taken. `ExpectEmptyInputs` lists the inputs whose capture legitimately has nothing to record (written as the entry's `expect_empty` list), and only those captures may be empty or whitespace-only. `VersionSource: input` with `VersionInput` takes the version from the set's own capture of that input: it must be a declared input whose capture holds text, and the software version is the parser's (an empty `SoftwareVersion` is taken to be). `evidence`, `asserted` and `unknown` work as for a single sample. Each capture gets the text checks below.

`parser.AddSampleEntry` edits the manifest the way `StampManifest` does: the other keys keep their order and comments, and the new entry goes before the first sample with a larger name (last when there is none). The evidence file is always named after the sample, never after the file it came from, so a device's host name in that file's name never reaches the library. A sample's name must not identify a device either. `gottp sample add` refuses a name the sample guard flags (an address, a MAC, an email or a dotted host name). It checks a name in its cleaned form too (`rtr1_corp_lab_zz` cleans to `rtr1-corp-lab-zz`). When the name comes from the file's name, it checks that name before cleanup too, since cleanup turns `10.20.30.40` into `10-20-30-40`; the guard flags most dashed forms too (see [Detection](#detection)), but not every one.

It refuses each of these:

- a name that breaks the sample-name rule, ends in `.txt` or is longer than 200 bytes;
- a software version holding a control character, such as a newline;
- a name that clashes with a sample entry, a sample, an approved output or an evidence file;
- text or evidence that isn't UTF-8 or holds NUL;
- empty or whitespace-only text, unless the sample is `expect_empty`;
- `version_source: evidence` without evidence text, or with a software version other than the parser's;
- evidence given with `asserted` or `unknown`;
- `unknown` with a version other than `unknown`;
- `asserted` with the version `unknown`;
- for a multi-input parser: a missing or undeclared capture, one text in place of a set, `expect_empty: true` in place of a list, an undeclared or repeated expect-empty input, and `input` without a declared version input whose capture holds text, or with another software version than the parser's. A single-command parser refuses a set, `version_input` and an expect-empty list.

The library must load cleanly, before the sample is added and with it.

An added sample is unapproved: it has no approved output until a person approves it. Nothing in `provenance` changes, so a generated parser no person approved stays unapproved (`library.ModelMadeUnapproved`).

`library.NewParser(fsys, req)` returns a new parser:

- `manifest.yaml`, with `provenance.generator: human`, `created` and no stamp, acceptance or samples;
- `template.ttp`;
- `platform.yaml`, holding just `platform`, when no platform folder exists for it.

With `Name` and `Inputs` in place of `Command` (`library.NewParserRequest`), it makes a [multi-input parser](#multi-input-parsers): `format_version: 2`, `name`, `command_stem` (the cleaned name, the folder) and `inputs`. `Sample` (optional, a multi-input parser only) adds its first sample set as `AddSample` would, so the manifest lists it and the set's captures are among the files.

The folders come from the identity by the cleanup rule (`library.IDFor`). It refuses each of these:

- a parser that exists, under any spelling of the command that cleans to its folder;
- a platform written differently from its `platform.yaml` (`example os` for `Example OS`);
- a platform, software version or command holding a control character;
- a template that is empty, isn't UTF-8, holds NUL or doesn't compile with `Sandbox`;
- for a multi-input parser: a command as well as a name, fewer than two inputs, an input name that breaks the sample-name rule, an input command with a control character or no letter or digit, two inputs whose commands are one once cleaned, a name that cleans to the cleaned form of one of its own commands (so it can't be taken for that command's single-command parser), and a first sample set `AddSample` would refuse. A template that routes to an undeclared input is not refused here: gate 1's `input-routing` reports it.

`gottp parser new` also refuses a platform, software version, command, multi-input name, input name or first sample set name the sample guard flags as a name, since folders and files are named after them. Each is checked as given and in its cleaned form, so `--name "rtr1 corp lab zz"` and `--command "show ip route 10 1 2 3"` are refused too: the folder would be `rtr1-corp-lab-zz` or `show-ip-route-10-1-2-3`. The software version's cleaned form keeps the guard's version-folder exemption: the address rule is skipped there (so `9 12 4 37` passes), the host-name rule is not. A value holding `/` or `\` is checked element by element, so `show x/rtr1.corp-lab.zz` is refused too. The library must load cleanly with the new parser too, which also refuses a software version that collides with another after cleanup.

Neither command journals its writes. Each writes its new files first and the manifest last, and removes what it wrote when a write fails, but a crash part way (a power cut, a killed process) can leave new files without the manifest that lists them: a sample without its entry, version evidence no sample names, or a parser folder without `manifest.yaml`. The library then doesn't load, and the loader names each such file. Delete them and run the command again.

## The sample guard

The sample guard (package `guard`) runs whenever parser data leaves the machine, and blocks it while it holds unaccepted findings. A **finding** is a value that may identify a real network. The guard reads through `io/fs.FS` and never writes.

`guard.Scan(fsys, opts)` scans a library, or a standalone parser folder, and returns a `guard.Result`. `opts.Paths` selects files or folders (library-relative); empty scans everything. Dotfiles and dot folders are scanned too (by the pattern layer): a stray capture such as `samples/.raw-capture.txt` leaves with a zip or a copy of the folder. Only a `.git` folder is skipped (a file named `.git` is scanned). File and folder names are scanned too (see [Detection](#detection)). A file that isn't UTF-8 text, or holds a NUL byte, is a problem that blocks, since the guard can't read it; a file starting with a UTF-16 byte order mark is decoded and scanned.

### Detection

Two layers find findings:

| Layer | Covers | Finds |
|---|---|---|
| pattern | every file (the template, manifest, schema, samples, version evidence, approved outputs, `*.md` notes, `library.yaml`, `platform.yaml`, dotfiles), `guard.yaml`'s free text, and every file's and folder's name | IPv4 and IPv6 addresses; MACs as `aa:bb:cc:dd:ee:ff` (or net-snmp's `0:1a:2b:3c:4d:5e`), `aa-bb-cc-dd-ee-ff`, `aabb.ccdd.eeff` and Huawei's `00e0-fc12-3456`; email addresses; secret lines; in a sample's text or version evidence, a command-line prompt's device name (`kilo-core-5` of `kilo-core-5#show version`, kind `hostname`; see below); in a name, also a dotted host name (`rtr1.corp-internal.zz`, kind `hostname`) and the dashed forms of an address and a host name (`10-1-2-3`, `2600-1700--5`, `rtr1-corp-lab-zz`; see below) |
| field | samples (through the parser's source map, `(*parser.Parser).Captures`; a [multi-input parser](#the-guard-and-the-anonymizer-over-sample-sets)'s set as one parse, `CaptureInputs`, each finding in its capture's file) and approved outputs (by object key); and, for the values it flags there, the parser's other files (see below) | the values of sensitive variables, and their copies in the parser's template, schema, manifest, notes and version evidence |

In a JSON file the pattern layer scans each string and object key, decoded; the finding's line and column are where the string, number or key starts, and `pointer` names it. A pointer part that holds a flagged value (an address used as a key) is masked.

A candidate that isn't an address where it stands doesn't hide one inside it: `ID:2600::1` and `Gi0/0:2600::1` flag `2600::1`, `be:02:00:00:aa:bb:cc` flags `02:00:00:aa:bb:cc`, and a trailing `:` (`from 2600::5: icmp_seq=1`) is not part of the address. An IPv6 candidate is not an address where it stands when a hex digit or `.` comes before it, or a hex digit, `:` or `.` and a digit after it; another letter may touch it (`ip2600::1`, `2600::1via`). When no window inside a rejected candidate gives a value the guard reports, the candidate itself is reported, even in a range the guard never flags: those ranges apply only to a value that stands on its own. So `Tu0/64:ff9b::a01:203` flags `64:ff9b::a01:203` (the multicast-looking `ff9b::a01:203` doesn't hide it), and `00:1b:2b:3c:4d:5e:10`, `001a.2b3c.4d5e.1` and a Cisco DHCP client id (`0100.1a2b.3c4d.5e`) are flagged as MACs. A Huawei-style MAC is found only where it stands on its own, since a run of dashed groups of four is most likely a UUID.

**File and folder names.** The pattern layer runs over every segment of each file's path, the file name without its extension. A finding there is against the path (the file's, or the folder's), with `line` and `column` 0, and the value is masked wherever the guard shows the path (`notes/core-10******.txt`): in that finding, in every other finding of the file and in problems. Rename the file, or accept the value with scope `parser` or `library` (a file scope would write the value into `guard.yaml`'s `scope`, where the guard flags it).

**Dashed forms in names.** The names cleanup rule turns `10.1.2.3` into `10-1-2-3` and `rtr1.corp-lab.zz` into `rtr1-corp-lab-zz`, so in file and folder names (never in file contents) the pattern layer also reads each run of letters, digits and dashes as dash-separated labels and flags:

- *an IPv4 address* (kind `ipv4`): four labels in a row of 1 to 3 digits, each 0 to 255. A label of 1 to 4 digits right before them makes them part of a longer run of numbers (a version), not an address; so does one right after them, except a prefix length (0 to 32: `10-1-2-0-24`, `capture-10-1-2-3-22`) or a mask (four more such labels: `10-1-2-3-255-255-255-0`), which still make the four an address. A label of 5 digits or more on either side (a date or a serial: `10-1-2-3-20261203`) is a separate token. Left out: the addresses the guard never flags (documentation ranges, masks, loopback, link-local, multicast), those whose first number is 0 (no host address starts with 0; an interface path such as `optics-0-0-0-10` does), and those that read as a Junos interface: right after an interface type (`ge`, `xe`, `et`, `fe`, `lt`, `gr`, `mt`, `vt`, `pd`, `ms`, `sp`, `rlsq`), with a first number of at most 15, and ending the run (`ge-1-0-0-0` is `ge-1/0/0.0`). `pe`, `at` and `so` are Junos types too, but also a router's role and common words, so `pe-10-1-2-3` is flagged; so are `ip-10-1-2-3`, `ge-100-1-2-3` and `xe-10-1-2-3-up`. A five-part number whose last part is 0 to 32 (`1-10-1-2-3`) reads as an address with a prefix length and is flagged.
- *an IPv6 address* (kind `ipv6`), its colons written as dashes: a stretch of groups of 1 to 4 hex digits that is a full address (eight groups, one with a decimal digit, and one with a hex letter or two of 4 characters: `fd12-3456-789a-1-0-0-0-5`; not `10-1-2-3-255-255-255-0`; in a stretch of nine groups or more, the first window of eight from an allocated first group, as listed below, else the first window of eight: `2600-1700-ab12-cd34-ef56-1234-5678-9abc` of `2600-1700-ab12-cd34-ef56-1234-5678-9abc-64` or `be-2600-1700-ab12-cd34-ef56-1234-5678-9abc`), a compressed one with its `::` written `--` (it parses, has two groups or more, one of them 3 or 4 characters with a decimal digit: `2600-1700--5`, `2600--1-0`; not `cafe--babe` or `a1--b2`), or a compressed one whose `::` the cleanup rule collapsed into one dash (`2600:1700:ab::5` as typed in `show ipv6 neighbor 2600:1700:ab::5` becomes `2600-1700-ab-5`): four to seven groups to the stretch's end, from a first group in the space the registries allocate from or in unique-local space (`2001`, `2003`, `24xx`, `26xx`, `28xx`, `2axx`, `2cxx`, `fcxx`, `fdxx`), with a hex letter among them, so a date (`2026-12-03-1405`, `show-ver-2024-12-03-a`, `capture-2025-01-02-dc1`, `2024-dec-15-1`), a model number (`3850-01-02-ab`) or a run of numbers (`2600-1700-12-34`) isn't one. A year of 2001 or 2003 starting a date with a hex letter in it (`2003-12-03-a`) is still flagged; accept it or rename the file. Left out: the addresses the guard never flags (`2001-db8--1`, `fe80--1`, `ff02--1`; a collapsed one's range is judged with the `::` at its end). An IPv4 address or MAC inside a dashed IPv6 address is part of it, not a finding of its own. A collapsed form with fewer than four groups (`2600:1::5` becomes `2600-1-5`) can't be told from a version or a date, and isn't flagged.
- *a host name* (kind `hostname`): three labels or more in a row (any window of the run, so a host name inside a longer name is found: `show-ver-rtr1-corp-lab-zz`, `rtr1-corp-lab-zz-2026-12-03`) that look like a dotted host name with its dots replaced: no label of the window is a command's verb (`show`, `sh`, `display`, `disp`, `get`), and either its last label is one that only a domain ends in (`com`, `org`, `edu`, `gov`, `mil`, `arpa`, `intranet`, `localdomain`: `fw-dmz-corp-com`), or its first label is device-style (letters, then a digit: `rtr1`, `sw01`) and its last label is a common domain suffix (`com`, `net`, `org`, `edu`, `gov`, `mil`, `int`, `arpa`, `local`, `lan`, `corp`, `home`, `internal`, `intranet`, `localdomain`: `sw01-lab-internal`) or, with four labels or more, a country code (`rtr1-corp-lab-zz`). Country codes are the two-letter country-code top-level domains less those that are also common words or abbreviations in command and sample names (`be`, `ge`, `et`, `in`, `is`, `no`, `us`, `me`, `tv`, ...; the list is `shortWords` in `guard/pattern.go`), plus `zz`, the fixtures' invented one; `ok`, `up` and `rx` are no country codes, so `n9k-arp-entries-ok` isn't flagged. The longest window from the leftmost label is reported, as it stands. A window that is a documentation domain with its dots replaced (`rtr1-corp-example-com`) is left out.

The finding's value is the dashed form as it stands in the name; accept it as it is (`--value 10-1-2-3 --kind ipv4`). A parser's software version folder (the folder right above a parser folder) is left out of the address rules (IPv4 and IPv6) only: it is named from the manifest's `software_version`, which the guard scans in its own, dotted form, and a four-part version such as `9.12.4.37` would otherwise flag its folder `9-12-4-37`. The host-name rule applies to it, and both rules apply to the platform and command folders. Names that look like neither are missed: a host name whose first label has no digit and whose last label is no domain (`core-rtr-01-corp-zz`).

The IPv6 rule flags none of the 6,077 distinct file and folder names in this repository (`ttp-original` excluded). The rule was measured on 288 ordinary Cisco, Juniper, Arista and Huawei show commands (cleaned, as folder or sample names), every file and folder name in this repository (7,080, test fixtures and `editor/testdata/example-library` included, `ttp-original` not) and 73 plausible sample names (device models with versions, dates and times, interface names, and words such as `n9k-arp-entries-ok` and `mx960-bfd-sessions-up`). Of the commands it flags one, `show-ip-route-10-0-0-0`, whose command holds the address `10.0.0.0`, which the guard flags in the command too; it flags no repository name and no sample name in the set. Some command stems and sample names are still flagged: a command naming a public address (`show-ip-route-10-0-0-0`), a four-part version in a sample's name (`show-version-9-16-3-23`, `8-10-185-0`) and a five-part number ending in 0 to 32 (`1-10-1-2-3`). Accept such a finding, or rename the file; four-part versions are why the software version folder is left out of the address rule.

**Prompts' device names.** A line of a sample's text or version evidence (by where the file is: a `samples` or `evidence` folder, or a multi-input parser's capture) that starts with a device's command-line prompt names the device it was captured on, though no template captures it: `kilo-core-5#show version`, `kilo-core-5(config-if)#`, `RP/0/RSP0/CPU0:kilo-core-5#`, `ops@kilo-core-5> show`, `A:kilo-core-5#`, `<kilo-core-5>display version`, `[~kilo-core-5]`. The guard flags that name as a `hostname` (layer `pattern`), the names the anonymizer and `guard.ScanValues` take (`guard.PromptHosts`, anonymizer rules version 2): a command word must follow the prompt, or the prompt end the line with a digit in the name; a device's default name (`Router`, `Switch`, `HUAWEI`), a configuration-mode word, an interface name, a documentation name, a name of fewer than four characters and an XML element (`<command>show version</command>`) are left out. When only a dotted name's label prefixes are taken, the first of them is flagged. So a plain export, `gottp guard` and plain `gottp mcp` block it until it is accepted (`--value kilo-core-5 --kind hostname`), as `--anonymize` replaces it. A failure report's `input`, `inputs` and context samples are read the same way (`gottp test --format json` and `--reports`), each finding scoped to the sample the text came from.

**Secret lines** use Netconan's password and SNMP community rules (themselves from RANCID), ported to Go's RE2. Their notices are in [`guard/NOTICE`](../guard/NOTICE), with Netconan's licence in [`guard/LICENSE-netconan`](../guard/LICENSE-netconan). Every rule ported: lookbehinds became consumed, non-capturing prefixes, the always-true lookahead of `isis password` was dropped, and the `set community` rule's lookahead became a check of the text after the value. Netconan's reserved-word list (config keywords it never replaces) is not ported, so a keyword in a secret's place is flagged; accept it. In a parser's `template.ttp` (and a failure report's `template`, and the `template` beside a `parser` in a printed document such as an MCP `read_parser` reply), a placeholder's variable name, its filters and functions, and its `|` (`{{ password }}`, `{{ password | WORD }}`, `{{password|re("\\S+")}}`, `{{ x | default("") }}`) are template syntax, never a secret, and a value holding `{{` is a template variable. Literal text in a template is scanned: a value beside a placeholder (`password s3cr3tP4ss {{ x }}`); a `default(...)` or `set(...)` literal read as the variable's value (`password {{ x | default("hunter2") }}` and `password {{ x | set(hunter2) }}` are flagged; `{{ password | set(password) }}`, naming the variable itself, is not; the first literal of every placeholder is read in one view of the line, later ones each with the 256 bytes on each side of their placeholder); each literal argument of a placeholder's functions on its own (`{{ x | set("enable secret hunter2") }}`); and each `|`-separated part of a placeholder outside its functions' parentheses, and any quoted string there, but not the variable's name (`{{ x | password hunter2 }}`, `{{ x | "enable secret hunter2" }}`, a macro's `"{{ enable secret hunter2 }}"`). In a `re(...)` argument a value that is only regex syntax is the pattern, not a secret: it must be made entirely of class escapes (`\S`, `\s`, `\d`, `\D`, `\w`, `\W`, `\b`, `\B`, with their backslashes doubled or not), character classes of those (`[^ ]`, `[^\s]`), `.`, quantifiers (`+`, `*`, `?`, `{n,m}`) and anchors (`^`, `$`), and hold at least one that isn't an anchor; `re("password !@#%^&*")` and `re("password [A-Za-z0-9]+")` are flagged (accept them if they are patterns). Anywhere else (`enable secret hunter2{{x` or `password {{ password | WORD }}` in a sample) `{{` is text like any other. Every rule group runs, so every secret on a line is found (Netconan stops at the first group that matches); a rule that only says the line holds a secret reports the whole match, unless another rule found a value inside it, and such whole matches that overlap on a line are one finding. In the parser's own `schema.yang` (at `<parser>/schema.yang`, a failure report's `schema`, and the `schema` beside a `parser` in a printed document such as an MCP `read_parser` reply), YANG statements are syntax: a statement's keyword and its one argument (`key name;`, `leaf secret {`, `leaf-list key-string`, `typedef secret`, `type secret;`) are not a secret line. A keyword is YANG's, or an extension's `prefix:name` whose prefix the module declares (its `prefix`, an `import`'s or a `belongs-to`'s); `password: hunter2` or `password:hunter2` is not a statement. Text a person wrote in the schema is still scanned on its own: every string (`description`, `reference`, `pattern`, `key "…"`; `key hunter2;` inside a multi-line `description` is flagged), strings joined by `+` on one line also read as one (`"enable secret " + "hunter2"`; strings joined across a line break are read apart, except a `default`'s), and comment; a leaf's, leaf-list's, typedef's, `refine`'s or `deviate`'s `default` (whole, over `+` and line breaks), read as `<name>: <value>`, so a secret-named leaf's default (`leaf secret { type string; default "hunter2"; }`) is flagged unless the leaf's type is a built-in number, `boolean`, `enumeration`, `bits` or `identityref` type and the default is a value of it (an integer or decimal, `true` or `false`, one of the type's `enum` names, a set of its `bit` names, a declared identity or an imported prefix's) — `leaf password { type uint32; default "hunter2"; }` is flagged; and any statement that isn't YANG (an unknown keyword, or more than one unquoted argument), whose lines are read as plain text. A `key` line in any other file is a secret line. A finding's `rule` names the rule (`secret-<n>`).

The guard adds rules of its own (`guard-secret-<n>`), case-insensitive: `password`, `passwd`, `secret`, `community`, `key`, `psk` or `token` followed by `:` or `=` and a value (`Password: hunter2`, `"psk": "…"`, `snmp_community=…`). The name may go on after the keyword (`"password_hash": …`), and the keyword may end a longer name after `_` or `-` or as a camelCase word (`api_token=…`, `"snmpCommunity": …`, `"md5Key": …`), but not inside a word (`monkey: banana` passes). Also `password` or `passwd` in any case before its value, as Netconan's rule reads it in lower case (`PASSWORD hunter2`); a bearer token (`Authorization: Bearer …`); and a PEM private key's first line (`-----BEGIN RSA PRIVATE KEY-----`), which says the lines after it are a key.

**Sensitive variables.** A variable is sensitive when the manifest's `sensitive:` map tags it (see [`manifest.yaml`](#manifestyaml)), or else when its name (any case) is on the default list (`guard.DefaultSensitive()`):

| Kind | Default names |
|---|---|
| `hostname` | `hostname`, `host`, `host_name`, `device`, `device_name`, `sysname`, `system_name`, `router_name`, `switch_name` |
| `domain` | `domain`, `domain_name`, `fqdn` |
| `serial` | `serial`, `sn`, `serial_number`, `serial_no`, `serialnum`, `chassis_serial` |
| `username` | `user`, `username`, `user_name`, `login` |
| `description` | `description`, `desc`, `descr` |
| `asn` | `asn`, `as_number`, `local_as`, `remote_as`, `peer_as`, `neighbor_as`, `local_asn`, `remote_asn`, `peer_asn`, `bgp_as` |
| `email` | `email`, `mail` |
| `secret` | `password`, `passwd`, `secret`, `community`, `psk`, `pre_shared_key` |

`none` in the manifest removes a default tag. In an approved output, a value's variable path is its object keys with array indexes left out (`/0/interfaces/1/description` is `interfaces.description`). Free-text descriptions are a kind of their own, `description`.

**Sample values in the parser's other files.** A value the field layer flags in a parser's samples or approved outputs (a `sensitive:` tag's value, or a default-named variable's) is looked for in the parser's other files: its `template.ttp` (a value typed into its literal text, a `<doc>`), `schema.yang`, `manifest.yaml`, notes and version evidence, everything in its folder but its samples, approved outputs and `guard.yaml`. A copy counts as the anonymizer's leftover check counts one (`guard.HoldsCopy`): in any case, standing on its own, or glued to other letters or digits for a host name, domain, email, secret or host-shaped value (`kilo-core-5x`). Only values that stand for something are looked for: a host name, domain, email, secret, serial or host-shaped value of four characters or more, an AS number of four digits or more right after `AS` or a BGP keyword, and an address or MAC; a description's or username's ordinary words, short or all-digit values, and a device's default name (`Router`, `Switch`, `HUAWEI`, `localhost`: the names the prompt rule leaves out) are not. Each file is read once for all the values. Not searched: other parsers' files (a copy in another parser's template is found only by that parser's own samples), and the library's own files (`library.yaml`, a platform's `platform.yaml`, a README outside a parser folder). Each copy is a finding of the value's kind, layer `field`, with the sample's variable, at the copy (in a JSON file, at its string, with `pointer`). It is accepted by an acceptance of the value, as the sample holds it or as the copy is written, whose scope covers the file the copy is in: accept it for that file (`template.ttp`), or for the parser, or the library. An acceptance scoped to the sample alone doesn't cover the template. The values come from all the parser's samples, whichever files are selected, so a scan of the template alone (an export of it) finds them too. The same check runs over the files a schema bundle exports from a parser (`guard.CheckFiles`: its template and submodule), and over the `template` and `schema` a failure report carries (for the values in the report and in its parser's samples).

A group with a dynamic path (`name="devices.{{ hostname }}"`) puts captured values into object keys. Such a key (one that isn't a name the template writes) is checked as the value of its variable (`devices.hostname`), told from the group paths; when more than one variable could have made it, it is flagged as a `secret`, the strictest kind. In variable paths these keys read as `{{ hostname }}` (or `{{ ? }}`), never as the value.

**Never flagged** (both layers):

- documentation ranges: `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`, `2001:db8::/32`, `3fff::/20`; the MAC block `00-00-5E-00-53-xx`; `example.com`, `example.net`, `example.org` and their subdomains, and names under `.example`, `.test`, `.invalid` and `.localhost` (emails, and the values of `hostname` and `domain` variables); AS numbers 64496–64511 and 65536–65551;
- loopback (`127.0.0.0/8`, `::1`), and `0.0.0.0` and `::`;
- masks and wildcard masks: an IPv4 address whose bits change between 1 and 0 at most once (`255.255.255.0`, `0.0.0.255`), as Netconan reads them;
- link-local (`169.254.0.0/16`, `fe80::/10`);
- multicast (`224.0.0.0/4`, `ff00::/8`, a MAC with the group bit set, broadcast), and the all-zero MAC.

Their near misses are flagged: `192.0.3.1`, `2001:db9::1`, `169.253.0.1`, `255.0.255.0`.

Netconan's reserved-word list (about 5,600 config keywords it never treats as a secret) is not ported: it only cuts false positives, and a person can accept those.

**Not detected:** host names in file text (only the field layer's `hostname` and `domain` variables and their copies in the parser's other files, prompts in samples and version evidence, and file and folder names find them), MACs in other notations (`001a2b3c4d5e` with no separators), and secrets in a form none of the rules knows.

### Findings and results

A finding carries `file`, `line`, `column` (1-based, in bytes; both 0 for a value in a file's or folder's name), `pointer` (in a JSON file), `kind`, `layer`, `rule` (a secret) or `variable` (the field layer), and `preview`: the value masked, never the value itself. A preview keeps at most three of the first characters of a value longer than four characters and replaces the rest with `*`, so its length shows (`guard.Preview`). A secret's preview is a fixed mask, `••••••••` (`guard.SecretMask`), with neither its length nor any character (`guard.PreviewKind`). `Finding` prints through `fmt` (`%v`, `%+v`, `%#v`) without its value.

The result, `kind: guard`:

```json
{
  "kind": "guard", "format_version": 1,
  "library_id": "0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10", "library_digest": "sha256:...",
  "paths": [], "passed": false, "files": 12, "accepted": 3,
  "findings": [{"file": "example-os/1-2-3-a/show-interfaces/samples/edge-1.txt", "line": 4, "column": 9,
                "kind": "serial", "layer": "field", "variable": "interfaces.serial", "preview": "FO********"}],
  "problems": []
}
```

`passed` is true when there is no finding and no problem. A **problem** is something the guard couldn't check, and it blocks too: a parser that doesn't load or whose template can't parse a sample (so its field layer can't run), a file that isn't UTF-8 text or holds NUL, an approved output that isn't JSON (scanned as text), a broken `guard.yaml`, or one in the wrong place. A problem's message masks the values it quotes (`"cor*********"`). When a template can't parse a sample (or a failure report's input), the problem names the file (or the report's pointer) and says the template couldn't read it, so the guard can't check it by variable; it never quotes the engine's error, which can quote the sample (a macro's `fail(...)` message, for one). This holds in every consumer: `gottp guard`, the editor and MCP.

### `guard.yaml`: accepted findings

A person accepts a finding in `guard.yaml`, at the library root (for the whole library) or in a parser folder (for that parser). The guard never runs on load, local display or local parsing.

```yaml
format_version: 1
accepted:
  - value: 10.0.3.7
    kind: ipv4
    scope: samples/edge-1.txt
    reason: Lab address, published on purpose.
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
```

| Field | Meaning |
|---|---|
| `value` | The literal value. It is stored as it is: a person accepting it has declared it safe to publish, and the guard compares values exactly. |
| `kind` | The finding's kind, or `anonymized`: a fake value the anonymizer produced, accepted whatever kind a finding of it has. |
| `scope` | `library` (only at the library root): anywhere in the library. `parser` (only in a parser folder): anywhere in that parser. Otherwise one file, relative to the folder holding the `guard.yaml`. |
| `reason` | Why it is safe. |
| `accepted_by`, `accepted_at` | Who accepted it (a person, never an LLM) and when (RFC 3339). |

**`guard.yaml` is published with the library.** It holds every accepted value as it is, and names the person who accepted each one (`accepted_by`, which `gottp guard accept` takes from `git config user.name` unless `--by` is given). Write a reason and a name you are happy to publish. The guard scans `guard.yaml` too, all but the accepted values: an address, email or secret in a `reason` or `accepted_by` is a finding no acceptance covers, so a reason may need rewording if it trips the guard (`default password: none` reads as a secret line; write `no default password set`).

Matching is exact: an acceptance covers the value as written, so a MAC or IPv6 address in another case (`02:00:00:AA:BB:CC` and `02:00:00:aa:bb:cc`) needs its own.

An acceptance unblocks a finding of its value and kind only within its scope: a file-scoped one doesn't cover the same value in another sample, and a parser's doesn't cover another parser. `guard.Accept(fsys, req)` returns the new `guard.yaml` for its caller to write, with entries sorted by scope, kind and value, so the same entries always give the same bytes; it refuses a scope, kind and value already there. `guard.ParseFile` decodes the file strictly.

### Guarded failure-report export

`guard.ExportFailureReports(fsys, name, reports)` is the only way to export failure reports. It writes the reports as an indented JSON array and scans it: the pattern layer over the whole file, and the field layer over each report's input and context samples (through its template; a template that can't parse them is a problem that blocks) and its approved output and output. The values the field layer flags in the report, and in its parser's samples in the library, are looked for in the report's `template` and `schema` too, as in the parser's own files (see [Detection](#detection)); a copy there is accepted by an acceptance covering `template.ttp` or `schema.yang`. A command-line prompt's device name in the report's `input`, `inputs` or context samples is a `hostname` finding, as in a sample (see [Detection](#detection)), accepted for the sample it came from. A finding is accepted by an acceptance of the library, of the report's parser, or of a file of that parser whose text the report carries (its sample, approved output, template, schema or context samples). When the guard blocks it returns no file and a `*guard.Blocked` error holding the result.

### Guarded command output

`guard.CheckOutput(fsys, name, data)` runs the guard over a JSON document about to leave the machine: the exact bytes a command prints with `--format json`. The pattern layer scans every string and key. Each failure report in it (an object whose `kind` is `failure-report`) is scoped and checked by variable as an export is. A value elsewhere (a problem message quoting a manifest, a compare failure, an approval's new approved output) is accepted by an acceptance of the library, of the parser the enclosing result names (any of its files), or of the file an enclosing object's `path` names (a problem, a change). It blocks with a `*guard.Blocked` error, and returns an error when the data isn't JSON.

`gottp test`, `gottp parse`, `gottp approve` and `gottp stamp` print their `--format json` results through it: on a block the guard's result (masked) is printed in their place and they exit 3. The command line can't print a value that can hold a failure report any other way: its JSON printer checks every value's type and refuses one that can.

## The anonymizer

The anonymizer (package `guard`) replaces findings in samples, version evidence and approved outputs with consistent, same-shaped fake values, and proves the parser still produces the same output. It is a person step (`anonymize` in `library.PersonSteps()`): never offered over MCP. It reads through `io/fs.FS` and never writes.

`guard.Anonymize(fsys, opts)` anonymizes the samples `opts.Paths` selects (files or folders, library-relative; a sample is selected when its `samples/<name>.txt` is, and a [multi-input parser](#the-guard-and-the-anonymizer-over-sample-sets)'s set, which is anonymized whole, when its folder or any of its captures is; empty selects every sample), with the library's key `opts.Key`. `opts.By` and `opts.At` (RFC 3339) are recorded with the fakes in `guard.yaml`. It finds what to replace as the guard does, by pattern and by sensitive variable, in each selected sample, its version evidence and its approved output. A value every finding of which an acceptance covers is kept (counted as `kept`).

**Where a value is replaced.** Each value is replaced where the guard found it: at its line and column in a sample or version evidence (even glued to a word, as in `ip10.0.3.77`, which the guard flags), and in an approved output at the JSON Pointer the guard flagged. A value of four or more characters that isn't all digits (an address, a host name) is also replaced wherever else it stands on its own in those files (not where a letter or digit is glued to it), **in any case**: a copy in another case gets the fake in the copy's case pattern, all upper case, all lower case or title case (the first letter upper, the rest lower), and otherwise the fake as it is. So `CORE-RTR1` next to a replaced `core-rtr1` becomes the fake in capitals, and `vrf management` next to a replaced description `Management` becomes `vrf` and the fake in lower case. A glued copy (`core-rtr1x`) is left as it is: for a host name, domain, email or secret, and for a value of any kind **shaped like a host name** (letters and digits joined by `-`, `.` or `_`, with a digit, such as a description `core-rtr1`), the self-check refuses it as a `leftover` (below); any other username's or description's glued copy is allowed, since those are often everyday words (`admin` inside `administratively`, `Management` in `managements`). **Host-shaped words of a description or username are values of their own**: each word of one shaped like a host name (`core-rtr1` in `uplink to core-rtr1`) is replaced like a host name wherever it stands on its own, so its copy in the version evidence gets the same fake, unless it is already a value or accepted. Some extra replacements (an interface name such as `Port-channel1` in a description) are accepted. A shorter or all-digit value (an AS number `7`) is replaced only where it was found, so in `neighbor alpha remote-as 7 mtu 7 port Gi0/7` only the AS number changes. At each place the longest value wins. **Label prefixes and prompts are values too**, here as under `gottp mcp --anonymize` (one set of rules): the bare label prefixes of a fully-qualified host name (`core-rtr1` of `core-rtr1.corp-example.net`, `guard.HostLabels`) and the device names in the command-line prompts of the samples and version evidence (`core-rtr1` of `core-rtr1#show version`, `guard.PromptHosts`) are host name values, replaced wherever they stand on their own, unless a `guard.yaml` accepts them for the file (see [Known limits of `--anonymize`](#known-limits-of---anonymize) for which labels and prompts are taken). `guard.AnonymizeOptions.Values` adds a caller's values (with the file each was found in), as MCP does for the prompts of generated, unapproved parsers' samples (`guard.PromptValues`); a value a `guard.yaml` accepts for its file is left out. The by-value search, the `leftover` check on rewritten files and the search for fakes to accept in `guard.yaml` index the run's values once and read each text once ([#550](https://github.com/roc-ops/gottp/issues/550)), so a run takes time about in line with the size of what it rewrites, not values × strings.

**Already-anonymized samples.** With no paths, an already-anonymized sample is skipped and listed in `skipped`; so is one selected through a named folder that also selects samples still to anonymize. A path named explicitly that selects only already-anonymized samples is a refusal (`already-anonymized`). If nothing is left to anonymize, that is a `selection` refusal that says how many samples were skipped.

**What it never rewrites:** templates, schemas, manifests (beyond marking the samples), `library.yaml`, `platform.yaml` and notes. Findings there must be fixed by hand or accepted. Under `gottp anonymize` (and the editor's **Anonymize**), a value it replaces that still stands in such a file of the parser is a refusal (below), so the template can't keep a real value the samples no longer hold.

### Rules

Every fake comes from one keyed HMAC-SHA-256 over the value (`guard.Anonymizer`, standard library only), so the same value gives the same fake in every file, parser and run with the same key. `guard.AnonymizerRulesVersion` (2) names these rules.

**Rules version 2** maps a small class of AS numbers with no fixed point (below), keeps a secret that isn't all hex from getting an all-hex fake (the `secret` row), and the anonymizer, `guard.ScanValues` and the leftover and final checks find more copies: a fully-qualified name's bare label, a prompt's device name, and an AS number after `AS` or a BGP keyword. **A sample anonymized under rules version 1 may now be withheld** under `gottp mcp --anonymize`, for a copy version 1 left behind (a bare host label or a prompt's device name in its version evidence, say). The anonymizer never anonymizes a sample twice, so a person fixes it by hand (and `gottp anonymize --dry-run` shows where), or removes the sample's `anonymized` mark and `anonymizer_rules_version` and anonymizes it again from the original.

**A fake equal to its value is refused.** Every rule is one-to-one under a key, so two values of one kind never share a fake (a secret and a host name of different text can, across runs; within a run that is a `collision`), even when they are anonymized in separate runs (two parsers served apart by `gottp mcp --anonymize`). When the key makes a value's fake the value itself, the anonymizer refuses the value (`unchanged`, below) rather than pick another fake: any other fake is some other value's. That happens only for very short values (a one- or two-character word, about one in 26 or 676) and practically never for a host name. For an AS number in a class of at most 16384 numbers (a one- to four-digit number, or the five-digit 16-bit private block), the keyed permutation has no fixed point instead: its fixed points are moved among themselves, each to the next, and a single fixed point is swapped with the smallest other number of its class, so the mapping stays one-to-one and no such AS number is refused.

| Kind | Rule |
|---|---|
| `ipv4` | Prefix-preserving, octet by octet: each octet goes through a keyed permutation of the octets of its width class, chosen by the octets before it. The classes are `0`–`99` (one or two digits, so a one-digit octet may become two digits and back, and an address rarely maps to itself) and `100`–`255`. A zero-padded octet keeps its width (`007` stays three digits). Private stays private: `10/8` keeps `10`, `172.16/12`, `192.168/16` and `100.64/10` keep their first octet and a second octet inside the block; an address outside them stays outside (the first octets `10`, `100`, `127`, `169`, `172`, `192`, `0` and `224`–`255` are kept, and a public first octet maps to another). Addresses the guard never flags (documentation ranges, masks, loopback and so on) are left alone. |
| `ipv6` | Moved into `2001:db8::/32`. The low 96 bits are prefix-preserving, bit by bit, within the address's original `/32`. Written in the original's notation: compressed when the original is (or holds an embedded IPv4 address), else as eight groups, a four-digit group keeping its leading zeros. Upper case is kept. Notations of one address (`fd12:3456::1`, `fd12:3456:0:0:0:0:0:1`) are one value, with one fake address. |
| `mac` | The notation, each group's width and the case are kept; the bytes come from the key and the MAC's own bytes (so `02:1a:…`, `02-1A-…` and `021a.…` get the same bytes), with the locally administered bit set and the group bit clear. In net-snmp's notation (one-digit groups), a one-digit group gets a byte under 16 and a two-digit group a byte of 16 or more, so no group gets a leading zero. |
| `hostname`, `domain`, `username`, `serial`, `description` | Each letter or digit is replaced by one of its class (lower case, upper case, digit); everything else is kept. Each run of letters and digits (a dot- or dash-separated label, or a word) is mapped on its own, character by character through keyed permutations chosen by the characters before it, so the mapping is one-to-one and a shared label gets one fake (`core-rtr1` and `core-sw2` keep a shared `core`). The rule goes by the value's shape, not its kind, so a name gets the same fake as a host name, a description or a serial, and inside a longer description. In a dotted name, the last label is kept only when it is a well-known top-level domain (`guard.KeptTLDs()`): `com`, `net`, `org`, `edu`, `gov`, `mil`, `int`, `arpa`, the two-letter country codes (ISO 3166-1, with `ac`, `eu`, `su` and `uk`), and `example`, `test`, `invalid` and `localhost`. Any other last label (`.internal`, `.local`, `.lan`, a company or city name) is mapped like any other label. An address, MAC or email inside the value gets its own kind's fake; one the guard never flags is kept. |
| `email` | The local part as a username, the domain as a domain (a well-known top-level domain kept). Documentation domains are left alone. |
| `secret` | The same character-class rule, so the length and format are kept, but no top-level domain is kept. An all-hex secret stays hex (each letter maps within `a`–`f` or `A`–`F`), and any other secret never gets an all-hex fake: when the rule would give one (only for a secret of letters and digits alone, such as `h` → `c`), the rule is applied again to that fake until it isn't all hex. So an all-hex secret and any other secret never share a fake, in any run, and secrets stay one-to-one under a key (rules version 2). A crypt hash keeps its format id (`$1$`, `$9$`). Digits in another script take the hex rule. A letter outside ASCII is mapped by a hash, not one-to-one, so such secrets can share a fake across runs, and now and then one is refused (`unchanged`). |
| `asn` | Stays in its block (16-bit public `1`–`64495`, 16-bit private `64512`–`65534`, 32-bit public, 32-bit private `4200000000`–`4294967294`) and keeps its digit count, through a keyed permutation; asdot stays asdot, each part keeping its digit count. Documentation numbers and the reserved `0`, `23456`, `65535` and `4294967295` are left alone. |

A value found as more than one kind takes the first of `ipv4`, `ipv6`, `mac`, `email`, `asn`, `secret`, `domain`, `hostname`, `serial`, `username`, `description`. A number in an approved output that the guard flags (an AS number after `to_int`) is replaced by its fake when the fake is a number too.

### Self-check and refusals

Every anonymization is self-checked, with no way to skip it:

1. Each anonymized sample must pass its gates and parse to its approved output with every replaced value substituted, numbers included. An unapproved sample must parse to its own output now, substituted the same way.
2. The guard, re-run over the anonymized samples, version evidence and approved outputs (with the new `guard.yaml`), must find nothing that no acceptance covers, and no problem.

It refuses before that, too, when:

- a path named explicitly selects only samples already marked `anonymized: true` (`already-anonymized`): it never anonymizes a sample twice, even under new rules. With the same key, a new raw sample gets the same fakes as the earlier ones;
- the selection names no sample (`selection`), a parser doesn't load (`load`), or the guard can't scan what it would rewrite (`scan`);
- a selected sample's version evidence is also another sample's, which isn't being anonymized (`shared-evidence`);
- a sample doesn't pass its gates now, or doesn't parse to its approved output now (`baseline`): nothing could prove the anonymized one does;
- two different real values would get one fake (`collision`), or a fake would be its value (`unchanged`; only a very short value, and never an AS number of a small class). Notations of one address are one value. A fake equal to another real value of the run is allowed: that value is replaced too, so the fake's acceptance in `guard.yaml` hides nothing;
- a real value would still stand in a rewritten file outside the replaced spans (`leftover`). For a host name, domain, email or secret, or a value of any kind shaped like a host name, of four or more characters that isn't all digits, this counts **a copy glued to other letters or digits, in any case**, left in a rewritten sample, version evidence or approved output: `core-rtr1x` or `CORE-RTR1X` next to a replaced `core-rtr1` is still the real value to anyone who reads it. (A standalone copy in any case is replaced, above, and a glued copy of a username or description that isn't shaped like a host name isn't a leftover. `guard.HoldsCopy` is this rule, and `guard.GlueChecked` says which values get the glued check.)

- with `guard.AnonymizeOptions.CheckOtherFiles` (`gottp anonymize`, in place, `--out` or `--dry-run`, and the editor's **Anonymize**), a value the run replaces would still stand in a file of an anonymized sample's parser that it doesn't rewrite (`leftover`): its `template.ttp` (a `<doc>`, a comment), `schema.yang`, `manifest.yaml` as it is now (a comment), notes, or the version evidence of a sample not being anonymized: everything in the parser's folder but its samples, approved outputs, `guard.yaml` and the version evidence it rewrites. Once the samples hold fakes the guard no longer knows the real value, so a later `gottp guard` wouldn't find the copy. The values and the rule are the guard's own [copy search](#the-sample-guard) (`HoldsCopy`; host names, domains, emails, secrets, serials, host-shaped values, addresses and MACs of four characters or more, AS numbers of four digits or more after `AS` or a BGP keyword; not a device's default name), and the message names the file and what it is (`the hostname "co*******" the anonymizer replaces in the samples would still stand in the parser's template, which it doesn't rewrite`), with the value masked. A copy accepted in `guard.yaml` (the value as the sample holds it or as the copy is written, kind as found or `anonymized`) with a scope covering the file, the parser or the library is allowed. Every replaced value of the run is looked for in each anonymized parser's files, so a host name of one parser's sample in another anonymized parser's template refuses too. Other parsers' files and the library's own files (`library.yaml`, `platform.yaml`) aren't searched. `gottp mcp --anonymize` and zip export with a key leave the option off: their final checks catch such a copy already.

The library's key can't change once anything is anonymized with it, so the way out of a `collision`, `unchanged` or `leftover` refusal is to replace the value by hand, or to accept it in `guard.yaml` if it is safe. **A glued copy of a common word**: a device named `Router` refuses on `routerboot`, as a `leftover`. When the value is a common word that identifies nothing, accept it in `guard.yaml` (kind `hostname`, scope `parser` or the file): the anonymizer then keeps it as it is wherever the acceptance covers, and the refusal goes away.

A refusal returns no file, no originals and no mapping: only the failures (with values masked, as findings are) and a local failure report (`AnonymizeResult.Report`), which holds the real values, the texts and the differences for the person's own machine.

### What it returns

- `Files`: the anonymized samples, version evidence and approved outputs (an approved output is written from the anonymized sample's parse, in the approved-output layout, so `gottp test` passes), each parser's manifest with the samples marked `anonymized: true` and `anonymizer_rules_version`, and each parser's `guard.yaml` with every fake accepted as kind `anonymized`, scoped to each file it is in. File scope keeps a fake from hiding the same value in a raw sample added later.
- `Originals`: the files `Files` replace, as they were. `Mapping`: every replacement (kind, original, fake), the reverse mapping. Both hold real values; the caller keeps them outside the library or drops them. The engine stores neither the key nor the mapping.
- The `anonymize` result (`kind: anonymize`): the selection, `rules_version`, `refused`, the samples with the number of values replaced in each, `skipped` (already-anonymized samples left out), `replaced`, `kept` (both 0 when refused), `changed` (the files) and `failures`. It never holds a value.

### Keys, originals and `gottp anonymize`

A key is `guard.KeySize` (32) random bytes (`guard.NewKey`); a key file holds its 64 lowercase hex digits and a newline (`guard.EncodeKey`, `guard.DecodeKey`). Nothing in the library refers to the key, the originals or the mapping, and none of them is part of the library digest.

The command line keeps them in the user config folder (`os.UserConfigDir()`: `~/Library/Application Support` on macOS, `$XDG_CONFIG_HOME` or `~/.config` on Linux), every folder `0700` and every file `0600`, written atomically:

| Path | Holds |
|---|---|
| `gottp/keys/<library id>` | The library's key. A key other users can read is refused. |
| `gottp/keys/<library id>.library` | The library root (absolute path, symbolic links resolved) the key was made, imported or last confirmed for. |
| `gottp/originals/<library id>/<run>/mapping.json` | One anonymization's reverse mapping. |
| `gottp/originals/<library id>/<run>/files/<path>` | Each original file, with `--in-place`. |
| `gottp/reports/<library id>/anonymize-<time>-<n>.json` | A refusal's local failure report. |

**A key is for one library.** The key is found by the `id` in `library.yaml`, and an id is only what that file says: a zip, or any copy of a library, can carry any id. Anonymizing a library someone else made (a crafted zip reusing your library's id) with your key would be a chosen-plaintext oracle on the key: they chose the values, and the fakes in what you send back tell them which fake your key gives each value, so they can recognise those values in everything else you publish. So `gottp anonymize` and `gottp zip export --anonymize` refuse (exit 2) a key whose record names another library root, or that has no record (a key kept before gottp recorded one), and say why. `--reuse-key` says it is the same library (moved, or a fresh clone): the key is used and this root is recorded as its library (a `--dry-run` records nothing). `gottp anonymize key new` and `key import` record the library they run in. The editor keeps the same record, and asks instead of refusing (see [the editor](#person-steps-the-guard-and-exports-in-the-editor)).

`--in-place` renames each `guard.yaml` into place first, so the fakes are accepted before they appear, and the manifests last. If a write fails part way, the error lists the files written and not written and names the run folder holding the originals (`files/` keeps each at its library path); with `--discard-originals` there is none, and the error says to restore from version control.

`--out` runs the sample guard over the whole copy, as it would be written (every file but `.git`, the files not selected copied as they are), before writing anything: a finding blocks it (exit 3, the findings masked on stderr), a problem breaks it (exit 2), and either way nothing is written, not even the reverse mapping. `--dry-run` runs the same check.

## Schema bundle export

A **schema bundle** turns one platform's schemas into YANG modules a consumer loads, one module per software version (ADR 0002). `library.ExportBundle(fsys, opts)` builds one bundle per platform named in `opts.Platforms` (platform folders, at least one) from a library that loads cleanly. It is a person step: no MCP server offers it. It reads the library once and returns the files; it never writes, and the bundle is never written into the library.

**What goes in.** Every parser of the platform, single-command and [multi-input](#schemas-and-bundles-of-a-multi-input-parser) alike, except:

| Skipped (listed in `bundle.yaml` and the result, not failed) | Reason |
|---|---|
| a parser with no `schema.yang` | `the parser has no schema.yang` |
| a parser whose `software_version` is `unknown` | `the parser's software version is unknown` |

A software version with nothing left makes no module. A platform with nothing left still gets its `bundle.yaml` and `yang-library.json`.

**Names.** Each part is cleaned by the folder-name rule, so they are the folder names:

| | Name |
|---|---|
| module | `<platform>-<software_version>`, one per software version |
| submodule | `<module>-<command_stem>`, one per parser (a [multi-input parser](#schemas-and-bundles-of-a-multi-input-parser) is one, as a single-command parser is) |
| namespace | `<base>:<platform>:<software_version>` |
| prefix | the module name |
| file | `yang/<name>.yang` |

The base is `opts.NamespaceBase` (`--namespace-base`), else the platform's from `platform.yaml`, else `library.yaml`'s, else `urn:gottp:parser`. Two parsers giving one name (software version `1` with command `a show`, and `1.a` with `show`, both give `example-os-1-a-show`), and a name that isn't a YANG identifier, fail the export loudly, naming both manifests.

**The transform.** A submodule is its parser's standalone schema with:

- the `container <command_stem>` the schema inferrer writes **reused as it is**, so a data path is the same in the standalone schema and in the bundle; it is not wrapped in a second container;
- `belongs-to <module> { prefix <module>; }` in place of `namespace` and `prefix`;
- every typedef, grouping and identity name prefixed with `<command_stem>-` (`ipv4-address` becomes `show-arp-ipv4-address`), and every reference to one (`type`, `uses`, `base`) rewritten to match; references through the schema's own prefix lose it, and its own prefix in a path or XPath (`path`, `must`, `when`, `augment`, `refine`, `key`, `unique`) becomes the module's, outside string literals only (a `'...'` or `"..."` literal is kept as it is);
- imports carried over, and merged into the module (one per imported module; two revision-dates or a prefix shared by two modules fail);
- its revisions, most recent first, and its organization, contact, description and reference.

Everything else is kept unchanged in meaning. The submodule is written from the statements gottp's YANG parser reads, two spaces per level, so comments and layout are not kept, and an argument is written plain, single-quoted (its text exactly) or, when it holds a `'`, double-quoted with escapes.

Each of these fails the export loudly, with the schema file and line (`example-os/2-0/show-arp/schema.yang: line 20:3: top-level leaf "extra": ...`):

- a top-level data node other than the one `container <command_stem>` (another container, a leaf, a list, a `uses`), or no such container;
- `feature`, `extension`, `augment`, `deviation`, `rpc`, `notification` or `include` at the top level, and any statement the transform doesn't know there;
- `yang-version` other than `1.1` (a bundle is YANG 1.1, and a submodule must match its module), or none;
- no `revision` statement;
- an `if-feature` of the schema's own, and a prefix naming no import;
- an identity named in an XPath expression (`derived-from`) or as a `default`, which the transform can't rename;
- an `identityref` whose `base` is one of the schema's own identities (unprefixed or through its own prefix): the bundle renames the identity, so the identity names in the parser's data would no longer match it. Use an imported module's identity, or a `string` or `enumeration`;
- the schema's own prefix inside a string literal of a path or XPath (`must "../name != 'sib:x'"`), where gottp can't tell a node name from text, and a literal that isn't closed;
- two submodules of one module defining the same name of a kind after the prefix (`show` with `ipv4-address`, `show-ipv4` with `address`). A typedef or grouping nested at any depth counts too: it may not share its name with a top-level one of another submodule, which is module-wide (`show-ip`'s nested `typedef route-t` and `show-ip-route`'s top-level `typedef t` both become `show-ip-route-t`). Nested ones in two submodules don't clash, since their scopes differ;
- a template whose `yang=` bindings can't be rewritten.

**Revisions.** A submodule keeps its schema's revision (the latest one). A module's revision is the latest of its submodules', and each `include` names its `revision-date`. When `opts.Previous` (the `--out` folder) holds a previous bundle of the platform (`<platform>/bundle.yaml`) with the module, the module's revision moves to the export date (`opts.Now`, UTC; the only use of a clock) when a command was added or removed compared with that module, or the module's namespace changed; a removed command is listed in the module's `removed`. A module the previous bundle didn't have takes the latest of its submodules' revisions. A module's revision is never earlier than the previous bundle's revision of it, so re-exporting after a bump keeps the bump. A previous bundle of another library (`library_id`) or platform is refused.

These rules compare with the previous bundle only, so **`--out` must point at the previous bundle** for them to hold: exporting to a new folder starts again from the submodules' revisions.

**Output**, per platform, under `<platform>/`:

```
<platform>/
  bundle.yaml
  yang-library.json
  yang/<module>.yang
  yang/<module>-<command_stem>.yang
  templates/<platform>/<software_version>/<command_stem>.ttp
```

- Each template is the parser's `template.ttp` with only the module of each `yang=` rewritten: `yang="example-os-1-2-3-a-show-arp:show-arp/entries"` becomes `yang="example-os-1-2-3-a:show-arp/entries"` (`parser.RebindTemplate`). Every other byte is kept.
- `yang-library.json` is RFC 8525's `ietf-yang-library:yang-library`: one module set named after the platform with each module, its namespace, revision and submodules (and imported modules as `import-only-module`), a schema, the operational datastore, and a `content-id` that is the SHA-256 of the YANG files.
- `bundle.yaml` (`format_version: 1`) records the gottp version, the library's `library_id` and `library_digest`, the base namespace, the platform, the modules with their revisions and submodules, and the parsers included (with module, submodule and template, and for a [multi-input parser](#schemas-and-bundles-of-a-multi-input-parser) its `name` and `inputs`, each input mapped to its full command) and skipped (with the reason). Keys are sorted. It holds no export time, so the same library gives the same bytes on any day.

**The proof.** Before returning any file, the export re-runs every included sample with its rewritten template against the bundle: `(*parser.Parser).CheckBundle` runs the parser's check with gate 2 validating against the bundle module (made of the module and all its submodules) in place of the standalone schema. Gate 2 and the exact compare with the approved output must pass (gate 1 runs too, as in any check), so an unapproved sample fails the proof. If any parser fails, the result's `proof` holds its check result with failure reports (carrying the rewritten template and the submodule), and there is no file. There is no way around the proof.

**The guard.** Then the sample guard's pattern layer scans every file and its path (`guard.CheckFiles`): a template as a template, a YANG file as a schema, `yang-library.json` string by string. A template or submodule made from a parser is also searched for the values its samples hold (see [Sample values in the parser's other files](#detection)). A finding in a template or submodule is accepted by an acceptance of the library, of the parser it came from, or of its source file (`template.ttp`, `schema.yang`); one in a module, `yang-library.json` or `bundle.yaml` only by a library acceptance. On a block the result carries the guard's result, there is no file, and the error is a `*guard.Blocked`.

**Determinism.** The same library and options give byte-identical files. Maps are written in sorted order, and the export date matters only when a command was added or removed, or a namespace changed, since the previous bundle.

The result, `kind: bundle`, is part of the result format (`library.BundleResult`):

```json
{
  "kind": "bundle", "format_version": 1, "library_id": "...", "library_digest": "sha256:...",
  "gottp_version": "v0.5.0", "passed": true,
  "platforms": [{"dir": "example-os", "platform": "Example OS", "namespace_base": "urn:example:os",
    "modules": [{"name": "example-os-1-2-3-a", "namespace": "urn:example:os:example-os:1-2-3-a", "revision": "2026-11-15",
                 "removed": [], "submodules": [{"name": "example-os-1-2-3-a-show-arp", "revision": "2026-11-15"}]}],
    "included": [{"module": "example-os-1-2-3-a", "parser": "example-os/1-2-3-a/show-arp",
                  "submodule": "example-os-1-2-3-a-show-arp", "template": "templates/example-os/1-2-3-a/show-arp.ttp"}],
    "skipped": [{"parser": "example-os/unknown/show-arp", "reason": "the parser's software version is unknown"}]}],
  "problems": [], "proof": [{"kind": "check", "...": "..."}], "guard": {"kind": "guard", "...": "..."}
}
```

`problems` lists what kept a bundle from being built (each with its file and line); `proof` the check of each included parser against its bundle, sorted by parser.

## Library digest

The library digest is the library's only version identity, written `sha256:<hex>`. It is computed on demand and never stored. MCP replies carry it keyed instead (`hmac-sha256:<hex>`, see [The library digest in replies](#the-library-digest-in-replies)).

It covers the library's file set: every regular file under the root except dotfiles and dot folders. This is the file set a zip export of the library holds. For each file, in byte-wise order of its library-relative path, the SHA-256 takes the path, a zero byte, the file's length as an 8-byte big-endian integer, and the file's bytes. The same contents always give the same digest, and any change to a path or a byte gives a new one.

## Zip export and import

A library zip is the library folder verbatim: `library.yaml` at the zip's root, the same layout, every file of the library's file set (`guard.yaml` included; dotfiles and dot folders, such as `.git`, left out) and nothing added: no version file, no anonymizer key or mapping, no editor state. A zip is always of the whole library. Zip export and zip import are person steps.

**Export.** `library.ExportZip(fsys, opts)` reads the library once, requires it to load cleanly (a `*parser.LoadError` otherwise), and returns a `library.ZipResult` with the zip as data (`Zip`); the engine never writes it. The zip is deterministic, so two exports of the same library are byte-identical:

- entries sorted byte-wise by library-relative path, files only (no folder entries);
- every entry dated 1980-01-01 00:00:00 (the MS-DOS timestamp only, no extended-timestamp field), with mode `0644`, stored uncompressed (`zip.Store`), and no comment or extra field. Storing, not deflating, makes the bytes depend only on the files, never on the compressor of the Go version that built gottp or the editor.

`Digest` is the library digest of the zip's files: reading the zip back (`library.ReadZip`, then `library.Digest`) gives the folder's digest. `FileName` is the default name, `<library name>-<first 12 hex digits of the digest>.zip`, the name cleaned as folder names are (`library` when nothing is left).

The sample guard runs over every file first, with the library's `guard.yaml` acceptances, and there is no way around it. On a block with no key, `ExportZip` returns no zip, the result with the guard's findings and a `*guard.Blocked` error. Given the library's anonymizer key (`ZipOptions.Key`, with `By` and `At` for the fakes' acceptances), it answers a block with an anonymized copy instead: `guard.Anonymize` over every sample not yet anonymized, with its self-check, then the guard again over the whole copy. Only when that passes is there a zip, of the copy (`Anonymized` is true, `Digest` is the copy's, and `Anonymize` carries the reverse mapping for the caller to keep off the library). A refusal, or a finding the anonymizer never rewrites (in a template or a README, say), still blocks with no zip. That includes a copy of a sample's value in the parser's template or schema: the first run's finding is kept, since the copy's samples now hold fakes and the re-scan no longer knows the real value. When the guard passes, the key isn't used.

An anonymized export is byte-identical only for the same key **and the same moment**: the copy's `guard.yaml` records who accepted the fakes and when (`ZipOptions.At`, the time of the export to the second), so two anonymized exports of one library at different times differ in that file, and so in their digest and file name. A plain export, which records nothing, is identical whenever the library is.

**Read and import.** `library.ReadZip(data, opts)` reads a zip into memory and returns its files as a read-only `fs.FS` that the loader and the digest take. Folder entries are allowed, and dotfiles and dot folders are left out, as the loader and the digest leave them out. It refuses the whole zip with a `*library.ZipError`, rather than reading part of it, for:

- an entry name that isn't a clean library-relative path: absolute, with a `.`, `..` or empty segment, a backslash, a NUL, or not UTF-8;
- two entries of one name, two names equal under Unicode NFC normalization plus full case folding (one file on a case-insensitive or normalizing file system: `Notes.md` and `notes.md`, `café` composed and decomposed, `ſ` and `s`, `ß` and `ss`), or a name that is both a file and a folder. `ExportZip` refuses to build a zip holding such names too;
- a symlink or any other entry that isn't a regular file or a folder, including a folder entry (`name/`) whose mode says symlink;
- an encrypted entry, or one compressed other than stored or deflated;
- no `library.yaml` at the root (a zip of the folder holding the library is told so);
- more entries than the limit, or files that unpack to more bytes than the limit, whatever their headers say.

The limits are an option, `library.ZipReadOptions{MaxBytes, MaxEntries}`; nil, or a zero field, takes the defaults `library.MaxZipBytes` (256 MiB) and `library.MaxZipEntries` (20,000), which `gottp zip import` uses. The editor, which holds the library in the browser's memory, passes 64 MiB and 10,000. Both are far beyond a real library of text, and bound what a zip bomb can make gottp or the editor unpack.

`library.ImportZip(data, opts)` reads the zip and loads the whole library through the loader, and returns the files to write (a `library.ZipImportResult`) only when both succeed: on any error it returns none, so a bad zip never leaves a half-imported library. The editor's **Import zip…** uses the same reader and loader through the WebAssembly bridge, so there is one zip reader.

`zip-export` and `zip-import` are documents in the published result format.

## The `gottp` command

`gottp` is a nested module, `cmd/gottp`, and needs Go 1.25:

```bash
cd cmd/gottp && go build -o gottp .
```

| Command | Does |
|---|---|
| `gottp approve [--library <dir>] [--yes] [--dry-run] <parser>[/samples/<name>]` | A person step. Approves a parser's samples, or one sample: runs the gates and, if they pass, shows the diff of each approved output against the current one (a unified diff, from `/dev/null` for a new one) and of the manifest, then asks `Type yes to approve` on stderr (stdout holds only the diff) and reads the answer from stdin. Before the question it prints on stderr the approval's capture warnings for a generated template (see [Approve](#approve)); they don't block. Only `yes` (in any case) writes. Any other answer, none, or Ctrl-C writes nothing and exits 1. If the library's files change while it asks, it refuses (exit 1) and writes nothing: run it again to see the new diff. Approving one sample keeps the old stamp when another sample fails its test, and says why. `--yes` approves without asking, for a script a person runs deliberately. `--dry-run` shows the diff and the files it would write, and writes nothing. Every file is first written to a temporary file and synced; then all are renamed into place, the manifest last. If a write fails, the error lists the files written and not written. Failing gates print the failures (a multi-input parser's naming the set and the capture's input) and exit 1 with nothing written. With `--format json` (which needs `--yes` or `--dry-run`) it prints the `approve` result, through the sample guard (it carries failure reports and the approved outputs, a [multi-input parser](#person-steps-on-a-multi-input-parser)'s as any other's): on a block it prints the `guard` result in its place and exits 3, after writing when `--yes` approved. A development build has no version to stamp, so it refuses (exit 2), except with `--dry-run`; the error shows how to build one with a version (see CONTRIBUTING.md). |
| `gottp export bundle [--library <dir>] --out <dir> [--namespace-base <base>] [--dry-run] <platform>...` | A person step. Builds, proves and guards the schema bundle of each platform folder named (see [Schema bundle export](#schema-bundle-export)) and writes it to `<out>/<platform>/`. Each platform must be a platform folder name (a cleaned platform name, such as `example-os`; a trailing `/` is allowed), checked before anything is read, so `../sibling` exits 2; a platform named twice is exported once. `--out` is required, and is refused (exit 2) when it is the library or inside it, or when a bundle folder would hold the library. These compare file identity, not names, so a path through a symlink, in another case on a case-insensitive filesystem, or in another Unicode normalization is still refused. `--out` must point at the previous bundles for the revision rules to hold. A bundle folder that exists must hold only the files its previous `bundle.yaml` lists (each included template, `yang/<module>.yang` and `yang/<submodule>.yang`, `bundle.yaml` and `yang-library.json`); any other file is refused (exit 2) and nothing is written or removed. That bundle is what added and removed commands are found against, and it is replaced: listed files the new bundle no longer has are removed, and then the folders they were in, when empty. No other file or folder is touched. Each file is written to a temporary file first, then renamed into place, `bundle.yaml` last. A problem or a failed proof prints why and exits 1, a guard block lists the masked findings and exits 3; both write nothing. `--dry-run` lists the files and writes nothing. With `--format json` it prints the `bundle` result through the sample guard (it can carry failure reports). A development build refuses (exit 2), except with `--dry-run`: `bundle.yaml` records the gottp version. |
| `gottp init [--name <name>] [--description <text>] [--dry-run] [<dir>]` | Writes `library.yaml` with a fresh `id` into `<dir>` (default: the current folder). Refuses a folder holding anything but dotfiles, and a folder inside another library. The name defaults to the folder's name. |
| `gottp info [--library <dir>]` | Prints the name, `id`, `format_version`, digest and parser counts per platform and software version. When the library's write lock is held it says, on stderr, who holds it (and whether it is stale), as a refused writer would. |
| `gottp mcp [--library <dir>] [--allow-write] [--anonymize]` | Serves the library to an external LLM over MCP on stdio: stdout carries only MCP messages, and everything else goes to stderr. `save_parser` is offered only with `--allow-write`; `--anonymize` builds every response from a self-checked anonymized copy, with the library's key, and fails at startup (exit 2) when there is none. The two flags can't be used together: the server refuses to start (exit 2). See [The MCP server](#the-mcp-server). |
| `gottp parse [--library <dir>] [--expect-empty] <parser> <sample-file>`, or for a multi-input parser `gottp parse [--library <dir>] [--name <name>] [--expect-empty-input <input>]... <parser> --input <name>=<file>...` | Runs gate 1 and gate 2 (when the parser has a schema) on any sample file, or on a [multi-input parser](#multi-input-parsers)'s set of captures (one `--input` for each declared input, and no sample file; the set is named by `--name`, default `set`, and `--expect-empty-input` marks an input whose capture legitimately has nothing to record), and prints the output as indented JSON on stdout, with each failure and warning on stderr (a capture's failure names the set and the input: `set lab, input version line 2`). It doesn't compare and writes nothing. Exit 1 on a gate failure. `<parser>` is a parser id (a leading `./` and a trailing `/` are dropped); the sample file can be anywhere, and its name without the extension is the sample name (the whole name for a file such as `.txt`). `--expect-empty` says the sample legitimately has nothing to record. With `--format json` it prints a `parse` result; when the result carries a failure report, the sample guard checks it first, and on a block prints the `guard` result in its place and exits 3. A broken library is exit 2, even when the named parser loads. |
| `gottp parser new [--library <dir>] --platform <name> --version <v> --command <cmd> --template <file> [--dry-run]`, or for a multi-input parser `gottp parser new [--library <dir>] --platform <name> --version <v> --name <name> --input <input>="<command>"... --template <file> [--sample <set> --sample-input <input>=<file>... [--version-input <input> \| --evidence <file> \| --asserted] [--expect-empty-input <input>]...] [--dry-run]` | A person step. Creates a new, human-made parser from a template (see [Adding a sample](#adding-a-sample)): `manifest.yaml` and `template.ttp`, plus `platform.yaml` for a new platform. With `--name` and an `--input` for each input (two or more) it makes a [multi-input parser](#multi-input-parsers), and `--sample` with a `--sample-input` for each declared input adds its first sample set, unapproved: its version is `--version`, confirmed by its own capture (`--version-input`), by evidence (`--evidence`) or asserted (`--asserted`), and `unknown` with none of these; `--expect-empty-input <input>` (repeatable) marks a capture that legitimately has nothing to record. `parser new` has no `--expect-empty`: given, it is refused (exit 2) with a pointer to `--expect-empty-input` or `sample add`. For a multi-input parser, with `--format json`, the set is `sample`. It refuses (exit 2, writing nothing) an existing parser, a platform written differently from its `platform.yaml`, an identity the sample guard flags as a name, a template that doesn't compile with `Sandbox`, and a library that doesn't load. Each file is written to a temporary file, then linked into place, never over an existing file, with the manifest last. Every write goes through an `os.Root` at the library, never through a symlinked folder. If a write fails, the files and folders it made are removed. A crash part way can still leave files without their manifest; the loader then names them, so delete them. Then it runs the sample guard over the new files and lists the findings, masked; it still exits 0. `--dry-run` shows the files and the findings and writes nothing. With `--format json` it prints the `parser-new` result with the `guard` result in it. Its top-level `library_digest` is the library's digest before the write (what the engine read); `guard.library_digest` is the digest after it, of the library the guard scanned (with `--dry-run`, the library with the new files in place). |
| `gottp sample add [--library <dir>] <parser> <file> [--name <name>] [--version <v> (--evidence <file> \| --asserted)] [--expect-empty] [--dry-run]`, or for a multi-input parser `gottp sample add [--library <dir>] <parser> --name <name> --input <input>=<file>... [--version-input <input> \| --version <v> (--evidence <file> \| --asserted)] [--expect-empty-input <input>]... [--dry-run]` | A person step. Adds the file as an unapproved sample of the parser (see [Adding a sample](#adding-a-sample)). For a [multi-input parser](#multi-input-parsers) it adds a sample set: an `--input` for each declared input (all required), and `--name`, which is required. `--version-input` takes the version from that input's capture (`version_source: input`; the version is the parser's), and `--expect-empty-input <input>` (repeatable, as `gottp parse` takes it) marks a capture that legitimately has nothing to record. `--expect-empty` stays the single-command boolean (`--expect-empty=false` works); it is refused (exit 2) with a set, as `--expect-empty-input` is without one. Each capture is written byte for byte, under its input's name, and refused as a sample file is. The guard checks the set by variable through the template (see [The guard and the anonymizer over sample sets](#the-guard-and-the-anonymizer-over-sample-sets)). The name defaults to the file's name without its extension, cleaned. Without `--version` the sample's version is `unknown`. `--version` needs `--evidence <file>` (stored as `evidence/<name>-version.txt`) or `--asserted`. It refuses (exit 2, writing nothing) a name the sample guard flags; give another `--name`. It writes as `parser new` does, the manifest last. It refuses (exit 2, writing nothing) when the library's files changed while it ran, and when the manifest changed just before its own went in, and holds the library's write lock throughout, so another gottp writer can't slip in between that check and the rename. Then it runs the sample guard over the files it wrote, the manifest included, and lists the findings, masked, with how to anonymize or accept them. It still exits 0, since a raw sample may be kept locally. `--dry-run` shows the files and the findings and writes nothing. With `--format json` it prints the `sample-add` result with the `guard` result in it. Its top-level `library_digest` is the library's digest before the write (what the engine read); `guard.library_digest` is the digest after it, of the library the guard scanned (with `--dry-run`, the library with the new files in place). |
| `gottp schema infer [--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--dry-run] <parser>` | Runs the schema inferrer on a parser and writes `schema.yang` and the template with its `yang=` binding, each atomically (a temporary file, then a rename). It refuses when the parser already has a `schema.yang`, even with `--dry-run`, unless `--replace` is given. A file whose bytes don't change is left alone and reported as unchanged. `--revision` defaults to today (UTC). `--dry-run` prints each file it would write, with its contents, and writes nothing; with `--format json` it prints the module, namespace and files with their contents. A schema the inferrer can't infer, or that fails gate 2, is exit 1 with the failures on stderr, and nothing is written. |
| `gottp stamp [--library <dir>] [--dry-run] [<path>...]` | A person step. Re-stamps the gottp version on the parsers of the whole library, or of the folders named (selected as `gottp test` selects them), only if every selected test passes unchanged. Otherwise it prints the test run, refuses and writes nothing, with `gottp test`'s exit codes: 1 for a failure, an unapproved sample or paths that match no parser, 2 for a broken library or invocation. Only `provenance.gottp_version` changes. `--dry-run` lists the parsers it would stamp. With `--format json` it prints the `stamp` result, through the sample guard (its test run carries failure reports): on a block it prints the `guard` result in its place and exits 3. If a manifest can't be written, the error lists the parsers stamped and not stamped. A development build refuses (exit 2), except with `--dry-run`. |
| `gottp test [--library <dir>] [<path>...]` | Runs the test runner over the whole library, or over the platform, software version and parser folders named (library-relative; a leading `./` and a trailing `/` are dropped). The text output lists each parser as `ok` or `FAIL` with its failures. A compare failure shows a unified diff of the pretty-printed approved output and output (sorted keys, numbers as written); a [multi-input parser](#person-steps-on-a-multi-input-parser)'s failures name the sample set, and its diff's output the set's folder. Unapproved samples and information (stamps) are listed apart, followed by a summary. The stamps are compared with this gottp's version, but not for a development build. Library problems go to stderr. With `--format json` it prints the `test` result, through the sample guard (all of it: its failure reports carry samples, and a problem may quote a file), so on a block it prints the `guard` result in its place (masked findings) and exits 3. The text view is local display and is not guarded. Exit 0 when everything passed, 1 when a check failed, a sample is unapproved or the paths matched no parser, and 2 when the library or the invocation is broken (every loadable parser is still checked and shown first). It never writes, but for `--reports` (below). |
| `gottp guard [--library <dir>] [--staged] [<path>...]` | Runs the sample guard over the library, or over the files and folders named (library-relative). With `--staged` it scans the library's files as git's index holds them, which is what the next commit holds: a pre-commit hook. `--staged` covers the library folder only, not the rest of the repository. It works from a pre-commit hook, in a linked worktree too: gottp's own git commands run without the `GIT_DIR` and `GIT_WORK_TREE` git exports to a hook (they find the repository from the library folder), and keep `GIT_INDEX_FILE`, the index the commit is made from. A finding in a file's or folder's name is listed as `<path> (name)`. It lists each finding with its file, line, column, kind and masked preview, and each problem. With `--format json` it prints the `guard` result. Exit 0 when nothing blocks, 3 when a finding blocks, 2 when only a problem does (the guard couldn't check something) or the invocation is broken. It never writes. |
| `gottp guard accept [--library <dir>] <file> --value <value> --kind <kind> --reason <text> [--by <name>] [--scope file\|parser\|library] [--at <time>] [--dry-run]` | Records a finding as accepted in `guard.yaml`: the file's parser folder's for scope `file` (the default: that file only) or `parser`, the library root's for `library`. "Who" is `--by`, or `git config user.name`; without either it fails. "When" is `--at`, or now. It refuses a scope, kind and value already accepted. `accept` comes first, before any flag. |
| `gottp test --reports <file> ...` | Also writes every failure report of the run, as a JSON array, to `<file>`, through the sample guard. When the guard blocks it writes nothing, lists the findings on stderr and exits 3. The file must not exist and must be outside the library. |
| `gottp anonymize [--library <dir>] (--in-place \| --out <dir>) [--discard-originals] [--by <name>] [--reuse-key] [--dry-run] [<path>...]` | A person step. Anonymizes the samples of the library, or of the files and folders named, with the library's key (see [The anonymizer](#the-anonymizer)). `--in-place` rewrites the library's files; the originals and the reverse mapping go to the user config folder first. `--out <dir>` writes a copy of the whole library (but a `.git` folder) to a new or empty folder outside the library, with the anonymized files in it, and leaves the library as it is; the reverse mapping is kept. `--discard-originals` keeps neither. A missing key fails (exit 2) and says how to create or import one; a key made, imported or last confirmed for another library folder (or with no such record) fails too (exit 2), unless `--reuse-key` says this is the same library, which records it as the key's. "Who" (recorded with the fakes in `guard.yaml`) is `--by`, or `git config user.name`. A refusal writes nothing, prints the failures (masked) and writes the local failure report to the user config folder (exit 1). Already-anonymized samples are skipped and listed (`skipped …`), unless a path named explicitly selects only such samples, which is a refusal. `--out` guards the whole copy first: a block exits 3 and writes nothing. If the library changes while it runs, it writes nothing (exit 1). `--dry-run` runs every check and lists the files it would write, and writes nothing anywhere; with no paths, it also runs `gottp mcp --anonymize`'s final check, over the copy MCP would serve (refused samples withheld, so it runs on a refusal too), and prints each hit's file, kind and masked value (`FINAL CHECK …`; on stderr with `--format json`), without changing the exit code. With `--format json` it prints the `anonymize` result, through the sample guard. |
| `gottp anonymize key new \| export <file> \| import <file>` | Manages the library's key. `new` creates one, warning that its fakes won't match those made with another key; it never replaces a key. `export` writes the key to a new file (`0600`) outside the library. `import` stores a key file's key, and refuses one different from the key the library already has. The key is never printed. |
| `gottp zip export [--library <dir>] [--out <file.zip \| dir>] [--anonymize [--by <name>] [--reuse-key]] [--dry-run]` | A person step. Builds the deterministic zip of the whole library (see [Zip export and import](#zip-export-and-import)), runs the sample guard over it, prints the digest and writes the zip atomically. The default file is `<library name>-<first 12 hex of the digest>.zip` in the current folder, or next to the library folder when the current folder is inside the library. `--out` names the file, or an existing folder to put the default name in. It never overwrites a file and never writes inside the library (exit 2); "inside" compares file identity, not names, as `export bundle` does, so a path reaching the library through a symlink, in another case or in another Unicode normalization is inside too, and a current folder inside the library that way sends the default file next to the library. A library that doesn't load is exit 2. A guard block lists the masked findings and exits 3 (2 when only a problem blocks), writing nothing. `--anonymize` answers a block with a self-checked anonymized copy made with the library's key (from `gottp anonymize key`; a missing key fails loudly, exit 2, and so does a key made for another library folder unless `--reuse-key`; see [Keys, originals and `gottp anonymize`](#keys-originals-and-gottp-anonymize)), and keeps the reverse mapping in the user config folder as `gottp anonymize --out` does; the library itself is unchanged. "Who" (recorded with the fakes in the copy's `guard.yaml`) is `--by`, or `git config user.name`. If the anonymizer refuses, or the copy still blocks, nothing is written and it exits 3 (a refusal also writes the local failure report). `--dry-run` runs everything and writes nothing. With `--format json` it prints the `zip-export` result through the sample guard, checked before the zip is written: a blocked output exits 3 and writes nothing. |
| `gottp zip import <file.zip> --into <dir> [--dry-run]` | A person step. Reads the zip and loads the whole library through the loader first; on any error it imports nothing (exit 2, listing the loader's problems). `--into` must be new or an empty folder (a folder holding anything, dotfiles included, is refused), and not inside another library, even through a symlink (as with `gottp init`). The files are written into a temporary folder next to `--into`, which is then renamed into place, so the target holds the whole library or nothing, and a failure leaves no partial files: an empty `--into` folder is kept as it was, and parent folders the import made are removed again. `--dry-run` loads the zip and writes nothing. With `--format json` it prints the `zip-import` result through the sample guard (against the zip's own `guard.yaml`), before writing: a block exits 3 and imports nothing. |
| `gottp version` | Prints the gottp version. |

Shared rules:

- `--library <dir>` names the library root. Without it, gottp uses the nearest folder holding `library.yaml`, walking up from the current folder.
- Parsers and samples are named by library-relative path ids: `<platform>/<software_version>/<command_stem>[/samples/<name>]` (`library.ParseID`).
- `--format text|json` picks the output format.
- Exit codes: `0` ok, `1` a check failed, `2` the library or the invocation is broken, `3` the sample guard blocked.
- Writes never overwrite an existing file, except where a command says so (`schema infer` rewrites the template and, with `--replace`, the schema; `approve` replaces approved outputs and the manifest; `sample add` replaces the manifest; `stamp` replaces manifests; `anonymize --in-place` replaces samples, version evidence, approved outputs, manifests and `guard.yaml`). Each file is written to a temporary file and then linked into place, or renamed over the file it replaces, so it appears whole or not at all. A command that writes several files is atomic per file, not as a set. `zip import` is atomic as a set: it renames a whole new folder into place. `--dry-run` prints the files a command would write and writes nothing.
- **The write lock.** Every command that writes a library (`approve`, `stamp`, `sample add`, `parser new`, `schema infer`, `guard accept`, `anonymize --in-place`, `init`, and `mcp --allow-write`'s `save_parser`) first takes the library's write lock, `.gottp.lock` at the library's top (`parser.LockFile`), and holds it from before it reads the library until its last file is in place; it is released when the command ends, whether it succeeds or fails, and when it is stopped by Ctrl-C, SIGTERM or SIGHUP (a SIGKILL leaves it, to be cleared as a stale lock). An `init` that fails removes the folders it made. So two writers never interleave: the second is refused at once (exit 2, nothing written; it doesn't wait), naming the lock file and who holds it: the command, its process id, its host and since when. `approve` holds it while it asks `Type yes to approve`. A `--dry-run` and the commands that only read (`test`, `parse`, `guard`, `info`, `zip export`, `export bundle`) don't take it. The lock is created whole (a temporary file hard-linked into place) and records `command`, `pid`, `host`, `since` and a random `token`; a command removes it only while it still holds its own token. gottp never removes a lock it doesn't hold. When the holder is a process on this machine that is no longer running, the refusal says the lock is stale; on another host gottp can't tell and says so. Either way, if no gottp command is writing the library, remove the file and run the command again. `gottp info` reports a held lock the same way, on stderr, and reads only. The loader, the library digest and a zip export leave the lock out (a dotfile), and the sample guard skips it at the library's top, so a crashed command's lock never fails a check; add `.gottp.lock` to the repository's `.gitignore` so it isn't committed by accident. `zip import` doesn't take it: it writes into a new or empty folder that isn't a library yet and puts it in place with one rename.

## The MCP server

`gottp mcp` serves one library to an external LLM client (a desktop app, an IDE or a CLI agent) over MCP on stdio, with the official Go SDK (`github.com/modelcontextprotocol/go-sdk`). The client starts it as a subprocess:

```json
{"mcpServers": {"gottp": {"command": "gottp", "args": ["mcp", "--library", "/path/to/library"]}}}
```

stdout is the protocol: nothing but MCP messages is written there; a start-up line and errors go to stderr. Each tool call reads the library again, so it sees changes made since (by a person, git or another program).

### Tools

Parsers are named by the same library-relative ids as on the command line. Every result's JSON is in both the text content and `structuredContent`; for `check`, `parse` and `run_tests` it is the engine's published result (`check`, `parse`, `test`).

| Tool | Arguments | Returns |
|---|---|---|
| `list_parsers` | none | `kind: parsers`: the platform → software version → command tree, each parser with its path, command (a multi-input parser's `name` and `inputs`, input name to full command, in its place), software version, number of samples and status (`pass`, `fail` or `unapproved`, from the test runner; a parser whose current template is generated (heuristic, model or hybrid) and not yet approved by a person is `unapproved`, never `pass` or `fail`), the library's `library_id` and `library_digest`, and its problems. |
| `read_parser` | `parser` (a parser id, or a sample id for one sample or sample set) | `kind: parser`: the manifest, template and schema as they are, and each sample's text (a multi-input parser's set: `inputs`), software version, how it is known, `expect_empty` (`expect_empty_inputs`), version evidence and approved output. `guard.yaml` is never returned. |
| `parse` | `parser`; `sample` (a sample's name), `text` (sample text the LLM supplies, for a single-command parser) or `inputs` (a set of captures the LLM supplies, for a multi-input parser); optional `name`, `template` and `schema` (a draft), `expect_empty` (`expect_empty_inputs`) | A `parse` result: gate 1 and gate 2, and the output. It never compares. A draft with no `parser` stands alone. |
| `check` | `parser` and/or a draft `template` (and `schema`) | A `check` result: gate 1, gate 2 and the compare on each of the parser's samples. A draft is checked over the stored parser's samples. |
| `infer_schema` | `parser`; optional draft `template`, `revision` (default today, UTC) | `kind: infer-schema`: the inferred `schema.yang` and the template with its `yang=` binding, or `passed: false` with the inferrer's failures. It writes nothing. |
| `run_tests` | optional `paths` | A `test` result, as `gottp test --format json` gives it, except that a parser whose current template is generated and not yet approved by a person is reported unapproved only (see [Generated templates](#generated-templates-need-a-person)). Under `--anonymize`, a selection holding a left-out parser or a withheld sample doesn't pass (see [`--anonymize`](#--anonymize)). |
| `save_parser` | `platform`, `software_version`, `command` (or a multi-input parser's `name` and `inputs`), `template`; optional `schema`, `sensitive`, `model_id`, `model_version`, `generator_version` | Only with `--allow-write`. `kind: save`: whether it saved, the files changed (and unchanged), whether the earlier provenance was recorded, the check's parser-level `failures`, and each sample reported `unapproved`; `withheld` says why the full check is left out (see [Generated templates](#generated-templates-need-a-person)). |

A draft is judged as `save_parser` would save it: with `generator: model` provenance, so the template allowlist is strict.

**Failures.** A failing parser is a successful call whose result holds the failure report. `isError` is used only when the call itself fails (bad arguments, an unknown parser, a broken library, a limit hit), when `save_parser` refuses, when the sample guard blocks, and when a generated template needs a person first.

**Limits.** Each `text`, `template` and `schema` input may be at most 1 MiB (1,048,576 bytes), and so may each capture of `parse`'s `inputs` and their sum, and each parse of one sample may run at most 10 s (`parser.Limits`, which the server sets on every parse it runs: the checks, the test runner, the guard's field layer and the anonymizer). A parse also stops when the client cancels the call. Hitting either limit is an `isError` call failure that returns nothing else. A panic in a tool is recovered: the call returns the fixed text `internal error`, and the panic value (which may quote the library) is neither returned nor logged.

**No person steps.** No tool approves output, stamps, accepts a guard finding, anonymizes the library's files, or exports a bundle or zip (`library.PersonSteps()`). A tool named after one can't be registered.

### `save_parser`

`save_parser` writes only a parser's `template.ttp`, its `schema.yang` (when given; left out, an existing schema stays) and its `manifest.yaml`, and never samples, approved outputs, version evidence or `guard.yaml`. The parser folder is derived from `platform`, `software_version` and `command` (a multi-input parser's `name`) by the cleanup rule; the platform folder and its `platform.yaml` must exist, and `platform` must equal its `platform` exactly (a person creates platforms). The software version and parser folders are created when they don't exist.

The manifest gets the identity, the `sensitive:` tags, and new provenance: `generator: model`, the model fields given, `created` (now), and `allowlist_version` (the latest). `gottp_version` and `accepted` are left out: a parser saved by an LLM is neither stamped nor approved. When it replaces a parser, the earlier provenance is kept as `provenance.previous`, and the sample entries are kept as they are. An existing manifest is edited in place, as approve and stamp edit it: only `provenance` is written anew and new `sensitive:` tags are added at the end of the mapping, so every other key keeps its value, order and comments.

**`sensitive:` tags are add-only.** Left out, the existing tags stay. Given, they must hold every existing tag with its kind; new tags are added. A tag of kind `none`, a tag left out (removed) or a tag of another kind is refused, and nothing is written: each loosens the guard, which is a person's step.

It refuses, and writes nothing, unless gate 1 and gate 2 pass on every sample the parser has; a new parser with no samples only has to compile and validate (every parser-level rule but `no-samples`). The library must also still load. A compare mismatch or an unapproved sample doesn't stop it: the change shows as a failed test until a person approves the new output. A refusal is `isError`. When a gate fails on a sample, it says only that, in one fixed message (`save_parser refused, nothing was written: a gate fails on a sample. A person can run gottp check to see which.`), with no sample name, failure count, status or reason; a person runs `gottp check` for those. Other refusals (a new parser's template doesn't compile or its schema doesn't validate, the library would no longer load) give their reasons, through the guard.

**No oracle on withheld samples.** Before any gate runs, `save_parser` refuses, with one fixed message (`mcpserver.SaveWithheldMessage`) and writing nothing, to save over an existing parser whose samples MCP withholds: those `read_parser` would return only blocked, because the sample guard blocks them (through the stored, person-trusted template, or by a finding anywhere in the parser's folder) or because its current template is generated (heuristic, model or hybrid) and not yet approved by a person. Otherwise, being saved or refused, or how many gate failures a refusal counted, would tell what the samples hold: a template whose `hostname` must start with `c` passes or fails on whether a host name does. The LLM may create a new parser, or save over one whose samples it may read; iterating on its own unapproved parser waits for a person (`gottp approve`).

The same holds for drafts. `check`, `parse` and `infer_schema` called with a draft `template`, and `parse` called with a `sample` name, on a parser whose samples MCP withholds return one fixed `isError` message (`mcpserver.WithheldMessage`, then ` (parser <path>)`) before anything parses the samples. Otherwise a draft's reply over them (a macro's `fail(...)` message the guard quoted, a masked preview of a `resub`'d value, a count of findings), how long it took (a macro that loops only when a host name starts with `c`), or whether a sample name exists would tell what they hold. A draft parsed against `text` with no `parser` still runs.

**Sample ids on a withheld parser.** `read_parser` with a sample id (`<parser>/samples/<name>`) on a parser whose samples MCP withholds gives one fixed reply for any name, whether or not the sample exists: the reply `read_parser` gives for the whole parser (its block, or the approval block). `parse` with a `sample` name gets the fixed refusal above. So the model can't tell which sample names exist. Block messages do keep the paths of the files involved, sample file names included, for the person who reads them: **a sample's file name must not be a device's host name** (or anything else the guard protects), and **neither may a version evidence file's name** (`version_evidence:` in the manifest), which a block lists in the same way. Name samples and evidence files by role or lab (`lab-1`, `evidence/lab-1.txt`), never `core-rtr1.txt`.

**One snapshot.** Whether a parser's samples are withheld is judged on the same read of the library as the data it protects: a draft's check on the call's view, and `save_parser`'s on the read its gates and reply use. A change on disk between two reads can't make them disagree.

It builds and guards its whole reply before it writes anything: when the guard would block the reply, the save is refused, nothing is written, and the block says so.

Writes go through the command line's writer: each file to a temporary file, synced, then renamed into place, the manifest last. A call takes the library's write lock (see [The `gottp` command](#the-gottp-command)) before it reads the library and holds it until its last file is written; while another gottp command holds it, the call is refused with one fixed message (`mcpserver.SaveLockedMessage`), which says nothing of who holds it; when it can't take the lock for another reason (a folder it can't write to), with another (`mcpserver.SaveLockFailedMessage`). It refuses to write through a symlink or outside the library, and over a file that changed since the call read the library. A file whose bytes don't change is not written. There is no draft area: git is the undo.

### The sample guard

Every result leaves the server through one function that runs the sample guard over the exact bytes returned (`guard.CheckOutput`, as for the command line's `--format json`), and also scans, with both layers, the library files a result carries or is derived from (`guard.Scan`): a parser's folder for `read_parser`, `check` and `infer_schema`; a sample's text, version evidence and approved output for `parse` of a library sample and `read_parser` of one sample; the context samples a `parse` report carries. A call failure's message is guarded too. A block is an `isError` result with one text: a fixed message (`mcpserver.GuardBlockMessage`), the paths of the files involved (`the response itself` for a finding in the result's own JSON), and fixed advice. It carries no masked preview, finding count, pointer, line or problem message: those are for a person, in `gottp guard` and the editor.

**Two views.** A draft template can't switch the field layer off. The response's own view (the draft's files over the library) gives the acceptances and the pattern layer, but the library files a response carries are scanned in the **stored** library, through the stored parser's template and its variable names, whatever the draft calls them. Any draft over a stored parser (`parse`, `check`, `infer_schema`) scans the whole parser folder, since gate 1 judges a draft's template-level rules over every sample. A draft over a parser whose samples hold unaccepted findings is refused before it runs (see [No oracle on withheld samples](#save_parser)), whether it would pass or fail: `exclude("<text>")` in a draft can't serve as an oracle for what a sample holds.

Text the LLM supplied in the call is not held against the result: `parse`'s `text` (with its output and its own failures) and a draft template or schema (with the parser-level failures they cause, and the `template_text` of each sample-level failure, which quotes a line of the draft; never that failure's `message`, lines or differences, which come from the sample). A draft parsed against `text` with no parser is not scanned at all, since nothing in it comes from the library. Everything else (library samples, version evidence, approved outputs, templates, manifests, and failure reports built from them) is scanned.

### Generated templates need a person

The guard's field layer finds values through the parser's own variable names, which the generator (a model, or gottp's heuristic) chose when it wrote the template. So MCP returns no samples, version evidence, approved outputs or failure reports built from them for a parser whose current template is **generated and not yet approved by a person**, with or without `--anonymize`. The anonymizer finds values through the same variable names, so a generated template can hide a host name from it too (a field named `x`); under `--anonymize` these parsers are withheld exactly as without it, and their samples are not even anonymized (the anonymizer would run the template, and its time or a limit's error would say what the samples hold). The test is the manifest's provenance:

- `generator` is `heuristic`, `model` or `hybrid` (every generated template needs a person's approval; `human` is a person's);
- `human_edited` is not true (a person edited it since, as the template allowlist also counts it); and
- `accepted` is empty: no person approved output under it. `gottp approve` sets it; `save_parser` always drops it.

`read_parser`, `parse` of text and `check` and `infer_schema` of the stored template on such a parser return an `isError` block whose text starts `Not returned: a person must approve this parser first`; a draft, or `parse` of a sample by name, gets the fixed refusal of [No oracle on withheld samples](#save_parser). `list_parsers` and `run_tests` report such a parser as `unapproved` only, with no pass or fail, with or without `--anonymize`: a pass or fail would say whether the model's output equals the approved outputs. Both use the test runner's status (`library.ModelMadeUnapproved`, the same test as `gottp test` and the editor): `list_parsers` gives `passed: false` whenever such a parser is in the library. Neither runs its template: the test runner reports it from its manifest alone (`library.TestOptions.SkipUnapproved`), with the same counts, so the call's time and a limit's error say nothing of its samples. In `run_tests` its check result keeps its identity and `unapproved: true` and drops its sample results, failures, warnings and reports (the runner keeps the gates' details for a person); the summary is the runner's, counting it in `parsers_unapproved` and its samples in `samples_unapproved`, and the run doesn't pass. `save_parser` saves such a template (every save is one) and returns only the parser-level failures and each sample as `unapproved`, with `withheld` saying why; it then refuses to save over it until a person approves it.

**Pass and fail of a guard-blocked parser.** `list_parsers` and `run_tests` still report `pass` or `fail` for a person-made parser whose samples the guard blocks (`run_tests` with its failures and reports guarded as ever, so a report quoting a blocked value is blocked). That is not an oracle: the status is fixed by the library (the person's template, the samples and the approved outputs), and nothing the model can send changes it, so it can't probe the samples with it. Drafts, sample names and saves over such a parser, which the model does control, are refused up front (see [No oracle on withheld samples](#save_parser)).

### MCP and multi-input parsers

MCP serves a [multi-input parser](#multi-input-parsers) as it serves any other, under the same rules, with its sample sets in place of samples:

- **`list_parsers`** names it by `name`, with its `inputs` (input name to full command), read from its manifest alone.
- **`read_parser`** returns each sample set with `inputs` (each declared input's capture text, by input name; an empty capture is `""`) in place of `text`, its `path` the set's folder, its version evidence (a set whose `version_source` is `input` names the capture in `version_input`, and has no evidence file), `expect_empty_inputs` and its approved output. A sample id, `<parser>/samples/<set>`, names a set; **a single capture has no id** (`<parser>/samples/<set>/<input>` is not a library path, refused before the library is read).
- **`parse`** takes `inputs`, `{input name: capture text}`, one capture per declared input and no other, in place of `text`, with `expect_empty_inputs` in place of `expect_empty`; it refuses `text` for a multi-input parser and `inputs` for a single-command one. `sample` names one of its sets. A draft `template` with no `parser` and `inputs` stands alone as a multi-input parser reading those inputs. The set the LLM supplies, its output and its own failures are the LLM's, as `text` is (the report's `inputs` included).
- **`check`, `infer_schema` and `run_tests`** work on it as on any parser. `run_tests` serves its failure reports, which carry its sets (`inputs`), through the guard as a single-command parser's.
- **`save_parser`** creates one from `name` and `inputs` in place of `command`, writing `format_version: 2`. Giving both, or neither, or a `name` with no `inputs`, is refused. It saves a template over an existing one only with its `inputs` given exactly as its manifest has them: **it can't change a multi-input parser's inputs** (add, remove or rename one, or change its command), which changes what its stored sets mean; that is a person's step, refused with `mcpserver.SaveInputsMessage` and the parser's path, writing nothing.
- **Withholding** is set-wide. The sample guard scans every capture of a set a reply carries (the parser's folder, or the set's captures, version evidence and approved output for a set id), so a blocked value in any one capture blocks the set; a parser whose samples MCP withholds gives the fixed reply for any set id, whether or not the set exists, and drafts, set names and saves over it are refused up front (see [No oracle on withheld samples](#save_parser)), whichever capture holds the value. Under `--anonymize` each set is anonymized with one mapping across its captures, its version evidence and its approved output, so a host name in two captures has one fake; a set the anonymizer can't prove, because one of its captures can't be, is withheld whole and listed as `withheld` by its folder. Why a parser is left out is unchanged.
- **Each capture** of `inputs` may be at most 1 MiB, and so may their sum.

### The library digest in replies

Every reply that carries a library digest (`list_parsers`, `read_parser`, `parse`, `check`, `infer_schema`, `save_parser`, and `run_tests`' `library_digest`, in its parsers' check results and their failure reports too) carries a **keyed** digest, `hmac-sha256:<hex>`: the HMAC-SHA-256 of the real library digest under a 32-byte random key the server makes when it starts and never returns or stores. The real digest is a plain SHA-256 of every file, raw samples included, so with the files an `--anonymize` server returns, a client could rebuild the raw library around a guess of a host name and check the guess against it offline. The keyed digest still changes whenever the library does, and is the same in every reply of one server for one library state, with or without `--anonymize`; but it can't be computed from the library's files, and it differs between server runs. The command line and the editor keep the real `sha256:` digest.

### `--anonymize`

With `--anonymize`, each call first makes an anonymized copy of the library in memory with `guard.Anonymize` and the library's key from the key store (`<user config dir>/gottp/keys/<library id>`, as `gottp anonymize` keeps it; a missing key fails at start-up, loudly). Every response is built from that self-checked copy and still goes through the guard. Each result starts with a text block saying it is anonymized and carries `_meta: {"gottp/anonymized": true}`; `list_parsers` and `read_parser` also say `anonymized: true`. Nothing is written, and no tool argument turns it on or off. It can't be combined with `--allow-write`: `save_parser` judges and writes the real library, which an `--anonymize` server never shows, so `gottp mcp` refuses to start with both (exit 2). It doesn't serve a parser whose current template is generated and not yet approved by a person either, and doesn't anonymize its samples (see [Generated templates](#generated-templates-need-a-person)).

**`--anonymize` is best-effort.** It masks what the guard can recognise: the values its pattern layer, its field layer (variable names and `sensitive:` tags of person-made or approved parsers) and the host-shaped words of descriptions and usernames find, the bare label prefixes of the fully-qualified host names among them (`guard.HostLabels`), and the device names in the samples' command-line prompts (`guard.PromptHosts`). Its known limits are listed [below](#known-limits-of---anonymize). A seeded property test (`TestMCPAnonymizeProperty`, with an optional `go test -fuzz=FuzzMCPAnonymizeProperty` target) plants values of every kind in every file the server reads and checks that no tool returns one.

A failed self-check fails every call that needs the library, with one fixed message (`mcpserver.SelfCheckMessage`) followed by the parser folders involved only (never a file path; a path in no parser folder, or a folder whose name holds a value, is named `the library`): no masked preview, rule name or count, the same rule as a guard block (a person sees why with `gottp anonymize --dry-run`). A sample the anonymizer can't prove because it fails its checks now (a `baseline` refusal: its approved output no longer matches), or because a real value would be left behind in its text, version evidence or approved output (a `leftover` refusal: a glued copy of a host name, domain, email, secret or host-shaped value), is **withheld**: its text, approved output, version evidence (unless another sample uses it) and manifest entry are left out of the copy, so no response can carry it and no acceptance (an `anonymized` one included) can let it through. `list_parsers` and `read_parser` list such samples as `withheld`; the rest still work. So is a sample holding a value the anonymizer can't fake (an `unchanged` refusal: its fake under the library's key would be the value itself; or a `collision`: another value's fake): the samples of the file the value was first found in are withheld, and they no longer supply their values (below), so the refusal doesn't come back. A copy of that value in another sample isn't replaced then, and withholds that sample too (the copy check below). Such a refusal that can't be pinned on a sample the server anonymizes (a device name from the prompt of a generated, unapproved parser's sample), or one that would withhold nothing more, fails the copy. A refusal of version evidence shared with a withheld sample (`shared-evidence`) withholds every sample sharing it. `list_parsers.passed` is false while any sample is withheld, and `run_tests` of a selection holding a withheld sample doesn't pass (`passed: false`, as for a left-out parser): the sample wasn't tested, so `gottp test` could fail on the real library. Each such sample gets a `problems` entry with its path and the fixed message `mcpserver.WithheldSampleMessage`. Templates, schemas, manifests and notes are never anonymized; the last check below covers them. A sample withheld as `baseline` or `leftover` still supplies its values: the anonymizer runs again without it, but with it as a source of values (`guard.AnonymizeOptions.ValuesFrom`), so a host name of a withheld sample standing in another sample's version evidence is still replaced. Last, before anything is served, no served sample's text, version evidence or approved output may hold a copy (`guard.HoldsAnyCopy`: in any case standing on its own, or glued for a host name, domain, email, secret or host-shaped value) of a value the guard finds, and no acceptance covers, in the raw samples of the parsers served (`guard.ScanValues`); a sample with one is withheld too. Then the **final check** (`guard.FinalCheck`) looks at **every other file and path served**: each parser's template, schema, raw manifest bytes (its sample keys included), `guard.yaml` and notes, every served path (sample, evidence and approved-output file names), and the paths of withheld samples (the `withheld` list prints them). It looks there for the host names, domains, emails, secrets, serials and AS numbers of four digits or more among those values, and any value shaped like a host name (`guard.FinalValues`; not other descriptions or usernames, so ordinary words don't trip it, and not shorter AS numbers, which stand for too many other numbers). The device names in the prompts of generated, unapproved parsers' samples are among those values too (`guard.PromptValues`). An AS number counts as a number of its own right after `AS` or a BGP keyword (`AS65001`, `AS 65001`, `AS-65001`, `remote-as 65001`, `local-as`, `peer-as`, `neighbor-as`, `router bgp 65001`, `autonomous-system`, `asn`, `as-number`, the same glued or in camelCase, NX-OS `localas`, `neighboras`, `remoteas`, `peeras`, and `peerAs`, `remoteAs`, `localAs`, and an approved output's `"remote_as": 65001`), or after `bgp` at the start of a line (Huawei VRP's `bgp 65001`). After a keyword other than `AS`, any run of spaces and line breaks, quotes, `:`, `=`, `>`, `[`, `{` and the word `data` may come between, up to 64 characters, so an XML element (`<peer-as>65001</peer-as>`), a padded column (`remote-as      65001`), `"asn" : "65001"` and Junos JSON (`"peer-as" : [{"data" : "65001"}]`, also over several lines) count; after `AS`, which is an English word too, only a few spaces, quotes, `:` or `=` on the same line. Not inside a longer number, an address or a dotted version (`165001`, `10.65001.1`), and not an ordinary number that happens to be the same (`mtu 9000`, a counter, a year). The same rule finds its copies left in a served sample, which is then withheld. Two things are exempt: a value a `guard.yaml` accepts with a scope covering the file (the library, the file's parser, or that file; a `guard.yaml` may also hold the values it accepts itself), and a description or username value that is an interface name (`guard.InterfaceShaped`: `Port-channel1`, `Gi0/1`, `Ethernet1/1`, `ge-0/0/0`). The interface-name exemption never covers a value a hostname, domain or serial field captured: a host named `mgmt01` is checked like any other. An interface name is a type then its number; a hyphen before the number is allowed only after a full name of more than one word (`Port-channel-1`) or when a `/` follows the number (Junos `ge-0/0/0`, SR Linux `ethernet-1/1`), and the number's first part has no leading zero, so `mgmt-01`, `mgmt01`, `se-1`, `lo-1` and `vlan-10` are host names, not interfaces. A few vendor forms are written out (Junos `irb.100`, Nokia `lag-10`, IOS XR `MgmtEth0/RSP0/CPU0/0`); `guard.TestInterfaceNamesByVendor` lists the Cisco IOS, IOS XR, NX-OS, Juniper, Arista and Nokia names it must match and the host names it mustn't. **A hit takes out only that parser**: it is left out of the anonymized copy, as a withheld sample is, every call naming it (or a run of it) fails with `mcpserver.LeftOutMessage` naming only its folder, `list_parsers` lists it as `left_out`, and the rest of the library is still served; `list_parsers.passed`, and `run_tests`' `passed` for a selection holding it, are false. A parser that **doesn't load** is left out the same way: its load error quotes its manifest, which isn't anonymized, and the guard can't find the values of a parser it can't load. Every other load or problem message served (`problems` of `list_parsers` and `run_tests`, a load error) is checked for those values too and replaced with the fixed message on a hit; a problem about no parser folder that can be named (a `platform.yaml` quoting a host name, say) gets `mcpserver.ProblemWithheldMessage` instead, which withholds that message only, and the rest of the reply is served. A hit the parser folder can't name (the folder's own name holds the value) fails the call with `mcpserver.SelfCheckMessage` naming `the library`. `gottp anonymize --dry-run` (with no paths) runs the same final check over the same files (`mcpserver.FinalCheck`: the copy MCP would serve, with the samples it would withhold taken out, also when the anonymizer refuses a sample) and prints each hit, `FINAL CHECK <file>: holds a <kind> value (<masked>)`, so a person can see why a parser is left out. The anonymized copy is made once per state of the library (its real digest) and reused while the library doesn't change.

**Values only a generated, unapproved parser captures don't feed the anonymizer.** The anonymizer finds values by running each parser's template over its samples. It never runs a generated template no person has approved (that would run generated code over the samples, and its time or a limit's error would tell what they hold), so a host name captured only by such a parser, and found by no person-made parser's template, no field name and no pattern, isn't replaced where it appears in another, served parser's files. Only the device names in its samples' command-line prompts are taken from them, by reading the text (`guard.PromptHosts`, no template runs). The rest of this gap is accepted; a person closes it by approving the parser (with its capture warnings) or tagging the value in a served parser's `sensitive:`.

#### Known limits of `--anonymize`

- **Values only a generated, unapproved parser captures** (above). The device names in the prompts of its samples and version evidence are read as text (`guard.PromptValues` runs no template), so a copy of one in a served parser is replaced, or leaves that parser out (unless a `guard.yaml` accepts the name for the file it was found in); anything else only its template captures is not.
- **Short AS numbers.** An AS number of one to three digits, or in asdot form (`1.10`), is replaced in samples where it was found, but is not among the final check's kinds: it stands for too many other numbers (`mtu 100`).
- **AS numbers with no keyword.** A copy of an AS number counts only right after `AS` or a BGP keyword, so the bare `AS` column of a BGP summary table (`198.51.100.2 4 65001 …`) or an AS path (`65001 65002 i`) left in a template, a manifest or a sample the anonymizer didn't rewrite there isn't caught. Without that rule, every counter, MTU or year equal to an AS number would withhold a sample or leave a parser out.
- **Short or generic labels of a full host name.** A sample holding `core-rtr1.corp-example.net` gives the values `core-rtr1.corp-example.net` and `core-rtr1` (and `core-rtr1.site2` of `core-rtr1.site2.corp-example.net`): a bare `core-rtr1` elsewhere is replaced, or caught by the final check. A label shorter than four characters (`r1`), all digits, an interface name, or a generic one (`www`, `mail`, `router`, `core`, `lab`, public service names such as `time`, `pool`, `clock`, `tick` and `tock`, each also with a number after it, `time1`; a word of the template allowlist; a common English or networking word of letters only, also as a plural, from an embedded list of about two thousand, `guard/words/common.txt`: `software`, `downloads`, `updates`, `license`, `ocsp`, `registry`, `dhcp`, `netflow`, `webmail`, `exchange`, and well-known public services such as `github` and `pypi`) is not a value of its own, and nor is the first label of a two-label domain (`corp-example` of `corp-example.net`, which names the organisation) unless it holds a digit. A name under a documentation domain (`time.example.net`) gives no label. A first label of letters only that is no common word (`nyccore` of `nyccore.corp-example.net`) is a value of its own, so a service name missing from both lists gives one too: its bare copy is replaced, or leaves a parser out. A device named with a common word alone (`falcon.corp-example.net`) gives no label, so its bare copy is not found.
- **Device names the guard can't recognise**: a name captured into no variable the guard knows, with no `sensitive:` tag, not host-shaped (`NYCCORE` with no digit, a plain word) and in no prompt the prompt reader takes, or standing in a description in a shape the word split doesn't take. Prompts are taken at the start of a line in the Cisco (`core-rtr1#show …`, `RP/0/RSP0/CPU0:core-rtr1#`), Junos (`user@core-rtr1>`), Nokia SR OS (`A:core-rtr1#`) and Huawei (`<core-rtr1>display …`, `[~core-rtr1]`) shapes, followed by a common command word or ending the line (then only a name with a digit), or in a configuration mode followed by anything (`core-rtr1(config)#interface Gi0/1`); a device's default name (`Router`, `Switch`, `HUAWEI`), a configuration-mode word, also with a number (`interface1#`, `config1#`, `line1#`), and an interface name are not taken, and a `<name>` closed later on its line is an XML element (`<command>show version</command>`), not a Huawei prompt.

A description's or username's words are split at white space and then at every character outside `[A-Za-z0-9.-]` (so `:`, `/` and `_`): every host-shaped piece is a host name value of its own, and so is the whole word when it is host-shaped (`core-rtr1` in `to core-rtr1:Gi0/1`, `core-rtr1/Gi0/1` and `TO_CORE-RTR1`). Interface names are never taken, and a word a `guard.yaml` accepts for the file the description is in isn't either. A label prefix or a prompt's device name a `guard.yaml` accepts for every file it was found in isn't a value either.

**The withheld list may reveal a copy.** `withheld` names the samples left out, so it can tell that a sample holds a glued copy of one of its own values (`core-rtr1x` beside `core-rtr1`), or, through the last check, a copy of another sample's value. This is accepted: under `--anonymize` the model can't change samples or templates (`--allow-write` is refused with it), so it can't probe the samples with the list; it only learns that a sample holds such a copy, never the value.

## The editor

The browser editor (`editor/`) opens one parser library at a time. With no library open it is the scratch pad it always was.

**Opening.** The 📚 **Library** panel (the rail on the left; it opens by itself when a library opens) offers:

- **Open folder…**: a library folder on disk, through the File System Access API (Chromium browsers). Saves go straight to disk, so your own git sees every change. Choose the folder holding `library.yaml`.
- **Import zip…**: a library zip (the library folder verbatim, `library.yaml` at its root). The engine reads it with the same zip reader as `gottp zip import` (`library.ReadZip`, which refuses unsafe or ambiguous entries; see [Zip export and import](#zip-export-and-import)) and loads it through the library loader: a zip that doesn't load imports nothing, and the editor lists every problem. The files become the **working copy**, kept in the browser (IndexedDB) so it survives a reload. Importing another zip asks before replacing it.
- **Open working copy**, **Close library** and **Discard working copy…**.

The Library panel's header shows the mode (`Folder: <name>` or `Working copy`), and in zip mode whether the working copy changed since the import, or since the last export once there is one. The library header in the panel shows the library name, the first 12 hex digits of the library digest (recomputed on every save) and the test summary.

**Browsing.** The Library panel's tree is platform → software version → command, with each parser's mark from the test runner: green passes, red fails, amber has unapproved samples, and a hollow amber mark is a generated parser (heuristic, model or hybrid) no person has approved yet (neither pass nor fail). A broken library shows its load problems above the tree, and every parser that loads is still listed and checked. Clicking a parser loads its template into the template pane, its samples into the Input pane's tabs (one tab per sample, marked ✓, ○ or ✗ as the check left them, in place of the scratch pad's named inputs, which come back when the library closes; there is no **+** or ⋯ menu on sample tabs), its `schema.yang` into the YANG modules section, and its approved output into the Output pane's **Approved** tab. The panel shows the engine's verdict on the selected sample under the tree (gate 1 and gate 2, run on the template as edited, saved or not), and the Output pane's **Diff** tab shows, for the saved state, the compare with the approved output by JSON Pointer. The top bar's breadcrumb names the library, platform and version, command and sample. Failures are marked on the template and sample lines they name, and listed in the Output pane's **Problems** tab with the compare's differences (each marked on its output value too, while the compare is current: with unsaved edits Problems says the compare runs on Save). The status bar at the bottom shows the verdict, so it stays in view when the panel floats or is closed.

**Saving.** Edits to a parser's template and samples stay in the editor until you press **Save parser** (or Ctrl/Cmd+S); there is no autosave. A parser with unsaved edits has a dot in the tree, and leaving the page asks first. Each save is one named change set (the files and a reason such as `edit <parser>: template.ttp`). The editor records each file's SHA-256 when it reads the library; Save re-reads the files it is about to write and refuses if any changed since (another program, such as `gottp` or git, wrote them), offering a diff or a reload from disk. Nothing is written. In the working copy the check and the write are one IndexedDB transaction. A folder save first checks the `gottp` command's write lock (`.gottp.lock` at the library's top; see [The `gottp` command](#the-gottp-command)): while it is there the save is refused, naming the command, process and host that hold it when the file says, and nothing is written. The editor checks the lock but can't take it: the File System Access API has no exclusive create (or hard link), so a `gottp` command that starts while the editor is saving isn't kept out, and a program writing the same file in the moment between the re-read and the write still goes unnoticed. A folder save writes each file atomically, as `gottp` does, and every other file before `manifest.yaml`, so a manifest never names a file that isn't there yet; deletes come last. The change set as a whole isn't atomic, so the editor keeps each file's bytes before it writes it: if a file fails to write, the files written before it are put back (a new one removed with the folders made for it, a replaced or deleted one given its bytes back), the library on disk loads as before, and the editor says nothing was saved; the edits stay unsaved ([#536](https://github.com/roc-ops/gottp/issues/536)). This holds for every change set: Save parser, Add sample, New parser, Save scratch pad as parser and Approve. Only if a file can't be put back either does the editor show a "partly saved" dialog ([#541](https://github.com/roc-ops/gottp/pull/541)): it lists each file left changed that couldn't be put back, with why; as saved only the written files the parser's manifest names (files the parser already had, or any written file once its manifest was written); and as not saved the rest, which keep their unsaved edits, a new file written before a manifest that failed included (it is on disk, but not part of the parser). Every file left changed is recorded as it is on disk, a new file that was made but never written whole included, so saving again isn't refused as a conflict. Focusing the tab re-reads the library and refreshes the tree and the marks; files you have unsaved edits of keep the hash they were read with, so saving over a change made since is still refused. Only library files are written: no editor state, cache or test result ever goes into the library. A sample that isn't valid UTF-8 or starts with a byte order mark is shown read-only and parsed from its own bytes, since a text area can't hold it byte for byte.

**The engine decides.** Every mark, verdict, digest and import check comes from the engine through the WebAssembly bridge (`editor/wasm/bridge`): stateless calls over the files the editor passes in (`engineLoad`, `engineTest`, `engineCheck`, `engineParse`, `engineParseInputs` (a multi-input parser's set of captures; the editor doesn't call it yet), `engineImportZip`, and the person steps' calls below). Their results are the engine's JSON, the same as `gottp … --format json` gives for the same files. With a library open, the scratch pad's own YANG validation markers are off; the engine's gate 2 (which counts YANG warnings as failures) is shown instead.

The editor's storage is one store interface (`editor/js/library-store.js`) with two implementations, the folder store and the working-copy store; a git-backed store can be added as a third.

### Person steps, the guard and exports in the editor

These are the same engine calls as the `gottp` command's, through more stateless bridge calls whose results are the engine's JSON (`engineApprove`, `engineGuard`, `engineGuardAccept`, `engineAnonymize`, `engineZipExport`, `engineExportReports`, `engineInit`, `engineSaveGenerated`, and `engineNewKey`, `engineReadKey`, `engineKeyFile` for keys). The files a step writes come back apart from its result, and the editor writes them through its store as one named change set, with the same hash checks as Save. The steps themselves, with no DOM, are in `editor/js/library-steps.js`.

- **New library** (Library → New library…): asks for a name and writes `library.yaml` with a fresh `id` (`library.Init`, as `gottp init`), into an empty folder (Chromium; a folder holding any file but dotfiles is refused) or a new working copy, which replaces the one kept in the browser after asking.
- **Approve** (Approve sample, Approve parser, in the Output pane's Approved and Diff tabs): the engine runs the gates on the parser as saved (a parser with unsaved edits must be saved first), and the dialog shows the diff of each approved output and of the manifest, new or changed, and the stamp, with the approval's capture warnings for a generated template above the diff (see [Approve](#approve)); they don't block. Only **Approve** writes: the approved outputs and the stamped manifest, as one change set (`approve sample <name> of <parser>` or `approve <parser>`). The approval and the diff are made from the same files at the same moment, and the save is refused if any of the parser's files changed since they were read. An editor is a development build unless it was built with a version (`make -C editor wasm GOTTP_VERSION=<version>`); like a development `gottp`, it shows the diff and refuses to approve, so a stamp always names a real engine. A local `make -C editor wasm` without `GOTTP_VERSION` is a development build. The GitHub Pages workflow (`.github/workflows/pages.yml`) builds the deployed editor with `GOTTP_VERSION` set to the release tag: on a pushed `vX.Y.Z` tag, or from `main` when the deployed commit carries one, so the deployed editor approves with that version. A deploy of a commit with no release tag is a development build (the job's summary says so).
- **Passive finding marks.** While a sample is open, the engine's guard runs over it (as edited) and its findings are marked in the input pane, with the engine's masked preview, and counted under the verdict. They block nothing: editing, folder saves and the working copy are local and not guarded. Each finding is also a row of the Problems tab, with **Accept…** (the block dialog for that finding alone, Accept only) and **Anonymize…** (the block dialog for its sample, that finding set to Anonymize, in place).
- **Sample guard…** (Library panel): runs the guard over the library as saved and opens the block dialog with every finding no `guard.yaml` accepts, with Accept and Anonymize, in place or on the way out (the next Export zip… anonymizes). Like the Problems rows' actions it exports nothing, applies the choices exactly as the export's block dialog does (your name, the key checks, the self-check, refusals), and needs unsaved edits saved or discarded first.
- **Anonymize in place** is made from the files as read: the save is refused when any file of a parser it touches changed since (a `template.ttp` changed on disk would change what the self-check proved).
- **Export zip…** builds the zip with `library.ExportZip` (the guard runs with no way around it) and hands it to you as `<library name>-<first 12 hex of the digest>.zip`, with its digest. A verbatim export marks the working copy exported. **Export failure reports…** exports the failure reports of a test run of the whole library through the guard (`guard.ExportFailureReports`, as `gottp test --reports`), as `failure-reports.json`. Both export the library as saved.
- **The block dialog.** When the guard blocks an export, nothing is exported, and the dialog lists each finding by file, line, column, kind and the engine's masked preview (never the value). For each finding you choose **Accept** (type its exact value, a reason and a scope: this file, this parser or the whole library; it is written to `guard.yaml` with your name and the time, as `gottp guard accept`), **Anonymize** (offered for samples, approved outputs and version evidence, the files the anonymizer rewrites), or leave it; or **Cancel**. Anonymize runs **on the way out** (the export holds a self-checked anonymized copy, as `gottp zip export --anonymize`; the library is unchanged) or **in place** (the samples of the chosen findings are anonymized and self-checked, as `gottp anonymize --in-place`, and written as one change set). Then the export runs again; once you chose to anonymize on the way out, the runs after it keep anonymizing. The anonymizer refuses a sample that fails its test now, since nothing could prove its anonymized copy: so a failure report, which exists only for a failing sample, can be exported only once its findings are accepted, or after the sample is fixed.
- **The failure-report export's block dialog** offers **Accept** and leave only (Anonymize would be a dead end, as above). Its findings are in `failure-reports.json`, which isn't a library file, so each is mapped back, through its JSON Pointer into the reports (the bridge's `sources`), to the library file its value comes from: a report's `input` and `output` to its sample, `approved_output` to its approved output, `template` and `schema` to the parser's, a context sample to that sample. The dialog shows that file, then where the finding is in the reports file, and Accept writes the acceptance for that file, its parser or the library. A file acceptance covers the value in that file's part of the report only; parser or library scope covers the whole report.
- **Anonymizer key…**: the library's key, its anonymizations' originals and reverse mappings are kept in this browser, in an IndexedDB database of their own (`gottp-anonymizer-keys`) keyed by library `id` (`editor/js/key-store.js`), never in the working copy, a library folder or a zip. **New key** makes one (asking first: its fakes won't match another key's); **Export key file…** and **Import key file…** move it as the same key file `gottp anonymize key export` writes (64 hex digits and a newline), so the editor and the command line can share a key. A key is never replaced by a different one. Anonymizing with no key fails and says how to create or import one. Each key records the library it was made, imported or last confirmed for: a folder (by name) or one working copy (each import is a new one, noted as from a zip). The key is found by the library `id`, which an imported zip controls, so when the library open isn't that one the editor asks before anonymizing with the key (see the risk under [Keys, originals and `gottp anonymize`](#keys-originals-and-gottp-anonymize)); yes records this library as the key's, and no anonymizes nothing. **Export originals…** saves the originals and reverse mappings kept for the library as a JSON file of your own (`anonymizer-originals-<id>.json`: each run's mapping, and each original file base64-encoded; it holds real values, so keep it out of the library), and **Discard originals** drops them from the browser for good after asking; the key stays.
- **The Generate panel's save** (see [The Generate panel](#the-generate-panel)). `LibraryMode.saveGenerated({platform, software_version, command, template, schema, provenance, samples})` calls `library.SaveGenerated`, which derives the parser folder from the identity (shown to the person), and returns the same file set as MCP `save_parser` (template, schema when given, manifest with the generator's provenance, `created`, no stamp) plus the samples used, each with a manifest entry (software version asserted, or unknown). It never writes approved output or `guard.yaml`, so the samples stay unapproved. A parser at that folder already is replaced only after asking: its provenance is recorded as `provenance.previous`, its manifest is edited in place (comments, sample entries and sensitive tags stay), and its samples, approved outputs and schema (unless a new one is given) stay. A sample name it has already with other text is refused, and so is a platform with no `platform.yaml`.

  The provenance it records is the one given, checked: `generator` (`heuristic`, `model` or `hybrid`; empty is `model`, and `human` is refused), `model_id` and `model_version` (a `model` or `hybrid` template needs a `model_id`; a `heuristic` one names no model), `generator_version`, `allowlist_version` (the template allowlist version the template was checked under; empty is the latest, and a version this gottp doesn't know is refused) and `reference_doc` (`name`, one line of printable text, and `hash`, `sha256:<64 lowercase hex>`; never the text). `accepted`, `gottp_version` and `human_edited` are never set, so every save (`heuristic`, `model` or `hybrid`) is unapproved until a person approves it.

### The Generate panel

The ✨ **Generate** panel on the rail proposes a template, checks it through the engine and, with a library open, saves it as a generated parser. It follows the design picked in [#48](https://github.com/roc-ops/gottp/issues/48) (variant A) and the generation rules of [#37](https://github.com/roc-ops/gottp/issues/37). The logic is `editor/js/generate-panel.js` over `editor/js/generate-core.js`; every verdict is the engine's (`engineCheck` and `engineParse` on a one-parser library built around the candidate, as a generated template, so the template allowlist applies).

- **What it generates from.** In the scratch pad, the input tabs that hold text. With a library open, the open parser's samples (with their unsaved edits); **New parser…** in the panel runs the Library's New parser step, after which the panel generates for the new parser's samples. One sample shows "generalization unverified". A [multi-input parser](#the-editor-and-multi-input-parsers) has nothing to generate from: Generate is off on it, with a note, until [#37](https://github.com/roc-ops/gottp/issues/37); Infer schema works on it.
- **Candidates.** **✨ Generate** always runs the heuristic (instant, no download). The heuristic never writes a sample's text into the template where it would read as template syntax: `&`, `<` and `>` are written as entities, so tag-like text (`<group>`, `</b>`, `<br/>`) is escaped literal text (`Members: &lt;group&gt; {{ members | DIGIT | to_int }} ports` for the sample `Members: <group> 5 ports`), which gottp and Python TTP read as text, not as a tag (#499). A word holding `{{` or `}}`, which can't be escaped, is captured on a data line and ignored with a literal `ignore("<regex>")` on a void line (quoted with `'` when the word holds `"`). One limit: such a word on a void line can't be written in `ignore()` when it holds `|` (which splits a variable's functions) or both `"` and `'`, so that line is left out of the draft and gate 1 reports it as an `unmatched-line`; ignore it by hand. A table header may be stacked over any number of lines: each column is named from the words over it on every header line, top to bottom (`RxPwr` over `(dBmv)` is `rxpwr_dbmv`), and each header line is a void line as written, with its indent. A header word belongs to the column of the rows it overlaps most. A word over no column names the nearer of the two columns beside it that no other word of its own line is over, at any distance (`WTR` over `(sec)`, to the right of their values); failing that, the nearest column when it is one space away; else nothing, so a header column with no data under it gives no variable. A data column with no header word is a column of its own, `col<i>`, unless some row has a single space between it and the column to its left (one cell, such as `uplink-a core`), when it is part of that column. The bottom header line has two or more words that start or end where the first row's do, as a one-line header must. A line above it is part of the header only when its words sit over the rows' columns (at most one word spanning two columns, two or more over exactly one; a single word only when indented further than the rows). No header line holds `:`, `;` or a `..` run, and a line above the bottom one is not part of the header when what follows its first word differs where it occurs again (a value: `Mode auto` in one sample, `Mode fixed` in another). These keep banners, less indented headings, label: value lines, dot-leader lines, `;;;` comments and value lines that vary out of a stacked header. They don't catch a label value line that reads the same everywhere and sits over the columns (one sample with `Mode   auto` over `Port   Rx   Tx`): that line is read as a header line. The rows under a stacked header end at a line holding a word that ends in `;`, with fewer than half the first row's words, or starting with a plain word where the first row starts with a value (`Total  400  600`); that line is a statement line, so it neither becomes a row nor loosens the first column's pattern. A line with the same token types as a row taken is always a row, and the rows never end where the lines left would repeat a shape, so the rest never becomes a second table matching the same lines. A line directly above an indented stacked header doesn't make the header a section's body. A number in a statement line is named from the words before it in its own segment, split on `;`, `,`, `|` and the previous value, and from its unit when the word after it ends the segment (`online cm 3 ; offline cm 0` gives `online_cm` and `offline_cm`, `MTU 1500 bytes,` gives `mtu_bytes`). Rows with no header that start with a value and have three or more words are one table when they have the same number of words, the same first word type, and differ in the type of at most a third of their words: a cell that is a word in one row and a number in the next is the same column, and the column takes the wider type (#520). A statement line that is a row of a headerless table at the same level by that rule (checked against the table's first row, not by word count alone) is one more row of that table (one `via` line under one route, two under the next), so the two don't both match every such line; `192.0.2.1 is directly connected now` stays a statement line beside rows of five numbers. A one-line header over rows of different word counts (values with spaces, empty cells), or with a rule line (`---  ------`) under it, slices its rows at its own cell positions (#513), when two or more of its words are words, it has two or more cells (or the rule line) and no row holds one of its words where it is. The columns are the rule line's dash runs, else the header's cells (words one space apart), each split before a word where fewer rows run a word across the space before it than start a word under it (`Speed Type` over `auto 10/100BaseTX` is two columns, `MAC Address` over a MAC is one, and a bracketed unit stays with its word: `Age (min)`); a column of the rows' that no header word is over or next to is a column of its own, `col<i>`. A row with as many chunks (runs of words one space apart) as there are columns has one per column, in order. Otherwise a word belongs to the column whose header it overlaps most, a word under none goes with the words before it in its chunk (before the chunk's first word under a header, to the nearest column), so a value that fills its column one space before the next is split between them (`Half Duplex 2950-S notconnect`). Cells keep their order: one that would land at or left of the previous cell's column goes to the next column (a cell overflowing its column pushes the rest right), or, past the last, joins the last cell. When most of a column's cells hold two values two spaces apart, its header is split once at the word over the second. A column with a value of several words is captured with `re("\\S+(?: \\S+)*")`, greedy, so a cell ends where two spaces end it (`Trunk Example`, `1000BaseSX SFP`); one whose cell still overflowed with `re("\\S+(?: +\\S+)*")`. The table is one list group with one line per first and last column a row has; a column between them that some row of that shape leaves empty is optional (`re("(?:…)?")`, with no `to_int`/`to_float`), so an empty cell leaves its field empty. An optional cell can still take the next column's value (it is tried with a value first), and a line with optional cells can read a row of a narrower shape (a row with no `Type` read as `duplex=8, type=a-1000`), so the heuristic simulates each line on the sample rows: rows a line reads with values in the wrong fields go on a line of their exact columns, with no optional cells, and the rows that made a line's skipped columns optional go with them. Of a group's lines that match one sample line TTP keeps one (the first in an open record of the group, the last before the sample's first record), so the lines are ordered, widest first where nothing else decides, so that each row is read by a line that reads it right; a line no order keeps from misreading a row goes in a group of its own (`ports_2*`), so gate 1 reports the double match instead of the values shifting in silence. Only the samples' rows are checked: a template built from one sample can still read a row of another sample shifted when that row's shape is new to it (an empty cell before a cell of several words). Words wholly left of the header's first column, in half the rows or more (the `*>` status codes before `Network`), are a column of their own, and data columns one space apart that no header word is over (`* >` over `* #`) are one column. Rows with no header that have one word per column take them in order. Where lines of two groups match a sample line, a cell column of a line is also narrowed to its own values' word counts, and an optional word column to the shape of its values that aren't empty. Rows of `key=value` words (up to three words before the first key, then two or more pairs) are one list group, `entries*`, with one line per key sequence (#519): each key stays literal text glued to its value's capture (`name={{ name }}`, `mac-address={{ mac_address | MAC }}`), named from the key; a value runs to the next `key=` (`name=ether3 UniFi1`), or to the next key it can when it holds `=` itself; an empty one (`private-key= `) is optional; a key a row repeats (`tag=a tag=b`) is `<name>_2` the second time; a key with a digit (`l2mtu=`) is captured as `<name>_key`, since gate 1 wants every digit captured; a leading number (`0`, `2:`) is `index` and the other words before the first key are `flags`. A header-less table's columns are named by their values (#519): `ip`, `prefix`, `mac` (also in brackets or before a comma) or `interface` (`Gi1/0/1`, `eth0`, `vlan3`), else from a literal word before them, else `col<i>`; a column that holds the same connecting word (`at`, `on`, `via`, `dev`, `metric`, …), punctuation other than `-` and `*`, or a word in brackets (`[ether]`) in every row stays literal text (`? {{ ip }} at {{ mac | MAC }} [ether] on {{ interface }}`). A padded label/value line, `<label><spaces>:<value>` (the label's words single-spaced, the colon after two or more spaces, or after one space in a run of such lines next to a padded one, the value glued to the colon or after a space), is a label/value line whose field is named from the label (`MAC Address   :0011.2233.4401` → `mac_address`, `Upstream SNR (dB)` → `upstream_snr_db`); the template keeps the colon's form (`MAC Address :{{ mac_address | MAC }}`). A label padded anywhere is read as one wherever it occurs, also with its words further apart. The label needs a word of two letters in a row; a label word with a digit (`802.1P`, `US v6Data`) is captured as `<field>_label`, since gate 1 wants every digit captured; a `"` or `|` in it is written `\\x22` or `\\x7c` in its `re()`, since a `"` would end the argument and a `|` would split the variable's functions. An indented label is named with the label above it (`total_us_data_us_v6data`). Its value is one field, whole, unless it is clearly typed: a single word takes its type; two or more numbers with units (`1075 packets,196224 bytes`, `0 d, 0 h, 11 m, 54 s`) give one typed field per number, named from the label and the unit (`total_us_data_packets`); numbers with only punctuation between them (`38 : 330351 : 442`), or the same words around numbers in every occurrence (`6 dBmV`), give one typed field per number; and a value followed, after two or more spaces, by a second label and its value (`707b-e8e9-d329      State : STALE`) gives a field for each. Anything else stays one field captured whole (`re("\\S+(?: +\\S+)*")`): per-channel values with any number of columns, a list (`1:0/0.3/0, 1:0/0.1/0`), `{Frag=Y, Concat=Y}`, a long description, a timestamp; an empty value (`Unusable channel list   :`) is an empty string. Padded lines make records: a record starts at the first padded line and again at each line with that line's label, with or without a blank or separator line between, and a table or section ends it. After a separator line, a label the open record already has starts the next record, one that lacks its first label, instead of adding to the record before it. Records led by the same label are one list group named from that label (`mac_addresses*`) with `_start_` on it; a single record is a group `info` (inside a section, the section's own lines). A block after a summary block whose first label occurs once starts its own record type, and single-record types that share a label are one group, so two groups never match one label. The prompt and separator lines stay in the void group, except where a record lacks its first label: TTP would add such a record's values to the record before it, so when the separator is the same text before every record that has one and the void group's line for it matches no other line, that separator line moves into the record group and starts each record too (`************ {{ _start_ }}`, then `MAC Address :{{ mac_address | MAC | _start_ }}`) (#509). The heuristic then checks its own template against every sample line (by simulating the line patterns word by word, never with one regex per line, and trying each sample line only against template lines of its indent and word count, and its first word when that is literal, so it returns in bounded time on any input: #523; every simulated match counts against a fixed step budget, and past it the heuristic builds the template again without the checks, which is near-linear in the input). It never writes a catch-all line (only ORPHRASE captures and no literal word of two letters in a row before or after them): such a line is rebuilt from the lines it was made from, one line per word count, with a one-word line taking its value's shape (`ACT_OUT` → `re("[A-Za-z][A-Za-z_-]*")`), and digit-free lines that still have nothing to anchor them go to the void group (#521). Where lines of two groups match one sample line, the line that sample line wasn't made from takes a shape on a word capture that keeps all its own lines and drops the most of the other group's (`re("[a-z]+")`, a shared prefix such as `re("interface=\\S*")`), the widest when several drop as many; where no shape separates them, both stay and gate 1 reports the double match. A variable a record would get twice (a line repeated inside one record, such as several `via` lines under one route) collects every value with `joinmatches | to_list` (#522). `exclude("<word>")` is kept only when the word is on a sample line that only the void group matches, as the allowlist requires (#522). A `label: value` line holding several pairs (a label at the line's start and after each `,`, `;` or run of two or more spaces: `NAME: "3640 chassis", DESCR: "3640 chassis"`, `groupname: GROUP1      security model:v3 priv`) gives one field per pair, named from its label; a label that comes again on the line is another field, `<name>_2`, and text inside quotes holds no label. A quoted value is captured between its quotes, spaces included (a quoted value empty in every line keeps its `""`); an empty value (`PID:      ,`) is optional in that line's form only; numbers with units (`86400 Seconds`) are typed fields as in padded records; and a label is one field in every form of its line (with or without a later pair). A value may be glued to its colon only after a run of spaces, and never as a MAC or time (`aa:bb:cc:…`); a value set apart by spaces that holds two spaces itself (`Port: Gi1  Mac:de:ad:…  Vlan:10`) keeps the line as it was read before. A line is read as before when one of its labels has a digit (`OM3:`) or a value before a `,`/`;` holds one itself (`Path type: external, path is valid, not best reason: …`) (#517). A heading line before repeated blocks (a timestamp) keeps its own group; the blocks' lines go to the blocks' group (#517). Three or more label lines whose colons line up (labels right-aligned on the colon) are one block at one level: the deeper indent only pads a shorter label. The block ends where one of its labels comes again after another label (a label continued on consecutive lines, `Tagged Ports:` over `Tagged Ports:`, doesn't end it), so labels repeated under each parent stay nested (`VRF:` over `Peer:` and `AS :` per peer), and a first line shallower than the rest whose own label ends the block (`Interface:` over aligned `Speed:`, `Mode :` per interface) starts a section. A `Label:` line whose value is column names (words, in two or more cells set apart by two or more spaces) over aligned rows is that table's header when that value is the same text in every block and the line holds fewer than two `label: value` pairs with a value (`Mode: access   State: up` is pairs), the label naming the first column, so the rows are one group nested in the section. Rows whose digit-free single-spaced values (`Slow periodic`) make more words than the header has cells are sliced at the header's cells, and a line of such a table that reads its own rows into the wrong cells has its cells narrowed to their values' word counts (#515). The model, Qwen2.5-Coder-3B through WebLLM (about 1.75 GB), is opt-in: **Download model** first calls `navigator.storage.persist()` and checks the storage estimate, then downloads once per origin (the browser caches it); nothing downloads without that click. Once it is loaded, Generate adds a **model** candidate and, only when the heuristic's draft fails gate 1, a **hybrid** candidate: the model refining that draft with its gate 1 failures as feedback. Each candidate is checked (gate 1, and gate 2 when a schema is bound) and ranked (gate 1 passed, fewer unmatched lines, more digit-bearing tokens captured, fewer groups); the best is loaded into Template, and any other can be loaded instead. The model runs in the browser: no sample text leaves it.
- **Failures.** The loaded template's gate 1 (and gate 2) failures are listed in the panel and in Problems, and the rail shows their count; clicking one shows the sample line (switching the input tab or sample). **Refine with feedback** sends the current failures and your note to the model; a refined heuristic draft becomes `hybrid`. Or edit the template by hand: the panel re-checks it as you type.
- **Schema (optional).** **Infer schema** runs the schema inferrer (`(*parser.Parser).InferSchema`, the bridge's `engineInferSchema`) over the template and samples, binds the inferred module (the template's `yang=`), adds it to the YANG modules, and turns on gate 2. A library parser's own `schema.yang` is gate 2 until a schema is inferred. With no generated candidate in Template (before any Generate, or after opening another parser), Infer schema binds the schema only: gate 2 runs on the open template as feedback, and Save here stays off ("Generate a template first"); library mode's **Save parser** saves the open template as it is, with its own provenance. With a library open, the bound schema is one of the parser's unsaved edits, beside the template's `yang=` bindings, for single-command and multi-input parsers alike ([#536](https://github.com/roc-ops/gottp/issues/536)): the parser shows as unsaved, opening another parser and coming back keeps it (the panel shows it bound again), the library's verdict (the Library panel and the status bar) checks gate 2 against it, as it checks the edited template, and **Save parser** writes it as `schema.yang` with the template, in one change set; the panel's own Save writes it too. A bind or unbind runs the verdict once. Unbind drops it from the parser's edits, and the template keeps its `yang=` bindings: while a template binds `yang=` paths and the parser has no schema at all (none saved, none bound), its verdict runs no gate 2 and says so ([#494](https://github.com/roc-ops/gottp/issues/494)): the status bar's verdict ends with "(no schema.yang)" and its tooltip explains, the Library panel shows the note above the failures, and Problems has an info row (clicking it opens the Generate panel). Approve works on the parser as saved, so save a bound schema before approving. Opening another parser (or closing the library) while Infer schema runs drops its result, with a note: neither the schema nor the template it inferred lands on the parser open now ([#541](https://github.com/roc-ops/gottp/pull/541)).
- **Reference doc (optional).** A pasted text box with a name. It goes into the model's prompt cut to what the model's context window leaves after the instructions, the samples and the reply (not a flat character count); the panel says how much fits. Only its `name` and `hash` are recorded in provenance, and only for a candidate whose prompt held it.
- **Save** (library only) stays disabled until gate 1 passes, and gate 2 when a schema is bound or the parser has one, and while the parser's samples have unsaved edits. Only a candidate this panel generated (or refined) in this session, for the parser open now, can be saved: text pasted into Template, or a template left from another parser, never becomes a generated one. It writes the template through `saveGenerated` with the candidate's true `generator`, the model's ids, the allowlist version it was checked under and the reference doc's name and hash: a generated parser, unapproved whatever its generator (heuristic, model or hybrid) until a person approves it with **Approve parser**. Saving over a parser asks first (the earlier provenance is kept as `provenance.previous`). In the scratch pad there is no save: **Copy template**.
- **Nothing is replaced silently.** Generating, or loading another candidate, asks first when Template has edits the panel didn't make, or shows a human-made parser's template. Saving a template edited by hand since it was loaded asks too: it is saved with the candidate's generator, unapproved, and gate 1 judges it as generated.
- The ⌘K palette has the panel's actions (`Generate: …`) while each can run.
- **Add sample** (**+** on the sample tabs, Library → Add sample…, or the ⌘K palette) is `gottp sample add` in a form: the sample's name, its text (pasted, or loaded from a file and kept byte for byte, CRLF line ends and a byte order mark included; a file that isn't UTF-8 or holds NUL is refused), its software version, how the version is known (asserted, from an evidence file, or unknown; a known version has no default, as the command asks for `--evidence` or `--asserted`), the evidence file, and expect empty. Loading a file suggests the name from the file's, cleaned. The editor checks the name rule and a clash at once; the engine (`engineAddSample`, `library.AddSample`) decides the rest and refuses a name the sample guard flags (an address, a MAC, an email or a dotted host name), as the command does. Its refusals show in the form, as the engine words them, and the form stays open. The new sample, its evidence and the manifest with the new entry are written as one change set, made from the parser's files as read (refused when any changed since), and every path is checked to be inside the parser's folder and not an approved output or `guard.yaml` before anything is saved. The sample opens as a new tab, unapproved (○), with the guard's marks and Problems rows (Accept…, Anonymize…) as for any sample; the bridge's result also carries the guard's findings in the new files, as `gottp sample add` prints them. Adding a sample approves nothing and changes no provenance, so a generated parser no person approved stays unapproved.
- **New parser…** (Library panel, or the ⌘K palette) is `gottp parser new` in a form: platform (the library's platforms are offered, spelled as their `platform.yaml`), software version, command and template, and an optional first sample (the Add sample fields). The engine (`engineNewParser`, `library.NewParser`) derives the folders, writes `manifest.yaml` with `provenance.generator: human` and `created`, `template.ttp`, and `platform.yaml` for a new platform, and with a first sample adds it as Add sample does, in the same change set. It refuses a parser that exists already (under any spelling that cleans to its folder), a platform spelled otherwise than its `platform.yaml`, a template that doesn't compile with `Sandbox`, and a platform, version or command the guard flags; the refusal shows in the form as it is. Every file must be new (the save is refused when one exists by then). The new parser opens afterwards. For a parser that reads several commands, see [The editor and multi-input parsers](#the-editor-and-multi-input-parsers); **Save scratch pad as parser…** opens this form from the scratch pad.

**Deploys and the browser cache.** `gottp.wasm` and `wasm_exec.js` are not committed: the Pages deploy builds them (`make -C editor build`, with `GOTTP_VERSION` the release tag on the commit it deploys, if any), then stamps the URLs. `editor/index.html` loads every local script and stylesheet with a build stamp, `?v=dev` in the source, which the Pages deploy replaces with the commit it builds; `wasm-bridge.js` passes its own stamp on to `wasm_exec.js` and `gottp.wasm`. A browser holding an earlier deploy's files in its cache so fetches this deploy's, instead of starting with old and new modules mixed.
