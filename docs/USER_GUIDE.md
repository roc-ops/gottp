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

  The editor's ✨ Generate adds `column` itself (since `generate-core/44`, [#838](https://github.com/roc-ops/gottp/issues/838)) to tables whose rows leave cells empty, where word order can't tell the columns apart (a `+`-ruled table whose rows leave a cell empty is never read by its `+` rule, so it is pinned the same way, since `generate-core/59`; and a `+`-ruled table read by its rule is always pinned, every column, or it isn't read by its rule; where those pins are all the rule adds, it isn't read by its rule either). It writes each pinned line as a list group of its own, all with the table's name, so the records come in group order (every row the first line reads, then the next line's), not in input order; since `generate-core/49` ([#875](https://github.com/roc-ops/gottp/issues/875)) the lines stay one group, with the records in input order, when no two of them read rows of the same word count. It doesn't pin a table of `|` cells. Since `generate-core/46` ([#846](https://github.com/roc-ops/gottp/issues/846)) it also pins a table with a header column no sample fills, or a header name of several words the samples fill only in part (`tx_pkts_state` over values under `STATE` only, `out_err_drop_pkts` over values under `OUT-ERR` only), when the unfilled name is joined by `-` or `_` (`TX-PKTS`), and since `generate-core/49` a plain-word name too (`TXPKTS`, `Configured Speed`); where such a table can't be pinned, or has a header of two lines, its rows fail gate 1's `position-doubt` instead, except for an unfilled last column, which is pinned when it can be and otherwise left as it was. Since `generate-core/49` ([#816](https://github.com/roc-ops/gottp/issues/816)) a cell of single-spaced words (`admin down`) is read as one cell only where position proves its column (its edges match the column's in the other rows, it ends at a right-aligned column's header end, a dash rule fixes the column, or it ends before the next header word); otherwise gate 1 fails on the samples (the row is an unmatched line or in `position-doubt`), as it does for a row whose name runs under the next header. A table with one-word rows (a name and nothing else) is read as a table all the same, from its full rows: it gets its header names, and `column` only where the table is pinned. Its one-word rows, at its start or in its middle (and at its end, where it starts with one), are read by a `value` line in a list group of its own (`records*`), outside the table and apart from any label lines before it (`Device: sw1`), as when the table went unrecognised: each is a record of its own (`{"value": "Gi1/0/1"}`), never a row of the table, and an unseen table's one-word rows are each read, however many. That line reads every one-word line of the input its pattern matches, anywhere, so a one-word title, heading, prompt or footer of the same kind (`sw1#` where the rows have a digit, `Downlinks` where they are letters only) is a `value` record too, where without a one-word row in the samples it is an unmatched line. Which rows are one-word rows is decided by position only: a row at a table's start in one sample but not the others, a row whose word is also the first cell of the row next to it, and a name of letters only (`mgmt`, `lo`) are rows like any other (since `generate-core/53`, [#917](https://github.com/roc-ops/gottp/issues/917); before, a one-word row in the middle of a table that didn't start with one was a void line of its own text, #593). A header over one-word data rows only is no table. Since `generate-core/57` ([#925](https://github.com/roc-ops/gottp/issues/925)) Generate places a row's words as `column` reads them: in a sample laid out with spaces (some line has a gap of two spaces, or a tab and a space in one gap), a tab after a line's first word moves to the next 8-column stop, so a row like `Po6/27<tab>-  44  192.0.2.204` reads as the same row laid out with spaces, and the columns of a table whose rows are indented with a tab under a header indented with spaces (or not indented) count that tab by its width; the template keeps each line's indent as written. A sample whose gaps are tabs alone (tab-separated values), `|` rows, `label: value` lines and legend lines keep their tabs. A paragraph whose indents are of one width written two ways (`\t` and eight spaces) keeps its tabs, as before. A tab indent counts by its width only when every row of the table has one and the same tab indent, every sample writes the table's header line (its words) with one and the same indent of spaces or none, and every other line of every sample (blank and rule lines aside) is indented neither as the rows nor as wide as them, or is a row of the table or a one-word line with the rows' indent; a line of more words with the rows' indent anywhere in any sample (under a second copy of the header, past a `Page 2` line, in a second table) keeps it off. And the tab reading is kept only when every line it read at the stops is a line of a table read under a header (whose columns `column` checks), and every such line with a tab in its indent a line of a table whose tab indent counts by its width (a run of rows with no header, or a line of no table, never is); otherwise Generate builds the template as before `generate-core/57`, so the template, its doubts and gate 1 are exactly the earlier ones and such tables stay loud in gate 1, as before, rather than having rows run together, lost or read under the wrong column, since the engine matches an indent as written. Since `generate-core/59` ([#966](https://github.com/roc-ops/gottp/issues/966)) the decision is made a paragraph at a time (the lines between blank lines), not for the whole input: a tabbed line the reading can't place (a banner `Uptime<tab>3 days` of no table over a table indented with spaces, say) has its own paragraph read as before, and the other tables keep the reading. Where the reading is dropped for every paragraph, the template is the earlier one byte for byte, as above; where it is dropped for some paragraphs only, their lines are read as written, each line as before, while the rest of the template keeps the reading, so the template as a whole is a new one. Where a row (a line of a paragraph but its first, or a line alone in its paragraph) is indented with a tab and another with spaces alone or not indented at all (one table indented with spaces, or at the margin, in some samples and with a tab in others, say), a line the reading can't place turns it off for the whole input, as before: read a paragraph at a time, such a table was two groups, one per indent, and an unseen row was lost with gate 1 passing (review r968f, r968g). A banner at the margin (`Uptime<tab>3 days`, alone in its paragraph) over a table whose rows are indented with a tab is such a pair, so that input is read as before `generate-core/57` again (a known limit). Indents are read as written, never grouped by width: a header indented with eight spaces over rows indented with a tab, or rows that mix `\t` and eight-space indents, are lines of two indents, read as before, so such a table stays loud in gate 1 where it was (since `generate-core/59`, #966). Grouping indents by width was tried and dropped: a template line then read a row under either indent, so a line of another block written with the other indent (a second table, a line the samples don't show) was read as a row of the table, with gate 1 passing. A rule of dash runs joined by `+` (`---+-----+------`, `show module`) gives one column per run, as a rule of runs apart does, only where each `+` stands in a gap of the header and of every row (or where a word starts); otherwise the rule is read as before. And the `+` reading is kept only where every sample is that table alone and no row of it leaves a cell empty (only spaces under one of the rule's dash runs, or a row that ends before the last run; there the build without the `+` reading pins the columns with `column()` and fails gate 1 where it did, review r968g): the sample's first line that isn't blank is its header, the `+` rule is right under it, and every later line (blank lines and lines of spaces aside) is read as a row by the table's one group, the same group in every sample, and by no other. Anything else (a sample without the header, a line above it, the header or any rule printed again, one character wider, dashes only or with a `+` moved, a second table, a footer such as `Total Mac Addresses: 4`, a line read as fixed text or by another group, a row with a flag `*  777 ... static` read as text of its own, say) and the template is the one Generate builds without the `+` reading (the tab reading and two-line headers still apply, as above), with that build's doubts and gate 1 (review r968d, r968e, r968f). Gate 1 checks the `+` reading on the samples only, so the `+` reading is also kept only where Generate pins every column of the table with `column()` (each value checked against its header word's cell, ADR 0007; review r968h): an unseen row whose words don't sit under their own headers (a cell left empty, with a later cell of two words, so a word-order reading would put the words one column over) is then an unmatched line, gate 1 passing on the samples and coverage reporting the line on live input, never a value under another column's name. A table that can't be pinned so (headers centred over the runs, a cell under no header word, a value that touches a neighbouring header) is read without the `+` reading, as before (a known limit: the check reads the header's words, not the rule's runs). Where the pinned `+` build would differ from the build without the reading only by those pins (and the one group per pinned line that pinning writes), the build without it is kept, so a table that build reads with gate 1 passing reads as before. In every input tested so far (`show module` included) one of these conditions fails, so the `+` rule doesn't change the template yet (a gain there needs a column check by the rule's dash runs, a known limit). A two-line header is one header only where a rule sits right under its second line and each cell of that line starts or ends where a word of the top line does, and that line has at most half as many cells as the top line (`Interface ... Ch #` under eight words), so a note line or a row under a header (`mgmt  admin-dn  auto  none` over a rule) stays its own line. A second header line of one word at the first column's start (`Interface` under `Port-channel`), with a rule right under it, is a header line too, so the rows under that rule are read; a dash-and-`+` rule with a run over two header words two or more spaces apart (`Status  Speed` over one run) is read as before. Two shapes with gate 1 passing on a wrong reading fail gate 1 (`position-doubt`), decided by positions alone: rows past a blank line or a `Page 2` line that a table of their own reads with one value under two of the header's columns, and a row with empty cells (rows of the table on both sides of it, or rows above it in its paragraph and the paragraph's end below) that a group of one record joins with lines that are no part of it. The Python TTP export removes `column` and warns per variable, and once more when same-named groups are left: without `column` each of them reads the others' rows, so Python TTP returns those rows more than once, with values under another column's name. Since `generate-core/58` ([#965](https://github.com/roc-ops/gottp/issues/965)), a `|` row that strays from a numbered table (after a blank line, or missing its leading or trailing `|`) fails gate 1 `position-doubt` unless the line that reads it gives a captured value for every cell. A footer such as `| Total: 2 | errors: 0` passes. A footer whose value is a word only (`| Total: 2   | status: ok`, `errors: n/a`) is flagged by design, because by position alone it looks like a stray row (`| 192.0.2.39 | up`) whose value would be lost (a known cost; edit the footer's line to capture the word if you need it read).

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

### Python

gottp doesn't run `language="python"` macros: such a template compiles with a warning, and a parse that calls one of its macros fails ([#104](https://github.com/roc-ops/gottp/issues/104)). Leave `language` off and let the macro run as Starlark.

More detail is in [Macro Tag](source/Macro%20Tag/).

### Go Functions as Macros

To run Go code as a macro, register it with `CompileOptions.Functions.Macro` (see [Custom Functions](#custom-functions)).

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

`{{ x | column("A") | upper }}` becomes `{{ x | upper }}`. Each removal is a warning on stderr naming the template line, the variable or group and the header or binding, and the command still exits 0: the warnings say what Python TTP won't check. A template with nothing to remove is written unchanged, with no warning. Every `column()` call is removed, one a custom function replaces too, since the export can't see the compile or parse options (a variable *named* `column`, and comment text, are left alone). Without the check a header line can be read as a record, and a value under one column can be read under another's name, so type the first column of such a line or give each table its own group. The export runs nothing and reads no file: `<output>`, returners, `<input url>` and `validate_yangson` are kept as written, and an `<extend>` is kept with a warning, since a `column()` the extended template brings in is still there (export that template too; a template with an `<extend>` or a `<vars include>` and any `chain()` is refused, since the file may define or redefine the chained variable with a `column()`). A `column()` in a `<vars>` value, or in an item of a list value, is kept, with a warning: remove it by hand. A `chain()` of a variable that a `<vars>` statement gottp doesn't run may set is refused too ([#904](https://github.com/roc-ops/gottp/issues/904)). The editor's **File → Export Python TTP template…** does the same and lists the warnings. Go code calls `parser.ExportTTP(template)`. Details: [docs/PARSER_LIBRARY.md](PARSER_LIBRARY.md#the-python-ttp-export).

## Migration from Python TTP

If you're migrating from Python TTP, or upgrading from an earlier GoTTP, see [MIGRATION_GUIDE.md](MIGRATION_GUIDE.md).

## API Reference

See [pkg.go.dev](https://pkg.go.dev/github.com/roc-ops/gottp) for the API.
