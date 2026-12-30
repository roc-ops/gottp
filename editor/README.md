# GoTTP Browser Editor

A powerful browser-based TTP (Template Text Parser) template editor that runs entirely client-side using Go WebAssembly. This tool allows you to create, edit, and test TTP templates with advanced features like variables, lookup tables, and multiple output formats.

## Features

* **Client-side Processing**: Runs entirely in the browser using Go WebAssembly
* **Monaco Editor**: Professional code editing with syntax highlighting, auto-completion, and IntelliSense
* **Multiple Output Formats**: JSON, YAML, table, and CSV formats
* **Global Variables**: Define reusable variables for templates
* **Lookup Tables**: Define lookup tables for data enrichment (coming soon)
* **Export/Import**: Save and share complete configurations as `gottp-config.json` files
* **Workspace Management**: Save, load, and manage multiple workspaces
* **Real-time Processing**: Auto-process templates as you type
* **Error Marking**: Visual error indicators in template editor
* **Built-in Examples**: Pre-loaded TTP templates for common use cases
* **Professional UI**: Modern dark theme with dropdown menus, modals, and notifications
* **TTP Syntax Highlighting**: Custom syntax highlighting for TTP templates
* **Auto-completion**: Context-aware suggestions for TTP functions
* **Source Maps**: Visual debugging feature that shows which input lines matched which template patterns, with bidirectional navigation between input and output

## Getting Started

### Prerequisites

* A modern web browser with WebAssembly support
* Go 1.21 or later (for building the WASM module)
* Make (optional, for using the Makefile)

### Important: Build First!

**You must build the WASM module before running the editor.** The editor requires `gottp.wasm` and `wasm_exec.js`, which are build products: they are not committed to the repository (CI and the GitHub Pages deploy build them). Without them, the editor page shows an error saying how to build them.

### Building the WASM Module

From the repository root:

```bash
make -C editor build
```

This will:
- Compile the Go code to WebAssembly (`editor/gottp.wasm`), with the Go toolchain the Makefile pins, `-trimpath` and `-ldflags="-s -w"`
- Copy `wasm_exec.js` from that Go installation

After changing the engine or the bridge, `make -C editor wasm` rebuilds `gottp.wasm` alone. A build without `GOTTP_VERSION` is a development build, which shows an approval's diff but refuses to approve; `make -C editor wasm GOTTP_VERSION=v1.2.3` builds one that approves as that version.

### Running the Application

1. **Local Development Server** (recommended), from the `editor` directory:
   ```bash
   python3 -m http.server 8080
   ```
   Then open http://localhost:8080 in your browser.

2. **Direct File Access**: You can also open `index.html` directly in your browser, though some features may be limited due to CORS restrictions.

### Usage

1. **Load the Application**: Open the website and wait for the Go WebAssembly runtime to initialize
2. **Input Data**: Paste your raw text data in the left panel (add more named inputs with **+** on its tabs)
3. **Create Template**: Write or paste your TTP template in the middle panel
4. **Configure Variables** (optional): Open the 🧩 Context panel from the rail on the left and use its Variables section
5. **Process**: Click "▶ Process" in the top bar or tick "Auto"
6. **View Results**: See parsed results in the right panel
7. **Change Format**: Select output format (JSON, YAML, Table, CSV) in the Output pane's header
8. **Export**: Click "File" → "Export…" to save the complete configuration, or ⬇ in the Output header to download the result

### Example Templates

The application includes several built-in examples:

* **Cisco Interface Configuration**: Parse interface settings
* **Routing Table**: Extract routing information
* **System Log Parsing**: Parse various log formats
* **Network Device Inventory**: Extract device information
* **BGP Neighbors**: Parse BGP neighbor information
* **Simple Key-Value Pairs**: Parse simple configuration pairs
* **Cable Modem Status**: Parse a column-aligned status table

Click "File" → "Load example ▸" (or press Ctrl/Cmd+L) to try these templates.

## Advanced Features

### Global Variables

Define reusable variables that can be used in your templates:

1. Open the 🧩 Context panel → "Variables"
2. Enter variables in JSON format
3. Use variables in templates with `{{ variable_name }}`

**Example Variables:**
```json
{
  "site": "datacenter1",
  "region": "us-east",
  "environment": "production"
}
```

### Source Maps (Debug Feature)

