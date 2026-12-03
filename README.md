<img src="editor/favicon.svg" alt="GoTTP icon" width="72" height="72" align="right">

# Go TTP - Template Text Parser for Go

A Go implementation of the Template Text Parser (TTP) library, providing semi-structured text parsing using templates with enhanced features.

## Features

- **TTP templates**: reads Python TTP 0.10.1 templates and syntax. Most templates give the same results; the known differences are in [KNOWN_DIFFERENCES.md](test/comparison/KNOWN_DIFFERENCES.md).
- **Stateless compiled templates**: compile once, parse many times, with no state to reset.
- **Thread-safe**: compiled templates are immutable and safe for concurrent use.
- **Macros**: Starlark (the default) and JavaScript. A TTP `<macro>` with no `language` attribute runs as Starlark, with Python built-ins and most Python-only syntax added (`is`, `**`, set literals, chained comparisons, `del`, a loop's `else`, the walrus operator). Each macro call and each parse can be limited (`MacroLimits`, `ParseOptions.Context`). gottp doesn't run `language="python"` macros, and has no `python` build tag ([#104](https://github.com/roc-ops/gottp/issues/104)).
- **Two APIs**: a Go API (`CompileTemplate`, `Parse`) and a Python-style API (`NewParser`, `AddInput`, `Result`).
- **Go functions**: register Go match, group, input, output and macro functions (`CompileTemplateWithOptions`, `ParseOptions.Functions`).
- **YANG validation**: check group results against YANG modules with `ParseWithValidation` (see the [User Guide](docs/USER_GUIDE.md#yang-validation)), or whole results with TTP's output function `validate_yangson`, ported from yangson.
- **TTP's key order**: the results keep the order Python TTP's dicts have their keys in, so outputs that print or walk a dict (jinja2, csv, tabulate, `str()`, macros) give TTP's text; the Go API reads it with `KeyOrder`.
- **Source maps**: optionally record which input lines and characters matched which template lines, for editors and debugging.
- **Streaming**: `ParseStream` emits records one at a time for large inputs.

## Status

The compliance measure is [test/ttpsuite](test/ttpsuite/README.md): TTP 0.10.1's own test suite and the gottp issue repros, replayed through gottp. Its README has the current counts.

Supported:

- Template parsing, match variables, indicators (`_start_`, `_end_`, `_line_`, `_headers_`, ...), groups, nested groups, dynamic paths, `pathchar`
- `<vars>`, `<lookup>`, `<input>`, `<output>`, `<macro>`, `<extend>` (also inside groups), `<doc>`, child `<template>` tags (one result per child), TTP's short tag names (`<g>`, `<i>`, `<o>`, `<v>`, ...) and tag names in any case
- Data loaders: `<input>` bodies are text, or `python`, `yaml` or `json` parameters; an `<input>`'s `url`, a group's `input=` path and `NewParser().AddInput` read files and directories; `<vars>` and `<lookup>` load `python`, `yaml`, `json`, `ini` and `csv`, from the tag or an `include=` file. There is no database or HTTP loader ([KNOWN_DIFFERENCES.md](test/comparison/KNOWN_DIFFERENCES.md#database-and-url-loaders)).
- Output formatters: raw, json, yaml, csv, table, pprint, tabulate, jinja2 (a subset of Jinja2; templates outside it fail to compile) and excel (opt-in: `import _ "github.com/roc-ops/gottp/excel"`). `n2g` draws yEd diagrams as N2G does; its draw.io module, `algo` layouts and SVG nodes aren't ported and fail the parse ([#277](https://github.com/roc-ops/gottp/issues/277)).
- Returners: self, terminal, file, syslog. **As in TTP, `file` and `syslog` write files and send UDP messages whenever a template that uses them is parsed, from the Go library too**, so check templates from elsewhere before you parse with them. In the browser editor (js/wasm) they do nothing. Compiling a template reads files too: `<extend template=...>` and `include=` on `<vars>` and `<lookup>` read any file the process can, and its text can show in warnings, results and errors. For template text from an untrusted source, compile with `CompileOptions{Sandbox: true}` (or `NewParserWithOptions(&ParserOptions{Sandbox: true})`), which fails the compile of a template that would read or write files, use the network, print or run Python ([#283](https://github.com/roc-ops/gottp/issues/283)).
- Match, group, input and output functions, including output `deepdiff`, `validate` and `validate_yangson` (YANG validation, ported from yangson) and Cerberus validation, except group `str_to_unicode`, which is skipped ([KNOWN_DIFFERENCES.md](test/comparison/KNOWN_DIFFERENCES.md#group-str_to_unicode)). It warns at compile time, in `functions=`, `chain=` and as a group attribute ([#251](https://github.com/roc-ops/gottp/issues/251)).
- Function arguments that are Python expressions (`set(1+2)`, `f"{x}"`), evaluated as TTP evaluates them; an expression gottp doesn't evaluate (a lambda, a comprehension) fails the compile ([#272](https://github.com/roc-ops/gottp/issues/272))
- Compile warnings for constructs gottp skips or reads differently (`GetWarnings()`)

Regexes are read as Python regexes and run on Go's RE2 engine, so backreferences and lookaround are compile errors.

Not applicable in Go: TTP's multiprocessing (use goroutines) and its lazy function loader.

## Quick Start

```go
package main

import (
    "fmt"
    "github.com/roc-ops/gottp"
)

func main() {
    template := `
<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}/{{ mask }}
 description {{ description }}
</group>
`

    data := `
interface Loopback0
 ip address 192.168.0.113/24
 description Router-id-loopback
!
interface Vlan778
 ip address 2002::fd37/124
 description CPE_Acces_Vlan
!
`

    // Compile template once
    compiled, err := gottp.CompileTemplate(template)
    if err != nil {
        panic(err)
    }

    // Use many times with different inputs - no reset needed
    result, err := compiled.Parse(gottp.Inputs{
        "Default_Input": data,
    }, nil, nil)
    if err != nil {
        panic(err)
    }

    fmt.Printf("%+v\n", result)
}
```

Output:

```
[map[interfaces:[map[description:Router-id-loopback interface:Loopback0 ip:192.168.0.113 mask:24] map[description:CPE_Acces_Vlan interface:Vlan778 ip:2002::fd37 mask:124]]]]
```

`Parse` returns a list with one item per input. Check `compiled.GetWarnings()` after compiling: unknown functions and constructs gottp reads differently are reported there, not as errors.

## Streaming mode (ParseStream)

For templates with high-cardinality output (thousands of records) and a clear repeating record boundary, `ParseStream` emits records one at a time via callback, bounding peak heap usage:

```go
err := compiled.ParseStream(inputs, nil, nil,
    func(record map[string]interface{}, srcRange [2]int, groupPath string) error {
        return handle(record)
    })
```

Returns `*TemplateNotStreamableError` (matching `errors.Is(err, gottp.ErrTemplateNotStreamable)`) on templates that don't meet the streamability criteria, and when `ParseOptions.YANGModules` is set and a group has `yang=` (streaming doesn't validate). Use `gottp.WhyNotStreamable(compiled)` (it returns `(bool, []string)`: whether the template can stream, and the reasons if not) to audit a template before calling.

Streamability requires: top-level group, no nested children, no `joinmatches`, a record boundary (`_start_` indicator or fully line-anchored patterns) with every pattern line-anchored, and per-record group functions only in `functions=`/`chain=` (no `itemize` / `expand`). The streaming path applies only `functions=`/`chain=` and `macro=`, so a group is also not streamable when it uses a group function as an attribute (`contains=`, `record=`, `expand=`, ...), `default=`, `void`, `method="table"`, `set()` defaults on a line without text, a dynamic path (`{{ var }}` in `name=`), or `default()` on its start line. A group attribute that names a custom group function (from `CompileOptions` or `ParseOptions`) makes `ParseStream` return `*TemplateNotStreamableError` too. A template either streams the records `Parse` would return, or fails up front. The one exception is merging: under a path ending in `**` (or the null path `_`) `Parse` merges the records saved at one key, as TTP does, while `ParseStream` emits each record. In a group with an `_end_` line, `ParseStream` first runs only the `_start_` and `_end_` patterns' regexes over the input to find where TTP's `run_re` cuts the group (TTP drops the `_line_` records more than one line past the last `_end_`), then streams with the cut known, so memory stays bounded and records arrive as they're matched. The first pass stops at each pattern's last match, scanning backward from the end of the input. When an `_end_` line never matches, it reads the whole input (about 7% more time on a typical template).

Measured on a 24 MB / 256K-record CMTS capture: peak heap drops from 752 MB (`Parse`) to 24 MB (`ParseStream`) — a 31× reduction.

See `docs/superpowers/specs/2026-04-27-streaming-parsegroup-design.md` for full design and rationale.

## Installation

```bash
go get github.com/roc-ops/gottp
```

## Documentation

- [User Guide](docs/USER_GUIDE.md): usage, warnings, custom functions, source maps, YANG validation
- [Migration Guide](docs/MIGRATION_GUIDE.md): upgrading from v0.2.0 to v0.3.0 and from earlier releases, and migrating from Python TTP
- [Reference documentation](docs/source/) (Sphinx; build it with `cd docs && make html`): template syntax, functions, macros ([Macro Tag](docs/source/Macro%20Tag/))
- [Known differences from Python TTP](test/comparison/KNOWN_DIFFERENCES.md)
- [TTP test suite results](test/ttpsuite/README.md)
- [CHANGELOG](CHANGELOG.md)
- [API documentation](https://pkg.go.dev/github.com/roc-ops/gottp)

## Online Editor

Try GoTTP in your browser! The editor is live at:

**🌐 [https://roc-ops.github.io/gottp/index.html](https://roc-ops.github.io/gottp/index.html)**

The online editor features:
- Real-time template processing
- Monaco Editor with syntax highlighting and auto-completion
- Multiple output formats (JSON, YAML, Table, CSV)
- Global variables and lookup tables
- Source map visualization for debugging
- Export/import configurations
- Built-in examples

## License

MIT License - see LICENSE file for details.

