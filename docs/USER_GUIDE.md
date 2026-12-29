# GoTTP User Guide

## Table of Contents

1. [Introduction](#introduction)
2. [Installation](#installation)
3. [Quick Start](#quick-start)
4. [Template Syntax](#template-syntax)
5. [Pattern Matching](#pattern-matching)
6. [Functions](#functions)
7. [Macros](#macros)
8. [Template Extension](#template-extension)
9. [Warnings and Template Checks](#warnings-and-template-checks)
10. [Custom Functions](#custom-functions)
11. [Source Maps](#source-maps)
12. [YANG Validation](#yang-validation)
13. [Stateless Parsing](#stateless-parsing)
14. [Streaming](#streaming)
15. [Saving Compiled Templates](#saving-compiled-templates)
16. [Best Practices](#best-practices)

## Introduction

GoTTP is a Go implementation of the Template Text Parser (TTP) library. It parses semi-structured text with templates and returns the extracted data as Go maps and slices.

### Key Points

- **Stateless design**: compile a template once, then parse many inputs with it. There is no state to reset.
- **Thread-safe**: a compiled template is immutable and safe to use from several goroutines.
- **TTP templates**: GoTTP reads Python TTP 0.10.1 templates. Most give the same results. The known differences are listed in [KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md).
- **Macros**: Starlark (the default) and JavaScript. gottp doesn't run `language="python"` macros ([#104](https://github.com/roc-ops/gottp/issues/104)).
- **Parser libraries**: to keep parsers with the samples they were built from, approved outputs and YANG schemas, and check them with gate 1 and gate 2, use the `gottp` command and the `parser`, `library` and `guard` packages; see [PARSER_LIBRARY.md](PARSER_LIBRARY.md). This guide covers the template engine.

## Installation

```bash
go get github.com/roc-ops/gottp
```

GoTTP needs the Go version in `go.mod` (Go 1.24 or later).

## Quick Start

```go
package main

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/roc-ops/gottp"
)

func main() {
	// Define a template
	template := `
<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}/{{ mask }}
 description {{ description }}
</group>
`

	// Compile the template
	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		log.Fatal(err)
	}

	// Define input data
	data := `
interface Loopback0
 ip address 192.168.0.1/24
 description Router-id-loopback
!
interface Vlan100
 ip address 10.0.0.1/24
 description Management-VLAN
!
`

	// Parse the data
	result, err := compiled.Parse(
		gottp.Inputs{"Default_Input": data},
		nil, // no variables
		nil, // default options
	)
	if err != nil {
		log.Fatal(err)
	}

	// Print results as JSON
	jsonData, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(jsonData))
}
```

Output:

```json
[
  {
    "interfaces": [
      {
        "description": "Router-id-loopback",
        "interface": "Loopback0",
        "ip": "192.168.0.1",
        "mask": "24"
      },
      {
        "description": "Management-VLAN",
        "interface": "Vlan100",
        "ip": "10.0.0.1",
        "mask": "24"
      }
    ]
  }
]
```

`Parse` returns a list with one item per input (TTP's default `per_input` results). Go's `encoding/json` sorts map keys, so the keys are not in template order. With `<template results="per_template">`, `Parse` returns the merged dict itself, not a list.

Python TTP's `result()` gives the same data wrapped in one more list, one item per template: `[[{"interfaces": [...]}]]`.

## Template Syntax

Templates are XML-like text with special tags.

### Basic Template Structure

```xml
<template>
<group name="my_group">
interface {{ interface }}
</group>
</template>
```

The `<template>` wrapper is optional. Without it, every top-level group's results are kept. A template with no tags at all is one implicit group.

### Template Tags

- **`<template>`**: root container (optional)
- **`<group>`**: a pattern matching group
- **`<input>`**: input data source and input functions
- **`<output>`**: output functions (`functions=`, `macro=`) and formatters; its settings can also go in the tag body as `name = value` lines (see below and `docs/source/Outputs/`)
- **`<vars>`**: template variables. A python body (the default) gets the values Python TTP's `exec` gives: gottp runs `name = value` (chained too), `+=`, `;`, `\` continuations, triple-quoted strings, `if`/`elif`/`else`, conditional expressions, `and`, `or`, `not` and `+` as Python does; a statement it doesn't run (`for`, `def`, `d[k] = v`, `(k := v)`, `l.append(x)`, an `if` whose condition it can't evaluate) is a warning naming the variables it may set, or saying it may set any (a function call), and a later read of such a variable is a warning too, as is a variable set from it. A construct gottp can't check (`match`, `except*`, an async comprehension) is a warning naming what it may set; a bytes literal is an error. Identifiers are read in their NFKC form, as in Python. Like Python, gottp checks the whole body's syntax and compile-time rules (`nonlocal` placement, with `__class__` and `__classdict__` bound by a class for the functions in it; `yield` and `await` placement, comprehension targets included, but not `await` in a function's variable annotation, which Python doesn't evaluate; 20 statically nested blocks), code it doesn't run included: a syntax error anywhere means the tag loads nothing, as in Python TTP; an f-string with a newline or `#` comment in a field is kept as text with a warning ([#904](https://github.com/roc-ops/gottp/issues/904))
- **`<lookup>`**: lookup tables for the `lookup` match function
- **`<macro>`**: macro function definitions
- **`<extend>`**: include another template
- **`<doc>`**: documentation text; it is ignored when parsing

As in Python TTP, `<g>` and `<grp>` are short for `<group>`, `<i>` and `<in>` for `<input>`, `<o>` and `<out>` for `<output>`, and `<v>` for `<vars>`. A short name is a tag only where its long form would make sense (`<g name="x">` on its own line, closed by `</g>`; `<out format="json"/>` at template level). In a data line it is template text, as before gottp read short names, and `GetWarnings()` names the line: `<i>`, `<in>`, `<o>`, `<out>` or `<v>` inside a group, a short tag with `{{` in an attribute TTP doesn't read on its long form (`<g id="{{ id }}">`; `{{` in `name` is a dynamic path, as in TTP), a `<g>` or `<grp>` among markup lines (`<svg>`, `<rect .../>`), one with other text before its start tag or after its end tag (`<td><i>{{ name }}</i></td>`), and any short name in a `<macro>`, `<doc>`, `<input>`, `<vars>` or `<lookup>` body. The short tags left must nest as XML tags; if one doesn't (an unclosed `<g>`, a stray `</g>`), all of them are text, with a warning that says why. Python TTP reads every short name as a tag, so such templates fail or give other results there.

Tag names are read in any case, as in TTP: `<Group>`, `<OUTPUT>` and `<G>` are tags. Like a short name, such a name is a tag only where its long form would make sense, so `<I>` in an HTML data line stays text, and its end tag must match its case (`<GROUP>` ... `</GROUP>`). `<Extend>` is not a tag, as in TTP. Attribute names TTP reads in any case are read so too: a group's `name`, `method`, `input`, `output`, `default`, `chain` and `functions`; an input's `name`, `extensions`, `filters`, `url`, `functions` and `extract_commands`; and an output's `name`, `returner`, `filename`, `format_attributes`, `path`, `headers`, `condition` and `functions`. Other attribute names (`format`, `traverse`, `contains`, `pathchar`, ...) must be in lower case.

`<template>` takes `name`, `base_path`, `results` (`per_input` or `per_template`) and `pathchar`, the string a group's `name=` path is split on (`.` by default): with `<template pathchar="/">`, `<group name="intf/{{ name }}">` saves at `intf` → `Gi1`, and a `.` in `name=` is part of a key. A child `<template>` has its own `pathchar`. Output `path=`, `traverse` and lookup names are split on `.` whatever the `pathchar`, as in TTP.

An `<output>`'s settings can be attributes, lines in the tag body, or both. The body is read with the `load=` loader (`python` by default, so values are Python literals), and a body setting overrides the attribute of the same name:

```xml
<output>
format = "csv"
path = "interfaces"
headers = ["interface", "ip"]
strict = False
</output>
```

With `load="text"` or `format="jinja2"` the body is not settings. `is_equal` compares the results with the body: any non-empty value the body loads (a dict, or a yaml or json list), else its text.

The full reference is the Sphinx documentation in [docs/source](source/).

## Pattern Matching

### Basic Patterns

Use double curly braces to define variables:

```
interface {{ interface }}
 ip address {{ ip }}/{{ mask }}
```

A variable with no pattern matches one word (`\S+`). Use a pattern name or `re()` for other text:

```
 description {{ description | ORPHRASE }}
 address {{ ip | IP }}
 name {{ name | re(".*") }}
```

`IP` matches an IPv4 address and `IPV6` an IPv6 address. `MAC`, `PREFIX`, `DIGIT`, `PHRASE` and `ORPHRASE` are the other common ones (`_line_` is an indicator, not a pattern); see `docs/source/Match Variables/Patterns.rst`.

**Names that are functions.** As in Python TTP 0.10.1, a variable named after one of the functions in TTP's `extract_functions` table runs that function before the functions written after it, with no arguments for a bare name: `chain`, `set`, `default`, `joinmatches`, `re`, `contains`, `contains_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `exclude`, `exclude_re`, `equal`, `notequal` and `sformat` (`ignore`, `_start_`, `_end_`, `_line_`, `_exact_`, `_exact_space_` and `_headers_` are the indicators; `columns` does nothing as a name). So `{{ default }}` adds `default: "None"` to a record whose line doesn't match, `{{ re }}` matches only the text `re` (or the regex of a template variable named `re`), `{{ contains }}` drops its line, `{{ set }}` captures nothing (after a capturing variable gottp keeps matching the line, see KNOWN_DIFFERENCES), `{{ joinmatches }}` joins its matches, `{{ chain }}` and a `{{ set }}` alone on a line fail the compile (TTP: `IndexError`), a `{{ set }}` on a line of text only fails the parse when it matches (`TypeError`), and `{{ equal }}`, `{{ sformat }}` and the other functions that need an argument fail the parse when their line matches (TTP: `TypeError`). Written as a call, the name runs the call with its arguments: `{{ default("x") }}` runs `default("x")`, `{{ equal("up") }}` runs `equal("up")`, and `{{ chain("v") }}` brings in the functions of template variable `v`, as a written `chain("v")` does. A name's `default()`, bare or called, changes no regex: the variable is still a word, as in TTP, so `{{ default("x") }}` and `{{ default | default("x") }}` (whose written `default()` gets gottp's regex extension, see KNOWN_DIFFERENCES) can match differently. The compile warns for each such variable; rename it to capture a plain value.

**A variable captured twice on one line** (`route {{ prefix }} via {{ hop }} or {{ hop }}`) fails the compile, as Python's `re` fails TTP's parse with "redefinition of group name". `ignore`, and the variables from the line's first `{{ _start_ }}`, `{{ _end_ }}` or `set()` variable on (where TTP's regex ends), don't count; TTP names the group after the variable with each run of non-word characters made `_`, so `{{ a-b }}` and `{{ a_b }}` clash too.

### Group Attributes

Groups take attributes:

```xml
<group name="interfaces" input="config" output="out1" method="table">
interface {{ interface }}
</group>
```

`input` names an `<input>` tag and `output` names an `<output>` tag (not a file). `method="table"` makes every line a start line. See `docs/source/Groups/Attributes.rst` for the full list.

### Nested Groups

Groups can be nested:

```xml
<group name="device">
hostname {{ hostname }}
<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}
</group>
</group>
```

### Whitespace, Indentation and Blank Lines

Each template line is one regex, matched against one data line at a time. These rules changed in v0.1.14 to match TTP. If you upgrade from an earlier version, see the [migration guide](MIGRATION_GUIDE.md#upgrading-to-v0114).

- **A run of spaces or tabs between words** matches any run of spaces or tabs.
- **Leading indent must match exactly** ([#30](https://github.com/roc-ops/gottp/issues/30)). The template line `  mtu {{ mtu }}` (two spaces) matches `  mtu 9000` but not ` mtu 1500` (one space) or `mtu 1500`.
- **Trailing whitespace on a data line is allowed, and a greedy capture keeps it** ([#33](https://github.com/roc-ops/gottp/issues/33)). `name {{ name | re(".*") }}` on `name foo bar  ` gives `"foo bar  "`, with the two trailing spaces. A default `{{ var }}` (`\S+`) can't capture spaces, so it is not affected.
- **Blank data lines are matched** ([#162](https://github.com/roc-ops/gottp/issues/162)). A template line that can match an empty string, such as `{{ b | re(".*") }}`, matches an empty line and saves `""`.
- **A `\r` at the end of a data line is removed** before matching. TTP keeps it, so with CRLF input `re(".*")` captures the `\r` in TTP but not in GoTTP.

Python TTP 0.10.1 gives the same results for the first four rules.

### Regular Expressions

Regexes in templates, in `re()` and in `<vars>` are read as Python regexes and run on Go's RE2 engine. `\d`, `\s`, `\w` and `\b` match Unicode characters, and `(?i)` folds case, as in Python. Write a regex as a Python string: `re("\\d+")` and `re(r"\d+")` are the same regex.

RE2 has no backreferences and no lookaround. A template that uses them fails to compile:

```
failed to compile template: failed to compile regex: regex "^((\\w)\\1)[\\t ]*$": cannot refer to an open group at position 6
```

## Functions

Functions are applied to a matched value in the order written:

```
{{ value | ORPHRASE | split() }}
{{ mtu | to_int }}
{{ name | lower | replace("-", "_") }}
```

Some common match variable functions:

- **`upper`**, **`lower`**, **`strip`**, **`lstrip`**, **`rstrip`**, **`split`**, **`replace`**, **`startswith`**, **`endswith`**: Python 3.12's `str` methods, with Python's arguments. `split()` splits on runs of whitespace, `split(",")` on commas. `strip("-")` removes the characters `-`, not whitespace. A `str` method TTP doesn't define as a function (`title`, `zfill`, ...) also works, as in TTP.
- **`to_int`**, **`to_float`**: convert the value.
- **`default(value)`**: the value to use when the line is absent.
- **`set(value)`**: set a variable without capturing it.
- **`record(name)`**: save a value for later groups.
- **`count`**, **`joinmatches`**, **`contains`**, **`exclude`**, **`equal`**, **`lookup`**, **`macro`**: see the reference.
- **`column("HDR")`** (gottp extension, [#836](https://github.com/roc-ops/gottp/issues/836)): the value must sit under header cell `HDR` of the nearest header line above it, or the template line doesn't match, as when `contains` fails. Use it on tables whose rows leave cells empty, where word order alone would put a value under the wrong column's name:

  ```
  <group name="ports*">
  {{ port | _start_ | column("Port") }} {{ vlan | column("VLAN") }} {{ state | column("State") }}
  {{ port | _start_ | column("Port") }} {{ state | column("State") }}
  </group>
  ```

  Positions count characters after expanding tabs to 8-column stops. A value passes when it overlaps its header's text and no other header's or word's text of the header line, not even by a character (a value wider than its header may fill the gaps beside it); one that runs under a neighbouring header's text fails, so its row is an unmatched line. A header line is the nearest line above (within the parent record, for a nested group) holding, as whole words, every header that some template line of the group names; when it lacks one this template line names, when there is none, or when a header is written twice, the line doesn't match. A line that holds a checked header and one more word of the header line, each at its place there (`Port  Name    Vlan` under `Port  Name    Status`), is the header of another table: it and the rows below it are unmatched lines until the next header line ([#840](https://github.com/roc-ops/gottp/issues/840)); so is a data row whose values are two such words, each aligned exactly with its header word, and a shortened repeat of the header line (`Port  Name` under `Port  Name    Status`); these are reported as unmatched lines, not dropped silently. Known limits: a later header with none of the group's checked names, or with them only at other places, doesn't replace the earlier one, so its header line and rows are read against the earlier one, as without `column`; so is one with a checked name at its place but no second header word at its place (`Intf  Name    Speed` under `Port  Name    Status` reads as a record and its rows against the earlier header, a silent wrong value), since one header word at its place looks the same as a row whose value equals its header; a data row that holds, as whole words, every header name of any column line of the group, a sibling line's set included (a description word `Speed` when another line checks `column("Speed")`), becomes the header line for the whole group, so that row and the rows below it fail (unmatched lines) until the next real header line, unless their values happen to sit under its words; Generate ([#838](https://github.com/roc-ops/gottp/issues/838)) never pins a header whose name shows up as a whole word in a data row of its samples, and leaves that table's rows in doubt (gate 1 fails). Where several `_start_` lines match the first record's line the last one is taken (as in TTP), skipping one whose column check fails there (#840). Python TTP has no `column`, so such a template runs as meant in gottp only. A header can't contain `|`: `column("A|B")` is split at the `|` (as Python TTP splits every function chain), so `column()` is dropped, no column check runs for that variable, and the compile warns that it was dropped ([#844](https://github.com/roc-ops/gottp/issues/844)). The header must be quoted and a valid header text: `column(H)` checks a header named `H`, not a `<vars>` name, and `column("")`, a space at either end, a tab or two spaces in a row fail every row; the compile warns for each ([#863](https://github.com/roc-ops/gottp/issues/863)). See the reference for the full rules.

  The editor's ✨ Generate adds `column` itself (since `generate-core/44`, [#838](https://github.com/roc-ops/gottp/issues/838)) to tables whose rows leave cells empty, where word order can't tell the columns apart. It writes each pinned line as a list group of its own, all with the table's name, so the records come in group order (every row the first line reads, then the next line's), not in input order; since `generate-core/49` ([#875](https://github.com/roc-ops/gottp/issues/875)) the lines stay one group, with the records in input order, when no two of them read rows of the same word count. It doesn't pin a table of `|` cells. Since `generate-core/46` ([#846](https://github.com/roc-ops/gottp/issues/846)) it also pins a table with a header column no sample fills, or a header name of several words the samples fill only in part (`tx_pkts_state` over values under `STATE` only, `out_err_drop_pkts` over values under `OUT-ERR` only), when the unfilled name is joined by `-` or `_` (`TX-PKTS`), and since `generate-core/49` a plain-word name too (`TXPKTS`, `Configured Speed`); where such a table can't be pinned, or has a header of two lines, its rows fail gate 1's `position-doubt` instead, except for an unfilled last column, which is pinned when it can be and otherwise left as it was. Since `generate-core/49` ([#816](https://github.com/roc-ops/gottp/issues/816)) a cell of single-spaced words (`admin down`) is read as one cell only where position proves its column (its edges match the column's in the other rows, it ends at a right-aligned column's header end, a dash rule fixes the column, or it ends before the next header word); otherwise gate 1 fails on the samples (the row is an unmatched line or in `position-doubt`), as it does for a row whose name runs under the next header. A table with one-word rows (a name and nothing else) is read as a table all the same, from its full rows: it gets its header names, and `column` only where the table is pinned. Its one-word rows, at its start or in its middle (and at its end, where it starts with one), are read by a `value` line in a list group of its own (`records*`), outside the table and apart from any label lines before it (`Device: sw1`), as when the table went unrecognised: each is a record of its own (`{"value": "Gi1/0/1"}`), never a row of the table, and an unseen table's one-word rows are each read, however many. That line reads every one-word line of the input its pattern matches, anywhere, so a one-word title, heading, prompt or footer of the same kind (`sw1#` where the rows have a digit, `Downlinks` where they are letters only) is a `value` record too, where without a one-word row in the samples it is an unmatched line. Which rows are one-word rows is decided by position only: a row at a table's start in one sample but not the others, a row whose word is also the first cell of the row next to it, and a name of letters only (`mgmt`, `lo`) are rows like any other (since `generate-core/53`, [#917](https://github.com/roc-ops/gottp/issues/917); before, a one-word row in the middle of a table that didn't start with one was a void line of its own text, #593). A header over one-word data rows only is no table. Since `generate-core/57` ([#925](https://github.com/roc-ops/gottp/issues/925)) Generate places a row's words as `column` reads them: in a sample laid out with spaces (some line has a gap of two spaces, or a tab and a space in one gap), a tab after a line's first word moves to the next 8-column stop, so a row like `Po6/27<tab>-  44  192.0.2.204` reads as the same row laid out with spaces, and the columns of a table whose rows are indented with a tab under a header indented with spaces (or not indented) count that tab by its width; the template keeps each line's indent as written. A sample whose gaps are tabs alone (tab-separated values), `|` rows, `label: value` lines and legend lines keep their tabs. A paragraph whose indents are of one width written two ways (`\t` and eight spaces) keeps its tabs, as before. A tab indent counts by its width only when every row of the table has one and the same tab indent, every sample writes the table's header line (its words) with one and the same indent of spaces or none, and every other line of every sample (blank and rule lines aside) is indented neither as the rows nor as wide as them, or is a row of the table or a one-word line with the rows' indent; a line of more words with the rows' indent anywhere in any sample (under a second copy of the header, past a `Page 2` line, in a second table) keeps it off. And the tab reading is kept only when every line it read at the stops is a line of a table read under a header (whose columns `column` checks), and every such line with a tab in its indent a line of a table whose tab indent counts by its width (a run of rows with no header, or a line of no table, never is); otherwise Generate builds the template as before `generate-core/57`, so the template, its doubts and gate 1 are exactly the earlier ones and such tables stay loud in gate 1, as before, rather than having rows run together, lost or read under the wrong column, since the engine matches an indent as written. The decision is made for the whole input, not per table: any tabbed line the reading can't place (a banner `Uptime<tab>3 days` of no table, say) makes the whole input read as before, a table the reading would read right too, so such a table keeps the earlier reading, which may be silently wrong as it was (a known limit). Since `generate-core/59` ([#966](https://github.com/roc-ops/gottp/issues/966)), two shapes with gate 1 passing on a wrong reading fail gate 1 (`position-doubt`), decided by positions alone: rows past a blank line or a `Page 2` line, set in the table's columns (each value starting or ending at a column edge of the table's rows above), that a table of their own reads with one value under two of the header's columns within one paragraph, and a row with empty cells (rows of the table on both sides of it) that a group of one record joins with lines that are no part of it. A line right after a table's last row (a CLI prompt, a one-word count) a block of words one space apart after a table, and a second table with no header sized to its own content are left as they were, and so are shapes that positions alone can't tell from a right reading: the values after a cell that ends less than two columns short of the next column's start where the next value sits one column further on, or that one tab follows where the next value sits past the next column (a cell too wide for its column pushed the row, or the row has an empty cell; one tab between two values is one field break, never an empty cell). A line not set in columns (`Page 2`) ends a block as a blank line does, so two blocks each sized to its own content on either side of it are left as they were. Only the doubts change; the template is the one `generate-core/58` gives. Rows indented with a tab under a header indented with spaces are still grouped by their indent as written, so such a table may not be pinned. The Python TTP export removes `column` and warns per variable, and once more when same-named groups are left: without `column` each of them reads the others' rows, so Python TTP returns those rows more than once, with values under another column's name. Since `generate-core/58` ([#965](https://github.com/roc-ops/gottp/issues/965)), a `|` row that strays from a numbered table (after a blank line, or missing its leading or trailing `|`) fails gate 1 `position-doubt` unless the line that reads it gives a captured value for every cell. A footer such as `| Total: 2 | errors: 0` passes. A footer whose value is a word only (`| Total: 2   | status: ok`, `errors: n/a`) is flagged by design, because by position alone it looks like a stray row (`| 192.0.2.39 | up`) whose value would be lost (a known cost; edit the footer's line to capture the word if you need it read).

The full list, with GoTTP's differences, is in `docs/source/Match Variables/Functions.rst`. Group functions are in `docs/source/Groups/Functions.rst`.

The TTP group function `str_to_unicode` is not supported and is skipped. It produces a compile warning, in `functions=`, `chain=` and as a group attribute (`str_to_unicode=""`, [#251](https://github.com/roc-ops/gottp/issues/251)). `lookup`'s `template=` and `group=` sources read the results of a template or of a group parsed before, as in TTP ([#306](https://github.com/roc-ops/gottp/issues/306)). A group attribute that is not a group option or a group function (`Contains=`, a typo) fails the parse with `KeyError` when the group saves a record, as in TTP ([#298](https://github.com/roc-ops/gottp/issues/298)). Output `deepdiff`, `validate` and `validate_yangson` ([#276](https://github.com/roc-ops/gottp/issues/276)) are supported (`docs/source/Outputs/Functions.rst`).

## Macros

Macros let you run your own code on a value or a record.

### Starlark (Default)

A `<macro>` without a `language` attribute runs as Starlark, a Python dialect. GoTTP adds Python built-ins that Starlark lacks (`round`, `isinstance`, `sum`, `map`, `filter`, `divmod`, `pow`, `hex`, `bin`, ...) and reads some Python-only syntax. So most TTP macros run unchanged. `language="starlark"` is the same.

A match variable macro gets the value and returns the new value. A group macro gets the record as a dict:

```xml
<macro>
def to_mbps(data):
    return int(data) // 1000
</macro>

<macro>
def classify(data):
    if data["speed_mbps"] >= 1000:
        data["class"] = "fast"
    else:
        data["class"] = "slow"
    return data
</macro>

<group name="interfaces" macro="classify">
interface {{ interface }} speed {{ speed_mbps | macro("to_mbps") }}
</group>
```

On `interface Gi1 speed 1000000` and `interface Fa2 speed 100000` this gives `{"class": "fast", "interface": "Gi1", "speed_mbps": 1000}` and `{"class": "slow", "interface": "Fa2", "speed_mbps": 100}`, as in TTP. See `examples/macro`.

A group macro that returns `False` drops the record. `True` or `None` keeps the record with the macro's in-place changes. A dict replaces the record. A value that can't be a record, such as a string, fails the parse, as in TTP.

What doesn't work yet:

- **`_ttp_` holds data only** ([#206](https://github.com/roc-ops/gottp/issues/206)). A macro reads `_ttp_["vars"]` and `_ttp_["global_vars"]` as in TTP, but can't write to them, and TTP's functions and objects (`_ttp_["match"]`, `_ttp_["parser_object"]`) aren't there: reading one fails the parse.
- **Some Python syntax doesn't compile in Starlark**: f-strings, `import`, `try`, `with`, classes, `global` and `nonlocal` ([#228](https://github.com/roc-ops/gottp/issues/228)). A macro block that fails to compile is skipped, as TTP skips a block with a `SyntaxError`, and `GetWarnings()` says why.
- **A macro's changes to its block's globals last for one `Parse`** ([#190](https://github.com/roc-ops/gottp/issues/190)); in TTP they carry over to the next parse of the same parser.

### JavaScript

```xml
<macro name="process" language="javascript">
function process(data) {
    return data.toUpperCase() + "_processed";
}
</macro>
```

JavaScript macros are a GoTTP extension. TTP doesn't have them.

goja, the JavaScript engine, recurses on Go's stack in several places where a script could end the host process, so gottp limits each, with `Sandbox` and without it, whatever the `MacroLimits`:

- **Arrays joined inside each other** ([#970](https://github.com/roc-ops/gottp/issues/970)): `join`, `String`, `toString`, `toLocaleString` and a template literal of an array that holds itself (`a = [1]; a.push(a); String(a)`), of two arrays that hold each other, or of arrays nested more than 1,000 deep fail the macro with `RecursionError: maximum recursion depth exceeded (gottp's limit: arrays joined 1000 deep)` (`(the Sandbox's limit: ...)` with `Sandbox`, where it also matches `gottp.ErrMacroLimit` and `gottp.ErrSandbox`). A `try` around the join doesn't keep it from failing the macro. Python's `str()` of a list nested that deep raises `RecursionError` too. Before, goja's own join recursed until Go's stack overflowed.
- **Source nested too deeply** ([#975](https://github.com/roc-ops/gottp/issues/975)): a `<macro language="javascript">` block, or a string given to `eval`, `Function` or a generator or async function constructor, nested about 100,000 brackets deep (or with about 200,000 names and operators in one chain that goja's parser nests: one unbroken expression such as `!!!!...1` or `q+q+...q`, or a chain of `if`, `else`, labels or loops such as `if(q)if(q)...`) fails with `JavaScript source nested too deeply for gottp to compile, at byte N (gottp's limit: 100000 nested brackets, JSSourceNest; ...)`, matching `gottp.ErrMacroLimit`: the block fails the compile, and the `eval` fails the macro. goja's parser overflowed Go's stack at about 480,000 brackets. A source of fewer than 100,000 bytes can't reach the limit and isn't scanned, so macros of a usual size cost nothing more; a longer one is scanned once, in time linear in its length, before goja compiles it. Brackets inside strings, comments and template text don't count; in a regular expression literal, its depth counts as for `JSRegexpNest` below. Statements one after another don't add up: only nesting does. For a source goja parses without a syntax error, the scan never counts less than goja nests, however goja's lexer splits the source into tokens, for every kind of nesting goja's parser and compiler recurse on: brackets, regular expression literals, and chains of operators, unary operators, arrows, ternaries, assignments, member accesses and calls, `if`, `else`, labels and loops. Where a `/` may start a regular expression or divide (after a `}`, a keyword used as a name, or a line break), or a `}` may close a block or a template's `${}`, it counts each reading at once and keeps the deepest. A `#!` line at the very start of a source (an `eval` string's included) is a comment, as goja reads it. A source the scan can't read past some byte in any way goja's lexer may, which goja can't parse either, fails with `JavaScript source gottp can't read past byte N as goja's parser would, so can't check how deeply it nests (JSSourceNest); goja can't parse it either`, matching `gottp.ErrMacroLimit`, rather than run unchecked. It can count more than goja does, never less. In the real code measured it stays far under the limit: 401 real JavaScript files of 100 KB to 9 MB that goja parses (bundles and libraries, minified or not, 193 MB in all), each with and without a leading `#!` line, count at most as much as 2,009 brackets, against the limit of 100,000, and a 3 MB bundle of five libraries counts the same however many copies of it follow each other. That covers the files measured and the forms named here, not every source: a statement the scan reads more than one way, repeated many thousands of times, can still add a little each time (statements on lines of their own, back to back: `{ a(); }` adds about 1 a line; `{}/[)]/`, an empty block and then a regular expression, about 2; `while (a) { b(); }` about 3; `{}/a/` and `while (i < n) i++;` about 4; `do a(); while (b)` without a `;` about 5; `while (a) while (b) c();` about 6; and `while (q.length) q.shift()();` about 7). Any other statement in between resets the count, so only a crafted source reaches the limit, with many thousands of them in a row: 60,000 lines of `while (i < n) i++;` are refused. `var a = {} / 2` runs as before, as do long runs of statements without semicolons that have a `}` and then a regular expression on the next line, and lookup tables of 25,000 ternaries (`x===1?"v1":…`), and long runs of statements that divide bracketed operands (`h = Math.sqrt((a - b) / c) / Math.cos((d - e) / f);`): a `/` after the `)` of a call or a grouping is a division, never a regular expression. A source with a syntax error isn't covered: see the known limits below. A comment ends at U+2028 and U+2029 as at a newline, as in goja. A block's top-level code, which runs as the template's runtime registers the block and again before each call, is checked as a macro's body is: the block's own text is scanned once, and what its top-level code gives `eval`, `Function` or a `RegExp` is checked as it runs. A JavaScript block whose top-level code fails (one of these limits, a thrown error such as a `SyntaxError`, or its 2 s) fails every parse of the template with an error naming the block and the cause, such as `<macro language="js"> block 1 of the template: its top-level code failed, so its macros can't run: ...`, with or without the Sandbox; the error matches what it would at a macro call (`gottp.ErrMacroLimit` for these limits). Such a block was skipped, so a group that named one of its macros parsed without it.
- **Arrays flattened inside each other** ([#970](https://github.com/roc-ops/gottp/issues/970)): `flat` of an array that holds itself, with a depth of `Infinity` (or any depth past 1,000), or of arrays nested more than 1,000 deep, fails the macro with `RecursionError: maximum recursion depth exceeded (gottp's limit: arrays flattened 1000 deep)` (`(the Sandbox's limit: ...)` with `Sandbox`), even inside a `try`. Before, without the Sandbox, goja's `flat` recursed until Go's stack overflowed; with it, the Sandbox's `flat` ran until the `Timeout`. A `flat` of 1,000 levels or fewer gives what it gave before. With a depth past 1,000, gottp flattens the array itself, step for step as goja does, and fails at the first array it would flatten past the 1,000th level; an array that a subclass or a `Symbol.species` constructor puts in the result itself isn't counted, so it doesn't make a valid `flat` fail.
- **Values stringified inside each other**: with the memory checks (`Sandbox`, or a `ParseAlloc` limit), `JSON.stringify` of a value nested more than 1,000 deep fails the same way (`values stringified 1000 deep`), or on `MaxDepth` when a replacer walks it; before, the time it took grew with the square of the depth. Without them it is goja's own, as before, which takes that time but doesn't crash (20,000 levels take about a third of a second): a limit there would cost every `JSON.stringify` call 7–25% more time and a quarter more memory.
- **Regular expressions made as the macro runs** ([#975](https://github.com/roc-ops/gottp/issues/975)): a pattern nested more than 250,000 deep, counted by either of the two readings goja gives a pattern (groups, as JavaScript reads it, where a class runs to its first unescaped `]` and a `(` in it is a character; or classes subtracted from classes, as regexp2 reads it, where `[a-[b]]` is two levels: regexp2 recurses only for those, not for groups, and gottp counts the depth exactly as regexp2's parser reaches it, reading POSIX names such as `[:b:]`, escapes such as `\c]` and `^` as it does, both with the `u` flag and without it whatever flags the pattern has, since a RegExp made from another with new flags (`new RegExp(re, "y")`) compiles the same source again under them, so classes side by side, such as `[!-[a]` repeated 300,000 times, are two levels, not one per `-[`; a pattern can reach the limit only with more than 250,000 `-[`), given to `new RegExp`, `RegExp`, `compile`, `match`, `matchAll`, `search` (as a string, or an object that gives one) or reached through a subclass or a `Symbol.species` constructor, fails the macro with `regular expression nested too deeply for gottp to compile, at byte N of its pattern (gottp's limit: 250000 nested groups or subtracted character classes, JSRegexpNest)`, matching `gottp.ErrMacroLimit`, even inside a `try`, in a macro's body or a block's top-level code. goja's compile of a pattern nested deeply enough overflowed Go's stack. A pattern within the limit compiles as before (one of 250,000 groups is too complex for goja's regexp engines, and gives the `SyntaxError` it gave).
- **JSON text nested too deeply**: `JSON.parse` of a text nested more than 1,048,576 arrays or objects deep fails the macro with `RecursionError: maximum recursion depth exceeded (gottp's limit: JSON text nested 1048576 deep)`; goja's parse overflowed Go's stack at about 3,000,000. With the memory checks, their budget usually fails it first. A reviver (`JSON.parse(text, reviver)`) is walked by gottp, in goja's order, on a stack of its own: a reviver that puts a value holding itself where the walk goes next (`this[1] = cyc`, with `cyc[0] = cyc`) fails the macro once the walk is more than 1,048,576 levels deep (`JSON values revived 1048576 deep`), with `Sandbox` and without, even inside a `try`; goja's own walk recursed until Go's stack overflowed.
- **Results nested too deeply** (PR [#997](https://github.com/roc-ops/gottp/pull/997)): a macro's result, or its `data` as it returns, nested more than 1,000 arrays, objects, dicts, lists or tuples deep (counting `data` itself) fails the macro with `RecursionError: maximum recursion depth exceeded (gottp's limit: a macro's result nested 1000 deep, ResultNest)`, in JavaScript and Starlark, with `Sandbox` and without; Python TTP's `json.dumps` of such a result raises `RecursionError` too. Converting one to Go recursed until Go's stack overflowed, which ended the host process (with `Sandbox` too), or, with Go's 1 GB stack, ran for minutes first. A JavaScript `Error`, `RegExp`, `arguments` object or other object goja exports as a map or list is converted the same way, as a map of its own enumerable properties or a list, as goja gave it, so one that holds itself now fails with `ErrMacroCyclicResult`, as an object does.
- **A JavaScript engine panic** (PR [#997](https://github.com/roc-ops/gottp/pull/997)): where goja panics with a Go value rather than throwing (it compiles a pattern Go's regexp takes, such as `/[!-[a]/`, again with regexp2 to match past the start or a string that isn't ASCII, and regexp2 rejects it), the macro call, or the parse of a block whose top-level code does it, fails with `goja, the JavaScript engine, panicked: ...`, naming the macro or block and matching `gottp.ErrMacroPanic`, even inside a `try`. The host process goes on.
- **Not yet limited: prototype chains, Proxy chains and deep Starlark tuples** ([#1001](https://github.com/roc-ops/gottp/issues/1001), planned for v0.6.0). These are known limits of v0.5.6: **`Sandbox` does not yet protect the host against them**, and each can end the host process with a fatal Go stack overflow, with `Sandbox` on, at its default limits except as noted, and without it. See [Known limits of the Sandbox](#known-limits-of-the-sandbox-v056).

### Python

gottp doesn't run `language="python"` macros: such a template compiles with a warning, and a parse that calls one of its macros fails ([#104](https://github.com/roc-ops/gottp/issues/104)). Leave `language` off and let the macro run as Starlark.

More detail is in [Macro Tag](source/Macro%20Tag/).

### Go Functions as Macros

To run Go code as a macro, register it with `CompileOptions.Functions.Macro` (see [Custom Functions](#custom-functions)).

### Limits for templates from an untrusted source

`CompileOptions.Sandbox` (`ParserOptions.Sandbox` in the Python-style API) fails the compile, with an error matching `gottp.ErrSandbox`, on any side effect (files, packets, printing), and bounds what a template may take from the host. `gottp.MacroLimits` holds the bounds; each is set in `CompileOptions.MacroLimits`, overridden per parse in `ParseOptions.MacroLimits`, and turned off with a negative value:

| Field | With `Sandbox` | Bounds |
|---|---|---|
| `MaxSteps` | 100,000,000 | the Starlark steps of one macro call |
| `Timeout` | 2 s | the time of one macro call |
| `ParseSteps` | none | the Starlark steps of all a parse's macro calls |
| `ParseTimeout` | 30 s | the time of a whole parse |
| `ParseAlloc` | 1 GiB (16 MiB at least) | the values a parse's macro built-ins make, together, and the compile's `<vars>` and `<lookup>` bodies |
| `ParseMemory` | none | the Go heap's growth while a parse runs (process-wide) |

#### Known limits of the Sandbox (v0.5.6)

**`Sandbox` does not yet protect the host against the following** ([#1001](https://github.com/roc-ops/gottp/issues/1001), planned for v0.6.0, which moves gottp to its own copies of goja and go.starlark.net with these walks made iterative or capped). goja and go.starlark.net walk these values recursively on Go's stack, so a template can end the host process with a fatal Go stack overflow, with `Sandbox` on, at its default limits except as noted, as well as without it:

- **A JavaScript prototype chain a few million objects long** (built with `Object.create`, `Object.setPrototypeOf`, `__proto__`, `class extends` or `new`): setting or reading a property the chain doesn't have, or converting an object at its end to a string, walks the whole chain. A chain of 5 million and a property set ended a process with Go's 1 GB stack.
- **A JavaScript Proxy of a Proxy of a Proxy … millions deep**, or a chain that mixes Proxies and prototypes: goja walks it the same way. With Go's 1 GB stack, a Proxy-only chain deep enough to overflow it takes longer to build than the default 2 s `Timeout` (4 million was walked safely in 1.7 s; 8 million ran out of time while it was being built), so it ends the process only with a longer `Timeout` or a smaller stack (a 64 MB stack overflowed at 1 million); a mixed chain is cheaper to build.
- **A JavaScript source with a syntax error** (a `<macro language="javascript">` block, or a string given to `eval` or `Function`): the `JSSourceNest` scan's count is a bound only for a source goja parses, and goja's parser goes on past a syntax error and can nest deeper than the count there, so such a source of 100,000 bytes or more can still overflow Go's stack before goja reports the error.
- **A host that lowers Go's stack limit**: macros compile and run on the caller's goroutine, so their stack limit is the process's (`debug.SetMaxStack`, 1 GB by default on 64-bit systems), which neither gottp nor the Sandbox sets. The `JSSourceNest` scan, and its 100,000-byte threshold below which a source isn't scanned, assume that default. A host that lowers it can still crash on a source just under the threshold: a 99 KB chain of 33,000 arrow functions (`a=>a=>…`) ends a process whose limit is 64 MB, and fails loudly at 128 MB and above.
- **A Starlark tuple nested about 1.5 million deep** (`a = (a,)` in a loop, well within the default `MaxSteps`) used as a dict key, put in a set, or given to `str()`.

One more runs past the Sandbox's time limit without ending the process: Starlark `str()` or `repr()` of a list or dict nested deeply runs to its end without checking `Timeout`, in time that grows with the square of the depth (200,000 deep took 26 s with the default 2 s `Timeout`).

Until then, run templates from an untrusted source in a process whose loss the host can survive (a worker process), as well as with `Sandbox`.

`ParseAlloc` ([#929](https://github.com/roc-ops/gottp/issues/929)) is a budget of the parse's own. It is 16 MiB at least (`gottp.MinParseAlloc`): a budget of 1 byte to under that is a configuration error, which the validate (`ValidateTemplateWithOptions`), the compile, `LoadCompiledTemplateWithOptions` or the parse given it returns as `gottp.ErrInvalidMacroLimits`, naming the value; gottp never raises it for you. Under 16 MiB, what a JavaScript join makes between gottp's reads of the heap (below) is too much for the eighth past the budget it bounds a join to: beside a held heap, a join reached 1.44 times an 8 MiB budget. 0 keeps the default and a negative value turns the budget off, as before. A macro built-in that can make a huge value in one call works out the size of the value first, and fails before it allocates when that is more than is left of the budget; the value then counts against it. These are checked in Starlark: `*` and `+` of a string or list (and `*=`, `+=`), `extend`, `replace`, `join`, `split`, `splitlines`, `upper`, `lower`, `title`, `capitalize`, a slice that copies (a list's, a non-ASCII string's, or one with a step: `s[::-1]`), `items()`, `keys()`, `values()`, `copy()` and `update()`, a set's `union`, `intersection`, `difference`, `symmetric_difference` and `update`, `|`, `&`, `-` and `^` of sets or dicts (and `|=` and the rest), `%` and `str.format` with their widths, `str()`, `repr()`, `list()`, `tuple()`, `set()`, `dict()`, `sorted()`, `reversed()`, `enumerate()`, `zip()` and `pow`, however a method is reached (`j = ''.join`, `getattr`). In JavaScript: `repeat`, `padStart`, `padEnd`, `concat`, `replace`, `replaceAll`, `split`, `match`, `normalize`, the case conversions (`toUpperCase` and the rest), a `slice`, `substring`, `substr` or `trim` of a non-ASCII string, `encodeURIComponent`, `encodeURI`, `escape` and their decoders, `Array` `fill`, `join`, `toString`, `concat`, `flat`, `map`, `slice`, `filter`, `splice`, `toReversed`, `toSorted`, `toSpliced`, `with` and `Array.from`, a spread of an array, a string, a `Map` or `Set` or their iterators, `f.apply` over a long array, `Object.keys`, `values`, `entries`, `getOwnPropertyNames`, `getOwnPropertyDescriptors`, `assign` and `fromEntries`, `JSON.parse` and `JSON.stringify`, `new Map` and `new Set`, and `new ArrayBuffer`, the typed arrays and their copies. A `<vars>` or `<lookup>` body that would make more than the budget (`a = a + a` sixty times) fails the compile. Since the budget is the parse's own, parses running at the same time don't count against each other.

The budget counts what the built-ins are asked to make, and doesn't give it back when a value is freed. A Starlark `x + y`, a string's, bytes' or tuple's `x += y`, and JavaScript's `String` and `Array` `concat` and `slice` count the whole new value, since the macro may keep it beside `x` and `y`. A list's `+=` or `extend`, which grows the list in place, counts what it adds, and checks the whole list against what is left each time its size passes a power of two. Once the values counted are more than the budget, gottp collects the heap and counts from the process's live Go heap instead, which holds everything the parse still holds. So a loop that makes each value from the last (`s = s + line`), whose old values are garbage, goes on, while one that keeps every copy, or doubles a value (`s += s`), fails once the live heap leaves no room. After a collection the count may pass the budget by an eighth of it before the next, so a process whose live heap is near the budget collects once for each eighth of the budget its macros make, not for each value. When a collection finds the live heap no bigger than the last one did (what was counted in between was garbage, as in a loop over a large `Map`), the next waits for the room left and an eighth of the budget more. Either way a kept value still fails within an eighth past the budget.

The live heap is the process's, not the parse's (Go can't tell which values a parse holds): other parses' values, other work's and a large input count in it once the count has passed the budget. So when the process's live heap is within a value's size of the budget, that value fails, however small it is next to the budget, and when the live heap is over the budget, every checked value of 64 KiB or more fails. Give `ParseAlloc` room above what the process holds for other work, or run parses in a process of their own.

With `Sandbox`, a JavaScript `replace` or `replaceAll` with a regexp takes about three times as long as without it, since gottp replaces with a function of its own that counts the result as it is built ([#960](https://github.com/roc-ops/gottp/issues/960) tracks making it faster). A `for...of` loop over the whole of an array takes about 1.6 times as long as without it, since each step is counted (100 loops over 100,000 rows: 5.5 s, against 3.5 s without `Sandbox` and 3.8 s with it before this counting); a loop that breaks early costs about the same as without `Sandbox`.

Most values are counted at their real size, or a little over it; a few are counted at more. Iterating a JavaScript array (a `for...of` loop, a spread, `Array.from`, `new Map(pairs)`, `new Set(a)`, `Object.fromEntries(pairs)`) counts each item as it steps to it, at what a spread of it keeps (measured over sizes and kinds of item: 20 bytes an item, 36 for `keys()`, 660 for an `entries()` pair, 56 for a string's character; `Object.fromEntries` counts 96 an entry more), so a loop over a long array, whose items are garbage the next collection finds, goes on, and a spread fails once its items are more than is left ([#959](https://github.com/roc-ops/gottp/issues/959)). What steps the iterator is told by the script's own instruction, not by the heap, which holds other parses' values and the host's: a `for...of` loop or a destructuring without a rest element keeps nothing, and goes on however long the array (`for (var i of Array(1e8).keys())`), while a spread, a rest element (`var [x, ...r] = a`) and `Array.from`, which grow an array as they step and hold its old copy beside the new at each growth, first ask that what they would hold at once, the items and about 20 bytes an item more, fit beside the live heap (of a typed array too, and of a `Map` or a `Set` at 8 bytes an item more, since it holds its values already: a spread of a `Set` of 500,000 items had peaked at 1.74 times a 64 MiB budget), so they fail before they start rather than pass the budget by more than an eighth, and while one runs the garbage its steps make is collected within what is left beside what it holds, a spread into a call that grows an array until the call returns (a spread of 4.3 million items that fit at 256 MiB had reached 1.31 times the budget) ([#959](https://github.com/roc-ops/gottp/issues/959)); a call's spread (`f(...a)`, `Math.max(...a)`) asks 84 bytes an item more, for goja's stack and the callee's arguments, and 112 more when the callee makes an `arguments` object of them: a function that reads `arguments`, called directly, bound (`f.bind(null)`), through `Function.prototype.call` (`f.call`, `Function.prototype.call.call(f, ...)`) or with the spread given to `bind` (`f.bind(null, ...a)`, whose bound function makes it when called), or a callee gottp can't resolve: a `Proxy`, a bound `call` or `bind` (`Function.prototype.call.bind(f)`), or one the spread's own items would name (`f.call(...a)`). Any other call's spread asks the 84 only (a spread into a function that read `arguments` had reached 1.81 times the budget). A call's ask stays counted until its callee returns, so a callee that passes `arguments` or its rest parameter on to further calls (`f.apply(null, arguments)`, `g(...rest)`, `super(...args)`) counts them once while they run rather than reach 2.85 times the budget, and a call's spread that will grow goja's stack asks 32 bytes more for each item the stack holds already for the calls it runs in, which each growth copies (a rest parameter forwarded twice had passed at 1.19 times the budget); a native callee's ask ends when the spread's call starts. A call with several spreads (`f(...a, ...a)`) asks, at each, what the ones before it hold beside its own (asked as the call's only spread, three spreads into a function that read `arguments` had passed at 1.64 times the budget), whatever the callee (`f`, `Math.max`, `Array.of`, `push`: ten spreads into `push` had passed at 2.04 times the budget). A spread into `push`, `unshift` or `splice` of an array also asks, beside the call's 84, 20 bytes for each item the array holds already (its slot in the old copy at the array's last growth) and, for each item the spread adds, 20 more (its slot in that copy) and 64 more if it is past a quarter of the array's length (the copies its growth leaves), and counts 4 more for each added item (the room growth leaves), whether the grower is called on the array (`a.push(...b)`), through `Function.prototype.call` (`p.call(a, ...b)`, `[].unshift.call(a, ...b)`, `Array.prototype.splice.call(a, i, 0, ...b)`, `p.call(...ab)` where the spread's first item is the array, `Function.prototype.call.bind(a.push)`), bound to it by `bind` (`a.push.bind(a)`, 48 bytes an item more for each bound function, whose call copies its arguments), given its list by `Function.prototype.apply` or `Reflect.apply` (`a.push.apply(a, b)`, `Reflect.apply(Function.prototype.call, a.push, [a, ...b])`), or on a `Proxy` of an array (the array's length read past the Proxy's traps, and 64 bytes an item for every added item); sixteen chunks of a spread pushed onto one array had passed at 1.99 times the budget, through an alias's `call` at 1.99 and onto sixteen fresh arrays at 1.24. When a call's only spread asks more than is left, the heap is collected, and of the 64 bytes an item for copies it then asks only what the runtime's next collection leaves (one spread of 512,000 numbers into an empty array had failed at 1.35 times the heap it needed); a call's several spreads ask the 64 in full, as discounted the same way three into `push` passed at 1.13 times the budget, so two or three spreads into an empty array may still fail at up to 1.35 times what they need. An array-like (`[].push.call({length: 0}, ...b)`) counts 80 bytes an item more, for its properties. Any other callee that isn't a script's function, `bind`, or a built-in that keeps none of its arguments (`Math.max`, `Math.min`, `Math.hypot`, `String.fromCharCode`, `String.fromCodePoint`, `Date.UTC`) may keep every item, as a `Proxy` with an `apply` trap may: its call's spread asks at least 640 bytes an item with the call's own, what every spread asked before ([#959](https://github.com/roc-ops/gottp/issues/959) review r1016h: these had passed at 1.15 to 2.27 times the budget), and so does a spread into `push`, `unshift` or `splice` on a `Proxy` of an array or on an array-like, which gottp can't read. A `Proxy` with no `apply` trap (in its handler or the handler's prototypes) is asked as the function it wraps, and ``Array` and `Array.of` count 16 bytes an item, a slot of the array they return, when `Array.of`'s `this` is `Array` or not a constructor; given another constructor (`Array.of.call(C, ...a)`), `Array.of` makes its result with `new` and gives it each item as a property, and is asked as a callee that may keep every item (counted as slots, it had passed at 1.38 times the budget, and sixteen chunks of it pushed at 2.25). A bound function's call keeps its own arguments where gottp reads them only when `bind` was given none past its `this`: given some, they come before the call's own, so `Function.prototype.call.bind([].push)(a, ...b)` had been asked as a push onto `b[0]` and passed at 1.16 times the budget, and is now asked as a callee gottp can't resolve. A spread given to `bind` counts 48 bytes an item, the bound function's copy of it, and, bound to `push`, `unshift` or `splice` with an array (`[].push.bind(a, ...b)`), what that spread into the array asks; bound to a script's function, 48 more for each bound function it is reached through, and what the function keeps of it (below), and to a function that makes `arguments` 48 bytes plus the larger of 244 and 144 with 48 for each bound function, 292 bytes an item through one or two bound functions: a later call of the bound function makes the arguments object as a call's spread does, the 84 and 112 bytes above beside a bound copy, with no check between (asked 192, `f.bind(null, 1).bind(null, ...a)()` had passed at 1.13 times the budget twice in 40 runs, so one near the budget now fails); to a built-in that keeps none, nothing more; a `bind` or `call` that is itself bound (`Function.prototype.bind.bind(f)`) is asked as the function it was bound to (asked as a callee that may keep every item, it had failed at a quarter of what it needs); to anything else, at least 640 bytes an item (review r1016i: bound into `push` these had passed at up to 1.74 times the budget). A script's function that makes an `arguments` object of a call's spread counts 144 bytes an item as kept, and one that makes a rest parameter of it 32, which a closure, a generator or a bound function it returns may hold past its return (a closure over `arguments`, kept, had passed at 3.77 times the budget, a generator's rest at 1.29). It is counted as part of what the call asks and stays counted once the function returns (counted only as the spread stepped the items, a collection during the steps could find the heap before the function made them, and kept `arguments` forwarded through a closure, a generator or an `async` function had passed at 1.33 to 1.42 times the budget); what a bound function's call copies past that, and what a built-in keeps, is counted as the spread reaches its last item (a spread bound to a bound function had passed at 1.13 times the budget). A spread into `push`, `unshift` or `splice` of an array also holds the 20 bytes an item of the array's old copy beside its growth until the call returns (`p.call(...ab)` had passed at 1.16 times the budget in 1 run of 60, with a collection at the last growth), and an eighth of the copies its growth leaves is asked past any collection, which marks those made while it runs as live (`a.push(...b)` of 0.8 times the budget had passed at 1.21 times it in 1 run of 30). A spread's source that grows while it is spread (a getter on its first item that pushes onto it) asks 640 bytes for each item past the length it was asked at, a quarter more of them at a time, once they pass a 32nd of the budget (it had passed at 1.96 times the budget). `Function.prototype.apply`, `Reflect.apply` and `Reflect.construct` of a list ask 32 bytes an item, the list goja makes of it and its copy on the stack, past what their function makes of each, as a call's spread asks it: 144 bytes for an `arguments` object; 16 for a rest parameter (its array is a copy of the stack's: asked none, a loop after `k.apply(null, a)` of a `k` that returns its rest had passed at 1.27 times the budget); none for a function that makes neither, or a built-in that keeps none (`Math.max`, `Math.min`, `Math.hypot`, `String.fromCharCode`, `String.fromCodePoint` or `Date.UTC`); 16 for `Array`, or `Array.of` with `Array` or no constructor as its `this`; 608, as a call's spread into it is asked, for `Array.of` with another constructor or a `this` gottp can't know (bound: `Array.of.bind(C).apply(Array, a)` had passed at 1.16 times the budget); and 196, the 84 and 112 of a call's spread, for a generator or async function (which keeps its frame), a bound function or any other, and 16 more through `call` (`f.call.apply`). Into `push`, `unshift` or `splice` they ask 256 at least beside its growth (`f.apply(null, b)` of 524,288 items to a function that reads `arguments` needs 86 to 103 MiB and fits a 116 MiB budget; asked 228 bytes for any function, it failed at 119.4 MiB, and one with a rest or neither at four times its need); what a script's function they reach (directly, bound, or through a `Proxy` with no `apply` trap) keeps of the list, 144 bytes an item for an `arguments` object and 32 for a rest, stays counted once it returns, as a call's spread keeps it (counted none, `k.apply(null, a)` of a `k` that returns `arguments`, spread again, had passed at 1.30 times the budget). An array item that is an accessor or isn't writable (`Object.defineProperty(b, 0, {get() {...}})`, a frozen array) counts 48 bytes past the value it holds, and a BigInt 48; gottp reads neither through goja's export, which panicked on such an item with `Sandbox` on. An array's items that no check counted, such as those of a macro's own `push` loop or index assignments, are counted when it is iterated, and what they have grown by since (an item replaced by a bigger one) each time it is iterated again with its length changed or the heap having allocated, since its last walk, 64 KiB or a 16th of what it counted (a loop started over the same array had walked it at each start: 100 loops over 100,000 rows of 24 took 1.30 seconds, 0.43 before #959). The walk counts about 16 bytes a number, a string at its characters, an array at its slots and its own items, 641 for one of one item, past the slot, and a typed array at its bytes. Some items it counts at a fixed size whatever they hold, so arrays of them can pass at several times what was counted (2.8 to 8 times, measured): what lies a level deeper than an array item's own items (an array of arrays of arrays counts its third level at its slots); a plain object, at 450 bytes and 80 a property whatever the property's value (545 for one of one number, but an object holding a long string or an array counts the same); and a `Map` or a `Set`, at its own properties, not its entries. An object repeated next to itself, `Array(n).fill(o)`, counts once, and the count stops once it is past twice the budget, which fails it. So `new Map(pairs)`, `Object.fromEntries`, a spread or a `for...of` of such an array fails once they are more than is left, where `new Map` of 400,000 pushed pairs at 64 MiB had passed with the heap at 4.4 times the budget; what the `push` loop itself keeps isn't counted as it runs. A derived class with no constructor of its own (`class D extends B {}`), which constructs its parent with every argument, is asked as that parent, through each level (read as a function that makes neither, sixteen `Reflect.construct(D, b)` of a `B` that keeps `arguments`, pushed, had passed at 3.88 times the budget, and `new D(...a)` at 1.35); one whose parent is a `Proxy` with a `construct` trap is asked as a callee that may keep every item, and one with no `construct` trap as the target it constructs (one with only an `apply` trap had been read by that trap, as keeping nothing, and passed at up to 3.6 times the budget). What the call asks of a list is held while its function runs, and what the function keeps, as kept (`Array.of` with another constructor: 96 bytes an item, a property each; counted none once it returned, sixteen `Array.of.apply(C, b)` pushed had passed at 3.98 times the budget). What the heap allocates between a script's checks beyond what they count, such as a `push` loop, or goja's `slice`, `concat` and `fill`, which make about 200 bytes of garbage an item, is measured as garbage, at each check and every millisecond besides, so a function's own loop, which makes no checks, is measured too, by what the heap allocated rather than how often the timer ran: a 16th of the budget of garbage between measures, with no reading of the heap the parse began beside (a slow runner's timer, firing far more often for the same work, had collected back to back and let a Set's `values()` pass at 1.5 times the budget; a 16 MiB parse beside 64 MiB of held nodes had passed an eighth past it, at 1.20 times when the host made them just before the parse, and a parse after the host freed memory mid-parse at 1.30 times) (a function that kept `arguments` while its loop made garbage had passed at 1.42 times the budget; a collection the timer asks is asked early by what the heap grew during the last, as the script runs beside it, and what the heap allocates while such a collection marks, which survives it, is counted as the parse's garbage, shared among the parses measured together (so a parse making garbage beside idle ones is charged less than it made). Beside a host holding the heap, a parse fails once what it keeps and that garbage would pass its budget by an eighth, twice running or at once: a function's loop beside 64 MiB held had passed at 1.21 to 1.34 times the budget, beside 256 MiB at 2.4 to 2.6 times. Without a host holding the heap, a parse whose heap came to more than an eighth past its budget while a collection gottp asked marked fails: what it keeps, and the garbage the collection found, no more than gottp measured the parse making (rest parameters passed down a chain of calls, keeping about 100 MiB of a 256 MiB budget, made 36 to 110 MiB while each collection marked and had passed at 1.18 to 1.30 times it). A collection that began while the host held the heap and found it let go is read without what the host let go of, and its parse fails once that passes the budget itself, not an eighth past it, unless other parses with a budget ran in that hold, whose values it may have been (a script making garbage beside a 64 MiB slice the host dropped as the parse began had passed at 1.13 to 1.19 times it). While other parses with a budget run, that garbage is the runtime's pacing of them all, and no parse fails for it, held or not (three or four parses spreading arrays, each keeping 26 MiB of 64 MiB, came to 428 MiB at once, and their share of it failed one). Beside other work making garbage fast while the host holds the heap, a parse may fail for it. With one CPU (`GOMAXPROCS=1`) the parse may pass its budget by up to about twice for scripts that make garbage while keeping their arguments, and beside memory the host holds by several times (up to about 7 times beside 256 MiB held), since there no parse fails for the garbage made while a collection marks the host's heap (on the one CPU, read so, a script that kept nothing failed); run with `GOMAXPROCS` of 2 or more. On a loaded machine that gives the timer's thread no CPU for tens of milliseconds while the script runs, such a script may rarely pass it too, by up to about 1.4 times) (once the runtime has run a collection itself, from the heap it found plus no more than what was allocated since, so the items a `push` loop keeps after it no longer hide the loop's garbage: a spread of 150,000 pushed pairs had reached 1.25 times a 64 MiB budget): it collects the heap as the count and it near the budget, at most once a 32nd of the budget of it, and each collection that finds the live heap no bigger than the last doubles that, up to half the budget, so a script that makes garbage at its budget collects about a third as often as it did (134 collections where it took 316). Near the budget such a script is still slower than without `Sandbox`, where before it failed: one making garbage beside what it keeps near a 64 MiB budget took 3.3 to 3.4 seconds and up to 142 forced collections, 2.3 times its 1.46 seconds without, and one keeping 40 spreads 1.6 times. The count never rises to the live heap such a collection finds: that heap is other parses' and the host's too, so a parse keeping a third of its budget beside two others, or beside a host holding 48 MiB of a 64 MiB budget, passes. A spread's ask is the exception: when what it holds at once doesn't fit beside the count and the garbage measured since the last collection (which counts what the whole process allocates), it fits only if the process's live heap leaves room for it, as a count past the budget must, so parses spreading big arrays side by side can fail each other (4 parses each spreading a filled 700,000-item array at 64 MiB, which pass alone, failed 8 times in 16; 3 spreading `new Array(1e6).fill(1.5)` failed every time). Run such parses one at a time, or give them a budget with room for each other. It falls no lower than a 16th of the budget past it, since what a check counted past what its value holds yet is room the value may still take: a count set to the live heap let `flat` of 500,000 items into a plain object, kept 8 times, reach 1.12 times a 64 MiB budget. While a step a check let through holds a reservation beside the count (a call's spread asked as it steps), its garbage is collected at the budget rather than a 16th past it: the callee makes what it reserved at its end, and a callee keeping its `arguments` near the budget had passed at 1.13 to 1.14 times it. A rebase, when a check would pass the ceiling, still starts the count from the live heap. An array's `concat`, `slice` and `flat`, and `fill` of a part of an array whose first or last item is missing, still count about 8 times what they keep (128 bytes an item); `fill` of the whole of such an array (`new Array(n).fill(0)`) counts the 40 bytes an item goja makes of it, asked before the write that makes it dense (counted 16, a fill alone had reached 1.58 times the budget, and a fill of an array lengthened past its items failed only at 1.53 times it; `[...Array(n)].fill(0)` counts 36), and `toReversed` and `with` 64 bytes an item, about 4 times a full array's copy (an item missing from what they copy takes about 65 bytes in their result). A nested array `flat` steps into isn't an item of its result, so it isn't counted as one (its scratch, 64 bytes a level, must still fit), and an array-like that `concat` spreads (`{length: 1000000, 0: 1, [Symbol.isConcatSpreadable]: true}`) counts only the items it has, read once, though its `length` must fit at 16 bytes an item before they are read; a Proxy's are all its `length` gives, since the built-in reads each. A plain array's holes aren't items either: `[].concat(a)` of an array whose `length` is 1,000,000 with one item counts that item, where it counted about 122 MiB ([#959](https://github.com/roc-ops/gottp/issues/959)). Iterating a `Map`, a `Set` or a typed array counts each item as the iterator makes it (640 bytes for a `[key, value]` pair, 16 for a key or a value): a loop's items are garbage, which the next collection finds, so a loop over a large `Map` goes on, while a spread of it, which keeps them, fails once they are more than is left. An array's iterator reads its array's `length` once when it is made (`Array.prototype.values.call(o)` runs a `length` getter then, where goja reads it at each `next()`), and counts each item past that length as it steps to it too, so an iterator made before its array grows (`var it = a.values(); a.length = 4e6; [...it]`) fails once the items it has made are more than is left. An iterator from `entries()`, `keys()` or `values()` (a `Map`'s, a `Set`'s or an array's) also counts each `{value, done}` result its `next()` makes (544 bytes), since a macro may keep them (`out.push(it.next())`); a `for...of` loop, a spread or `Array.from` of the iterator never shows its results, and counts only the items. `JSON.parse` scans its text first and counts each array, object, string and number it will make at about the size goja gives it (within a tenth of the measured heap for the shapes tested; a small integer, `true`, `false` and `null` take nothing, and an object's repeated key counts once), so a string full of commas counts as one string. Each level a text opens counts too, so a text nested deeper than the budget allows fails before it parses rather than overflowing the stack (past 1,048,576 levels a text fails whatever the budget: goja parses each level on the Go stack, which would end the process past 1 GiB). `normalize` counts its result at the length worked out before the call, within about 1% under to 3% over the length goja gives; goja also makes copies of the text while it normalizes, up to 5 to 7 times the result for a short while, which aren't counted. A built-in reads once what it builds from, and the check and the built-in both use what it read: an object argument's `toString` or `valueOf`, an array-like's `length` (a getter, a `valueOf` or a Proxy's `get` that gives the check one size and the built-in another is given the built-in as the size the check read), and the items, `toString`s, `toJSON`s and getters `join`, `String`'s array conversion, `String.raw`, `concat`, `flat`, `flatMap` and `JSON.stringify` read, which these build from as they read: they fail once what they have read is more than is left, so the heap may hold the part made by then (up to the budget), and count the whole once it is made. Once a built-in has made its value, the value's real size (twice the length of a string a builder makes, which may be that big) is counted when it is more than the built-in counted, so whatever its check got wrong, one call passes the budget by no more than its own value. `fill`, `Function.prototype.apply`, `Reflect.apply` and `Reflect.construct` (whose result is the function's), `Object.assign` (but for a Proxy source), the iterators, `Array.from` of an array's iterator (counted when the iterator is made, and as it steps past that length) and `JSON.parse` (whose count is exact) have no such count after.

With `Sandbox`, a few things a macro can see differ from goja's own: the built-ins above are functions of the Sandbox's (with their names and lengths), so `Array.prototype[Symbol.iterator]` is a function named `values`, not `values` itself, and so are a `Map`'s `[Symbol.iterator]` (named `entries`) and a `Set`'s `[Symbol.iterator]` and `keys` (named `values`); `join`, `toString` and `toLocaleString` of an array inside itself join it again, as without the Sandbox: one that ends by itself (an item's `toString` that joins the array the first time only) gives the same text, and one that never ends (`a = [1]; a.push(a); a.join()`, or an item's `toString` or getter that always joins the array again) fails the macro: through an item's `toString`, `toLocaleString` or getter, on `MaxDepth`, at the depth and with the error goja's own gives (the Sandbox's join costs no call depth of its own, so a finite nested array up to the Sandbox's limit below, `c = [1, c]` 999 levels deep, gives the same text), and an array that holds itself, where goja's own `join` overflowed the Go stack and ended the process, on the Sandbox's limit of 1,000 arrays joined inside each other (gottp's own without the Sandbox, [#970](https://github.com/roc-ops/gottp/issues/970)) (`RecursionError: maximum recursion depth exceeded (the Sandbox's limit: arrays joined 1000 deep)`, which a `try` around the `join` doesn't keep from failing the macro). That limit is the default `MaxDepth`, and Python's own limit on `str()` of a nested list: an array nested deeper, which goja's own joined (thousands of levels), fails loudly, with the Sandbox and without it, so that an array that holds itself fails within a small part of the default `Timeout`, even under the race detector on a slow machine; with `MaxDepth` above about 2,000, an item's `toString` that joins its array again can reach it before `MaxDepth`. The Sandbox never lets a recursion of calls end the process, whatever the limits (a recursive walk inside goja or go.starlark.net can, for now: see [Known limits of the Sandbox](#known-limits-of-the-sandbox-v056)): with `MaxDepth` turned off or set above 3,000, it is 3,000, and a recursion past it (a `toString` that calls `String` on itself, a function that calls itself) fails with `RecursionError` naming the Sandbox's limit, within about a second, with `Timeout` and `ParseTimeout` off too. With `ParseAlloc` off too, the Sandbox's JavaScript checks still run, with no budget, so its limit of arrays joined inside each other still holds, and so does its check of `JSON.parse` of a text nested deeper than goja's stack can go (which would otherwise end the process); an error they give then names the Sandbox's limit, not a budget. They cost the same with or without a budget, about 0.3 ms a JavaScript macro call, so turning `ParseAlloc` off doesn't make a Sandbox parse faster. A join counts, as it reads them, the text each level has read, a slot for each item, each level's own cost (about 14 KB) and, for an item that is an object or a function, the garbage its conversion (a call of its `toString` or `valueOf`) leaves: about 400 bytes an item, so an array of empty items inside itself fails on the budget too. Once a join has converted an object, it also reads what the process's Go heap allocated past what the join counted (a `toString` that makes a new string each call, `'x'.repeat(10)`, leaves about 1 to 3 KB; one that makes a 1000-element array literal and drops it, about 16 KB): after the first object, then after any object once the time in which a join makes a 64th of the budget at 16 GiB/s has passed (15 µs at 16 MiB, 61 µs at 64 MiB), and at least every 16 objects (a `toString` that made and dropped ten 10,000-element literals a call, 1.6 MB, let 25 MiB pass between reads every 16 objects, and peaked 1.19 times a 64 MiB budget beside 64 MiB held), and gottp collects the heap once that, with what was live past the count at the last collection, takes the heap to within a 16th of the budget of its ceiling, so the heap stays within an eighth past the budget. That measured garbage is never counted toward failing the parse: the process's heap is shared, so some of it may be other work's (another parse, the rest of the program), which can make a join collect more often, never fail. When a collection finds other work holding the heap (more than an eighth of the budget live past what the parse counted, leaving less than an eighth below the ceiling), gottp measures the join's garbage again from then, so it still collects once what the join made since would fill the budget, however much other work holds. Since what it measures is then other work's garbage too, within the last 16th of the budget below the ceiling it collects at most a fifth of the time, waiting four times as long as its last collection took; past the ceiling it waits 5 ms after its last collection at most, however long its collections take, and less under a 64 MiB budget, in step with it (1.25 ms at 16 MiB: at about 2 GB/s, 5 ms lets 10 MiB pass). Nothing can read the heap within one call of a `toString`, so gottp also collects before a call it expects to make more than a 16th of the budget, when that would take the heap within the last 16th below its ceiling, without waiting either the fifth of the time or the 5 ms. It expects the next call to make the most garbage any read found over the join's last 256 reads, and it collects ahead only once more than a 16th of the budget has been measured since its last collection. After it collects ahead for a call of more than half the budget, it doesn't expect that call again for the next 16 reads, unless a read finds half its garbage, and expects the biggest call read since its last collection instead (when it collects again within those 16 reads with no call of more than a 32nd of the budget read since, that big call's garbage was other work's, and is forgotten; a collection after them is one made for that garbage again, which keeps it). A call of up to half the budget is expected throughout: expecting no call at all for those 16 reads let medium calls after a big one pass the eighth (40 literals every 80th call, then 8 to 30 calls of 10 to 19 literals and two otherwise, 1.18 to 1.26 times a 16 MiB budget beside 64 MiB held; 40 literals every 80th call and ten every other call, 1.43 times; 80 then 8 calls of 30 at 32 MiB, 1.15 times), now within 1.03 times. So a big call that comes back within the join's last 256 reads gets a collection ahead of it each time: collecting only once the heap had passed the ceiling, a join of 200 `toString`s making ten, 40 or 100 10,000-element literals a call (about 1.6, 6.4 and 16 MB) beside 64 MiB held peaked at 1.16, 1.26 and 2.05 times a 16 MiB budget, and 100 a call at 1.51 and 1.25 times 32 and 64 MiB budgets; and, with reads spaced by what the last read found and that garbage taken from the last read alone, a join whose calls made none and four pushed 10,000-item arrays (7.9 MB) in turn peaked 4.33 times a 16 MiB budget beside 64 MiB held (none and 40 literals 3.76 times, none and 100 literals 2.61 times a 32 MiB budget, one pushed array more every 50 calls 1.96 times); now within 1.02 times for those at 16, 32 and 64 MiB beside 0 to 400 MiB held, and within 1.08 times for a big call that repeats among smaller ones (40 literals every 17th to 294th call and two or one otherwise, 1.02 to 1.04 times a 16 MiB budget over 400 calls beside 64 MiB held, 1.03 times beside 400 MiB, and 1.08 times over 1000 calls every 50th or 80th; four pushed arrays every 20th call and a smaller one otherwise, 0.97 times), where taking that garbage only while no collection made for it was waiting to be confirmed peaked at 1.47, 1.29 and 1.55 times, and forgetting it at a collection made for it after those 16 reads at 1.14 to 1.51 times (every 64th to 200th call; 1.56 times over 1000 calls). Calls that each make less than a 16th of the budget don't get a collection ahead: the join collects at the first call past its ceiling, and parsing the objects grows the heap by 2.5 to 2.9 MB that no count covers, so the join's ceiling is a 32nd of the budget below the parse's: they peak at up to 1.10 times a 16 MiB budget (one to three 10,000-element literals a call, beside 64 or 400 MiB held; 17.98 to 18.47 MB, under the 18.87 MB an eighth past it), 1.03 times 32 MiB and 1.01 times 64 MiB, where with the same ceiling as the parse's they reached 1.13 times 16 MiB (18.95 to 18.96 MB in 10 of 10 runs), 1.08 times 32 MiB and 1.04 times 64 MiB. A call much bigger than the calls before it is a limit of its own: nothing has measured garbage that size yet, so it passes the ceiling by as much as it passes what is left below it. A join of calls making one 10,000-element literal each, with one making 40 every 300th, reached 1.08 times a 16 MiB budget beside 64 MiB held over 300 calls and 1.34 to 1.37 times over 1200 (1.41 to 1.55 times with the join's ceiling the parse's), where that one call alone takes the heap to about 0.97 to 0.99 times: up to 0.40 of the budget past that call alone; a test keeps it within 7/16 of the budget past one call of 16 MiB. A big call that comes back only after the join's last 256 reads is such a call each time: 40 literals every 295th to 590th call and two or one otherwise reached 1.02 to 1.14 times over 400 calls (every 295th to 300th; 1.04 to 1.14 with two otherwise) and 1.05 to 1.43 times over 600 calls (every 310th to 590th). Only checking memory inside a call would bound such a call. Such a join collects before each call, so it is slower: 4.1 s against 2.7 s for 40 a call at 16 MiB beside 64 MiB held, and about 20 s against 13 s beside 400 MiB; 4.1 s against 1.3 s for calls making none and four pushed arrays in turn. Four pushed arrays a call, two of which fill all but a 16th below the ceiling, now collect before every call: 8.3 s against 4.6 s, and 100 literals a call at 32 MiB 7.8 s against 4.5 s. A call whose garbage alone passes the budget isn't bounded by it: a `toString` making a hundred 10,000-element literals (16 MB) takes the heap to 1.57 times a 16 MiB budget in one call, and a join of them to about as far (1.57 to 1.59 times, against 2.05 before); one pushing ten 10,000-item arrays, 1.32 to 1.35 times; one pushing 40 or 100, which the runtime collects only as the heap grows by about what is live, 4.5 to 4.9 and 6.5 to 6.9 times a 16 MiB budget beside 64 MiB held and 12 times beside 400 MiB, alone as in a join. A join of 100,000 objects beside one goroutine keeping 96 MiB in a `[]byte`, past its 64 MiB budget, and making garbage took about 240 ms (160 ms alone, 23 to 40 collections; on a loaded machine slower, with up to 72), and beside three making garbage about the time of the join alone; beside three making garbage nonstop, at a 16 MiB budget with two CPUs, a join of 100,000 took 13 to 16 s (620 to 790 collections), against 6 to 9 s before this change. A heap of many small objects that point at each other (a parse's results, linked nodes, maps) takes a collection far longer to mark than one `[]byte` (20 to 120 ms for 64 to 400 MiB), so a join beside such a heap is slower: a join of 32,768 objects that make and drop a literal, at 64 MiB, took about 0.7 s beside 48 to 64 MiB of them, 1 s beside 128 MiB and 2.3 to 2.7 s beside 400 MiB (0.4 s alone, 0.3 s beside 400 MiB in a `[]byte`; 1.3 to 1.5 s beside 400 MiB of small maps). Every shape tested that keeps nothing (a `toString` giving a constant, a new string, a slice, a join, `'x'.repeat(1e4)`, or making and dropping a 1000-element array literal or a 200-property object literal, and numbers; 65,536 of them in an array built by `fill`, or of objects by a `push` loop; with nothing else kept or with all but 16 MiB of the budget kept) peaks within 1.125 times the budget at 64, 128 and 256 MiB, and so does a join of objects that make and drop a literal at a 64 MiB budget beside other work holding 48 to 400 MiB, in one `[]byte`, in 32-byte objects that point at each other, or in small maps, counting the heap the parse grew past what that holds. A `toString` that keeps what it makes (pushes a new string, or a new array, to an array each call) isn't bounded: like a `push` loop, what it keeps isn't counted, so only `ParseMemory` or a limit outside the process bounds it. Nor is the garbage the script's own `push` loop leaves before a join, which the join can't see: 65,536 numbers pushed to an array and joined beside 48 MiB kept peaked 1.18 times a 64 MiB budget (an array of objects built the same way stays within the bound, as the join measures the heap while it converts them). Nor is the garbage goja makes compiling a macro's source, which it does on every call, or the garbage a script makes outside a join (a top-level loop): nothing but the runtime collects it, and the runtime waits for the heap to grow by about what is live, so how far it passes the budget grows with what other work holds and with the number of macro calls, with no bound. A macro whose source holds a 100,000-element array literal (195 KB) makes about 38 MiB compiling it, before any join; beside 64 MiB of small objects held, one call passed a 64 MiB budget 1.02 to 1.24 times, and beside 400 MiB, 8 calls passed it 4.34 times (278 MiB); a top-level loop making garbage, with no join, passed it 8.49 times beside 400 MiB. So what the bound covers is: a budget of 16 MiB or more; a join of items that keep nothing and whose calls each make less garbage than is left below the ceiling, alone or beside other work holding a heap, of the kinds tested (one `[]byte`, 32-byte objects that point at each other, small maps; 48 to 400 MiB of them at 16, 32 and 64 MiB budgets, peaking within an eighth past the budget); and not a call much bigger than the calls before it in the join, what a `toString` keeps, a call's garbage past what is left below the ceiling, a script's own garbage outside a join (a `push` loop before it, a top-level loop), or a macro's compile. How far a join passes the budget within the bound, and how often it collects, depends on the machine's speed (a faster machine makes more between gottp's reads of the heap); whether it stays within the bound doesn't. The Sandbox makes a join's text once at its final size (goja's own grows it to about 5 times that). A time limit or the parse's context that stops a macro hundreds of joins deep stops it within about a second, and a macro that catches the error inside a join and joins again (`for (;;) { try { [1].join() } catch (e) {} }` in an item's `toString`) is stopped all the same, within about a second of the limit; one that stops a macro's own code running long thousands of calls deep (a loop in a function 3,000 calls down) can take goja seconds to get back out of them. A stop also lands only between built-in calls, with or without the Sandbox: one long built-in call runs to its end first, and can delay the stop by seconds (a default `sort()` of 3 million numbers with a 1 second `Timeout` ended at about 17 seconds; `'x'.repeat(1e9)`, which fits the default 1 GiB budget, takes 2.5 to 3.3 seconds), so a loop of such calls can end that long past `ParseTimeout`. Without the Sandbox, such a recursion with `MaxDepth` off goes on until the time limit stops it or Go's stack ends the process ([#970](https://github.com/roc-ops/gottp/issues/970)); `flat(Infinity)` of one goes on until the budget or the time limit stops it; an array-like whose `length` a built-in reads once is given to it as a stand-in with that `length` that reads everything else through to the array-like (its holes stay holes, what the built-in writes goes to it, and the stand-in of an array, such as a Proxy of an `Array` subclass's instance, is an array, so the result is made by its constructor); a `map` or `flatMap` callback gets the array-like itself as its third argument, as without the Sandbox. The arrays the Sandbox's built-ins make for themselves have no prototype, and what they write to a result is defined, not set, so an accessor put on `Array.prototype` at an index (`Object.defineProperty(Array.prototype, 3, {get ...})`) sees the same reads and writes as without the Sandbox; a `flat` result its constructor's `Symbol.species` makes is made before any item is read, and its items are defined on it one at a time, in the order goja reads them, each with a fresh ordinary descriptor (a Proxy's `defineProperty` trap gets a new object with `Object.prototype` and own `value`, `writable`, `enumerable` and `configurable` each time, as without the Sandbox). An array, and a Proxy (of a Proxy ...) of one whose handlers have no `get` trap, is no such array-like: its `length` can't change under the check, so the built-in gets it as it is. Only an array-like with a `length` of its own (a getter, a plain object's) or a Proxy with a `get` trap gets a stand-in, and the stand-in shows in three ways if it escapes (the `this` of a getter of the array-like's items, or the receiver a `get` trap is given): it is not the array-like (`this === o` is false); `Object.isFrozen`, `isSealed` and `isExtensible` of it say it is extensible and not frozen or sealed, whatever the array-like is (its keys and its properties' descriptors are the array-like's, but a writable one that can't be configured is reported as configurable); and its `length` follows only what is written through it (a `push`, an index past it, `length =`), not what is written to the array-like directly.

These aren't counted:

- What a macro builds from many small values: a comprehension, a loop of small appends, a JavaScript `push` loop (whose garbage is measured, above, and whose items are counted when the array is iterated, but not as the loop keeps them) or an object spread (`{...o}`). Starlark's step limit and the time limits bound it. In JavaScript these small values include the results of `next()` called by hand on the iterator `[Symbol.iterator]()` gives (`m[Symbol.iterator]().next()`, or on one from `values()` after its own `[Symbol.iterator]()` is called: about 547 bytes kept a result, 20 counted for an array's and 16 for a `Set`'s, 640 of 1,171 for a `Map`'s), a generator's results, `{value, done}` literals, `matchAll` and `exec` matches, small `Object.entries` and `split` results, and template literals.
- Built-ins whose copy can't be sized without making it: a JavaScript `slice`, `substring` or `trim` of a non-ASCII string that is less than an eighth of it (an ASCII string's share its text), `Object.groupBy` and `Map.groupBy`, and a spread of a generator or of `matchAll`. In Starlark, a step-1 slice of a string, bytes or tuple, `strip`, `partition` and the like share their input and make no copy.
- A JavaScript string's `+`, `+=` or template literal. JavaScript has no step limit, so only the time limits bound these, and a string doubled in each step (`s += s`) reaches gigabytes well within them. [#957](https://github.com/roc-ops/gottp/issues/957) tracks counting them.

An OS memory limit on the process bounds all of these; `ParseMemory` bounds a value built a little at a time, but not a string doubled in each step (see below). 1 GiB is far above what an ordinary template's macros make and below a common container's memory.

`ParseMemory` measures the process's Go heap every 2 ms while the parse runs, and stops the parse once what it holds past its start is over the limit (before it does, it collects the heap and counts only what is surely live, less what was allocated while it collected, and a second collection at least 4 ms later must find the parse still over, so garbage made fast doesn't fail it; when a collection can't tell, because much was allocated while it ran, it collects again within 4 to 128 ms even if the heap stops growing, so on a busy process where collections keep failing to tell, that is a forced collection about every 128 ms while it lasts): a macro that builds a huge value a little at a time, a template that saves many large records, `joinmatches` or `to_list` over a large input. The built-ins above also check the heap's room before they make a value. The heap is the process's, so parses and other work running at the same time count against each other's `ParseMemory` and can fail a parse that is itself well within it; it is off unless you set it, and is for a process that runs one parse at a time. The heap is collected when the parse begins, so its starting point is what is live then, not garbage an earlier parse left. It can also run past the limit by what the parse allocates in one tick and what it keeps while a collection runs, so it doesn't bound a JavaScript string's `+`, `+=` or template literal doubled in each step: each step allocates more than the last, and the string doubles several times more before the collections confirm it (with `ParseMemory` at 64 MiB, the heap reached 0.9 to 1.8 GiB for `s += s` and `s = s + s`, and over 3 GiB for a template literal). For a hard bound, run untrusted templates in a process with an OS memory limit too.

Either error matches `gottp.ErrMemoryLimit`, `gottp.ErrMacroLimit` and `gottp.ErrSandbox` and says what went over:

```
failed to parse group i: group macro m failed: failed to call macro function m: macro m's "ab" * 900000000 would make 1.7 GiB, more than is left of the parse's 1 GiB budget for the values its macros' built-ins make, gottp's limit (MacroLimits.ParseAlloc)
failed to parse group all: parse used more than 16 MiB of memory, gottp's limit (MacroLimits.ParseMemory)
failed to parse template: <vars>: line "a = a + a" would make 32 MiB, more than is left of the parse's 16 MiB of memory, gottp's limit (MacroLimits.ParseMemory)
```

The `gottp` command and its MCP server, which compile every library parser with `Sandbox`, show it as they show any other failed compile or parse: the error text, in the failure report. Without `Sandbox` there is no memory limit unless `ParseAlloc` or `ParseMemory` is set (the built-in checks then apply, but not the Starlark `*`, `+` and method checks, which `Sandbox` compiles in).

## Template Extension

Templates can include other templates:

```xml
<extend template="base_template.txt"/>
```

The extended template's tags load as if they were written in place of the `<extend>` tag, as in TTP. `<extend>` takes the filters `groups`, `inputs`, `outputs`, `vars` (by `<vars name="...">` tag) and `lookups`, and `macro=` runs a macro on the extended template's text before it loads. Inside a `<group>`, only the extended template's groups load. A relative path is relative to the working directory, then to `TTP_TEMPLATES_DIR`. gottp keeps some template content TTP drops while it expands the tag ([KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md#extend-keeps-what-ttp-drops-deliberate)).

See `docs/source/Extend Tag/`.

## Warnings and Template Checks

`CompileTemplate` returns an error for a template it can't use: malformed XML (a tag with the same attribute written twice is malformed, as in TTP's "duplicate attribute"), a broken function call (an unterminated string, unbalanced brackets, an empty argument), or a regex RE2 can't compile.

Other problems are compile warnings. The template compiles, and `GetWarnings()` lists them:

```go
compiled, err := gottp.CompileTemplate(`<group name="g">
s {{ s | uper }}
</group>`)
if err != nil {
	log.Fatal(err)
}
for _, w := range compiled.GetWarnings() {
	fmt.Println("warning:", w)
}
```

```
warning: group "g", match variable "s": unknown match variable function "uper" is skipped
```

Warnings cover, among others: an unknown function name (with similar names when there are some), a `|` inside quotes that splits a function chain (as it does in TTP), an argument that isn't a Python literal, a `set()` that TTP would apply differently on a line with other text, a template line with no `{{ }}` variable (it never matches, in TTP too; write `{{ _start_ }}` at its end to match it as literal text, [#430](https://github.com/roc-ops/gottp/issues/430)), a TTP function GoTTP doesn't support, a match variable's `chain()` that brings in nothing (its variable is missing, at any depth of nested `chain()`s, or holds `None` or no string or list of strings: the `chain()` is dropped and the match kept, [#843](https://github.com/roc-ops/gottp/issues/843)), and a macro block that failed to compile. TTP logs most of these and carries on. Check `GetWarnings()` after compiling a template you haven't used with GoTTP before.

`gottp.ValidateTemplate` compiles a template and returns `CompileTemplate`'s error, without parsing anything. `gottp.ValidateTemplateWithOptions(text, options)` also returns the warnings `GetWarnings()` would give. The compile reads the files `<extend>` and `include=` name; set `CompileOptions.Sandbox` for template text from an untrusted source.

## Custom Functions

Go functions can be used as match, group, input, output and macro functions. Functions given to `CompileTemplateWithOptions` apply to every parse:

```go
shout := func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	s, _ := value.(string)
	return strings.ToUpper(s) + "!", nil
}

compiled, err := gottp.CompileTemplateWithOptions(`
<group name="interfaces">
interface {{ interface | shout }}
</group>
`, &gottp.CompileOptions{
	Functions: &gottp.Functions{
		Match: map[string]gottp.MatchFunc{"shout": shout},
	},
})
```

On `interface gi1` this gives `[{"interfaces": {"interface": "GI1!"}}]`.

`ParseOptions.Functions` gives functions for one parse. They take precedence over `CompileOptions.Functions`, which take precedence over the built-in functions. The function types are `MatchFunc`, `GroupFunc`, `InputFunc`, `OutputFunc` and `MacroFunc`.

`ParseOptions` also takes:

- **`Vars`**: variables for this parse. Precedence: the template's `<vars>`, then the `vars` argument of `Parse`, then `ParseOptions.Vars`.
- **`Lookups`**: lookup tables. A table here replaces a template `<lookup>` with the same name. `LoadLookupFromJSON`, `LoadLookupFromYAML`, `LoadLookupFromCSV`, `LoadLookupsFromJSON` and `MergeLookups` build them.

## Source Maps

Source maps record which parts of the input matched which template lines. They are useful for editors and debugging. They are off by default.

### Enabling Source Maps

Use `ParseWithValidation` with `EnableSourceMap: true`:

```go
parseResult, err := compiled.ParseWithValidation(
	gottp.Inputs{"Default_Input": data},
	nil, // vars
	&gottp.ParseOptions{
		EnableSourceMap: true,
	},
)
if err != nil {
	log.Fatal(err)
}

// Access parsed data
result := parseResult.Data
_ = result

// Access source map
if parseResult.SourceMap != nil {
	inputMap := parseResult.SourceMap.Inputs["Default_Input"]
	for _, line := range inputMap.Lines {
		if line.Matched {
			fmt.Printf("Line %d matched\n", line.LineNumber+1)
			for _, match := range line.Matches {
				fmt.Printf("  Match: %s (cols %d-%d)\n",
					match.GroupName, match.StartCol, match.EndCol)
				fmt.Printf("  Result path: %s\n", match.ResultPath)
			}
		}
	}
}
```

Source maps don't change the parsed data or the YANG validation results.

### Source Map Structure

- **`SourceMap.Inputs`**: map of input name to input source map
- **`InputSourceMap.Lines`**: one entry per input line
- **`InputSourceMap.File`**: the path of the file the input's lines came from (an `<input>`'s `url`, a group's `input=`, or a `PythonParser` input that names a file or directory), as `getfilename` gives it; empty, and left out of the JSON, for text data. An input's files are keyed `name`, `name\x001`, ... in name order, so this is how to tell them apart.
- **`LineMapping.Matched`**: whether the line matched a template line
- **`LineMapping.Matches`**: the matches on this line
- **`MatchMapping.StartCol`/`EndCol`**: the character range of the match (0-indexed, end exclusive). `EndCol` includes the line's trailing whitespace.
- **`MatchMapping.GroupName`**: the group that matched
- **`MatchMapping.TemplateLine`**: the 1-based line of the template text whose pattern matched (the template `CompileTemplate` or `CompileTemplateWithOptions` compiled). A `{{ _headers_ }}` line's header row, which a void group's line is like (no variables, no `ResultPath`), has it too. It is never a wrong line: it is 0, and left out of the JSON, when the line can't be placed without doubt (a line an `<extend>` brought in, a group whose text holds a pattern's text more or fewer times than it has patterns with that text, an `<extend>` outside a group), and for a template loaded from a save (`LoadCompiledTemplate`), which keeps no template text. A line inside a comment is never one.
- **`MatchMapping.ResultPath`**: the path in the result (e.g. `interfaces[0]`). A `.`, `*` or `[` inside a key, and a `\`, get a `\` before them, so `interfaces.Gi0/0\.10` is the key `Gi0/0.10` under `interfaces`, and `ports.Gi\[1]` the key `Gi[1]` (where `ports.Gi[1]` is item 1 of `Gi`). A list in a list gives a segment more than one index: `a[0][1]` is item 1 of item 0 of `a`. A record merged into the root of the results (a top group named `_`) has an empty path. A child `<group name="">` saves its records under the key `""` (#244), so its path ends in a `.` and an empty key: `p[0].` is the `""` key of `p`'s first record.

  A group with `output=` saves its records in an item of its own, added to the input's result after the other groups' results, as in Python TTP. The paths of its records, and of its child groups' records, are relative to that item. So with `<group name="a" output="o">` and `<group name="b">`, the input's result is `[{"b": ...}, {"a": ...}]`, and `a[0]` means index 0 of `a` in the second item. Tell the items apart by the path's first key, which is the top group's name. That doesn't work if two top groups have the same name and only one has `output=`: both get paths starting with `a`.
- **`MatchMapping.Variables`**: map of variable names to their character ranges
- **`MatchMapping.Template`**: for a template with child `<template>` tags, the name of the child template whose group matched (`CompiledTemplate.TemplateNames`), or the top template's name for a match of a top template's own groups; `ResultPath` is then a path in that template's results for the input. The matches on a line are listed in the order of `TemplateNames`, the top template's own last. It is empty, and left out of the JSON, for a template without child templates.
- **`MatchMapping.TemplateIndex`**: with `Template`, the position of its child among the children (`CompiledTemplate.TemplateNames`), which is the child's item of the results with the default `list` structure. Two children can have one name; `TemplateIndex` tells them apart. It is 0, and left out of the JSON, for the first child and for a template without child templates.

### Performance

Source maps cost time and memory when on. Leave them off unless you need them.

## YANG Validation

GoTTP can check each group's records against a YANG schema. This is a separate feature from Python TTP's output function `validate_yangson`, which GoTTP ports too ([#276](https://github.com/roc-ops/gottp/issues/276); see `docs/source/Outputs/Functions.rst`), with its own rules, described here.

### Enabling It

Add a `yang` attribute to the group, and pass the modules to `ParseWithValidation`:

```go
const ifsModule = `module ifs {
  namespace "urn:example:ifs";
  prefix ifs;
  container interfaces {
    list interface {
      key "name";
      leaf name { type string; }
      leaf mtu { type uint16 { range "68..9216"; } }
      leaf vrf { type string; mandatory true; }
    }
  }
}`

compiled, err := gottp.CompileTemplate(`<group name="interfaces" yang="ifs:interfaces/interface">
interface {{ name }}
 mtu {{ mtu | to_int }}
 vrf {{ vrf }}
</group>`)
if err != nil {
	log.Fatal(err)
}

result, err := compiled.ParseWithValidation(
	gottp.Inputs{"Default_Input": "interface Gi1\n mtu 1500\n vrf mgmt\n"},
	nil,
	&gottp.ParseOptions{
		YANGModules: &gottp.YANGModules{
			Modules: map[string]string{"ifs": ifsModule},
		},
	},
)
if err != nil {
	log.Fatal(err) // includes modules that fail to load
}

for group, v := range result.ValidationResults {
	fmt.Println(group, "valid:", v.Valid)
	for _, e := range v.Errors {
		fmt.Println("  error:", e.Message)
	}
	for _, w := range v.Warnings {
		fmt.Println("  warning:", w.Message)
	}
}
```

This prints `interfaces valid: true`.

### Which Calls Validate

- **Only `ParseWithValidation` validates** ([#58](https://github.com/roc-ops/gottp/issues/58)). `Parse` and `Runtime.Parse` ignore `YANGModules` and don't load the modules, so a broken module is not an error there.
- **`ParseStream`** returns `*TemplateNotStreamableError` when `YANGModules` is set and the template has a `yang=` group, because validation needs the whole result. Pass no `YANGModules` to stream without validation.
- **Validation doesn't change `Data`**. Invalid records are still returned.
- Without `YANGModules`, `ValidationResults` is empty. An empty `&YANGModules{}` counts as set: each `yang=` group gets an error, since the module can't be found.

### Supplying Modules

`YANGModules` has three fields, and you can use any of them together:

- `Modules`: a map of name to module text
- `Files`: file paths
- `URLs`: URLs to fetch

Submodules are accepted. A submodule is registered under its `belongs-to` module, and that module must be loaded too. A submodule sees the typedefs and groupings of its module and of sibling submodules. It doesn't see identities, features or extensions from a parent or sibling it doesn't include. A module that fails to parse makes `ParseWithValidation` return an error (`failed to load YANG modules: ...`).

### The `yang` Path

- The path is `<module-or-prefix>:<path/to/node>`, for example `ifs:interfaces/interface`.
- It names **data nodes**. `choice` and `case` are not data nodes, so leave them out: in `container sys { choice mode { case a { container alpha {...} } } }`, the path is `p:sys/alpha`.
- **It must name the node each record maps to**: the `list`, not its container. One level too high is an error:

  ```
  YANG path 'ifs:interfaces' defines none of the fields mtu, name; the path must name the node each match maps to (a list, not its container): did you mean ifs:interfaces/interface?
  ```

- A path that doesn't exist is an error too (`YANG path not found: ...`).
- A prefix that several loaded modules use is an error in a path. Use the module name instead.
- A path with no prefix (`interfaces/interface`) is looked up in every loaded module. It works when exactly one module has it. When several do, it is an error that names them (`path 'interfaces/interface' resolves in more than one module (a, b): add a module prefix, ...`), so it never depends on which module is tried first.

### Results

`ParseResult.ValidationResults` is a `map[string]*yang.ValidationResult` (an internal type: read its fields), keyed by group name. A nested group's key adds the parent record's index, for example `interfaces[0]`. A nested group without a `name=` is keyed by its parent's name and `(unnamed)`, for example `system.limits (unnamed)[0]`; when the parent has several such groups they are numbered from 1 in template order: `system.limits (unnamed 1)[0]`, `system.limits (unnamed 2)[0]`. Each result has:

- `Valid`: false when there is at least one error
- `Errors` and `Warnings`: `[]*yang.ValidationError`, with `GroupName`, `Path`, `Field` and `Message`. With `ParseOptions.EnableSourceMap`, `Input`, `Line` and `Column` say where the field came from: the input's source-map key, and a 1-based line and column. For a field no match captured, such as a missing one, they give the record's first line. Without source maps they are empty and 0.

Every `yang=` group gets an entry, even one that produced no records. Its path is still checked. With several inputs, a group's results are merged into one entry. It is valid only if every input's records are valid.

### Viewing a Module's Tree

`gottp yang tree` prints a module's schema as an RFC 8340 tree, the layout `pyang -f tree` prints, so you can see the data node paths a `yang` attribute can name:

```
gottp yang tree ifs.yang
gottp yang tree --yang-dir ~/yang/openconfig openconfig-interfaces
gottp yang tree --path /interfaces/interface ifs.yang
```

Give a module file, or a module name (`name` or `name@revision`; a name alone takes the latest revision found in any of the folders). Modules it imports or includes are read from the module file's folder, the library's `yang/` folder (when you are in a library, or give `--library`) and each `--yang-dir`: an import or include with a `revision-date` gets that revision, else the latest. `--path` prints only the nodes on that schema node path and everything under its last node. `--format json` prints each node with its details: type, the range and length the module states, patterns (an `invert-match` pattern, one a value must not match, listed apart), enum and bit names, defaults (refines applied) and units, each marked when it comes from the leaf's typedef, `when` (and, apart, the `when` of the `uses` or `augment` that added the node), `must`, description, the file and line it is defined at, and the `yang=` value that binds a group to it. It reads only, and writes nothing.

The text is `pyang -f tree`'s output byte for byte, with these differences: long lines are not wrapped (pyang's `--tree-line-length`), deviation modules are not applied, with `--path` an augment section is kept only when the path starts with its target (pyang keeps every augment section), and a `--path` that names no node (one an `if-feature` hides too) is an error, where pyang prints the nodes on the path up to it. As in pyang, every feature counts as supported, so an `if-feature` node shows unless its expression is false that way, and a submodule's tree shows its own nodes and those of the submodules it includes. A YANG 1.1 submodule may augment a node its module defines; gottp shows that augment where pyang 2.7.1 wrongly reports the node as not found. Modules goyang can't load (it rejects some valid ones, such as `ietf-ipv4-unicast-routing`, with "augment: already set") are an error. The editor shows the same tree: **View** on a YANG module in the 🧩 **Context** panel, and the module and schema buttons of a library parser, open a viewer with a collapsible, searchable tree, each node's details, and the module's source; a node a template group binds links to that group. gottp resolves each `yang` attribute as the template's check does, over the same modules (a library parser's schema, bundle or bound standard modules, else the YANG modules list), so a path the check refuses (for a library parser, one that names its module by prefix or names no module, as gate 2's `schema-binding` rule refuses; an ambiguous prefix, a path in several modules, no such node) links to nothing; a node's **Show in source** opens the revision the tree was built from.

### What Is Checked

Values are checked as JSON values. A captured value is a string, so an integer leaf needs `to_int`:

```
Field 'mtu' has invalid type string in item 0, expected uint16
```

Errors:

- a missing key leaf of a list entry, with `ParseOptions.YANGStrictListKeys` (`List key 'name' is missing in item 0`)
- a missing `mandatory` leaf (`Required field 'vrf' is missing in item 1`), including one inside a non-presence container the record doesn't hold, which exists whenever its parent does. An absent presence container, list or case is not required. A node below the record is named by its path from the record (`Required field 'state/oper' is missing in item 0`) ([#635](https://github.com/roc-ops/gottp/issues/635))
- `min-elements` and `max-elements` of lists and leaf-lists inside a record (`Field 'vlans' has 5 entries, more than max-elements 4 in item 0`)
- `min-elements` and `max-elements` of the list the path names, counted per list instance in the final results (`List 'interface' has 3 entries in the results at 'interfaces.interface' of input 'in', more than its max-elements 2`); an error only where it is certain (a place can hold fewer entries than a list split across places), else a warning that says why ([#343](https://github.com/roc-ops/gottp/issues/343))
- the type of each leaf. Integer leaves reject fractions. Integers past the int64 range, up to the uint64 maximum, are compared exactly. An `int64`, `uint64` or `decimal64` value may also be a string in RFC 7951's form (`"18446744073709551615"`, `"1.25"`; no spaces or exponent) ([#635](https://github.com/roc-ops/gottp/issues/635))
- `leafref` values: of the target's type, restrictions included, and, unless `require-instance false`, the value of a node the path selects (`Field 'name' value "x" has no leafref target: no node at ../config/name has this value (require-instance) in item 0`). Only a path that stays inside the record is decided; see Warnings ([#635](https://github.com/roc-ops/gottp/issues/635))
- `range` (`Field 'mtu' value is out of range in item 1`), and a union member type's `range` and `length`: the value must be valid for one member type, restrictions included
- `length`, counted in characters, not bytes: `héllo wörld` is 11 long
- `pattern`, as a whole-value match. A pattern RE2 can't express gives a warning and is not checked.
- `enumeration` names (`Field 'state' has invalid value "testing" in item 1, expected one of up, down`)
- `identityref` values (an identity derived from the base)
- `choice`/`case`: only one case may be present, and the mandatory nodes of the present case must be there
- `must` statements, on each data node they are on (each list entry and leaf-list element): `Field 'hi' fails must ". >= ../lo": hi is below lo in item 0`, with the statement's `error-message` when it has one ([#652](https://github.com/roc-ops/gottp/issues/652)). An optional leaf the record doesn't hold, or a non-presence container holding only such leaves, is absent, an empty node-set, so `must "not(ds/node) or ds/node = us/node"` is decided when neither leaf is there ([#931](https://github.com/roc-ops/gottp/issues/931)). A missing leaf isn't taken as absent (a `must` the held data decides on its own is still decided) when the record holds only part of its data (`itemize` with child groups), another group of the template saves at its node or below it (paths compared as the results hold them, a `_` segment skipped, so a parent writes into its `_` child's node, and an unnamed child writes into its parent's), the record holds a path value (`a` in `top.{{ a }}`, which the output holds as a key rather than a leaf; a variable filling the bound list's own key segment and named as the key, `k` in `top.ent.{{ k }}`, is the key leaf and doesn't count; [#956](https://github.com/roc-ops/gottp/issues/956) tracks the remaining cases), the group itemizes its records (with an `itemize` attribute or function, any `chain`, or a `functions` that names a variable whose value is known only when it runs: one the parse passes or the template is compiled with, a getter, or, when the group's functions are read from the datum's variables (with the parse's own group functions, or when the parse passes a variable the group's functions or defaults read), any name a `record`, `count` or `gpvlookup(..., record=...)` of the template may save, whatever its shape (`gpvlookup` saves under its `record` as the run keys it, so `record=True` saves `true` and `record=None` saves `null`), or any name at all when the template calls a match function the parse or the compile registers of its own with keyword arguments, or under a name that always gets them (`record`, `set`, `lookup`, `gpvlookup` and the like), which may then save one; a template variable whose own value can't itemize, or a name no variable can have, such as a function's own, is read as it is), another group's `itemize` path saves at the node, above it or below it, a `<vars name>` path saves at the node or below it, or above it with a variable named as the node's key there or at a dynamic path, any group of the template has a `chain` or a `functions` that names such a variable, several inputs merge into one `per_template` result, or an `<output>` has a macro or functions, which may change the results after they are validated. A mandatory leaf, a key, a leaf with a default, a leaf-list, a list, a presence container and a node above the record stay as before. One gottp can't decide is a warning (below)
- data under a `when` that is false, or under an `if-feature` whose feature `YANGModules.Features` doesn't list ([#345](https://github.com/roc-ops/gottp/issues/345), [#360](https://github.com/roc-ops/gottp/issues/360)). A `when` (or `must`) that compares an identityref with a literal written with a prefix, such as OpenConfig's `type = 'ianaift:ethernetCsmacd'`, compares the identities, the prefix read in the expression's module, as RFC 7950 says; yangson compares the strings, which never match ([#634](https://github.com/roc-ops/gottp/issues/634))

A `uses` statement's `refine` applies: its `presence`, `mandatory`, `if-feature`, `min-elements` and `max-elements` change what is required of its target. A refine gottp can't apply (a value it can't read, a path it can't follow, a target a `deviation` also changes) leaves its target and the nodes under it unrequired and their counts unchecked. A node under a `when` or an `if-feature` is required only while its condition is true; gottp evaluates `when` with yangson's XPath, and `if-feature` only when `YANGModules.Features` is set, and a condition it can't decide leaves the node unrequired, with a warning when that leaves something unchecked (see Warnings, and `docs/source/YANG Validation.rst`). Records are validated as a full data tree, state data included, so a mandatory leaf under `config false` is required too. Each record is checked as it was parsed: one that a `**` path merges into an earlier one is checked with its own values, plus what its child groups save into the merged dict, and with `itemize`, the records the values came from are checked (only for the fields they hold when the group has child groups, whose records have nowhere to go). The errors and warnings come in the same order on every run.

Warnings:

- a field the schema doesn't define (`Field 'extra' not defined in YANG schema`). A field named `<module>:<name>`, as RFC 7951 names an augment's node, is that node, checked as such; a qualifier naming another module is not
- a `when` or `must` gottp can't decide over the record ([#652](https://github.com/roc-ops/gottp/issues/652)): it reads a node the record doesn't hold, which another group or input may provide (a `must` takes an optional leaf the record doesn't hold as absent where it can, see above), climbs above the record, or uses XPath gottp doesn't evaluate over a record. The warning says what isn't checked: whether a node present under the `when` may exist (`Field 'ethernet' is present under when "...", which gottp can't decide here (...), so whether the field may exist isn't checked`), whether a node absent under it is required (`Field 'ethernet' is required if when "..." holds, ...`; only for a node that would be required), or the `must` (`Field 'hi' has must "...", which gottp can't decide here (...), so it isn't checked`)
- a leafref whose path leaves the record (an absolute path, or `..` above it): another group or input may hold the node it points at, so gottp can't check the value, and says so (`Field 'peer' is a leafref to /if:interfaces/if:interface/if:name, which the record can't show (the path leaves the record, or the record holds only part of its data), so its value isn't checked: ...`). So does one in a record that holds only part of its data (`itemize` with child groups), where the node may come later
- a missing key leaf of a list entry, without `YANGStrictListKeys`: one warning per list and key, counting the entries of every input (`List key 'name' is missing in 120 of 400 items (first: item 3); YANG requires it in instance data`). A nested group counts per parent result (`name[N]`). A later step often assigns the key, so it is not an error by default.

Not checked:

- `default`: defaults aren't supplied, to the data or to a `when` or `must` (which is then undecided, and warned about)
- key uniqueness across groups and inputs. A repeated key or `unique` value in a list inside a record, or among a group's records, is a warning ([#344](https://github.com/roc-ops/gottp/issues/344)); `YANGStrictListKeys` makes the one inside a record an error

## Stateless Parsing

A compiled template has no parse state. You don't reset it between parses:

```go
// Compile once
compiled, _ := gottp.CompileTemplate(template)

// Parse multiple times with different data
result1, _ := compiled.Parse(gottp.Inputs{"input": data1}, nil, nil)
result2, _ := compiled.Parse(gottp.Inputs{"input": data2}, nil, nil)
result3, _ := compiled.Parse(gottp.Inputs{"input": data3}, nil, nil)
```

### Concurrent Parsing

Compiled templates are safe for concurrent use:

```go
var wg sync.WaitGroup
for _, data := range dataList {
	wg.Add(1)
	go func(data string) {
		defer wg.Done()
		result, _ := compiled.Parse(gottp.Inputs{"input": data}, nil, nil)
		_ = result // process result
	}(data)
}
wg.Wait()
```

`Inputs` is a map, so each input name holds one input. The Python-style API (`NewParser`, `AddInput(data, inputName)`) keeps every input you add, even under a repeated name.

## Streaming

For large inputs with many records, `ParseStream` calls a function for each record instead of building the whole result:

```go
err := compiled.ParseStream(inputs, nil, nil,
	func(record map[string]interface{}, srcRange [2]int, groupPath string) error {
		fmt.Println(groupPath, record)
		return nil
	})
```

Not every template can stream. `gottp.WhyNotStreamable(compiled)` returns whether it can stream and, if not, the reasons (`(bool, []string)`), and `ParseStream` returns `*TemplateNotStreamableError` (`errors.Is(err, gottp.ErrTemplateNotStreamable)`) for it. The rules are in the [README](../README.md#streaming-mode-parsestream).

## Saving Compiled Templates

A compiled template can be saved as bytes and loaded later. Formats are `"gob"`, `"json"` and `"yaml"`.

```go
// Save compiled template
data, _ := gottp.SaveCompiledTemplate(compiled, "gob")
os.WriteFile("template.gob", data, 0644)

// Load later
data, _ = os.ReadFile("template.gob")
compiled, _ = gottp.LoadCompiledTemplate(data, "gob")
```

There is no code generator. To ship a precompiled template inside your binary, save it with a small program and embed the file:

```go
// ./save is a small program that compiles template.ttp and writes template.gob.
//go:generate go run ./save

//go:embed template.gob
var templateGob []byte

var parser *gottp.CompiledTemplate

func init() {
	var err error
	parser, err = gottp.LoadCompiledTemplate(templateGob, "gob")
	if err != nil {
		log.Fatal(err)
	}
}
```

Notes:

- Save and load with the same GoTTP version. A template saved by an older version may lack information newer code uses.
- YAML doesn't keep integers beyond 64 bits in `<vars>` and lookups. Use gob or JSON for those.
- Compiling is fast. Precompiling mostly saves shipping the template text.

## Best Practices

### 1. Compile Once, Use Many Times

```go
// Good: Compile once
compiled, _ := gottp.CompileTemplate(template)
for _, data := range dataList {
	result, _ := compiled.Parse(gottp.Inputs{"input": data}, nil, nil)
	_ = result
}

// Bad: Compiling repeatedly
for _, data := range dataList {
	compiled, _ := gottp.CompileTemplate(template) // Don't do this!
	result, _ := compiled.Parse(gottp.Inputs{"input": data}, nil, nil)
	_ = result
}
```

### 2. Check Errors and Warnings

```go
compiled, err := gottp.CompileTemplate(template)
if err != nil {
	log.Fatalf("Failed to compile: %v", err)
}
for _, w := range compiled.GetWarnings() {
	log.Printf("template warning: %s", w)
}

result, err := compiled.Parse(inputs, vars, nil)
if err != nil {
	log.Fatalf("Failed to parse: %v", err)
}
```

### 3. Use Variables for Reusability

```go
vars := gottp.Vars{
	"site":   "datacenter1",
	"region": "us-east",
}

result, _ := compiled.Parse(inputs, vars, nil)
```

## Examples

The `examples/` directory has complete programs:

- `basic/`: basic template parsing
- `macro/`: a match variable macro and a group macro
- `serialize/`: saving and loading a compiled template
- `python-api/`: the Python-style API

## Exporting a template for Python TTP

A template that uses gottp-only checks (`column("HDR")`, a group's `yang=` binding) doesn't run as meant in Python TTP: it logs `match variable function 'column' failed` and keeps the value unchecked, or stops on `yang=`. `gottp export ttp` writes the copy Python TTP runs, with each of those removed and every other byte kept:

```
gottp export ttp show_lldp.ttp > show_lldp_python.ttp
gottp export ttp --out /tmp/arp.ttp example-os/show_arp/default
gottp export ttp example-os/commands/show-arp/templates/1
```

`{{ x | column("A") | upper }}` becomes `{{ x | upper }}`. Each removal is a warning on stderr naming the template line, the variable or group and the header or binding, and the command still exits 0: the warnings say what Python TTP won't check. A template with nothing to remove is written unchanged, with no warning. Every `column()` call is removed, one a custom function replaces too, since the export can't see the compile or parse options (a variable *named* `column`, and comment text, are left alone). Without the check a header line can be read as a record, and a value under one column can be read under another's name, so type the first column of such a line or give each table its own group. The export runs nothing and reads no file: `<output>`, returners, `<input url>` and `validate_yangson` are kept as written, and an `<extend>` is kept with a warning, since a `column()` the extended template brings in is still there (export that template too; a template with an `<extend>` or a `<vars include>` and any `chain()` is refused, since the file may define or redefine the chained variable with a `column()`). A `column()` in a `<vars>` value, or in an item of a list value, is kept, with a warning: remove it by hand. A `chain()` of a variable that a `<vars>` statement gottp doesn't run may set is refused too ([#904](https://github.com/roc-ops/gottp/issues/904)). Python TTP has no sandbox, so the export also warns about each part it keeps that Python TTP runs as code or that touches the host ([#930](https://github.com/roc-ops/gottp/issues/930)): a `<macro>`; a `<vars>`, `<lookup>`, `<input>` or `<output>` body Python TTP loads with `exec` that holds a statement gottp doesn't read as a `name = value` line with a literal value (an `import`, a call, a `def`); a `file`, `syslog` or `terminal` returner; a file read (`<extend>`, `include=`, `<input url>`, a group's `input=` naming no `<input>`, `<lookup database="geoip2">`, `validate_yangson`); `dns`/`rdns`; and a `format="jinja2"` output (Python TTP's Jinja2 has no sandbox). Tag and attribute names are read as Python TTP reads them: `<vars Load="yaml">` is loaded as Python there, and `<output Format="jinja2">` is no Jinja2 output. Check those before running the copy. A template of literal `<vars>` and plain groups gets none. The editor's **File → Export Python TTP template…** does the same and lists the warnings. Go code calls `parser.ExportTTP(template)`. Details: [docs/PARSER_LIBRARY.md](PARSER_LIBRARY.md#the-python-ttp-export).

## Migration from Python TTP

If you're migrating from Python TTP, or upgrading from an earlier GoTTP, see [MIGRATION_GUIDE.md](MIGRATION_GUIDE.md).

## API Reference

See [pkg.go.dev](https://pkg.go.dev/github.com/roc-ops/gottp) for the API.