The editor includes a powerful source map visualization feature for debugging templates:

* **Enable Source Maps**: Open the ⚙ Settings panel → Enable "Source Maps" checkbox
* **Visual Indicators**: 
  - Teal markers in the gutter indicate matched lines
  - Red markers indicate unmatched lines
  - Violet whole-line bands show each group match's line range: its own lines and its child groups' lines, from the first to the last (unmatched lines between them included). Where another group's record overlaps the range (say a `system` group with `hostname` at the top and `domain name` at the bottom, and interfaces between), the bands break around each other: a matched line is tinted only for its own record and that record's parents, an unmatched line for the innermost range it lies in, and each band carries on after the other in its own shade. Sibling records under the same parent alternate between two shades, each record's first line has a thin top edge and each later piece of a broken record a dashed one, and nested groups stack (deeper groups read darker)
  - Amber highlights show which parts of each line matched
  - Blue highlights show individual variable matches
  - Hovering shows a grey highlight with an outline, drawn over the bands, matches and variables (each kind of highlight has its own Monaco `zIndex`, `HighlightColors.DECORATION_Z`, all below Monaco's find matches so what ⌘F/Ctrl+F finds shows on top)
* **Bidirectional Navigation**:
  - Click on a match in the input editor to highlight the corresponding result in the output
  - Click on a property in the output editor to highlight the corresponding input line
  - Hover over matches to see tooltips with group names and result paths
* **Customizable Colors**: Adjust each highlight's colour and opacity in the ⚙ Settings panel; the swatch beside each shows the colour as the editor draws it (at that opacity over the current theme's editor background). Colours are kept per theme: a change applies to the theme you are in, and **Reset to theme defaults** drops that theme's changes
* **Palettes**: each theme has its own default palette, chosen so that editor text over every highlight, and every stack of them (group bands nested three deep under a match, a variable and the hover), keeps at least 4.5:1 contrast (layers stacked in the order the editor draws them: band, match, variable, hover; with Monaco's own hover tint under them where the pointer is, as on a hovered output group name), the line markers keep 3:1 against the gutter, and the highlights stay distinct from each other and from what they sit on, also under protanopia, deuteranopia and tritanopia simulation. `editor/test/palette.test.js` checks this; `node editor/test/palette-check.js` prints the numbers:

  | Control | Dark | Light |
  |---|---|---|
  | Matched Line Marker | `#4ec9b0` 90% | `#1b7c83` 90% |
  | Unmatched Line Marker | `#f14c4c` 90% | `#d1242f` 90% |
  | Group Highlight (alternate records at half) | `#8a5cc9` 45% | `#6639ba` 40% |
  | Match Highlight | `#7a4e00` 60% | `#e3b341` 60% |
  | Variable Highlight | `#0b4f9e` 45% | `#54aeff` 35% |
  | Hover Highlight | `#6a6a6a` 40% | `#6e7781` 30% |
  | Group Name Highlight (output) | `#7a4e00` 60% | `#f2cc60` 30% |
* **Find matches** (⌘F/Ctrl+F) are drawn over every highlight in their own opaque colours, set in each theme's Monaco theme (`EditorTheme.FIND_MATCHES` in `js/theme.js`; not in ⚙ Settings): the current match is boxed. Each differs from every highlight stack by OKLab ΔE 0.035 or more, also under the colour-blindness simulations, and the current one from the others; all text keeps 4.5:1 on them (the editor's text, the TTP and JSON token colours, the brackets). For that the light theme's TTP comments (`#007000`), JSON numbers (`#08704a`) and second bracket colour (`#1f6f1f`), and the dark theme's TTP comments (`#73a35e`), differ from Monaco's.

  | Find match | Dark | Light |
  |---|---|---|
  | Current match | `#472400`, border `#ffb454` | `#f7ea3c`, border `#8a5a00` |
  | Other matches | `#120900` | `#d4fc9c` |
* **On by default**: source maps are on unless you turn them off in ⚙ Settings (a setting stored before they became the default is ignored once)

### Export/Import

Save and share complete configurations:

