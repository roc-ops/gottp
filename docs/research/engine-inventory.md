# Engine inventory: gottp vs the editor prototype's JavaScript

Research for [roc-ops/gottp#435](https://github.com/roc-ops/gottp/issues/435) (map [#433](https://github.com/roc-ops/gottp/issues/433)). Feeds the shared engine boundary ticket.

**Sources read (2026-12-01):**

- gottp `main` at `f0daada7` (`gottp.go`, `internal/yang/`, `internal/compiler/`, `editor/wasm/main.go`, `editor/js/wasm-bridge.js`, `editor/internal/yangcheck/`). Line numbers below are at this commit.
- Prototype: `editor/js/prototype-generation.js` on branch `prototype/editor-generation` (tip `42c58950`, branched from `main` at `c637e264`, so it runs on the current engine). Written as `proto:L<n>`.
- Decisions: #41 (gate 1, with its 2026-12-01 header addendum), #42 (template allowlist), #43 (artifact), #44 (schema inferrer), #38 (YANG validator), #48 (editor integration).

**Verified by running code:** `go test -run 'YANG|Yang|SourceMap|Sandbox|Validat' .` and `editor/internal/yangcheck` both pass at `f0daada7`. Throwaway probes (not committed) checked the source-map facts that gate 1 depends on. They are listed under "Probe results".

## Summary

| Capability | gottp Go API | gottp CLI | WASM bridge | Prototype JS | Nowhere |
|---|---|---|---|---|---|
| Gate 1: compile | yes (`CompileTemplateWithOptions`, `ValidateTemplateWithOptions`) | — | yes | uses the bridge | |
| Gate 1: unmatched lines | raw data only (`SourceMap`) | — | raw data only | **rule: yes** | |
| Gate 1: void/data double match | raw data only | — | raw data only | **rule: yes (fragile)** | |
| Gate 1: uncaptured digit tokens | raw data only (`VarRange`) | — | raw data only | **rule: yes** | |
| Gate 1: catch-all captures | — | — | — | **rough regex** | rule 4 (ignore patterns) |
| Template allowlist | — (Sandbox is the safety layer, not the subset) | — | — | **rough regex, partial** | full #42 allowlist |
| Gate 1: no lines outside a group (rule 7) | — | — | — | — | **yes** |
| Gate 2: schema validation | **yes** (`ParseWithValidation`, `yang=`) | — | **yes** (`parseTemplate` 4th arg) | uses the bridge | |
| Gate 2: warnings count as failures | gives `Warnings` separately; policy is the caller's | — | passes them through | **policy: yes** | |
| Schema inferrer | — | — | — | **stub, contradicts #44** | real inferrer |
| Self-validating parser loader/checker | — | — | — | — (Save only shows a toast) | **yes** |
| `yang=` binding | **yes** (reads it) | — | yes | **writes it** (regex rewrite of template) | Go writer |
| Expected-output comparison | — (`internal/deepdiff` is TTP's output function, internal) | — | — | — | **yes** |

gottp has **no CLI at all**. No `cmd/` directory exists, and the only `package main` outside `examples/` is `editor/wasm/main.go`. Every rule above that turns engine output into a pass or fail is in prototype JavaScript or not written yet. gottp supplies only the raw data: compile errors and warnings, source map, validation results.

## gottp surface the gates are built on

### Go API (`gottp.go`)

- `func CompileTemplateWithOptions(templateText string, options *CompileOptions) (*CompiledTemplate, error)` (gottp.go:316).
- `func ValidateTemplateWithOptions(templateStr string, options *CompileOptions) (warnings []string, err error)` (gottp.go:43). This compiles only and returns compile warnings.
- `CompileOptions.Sandbox bool` (gottp.go:133). It refuses file and network access and printing, and tightens macro limits. #42 makes this the safety layer for generated templates. It does **not** refuse macros, `<vars>`, `<lookup>` and the rest. That job belongs to the allowlist.
- `func (ct *CompiledTemplate) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error)` (gottp.go:883).
- `ParseOptions` (gottp.go:1446): `YANGModules *YANGModules` (:1451), `YANGStrictListKeys bool` (:1462), `EnableSourceMap bool` (:1463).
- `ParseResult` (gottp.go:558): `Data`, `ValidationResults map[string]*yang.ValidationResult`, `SourceMap *SourceMap`, `KeyFields`, `KeyOrder`.
- Source map types (gottp.go:648-712): `SourceMap{Inputs map[string]*InputSourceMap}`, then `InputSourceMap{Lines []*LineMapping; File}`, then `LineMapping{LineNumber int /*0-based*/; Matched bool; Matches []*MatchMapping}`, then `MatchMapping{StartCol, EndCol int; GroupName string; PatternIndex int; Variables map[string]*VarRange; ResultPath; Template; TemplateIndex}`, then `VarRange{StartCol, EndCol int}` (EndCol is exclusive).
- `YANGModules{Modules map[string]string; Files; URLs; Features}` (gottp.go:1356).
- `yang.ValidationResult{Valid bool; Errors, Warnings []*ValidationError}` and `ValidationError{GroupName, Path, Message, Field, Input string; Line, Column int}` (internal/yang/errors.go:6-55). The type sits in an `internal` package, so callers can read its fields but cannot name the type.
  - **Update to #38:** `Input`/`Line`/`Column` are now filled in when `EnableSourceMap` is on. The probe shows `Line: 2, Column: 73`.

### WebAssembly bridge

- `editor/wasm/main.go:740-758` exports `gottp.{compileTemplate, compileTemplateWithOptions, parseTemplate, loadYANGModule, loadLookup*, listFunctionSets, format*, shortTagSpans}`.
- `parseTemplate(compiledJSON, inputsJSON, varsJSON, yangModulesJSON?, cacheKey?, enableSourceMap?, lookupsJSON?)` (main.go:142). It always calls `ParseWithValidation` and returns `{result, validationResults, sourceMap?, templateNames?}` as JSON strings. In JavaScript it is wrapped as `wasmBridge.parseTemplate(...)`, which returns `{data, validationResults, sourceMap}` (wasm-bridge.js:222).
- `compileTemplate(text)` (main.go:81) calls plain `gottp.CompileTemplate`, with **no Sandbox**. Only `compileTemplateWithOptions` (main.go:487, sandbox at :527-536; wasm-bridge.js:150) can turn Sandbox on.
- `loadYANGModule(name, content, loaded?)` (main.go:440) now runs `editor/internal/yangcheck.Check` (yangcheck.go:27), so invalid YANG is rejected. **Update to #38**, which said the editor never parsed it.
- The serialized compiled template (`compileTemplate`'s `compiledJSON`, from `SaveCompiledTemplate(ct,"json")`) exposes groups, `Attributes` (including `void` and `yang`), patterns and each variable's `Functions`. This is an undocumented, unstable way to inspect a template, but it is the only structured view of a template that JavaScript has today.

## Per capability

### Gate 1

**Where:** prototype only, in `gate1(template)` (proto:L112-158), `allowlist(template)` (proto:L101-111), `failureList(g)` (proto:L160-172), and `runOn` (proto:L94-100), which is compile + `parseTemplate` with the source map on.

| #41 rule | Prototype | gottp | Gaps |
|---|---|---|---|
| 1 compiles | compile error becomes a failure (proto:L152-154) | compile error | Prototype compiles **without Sandbox** (`wasmBridge.compileTemplate`, proto:L95), which #42 requires. It ignores compile warnings, including the warning for a function gottp skips. |
| 2 zero unmatched lines | each non-blank line with `!Matched` fails (proto:L129-131); separator lines get their own reason (`SEP`, proto:L92) | `LineMapping.Matched` | Blank lines are exempt, as #41 says. The probe confirms gottp reports them as `Matched:false`. Only `Default_Input` is read. A template line with no variable never matches, and gottp says nothing about it ([#430](https://github.com/roc-ops/gottp/issues/430), still open; the probe confirms no compile warning). |
| 3 ignored = void-group match | a line is treated as ignored when its matches have **zero variables** (proto:L140-141), not by group | `MatchMapping.GroupName` is `""` for an **unnamed** void group | The source map has **no void flag**. A named void group (`<group name="hdr" void="">`) reports `GroupName:"hdr"` (probe). So the prototype's double-match test, `!m.GroupName` (proto:L136), misses named void groups. A Go gate can use `isVoidGroup` from the compiled tree (`internal/compiled/tree.go:75`). |
| (addendum) void/data double match | fails a line matched by both an empty-name group and a named group (proto:L136-139) | both matches appear on the line (probe: `["" vars=0, "interfaces*" vars=6]`) | Same named-void-group gap. Also, the fix the addendum recommends, `exclude("<header word>")`, is a filter, and #42 bans filters. The prototype's allowlist doesn't flag `exclude`, so the two decisions conflict unnoticed. `_headers_` is still open ([#432](https://github.com/roc-ops/gottp/issues/432)). |
| 4 ignore patterns literal/separator only | — | — | **Nowhere.** |
| 5 no catch-all capture | regex on the template text: `_line_` anywhere, plus a line that is only `{{ x \| ROW/PHRASE/ORPHRASE }}` (proto:L104-108) | — | Flags `_line_` even inside void groups, which #41 allows. Misses an arbitrary-text `re(...)`. Misses a lone catch-all when the line also has literal text. Doesn't check "only capturing variable" against the compiled variables. |
| 6 every digit token captured | for each `\S+` token with a digit on a non-void matched line, it must fall inside some `VarRange` (proto:L142-147) | `MatchMapping.Variables` give the ranges | Works on token positions in the sample. Compares `EndCol >= b-1` against gottp's exclusive `EndCol`, which allows one column of slack. |
| 7 no lines outside a group | — | — | **Nowhere.** |
| failure structure | `{kind, sample, line, text}` (proto:L160-172) | — | #41 wants rule, sample, line numbers **and template line**. The prototype has no template line and no rule id. |

### Template allowlist (#42)

**Where:** prototype only, and partial (proto:L101-111). It flags any tag other than `<group>` (so the allowed `<template>` wrapper is wrongly flagged) and `macro|set|lookup|rlookup|replaceall|resub` on any line.

**Missing everywhere:**
- the attribute allowlist (`name`, `void`, `method="table"`, `yang`);
- the function allowlist (rewriters such as `replace`, `sformat`, `strip`, `record`, and filters such as `equal`, `contains`, `exclude`);
- `ignore` and `_line_` only inside void groups;
- `re("<literal>")`;
- nesting of at most 3 levels;
- group `macro=`;
- the split between a gate-1 failure (generated template) and a warning (human-edited template);
- versioning of the allowlist;
- the gottp-vs-Python-TTP portability test #42 calls for.

gottp has `Sandbox` (safety) and `listFunctionSets` (WASM), but no allowlist check. The compiled template's `Groups[].Attributes` and `Patterns[].Variables[].Functions` (internal/compiler/compiled.go:167-177) hold everything a Go check needs.

### Gate 2: schema validation, warnings as failures

**gottp:** complete as an engine (see the API above). `ParseWithValidation` gives an entry for every `yang=` group, including groups with no records. Errors set `Valid=false`. Warnings do **not** change `Valid`: unknown field, a path one level too high (#38), a list key missing from entries, an unknown feature.

**Prototype:** policy only (proto:L121-125, L155). It collects `Errors` and `Warnings` from every sample, and gate 2 passes only when both are empty. The probe agrees with #48: a renamed capture gives one "Required field" error and one "not defined" warning per record.

**Gaps:**
- The warnings-count-as-failures rule exists only in JavaScript.
- `HasErrors`/`HasWarnings` exist, but there is no "strict" flag or exported result type.
- gottp still ignores `pattern`, enums, keys and `fraction-digits` (#38, #44). Gate 2 can't use them.

### Schema inferrer

**gottp:** nothing. There is no Go API and no CLI. Only the glossary term exists (`GLOSSARY.md`, #429).

**Prototype:** `inferSchema()` (proto:L270-299) is a stub, labelled "not the planned Go inferrer" (proto:L12-13). It walks the **output JSON** of the active sample only. Against #44:
- It takes types from **sample values** (`Number.isInteger`), not from the template. #44 forbids this.
- It emits only `int64` or `string`. There is no `decimal64`, no `leaf-list`, and no IP/MAC pattern typedef.
- It puts flat top-level `list … { config false; }` with no `config false` container, and has no nested lists.
- `mandatory` is counted over one sample's output, not over "every match across every sample".
- Lists are named after output keys, not group names.
- The module name and namespace follow the #43 rule (proto:L284-290), but `clean` keeps `.` (for example `15.2-4-e10`). This is fine in a YANG identifier, but per the map's evidence a `.` in a `yang=` path is read as a separator.

### `yang=` binding

**gottp (reads it):** the group attribute is a gottp extension (`GroupAttrExtensions`, internal/compiler/calls.go:1123), read in `internal/compiled/runtime.go:1264,1530`. It is documented in doc.go:131. The path names the list each match maps to (#38).

**Prototype (writes it):** `addSchemaToYang()` (proto:L301-318) loads the inferred module through the editor's YANG loader. It then rewrites the template text with a regex, adding `yang="<module>:<list>"` to each `<group name=…>` whose name (minus `*`) matches a `list`.

**Gaps:**
- There is no Go function that writes `yang=` into a template. #44 assigns this to the inferrer.
- The regex rewrite ignores nesting and a group that already has `yang` with a different value.

### Self-validating parser loader/checker

**Nowhere.** There is no manifest type, no folder or zip reader, no JSON Schema for the manifest, no CLI command, and no WASM export. The prototype's `accept()` (proto:L319-327) enforces "gate 1 passes, plus gate 2 when bound", then only shows a notification ("Prototype: would save …"). The checker #43 describes needs:
- gate 1 and gate 2 (both JavaScript today);
- an exact expected-output comparison (missing);
- a failure report.

None of these exist in gottp.

### Expected-output comparison

**Nowhere.** The prototype stores no expected output. gottp's `internal/deepdiff` (internal/deepdiff/deepdiff.go) ports DeepDiff only for TTP's `deepdiff` **output function**. It is internal and not exposed as a compare API, though it could serve as a base for a diff in the failure report. `KeyOrder` (gottp.go:605) and `marshalResults` (editor/wasm/main.go:338) bear on making a stored `expected/*.json` byte-stable. #43 says the comparison is "exact", and the spec has to decide whether that means JSON-equal or byte-equal.

## Probe results (throwaway Go tests on `f0daada7`, not committed)

Sample: a 5-line `show ip interface brief` (header, 3 rows, 1 blank line), synthetic addresses.

- Template: void header `… Protocol {{ _start_ }}` + data group with `exclude("Interface")`, `Sandbox:true`.
  - Source map: line 0 `[""(0 vars)]`; data lines `["interfaces*"(6 vars)]`; blank line `Matched:false`.
- Without `exclude`: line 0 `["" (0 vars), "interfaces*" (6 vars)]` and a fake `{"interface":"Interface",…}` record. The double match is visible in the source map.
- Named void group: line 0 shows `GroupName:"hdr"`, not `""`.
- Schema whose mandatory leaf is `proto` while the template captures `protocol`:
  - 3 errors "Required field 'proto' is missing in item N";
  - 3 warnings "Field 'protocol' not defined";
  - each with `Input`, `Line` and `Column` set.
- `ValidateTemplateWithOptions` on a group line with no variable (`Total`), Sandbox on: no warnings, no error (#430).

## Gaps the boundary ticket must place

1. **A Go gate-1 checker.** It must cover all 7 rules plus the double match. It should key void groups by the compiled group, not by `GroupName`. Failures need a rule id, sample, line and template line, and it needs a Sandbox compile. None of this exists in Go. The prototype JavaScript is the only reference, and it has the bugs listed above.
2. **The template allowlist** as a versioned Go check over the compiled template, with failure or warning depending on generator kind.
3. **A gate-2 strict result** (warnings fail) in Go, so the CLI, MCP and editor share one policy.
4. **The schema inferrer** (Go + WASM export), including writing `yang=`. Not started.
5. **The artifact loader/checker** (manifest, folder or zip, expected-output compare, failure report), plus the first gottp CLI binary. Not started.
6. **WASM exports** for 1-5. Today the bridge exposes only compile, parse, YANG load, lookups and formatters.
7. **Decision conflict:** #41's addendum recommends `exclude`, which #42 bans. Resolve it, possibly through [#432](https://github.com/roc-ops/gottp/issues/432) (`_headers_`).
