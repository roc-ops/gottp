# Known Differences Between GoTTP and Python TTP

This is the list of known differences between gottp and Python TTP 0.10.1. The user-facing summary is the Sphinx page `docs/source/Differences from Python TTP.rst`, which links each entry here; when you add an entry here, add a line there too.

> **TTP's own test suite:** the compliance measure for Python TTP 0.10.1 is now [`test/ttpsuite`](../ttpsuite/README.md), which replays the 200 auto-portable cases from TTP's `test/pytest` and compares strictly (no list unwrapping). Every TTP-suite case that differs is listed in `test/ttpsuite/known_failures.json` with its tracking issue. Python `<macro>` code running as Starlark is recorded there as `design: python macro`.

For current pass counts (TTP suite, repros, comparison tests), see [`test/ttpsuite/README.md`](../ttpsuite/README.md).

## Python TTP functions gottp doesn't support

Each of these is skipped when the template runs. In the `functions=`/`chain=` form it compiles with a `GetWarnings()` entry ("is a Python TTP function that is not supported by gottp; it is skipped"). Written as a group attribute (`<group str_to_unicode="">`) it warns the same way (#251). Output `validate_yangson` and `format="n2g"` aren't skipped: they fail the parse (see below).

### Group `str_to_unicode`
- **gottp:** `str_to_unicode` is skipped (Go strings are already Unicode).

### Group `lookup` with the `template=` or `group=` source (#306)
- **gottp:** the group function `lookup` (`lookup=` or `functions="lookup(...)"`) reads its table from `name=` only. With `template=` or `group=` and no `name=`, it compiles with a warning and keeps the record as it is.
- **Python TTP 0.10.1:** looks the value up in another template's results (`template=`, its first input's) or in a group's results so far (`group=`). Tracked in #306, with the match function's `template=` and `group=`.