* **Export**: Click "File" → "Export…" to download `gottp-config.json` file
  * Exports all editor state including:
    - Template
    - Input data
    - Variables
    - Lookup tables
    - YANG modules
    - Debug settings (source maps enabled/disabled)
    - Source map color customizations, for each theme (`sourceMapColorsByTheme`, read even when a hand-written file leaves out `optionsVersion`; a file from before the light theme has one set, which loads as the dark theme's)
    - Word wrap settings for all editors
* **Import**: Click "File" → "Import…" to load configuration from `gottp-config.json` file
  * Restores all exported settings automatically, the same way loading a
    workspace does: a file with no YANG modules clears the loaded ones
* **Workspace**: Use "File" → "Save workspace…"/"Load workspace…" for local workspace management
  * Workspaces include all the same settings as exports, and load the same
    way from "Load workspace…", "Manage workspaces…" and "Import…" (YANG
    modules, source maps on or off, and each theme's highlight colours
    included). Loading clears the last output and its Problems, and says
    "(YANG modules cleared)" when a workspace with none cleared some
* **Manage Workspaces**: Click "File" → "Manage workspaces…" to organize saved workspaces

**Note**: The exported `gottp-config.json` file can be directly attached to GitHub issues for bug reports, making it easy to reproduce issues with all editor settings preserved.

### User Interface

The application features a modern, organized interface:

* **Top bar**: **File ▾** (Save / Load / Manage workspaces, Load example ▸,
  Import… / Export…, Clear all), a breadcrumb ("Scratch pad", or library ›
  platform version › command › sample), **⌘K** for the command palette, and
  **▶ Process** and **Auto** (Save parser too, while a library parser is open)
* **Rail and side panels**: the icons on the left open one panel at a time:
  📚 **Library**, 🧩 **Context** (Variables, Lookup tables and YANG modules,
  one collapsible section each) and ⚙ **Settings** (the theme, source maps
  and their colours). Click the open icon again to close it. Drag the panel's edge to
  resize it (double-click resets it). At 1200 px wide or less the panel
  floats over the panes and closes when you click into a pane.
* **YANG viewer** (#870): **View** on a YANG module (Context panel), a
  library's `yang/` module, a parser's schema or a binding's module opens
  its RFC 8340 tree (the `pyang -f tree` text, as `gottp yang tree` prints
  it): a collapsible, searchable Tree tab with each node's details, a
  highlighted read-only Source tab a node jumps to, and the plain Text. A
  node a template group binds (`yang=`) is marked and links to that group
  (a `<group>` tag may span lines). The engine resolves each path
  (`yangBindings`, `engineYANGBindings`) as the template's check does, over
  the same modules: a library parser's gate 2 modules, with gate 2's
  module-name rule (the module by name, never its prefix or no module),
  else the YANG modules list; the viewer links only what it returns, so a
  path the check refuses links to nothing. **Show in source** opens the revision the tree
  was built from.
* **Command palette** (Ctrl/Cmd+K): type to search every command (menu
  items, panels, output formats, layout); ↑/↓ and Enter run one, Esc closes.
* **Output header**: Result (and, in library mode, Approved and Diff) tabs,
  Problems and Notes, each with its count, the format selector, ⬇ Download
  and word wrap
* **Status bar**: the library verdict (in library mode), the problem and
  note counts, the number of inputs and the compile and execution times.
  Click the verdict or the count to open Problems (Notes when there are
  notes and no problems); their tooltips say which.
* **Editor Headers**: Word wrap toggle checkboxes for each editor (Input, Template, Output)
* **Auto-completion**: Context-aware suggestions for TTP functions
* **Syntax Highlighting**: Custom highlighting for TTP templates
* **Professional Modals**: Beautiful dialogs for configuration and management
* **Light and dark themes**: ⚙ Settings → Appearance → Theme: **System** (the
  default) follows your device's light or dark setting and switches with it;
  **Light** and **Dark** stay put. The whole editor follows: panels, dialogs,
  tabs, Problems, the Monaco editors (TTP syntax colours tuned for each) and
  the source-map highlights (each theme has its own palette). The choice is
  saved with the editor's options.
* **Explain generated templates**: ⚙ Settings → Generate. On (the default),
  the ✨ Generate heuristic writes a `<doc>` of notes at the top of its
  template: which sample lines it ignored and why, where a lookup's legend
  came from, and the records each group makes. Off, it writes none. The
  choice is saved with the editor's options. See `docs/PARSER_LIBRARY.md`,
  "The Generate panel".

### Layout

The Input, Template and Output panes sit side by side with a divider between
each pair:

* **Resize**: drag a divider, or focus it and press ←/→. No pane gets
  narrower than 160 px.
* **Even out**: double-click a divider to give its two panes the same width.
* **Collapse**: the ‹ button in a pane's header collapses it to a thin strip
  with its name; click the strip to bring it back at its old size. The last
  open pane can't collapse.
* **Remembered**: sizes, collapsed panes, the open side panel and its width
  are saved in `localStorage` under `gottp-layout`. A missing or broken entry
  opens the default layout. "Reset layout" in the command palette restores
  the default sizes.

### Inputs

The Input pane has one tab per named input, plus **+** for a new one
(`input_2`, `input_3`, …). Each tab's **⋯** menu renames, duplicates, loads
a file into, or deletes the input; the last input can't be deleted, and
deleting one with text asks first. The command palette has the same
actions. The first input is `Default_Input`, so old workspaces open as they
were.

* **Names** must be unique (case-sensitive) and non-empty, with no leading
  or trailing spaces and no `,` `"` `<` `>` or `/` (gottp splits `input="…"`
  on commas, and `input/sample` names a sample; a saved name with `/` still
  loads). Sample names can't contain `/` either. Renaming an input that the template's `input="…"` names warns
  you; it doesn't change the template.
* **Routing**: a top-level group with `input="name"` (or a comma list)
  parses only those inputs; a group without one parses every input. All
  inputs go in one parse, and Output shows the combined result: one item
  per input, in the engine's order (the `input=` names in group order,
  then the rest sorted by name).
* **Source maps** are per input: every tab gets its matched and unmatched
  marks, and a red count of its unmatched lines (all of them, as the red
  gutter marks show). With a library open, the count's tooltip says how
  many of them gate 1 fails, which Problems lists, and how many Notes
  lists (#906). Hovering or clicking an
  output value shows the tab of the input it came from; Problems rows and
  marker links open the input's tab.
* **Samples** (#585): an input is one command or source, and it can hold
  several **samples**, captures of that command (as a parser library keeps
  several samples of one command). **Add sample** in the input's ⋯ menu
  (or the palette) adds one; with two or more, a **sample strip** under the
  tabs shows the input's samples, with **+** and a ⋯ menu per sample
  (rename, move left, move right, load a file, delete; the last sample
  can't be deleted). The input's tab shows how many it has (`×3`). Each
  sample is parsed on its own: the Output pane shows the shown sample's
  output (showing another sample parses it), and Process also parses each
  other sample, the input's text being that sample's and the other inputs'
  their shown samples', so Problems lists every sample's rows, each chip
  reading `input/sample`, and each sample tab has its own count of
  unmatched lines. Generate and gate 1 read the samples as one sample set,
  as they read a library parser's samples: every input's samples, a lone
  sample under its input's name (as before), several as `input-sample`.
* **Saved**: workspaces, Export/Import and the page's saved state keep
  every input and sample. `inputs` is still a `{name: text}` map, each
  input's shown sample, so a page from before samples opens the workspace
  with that sample in each tab. `inputSamples` holds each input's samples
  when it has more than one (`{name: {samples: [{name, text}], active}}`,
  the shown one's text `null`, since it is in `inputs`); a workspace with
  none, every one saved before samples, opens as one sample per input. An
  older page that saves the workspace again keeps only the shown samples.
  The page's own saved state also keeps a copy of every sample, each text
  whole, under a storage key older pages never write
  (`gottp-input-samples`). When an older page has saved the scratch pad
  without an input's samples, a bar over the Input pane offers them back,
  input by input, with **Restore** or **Discard**; nothing is restored
  unasked. Restore loses nothing: the missing samples are added after the
  input's current ones, which stay, the shown one shown. An input renamed
  or deleted there comes back as a new input of its old name, or
  `<name>-restored` when that name is now another input; the bar says
  which. Until the offer is answered, saves keep the copy; it goes only
  after Restore or Discard, or once every text it holds is in the inputs
  again. The scratch pad is saved before the copy, and if the copy doesn't
  fit in the browser's storage, the editor says so once.
* **Library mode**: a single-command parser is one input, its command, on
  the input row; its samples are that input's samples, on the sample
  strip, marked ✓, ○ or ✗ as the check left them; each sample is tested on
  its own. **+** adds a sample (Add sample, with the sample guard); library
  samples have no ⋯ menu.
* **A multi-input parser** (one that reads several commands, #477): a
  **sample-set picker** comes first in the strip, each set marked ✓, ○ or
  ✗; the tabs are the open set's **captures**, one per declared input, each
  marked ✗ when the check of the set found a failure in it (✓ otherwise).
  The parse is of the whole set, each capture under its input's name, so
  source-map marks, unmatched counts and click-to-source work per capture,
  and clicking an output value or a Problems row shows its capture.
  **+** adds a sample set.
* **Which input** (#566): with two or more inputs (or captures), a label at
  the top of the Output pane's Result tab says which input the Input pane
  shows and which item of the output's list is its result
  (`Input r2_routes → output item 1 of 2`, with a multi-input parser's
  command). The output lists every input's results, one item per input, in
  the engine's order (the template's `<input>` tags, then the groups'
  `input=`, then the rest sorted), which may not be the tabs' order;
  clicking the label shows the item. Before a parse there is no item
  number, and an input added or renamed since says it isn't in the last
  output. Renaming or removing a parsed input clears the stale output and
  Problems. Each Problems row has a chip naming the input it came from;
  clicking the chip opens that input at the line (or says it no longer
  exists). A problem about the template itself
  (compile, macro, allowlist, provenance, `<doc>`, XML) has a `template`
  chip, and a difference from the approved output an `output` chip. With
  one input there is no label and no chip.
* **Same-command inputs** (#567): when two or more scratch inputs look like
  captures of the same command, a hint over the Input pane says so: inputs
  are for different commands or sources, and captures of one command
  belong together as samples of one input. **Move into <first> as
  samples** (#585) moves them: each capture becomes one sample of the
  first input, its text unchanged (named after the input it came from),
  and the other inputs go. The template isn't changed; if it routes a moved
  input by name (`input="…"`), a warning says so. The hint then says what
  moved and offers **Undo**, which puts the inputs back exactly as they
  were, until the next edit of the inputs (an edit since would be lost).
  Two inputs look alike when
  they have the same command (and platform), when one of their first lines
  is a device prompt with the same command after it (`R1#show ip route`,
  `R2# show ip route`; a URL is not a prompt), or when their first two
  lines that aren't shared headers are the same once case, spacing and
  digits are set aside. Shared headers say nothing about the command and
  are skipped: XML and JSON opening lines (`<rpc-reply …>`, `{`), legends
  (`Codes: …`, `Status codes: …` and their indented lines), BGP table
  headers (`BGP table version is …`), and lines under 8 characters or with
  no letter. One matching line is not enough. **Dismiss** hides the hint
  for those inputs, and is remembered with the editor's
  options, by the inputs' names, across reloads.

### Problems

The Output pane lists what it finds in two tabs, by one rule: whether the
row blocks the parser (it fails a gate, or blocks Save and approve), not
by its colour (`blocks` and `KIND_BLOCKS` in `js/problems.js`, #867).

* **Problems** (blocking): template compile errors, samples that don't
  parse, YANG errors and warnings (both fail gate 2), Generate's failures
  and, with a library open, the engine's failures for the open parser
  (gate 1, gate 2) and the differences from the approved output. Its badge
  counts them, red when there is an error, amber otherwise.
* **Notes** (passed, worth a look): gate 1's warnings (an allowlist breach
  of a human-made or human-edited template; a model-made template's breach
  fails gate 1, so it is a problem), macro warnings, the sample guard's
  findings (with Accept… and Anonymize…), the verdict's schema note and
  input lines no group matched. With a library open, a line gate 1's
  `unmatched-line` rule fails is listed once, as that failure in Problems,
  and a line gate 1 didn't fail stays a note (#886); the Notes count of
  unmatched lines adds how many more Problems lists (#906). Its badge is
  neutral. A verdict that passes with gate 1 warnings says so: "Gate 1 and
  gate 2 pass on edge-1, 2 notes". The Library panel's verdict splits its
  rows by the same rule (#885): the failures, then gate 1's warnings under
  **Notes**, never as warning rows.

Each row is the same in either tab. A row's input is named as the Input
pane names it: a single-command library parser's one input is the shown
sample (`core-1 3`), as the Library panel's rows name it, not the engine's
`Default_Input` (#905). Click a row to go to the output value, the input line or
the template line; with several inputs, its chip opens its input. In JSON and YAML, each YANG problem and each difference
from the approved output has a wavy marker on its output value; a YANG
marker's hover links to the input line it came from. Table and CSV have no
markers. Input locations need source maps, which are on by default: with
them off, Problems and Notes still list every row, without input locations,
and each tab says so.

### Word Wrap Control

Each editor (Input, Template, Output) has a word wrap checkbox in its header:

* **Toggle Word Wrap**: Click the "Word Wrap" checkbox in any editor header to enable/disable word wrapping
* **Persistent Settings**: Word wrap preferences are saved to localStorage and persist across sessions
* **Export/Import**: Word wrap settings are included in exported configurations and workspaces

### Keyboard Shortcuts

* `Ctrl/Cmd + Enter`: Process template
* `Ctrl/Cmd + L`: Load example
* `Ctrl/Cmd + K`: Command palette (Clear all is in File and the palette, still behind its confirmation)
* `Ctrl/Cmd + S`: Save the open parser (library mode)
* `Escape`: Close modals, the palette and dropdowns

In the Template pane:

* `Ctrl/Cmd + /`: Comment the line out as `<!-- -->`
* `Ctrl/Cmd + Shift + O`: Go to a group (listed by name and results path, such as `interfaces.ipv4`)
* `Enter` between `<group …>` and `</group>` on one line: the cursor goes on a new line between them, at the tag's indentation (sample lines are never indented for you; leading whitespace is part of what a template line matches)

### Template folding

The Template pane folds by TTP tags, not indentation (`js/ttp-folding.js`). A
paired tag folds from its opening tag to the line before its closing tag, so
`</group>` stays visible; nested groups fold inside their parent. A
multi-line `<!-- … -->` folds as a comment, and `<!-- #region name -->` to
`<!-- #endregion -->` as a region. Tags inside comments, inside `{{ … }}`
and inside the bodies of `macro`, `doc`, `input`, `lookup`, `vars` and
`output` (and their short names `variables`, `v`, `i`, `in`, `o`, `out`)
don't count, and a tag opened and closed on one line doesn't fold.
Unbalanced text still folds: a stray closing tag is ignored, an unclosed
opening tag is dropped, and a closing tag pops to the nearest open tag of
its name. The same scan lists the groups (`<group>`, `<g>`, `<grp>`) for
go-to-symbol and the outline. Sticky scroll follows the outline, so it pins
the enclosing group's line only, never `<template>`, `<macro>`, `<doc>` or
`<lookup>`.

## Technical Details

### Architecture

* **Frontend**: HTML5, CSS3, JavaScript (ES6+)
* **Go Runtime**: Go WebAssembly (WASM)
* **Text Processing**: GoTTP library
* **Code Editor**: Monaco Editor with custom TTP language support
* **Styling**: Modern CSS with dark theme, dropdowns, and modals
* **Storage**: LocalStorage for workspace persistence

### File Structure

```
editor/
├── index.html              # Main application page
├── css/
│   └── main.css            # Application styles
├── js/
│   ├── app.js              # Main application logic
│   ├── wasm-bridge.js      # WASM loading and function wrappers
│   ├── examples.js         # Sample templates and data
│   ├── result-path.js      # Source-map ResultPath helpers (escaped keys, indexed lookups, child templates)
│   ├── theme.js            # Light / dark / System theme: the page's data-theme, Monaco themes
│   ├── highlight-colors.js # Source-map highlight colours: per-theme palettes, each control's CSS, swatches, group ranges
│   ├── problems.js         # Problems and Notes: collecting them, the tab of each, and locating them in the output
│   ├── inputs.js           # Named inputs: the Input pane's tabs, naming and the engine's input order
│   ├── layout.js           # Resizable, collapsible panes and their remembered sizes
│   ├── shell.js            # Top bar, command palette, rail and side panels, Output tabs
│   ├── library-store.js    # Parser library stores: folder, working copy, change sets
│   ├── library-mode.js     # The editor with a parser library open
│   ├── generate-core.js    # Generation core: heuristic, engine checks, ranking, prompts, provenance
│   ├── generate-webllm.js  # The WebLLM ModelRunner (WebLLM imported only on the person's click)
│   ├── generate-openai.js  # The model-server ModelRunner: Ollama, LM Studio, llama.cpp, vLLM (OpenAI-compatible API, #608)
│   ├── generate-panel.js   # The ✨ Generate panel: candidates, failures, refine, schema, save
│   ├── ttp-folding.js      # The Template pane's tag folding, group symbols and Enter between tags
│   └── monaco-config.js    # Monaco Editor configuration
├── test/
│   ├── result-path.test.js   # Tests for result-path.js
│   ├── highlight-colors.test.js # Tests for highlight-colors.js
│   ├── theme.test.js         # Tests for theme.js
│   ├── palette.test.js       # The palettes' contrast and colour-blindness checks (palette-check.js)
│   ├── css.test.js           # main.css's theme variables: no self-reference, text contrast
│   ├── layout.test.js        # Tests for layout.js
│   ├── shell.test.js         # Tests for shell.js
│   ├── problems.test.js      # Tests for problems.js
│   ├── inputs.test.js        # Tests for inputs.js (and routing on the real engine)
│   ├── library-store.test.js # Tests for library-store.js
│   ├── generate-core.test.js # Tests for generate-core.js and generate-webllm.js (fakes; real engine)
│   ├── generate-openai.test.js # Tests for generate-openai.js (a fake fetch per server) and the panel's model-server paths
│   ├── generate-panel.test.js # Tests for generate-panel.js's pipeline (a fake model; real engine)
│   ├── ttp-folding.test.js   # Tests for ttp-folding.js
│   └── fakes.js              # File System Access and IndexedDB fakes
├── tools/
│   └── mixed-kinds.js      # Generate's mixed-kind detector: compares two corpus scans (made outside the repo)
├── testdata/
│   └── example-library/    # An invented parser library for tests and manual checks
├── wasm/
│   ├── main.go             # WASM entry point and JS bindings
│   ├── engine.go           # The parser library engine calls' JS bindings
│   ├── bridge/             # The engine calls themselves (host-testable)
│   └── go.mod              # Go module for WASM
├── Makefile                # Build script
├── README.md               # This file
└── .gitignore              # Ignore WASM build artifacts
```

### Browser Compatibility

* Chrome/Chromium 57+
* Firefox 52+
* Safari 11+
* Edge 16+

WebAssembly support is required for the editor to function.

## TTP Template Syntax

TTP uses a template-based approach to parse text data. Here are some key concepts:

### Basic Template Structure

```xml
<template name="example">
<group name="items*">
{{ variable1 }} {{ variable2 }}
{{ variable3 | to_int }} {{ variable4 | re("\\d+") }}
</group>
</template>
```

### Common TTP Functions

* `to_int`: Convert to integer
* `to_float`: Convert to float
* `re("pattern")`: Regular expression matching
* `contains("text")`: Check if text contains substring
* `split("delimiter")`: Split text by delimiter
* `upper`: Convert to uppercase
* `lower`: Convert to lowercase
* `strip`: Remove whitespace

### Group Types

* `group*`: Multiple results (list)
* `group`: Single result (dict)
* `group**`: Nested groups

For more detailed TTP documentation, visit the [GoTTP User Guide](../docs/USER_GUIDE.md).

## Development

### Running the JS Tests

The source-map navigation helpers in `js/result-path.js`, the pane layout
maths in `js/layout.js`, the shell helpers in `js/shell.js` (panel width,
breadcrumb, palette filter), problem collection and the output locators in
`js/problems.js`, the input naming and order helpers in `js/inputs.js`, the
generation core and the Generate panel's pipeline in `js/generate-core.js` and
`js/generate-panel.js` (with a fake model; no model is downloaded), and
the parser library stores in
`js/library-store.js` have Node tests (Node 18 or later, no
dependencies). From the repository root:

```bash
make -C editor wasm   # the tests that run the real engine load editor/gottp.wasm
node --test editor/test/*.test.js
```

Without `editor/gottp.wasm` the tests that run the real engine are skipped and say how to build it; with `CI` set, they fail instead.

The WebAssembly bridge's engine calls (`wasm/bridge`) are plain Go and test on
the host (`editor/wasm` is a module of its own, outside the root `go.work`):

```bash
cd editor/wasm && GOWORK=off go test ./bridge/
```

### Parser libraries

The 📚 **Library** panel creates a new library, opens a parser library folder
or imports a library zip, and, with a library open, exports a zip or failure
reports through the sample guard and manages the library's anonymizer key. It
also holds the library tree and, under it, the open parser's verdict and
sample guard line; it opens by itself when a library opens and no other panel
is open. The Output pane's **Approved** and **Diff** tabs hold the open
sample's approved output and the engine's compare with it (which runs on
Save), with **Approve sample** and **Approve parser** in their header. See
[docs/PARSER_LIBRARY.md](../docs/PARSER_LIBRARY.md#the-editor). To try it,
open `testdata/example-library` (Chromium) or zip it and import the zip. Its
MAC addresses are findings, so exporting it shows the guard's block dialog.

### Adding New Examples

To add new examples, edit `js/examples.js` and add entries to the `TTP_EXAMPLES` object:

```javascript
'new_example': {
    name: 'Example Name',
    description: 'Example description',
    data: 'Raw text data...',
    template: 'TTP template...'
}
```

`data` and `template` are usually JS template literals (backticks). JS drops the backslash from an escape it doesn't know, so `\s+` reaches the engine as `s+`; write plain spaces instead (TTP matches one or more spaces for each). Every non-blank input line must be matched: capture lines that carry data, and ignore banners, column headers and separators with a `void` group (`Header words {{ _start_ }}`), the same rule the parser library's gate 1 applies to generated templates. `TestEditorExamples` in `test/comparison` runs every example through GoTTP and Python TTP and fails if a template has a backslash, captures nothing, leaves an input line unmatched, or differs from Python TTP.

### Customizing Styles

The application uses CSS custom properties for theming, defined in `css/main.css` once for the dark theme (`:root`, `[data-theme="dark"]`) and once for the light one (`[data-theme="light"]`). Use a variable for any new colour so it works in both. Colours kept on purpose: the favicon and app icons, the web manifest's colours, and the `<meta name="theme-color">` default (js/theme.js sets it per theme). Monaco's own colours are kept too, except where they miss 4.5:1 (on the background or on a find match): the light theme's second bracket-pair colour, JSON numbers and TTP comments, the dark theme's TTP comments, and both themes' unexpected-bracket red are overridden in `js/theme.js`, as are the find-match colours. The editors' text layers are kept at native scroll 0 (`EditorLayout.pinNativeScroll`): Monaco scrolls them itself, and a browser scroll of them would leave the text under the line numbers. `editor/test/css.test.js` checks that no variable refers to itself (it would compute to nothing) and that secondary and muted text keep 4.5:1 on every panel background in both themes.

### Extending Functionality

The modular architecture makes it easy to extend:

* `wasmBridge`: Handles WASM and GoTTP operations
* `GottpEditor`: Manages UI, Monaco editors, modals, and user interactions
* `examples.js`: Contains sample data and templates
* **Monaco Editor**: Professional code editing with TTP syntax highlighting and auto-completion
* **Export/Import System**: File-based configuration sharing
* **Modal System**: Reusable modal components for configuration dialogs
* **Dropdown System**: Organized menu system for better UX

## Troubleshooting

### Common Issues

1. **Slow Initial Load**: WASM downloads and initializes on first load. Subsequent loads are cached.
2. **Memory Issues**: Large datasets may cause memory issues. Try processing smaller chunks.
3. **Template Errors**: Check template syntax. The application provides detailed error messages and visual indicators.
4. **Browser Compatibility**: Ensure your browser supports WebAssembly.
5. **Auto-completion Issues**: If suggestions don't appear, ensure you're typing in the template editor and check the context.
6. **Empty Results**: If you get empty results `[{}]` when the template should match (an empty input gives `[]`, as in Python TTP):
   - Check for trailing spaces/newlines in your pattern - try removing them
   - Verify variable whitespace matches the input data spacing
   - Try using `_exact_space_` flag if you need exact space matching
   - Group names with wildcards (like `show.cable.modem*`) should work, but verify the pattern matches

### Performance Tips

* Use specific regular expressions in templates
* Avoid overly complex nested groups
* Process data in reasonable chunks
* Clear results between large processing runs
* Take advantage of auto-completion for faster template writing

## License

This project is licensed under the same license as the main GoTTP project.

## Acknowledgments

* Built on the excellent Go WebAssembly support
* Uses the powerful GoTTP library
* Code editing powered by Monaco Editor
* Inspired by the TTP-Editor project