### Output `validate_yangson` and the `n2g` formatter fail the parse (#276, #277)
- **gottp:** both wrap large Python libraries (yangson, N2G) that gottp doesn't port. A template that uses `validate_yangson` (as an attribute or in `functions=`) or `format="n2g"` compiles with a `GetWarnings()` entry, and the parse fails with `output function validate_yangson is not supported by gottp` or `output format n2g is not supported by gottp`. Before v0.2, `validate_yangson` was skipped silently and `n2g` failed with `unknown output format: n2g`. For YANG validation use a group's `yang=` attribute with `ParseWithValidation` (see `docs/source/YANG Validation.rst`).
- **Python TTP 0.10.1:** validates the results with yangson (#276), or draws a yEd or draw.io diagram with N2G (#277).
- **gottp's `yang=` compared with yangson:** `yang=` follows RFC 7950, as yangson does, with these differences:
  - `when` is evaluated with a small XPath 1.0 subset (relative paths, comparisons, `and`/`or`, `not()`, `count()`, `derived-from()`, `derived-from-or-self()` and a few string functions). A `when` gottp can't decide is unknown: the node is not required and its data is checked as if it existed, where yangson may report `missing-data` or `member-not-allowed` (#345). Unknown are absolute paths, predicates, arithmetic and other functions; a path above the record, to a node the record doesn't hold, or reaching more than 256 nodes; an identityref compared as a string; the dummy node's string value; and the comparisons where XPath 1.0 and yangson (which compares Python values) differ: a node-set with a boolean, `=`/`!=` between a number and a node that isn't an integer leaf, values of different types, and strings that aren't plainly numbers.
  - Where gottp decides a `when`, its verdict is meant to be yangson's: `TestWhenXPathOracle` checks every decided case of `xpath_test.go`, and `TestYangsonOracle` the `when` cases of `validator_cluster_test.go`, against yangson 1.6.7. One decided case is known to differ, where gottp follows RFC 7950 and is the more lenient: yangson evaluates a `when` on a list at the dummy node, as RFC 7950 7.21.5 says, and then again inside each entry, so it rejects two entries of `list l { when "count(../l) = 1"; ... }` with `member-not-allowed`, which gottp accepts.
  - `if-feature` is evaluated only when `YANGModules.Features` is set. By default it is unknown, as above, where yangson treats every feature its YANG library doesn't list as unsupported (#345).
  - A missing list key is a warning, which leaves `Valid` true, where yangson reports `missing-data`: gottp validates parsed records, which a later step may complete with their keys. `ParseOptions.YANGStrictListKeys` makes it an error, as in yangson (#171).
  - A repeated key or `unique` value in a list inside a record is a warning, where yangson reports `non-unique-key` or `data-not-unique`; `YANGStrictListKeys` makes it an error. Among a group's records, which may not be one list instance, it is always a warning, and records of different inputs or groups are not compared (#344). An entry lacking one of a `unique`'s leaves is not compared, even when the leaf has a default.
  - `min-elements` and `max-elements` of the list the path names are a warning about a group's records (per input), not an error, and a group without records is not checked (#343).
  - `must` isn't checked.
  - A single record where a list is expected counts as one entry. A child group with one record saves it as a map, which is not RFC 7951 JSON for a list.
  - `TestYangsonOracle` in `internal/yang`, run with `GOTTP_YANGSON_PYTHON` set to a Python with yangson 1.6.7, compares the verdicts of `validator_cluster_test.go`'s cases with yangson's; `TestWhenXPathOracle` compares the `when` expressions gottp decides.
- **Test status:** the `test_yangson_*` cases and `test_N2G_formatter/test_n2g_formatter` in `test/ttpsuite`. Three `test_yangson_*` cases write `validate_yangson` in the output tag's body, which gottp reads since #101, so they fail the parse too.

### Output `deepdiff`: type names, key order and unported arguments
- **gottp:** `deepdiff` runs DeepDiff 8.6's algorithm (`internal/deepdiff`, tested against DeepDiff 8.6.2 on 4000 generated comparisons) and gives the same report keys, values and `root[...]` paths, with these differences:
  - `old_type` and `new_type` in `type_changes` are the text Python prints for the type, such as `"<class 'int'>"`. A Go result can't hold a Python type, and TTP's own `json` formatter fails on one.
  - With `verbose_level` 0 or 1, `dictionary_item_added` and `dictionary_item_removed` are lists of paths (DeepDiff's ordered sets). gottp's dicts keep no insertion order, so the walk visits a dict's keys in sorted order: when several keys of one dict are added or removed, their paths come sorted, where DeepDiff lists them in insertion order. TTP's insertion order is the order its results added the keys, which isn't always the input's line order.
  - `template_before` names any template, as in TTP: every template is parsed before any template's outputs run (#303), so an earlier template's results are compared after its outputs, a later one's before them, and the output's own template's as they are when the output runs. The one difference: a group's `output=` runs while its template is parsed, and gottp doesn't keep a template's results part-way, so a group output's `template_before` that names its own template fails the parse, where TTP compares with the inputs parsed so far.
  - With `add_field`, the report is added to the results it compares, so in TTP, when the report holds those results (a `type_changes` `new_value` of the whole results, say), the results hold themselves. gottp never builds that cycle: the report holds a deep copy of the results as they were when it was added (without the report; a second `add_field` report's copy holds the first report). So later outputs, formatters and `Parse`'s caller can walk the results (a cycle overflowed the stack of a later `deepdiff`, macro or `csv`/`tabulate`/`jinja2` formatter, #286), and the data is otherwise TTP's. The text formatters write the copy in full where TTP writes the recursion: `yaml` where PyYAML writes `&id001` and `*id001`, `pprint` where pprint writes `<Recursion on dict with id=...>`, `csv`, `tabulate` and `jinja2` where Python writes `{...}` or `[...]`. `format="json"` writes the results, where TTP's fails on the report's types (`Object of type type is not JSON serializable`), as above. A Go value that holds itself, passed by a caller, fails the `yaml` and `pprint` formatters.
  - `input_before` with `results="per_template"`, and a `mode` other than `bulk` and `iterate`, fail the parse, where TTP logs an error and returns the results with no comparison.
  - DeepDiff arguments other than `ignore_order`, `verbose_level`, `threshold_to_diff_deeper`, `cutoff_distance_for_pairs`, `cutoff_intersection_for_pairs`, `max_passes` and `view="text"` (`exclude_paths`, `significant_digits`, `report_repetition`, `ignore_numeric_type_changes`, ...) fail the parse, unless they have their default value. An argument DeepDiff doesn't take fails as in DeepDiff (`ValueError`).
- **Python TTP 0.10.1:** runs Python's DeepDiff with any of its arguments.
- **Test status:** the three `test_*_deepdiff_*` cases in `test/ttpsuite` pass, and so do the `issue80_deepdiff_*` repros except `issue80_deepdiff_in_order_reordered` (key order) and `issue80_deepdiff_per_template_input_before`. The `issue303_template_before_*` repros cover a later template, an earlier one with outputs, and the output's own template; `TestChildTemplatesDeepdiffTemplateBefore` covers `CompiledTemplate.Parse`. The report holds the results' own dicts, as DeepDiff's does, so a later output function that changes them in place (`dict_to_list`) changes the report too (#286, the `issue286_*` repros). `TestDeepdiffAddFieldSnapshot` and `TestDeepdiffAddFieldSnapshotList` cover a report added to the results it holds (a dict and a list), with every later output above and two `add_field` reports, compared with TTP 0.10.1's text with the copy where TTP writes the recursion; `TestCyclicValues` in `internal/pyfmt` covers a cyclic Go value.

### `language="python"` macros don't run (#104)
- **gottp:** gottp has no CPython engine. A `<macro language="python">` (or `"py"`) compiles with a warning, and a parse that calls one of its macros fails. The `python` build tag that was meant to run them through CGO never compiled and was removed (#104). Starlark is the default, and a `<macro>` without a `language` attribute runs Python macro code as Starlark (see the Starlark entries below).

## Cerberus validation

The group functions `validate` and `cerberus` and the output function `validate`.
gottp ports Cerberus 1.3.8, the version TTP 0.10.1's `full` extra installs, so these functions give Cerberus's verdict and its `errors` dict, messages and nesting included, for every rule of Cerberus's own `Validator` (`internal/cerberus`, checked against Cerberus on generated schemas). The differences:
- **Python code in a schema (gottp extension: fails the compile).** gottp's `<vars>` hold Python literals only, so a schema with a lambda or other code (`'coerce': lambda v: v.lower()`, `'check_with': my_func`) is kept as its text, and a template that validates with it fails to compile, naming the variable. TTP runs the code. A string where Cerberus wants a callable (`'coerce': 'int'`, `'check_with': 'is_odd'`) names a method of a custom `Validator` class, which TTP doesn't have, so it is a `SchemaError` in both.
- **A schema Cerberus rejects fails the compile (deliberate).** TTP raises Cerberus's `SchemaError` when the first record (or, for the output function, the results) reaches the function, and its parse succeeds when none does. gottp checks a `<vars>` schema when the template compiles, so the template fails at once with the same `SchemaError`. A schema passed to `Parse` is checked when the function runs, as in TTP.
- **Dict order (fails where it could change the result).** Cerberus takes a dict's keys in insertion order. gottp keeps the written order of a `<vars>` schema's dicts (python, json and yaml `<vars>`, not a yaml mapping with a `<<` merge key; a saved template keeps it, for the variables a Cerberus function names as its schema; a template saved by an older gottp has no order, so it fails the parse where the order matters, telling to recompile it), so a field's rules run in their written order, as in Cerberus. gottp's records keep no order, and neither does a dict passed to `Parse` nor an `allow_unknown` argument: their keys are taken in sorted order. Where that could change the verdict or the errors, gottp fails instead:
  - **A record with two fields of a rename chain or collision fails the parse**: a record that has two fields the schema renames to the same name (`{'desc': {'rename': 'description'}, 'descr': {'rename': 'description'}}` and a record with both `desc` and `descr`), or a field and the field it is renamed to when that one is renamed too (`{'c': {'rename': 'a'}, 'a': {'rename': 'b'}}` and a record with both `c` and `a`, or two fields renamed to each other). The error names the two fields and the record. Cerberus renames a document's fields in the document's order: with the chain above and `'b': {'type': 'integer'}`, `{'c': 1, 'a': 'x'}` validates in Cerberus (`c`'s `1` goes to `a`, then on to `b`), but in sorted order `a`'s `'x'` would go to `b` first and fail `type`. Such a schema compiles, and a record with only one of the fields validates as in Cerberus, whose result doesn't depend on the order then.
  - **A schema whose rules order is unknown fails the parse** (a dict passed to `Parse`, or `allow_unknown` rules) when a field has a rule that can stop its other rules (`dependencies`, `schema`, `items`, `keysrules`, `valuesrules`, `allof`, `anyof`, `noneof`, `oneof` and their shortcuts such as `anyof_type`) and another rule that isn't `nullable`, `readonly`, `type` or `empty` (which Cerberus runs first). With `{'a': {'schema': {'type': 'string'}, 'maxlength': 1}}` and `{'a': {'x': 1, 'y': 2}}`, Cerberus runs `schema` first, which stops at `must be of dict type`; sorted, `maxlength` would run first and add `max length is 1`.
  - **What can still differ:** a message that lists a record's keys or values in the record's order. `unallowed values (...)` for a dict value (`allowed`) lists its keys sorted, and a dict inside a listed value prints its keys sorted. When a field gets two errors with the same path from one rule (`dependencies: ['b', 'a']`, both missing), their order comes from Cerberus's sort of all the document's errors (see "Equal errors" below), so it can depend on the record's field order. And for a document Cerberus fails on with an internal exception (such as `There's no handler for 'b' in the 'validate' domain.` for a list schema applied to a dict), which exception it raises can depend on the record's order; gottp fails with one too, possibly another.
- **`regex` runs with Go's RE2 (fails the compile).** A Cerberus `regex` is a Python regex. gottp translates it for Go's RE2 engine, as it does a template's regexes, so a pattern RE2 can't express (a lookahead or lookbehind, a backreference, a possessive quantifier) fails the compile (the parse, for a schema passed to `Parse`), naming the construct. So does a pattern Python rejects, where TTP raises `re.error` only when a string value reaches the rule. gottp compiles every `regex` constraint, also inside `allof_regex`, `keysrules` and the other nested rules, when it checks the schema.
- **Set order.** `missing members {...}` (`contains`), `unallowed values [...]` (`forbidden` with a list value) and `Unsupported types: ...` list Python set items in hash order, which for strings changes from run to run; gottp lists them in the order the values were written.
- **Tuples are lists.** gottp reads a `<vars>` tuple as a list, so a message that prints a tuple constraint (`must be of ('string', 'integer') type`) prints a list, and a tuple where Cerberus wants a hashable value (`'rename': ('a', 'b')`) fails the schema check.
- **Int keys.** Cerberus's errors for a list's items have int keys (`{'peers': [{1: [...]}]}`); in gottp's results they are strings (`"1"`), as in TTP's JSON. Likewise a `result=` or `errors=` name that isn't a string is the key `json.dumps` writes for it: `errors=True` adds `"true"`, `result=None` `"null"` (TTP's dict has the Python value True or None as the key).
- **Cerberus's schema cache.** Cerberus remembers the rules sets it has found valid for the rest of the process, which makes it accept a few rules sets in a context where it rejects them on a first check (a normalization rule such as `default` inside `anyof`). gottp checks each schema afresh.
- **Equal errors in a long list.** Cerberus sorts errors with a comparison that calls two equal error paths each less than the other, so the order of two errors with the same path (two missing `dependencies` of one field) depends on Python's sort. gottp sorts as CPython 3.12 does for up to 63 errors at one level, and stably beyond that.
- **Output `validate` leaves the results as they are.** TTP's `sformat` adds the formatted `info` to each validated dict as `inf`, which an output that returns its data (a `returner` without `self`) passes on; gottp adds nothing.
- **`log_errors=True`** (group `cerberus`) logs nothing in gottp. **Without Cerberus installed**, TTP's functions leave the records as they are; gottp always validates.
- **Test status:** `internal/cerberus` (`golden.json`, and the fuzz test when `GOTTP_PYTHON` has Cerberus), the `test_cerberus_validate_*` and `test_group_validate_function` cases in `test/ttpsuite`, the `issue259_group_validate_rule_order_*` and `*_nonstring_keys` repros, `TestRenameOrder` in `internal/cerberus`, `TestCerberusOrderSensitiveSchemas`, `TestCerberusRegexFailsTheCompile`, `TestCerberusRuleOrderSurvivesSaving`, `TestCerberusOldSaveFailsLoudly` and `TestCerberusKeepsOnlySchemaOrder`, and the `issue80_output_validate_*`, `issue114_*`, `issue195_*` and `issue259_*` repros.

## Inputs

### Files that `<input url>`, a group's `input=` and `AddTemplate` read
- **gottp:** reads the files as TTP's `load_files` finds them: an `<input>`'s `url` (an attribute, or a parameter in the tag's `load="python"`, `"yaml"` or `"json"` body, which may list several), a top-level group's `input=` that names no `<input>` tag, and a template given to `AddTemplate`, each a file or a directory of files, relative to the working directory, after the template's `base_path` (joined as text, as TTP joins it). A url directory's files are filtered by `extensions` and `filters`. `getfilename` gives a file's path. The differences:
  - A directory's files come in name order. TTP takes `os.listdir`'s order, which is the file system's, so with `results="per_input"` the results may come in another order.
  - A `url` that names no file or directory fails the parse. TTP parses the path itself as text data, which no template means. A group's `input=` that names nothing loads nothing, as in TTP (it names an input the caller passes data to); a glob names nothing in both.
  - `extensions="txt,log"` as an attribute is two extensions. TTP reads the string as one extension, `txt,log`, and loads no file. A list in the body (`extensions = ["txt", "log"]`) is the same in both. `filters` is one regex, as in TTP.
  - A `load="python"` body is read as `name = value` lines with Python literal values, as `<vars>` are; TTP runs it as Python code.
  - An `<input>` body (without `load="text"`) the loader can't read, or that loads as an empty value, is ignored, as in TTP, and `GetWarnings()` says so; one that loads as a value that isn't a dict (a YAML or JSON string, a list, a number) fails the compile, as TTP fails with an `AttributeError`.
  - `AddTemplate` with a directory found only inside `TTP_TEMPLATES_DIR` fails. TTP reads the path as template text.
  - Without a file system (`GOOS=js`, the browser editor), a `url` fails the parse, and a group's `input=` loads nothing.
  - TTP's `ttp(base_path=...)` argument and an `add_input` given a file or directory path have no counterpart: use the template's `base_path` attribute, and pass the files' text (#199, #311).
- **Python TTP 0.10.1:** as above, with the files of a directory in the file system's order.
- **Test status:** `test_inputs/test_group_inputs`, `test_inputs/test_inputs_url_filters_extensions` and `test_inputs/test_inputs_with_template_base_path` pass, and so do the `issue94_*`, `issue240_*`, `issue246_*` and `issue296_*` repros; `TestInputFilesLoad`, `TestInputURLMissing` and `TestAddTemplateDirectory` cover the differences.

### Inputs' groups: `Parse` data under an `<input>` tag's name, and `add_input(groups=...)` (#197)
- **gottp:** `CompiledTemplate.Parse` and `ParseStream` take a map of inputs; data under an `<input>` tag's name fills that tag's input: it replaces the tag's `load="text"` data, and the input keeps the tag's `groups=`. When several `<input>` tags share the name (in one `<template>` or in different child templates), the data fills every one of them, each in its own template, so it is parsed once by each template that has such a tag, with that template's tags' `groups=` (a template without such a tag parses it with `groups="all"`, as any other passed input). This follows where `AddInput` data goes (every child template, as TTP's `add_input(template_name="_all_")`), but replaces the tags' data rather than joining it. A tag whose name isn't passed keeps its own data, parsed by its own template only. `AddInput` (the Python-style API) has no `groups` argument: added data always has `groups=["all"]`, and it joins a tag's data and `groups=` as in TTP.
- **Python TTP 0.10.1:** has no map of inputs: `add_input` adds its data after the tags' and its `groups` (default `["all"]`) to the input's, so data added under a tag's name with the default `groups` makes that input's groups every group without `input=`, and the tag's data is still parsed. `add_input(groups=["a"])` picks group `a`.
- **Test status:** `gottp-repros/issue197_*` (through `AddInput`); `TestGroupInputRoutingMapAPI` (map API, child templates).

### Child templates: the root template's own groups, and grandchild templates (#197, #77)
- **gottp:** in a template with child `<template>` tags, each child is a template of its own with its own results, as in TTP (#77), and the children's results are TTP's, in TTP's positions. Where TTP drops records, gottp keeps them, after TTP's:
  - The root template's own groups are parsed as a template of their own, with the root's own `<input>`, `<vars>`, `<lookup>`, `<macro>` and `<output>` tags: the last item of the results, after every child's, named by the root's `name` (`_root_template_` without one). Under `Structure: "dictionary"` it never replaces a child's results of the same name. None of those tags reach the child templates (#281); the root's `<input>` data is parsed by the root's own groups only. A root without groups of its own has its `<input>`, `<vars>`, `<lookup>`, `<macro>` and `<output>` tags ignored, as in TTP. `GetWarnings()` says which applies.
  - A child template's own child `<template>`s have their groups and inputs hoisted into the child's: they parse, routed with the child's groups and inputs, and their records are part of the child's results.
  - Data passed to `Parse` or `AddInput` reaches every child template, as TTP's `add_input(template_name="_all_")` does. TTP's `add_input` default adds it to the root template only, which it drops.

  gottp keeps the root's and grandchildren's records: v0.1.14 parsed them, and dropping them would lose records silently. The root's own results come last so that code ported from TTP, which reads the children's results by position, gets the same items.
- **Python TTP 0.10.1:** with child templates, `add_template` uses only the child templates (`template_obj.templates`), so the root template's own groups and `<input>` tags give nothing, and a child's own child `<template>`s are dropped. For `<template><input name="r" load="text">i root</input><group name="rg">i {{ rg }}</group><template name="t1"><group name="c">i {{ c }}</group><template name="t1a"><group name="gc">i {{ gc }}</group></template></template></template>` with `add_input("i A", template_name="_all_")`, TTP gives only `c` (`[[{"c":{"c":"A"}}]]`); gottp gives `[[{"c":{"c":"A"},"gc":{"gc":"A"}}],[{"rg":{"rg":"root"}},{"rg":{"rg":"A"}}]]`.
- **Test status:** `gottp-repros/issue77_root_groups_alongside_children` (listed as `design:`), `gottp-repros/issue77_root_input_without_root_groups` (passes); `TestChildTemplatesRootGroups`, `TestChildTemplatesRootInputGoesToOwn`, `TestChildTemplatesRootOwnNameClash`, `TestGroupInputRoutingMapAPI` (`root_input_ignored_by_child_templates`).

## Features Requiring External Dependencies

### GeoIP Lookup
- **gottp:** `geoip_lookup` is a placeholder. It returns empty fields for every IP, with or without a database (the `database=` argument is ignored), and changes the value's shape: `ip {{ ip | geoip_lookup("country") }}` on `ip 8.8.8.8` gives `{"ip": {"country_code": "", "country_name": "", "ip": "8.8.8.8"}}`.
- **Python TTP 0.10.1:** leaves the value unchanged without a database: `{"ip": "8.8.8.8"}`.
- **Test Status**: Skipped in comparison tests

### Database and URL loaders
- **gottp:** not available: no template attribute loads data from a database or an HTTP URL. An `<input>`'s `url` names files, as in TTP. Pass other data to `Parse` instead.

## Output Format Differences

### File and syslog returners and the excel formatter (#254)
- **gottp:** `returner="file"`, `returner="syslog"` and `format="excel"` (saved by `returner="file"`; opt-in with `import _ "github.com/roc-ops/gottp/excel"`, as TTP's needs openpyxl) write and send what Python TTP 0.10.1 does: the same files, byte for byte for every formatter whose text matches TTP's, the same syslog messages, and workbooks with the same sheets and cells as openpyxl reads them. The differences:
  - **Time:** a filename's `strftime` directives, and the time in the default `<name>_output_<time>.txt`, are taken when the output runs. TTP applies the directives when the template loads and takes the default's time once, when `ttp` is imported, so in one process every parse writes the same default file. gottp caches compiled templates, so it takes the time each run and writes a new file.
  - **strftime platform:** Python's `time.strftime` calls the platform's `strftime`, and gottp writes what macOS writes on every platform. On Linux, TTP (glibc) differs for unknown directives (`%Q` stays `%Q`; gottp writes `Q`), `%+`, `%v`, field widths such as `%10d`, and the `^` and `#` flags.
  - **Key order:** the text written for `format="raw"` (Python's `str()`) and the JSON each syslog message holds sort dict keys; Python keeps insertion order. gottp's `str()` here quotes strings as Python's `repr` does.
  - **Browser:** in the js/wasm build (the editor), which has no filesystem or network, `file` and `syslog` do nothing, and the compiler warns.
  - **Encoding:** text is written as UTF-8 on every platform; Python uses the locale's encoding (UTF-8 on Linux and macOS). As in Python's text mode, `\n` is written as `\r\n` on Windows.
  - **Excel:** a `tab_name` longer than 31 characters, or starting or ending with an apostrophe, fails the parse (excelize rejects it); openpyxl warns and writes a sheet Excel may refuse. A string that is an Excel error code (`#N/A`) is written as text; openpyxl writes an error cell, with the same value. openpyxl, saving a workbook it loaded for `update`, drops the empty cells it read, so a loaded sheet whose last rows have only empty cells, and that the output adds no rows to, counts fewer rows the next time; gottp keeps those cells. TTP's formatter removes `tab_name` from its settings as it runs, so a second parse with the same `ttp` object names the sheets `Sheet<index>`; gottp keeps the names. With `returner="self"` gottp's result is a workbook whose JSON form is `{"sheets": [{"name": ..., "rows": [...]}]}`; TTP's is an openpyxl `Workbook`, which `json.dumps` can't write.
- **Python TTP 0.10.1:** as above. A setting TTP raises on fails gottp's parse with an error too: an output without `name` or `filename` (`TypeError`), a `url` whose parent doesn't exist, a syslog server that doesn't resolve (`servers="a,b"` is one name), `port="abc"`, `interval="5"` as an attribute, and an excel output without `table` (TTP exits) or `filename`, or with a sheet without `path`.
- **Test Status**: `test/returners_ttp_test.go` runs each case through gottp and TTP (`GOTTP_PYTHON`) in temporary folders and compares the files, the messages sent to a local UDP listener, and the workbooks as openpyxl reads them (skipped without openpyxl).

### YAML and pprint Formatters (#263, #279)
- **Status**: Implemented as Go ports (`internal/pyfmt`) of what TTP's formatters call: PyYAML 6.0's `yaml.dump(data, default_flow_style=False)` (its Representer, Resolver and Emitter, with `sort_keys`, `allow_unicode=False`, width 80) and Python 3.12's `pprint.pformat(data, indent=4)` (width 80, `sort_dicts`). Both sort dict keys, so the text is TTP's byte for byte for results with string keys, which is what TTP's groups produce, whatever order the keys were added in.
- **Anchors**: PyYAML writes a dict or list it meets twice (by Python object identity) with an anchor and aliases (`&id001`, `*id001`). gottp does the same for a Go map it meets twice, or a slice whose array and length it met before (#293). gottp's results share a dict where TTP's do: the records of one parse that look up one lookup entry (match or group `lookup`, `rlookup`, `gpvlookup`), or that hold one template variable's dict or list (`set`, a group default, `<vars name>`) or one list or dict literal (`let`, `set`), hold one copy of it (a group's `default=` dict or list: one copy for each group and input, as TTP copies a group's defaults for each input), and a `deepdiff` report holds the results' own dicts. Run over every TTP-suite case and repro, gottp's results never share a dict that TTP's don't. They share less in these cases: a shared empty list (gottp's empty slices have no identity), a recorded variable's list or dict that `set` puts in several records (a value made during the parse is copied for each record: it can change in place between them, so gottp can't key a shared copy on it), a Starlark macro's edit of a shared dict, which reaches only that record (#383), and the features that aren't ported (`lookup(template=...)`/`lookup(group=...)`, #306; `validate_yangson`, #276).
- **Differences**: a macro's dict with int, float, bool or None keys has them as strings in Go, so they are quoted (`'1': x`) and sorted as strings, where Python writes `1: x` and sorts them by value. A whole float64 from a Go caller is written `5.0`, as with the json formatter ([Numeric Types](#numeric-types)). An address from `to_ip` or `to_net` is a string in gottp, so it is written `ip: 10.0.0.1/24` (pprint `'10.0.0.1/24'`), where TTP's is a Python `ipaddress` object: `ip: !!python/object/apply:ipaddress.IPv4Interface` with the address on the next line (pprint `IPv4Interface('10.0.0.1/24')`).
- **Test Status**: `internal/pyfmt` compares 1915 values (every YAML 1.1 special string, indicators, quotes, escapes, line breaks, non-ASCII and control characters, long strings and keys, ints, floats, nesting deep enough to run out of width, random nested values, and values that hold a dict or list more than once) with PyYAML's and pprint's text byte for byte (`testdata/gen_golden.py` writes them from TTP's formatter functions). `test/ttpsuite` runs the `issue98_*`, `issue110_*`, `issue263_*`, `issue279_*` and `issue293_*` repros, `test/returners_ttp_test.go` compares the files `returner="file"` writes, and `TestOutputFormatterYAML` and `TestOutputFormatterPPrint` in `test/comparison` run against TTP.

### Table Formatter
- **Status**: Implemented. The table is the template's result, as in TTP (`[[headers, row, ...]]` for one template).
- **Test Status**: compared strictly in `test/comparison` and `test/ttpsuite`.

### Group-specific outputs with `results="per_template"`
- **gottp:** with several inputs, every input's results from the groups without `output=` are in the first item of the result, and each group-specific output's result is added after it, input by input.
- **Python TTP 0.10.1:** after the first input that a group with `output=` matched, the result is a list, and the next input's records are added to its last item, the previous group-specific output's result (`[{"b": {"m": "2"}}, {"a": {"n": "1"}, "b": {"m": "4"}}, {"a": {"n": "3"}}]`). That mixes records into another output's result, so gottp keeps them apart. When that output has a formatter, its result is text, and TTP drops the later inputs' records instead: with `<output name="o" format="json"/>` and inputs `i 1`/`j 2` and `i 3`/`j 4`, TTP gives `[{"b": {"m": "2"}}, "<a 1 json>", "<a 3 json>"]` and `b: 4` is lost; gottp gives `[{"b": [{"m": "2"}, {"m": "4"}]}, "<a 1 json>", "<a 3 json>"]`.
- **Test Status**: `TestOutputResultShape/group_output_per_template_two_inputs` in `test/ttpsuite`.

### Tabulate Formatter
- **Status**: Implemented as a Go port of python-tabulate 0.9.0, the version the suite records against, with `format_attributes` passed as tabulate's arguments, as in TTP (#102, #255). Widths count code points, as tabulate does without the optional `wcwidth` module; with `wcwidth` installed, Python's tabulate counts a wide East Asian character as two columns and gottp's text differs for such cells. A dict or list cell prints in gottp's Python `str()` form, whose quoting and key order are tracked in #265.
- `maxcolwidths` and `maxheadercolwidths` wrap the cells and headers with tabulate's `_CustomTextWrap`, a port of CPython 3.12's `textwrap` (#270). A tuple value (`maxcolwidths=(5, 6)`) works as a list, where tabulate raises `TypeError` adding a list to it.
- **Extension**: tabulate draws a row whose first or second cell is exactly `"\x01"` (its `SEPARATING_LINE`) as a rule and drops the row's other cells; gottp prints the row as data, so no values are lost.
- **Test Status**: `internal/tabulate` compares 1633 tables (every table format, the keyword arguments TTP users pass, numbers as strings, empty and missing cells, ANSI colors, line breaks, wide characters, and text wrapped with `maxcolwidths` and `maxheadercolwidths`) with python-tabulate's text byte for byte (`testdata/gen_golden.py` writes them); `test/ttpsuite` runs TTP's `test_tabulate_formatter` and the `issue102_tabulate_*`, `issue255_tabulate_*` and `issue270_tabulate_*` repros. `test/comparison` skips it, because its Python environment has no `tabulate`.

### Excel Formatter
- **Status**: Implemented with excelize (#254); see [File and syslog returners and the excel formatter](#file-and-syslog-returners-and-the-excel-formatter-254).
- **Test Status**: `test/returners_ttp_test.go` compares workbooks with TTP's when openpyxl is installed. `TestOutputFormatterExcel` in `test/comparison` stays skipped: its template has no `table`, so TTP exits.

### Jinja2 Formatter
- **Status**: Implemented for a subset of Jinja2 3.1 (`internal/jinja2`), with TTP's environment (`trim_blocks`, `lstrip_blocks`) and the results as `_data_`. Everything outside the subset (macros, includes, `with`, the `escape`/`safe`/`groupby`/`batch`/... filters, methods that change a value in place, printing a Python object such as a generator) fails, at compile time when it can be found then. The list is in `docs/source/Outputs/Formatters.rst`.
- **Difference**: a dict of the results walks its keys in sorted order wherever the template walks it: printing it (`{{ _data_ }}` lists each record's fields alphabetically), `.items()`, `.keys()` and `.values()`, `{% for k in d %}`, and `|join`, `|list`, `|first` and the other filters that iterate one. TTP gives the order its results added the keys (#265). A dict the template builds (a literal, `dict()`) keeps the template's order, as in Jinja2. Where Jinja2 renders, gottp also fails on: printing a generator or a dict view; a set operation on a dict view; reading a generator inside a `{% for %}` loop over it; a string or list over 2**26 items (MemoryError, `'x' * 10**12`); a range past 2**60; a dict key that isn't a string (`{{ {(1)[1:]: 1} }}`, `{Undefined: 1}` in Jinja2); a Python attribute starting with `__`; `sameas` with a value other than `none`, `true` or `false`; `str.format` with an int of more than 4300 digits; a constant expression Jinja2 computes when it compiles that gottp can't; the global `self`; assigning a variable the template is rendered with (`{% set _data_ = ... %}`); a lone surrogate escape (`"\ud83d"`); and any use of `tojson`'s result (a Markup string, whose operators and methods escape the other operand) other than printing it (alone or inside a list, dict or tuple, as `Markup('1')`), assigning it, `~`, `if`, the tests `defined`/`undefined`/`none` and the `default` filter.
- **Test Status**: `internal/jinja2` compares 817 templates with Jinja2 3.1.6 byte for byte, or the error it raises (`testdata/cases.json`). It also runs a matrix of 29,525 cases (`testdata/matrix.json`): every filter of the subset with a few argument sets, and every test, on 51 values; 15 operators on 21×21 operands (but `**` to a large power); 10 slices of each value in `{{ }}`, a `set`, a test and a loop; `tojson` results with every operator and operand, `str` method, filter and test; `{% filter %}` and block `set` with every filter; assignments to `loop`, `self`, the constants and the globals; and constant folding, slice steps, range slices, generators and ints past 4300 digits. In each, gottp gives Jinja2's text, fails where Jinja2 raises, or fails as unsupported (both from `testdata/gen_cases.py`). `testdata/fuzz.json` (`gen_fuzz.py`, fixed seed) adds 7,000 random templates (expressions, tags, filters, tests, slices, literals, dict building, `tojson`, number literals, folded constants) with the same check; with `GOTTP_PYTHON` pointing at a Python with Jinja2 3.1.6, the test also renders a fresh set with it (`GOTTP_JINJA2_FUZZ_SEED`). Their dicts have sorted keys, so they don't exercise the results' key order. `test/ttpsuite` runs `test_jinja2_formatter` (key order, #265) and the `issue80_jinja2_*` repros.

### N2G Formatter
- **Status**: Not ported: `format="n2g"` compiles with a warning and fails the parse with `output format n2g is not supported by gottp` (#277)
- **Reason**: Requires the `N2G` library in Python TTP

## Type Conversion Differences

### Float Precision
- **Status**: Handled in normalization
- **Reason**: Python and Go may handle float precision differently
- **Solution**: Results are normalized to 6 decimal places before comparison

### Numeric Types
- **Status**: Handled in normalization
- **Reason**: Python may use different numeric types (int vs int64)
- **Solution**: Types are normalized during JSON comparison
- **`<output format="json"/>` text (#200, #208)**: written as TTP's `json.dumps(..., sort_keys=True, indent=4, separators=(",", ": "))`, so a float keeps its decimal point (`3.0`) and non-ASCII is `\uXXXX`. A whole number gottp holds as a float64 where TTP holds an int is written `5.0` where TTP writes `5`. JSON-loaded lookups, `<vars>` and inputs, `LoadLookupFromJSON`, the editor's lookups and vars panes, and a compiled template saved and loaded as JSON or YAML keep ints as ints, so this needs a float64 from elsewhere: a Go caller that fills `ParseOptions.Lookups` or the vars from `json.Unmarshal` (float64 values; TTP has no such input). gottp keeps a float64 a float, since a real `5.0` must be written `5.0`; decode with `UseNumber` or use `LoadLookupFromJSON` to keep ints. A macro's dict with int keys has them sorted as strings (`"10"` before `"9"`), where Python sorts them as numbers. Float keys sort as strings too: `{1.5: ..., 2.0: ..., 1e16: ..., 1e20: ...}` is written in the order `"1.5"`, `"1e+16"`, `"1e+20"`, `"2.0"`, where TTP writes `"1.5"`, `"2.0"`, `"1e+16"`, `"1e+20"`. A Go map key is a string, so the number is gone by the time the keys are sorted. `Parse` results marshalled with Go's `encoding/json` (the Go API, the editor's JSON view) still write `3` and are not TTP's text.

### A compiled template saved as YAML loses integers beyond 64 bits
- **gottp:** `SaveCompiledTemplate(ct, "yaml")` then `LoadCompiledTemplate` gives back an integer above 18446744073709551615 (2\*\*64-1) or below -9223372036854775808 (`-9223372036854775809` and lower), from a JSON `<lookup>` or `<vars>` or a template literal, as a float64: `18446744073709551616` becomes `1.8446744073709552e+19`. One from 2\*\*63 to 2\*\*64-1 comes back whole. The YAML decoder reads such a scalar as a float before gottp sees it.
- **JSON and gob** keep every digit. Python TTP has no compiled-template format.
- **Test status:** `TestSaveLoadWideIntegers` (`serialize_numbers_test.go`).

### Group `to_int` with nan and inf (deliberate, #72)
- **gottp:** group `to_int` tries Python's `int()`, then `float()`, as TTP does, but keeps `"nan"`, `"inf"`, `"-Infinity"` and `"1e999"` (which overflows to inf) as strings. An integer of any size converts, as in TTP (#278).
- **Python TTP 0.10.1:** turns them into float nan and inf, which `json.dumps` writes as `NaN` and `Infinity` (not JSON).
- **Why:** JSON has no nan or inf, and gottp's results are JSON values. Agreed in the baseline (#60).
- **Test status:** `TestPyIntOrFloat` in `internal/functions/group`; the other values are in `gottp-repros/issue72_group_to_int_float_fallback` and `issue72_group_to_int_unicode_digits`.

## String Handling

### Unicode
- **Status**: No-op in Go
- **Reason**: Go strings are UTF-8 by default, Python 2 had unicode handling
- **Test Status**: Should pass (no-op returns original value)

### Carriage returns in CRLF input (deliberate)
- **Python TTP**: keeps the `\r` of a CRLF line in the text it matches, so a capture at the end of a line whose pattern can match `\r` includes it: `{{ x | re(".*") }}` gives `"a  \r"` and `{{ x | _line_ }}` gives `"v c \r"`. `PHRASE`/`ORPHRASE`/`WORD` captures don't include it in either engine, and neither does the last line of input when it has no newline.
- **GoTTP**: trims `\r` from each data line before matching (trailing spaces and tabs are kept, as in TTP, since #33), so the same capture has no `\r`.
- **Reason**: a stray `\r` in values is never wanted, and the result doesn't depend on the input's line endings.

## Ordering Differences

### Dictionary/Map Key Ordering
- **Status**: Handled in normalization
- **Reason**: Go maps have random iteration order, Python dicts maintain insertion order (3.7+)
- **Solution**: Keys are sorted alphabetically before comparison

### Output `dict_to_list` (#275)
- **gottp:** `dict_to_list` lists a dict's values in the sorted order of its keys, since gottp's dicts keep no insertion order. A dict with a value that isn't a dict is returned unchanged.
- **Python TTP 0.10.1:** lists them in the dict's insertion order. For a dict with a value that isn't a dict, it returns the dict, but adds `key_name` in place to the values that came before that value.

### Custom output functions named `format` or `load` (#266)
- **gottp:** a custom output function runs when an `<output>` setting names it, except one named `format` or `load` (and the settings TTP reads itself, such as `name` and `path`).
- **Python TTP 0.10.1:** gives every output `format="raw"` and `load="python"`, so a custom output function named `format` or `load` runs on every output of every template, with `raw` or `python` as its argument.
- **Reason:** kept deliberately: a function of either name would otherwise change the results of every output, including ones that never mention it. Name the function something else to run it as a setting.
- **Test status:** `TestCustomOutputSetting` in `internal/compiler`.

### A group option written twice in different case
- **gottp:** `<group Name="x" name="y">`, or `functions=`/`chain=` written twice in different case, fails to compile, saying to write the option once.
- **Python TTP 0.10.1:** adds them up: the path is `x.y`, and both function lists run.
- **Reason:** gottp reads one value per option, so it fails rather than silently dropping one.
- **Test status:** `TestGroupOptionTwiceInDifferentCase` in `internal/parser`.

### List Ordering
- **Status**: Preserved
- **Reason**: Order matters for lists in both implementations
- **Test Status**: Should match exactly

## Error Handling

### Error Messages
- **Status**: May differ
- **Reason**: Different error message formats between Python and Go
- **Test Status**: Error presence is checked, exact message may differ

## Macro Execution

### Starlark
- A `<macro>` without a `language` attribute is Starlark. gottp adds Python built-ins Starlark lacks (#203) and rewrites some Python-only syntax (#212), so most TTP macros run unchanged. The entries below list what still differs.
- **Functions called from a block's top-level code**: Python TTP runs a `<macro>` block with `exec(source, globals, locals)` (`load_python_exec`), so while the block runs, a function it defines can't see the block's other functions. A block whose top-level code calls `b()`, where `b` calls `a()`, fails TTP's template load with `NameError: name 'a' is not defined`. gottp loads it and `b` finds `a`. Once the block has loaded, macros see each other in both.
- **Python-only syntax (#212, #228, #364)**: gottp rewrites a generator expression that is a call's argument into a list comprehension, joins adjacent string literals, reads `\N{name}` escapes, keeps the backslash of an escape Python doesn't know, reads `is`, `is not`, `**`, `**=`, set displays and set comprehensions, and iterates strings by character in `for` loops, comprehensions, `sep.join(s)` and `list`/`tuple`/`set`/`sorted`/`reversed`/`enumerate`/`zip`/`any`/`all`/`min`/`max`, as Python does. What is left:
  - The items of a rewritten generator expression are all computed at once, so `any(f(x) for x in y)` calls `f` on every item where Python stops at the first true one. Only a side effect or an exception in `f` shows it.
  - A generator expression that isn't a call's argument (`g = (x for x in y)`, `return (x for x in y)`) fails the compile with an error naming it, where TTP runs it: as a list it could be iterated again, so `list(g)` twice or `zip(g, g)` would give a different result. Write a list comprehension. `gottp-repros/issue228_generator_reused` is a known failure for this.
  - `\N{name}` knows Unicode's character names, not its name aliases or Hangul syllable names; a block that uses one is skipped with a compile warning, where TTP runs it.
  - f-strings, `import`, `class`, `try`, `with`, `global` and `nonlocal` still fail to compile, so the block is skipped with a compile warning, where TTP runs it.
  - Chained comparisons (`0 < x < 10`), chained assignment (`a = b = 0`), unpacking in displays and targets (`{**d}`, `[*a]`, `a, *b = x`), `for ... else`, `del`, `assert` and `:=` fail to compile too (#377).
  - `x is y` is identity for lists, dicts, sets, functions and other mutable values, as in Python (`[1] is [1]` is `False`). Starlark's strings, numbers, bytes and tuples have no identity, so for them `is` means the same type and `==`: `s is t` is `True` whenever `s == t` for two strings, where CPython's answer depends on interning and its small-int cache. `None`, `True` and `False` are exact. `is` or `is not` with a str, bytes or number literal (`s is "Gi1/0"`, `int(v) is 1001`) fails the compile with an error saying to use `==`: CPython warns there, and its answer (usually `False`) is the interpreter's. TTP runs the block.
  - A set's items, from `{a, b}` or `set(...)`, iterate in the order they were added; Python's order follows the items' hashes (`{3, 1}` is `{1, 3}` there, and strings' order changes per process). Sort a set before you build a list or text from it.
  - An augmented `%=` or `**=` whose target has a call in it (`d[f()] %= 1`) fails the compile with an error naming it: gottp evaluates the target twice.
  - Unpacking a string (`a, b = "ab"`, `f(*s)`) raises in gottp.
  - A compile error's column can be off by the characters the rewrite inserted earlier on its line; line numbers are exact.
  - **Test status:** `gottp-repros/issue212_*`, `gottp-repros/issue228_*` and `gottp-repros/issue364_*`; `TestPythonSource`, `TestPythonOperators`, `TestIsLiteralRefused` and `TestPythonSourceDifferential` (Python 3.12, with `GOTTP_PYTHON`) in `internal/macro`.
- **Starlark's dialect (#205)**: a block runs with top-level `if`/`for`/`while`, reassigned globals, `while` loops and recursion allowed, as in Python. Recursion fails with `RecursionError` beyond about 1,000 nested calls, as Python's does (see [Macro limits](#macro-limits-330)); a macro can't catch it (Starlark has no `try`). `load()` is not allowed. A block's top-level code that runs 200,000,000 Starlark steps without finishing fails the compile, where TTP hangs loading the template.
- **Globals last for one parse (#190)**: a macro can change its block's module-level dicts, lists and sets, as in Python, and the changes last for the rest of the parse. Python TTP runs a block once per template, so its changes also carry over to the next `parse()` of the same `ttp` object; gottp runs a block whose globals can change again for each parse, so every `Parse`, concurrent ones on one compiled template included, starts from the block's own values.
- **How often a block's top-level code runs**: gottp runs it once at the compile. A block of functions and constants doesn't run again; one with a dict, list or set among its globals, or that reads `_ttp_`, runs again for each parse that uses a Starlark macro, so a top-level side effect (`print`) happens once more per such parse. A template loaded from its serialized form (`LoadCompiledTemplate`) runs every block again for each `Parse`. TTP runs it when it loads the template.
- **Python's text, string length and type checks (#233, #332, #341)**: `str()`, `repr()`, `%` and `str.format` give Python's text of strings, lists, tuples, dicts, sets, bytes and floats (`['a', 1]`, `{'k': 'v'}`, `set()`, `b'x'`, `1000000.0`), with Python's `%` flags and widths and format specs; `len()`, indexing, slicing and the offsets of `find`/`rfind`/`index`/`rindex`/`count`/`startswith`/`endswith` count a string's characters, not its UTF-8 bytes; and `type(x) == str` (and the other built-in types, `!=`, `in`, `not in`) is `True` for a string. What is left:
  - `type(x)` returns a type object (#367): `str(type(x))` is `<class 'str'>`, `type(x).__name__` is `'str'`, calling it makes a value and `isinstance(x, type(y))` works. A comparison written with `type(...)` and a type name string, `type(x) == "dict"` or `type(x) in ("int", "float")`, is `True` as it was in gottp, where Python gives `False`, so a macro written for gottp keeps working; a type object held in a variable and then compared with a string is `False`, as in Python. The type built-ins `str`, `int`, `float`, `bool`, `list`, `tuple`, `dict`, `set` and `bytes` are these type objects, so `[type(x) for x in v] == [int, str]`, `str in [type(1), type("a")]`, `{type(1), int}` and `{int: "i"}[type(1)]` work as in Python, and `str(int)` is `<class 'int'>`. `type` itself is still a function, so `type(type(x)) == type` is `False`. `hash()` is Starlark's, which takes only strings and bytes, so `hash(type(x))` fails, as `hash(1)` does; Python's hash of a type is arbitrary anyway.
  - `print(x)` writes Python's text (#367). Starlark's print writes a line per call, so `end=""` still ends the line, and `file=` other than `None` raises `TypeError`.
  - Starlark has no `str.ljust`, `rjust`, `center` or `zfill`, so a macro that calls one fails; use `"%-10s" % s` or `"{:>10}".format(s)`.
  - A dict's text is in its insertion order, as in Python. A record from the parse (the macro's `data`) has its keys sorted (#365), the same on every parse, where TTP's are in the order the values were added (#376), so `data.keys()`, `for k in data` and `str(data)` list them in another order than TTP's. JavaScript macros' `Object.keys(data)` is sorted too. `gottp-repros/issue365_macro_data_key_order` is a known failure for this.
  - **Test status:** `gottp-repros/issue190_*`, `issue205_*`, `issue233_*`, `issue332_*`, `issue341_*`, `issue365_*`, `issue367_*`; `TestPythonSemantics`, `TestPythonPrint`, `TestTypeBuiltinsAreTypeObjects` and `TestPythonSemanticsDifferential` (with `GOTTP_PYTHON`), `TestStarlarkModuleGlobals`, `TestStarlarkRecursionLimit` in `internal/macro`; `TestStarlarkGlobalsPerParse` in `internal/compiled`.

### Macro limits (#330)
- **gottp:** every Starlark and JavaScript macro call in a parse runs with `MacroLimits` (`CompileOptions.MacroLimits`, `ParseOptions.MacroLimits`): `MaxDepth` (default 1,000, Python's recursion limit), and `MaxSteps` and `Timeout` (none by default; 100,000,000 Starlark steps and 2 s with `Sandbox`). A call past `MaxSteps` or `Timeout` fails the parse with an error matching `ErrMacroLimit`; one past `MaxDepth` with `RecursionError`. Starlark checks the depth every few hundred steps, so a recursion can go somewhat deeper than `MaxDepth` before it fails; Python TTP fails a little earlier, at about 985, as TTP's own frames count. No limit bounds a call's memory.
- **Python TTP 0.10.1:** no limits but Python's recursion limit: a macro that never finishes hangs the parse.
- **Test status:** `TestMacroLimits*` in the root package (`go test -race` included).

### `_ttp_` in macros (#206)
- **gottp:** a Starlark or JavaScript macro's `_ttp_` holds `vars` (the template's `<vars>`, the parse's vars and the input's variables), `global_vars` (what `record()` and `count(globvar=)` saved, shared by a template's child templates, #339), `macro` (the template's macro functions) and `python_major_version` (3). They are read-only: setting a key, or changing a value read from them, fails the parse (fails the compile, in a block's top-level code) with an error that says it is gottp's limit. Reading `_ttp_["match"]`, `_ttp_["parser_object"]` or another of TTP's function tables or Python objects fails the parse with an error naming the key, also in a match variable macro; `"match" in _ttp_` is `True`, as in TTP, but those keys aren't in `_ttp_.keys()`. A block's top-level code sees TTP's load-time `_ttp_`: `python_major_version` 3 and empty `vars`, `global_vars` and `macro`. In a JavaScript macro (#331) a change to `_ttp_`, its `vars` or `global_vars` throws a `TypeError`. `global_vars` start empty for each `Parse`.
- **Python TTP 0.10.1:** `_ttp_` holds the same dicts, writable, plus TTP's functions (`_ttp_["match"]["to_ip"]`) and its parser, results and template objects. Its `global_vars` is one dict for the whole process, so it also carries over from one `parse()` to the next.
- **Workaround:** set a variable with `record()` rather than through `_ttp_`; do in a Go macro or custom function what needs TTP's objects.
- **Test status:** `gottp-repros/issue206_*`, `issue339_*`; `TestTTPDictInMacros`, `TestTTPLimitErrors`, `TestTTPAtBlockTopLevel`, `TestTTPInJavaScriptMacros` and `TestTTPInJavaScriptBlockTopLevel` in `internal/compiled`.

### JavaScript (`language="js"`, gottp extension)
- **gottp:** runs the macro with goja. Integers beyond 2\*\*53 reach JavaScript as float64. A group or output macro's in-place changes to `data` are kept when it returns `undefined`, `null`, `true` or `1`, as a Starlark macro's are (#188). The block runs again for each call, so a JavaScript macro can't keep state between calls. With several JavaScript blocks, every block runs in the call's VM, in order, so every block's functions exist and a later block's function replaces an earlier one's of the same name (#366); a block whose top-level `let` or `const` repeats an earlier block's fails to load and is skipped. `data`'s keys are in sorted order (#365).
- **Python TTP 0.10.1:** has no JavaScript macros. It reads the block as Python, which fails, so the macro is not defined.

## Matching and regexes

### `default()` without a regex (gottp extension, #64)
- **gottp:** a match variable with `default()` and no regex of its own uses `.*?`, so it matches any text, also an empty or missing last column and text with spaces. `{{ port }} {{ state }} {{ descr | default("") }}` matches `Gi2 down` (`descr` is `""`) and `Gi3 up core link` (`descr` is `"core link"`). The whitespace between the text and the variable is not captured, unless the template puts the text right against the variable (`ip foo{{ x | default("a") }}` on `ip foo bar` gives `" bar"`). A line made only of such variables doesn't match blank lines, as in TTP. When two or more such variables end the line, separated only by spaces or tabs, their columns split as TTP's `WORD`s do when all are there, and when fewer values are there the values fill the last columns (#166): `{{ a | default("x") }} {{ b | default("y") }}` splits `foo bar` as TTP does (`a` is `"foo"`, `b` is `"bar"`), and also matches `foo` (`a` is `"x"`, `b` is `"foo"`) and an empty line's text. So `{{ rate }} {{ scn | default("") }} {{ asfid | default("") }}` on `0     <blank column>     0` gives `scn: "", asfid: "0"`, as before #166. After a variable that can match spaces (`PHRASE`, `ORPHRASE`, a `re()` with a space or `.`), such a run tries TTP's regex first, where each variable is a `WORD` that needs its column, and the right-aligned regex only for a line TTP's doesn't match (#351): `D {{ desc | ORPHRASE }} {{ a | default("") }} {{ b | default("") }}` on `D foo bar 1 2` gives `desc: "foo bar", a: "1", b: "2"`, as TTP does, and on `D foo` gives `desc: "foo", a: "", b: ""`, where TTP drops the line. A single such variable next to a variable that can match spaces (`PHRASE`, `ORPHRASE`, `ROW`, `_line_`, a `re()` with a space or `.`) makes its line try TTP's regex first, where the variable is a `WORD` that needs its column, and gottp's `.*?` regex only for a line TTP's doesn't match (#218). So a line TTP matches gets TTP's split, before or after the variable (` {{ a | default("x") }} {{ b | PHRASE }}` gives `a: "p", b: "q r"` for ` p q r`; ` desc {{ b | ORPHRASE }} {{ a | default("x") }}` gives `b: "p q", a: "r"` for ` desc p q r`), and a line TTP drops still matches as before (` {{ a | default("x") }} {{ b | re("\\d+ \\d+") }}` gives `a: "w1 w2", b: "1 2"` for ` w1 w2 1 2`; ` desc p q   r s` gives `b: "p", a: "q   r s"`). A run whose first variable is glued to text (`ID{{ a | default("A") }} {{ b | default("B") }}`) needs the first value right after the text: `ID1 2` matches, `ID 1 2` doesn't, as in TTP. Elsewhere on a line, only the last such variable gets `.*?` and the others `\S*`, so one followed by literal text matches one word: ` description {{ d | default("") }} vlan {{ v | default("") }}` doesn't match ` description my desc vlan 5`, as in TTP (gottp gave `d: "my desc"` before #166). Only the empty capture of this `.*?` or `\S*` takes the default; a value a template regex matched, empty or blank, is kept (#165). The default is then the value as written, as for a record without the line: the functions after `default()` don't run on it (`{{ d | default("abc") | upper }}` gives `"abc"` for a missing column, #219).
- **Python TTP 0.10.1:** gives such a variable the `WORD` regex (`\S+`), so it drops both lines. The default value is used only when no line matches.
- **Why:** DH360 templates use a trailing `{{ col | default("") }}` to make the last column optional, and TTP's behaviour would drop those rows. Add a regex (`{{ col | WORD | default("") }}`) to get TTP's behaviour.
- **Side effect:** the text before the variable doesn't need a space after it, so `ip address {{ ip | default("none") }}` also matches `ip addressX` (`ip` is `"X"`), where TTP needs `ip address X`.
- **Test status:** `gottp-repros/issue64_default_last_column_empty`, `issue64_default_matches_text_with_spaces` and `issue166_two_defaults_missing_columns` (listed as `design:` in `test/ttpsuite/known_failures.json`); `issue166_trailing_defaults_fill_from_right`, `issue218_default_before_fixed_re` and `issue219_fallback_default_skips_chain` (also `design:`); `issue218_default_before_phrase`, `issue218_orphrase_before_default` and `issue351_trailing_defaults_after_phrase` pass; `TestDefaultExtension_ParseAndStream` in `test/streaming`; `TestDefaultFallbackColumns` in `internal/pattern`.

### `set()` on a line with text (gottp extension, #154)
- **gottp:** `{{ var | set("value") }}` on a template line with other text, after a capturing variable or `{{ ignore }}`, sets `var` whenever the line matches. The compiler warns ("not portable to Python TTP") for such a line. On a line whose only variables are `set()` variables (a `chain()` that brings in `set()` counts) and indicators (`{{ _start_ }}`, `{{ _end_ }}`, `{{ _exact_ }}`), with no text after the first `set()` variable, the variable is set, and the line matches, only when the data line is the line's text, as in TTP (#291): ` mtu 9000 {{ j | set(True) }}` doesn't match ` mtu 1500`, and ` shutdown {{ d | set(True) }}` doesn't match ` shutdown now`. Trailing whitespace is ignored, as in TTP, and so are differences in the runs of spaces and tabs inside the line: ` mtu  9000` matches ` mtu 9000 {{ j | set(True) }}`.
  A `set()` call TTP's binding would reject (`set(bogus=1)`, `set(1, 2)`) after a capturing variable is skipped, with a compile warning, since TTP never makes the call there (#352); the line's other values are kept, as in TTP.
- **Python TTP 0.10.1:** cuts the line's regex at the `set()` variable and sets it only when the matched text is exactly the line's text without variables (`set_func`'s `data.rstrip() == match_line`), and otherwise drops the line. A capturing variable before it makes the text differ, so `interface upstream {{ cn }} {{ lc | set("_physical_") }}` never sets `lc`. TTP compares the spaces as written, so ` mtu  9000` doesn't set `j`.
- **Why:** the casa `show_interface_upstream` template relies on the `set()` after `{{ cn }}`. Device output can space a line differently from the template, and TTP's regex matches any run of spaces there, so the exact-spacing check would drop lines gottp matched.
- **Test status:** `gottp-repros/issue154_conditional_set_after_variable` and `issue291_set_line_spacing` (listed as `design:` in `test/ttpsuite/known_failures.json`); `issue154_set_line_without_extra_text`, `issue291_set_line_with_word_after`, `issue291_set_lines_cisco_interfaces`, `issue291_set_lines_junos`, `issue291_set_line_start_indicator`, `issue291_set_line_chain` and `test_misc/test_hierarch_template` pass; `TestConditionalSetWarning` in `internal/compiler`; `TestSetMatchLine` in `internal/pattern`.

### Text and variables after a `set()` on a line with text (gottp extension, #213, #338)
- **gottp:** the whole template line must match, including the text and variables after a `set()` variable, and those variables capture. ` spanning-tree portfast {{ pf | set(True) }} edge` sets `pf` on ` spanning-tree portfast edge`; ` state {{ s | set("on") }} {{ rest }}` captures `rest` (and sets `s`) on ` state up`; `{{ id }}  UP {{ dir | set("UP") }} {{ row | ROW }}` captures `id` and `row`. ` state {{ s | set("on") }} {{ ignore }}` sets `s`. The compiler warns once per template ("not portable to Python TTP: gottp matches the text and variables after a set() variable ..."), naming the first such line and how many more there are. Indicators (`{{ _start_ }}`, `{{ _exact_ }}`) and other `set()` variables after it don't count; a `set()` that a `chain()` brings in counts as `set()`.
- **Python TTP 0.10.1:** ends the line's regex at the `set()` variable (`regex_deleteVar`), so the line matches data that ends there and the later variables capture nothing: ` state up` doesn't match the ` state` line above, and on a line with no capture before the `set()`, `set_func` compares the data with the whole line's text, so ` spanning-tree portfast edge` never sets `pf`. A variable after the `set()` on such a line gets the whole matched line with a newline first.
- **Why:** production templates put text and variables after a `set()` variable and rely on gottp matching them; TTP's reading drops their records or sets a different line's value.
- **Test status:** `gottp-repros/issue338_text_after_set`, `issue338_variable_after_set_gets_whole_line` and `issue338_capture_before_set` (listed as `design:` in `test/ttpsuite/known_failures.json`); `issue338_set_cuts_line_regex` (a malformed `set()` call this extension skips, #352); `TestAfterSetWarning` in `internal/compiler`.

### A standalone `{{ _exact_ }}` or `{{ _exact_space_ }}` (gottp extension, #160)
- **gottp:** `{{ _exact_ }}` or `{{ _exact_space_ }}` written as a variable of its own is an indicator: it keeps the line's digits (or spaces) exact, as the function form `{{ x | _exact_ }}` does, and captures nothing. ` shutdown{{ state | set(down) }}{{ _exact_ }}` sets `state` on ` shutdown`, and the results have no `_exact_` key. The space before a standalone one is optional, so `mtu {{ x }} {{ _exact_ }}` matches `mtu 1500` (with or without trailing spaces); a line with another word there (`mtu 9000 jumbo`) doesn't match. The compiler warns once per template ("not portable to Python TTP: gottp reads a standalone {{ _exact_ }} ..."), naming the first such line and how many more there are.
- **Python TTP 0.10.1:** only the text `_exact_` or `_exact_space_` on the line matters (`ttp.py` checks `"_exact_" in self.LINE`); the variable is an ordinary match variable of that name. It has the `WORD` regex, so the line needs one more word and the results get it (`mtu {{ x }} {{ _exact_ }}` gives `x: "9000", _exact_: "jumbo"` for `mtu 9000 jumbo` and drops `mtu 1500`). On a `set()` line with no capture before the `set()`, it gets the whole matched line (`_exact_: "\n shutdown"`).
- **Why:** production templates put a standalone `{{ _exact_ }}` after a `set()` variable, or after the line's other variables, to mean "this line exactly". TTP's reading changes their data: glued to a variable it takes that variable's last characters (`mtu {{ m }}{{ _exact_ }}` gives `m: "150"`, `_exact_: "0"` for `mtu 1500`), after a `set()` it adds an `_exact_` field holding the line, and with a space before it the line needs another word, so `mtu 1500` is dropped and `mtu 9000 jumbo` gets `_exact_: "jumbo"`. Reading the spaced form as TTP does would also drop the lines gottp matched before this change (`mtu 1500 ` with trailing spaces), so gottp keeps the indicator and doesn't need the space. Use the function form on a variable (`{{ x | _exact_ }}`) for a line both engines read the same.
- **Test status:** `gottp-repros/issue160_exact_variable`, `issue160_exact_space_variable`, `issue160_exact_space_variable_trailing_space`, `issue160_exact_before_variable` and `issue160_exact_after_set` (listed as `design:` in `test/ttpsuite/known_failures.json`); `TestExactVariableWarning` in `internal/compiler`.

### Go regex syntax Python rejects (gottp extension, #151)
- **gottp:** template regexes are read with Python 3.12's `re` syntax (package `internal/pyre`), but keeps Go's meaning for `\p{...}`, `\P{...}`, `\z`, `(?<name>...)`, and for the flags `(?i)`, `(?m)` and `(?s)` after the start of a regex (they apply to the end of the enclosing group): `{{ x | re("(?i)up") }}` matches `UP`. Under `(?i)`, a class with `\p{...}` or `\P{...}` is case-folded as Go folds it, and under `(?a)` with `(?i)` they aren't case-folded (#225).
- **Python TTP 0.10.1:** raises `re.error` on all of them (`bad escape \p`, `global flags not at the start of the expression`, since an `re()` regex sits inside its line's regex), so the template doesn't parse.
- **Why:** gottp accepted them before #151; a template that uses one works in no TTP, so keeping them changes no TTP result. Write `(?i:up)` for a regex both accept.
- **Go syntax no longer accepted:** other Go-only syntax is now read as Python reads it. `\x{41}` (Python: "incomplete escape \x"), `\Q...\E` ("bad escape \Q") and the `(?U)` flag ("unknown extension ?U") are errors, as in TTP; `[[:alpha:]]` is a set of the characters `[`, `:`, `a`, `l`, `p`, `h` followed by a literal `]`, as in Python, not Go's POSIX class.
- **Test status:** `TestGoExtensions` in `internal/pyre`.

### Regex constructs RE2 can't express (#151)
- **gottp:** backreferences (`\1`, `(?P=name)`), lookahead and lookbehind, conditional and atomic groups, possessive quantifiers and a `\N{name}` escape whose name is a Unicode name alias or a Hangul syllable name (gottp knows Unicode's character names only; other `\N{name}` escapes match the character, as in Python) fail the compile with an error naming the construct, in a line's regex and in the regex arguments of `contains_re`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `resub` and `resuball`. A Go limit Python doesn't have (a repeat count over 1000) fails the same way.
- **Python TTP 0.10.1:** supports them.
- **Why:** Go's RE2 engine has no backtracking. Before #151, a line's regex failed with Go's error text and a function's regex silently dropped the value (`contains_re("(?=a)")` dropped the variable, where TTP keeps or filters it). The error names the function, the argument and the construct with its position in the argument: `contains_re argument 1 "(?=a)": lookahead (?=...) at position 0 is not supported`.
- **Test status:** `TestRegexUnsupportedConstructsFailCompile` and `TestRegexArgumentErrorNamesArgument` in `test/`; `TestUnsupportedConstructs` in `internal/pyre`.

### A repeated group that can match empty (#337)
- **gottp:** a quantified group whose body can match empty and, at some choice, tries an empty match before a non-empty one fails the compile, with an error naming the construct: `(?:|a)+`, `(\s*|-)+`, `(?:a*|b)+`, `(?:a??)+` and `(?:a*?b?)+` are rejected, in a line's regex and in the regex arguments of the regex functions. A quantified group whose body can match empty but tries a non-empty match first, such as `(\d*\.?)+`, `(?:[\w-]*\s?)+` or `(a|)+`, compiles and finds the same matches as Python; only its capture differs: it keeps the capture of its last non-empty iteration, so `(a|)+` on `a` matches `a` with group 1 `a`.
- **Python TTP 0.10.1:** Python's `re` ends a repetition at an iteration that matched empty. So `(?:|a)+` on `aa` finds an empty match at each position (`re.sub` and `re.finditer` give other matches than gottp would), and `(a|)+` on `a` runs one more, empty, iteration, whose capture it keeps: group 1 is `""`.
- **Why:** Go's regexp (and pyre's VM, which follows it) never ends a repetition at an empty iteration; it goes on to the next choice. Where that changes the matches, gottp fails rather than give other ones. Tracked in #337.
- **Test status:** `TestEmptyFirstLoop` in `internal/pyre`.

### `resuball` with a dict variable whose replacements may depend on their order (#336)
- **gottp:** `resuball("D")` with a dict variable runs the dict's replacements in the sorted order of its keys when no two keys' replacements can interact: every regex is plain text, and none overlaps another key's regex or replacement. Otherwise a dict of up to 6 keys runs in every order, and the parse fails, with an error naming the variable, if any two orders give different results; a dict of more keys fails whenever its replacements can interact. With `D = {"A": "x", "C": "y", "B": "AC"}`, `resuball("D")` on `xy` fails.
- **Python TTP 0.10.1:** replaces in the order the dict is written: `B`.
- **Why:** gottp's `<vars>` dicts don't keep their key order, so the order TTP uses is unknown; before #224 the order changed from run to run. Tracked in #336.
- **Test status:** `gottp-repros/issue224_resuball_dict_order` and `issue224_resuball_dict_three_keys` (in `test/ttpsuite/known_failures.json`); `TestResubDictOrder` and `TestDictReplacementsIndependent` in `internal/functions/match`.

### `re.search` and a scoped `(?a:...)` category at the start of a regex (CPython quirk)
- **gottp:** a regex matches what Python's regex engine matches: `(?a:\S)` finds a no-break space (U+00A0, which isn't ASCII whitespace), and `(?a:[\D])` finds `٠` (an Arabic-Indic digit, which isn't an ASCII digit).
- **Python 3.12:** `re.search` skips ahead with a set of first characters that ignores a scoped `(?a:...)` for a negated category (`\D`, `\S`, `\W`, or `\d`, `\s`, `\w` in a negated class such as `[^\d]`) that starts the regex, bare or in a class, so `re.search(r"(?a:\S)", "\xa0")` and `re.search(r"(?a:[\D])", "٠")` find nothing, though `re.fullmatch` matches. With anything before it (`x(?a:\S)`), or with `(?a)` for the whole regex, the two agree.
- **Why:** a bug in CPython's search optimization, not part of `re`'s meaning. Templates rarely scope `(?a:...)` this way.
- **Test status:** `internal/pyre/testdata/gen_golden.py` reports such patterns and records the engine's answer.

### `<extend macro=...>` naming a Go macro (#295)
- **gottp:** an `<extend macro="m">` runs `m` from the template's `<macro>` tags. When `m` is a Go macro the caller provides (`CompileOptions.Functions.Macro`, `AddFunction(fn, "macro", "m")`), the compile fails with an error saying so; a name no macro has is a `GetWarnings()` entry, and the extended template is used as it is.
- **Python TTP 0.10.1:** also runs a macro added with `add_function(fn, scope="macro")` on the extended template's text; a name no macro has is skipped silently.
- **Why:** a Go macro takes a dict and returns one; it can't take or give the template's text.
- **Test status:** `TestExtendMacroFromAPI`.

### Group `set` with a key that isn't a string (#322)
- **gottp:** a group `set` whose key (its target, or its source without a target) is `None`, `True` or `False` saves the value under `"null"`, `"true"` or `"false"`, as TTP's json output writes the key, with a compile warning; a number is its Python text (`set="x, 1"` gives the key `"1"`). A tuple key fails the parse with `TypeError: keys must be str, int, float, bool or None, not tuple`.
- **Python TTP 0.10.1:** keeps the Python value as the record's key: `Result()` holds `None`, pprint writes `None`, json writes `null`, its json formatter's `sort_keys` raises on a `None` key next to string keys, and json can't write a tuple key.
- **Why:** gottp's results have string keys; the JSON text is what TTP's most common output writes.
- **Test status:** `gottp-repros/issue322_group_set_none_bool_keys` passes; `TestGroupSetNonStringKey`.

### Groups whose paths differ only by `*` don't stream (#315)
- **gottp:** top groups with different names that normalize to one path (`foo` and `foo*`) compile and parse as in TTP, but are not streamable: `ParseStream` names a record's group by that path, which would name both. Child groups in different parents (`x` > `v*` and `y` > `v`) aren't compared.
- **Python TTP 0.10.1:** has no streaming.
- **Test status:** `gottp-repros/issue315_*` pass; `TestGroupPathCollisions_*` in `internal/compiler`.

### `{{ _start_ | re(...) }}` (gottp extension, #136)
- **gottp:** a line's regex ends at a `{{ _start_ }}` or `{{ _end_ }}` variable, as in TTP, unless the variable has its own `re()`. That variable then matches its regex: `interface {{ _start_ | re("Gi\\S+") }}` matches `interface Gi1` but not `interface` or `interface Te1`.
- **Python TTP 0.10.1:** ignores the `re()`. Its `regex_deleteVar` cuts the regex at `_start_`, so the line matches only `interface`.
- **Why:** 3 DH templates use `{{ _start_ | re(...) }}` and need the regex. Drop the `re()` to get TTP's behaviour.
- **Test status:** `gottp-repros/issue136_start_re_extension` (listed as `design:` in `test/ttpsuite/known_failures.json`); `TestGenerateRegex_CutAtStartEnd` in `internal/pattern`.

### Match functions only gottp has (gottp extension)
- **gottp:** `to("int"|"float"|"str"|"bool")`, `notstartswith` and `notendswith` are match functions.
- **Python TTP 0.10.1:** has none of them. `to`, `notstartswith` and `notendswith` are looked up as `str` methods, not found, and skipped (the value is kept). Use `to_int`/`to_float`/`to_str` and `exclude_re("^...")` in templates that must work in both. (`join` without an argument was a gottp extension too; it raises `TypeError`, as in TTP, since #317.)

### `ipaddress` values once a variable's functions are done (deliberate, #324)
- **gottp:** `to_ip` and `to_net` return `ipaddress` objects, which the variable's later functions read as TTP's do (`network`, `version`, `is_private`, `cidr_match`, `ip_info`, ...). Once the variable's functions are done, the value is kept as its `str()`, also inside a list or a dict (`to_ip | to_list`, `to_ip | copy("c")`): `10.0.0.1/24`. Group functions, group macros, `<output>` functions and the results see the text.
- **Python TTP 0.10.1:** keeps the object in the results, where its `json` and `yaml` formatters can't write it (`TypeError: Object of type IPv4Interface is not JSON serializable`) and `Result()` holds the Python object.
- **Why:** gottp's results are JSON values; the text is what TTP's outputs print for a template that converts the object (`to_str`), and what gottp held before v0.3, so no saved result changes.
- **Test status:** `gottp-repros/issue324_to_ip_attributes`, `issue324_to_net_attributes`, `issue324_is_private_filter`, `issue324_ip_info_ipv6` and `issue324_to_ip_text_result` pass; `TestAttrsMatchPython` in `internal/pyipaddr` (every attribute of 500+ objects against Python 3.12.3).

### Functions that read an `ipaddress` value as its text (gottp extension, #324)
- **gottp:** `is_ip`, `equal` and `notequal` read an `ipaddress` value as its text: `to_ip | is_ip` keeps the match and `to_ip | equal("10.0.0.1")` compares the text. `lookup`, `rlookup`, `gpvlookup`, `record`, `macro` and the DNS functions get the text too.
- **Python TTP 0.10.1:** its `is_ip` raises on the object inside `to_ip` and drops the match; `equal` compares the object with a string, which never matches, and drops the match; a lookup finds no string key for the object; a macro gets the object.
- **Why:** before v0.3 `to_ip` gave text, which these functions read; TTP's reading would drop the records they kept. Convert with `to_str` first for a template both read the same.
- **Test status:** `gottp-repros/issue324_ip_object_read_as_text` (listed as `design:` in `test/ttpsuite/known_failures.json`).

### `ipaddress` attributes and methods gottp doesn't port (#324)
- **gottp:** `packed` and the network methods `hosts`, `subnets`, `address_exclude`, `overlaps`, `subnet_of`, `supernet_of` and `compare_networks` fail the parse with an error saying gottp doesn't port them. On a class without the name (`to_ip | hosts`) the value is kept, as in TTP.
- **Python TTP 0.10.1:** `packed` is bytes and the others return iterators or take another `ipaddress` object, none of which a template's results can hold.
- **Test status:** `TestMatchIPAddressNotPorted`.

### `greaterthan`, `lessthan` and the lookups' table name read a template variable (gottp extension, #327)
- **gottp:** a positional string argument naming a template variable is that variable's value for `greaterthan`, `lessthan` and the table name of `lookup`, `rlookup` and `gpvlookup`, as for TTP's `get_arg_from_vars` functions: with `<vars>` `MIN = "100"`, `greaterthan(MIN)` compares with `100`.
- **Python TTP 0.10.1:** reads the text `MIN`, which isn't digits, so `greaterthan` drops every match; `lookup(TABLE)` looks for a table named `TABLE` and finds none.
- **Why:** gottp has always read the variable there; TTP's reading drops the records. Every other function TTP reads as text now reads as text in gottp too (#327), with a compile warning when the text names a variable.
- **Test status:** `gottp-repros/issue327_greaterthan_lookup_read_variable` (listed as `design:` in `test/ttpsuite/known_failures.json`).

### A list or dict argument that TTP looks up in its template variables (#326, #373)
- **gottp:** a list or dict positional argument of `contains`, `contains_re`, `exclude`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `equal`, `notequal` or `sformat` fails the parse with TTP's `TypeError: unhashable type: 'list'` when a match reaches the call.
- **Python TTP 0.10.1:** raises when it loads the template, so its parse fails even when no line matches. Tracked in #373.
- **Test status:** `TestMatchFunctionPythonValueRaises`.

### `rlookup` and `gpvlookup` on a table whose key order gottp doesn't know (#328, #370)
- **gottp:** takes a table's keys in the order they are written for a dict inside a `python`, `yaml` or `json` lookup (`gpvlookup("domains.networks")`, `rlookup("aux.cities")`). For a lookup's top level (`rlookup("aux")`), an `ini` section and a `ParseOptions.Lookups` table it doesn't know the order: when more than one key matches and the order would change the result (keys with different values for `rlookup`; any two matching keys for `gpvlookup`), the parse fails with an error saying so.
- **Python TTP 0.10.1:** takes the first matching key in the order the table is written.
- **Why:** gottp's maps don't keep their order (#336); failing is better than guessing. Keeping the order for these tables is tracked in #370.
- **Test status:** `TestReverseLookupKeyOrder`; `gottp-repros/issue328_rlookup` and `issue328_gpvlookup` pass.

### `replaceall` with a dict variable (#336, #369)
- **gottp:** doesn't know the order the dict is written in. When no key's texts overlap another key's texts or the key itself, every order gives the same result, which is TTP's. Otherwise gottp runs the replacements in every order (a dict of up to 6 keys), and a result the order changes fails the parse with an error saying so, as does a larger dict with overlapping texts. `resuball` does the same (#336).
- **Python TTP 0.10.1:** runs them in the order the dict is written, so the result differs when one key's replacement changes text another key replaces (`D = {"Z": ["xy"], "A": ["x"]}` gives `Z` for `xy`).
- **Why:** gottp's `<vars>` dicts don't keep their key order; failing is better than guessing. Keeping the order is tracked in #369.
- **Test status:** `TestReplaceallDictOrder`.

### `ip_info | to_str` key order (#382)
- **gottp:** `to_str` of `ip_info`'s dict writes its keys in sorted order.
- **Python TTP 0.10.1:** writes them in the order `ip_info` builds the dict (`'ip'` first for an address).
- **Why:** gottp's dicts don't keep their order. The dict's keys and values are the same, and so is the JSON output. Tracked in #382.

### A match variable's `chain()` naming a variable given only when parsing (#357, #372)
- **gottp:** a match variable's `chain("name")` is read when the template compiles, from its `<vars>` and, with the Python-style API, `ParserOptions.Vars` and the variables `AddVars` added before `AddTemplate`, as TTP reads it when it builds the template (`vars=`, `add_vars` before `add_template`). A variable passed only to `CompiledTemplate.Parse` or in `ParseOptions.Vars`, which have no TTP counterpart, comes too late: the `chain()` is dropped, with a compile warning when no variable of that name is known then.
- **Python TTP 0.10.1:** has no parse-time variables; `add_vars` after `add_template` doesn't bring the chain in either. Reading the native API's parse-time variables is tracked in #372.
- **Test status:** `TestMatchChainParserVars`.

## Function arguments and type methods

### Unquoted words Python TTP can't evaluate (gottp extension)
- **gottp:** an unquoted argument such as `set(auto-decision)`, `containsall="af-marker"` or `exclude(-VM-)` is its raw text, `"auto-decision"`. `GetWarnings()` says that Python TTP fails on it and gives the quoted call, `set("auto-decision")`, which works in both.
- **Python TTP 0.10.1:** evaluates the argument as Python (`auto - decision`, with each unknown name as its own string) and exits: `unsupported operand type(s) for -: 'str' and 'str'`.
- **Why:** such templates exist in real use (8 DH templates). Refusing them broke working gottp templates for no benefit.
- **Test status:** `TestRawTextArguments` in `test/function_calls_test.go`; `TestParseRawArgs` in `internal/call`.

### Output function settings that aren't Python literals (#297)
- **gottp:** an output function written as a setting (`traverse=`, `dict_to_list=`, `deepdiff=`, ...) whose argument is an unquoted word or text that isn't a Python literal fails the compile, saying to quote it: `traverse=";"`, `traverse="a b"`, `traverse="a.b"`, and also `traverse="g if 1 else g"`. Unlike a match or group function's argument (above), it isn't kept as its raw text.
- **Python TTP 0.10.1:** evaluates the argument as Python, with each unknown name as its own string. `;`, `a b` and `a.b` fail, and TTP logs the error and exits; `g if 1 else g` evaluates to `"g"`, so that `traverse` walks `g`.
- **Why:** where TTP exits, failing the compile says why. gottp reads literals, not Python, and the raw text of an expression TTP can evaluate would be a path or a key that isn't TTP's: wrong data. Quote the value TTP's expression gives (`traverse="'g'"`), which works in both.
- **Test status:** `TestOutputAttrArgsTTPCantRead` in `output_attr_args_test.go`.

### Arguments that are Python expressions (deliberate)
- **gottp:** an argument that is a Python expression rather than a literal, such as `set(1+2)`, `sformat("a"+"b")`, `x.upper()`, an f-string with a replacement field (`f"{x}"`; one without is its text, #217), `1e400`, `"\N{...}"`, a set, `*args` or a comprehension, is passed as its raw source text (`"1+2"`). `GetWarnings()` says that Python TTP evaluates it and gottp passes the raw text.
- **Python TTP 0.10.1:** evaluates it with `eval`, so `set(1+2)` is `3`.
- **Why:** gottp reads literals, not Python. Only broken syntax (an unterminated quote, unbalanced brackets) and the calls TTP raises `TypeError` on are compile errors.
- **Test status:** `TestRawTextArguments` in `test/function_calls_test.go`; `TestParseRawArgs` in `internal/call`.

### Bytes literal arguments (deliberate, #217)
- **gottp:** a bytes literal argument (`b"x"`, `rb"x"`) to any function fails the compile with an error saying it isn't supported.
- **Python TTP 0.10.1:** passes the bytes. Its functions are written for `str`, so they raise (`re(b"\d+")`: `TypeError: sequence item 0: expected str instance, bytes found`; `contains(b"4")`: `'in <string>' requires string as left operand, not bytes`) or never match (`equal(b"42")`).
- **Why:** no template has a use for bytes; failing the compile says so instead of passing the raw text, which matched nothing.
- **Test status:** `TestMatchFunctionBytesArgument` in `match_function_semantics_test.go`; `TestParseFStringAndBytes` in `internal/call`.

### Type methods that change the value in place (deliberate)
- **gottp:** a match variable function that is a Python list or dict method changing the value in place (`sort`, `reverse`, `pop`, `extend`, `insert`, `remove`, `clear`, `update`, `setdefault`, `popitem`) isn't ported. `GetWarnings()` names it at compile time and the value is kept unchanged.
- **Python TTP 0.10.1:** calls the method through its `getattr` fallback (`ttp.py:2464`). The method returns `None`, which TTP saves as the value: `{{ v | split(",") | sort }}` saves `null`.
- **Why:** the fallback is meant for methods that return a new value; saving `None` is never what a template wants.
- **Test status:** `TestTypeMethodWarnings` in `test/function_calls_test.go`; `TestListMethods` and `TestDictMethods` in `internal/pymethod`.

### Type method results with no JSON form
- **gottp:** `str.encode`, `int.to_bytes` (bytes), and the class methods `int.from_bytes`, `float.fromhex` and `dict.fromkeys` aren't ported; they warn at compile time and keep the value. `keys()`, `values()` and `items()` on a dict (an `ip_info` value) give lists, `items()` as `[key, value]` lists, in key order (gottp's maps keep no order).
- **Python TTP 0.10.1:** saves the bytes or the `dict_keys`/`dict_values`/`dict_items` object, in insertion order. Its JSON and YAML outputs can't write them (`TypeError: Object of type dict_keys is not JSON serializable`).
- **Test status:** `TestDictMethods` in `internal/pymethod`.

### `get(x)` as a match variable function
- **gottp:** runs `dict.get(x)` on a dict value; on any other value it is skipped (the value is kept).
- **Python TTP 0.10.1:** reads `get(x)` as `re(x)`: its pattern lookup (`ttp/patterns/get_pattern.py`) looks the name up in its own module, where `get` is the lookup function, so `x` becomes the variable's regex. `get` without arguments fails with `TypeError`. `dict.get` is never reached.
- **Test status:** `TestDictMethods` in `internal/pymethod`.

### Type method arguments
- **gottp:** a dict literal's keys are strings, so `translate({97: "x"})` maps the key `"97"` (the code point 97) and `dict.get(1)` finds nothing.
- **Python TTP 0.10.1:** keeps int keys.

## Template variables and getters

### `<vars>` expressions and bytes are kept as text (#242)
- **gottp:** a `<vars>` value that is a Python expression rather than a literal (`e = 1 + 2`) is kept as its text (`"1 + 2"`), with a `GetWarnings()` entry; a value that is the name of an earlier variable (`b = a`) is that variable's value, as in TTP. A bytes literal `b = b"x"` gives the text `b"x` (the closing quote is lost, #242).
- **Python TTP 0.10.1:** runs `<vars>` with `exec`, so `e` is `3` and `b` is `b'x'`.

### `python` bodies gottp can't read (#247)
- **gottp:** a `<vars>` or `<lookup>` body read with the `python` loader (the default) is `name = value` lines whose values are Python literals, or, when it has no such line, one dict literal (`{"1.1.1.1": "host1"}`), as TTP's `eval` fallback reads it. A body without `name = value` lines that is anything else (a list, an expression such as `{"a": 1 + 2}`, a call) loads nothing, with a `GetWarnings()` entry (`<vars> tag not loaded: ...`, `<lookup> NAME not loaded: ...`). In a body with `name = value` lines, a line that isn't one (`import os`) is skipped, with a warning.
- **Python TTP 0.10.1:** `load_python_exec` runs the text with `exec` (without built-ins), and when that defines no names, `eval`s it. An expression is evaluated (`{"a": 1 + 2}` gives `{"a": 3}`); a list or a call fails the template's load.
- **Test status:** `gottp-repros/issue247_*`; `TestLoadPythonExpression` in `internal/variable`; `TestPythonBodyGottpCantReadWarns`.

### `include=` that names no file, and CSV tables gottp can't key (#96, #250)
- **gottp:** `include=` on `<vars>`, `<lookup>` and `<output>` loads the file as TTP does (absolute, relative to the working directory, or inside `TTP_TEMPLATES_DIR`; a directory loads every file in it, symlinks to files included, in name order). A path that names no file fails the compile, with every loader. In a `<lookup load="csv">`, a `key=` that isn't a header fails the compile; so does a row with more columns than the headers, or without the key column. In a `<vars load="csv">` they load nothing from the tag, with a `GetWarnings()` entry (`<vars> tag not loaded: ...`). In the browser editor, which has no file system, `include=` always fails.
- **Python TTP 0.10.1:** `load_files` reads a path that names no file as text. With `python`, `yaml`, `json` and `csv` that text is added to the tag's text, so the path itself is loaded as data: the template fails to load, or the table is garbage. With `ini`, configparser's `read` skips a file that isn't there, so the tag loads only its own text, silently. On an `<output>`, the path's text is read as the body's loader reads it, which fails (`ttp_utils.load_struct: Unable to load Python formatted data`) and is logged: the output runs with its attributes and body only, silently. A CSV `key=` that isn't a header loads an empty table or no vars, silently; a longer row raises `IndexError` and a row without the key column `KeyError`, which fails a `<lookup>` and, in `<vars>`, is logged and loads nothing.
- **Why:** a path that names no file is a mistake that TTP turns into garbage or silently drops (the `ini` file's data); failing says which path. A `<lookup>` without its table would silently not look anything up.
- **Test status:** `gottp-repros/issue96_*`, `gottp-repros/issue250_*`, `gottp-repros/issue308_*`; `TestOutputInclude`, `TestIncludeMissingFileIsAnError`, `TestIncludeDirectory`; `TestLoadCSV` in `internal/variable`.

### A CSV field with a newline keeps it (#250)
- **gottp:** a quoted CSV field that spans lines, in a `<vars>` or `<lookup>` CSV or `LoadLookupFromCSV`, keeps its newline: `"line1` / `line2"` is `"line1\nline2"`.
- **Python TTP 0.10.1:** `load_csv` reads the text's `splitlines()`, which drop the line ends, so the field is `"line1line2"`.
- **Why:** matching TTP would change the field's text silently.
- **Test status:** `TestLoadCSV` in `internal/variable`.

### A lookup's result is a copy for each parse
- **gottp:** `lookup()`, `gpvlookup()` and `rlookup()` give a copy of the table's value, made once per parse: every match of one row in a parse holds the same copy, as in TTP (a macro that appends `!` to it gives `one!!` to both of two matches, #293), but the table itself is never edited, so the next parse starts from the table as loaded. A template variable's dict or list that `set`, a group default or `<vars name>` puts in the results is copied the same way, a group `default=` once for each input (TTP's `set_runs`). A recorded variable's value is copied for each record.
- **Python TTP 0.10.1:** gives the table's own dict, so an edit also shows in later parses with the same parser.
- **Why:** a compiled template's tables are shared by every `Parse`, also by parses running at once; an edit that reached them would change later results and race.
- **Test status:** `TestLookupResultIsACopy`, `TestLookupConcurrentParsesEditResults`, `TestLiteralValuesAreCopiedPerParse`, `TestSharedCopiesNeverReuseAFreedValue` (a recorded list freed during the parse never gives its copy to another), `TestSharedCopies` in `internal/functions/match`, the `issue293_yaml_group_default_*` and `issue293_yaml_set_variable_two_inputs` repros; the group function `lookup` gives a copy too (`TestGroupLookupResultIsCopy`). A Starlark macro's edit reaches only its own record (#383).

### `lookup()` finds a lookup whose name has a dot
- **gottp:** `lookup("a.b")` uses the lookup `a`'s table `b` when there is a lookup `a`, as TTP does; when there isn't, it uses a lookup named `a.b` (`<lookup name="a.b">`, or `ParseOptions.Lookups["a.b"]`).
- **Python TTP 0.10.1:** reads the name only as a path, so a lookup named `a.b` is never found and the match is kept, silently. The group function `lookup`'s `name=` is read the same way in both.
- **Why:** matching TTP would drop the lookup silently; tables in `ParseOptions.Lookups` may have dotted names.
- **Test status:** `TestLookupTableAt` in `internal/functions/match`.

### Keys that are one Python key but two strings
- **gottp:** a lookup's or vars' keys are strings. For a lookup, a python or yaml table's keys that aren't strings keep their type beside the table, so `lookup()` finds a value by its Python value, as TTP does: the int 1 (after `to_int`) finds the key `1`, and the string `"1"` the key `"1"`. But a YAML mapping with both keys `1` and `"1"` fails to load (`mapping key "1" already defined`), and in a `python` dict `{1: "a", "1": "b"}` only the later key is kept, with its value and type: `"1"` finds `b`, and the int 1 finds nothing. Keys Python finds equal (`1`, `1.0`, `True`) are one key, the first with the last value, as in Python.
- **Python TTP 0.10.1:** keeps `1` and `"1"` as two keys; the string `"1"` finds `"1"`'s value and the int 1 finds `1`'s.
- **Test status:** `TestUnmarshalYAMLPyYAMLKeys`, `TestPythonDictEqualKeys` and `TestPyKeys` in `internal/variable`; `gottp-repros/lookup_match_key_by_python_value`, `gottp-repros/issue75_group_lookup_int_and_str_keys`.

### `<vars>` values that are JSON, not Python (gottp extension)
- **gottp:** a `<vars>` dict or list is read as a Python literal first. One that is JSON but not Python (`{"a": true, "b": null}`), and a bare `true`, `false`, `null` or `none`, is read as JSON, and `GetWarnings()` says that Python TTP fails to load the block.
- **Python TTP 0.10.1:** loads `<vars>` with `exec`, without built-ins, so `true` raises (`TypeError: 'NoneType' object is not subscriptable`) and the template fails to load.
- **Why:** the baseline decision (#60): such templates load in gottp today; the warning gives the Python spelling (`True`, `None`) that works in both.
- **Test status:** `TestVarsJSONFallbackWarns` in `test/vars_store_test.go`; `gottp-repros/issue151_vars_python_literal_escapes` pins the Python-first reading.

### `<output>` settings in the tag body (#101)
- **gottp:** an `<output>` body is read with the loader its `load=` attribute names (`python` by default), and a dict it loads gives settings that override the tag's attributes, as in TTP. The `python` loader is the `<vars>` one, so the `<vars>` differences above apply: it reads `name = value` lines, an expression is kept as text, and a JSON `true` is read with a warning. A body with no `name = value` line is read as one Python literal, as TTP's `eval` fallback does, so a bare dict or list loads (`<vars>` and `<lookup>` take only a dict). `<output>` bodies have the `<vars>` leniency: a body that Python can't run still gives the settings gottp can read, so they aren't dropped, but unlike `<vars>` each such line gets a warning naming it. A line that isn't `name = value` is skipped. A value that isn't a Python literal and has no quotes or `;` (`missing = not valid python`) is kept as its text. One with quotes or `;` that don't make a literal (`missing = "-"; sep = ";"`) can't be read without giving a garbage value, so the line is skipped (TTP execs it as two statements). `include=` on an `<output>` loads the file with the same loader, as TTP's `load_struct` does, and its settings join the body's (#308); a path that names no file fails the compile (see [`include=` that names no file](#include-that-names-no-file-and-csv-tables-gottp-cant-key-96-250)).
- **Python TTP 0.10.1:** runs the body with `exec`. Only a `SyntaxError` is caught: TTP logs it and uses only the attributes. Any other error stops the parse: with `format = "json"` followed by `this is not python` (valid syntax, but `this` isn't defined), `parse()` raises `TypeError: 'NoneType' object is not subscriptable`. An `ini` body with a key before any `[section]` doesn't load (configparser's `MissingSectionHeaderError`); TTP logs "Unable to load ini" and keeps the attributes, and gottp does the same, with a warning.
- **Test status:** `gottp-repros/issue101_*`; `TestOutputBody*` in `internal/parser/short_tags_output_body_test.go`; `TestOutputBodyNotLiteralWarns` in `short_tags_text_test.go`.

## Template structure

### Tags TTP doesn't know inside a group (gottp extension, #305)
- **gottp:** a tag TTP doesn't know inside a group (`<td>{{ v }}</td>`, `<b>`, `<svg>`, `<br/>`) is template text, so a line can match HTML-like data: `<td>{{ v }}</td>` matches `<td>a</td>` and gives `a`. The group gets one `GetWarnings()` entry naming the first line with such a tag (an element: self-closing, or with its end tag later in the group's text) and how many other lines have one. TTP's own tags inside a group are child groups, as in TTP, when they are long and in lower case (`<output name="x">`, `<input>`, `<vars>`, `<lookup>`, `<macro>`, `<doc>`, `<template>`); a short or not lower-case name (`<o>`, `<Output>`) is text by the rules below.
- **Python TTP 0.10.1:** reads every tag inside a group as a child group, whatever its name. So `<td>{{ v }}</td>` is a child group whose line is `{{ v }}`, which matches every line, whole (`gottp-repros/issue305_unknown_tag_in_group_is_text`), and an `<Output>` is a child group named by its `name=` (`gottp-repros/issue305_case_tag_in_group_is_text`). A tag that closes itself (`<br/>`, `<group name="x"/>`) fails the template load with `AttributeError`; gottp reads `<br/>` as text and `<group .../>` as a child group that matches nothing.
- **Why:** read as a child group, an HTML-like data line (`<td>{{ v }}</td>`) would match every line, whole, so the results would change silently. Reading it as text keeps the line's meaning, and the warning says TTP reads it otherwise. A short or not lower-case TTP name (`<o>`, `<Output>`) can well be data too (`<I>` in an HTML line), so the #262 and #268 rules below still read it as text inside a group, as before. A long, lower-case TTP tag was always read as an element, before #305 too, when gottp dropped it and its lines; reading it as TTP's child group changes no line that gottp read as text.
- **Unclosed tags:** a tag that is read as an element and isn't closed by its own end tag fails the compile, as TTP fails to load the template (`ParseError: mismatched tag`): `<input>` closed by its group's `</group>` gives `<input> at line 3 is not closed before </group> at line 5`, and a `<group>` with no end tag gives `<group> at line 1 is never closed`. gottp's XML reader used to close such a tag at the end tag that came next, so the template lines after it went into it, with no warning (`TestUnclosedTagFailsCompile`). Short and not lower-case names that don't nest are still text (below).
- **Tags in text bodies are text:** in the body of a `<doc>`, `<macro>`, `<input>`, `<vars>`, `<variables>`, `<lookup>` or `<output>` that is closed by its own end tag and isn't inside a group, every `<` is text, as for short names in those bodies (below). So `"subcarrier-group-minislot <group> <start-hz> <end-hz>"` in a `<doc>` compiles and parses as on main, `note = "<group> and <input>"` in `<vars>` loads that string, and macro code can hold `"<input>"`. Python TTP reads these as tags: an unclosed one fails to load the template (`ParseError: mismatched tag`), and a closed one is a child element dropped from the body. Before #305, gottp read a long tag name there as an element closed by the body's end tag, which cut the body there, silently (an empty vars value, a macro that didn't run). Inside a group these tags are child groups whose body is template lines, so the rule doesn't apply there (`TestTagWordsInTextBodiesAreText`, `TestTagWordsInTextBodies`).
- **Test status:** `TestUnknownTagInGroupWarning` and `TestTagsInGroupAreChildGroups` in `internal/parser/unknown_tag_test.go`; `gottp-repros/issue305_*`.

### Short tag names in data lines (gottp extension, #262)
- **gottp:** TTP's short tag names `<o>`, `<out>`, `<i>`, `<in>`, `<v>`, `<g>` and `<grp>` are tags only where their long form would make sense. A short name is template text, as before gottp read short names, when:
  - it is `<i>`, `<in>`, `<o>`, `<out>` or `<v>` inside a group, where TTP reads it as a child group (the long, lower-case names, such as `<output>`, are child groups in gottp too, #305);
  - one of its attributes that TTP doesn't read on the long form holds `{{` (`<g id="{{ id }}">` in an SVG data line, `<i class="{{ c }}">`). `{{` in an attribute TTP reads is TTP's, so `<g name="ifs.{{ ifname }}">` is a group with a dynamic path. The attributes TTP reads are, for `<g>`/`<grp>`, TTP's group options (`name`, `input`, `output`, `method`, `default`, `chain`, `functions`), its group functions (`contains`, `del`, `set`, `macro`, `to_int`, ...) and gottp's `yang` and `keys`; for `<o>`/`<out>`, `<i>`/`<in>` and `<v>`, the options, functions and settings TTP's outputter, formatters, returners, input and loaders read (`format`, `returner`, `load`, `groups`, `url`, `include`, ...). Attribute names are compared without case, as TTP does;
  - it is `<g>` or `<grp>` and the template text directly around it is markup: it sits between a line-leading start tag that TTP doesn't know (`<svg>`, `<rect>`, `<td>`, ...) and that tag's end tag, or its enclosing template text (its parent group's own lines, or the top-level lines) has a line that starts with such a tag. So `<svg id="{{ id }}">` / `<g>` / `<rect width="{{ w }}"/>` / `</g>` / `</svg>` in a group is one group of text lines, as on main, but `A {{ x }}` / `<g>` / `B {{ y }}` / `</g>` in a group is TTP's child group;
  - its line has other text once the tags are taken out of it: text before its start tag or after its end tag (`name <i>{{ name }}</i>`, `<td><i>{{ name }}</i></td>`, `</g> end of a`). The body between the two doesn't count, so `<out ...>"a","b"</out>` is a tag. Several short tags on one line, such as `<v>a = "1"</v><v>b = "2"</v>`, are text too: each has the other's text on its line;
  - it is in the body of a `<macro>`, `<doc>`, `<input>`, `<vars>`, `<variables>` or `<lookup>` (code, documentation or data), or in a comment or CDATA section. A short start tag in an `<input>`, `<vars>` or `<lookup>` body gets a warning, since TTP reads it as a tag there: a closed one is dropped from the body, and an unclosed one (`<vars>a = "<g>"</vars>`) fails the template load;
  - it isn't a well-formed tag (`<i` with no `>`).

  An end tag that closes a start tag read as text is text too. The short tags left are paired on one stack with each other and with the long tags (`<group>`, `<input>`, ...), innermost first, as XML nests them. When they all nest, they are all tags, as in TTP. When one doesn't (an unclosed `<g>`, a stray `</g>`, `<g>` closed by `</group>`), none is: every short name in the template is text, a well-formed `<out .../>` included. `GetWarnings()` names each line whose short name is read as text and why (for a start tag read as text, the same warning names its end tag's line), and, when the short tags don't nest, says where.
- **Python TTP 0.10.1:** reads the whole template as XML, so every short name is a tag. A data line with one fails or gives garbage: `<i><b>{{ name }}</b></i>` in a group raises `AttributeError`, `<g id="{{ id }}">` raises `TypeError`, an `<i>` on its own lines in a group is a child group (and a `<name>` tag in it a grandchild group) (`gottp-repros/issue262_short_input_name_in_group_is_text`), and `name <i>{{ name }}</i>` matches nothing (`gottp-repros/issue262_short_tag_after_text_is_text`). TTP fails on the SVG example above (with `{{` in the `<svg>` and `<rect>` attributes it logs a `TypeError`; without, it raises `AttributeError`); read as a tag, it would split each `<svg>` record from its `<rect>` records. Short names that don't nest fail to load (`ParseError: mismatched tag`). A `<i>` in a macro's code (`"<i>" + data["i"]`) is a tag, which cuts the macro's text, so the macro doesn't run. A `<i>` in an `<input load="text">` body is a child element, so the lines in it (`Name joe`) are dropped from the input's text; gottp keeps them, with a warning. `<v>a = "1"</v><v>b = "2"</v>` gives two vars tags.
- **Why:** gottp reads a bare `<` as text so that a template line can hold one. Where a short name is data (an HTML or SVG line, a word in a data line, an input's text, macro code), reading it as a tag fails, as in TTP, or silently drops or splits data; reading it as text keeps the results main gave, and the warnings show that TTP reads it otherwise. Where TTP's reading is the template's meaning (a `<g>` between plain template lines, `{{` in a group's `name`), gottp reads it as TTP does.
- **Not warned:** a top-level `<i>Name joe</i>` is an input whose body gottp's python loader can't read, so it gives no data, with no warning; TTP logs `Unable to load Python formatted data`.
- **Test status:** `TestShortTagNameInDataStaysText`, `TestShortTagNamesThatDontNestAreText`, `TestShortTagTextRules` and `TestShortTagStarts` in `internal/parser/short_tags_output_body_test.go`; `TestShortTagNamesInDataAreText`, `TestShortTagReviewCases` and `TestShortTagInInputBodyIsData` in `short_tags_text_test.go`; `gottp-repros/issue262_*`.

### Tag names not in lower case in data lines (gottp extension, #268)
- **gottp:** TTP reads the template-level tag names in any case: `<Group>`, `<GROUP>`, `<Output>`, `<Vars>`, `<VARIABLES>`, `<Input>`, `<Lookup>`, `<Macro>`, `<Doc>`, `<Template>` and the short names `<G>`, `<Grp>`, `<I>`, `<In>`, `<O>`, `<Out>`, `<V>`. gottp reads such a name by the rules of the short tag names above, since it can well be data (`<I>` in an HTML line): it is text inside a group unless it is a group tag (`<Input>` in a group is text, where TTP reads it as a child group), text when its line has other text, and text when the tags don't nest. An end tag must match its start tag's case (`<GROUP>` ... `</GROUP>`), as in XML. `<Extend>` is not a tag, as in TTP, whose `handle_extend` compares `child.tag == "extend"`.
- **Python TTP 0.10.1:** reads the whole template as XML, so each of them is a tag, and one in a data line fails or gives garbage, as for short names.
- **Test status:** `TestCaseTagNames` and `TestCaseAttributeNames` in `internal/parser/case_tags_test.go`; `gottp-repros/issue268_*`.

### `<extend>` reads tag names in any case (gottp extension, #268)
- **gottp:** `<extend>` expansion compares tag names without case: an `<extend>` inside a `<Group>` is expanded, a `<Macro>` serves `macro=`, and an `<extend groups=...>` filter applies to the extended template's `<Group>` tags.
- **Python TTP 0.10.1:** `handle_extend` and `filter_extend` compare exact lower-case names, so it silently skips these: the `<extend>` inside a `<Group>` and the `macro=` are ignored, a nested extend drops a `<Group>`, and a top-level filter keeps every `<Group>`.

### Group `delete` (gottp alias)
- **gottp:** `delete` is an alias of the group function `del` (`functions="delete('x')"`, `delete="x"`).
- **Python TTP 0.10.1:** has only `del`. For `functions="delete('x')"` it logs `unknown group function: "delete"` and keeps `x`; the attribute form `delete="x"` raises `KeyError: 'delete'`. Use `del` in templates that must work in both.

### Group `set` of a field the record has (gottp extension)
- **gottp:** group `set(source)` with no `target` (or `target` equal to `source`) reads the record's own `source` field when there is no template variable, recorded variable or `default` of that name, before taking the text `source`. So `<group set="k">` with `k {{ k }}` on `k a` gives `{"k": "a"}`. With another target gottp gives TTP's result: `set="a, b"` sets `b` to the text `"a"`, as `gottp-repros/issue261_set_other_target_takes_text` pins.
- **Python TTP 0.10.1:** `set_func` never reads the record: it sets `k` to the text `"k"`, replacing the matched value.
- **Why:** TTP's result silently replaces matched data with the name. Where a template variable, a recorded variable or `default` exists, both give the same result. With another target both overwrite `target`, so no matched data is saved by reading the record, and gottp follows TTP.
- **Test status:** `gottp-repros/issue261_set_reads_record_field` pins it (`design:` in `known_failures.json`).

### `_headers_` where TTP raises (deliberate)
- **gottp:** `{{ _headers_ }}` works with one or two headers, with headers that aren't Python identifiers (`Port-Id`, `1st`), and with headers named `None`, `True` or `False`.
- **Python TTP 0.10.1:** raises on each of these.
- **gottp only:** another variable on the `_headers_` line, no headers before it, two headers with the same name, a header named `ignore`, `_start_`, `_end_`, `_line_`, `_exact_` or `_exact_space_`, and `columns` without an integer argument are compile errors. A column wider than 1000 characters works, as in TTP (#177).

### Group functions after `itemize` without a path
- **gottp:** after `itemize` without a path, the record is the itemized value, and the functions after it run on an empty record. They can only drop the item: `contains`, `containsall` and another `itemize` always drop it, while `del`, `set` or a macro have no effect.
- **Python TTP 0.10.1:** the functions after it get the value itself. For a string value, `contains('x')` tests whether `x` is a substring, and functions that expect a dict raise an error.
- **Test status:** `gottp-repros/issue149_itemize_then_contains_child` pins the case where both drop every item.

### `<extend>` keeps what TTP drops (deliberate)
gottp expands `<extend>` tags as Python TTP's `handle_extend` does, putting the extended template's tags in place of the tag, except where `handle_extend` drops template content by accident. In each of these cases TTP's own docs say the tags are loaded "as if they were inserted in place of the extend tag".
- **The template lines after an `<extend>`.** In `<group name="bgp">` / `router bgp {{ asn }}` / `<extend template="rid.txt"/>` / ` bgp log-neighbor-changes {{ log | set(True) }}`, gottp keeps the last line. TTP replaces the tag without its XML tail, so it loses the line, at the top level and in a group. `gottp-repros/issue74_lines_after_extend_in_group_are_kept` pins it.
- **An `<extend>` right after an `<extend>` that adds no tags.** When the first extended template is only text, or the first extend's filter keeps nothing, TTP skips the next `<extend>`: its `handle_extend` removes children of the element it is iterating over. gottp expands both. So `<extend template="a.txt"/>` followed by `<extend template="b.txt"/>`, where both files are plain text, gives the implicit group with both files' text, where TTP gives `{}` (the skipped extend leaves a tag in the template, so no implicit group is made).
- **The tags of a template that an extended template extends.** When a top-level `<extend>` loads a template that has an `<extend>` of its own, gottp loads all of that second template's tags. TTP expands the second `<extend>` as if it were inside a group, so it loads only its `<group>` and `<extend>` tags and drops its `<vars>`, `<input>`, `<lookup>`, `<output>` and `<macro>` tags. `gottp-repros/issue93_nested_extend_loads_all_tags` pins it.
- **An `<extend>` inside `<g>` or `<grp>`.** gottp expands it like one inside `<group>`. TTP's `handle_extend` looks only inside `<group>` tags, so it leaves the tag there, then fails reading it as a match variable line (`Failed to load arg/kwargs from line 'template(ext.txt)'`, then `SystemExit`).
- **A filtered or in-group `<extend>` of a template that extends a text-only template.** With `mid.txt` holding `<extend template="txt.txt"/>` (plain text) and a group, `<extend template="mid.txt" groups="m"/>`, or `<extend template="mid.txt"/>` inside a group, makes TTP raise `AttributeError: 'list' object has no attribute 'text'`. gottp loads `mid.txt`'s group and ignores the text, with a warning. Unfiltered at the top level, both match.

Inside a group, both load only the extended template's `<group>` and `<extend>` tags, as TTP documents; gottp warns about the tags it ignores. An extended template that is only text adds its text before the group's first child tag in both, as TTP appends it to the group's own text.

### Custom group functions' arguments (gottp, documented)
- **gottp:** a custom group function (`Functions.Group`, `AddFunction(fn, "group", ...)`) gets a call's positional arguments as text in `args []string`, Python's `str()` of each (`myFun(2, None, True)` gives `"2"`, `"None"`, `"True"`), and `kwargs` holds the template's variables under the call's keyword arguments (#349).
- **Python TTP 0.10.1:** calls `func(data, *args, **kwargs)` with the positional arguments as Python values (`2`, `None`, `True`) and only the call's keyword arguments in `kwargs`.
- **Why:** `GroupFunc`'s `args` is a `[]string`, and custom group functions have always had the template's variables in `kwargs` (they have no `_ttp_`); changing either breaks existing functions. Each call gets its own copies, so a function may change them.

### `GetTemplate` writes the template gottp uses (gottp, deliberate)
- **gottp:** `GetTemplate` writes the template as TTP's `get_template` does, after its `<extend>` tags are expanded, except where gottp's expansion keeps what TTP's drops (`<extend>` keeps what TTP drops, above): the template lines after an `<extend>` tag are written, and an `<extend>` after one that adds no tags is expanded. A blank tail after an `<extend>` is left out, as TTP drops it.
- **Python TTP 0.10.1:** writes its own expansion, without those lines and with the skipped `<extend>` tag.

## Compile errors and warnings

### Broken function calls are compile errors
- **gottp:** a call it can't read is a compile error: an unterminated quote or unbalanced brackets in the arguments, an empty argument (`f(a,,b)`), a positional argument after a keyword one, a repeated keyword, `macro()` with a keyword argument, and an output `macro()` or `macro=""` without a name.
- **Python TTP 0.10.1:** stops with `SystemExit` or raises `TypeError`, at load or parse time.

### Unknown group attributes fail the parse when a record is saved (#298)
- **gottp:** a group attribute that is none of TTP's group options (in any case), TTP's group functions (in lower case) or gottp's `yang`, `keys` and `delete` (`Contains=`, `Void=`, `foo=`, `load=` on an `<input>` inside a group) compiles with a `GetWarnings()` entry naming it, and fails the parse with `KeyError: 'Contains'` when the group saves a record, as in TTP. A custom group function of the name runs instead.
- **Python TTP 0.10.1:** the same, without the warning: the template loads, and the parse fails when the group saves a record. A group that saves no record gives its results.
- **Why the parse, not the compile:** a custom group function given only to `Parse` (`ParseOptions.Functions`) can be written as an attribute, as TTP's `add_function` can be called after the template loads.
- **Test status:** `TestUnknownGroupAttributeKeyError`, `TestUnknownGroupAttributeCustomFunction` in `test/group_attrs_test.go`; `gottp-repros/issue298_*`.

### Unknown function names are compile warnings
- **gottp:** an unknown function name is a `GetWarnings()` entry when the template compiles, with TTP's "most similar" suggestions, and the function is skipped. An output's `format=` that names no formatter (`format="nosuch"`, `format="traverse"`) is a warning too, and the output's data goes through unformatted (#273). A custom output function of that name is used as the formatter, without the warning.
- **Python TTP 0.10.1:** logs the name (with its `guess` suggestions) when it meets it while parsing; for a format, it logs `output.run: unsupported formatter 'nosuch', use one of: [...]` when the output runs, and returns the data unformatted.

## Other open differences

These are tracked as issues in the "v0.3 TTP parity" milestone. The TTP-suite cases each one affects are listed in `test/ttpsuite/known_failures.json`.

- `lookup(template=...)` and `lookup(group=...)` are ignored, in the match and the group function (#306).
- The `ini` loader doesn't follow configparser: `[DEFAULT]` keys aren't added to every section, and `%(name)s` interpolation and continuation lines aren't read (#307).
- `ParserOptions` has no counterpart for `ttp()`'s `dynamic_path_key_to_int` (#385).
- A variable passed with `ttp(vars=...)` (or `add_vars` before `add_template`) whose value names a variable getter (`gethostname`) runs the getter in TTP; gottp keeps the name as text (#399).
- A custom variable getter added after `add_template` is not a getter for that template in TTP; in gottp it is (#400).
- The full list is the [v0.3 TTP parity milestone](https://github.com/roc-ops/gottp/milestone/3).
