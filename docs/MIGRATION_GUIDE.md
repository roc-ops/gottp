# Migration Guide

This guide covers five things:

- [Upgrading from v0.3.0 to v0.4.0](#upgrading-from-v030-to-v040).
- [Upgrading from v0.2.0 to v0.3.0](#upgrading-from-v020-to-v030).
- [Upgrading from v0.1.14 to v0.2.0](#upgrading-from-v0114-to-v020).
- [Upgrading to v0.1.14](#upgrading-to-v0114) from an earlier GoTTP release.
- [Migrating from Python TTP](#migrating-from-python-ttp) to GoTTP.

## Upgrading from v0.3.0 to v0.4.0

v0.4.0 adds parser libraries, the `gottp` command, MCP and the `parser`, `library`, `guard` and `yang` packages; none of that changes code written for v0.3.0. What can change is the results of existing templates: a match variable named after a TTP function now runs that function, a few more templates fail to compile where Python TTP fails to load them, a 0-byte input gives `[]`, and `yang=` validation now finds problems it used to miss. The root package's Go API only gains a field (`MatchMapping.TemplateLine`). Re-run your templates against known inputs and read `CompiledTemplate.GetWarnings()` before you upgrade; [CHANGELOG.md](../CHANGELOG.md#v040---2026-12-09) lists every change.

### Checklist

1. **Match variables named after a TTP function** ([#779](https://github.com/roc-ops/gottp/issues/779)). A variable named `chain`, `set`, `default`, `joinmatches`, `re`, `contains`, `contains_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `exclude`, `exclude_re`, `equal`, `notequal` or `sformat` now runs that function, as in Python TTP 0.10.1, and the compile warns for each. `{{ default }}` fills `"None"` where its line didn't match (and can make a record holding only that default); `{{ chain }}` no longer compiles; `{{ set }}` captures nothing; `{{ re }}` matches only the text `re`; `{{ contains }}` drops its line; `{{ equal }}`, `{{ notequal }}`, `{{ exclude }}`, `{{ sformat }}` and the `*_re` names fail the parse when their line matches. Rename the variable (`{{ default_route }}`, `{{ chain_name }}`) to keep a plain value. Search your templates for `{{ default`, `{{ chain` and the other names, or look for the warning.
2. **A line that captures one variable twice** fails the compile, as Python TTP fails the parse ([#781](https://github.com/roc-ops/gottp/issues/781)): `route {{ prefix }} via {{ hop }} or {{ hop }}` kept the last value. Give the second capture another name.
3. **A tag with the same attribute written twice** fails to load, as in Python TTP ([#782](https://github.com/roc-ops/gottp/issues/782)): `<group name="a*" name="b*">` kept the last value. Write the attribute once.
4. **Empty inputs.** A 0-byte `Default_Input` now parses to `[]`, not `[{}]`, and a start-line `default()` no longer makes a record of defaults for it ([#470](https://github.com/roc-ops/gottp/issues/470)). Code that checks for `[{}]` should check for `[]`. Only a 0-byte `Default_Input` changes: `"\n"`, blank lines or spaces, and an empty input under another name are still inputs and parse as before, as in TTP: `[{}]`, or a record of defaults when the template has them (`"\n"` with a start line `{{ x | _start_ | default("d") }}` in group `g` gives `[{"g": {"x": "d"}}]`).
5. **`geoip_lookup`** fails the parse when its line matches, with a compile warning, where it returned placeholder fields ([#427](https://github.com/roc-ops/gottp/issues/427)). Drop it, or supply your own match function named `geoip_lookup` in `CompileOptions.Functions`.
6. **Nested `chain()` and lines with `set()`.** A `chain()` naming a variable that holds another `chain()` now brings in that chain's functions (a cycle fails the compile); a line of text that captures a name and later sets it with `set()` no longer matches, as in TTP; a line with no text whose variables include a `set()` (with a repeated name, a `chain()`-brought `set()`, or `set()` then `default()`) gives group defaults and matches no input; the last of a variable's `set()` and `default()` calls gives its default, and with several `default()` calls the last one wins, where gottp took the first ([#588](https://github.com/roc-ops/gottp/issues/588), [#580](https://github.com/roc-ops/gottp/issues/580), [#565](https://github.com/roc-ops/gottp/issues/565)). `ParseStream` refuses a group with such a line. Check templates that use `chain()`, `set()` or more than one `default()` this way.
7. **Text-body tags.** A `</macro>`, `</doc>`, `</vars>`, `</lookup>`, `</input>` or `</output>` inside a comment, CDATA section or processing instruction no longer ends its tag ([#582](https://github.com/roc-ops/gottp/issues/582)); text after it that gottp read as template is now part of the body, as in TTP.
8. **`lookup`, `rlookup` and `gpvlookup` with `add_field` naming the variable itself** now give the looked-up value in that field, as TTP does, where gottp kept the original ([#561](https://github.com/roc-ops/gottp/issues/561)).
9. **`yang=` groups and `ParseWithValidation`.** Validation now checks the output as saved, everywhere the bound schema governs it (values a later group, a `**` merge or a lineless bound group put there; every entry of a keyed list and its keys; `min-elements`/`max-elements` once per list), makes values of the wrong shape errors where they were `valid: true` (a leaf holding a list, as `joinmatches` makes; a container or list holding a string or number; a list entry that isn't an object; a container holding a list, such as a group bound to a container that matched more than once without a `**` path to merge its records, [#682](https://github.com/roc-ops/gottp/issues/682)), checks `must` and leafrefs, reports an undecided `when` or `must` as a warning, and refuses an unprefixed `yang=` path that resolves in more than one module ([#634](https://github.com/roc-ops/gottp/issues/634), [#635](https://github.com/roc-ops/gottp/issues/635), [#652](https://github.com/roc-ops/gottp/issues/652), [#704](https://github.com/roc-ops/gottp/issues/704)–[#785](https://github.com/roc-ops/gottp/issues/785); see the CHANGELOG's [YANG validation](../CHANGELOG.md#yang-validation-yang-parsewithvalidation)). A result that was `Valid` may now have errors or warnings: re-run your `yang=` templates against known inputs, and add a module prefix (`yang="ifs:interfaces/interface"`) where an error says a path resolves in more than one module. For code that matches on messages: the missing-node message now names the path from the record (`'state/type'`, not `'type'`), and a bound child group without `name=` is named `<parent> (unnamed)`, not `[0]`. A group bound to a container that matches more than once needs a `**` path (or a list binding): bind the list its records are entries of, or merge them into one instance.
10. **Code that reads source maps.** `MatchMapping` has a new field, `TemplateLine` (the 1-based template line whose pattern matched, or 0 and left out of JSON when it can't be placed). A `{{ _headers_ }}` table's header row is now a match of its line, with no variables, where it was unmatched, and a line with no text and a `set()` variable is no longer listed as matching sample lines ([#431](https://github.com/roc-ops/gottp/issues/431), [#565](https://github.com/roc-ops/gottp/issues/565), [#620](https://github.com/roc-ops/gottp/issues/620)).
11. **Templates with a line that has no `{{ }}` variable** now get a compile warning (the line never matches, as in TTP; add `{{ _start_ }}` or remove it) ([#430](https://github.com/roc-ops/gottp/issues/430)). Parsing is unchanged; code that fails on any warning will see it.
12. **Output `validate_yangson` and deviations.** A model with a `deviation`, or a type with an `oc-ext:posix-pattern`, failed the parse; deviations now apply as yangson applies them, and the posix-pattern is ignored as in yangson, so such a parse may now return verdicts ([#634](https://github.com/roc-ops/gottp/issues/634)). A deviation gottp can't apply exactly as yangson does still fails with "gottp can't decide".
13. **Building from a clone.** `editor/gottp.wasm` is no longer committed: run `make -C editor build` ([#425](https://github.com/roc-ops/gottp/issues/425)). `cmd/gottp/go.mod` requires `github.com/roc-ops/gottp v0.4.0` with no `replace`, and a root `go.work` makes local builds use the working tree; this only matters if you build from a clone.

## Upgrading from v0.2.0 to v0.3.0

v0.3.0 makes more of Starlark macros follow Python, adds limits to each macro call, fixes macro behaviour where gottp differed from TTP, makes YANG validation evaluate `when` and `if-feature` and check list uniqueness and counts, and makes outputs and formatters follow TTP more closely. Templates whose macros print lists, dicts or floats, index or measure non-ASCII text, compare or print `type(x)`, use `is`, `**` or set literals, iterate `data`'s keys, use several JavaScript blocks, recurse more than 1,000 calls deep, return a non-text value from an input macro, or read `_ttp_["global_vars"]` across child templates can give different results, and so can `yang=` groups (see [YANG validation](#yang-validation)) and templates with `format="yaml"`, an output `deepdiff` or `include=`, a lookup's result that a macro edits, or an output function setting whose value isn't Python (see [Outputs and formatters](#outputs-and-formatters)); check those. Re-run templates with `macro=`, `yang=` or `<output>` against known inputs before you upgrade; [CHANGELOG.md](../CHANGELOG.md#v030---2026-11-30) lists every change.

It also evaluates Python expressions in function arguments, keeps Python TTP's dict key order in the outputs and macros that show a dict, and makes match variable functions follow Python TTP 0.10.1 for `ipaddress` values, for values and arguments that aren't strings, and for which arguments are template variables ([#324](https://github.com/roc-ops/gottp/issues/324), [#325](https://github.com/roc-ops/gottp/issues/325), [#326](https://github.com/roc-ops/gottp/issues/326), [#327](https://github.com/roc-ops/gottp/issues/327), [#328](https://github.com/roc-ops/gottp/issues/328), [#329](https://github.com/roc-ops/gottp/issues/329)). Most templates give the same results. A template whose functions TTP's Python code would raise on now fails the parse with TTP's exception, and a few calls give TTP's results where gottp gave others. Re-run your templates against known inputs, and read `CompiledTemplate.GetWarnings()`: a string argument that names a template variable but is now read as text gets a warning. [CHANGELOG.md](../CHANGELOG.md#v030---2026-11-30) lists every change.

Source maps change too: a `[` inside a result key is now escaped in `MatchMapping.ResultPath` (`Gi\[1]` is the key `Gi[1]`; `Gi[1]` is item 1 of `Gi`), and a match of a child template carries `MatchMapping.TemplateIndex`, the child's position, which tells apart two children of one name ([Source maps](#source-maps)).

### Checklist

1. **Functions after `to_int`, `to_float` or `to_list`.** A function written for text raises on an int, a float or a list, as in TTP: `to_int | contains("1")`, `to_int | isdigit`, `to_int | uptimeparse`, `to_int | item(0)`, `to_list | contains_re("x")`, `to_list | replaceall("a", "b")`. Put the text functions before the conversion (`isdigit | to_int`), or convert back with `to_str` first ([Values that aren't strings](#values-that-arent-strings)).
2. **Functions after `to_ip` and `to_net`.** They now get an `ipaddress` object: its attributes work (`to_ip | network | to_str`), and a function written for text raises on it (`to_ip | contains("10")`). Put `to_str` after `to_ip` to work on the text ([`ipaddress` objects](#ipaddress-objects)).
3. **String arguments that name a template variable.** Only the functions TTP reads them for (`contains`, `contains_re`, `exclude`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `equal`, `notequal`, `sformat`) and gottp's `greaterthan`, `lessthan` and lookup table names still read the variable. Check the compile warnings ([Template variables as arguments](#template-variables-as-arguments)).
4. **`rlookup` and `gpvlookup`.** They now do what TTP's do, which is not what gottp's did ([`rlookup` and `gpvlookup`](#rlookup-and-gpvlookup)).
5. **Arguments that aren't strings, and tuples.** `exclude(1)`, `contains(None)`, `sformat(1)`, `item("x")`, `resub(1, "X")` fail the parse, as in TTP, and a list or dict argument to `equal`, `contains` and the other functions that read a variable, or a tuple holding one, fails the compile, as TTP's template load does ([#373](https://github.com/roc-ops/gottp/issues/373)). A tuple argument is a tuple: `startswith_re(("a",))` and the other `_re` functions build their regex from the tuple's Python text (`^('a',)`), as TTP does, so they no longer match as the list's text did ([#412](https://github.com/roc-ops/gottp/issues/412)). Quote the argument, or pass a string.
6. **`set()` and `default()`.** On a line of its own, `set()` needs a positional value: `{{ f | set("x") }}`, not `set(value="x")`, which fails the compile. On a line of text, the functions after `set()` now run on its value (`record`, `let` and filters too, also on a `set()` after a capture). On a line whose only variables are `set()` variables, a function before `set()` that changes the line's text, or a second `set()`, now drops the line, and a regex there (`ROW`, `_line_`, `DIGIT`) no longer does ([#394](https://github.com/roc-ops/gottp/issues/394)). Trailing `default()` columns, and `default()` columns with a regex of their own, split as TTP's regex does where it matches ([#395](https://github.com/roc-ops/gottp/issues/395)). See [`set()`, `chain()` and trailing `default()`](#set-chain-and-trailing-default).
7. **`mac_eui`, `resub` back-references and named `<vars>` that load nothing.** `mac_eui` no longer strips the value ([#394](https://github.com/roc-ops/gottp/issues/394)); a `resub` replacement naming a group that can match empty inside a greedy unbounded repetition that can match empty fails ([#337](https://github.com/roc-ops/gottp/issues/337)); and a named `<vars>` that loads no variables no longer adds an empty dict to the results, and one whose body loads `None` (an empty body) fails the compile ([#393](https://github.com/roc-ops/gottp/issues/393), [#403](https://github.com/roc-ops/gottp/issues/403)).
8. **Code that reads source map ResultPaths.** Unescape `\[` as you unescape `\.`; only unescaped `[n]`s at a segment's end are indices, and a segment can have more than one (`a[0][1]`, a list in a list). To find a child template's item of the results, use `MatchMapping.TemplateIndex`, not a lookup of `Template` in `TemplateNames` ([Source maps](#source-maps)).
9. **Custom group functions that read `key=value` from `args`.** Keyword arguments now arrive in `kwargs` as Python values (`kwargs["upper"] == true`), and `args` holds only the positional ones ([Custom group functions](#custom-group-functions)).
10. **Group `set` keys and `<extend macro=...>`.** A group `set` whose key is `None` or a bool now saves it as `"null"`, `"true"` or `"false"` (it was `"None"`, `"True"`), as Python's `json.dumps` writes it; a key whose text the record already has from another key fails the parse, and a tuple key fails the compile ([#322](https://github.com/roc-ops/gottp/issues/322)). An `<extend macro=...>` naming a Go macro from `CompileOptions.Functions.Macro` or `AddFunction` fails the compile, where the macro was skipped silently; write it in the template's `<macro>` tag ([#295](https://github.com/roc-ops/gottp/issues/295)).
11. **`lookup(template=...)` and `lookup(group=...)`.** They now look values up in parse results, as in TTP, where gottp ignored them: records gain the fields they add, and a `template=` naming a template parsed later (or the template itself, before its first input is done) fails the parse with `IndexError`. `ParseStream` refuses a group whose match variable uses them ([#306](https://github.com/roc-ops/gottp/issues/306)).
12. **`ini` data.** `<vars load="ini">`, `<lookup load="ini">` and `ini` `<output>` and `<input>` bodies are read by configparser's rules: `[DEFAULT]`, `%(name)s` and indented lines change values, and a key before any section or a section written twice drops data, with a warning. A `%` in a value must be written `%%` ([`ini` data and bytes in `<vars>`](#ini-data-and-bytes-in-vars)).
13. **Bytes in `<vars>`.** A `b"..."` value, or a `yaml` `!!binary` one, fails the compile; write a str.
14. **Saved compiled templates.** Recompile from the text every template saved by v0.2.0 or earlier that has an `ini` `<vars>`, `<lookup>`, `<output>` or `<input>`, or a bytes value in `<vars>` or `<lookup>`: the saved values are the old loaders', and the text, which the new ones would read, isn't saved. Loading one fails when its `ini` data shows the difference (a `[DEFAULT]` section, a `%`, a key outside any section) and warns otherwise (an unnamed `<vars load="ini">` can't be told apart, so it isn't flagged). Recompile too the templates whose `resuball` or `replaceall` reads a `<vars>` dict, or whose `rlookup` or `gpvlookup` reads a `<lookup>` table: a template saved by v0.2.0 doesn't record the written order, so a result the order would change fails the parse, and its other dicts' copies in the results have their keys sorted until it is recompiled ([#414](https://github.com/roc-ops/gottp/issues/414)). A template with a tuple in `<vars>` reads it as a list until it is recompiled ([#355](https://github.com/roc-ops/gottp/issues/355)). Saved templates with large `<vars>` dicts or `<lookup>` tables are larger, as every dict's written order is saved.
15. **`sformat` format strings.** The match and group `sformat` are Python's `str.format`: a field other than `{}` (`{0}`, `{:>5}`, `{x:,}`) is now formatted, `{{`/`}}` are braces, a match `sformat` with a named field keeps the value, a group `sformat` whose fields the record and template variables lack adds no field, and a format Python raises on fails the parse ([Outputs and formatters](#outputs-and-formatters), [#316](https://github.com/roc-ops/gottp/issues/316), [#371](https://github.com/roc-ops/gottp/issues/371)).
16. **Code or tools that read the text of outputs.** Python's `str()` of the results (`returner="terminal"` or `"file"` without a format, csv and tabulate cells holding a dict or list) quotes and escapes strings as Python's `repr()` does, and `returner=""` returns the results unformatted ([#265](https://github.com/roc-ops/gottp/issues/265)). In `jinja2`, `csv`, `tabulate` and `table` outputs, that `str()` text and syslog messages, a dict's keys now come in the order Python TTP's results add them, where they were sorted: `interface {{ interface }}` then ` ip address {{ ip }} {{ mask }}` prints `{'ip': ..., 'mask': ..., 'interface': ...}`. `dict_to_list` and `key=` rows follow it too, and `deepdiff` lists added and removed keys in it. `json`, `yaml` and `pprint` still sort keys, as TTP's do ([Outputs and formatters](#outputs-and-formatters), [#414](https://github.com/roc-ops/gottp/issues/414)).
17. **Variables that name a variable getter.** A variable from `ParserOptions.Vars`, `AddVars` before `AddTemplate` or `CompileOptions.Vars` whose value names a getter (`gethostname`, a custom `"variable"` function) now runs the getter, as TTP's `ttp(vars=...)` does; `AddVars` after `AddTemplate` no longer turns off a template's getter of the same name (its value is used only when the getter finds nothing); and with `PythonParser` a custom getter added after `AddTemplate` is not a getter for that template. Add custom getters before the templates that use them, and pass a getter's name as a variable only to run it ([#399](https://github.com/roc-ops/gottp/issues/399), [#400](https://github.com/roc-ops/gottp/issues/400)).
18. **Group macros that iterate `data` or edit a shared dict.** In Starlark and JavaScript macros alike, `data`'s keys (`data.keys()`, `for k in data`, `str(data)`, `Object.keys(data)`) are now in Python TTP's order, where they were sorted: check a macro that builds a list, a key or text from them. An edit of a lookup's result or a template variable's dict now reaches every record of the parse that holds it, as in TTP; copy it first (`dict(d["x"])`, `d.x = Object.assign({}, d.x)`) to change one record only ([Macros](#macros), [#409](https://github.com/roc-ops/gottp/issues/409)).
19. **Starlark macros that build text or test types.** `str()`, `repr()`, `%`, `str.format` and `print()` write Python's text (`['a', 1]`, `'a'`, `1000000.0`), `len()` and indexing count characters, not bytes, `type(x)` is a type object (`<class 'str'>`), recursion stops at about 1,000 calls, an input macro must return text, `True`/`False`/`None`, and every JavaScript block's functions now run. A `<macro language="python">` block's macros fail the parse with `ErrPythonMacro`: leave `language` off ([Macros](#macros), [Removed](#removed)).
20. **Macro blocks with newer Python syntax.** A block with chained comparisons, chained assignment, unpacking, `del` (of a key, a name or a slice), `assert`, a loop's `else`, starred loop targets (`for a, *b in rows`, `[a, *b] = x`) or the walrus operator (`:=`) now loads and its macros run, with Python's semantics, where it was skipped with a compile warning (so its macros were not found and the data was kept). Any use of a name after its `del`, and `del` of a name with no value, fails the parse with Python's error. A starred target inside a target in brackets (`a, (b, *c) = x`), a walrus Python rejects, and a walrus in a generator expression whose name is used outside it (`any((m := x) for x in y)`, then `m`) fail the compile: unpack the inner item in a statement of its own, or write a list comprehension or a loop ([Macros](#macros), [#407](https://github.com/roc-ops/gottp/issues/407)).
21. **Starlark macros that mix a bool with an int.** `1 == True`, `True in [1]`, `{1: "a"}[True]`, `{1: "a", True: "b"}`, `{1} | {True}`, `{1: "a"} | {True: "b"}`, `True < 2` and `sorted([True, 0])` now give Python's answers (`True`, `True`, `"a"`, one key, `{1}`, `{1: 'b'}`, `True`, `[0, True]`), where they were `False`, `False`, a missing key, two keys or an error; check a macro that mixes the two on purpose. A dict display with a repeated key (`{"a": 1, "a": 2}`) now keeps the last value, where it failed, and `s |= t` (`-=`, `&=`, `^=`) on a set and `d |= e` on a dict change it in place, as in Python, so another name for it sees the change. `True + 1`, `-True`, `x - 1` and `x < 2` with a bool `x` still fail the parse; write `int(b)` ([#416](https://github.com/roc-ops/gottp/issues/416)).
22. **Long parses with `Sandbox`.** A parse of a `Sandbox` template now fails after 30 seconds of its own time (a `ParseStream` callback's time doesn't count); set `MacroLimits.ParseTimeout` (or -1) for longer ones, and pass `ParseOptions.Context` to cancel a parse yourself. The limit is checked between records, so a parse can run past it by as long as matching a group's lines against the input takes ([Macros](#macros)).
23. **`format="n2g"` outputs.** They now return the yEd GraphML text, as Python TTP's n2g formatter does, where the parse failed. `module="drawio"`, `algo`, SVG nodes (`pic`) and N2G methods other than `from_list` and `from_dict` still fail the parse, with a compile warning ([#277](https://github.com/roc-ops/gottp/issues/277)).
24. **Tuples in `<vars>`: Cerberus schemas and macros.** A tuple in a python `<vars>` tag is now a tuple to Cerberus: an `errors=` message that prints it changes from `['string', 'integer']` to `('string', 'integer')`, and a schema with a tuple where Cerberus wants a hashable value (`'rename': ('a', 'b')`) now compiles, where it failed with a `SchemaError`; check code that matches those messages. A Starlark macro's `_ttp_["vars"]` now holds it as a tuple too: `str()` of it prints `('a', 'b')` and `isinstance(x, tuple)` is `True`. Elsewhere it is still a list ([Tuples are lists](../test/comparison/KNOWN_DIFFERENCES.md)). ([#355](https://github.com/roc-ops/gottp/issues/355)).
25. **Arguments that are Python expressions.** `set(1+2)`, `sformat("a"+"b")`, `x.upper()`, `f"{x}"`, `*[...]` and `**{...}` are now evaluated as Python TTP evaluates them, where gottp passed their text; `format_attributes` and output settings take them too. An expression Python fails on (`1/0`, `1 in 2`, `-x`, `x - 1`) or one gottp doesn't evaluate (a lambda, a comprehension, a set, `re`) fails the compile, and so does a `format_attributes` Python fails on, whatever the output's format. Look in `GetWarnings()` of the old release for "is a Python expression, not a literal": each such argument now has its Python value or fails ([Python expressions in arguments](#python-expressions-in-arguments)).
26. **`yang=` groups with `when`, `bits`, or `YANGModules.Features`.** More `when` conditions are decided (predicates, `|`, arithmetic, axes and all of yangson's functions), so a node may now be required or its data rejected where the condition was unknown; a `bits` value that names an unknown bit is an error; and with `YANGModules.Features` set, an enum, bit or identity under an unsupported feature is an error, and a listed feature whose own `if-feature` is false is unsupported, with a warning ([YANG validation](#yang-validation), [#359](https://github.com/roc-ops/gottp/issues/359), [#360](https://github.com/roc-ops/gottp/issues/360)).
27. **`yang=` groups whose list has `min-elements` or `max-elements`.** The entries of each instance of the list a `yang=` path names are now counted in the final results, and a count beyond the limits can be an error, where it was a warning about the group's records: a group that was `Valid` can fail with `List 'interface' has 3 entries in the results at 'interfaces.interface' of input 'in', more than its max-elements 2`. Too many is an error when every record at the place comes from groups whose `yang=` names the list; too few only when, besides, that place holds the whole list (one static path for every group naming the list, records that matched input). The records of a path with a dynamic segment before its last one (`{{ host }}.interfaces`), which weren't checked, can be too many. Otherwise, and where the entries can't be counted, it stays a warning that says why ([YANG validation](#yang-validation), [#343](https://github.com/roc-ops/gottp/issues/343)).
28. **Named `python` `<vars>` with a syntax error or Python code, and `<vars load="text">`.** A named tag whose body has a syntax error gottp finds (a bracket left open or closed wrongly, a string never closed, a line indented where no block starts) fails the compile with TTP's `AttributeError`. A named tag with lines that aren't `name = value` or values that aren't literals fails the compile unless running the body as Python code gives what gottp reads (`pass`, `if x:` with a true `x` still load); TTP runs the code, so its variables can differ (`x += 1`, `x = 1; y = 2`). Any `load="text"` tag with a body fails with TTP's `ValueError`. An unnamed `python` tag with such a syntax error, an indented body included, loads nothing (with a warning), as in TTP, where gottp loaded the lines it could read. Fix the body (`name = value` lines at the left margin), or drop `load="text"` ([#413](https://github.com/roc-ops/gottp/issues/413)).
29. **Code that wants the results' key order from the Go API.** Pass `ParseOptions{KeyOrder: gottp.NewKeyOrder()}` and read `KeyOrder.Keys(m)`, or `ParseResult.KeyOrder` (set when the template has outputs or macros, or functions whose results depend on the order, such as `to_str` of a lookup's dict or a group's `sformat` or `expand`), or `PythonParser.KeyOrder()`. A parse of any other template records no order unless asked, so it costs nothing ([#414](https://github.com/roc-ops/gottp/issues/414)).
30. **Outputs after a `table`, `csv`, `tabulate` or `excel` output with `key=`.** The key column is now added to the results' dicts themselves, as in TTP, so a later output, and the results, have it (`{'name': 'a', 'vid': '100'}` after `path="vlans" key="vid"`); a dict key of that name takes the dict's key as its value ([Outputs and formatters](#outputs-and-formatters), [#414](https://github.com/roc-ops/gottp/issues/414)).

### Macros

- **`str()`, `repr()`, `%` and `str.format` write Python's text** ([#332](https://github.com/roc-ops/gottp/issues/332)). A macro that builds a key, a description or a field from `str()` of a list or dict, `repr()` of a string, `"%s" % [...]` or `"{}".format({...})` now gives Python's quotes (`['a', 1]`, `{'k': 'v'}`, `'a'`), where it gave Starlark's (`["a", 1]`, `{"k": "v"}`, `"a"`); a set is `{1, 2}` or `set()`, not `set([1, 2])`; and a float is Python's `repr` (`1000000.0`, `1e+16`), where Starlark wrote `1e+06` from 1e6 up. Code downstream that matches the old text needs updating. `%` widths and flags (`"%-10s"`, `"%05.1f"`) and format specs (`"{:>8}"`) now work, where they failed the parse.
- **`len()`, indexing and slicing count a string's characters** ([#341](https://github.com/roc-ops/gottp/issues/341)). For text with non-ASCII characters (`"Café"`, `"—"`, a `\N{BULLET}`), `len(s)`, `s[i]`, `s[:n]`, `s[::-1]` and the offsets of `find`, `rfind`, `index`, `rindex`, `count`, `startswith` and `endswith` are Python's, where they counted UTF-8 bytes (so `len("é")` was 2 and `s[:3]` could cut a character in half). ASCII text is unchanged.
- **`type(x) == str` is `True` for a string** ([#341](https://github.com/roc-ops/gottp/issues/341)), as for `int`, `float`, `bool`, `list`, `tuple`, `dict`, `set` and `bytes`, with `!=`, `in` and `not in`. It was always `False`, so the other branch ran. `type(x) == "dict"`, Starlark's way, still works.
- **`type(x)` is a type object** ([#367](https://github.com/roc-ops/gottp/issues/367)). `str(type(x))` is `<class 'str'>` and `type(x).__name__` is `'str'`, as in Python, where `type(x)` was the string `"string"`. The type built-ins (`str`, `int`, `dict`, ...) are the same type objects, so `{int: "i"}[type(1)]`, `str in [type(1), type("a")]` and `[type(x) for x in v] == [int, str]` now work, and `str(int)` is `<class 'int'>`. `type(x) == "dict"` and `type(x) in ("int", "float")` still work, because gottp rewrites a comparison written with `type(...)`. What no longer works: keeping `t = type(x)` and later comparing `t == "dict"` (it is `False`, as in Python), looking `type(x)` up in a dict keyed by names (`{"dict": f}[type(x)]`), or adding it to a string. `hash(type(x))` fails, as Starlark's `hash()` takes only strings. Compare with the type itself (`type(x) == dict`) or use `isinstance`.
- **Blocks that use `is`, `is not`, `**` or set literals now load** ([#364](https://github.com/roc-ops/gottp/issues/364)). Such a block was skipped with a compile warning (check `GetWarnings()` for "got is", "got '**'" or, for a set literal, "got ',', want ':'"), so its macros were not found and every record went through unchanged. Now the macros run, so results change for those templates: re-run them. `is` is identity for lists and dicts (`[1] is [1]` is `False`) and same type and `==` for strings and numbers. `is` with a str, bytes or number literal (`s is "Gi1/0"`) and `d[f()] **= x` still fail the compile, with a clearer warning: write `==`, and assign the key to a variable first.
- **Blocks with `for ... else`, `del name`, starred loop targets and `:=` now load** ([#407](https://github.com/roc-ops/gottp/issues/407)). The walrus binds its name as Python 3.12 does: in the function or block it is in, also from inside a comprehension (`[y for x in d if (y := f(x))]` leaves `y` set), only when the operand that holds it runs. A walrus in a generator expression fails the compile when its name is used outside the generator, as gottp computes the generator as a list and the name would be left bound to another item.
- **A Starlark group macro's `data` has its keys in TTP's order** ([#365](https://github.com/roc-ops/gottp/issues/365), [#376](https://github.com/roc-ops/gottp/issues/376)). They were in a random order, different each parse. Now they are the order TTP's record adds the values: the start line's variables, a later line's new keys before the earlier ones (`interface {{ intf }}` then ` switchport vlan {{ vlan }}` gives `vlan`, `intf`), a `joinmatches` line's after, a match function's fields right after their variable, a line after a child group's at the end, then the defaults where the template defines them, then the keys group functions add, in the order of the functions. A child group's key and the keys of nested dicts have the order TTP's results gave them ([#410](https://github.com/roc-ops/gottp/issues/410)), and a JavaScript macro's `Object.keys(data)` gives the same order, integer-like keys first ([#409](https://github.com/roc-ops/gottp/issues/409)).
- **A Starlark group macro's edit of a shared dict reaches every record** ([#383](https://github.com/roc-ops/gottp/issues/383)). A lookup's result (`lookup(add_field=...)`) or a template variable's dict added with `set` is one dict, as in TTP, so a macro that appends `!` to it on two records gives `one!!` in both, where each got `one!`. To change one record only, copy the dict first: `d["x"] = dict(d["x"])`. A JavaScript macro's edit reaches every record too ([#409](https://github.com/roc-ops/gottp/issues/409)). With `ParseStream`, a record already emitted doesn't see a later record's edit.
- **Blocks with chained comparisons, chained assignment, unpacking, `del x[k]` or `assert` now load** ([#377](https://github.com/roc-ops/gottp/issues/377)). They were skipped with a compile warning, so their macros were not found and the data was kept. Each operand of `0 < len(x) < 5` and the value of `d["k"] = n = 0` are evaluated once, in Python's order. A chained assignment whose target needs a rewrite of its own (`d[2 ** 2] = n = 0`) fails the compile, saying how to write it. `for ... else`, `:=` and `del name` still don't compile.
- **A macro whose result holds itself fails the parse** with `ErrMacroCyclicResult` ([#396](https://github.com/roc-ops/gottp/issues/396)), where the process crashed.
- **Parse-wide limits** ([#363](https://github.com/roc-ops/gottp/issues/363)): `ParseOptions.Context` cancels a parse, `MacroLimits.ParseSteps` bounds the Starlark steps of all a parse's macros, and `MacroLimits.ParseTimeout` the whole parse; with `Sandbox` it is 30 s by default. The errors match `ErrMacroLimit`, and the context's error. No limit bounds memory: run untrusted templates in a process with an OS memory limit.
- **Every JavaScript block's functions exist** ([#366](https://github.com/roc-ops/gottp/issues/366)). With two `<macro language="js">` blocks, the first block's macros were not found (data kept); they run now. Two blocks that both declare the same top-level `let` or `const` now make the second block fail to load: rename one or use `var`.
- **`print()` writes Python's text** and **`s %= args` formats as Python's `%`** ([#367](https://github.com/roc-ops/gottp/issues/367)). Log scrapers that matched Starlark's `["a"]` need `['a']`. `d[f()] %= x` fails the compile; assign the key to a variable first.
- **Recursion stops at about 1,000 calls**, Python's limit, with `RecursionError` ([#330](https://github.com/roc-ops/gottp/issues/330)). It stopped at 100,000. A macro that recursed deeper fails the parse; raise the limit with `MacroLimits{MaxDepth: n}`, or `-1` for none.
- **Templates compiled with `Sandbox` limit each macro call** to 100,000,000 Starlark steps and 2 seconds, and fail the parse with an error matching `ErrMacroLimit` past either ([#330](https://github.com/roc-ops/gottp/issues/330)). Without `Sandbox` there is no step or time limit unless you set `CompileOptions.MacroLimits` or `ParseOptions.MacroLimits` (see [Macro Limits](source/Macro%20Tag/Macro%20Tag.rst)).
- **An input macro must return the text, `True`, `False` or `None`** ([#340](https://github.com/roc-ops/gottp/issues/340)). One that returns a tuple (`return data, True`), a list, a number, a dict or bytes fails the parse with TTP's exception (`TypeError: expected string or bytes-like object, got 'tuple'`). gottp used to parse the value's text, which gave wrong results.
- **Child templates share `_ttp_["global_vars"]`** ([#339](https://github.com/roc-ops/gottp/issues/339)). A value one child `<template>` saves with `record()` or `count(globvar=)` is seen by the later children's macros and functions, as in TTP. A later child that read a variable of that name and got nothing now gets the value.
- **A group macro's `[{"a": 1, "b": 2}]` as a path's first record saves `{"a": "b"}`**, as Python's `dict.update` reads a dict as its keys ([#193](https://github.com/roc-ops/gottp/issues/193)). It failed the parse.
- **A JavaScript macro's `_ttp_` holds data** ([#331](https://github.com/roc-ops/gottp/issues/331)): `vars`, `global_vars`, `macro` and `python_major_version`, read-only, as a Starlark macro's. A JavaScript macro that read `_ttp_["vars"]` failed; one that wrote to `_ttp_` now throws a `TypeError`, which fails the parse. A JavaScript call's depth is limited to 1,000 too.

### YANG validation

YANG validation (`ParseWithValidation` with `yang=` groups) now evaluates `when`, can evaluate `if-feature`, and checks the uniqueness of list keys and `unique` and the entry counts of the list a `yang=` path names. See [YANG Validation](source/YANG%20Validation.rst).

New errors, which can turn a group's `Valid` from true to false:

- **A node under a `when` that evaluates to true is required like any other.** Its mandatory leaves, mandatory choices and `min-elements` now apply: `Required field 'speed' is missing in item 1` for an interface whose `type` makes `when "derived-from-or-self(../type, 'ianaift:ethernetCsmacd')"` true. Before, a node under any `when` was never required. A `when` gottp can't evaluate, including one that tests a node the record doesn't hold, still leaves the node unrequired.
- **Data under a `when` that evaluates to false is an error:** `Field 'ethernet' is present, but its condition (when "...") is false in item 0`.
- **With `YANGStrictListKeys`, a repeated key or `unique` value in a list inside a record is an error:** `List 'unit' entry 2 repeats the key (id) of entry 0: id="0" in item 0`. Without it, it is a warning.
- **With `YANGModules.Features` set**, which is new, data under an `if-feature` whose feature it doesn't list is an error, and the mandatory nodes and `min-elements` under a listed feature apply. Without it (nil), `if-feature` is not evaluated, as before. Note that an empty list is not nil: `Features: []string{}` evaluates every `if-feature` and supports no feature, so all data under one is an error. A name no loaded module defines is ignored, with a warning.

- **More `when` conditions are decided** ([#359](https://github.com/roc-ops/gottp/issues/359)): gottp now parses every XPath expression yangson parses (predicates, `|`, arithmetic, axes, `re-match()`, `deref()`, `enum-value()` and the other functions), and compares decimal64, bits and binary values in their canonical form, so a `when` that was unknown (never required, never false) can now require a node or reject its data.
- **With `YANGModules.Features` set, an enum, bit or identity under an unsupported feature is an invalid value** ([#360](https://github.com/roc-ops/gottp/issues/360)), as is an identity derived from the base through one.
- **A `bits` value is checked**: each name must be one of the type's bits, where any value passed.
- **Too many or too few entries in an instance of the list a `yang=` path names is an error** ([#343](https://github.com/roc-ops/gottp/issues/343)): `List 'interface' has 3 entries in the results at 'interfaces.interface' of input 'in', more than its max-elements 2`. The entries are counted in the final results, at each place a top group saved records, so a `**` path's merged records are one entry, a filtered record isn't counted, and other groups' records at the place are. Too few is an error only where the place holds the whole list; where it may not (the list split across paths, a dynamic segment, a child group naming the list too, a group without `yang=` saving there, a `default=` record), it is a warning that says why. Where they can't be counted (the place holds itemized values or a macro's non-dict result, the path has a `_` segment, or it is `_anonymous_`), the group's own records there are compared, as a warning that says why.

New warnings, which leave `Valid` as it is:

- a repeated key or `unique` value in a list inside a record (without `YANGStrictListKeys`), or among a group's records (with or without it);
- more records than the `max-elements` of the list the `yang=` path names, or fewer (but some) than its `min-elements`, where the entries in the results can't be counted (see above), and for a child group's records;
- a feature `YANGModules.Features` names whose own `if-feature` is false: it is not supported ([#360](https://github.com/roc-ops/gottp/issues/360)).

The repeats among a group's records aren't checked for a group with a dynamic path, nor the entry counts for one whose path ends in a dynamic segment; neither is checked for a group whose path names a list under another list: their records are normally entries of several list instances.

### Values that aren't strings

TTP's match functions are written for a `str` value and `str` arguments; on another type Python raises, and TTP's parse fails. gottp formatted the value or the argument as text and went on; now it does what Python does ([#326](https://github.com/roc-ops/gottp/issues/326)):

- **Raises:** `contains`, `exclude`, `contains_re`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `isdigit`, `notdigit`, `uptimeparse`, `truncate`, `replaceall`, `resub`, `resuball`, `unrange` and `item` on an int or a float (`TypeError` or `AttributeError`), and the regex ones and `isdigit`, `replaceall`, `uptimeparse` on a list. `{{ mtu | to_int | isdigit }}` fails with `AttributeError: 'int' object has no attribute 'strip'`: write `{{ mtu | isdigit | to_int }}`.
- **Lookups and `count`:** a table name that isn't a string raises (`lookup(1)`, `rlookup(None)`: `AttributeError: 'int' object has no attribute 'split'`), as does `lookup` of a list or dict value (`to_list | lookup("t")`) and `count` of a list or dict name (`count([1])`): `TypeError: unhashable type`.
- **Keeps the value:** `append`, `prepend` and `join` on an int (`to_int | append("x")` stays the int `3`), `cidr_match` on an int, `to_cidr` on a value it can't read.
- **Python's result:** `to_list | append(1)` adds the int, `to_float | to_str` is `"3.0"`, `to_list | to_str` is `"['3']"`, `to_list | to_list` nests the list, `to_list | contains("x")` tests list membership, `item(1.5)` is `item(1)`, `to_cidr` sums the 1 bits of each `.`-separated part (`"3"` is `2`; `"10.0.0.0/24"` is kept, where gottp gave `24`).
- **Arguments:** an int, `None`, list or dict argument raises where Python does: `exclude(1)` (`TypeError: 'in <string>' requires string as left operand, not int`), `contains_re(1)` and `resub(1, "X")` (`first argument must be string or compiled pattern`), `sformat(1)` (`AttributeError`), `item("x")` (`ValueError`), `item(None)`, `resub("a", 1)`, `replaceall(1)`, `unrange("-", 1)`, `to_list | join(1)`, and a list or dict argument of a function that reads a variable (`equal([1])`: `TypeError: unhashable type: 'list'`).

`unrange` also follows TTP on text: an item before the range character that `int()` can't read raises `ValueError` (`unrange("-", ",")` on `abc-def`), and items keep their spaces (`1, 3-5` gives `1, 3,4,5`). `item` keeps a dict, and reads a string by character.

### `ipaddress` objects

`to_ip` and `to_net` return Python's `ipaddress` objects, as TTP does ([#324](https://github.com/roc-ops/gottp/issues/324), [#325](https://github.com/roc-ops/gottp/issues/325)):

- **Attributes work.** `{{ ip | PHRASE | to_ip | network | to_str }}`, `{{ ip | to_ip | version }}`, `{{ ip | PHRASE | to_ip | with_netmask }}`, `{{ net | to_net | broadcast_address | to_str }}`, `{{ net | to_net | num_addresses }}`. A `True`/`False` attribute filters: `{{ ip | to_ip | is_private }}` keeps private addresses only. These names used to be skipped with a warning, keeping the text.
- **Text functions raise.** `to_ip | contains("10")`, `to_ip | isdigit`, `to_ip | resub(...)`, `to_ip | greaterthan("5")` and `to_net | lessthan("5")` fail the parse with TTP's exception (`greaterthan` and `lessthan` dropped the match). `ip_info` of an IPv6 address with a scope id (`fe80::1%eth0`) raises Python's `AddressValueError`, as reading its `exploded` does. Write `to_ip | to_str | contains("10")`.
- **The results hold text.** Once the variable's functions are done, the object is kept as its text, `10.0.0.1/24`, as before. So `to_ip` at the end of a chain gives the same results, and group functions, macros and outputs see the text.
- **gottp extensions keep working:** `is_ip`, `equal`, `notequal`, the lookups, `record` and `macro` read the object as its text, as they did, where TTP's reading drops the match or finds nothing.
- **`to_net` and `cidr_match` raise on what isn't a network.** `to_net` of `abc` or of `10.0.0.1/8` (host bits set) and `cidr_match("abc")` or `cidr_match("10.0.0.1/8")` fail with TTP's `ValueError`. Use `to_ip | network` for an interface's network, and `cidr_match("10.0.0.0/8")`.
- **`cidr_match` checks networks.** IPv6 values and prefixes are checked, and a value with its own mask matches when its network overlaps the prefix.

### Template variables as arguments

TTP reads a string argument of a match function as a template variable only for `contains`, `contains_re`, `exclude`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `equal`, `notequal` and `sformat`; `append`, `prepend`, `cidr_match`, `resub`, `resuball`, `replaceall` and `set` look their argument up themselves. gottp read every string argument as a variable; now it follows TTP ([#327](https://github.com/roc-ops/gottp/issues/327)). With

```
<vars>
V = "-"
N = "1"
</vars>
```

- `unrange(V, ",")` uses the text `V` as the range character (so `1-3` stays `1-3`), `join(V)` joins with `V`, `item(N)` fails with `ValueError: invalid literal for int() with base 10: 'N'`, `to_ip(T)` doesn't read `T`'s `"ipv4"`, `uptimeparse(F)` and `raise(M)` use the text. Write the value itself: `unrange("-", ",")`.
- `replaceall("X", V)` replaces nothing when `V` is a string variable (only a list or dict variable is used), and `replaceall(V, "a")` replaces `a` with the text `V`.
- `replaceall(D)` with a dict variable `D` replaces in the order `D` is written, as TTP does ([#369](https://github.com/roc-ops/gottp/issues/369)): `D = {"Te": ["TenGigabitEthernet"], "Gi": ["GigabitEthernet"]}` gives `Te1/1` for `TenGigabitEthernet1/1`; gottp ran the replacements in a random order. For a dict passed to `Parse` (or `AddVars`), whose order gottp doesn't know, a result the order would change fails the parse: write the dict in the template's `<vars>`.
- `contains(L)` with a list variable `L` fails the parse: TTP searches for the list itself.

The compiler warns for each argument that names a variable but is read as text (`GetWarnings()`: "... names a template variable, but Python TTP's unrange reads it as the text ..."). As a gottp extension, `greaterthan`, `lessthan` and the table name of `lookup`, `rlookup` and `gpvlookup` still read the variable, since TTP's reading drops every match or finds no table.

### `rlookup` and `gpvlookup`

Both are ports of TTP's now ([#328](https://github.com/roc-ops/gottp/issues/328)):

- `rlookup("table")` gives the **value** of the first key of the table found in the match (a substring of it); gottp gave the key, and also matched keys as globs. `add_field="f"` adds the value as `f`. A key whose value is `None` counts as no match.
- `gpvlookup("table")` reads the table as keys to **lists of glob patterns** and gives the **list** of the first key with a pattern that matches: `["Core"]`. `multimatch=True` gives every matching key, `record="name"` saves the list in that template variable, `add_field` adds it as a field. gottp read a second positional argument as a glob of the table's keys and returned a key's value.
- TTP takes the keys in the order the table is written, and so does gottp for a table written in a `<lookup>` tag: its top level (`rlookup("aux")`), a dict inside it (`gpvlookup("domains.networks")`), an `ini` section or a `csv` row ([#370](https://github.com/roc-ops/gottp/issues/370)). For a `ParseOptions.Lookups` table, whose order gottp doesn't know, more than one matching key that would change the result fails the parse: write the table in a `<lookup>` tag.

### `ini` data and bytes in `<vars>`

The `ini` loader now follows Python's configparser, as TTP's `load_ini` uses it ([#307](https://github.com/roc-ops/gottp/issues/307)). With

```
<vars name="v" load="ini">
[DEFAULT]
site = lab
[a]
x = %(site)s-1
y = one
  two
</vars>
```

`v` is `{"DEFAULT": {"site": "lab"}, "a": {"site": "lab", "x": "lab-1", "y": "one\ntwo"}}`; gottp gave `{"DEFAULT": {"site": "lab"}, "a": {"x": "%(site)s-1", "y": "one"}}`.

- `[DEFAULT]` options are in every section, and `%(name)s` is replaced. A literal `%` must be written `%%`: a bare `%` or a `%(name)s` naming no option fails the compile, as TTP raises when it loads the template.
- A line indented more than the line above it goes on that value, even when it looks like `key = value` or `[section]`. Unindent it to make it an option of its own.
- Keys before any `[section]` load nothing from the text (gottp loaded them at the top level), and a section or a key written twice in one text stops the load at the second one, keeping what was read before (gottp merged them). Both are a `GetWarnings()` entry; TTP logs an error. A section written in an `include=` file and in the tag's text is still merged.
- `rlookup` and `gpvlookup` take an `ini` section's keys in their written order.

A `<vars>` value with a bytes literal (`b = b"x"`), or a `yaml` `!!binary` value, fails the compile ([#242](https://github.com/roc-ops/gottp/issues/242)); gottp loaded the text `b"x`, and other text for `!!binary`.

### `set()`, `chain()` and trailing `default()`

- A `set()` on a line of its own needs a positional value, as in TTP: `{{ f | set(value="x") }}`, `{{ f | set }}` and `{{ f | set() }}` fail the compile with `IndexError` ([#329](https://github.com/roc-ops/gottp/issues/329)).
- A `set()` after a capture whose call TTP would reject (`set(bogus=1)`) is skipped, with a warning; it failed the parse ([#352](https://github.com/roc-ops/gottp/issues/352)).
- With the Python-style API, a match variable's `chain("name")` can name a variable from `ParserOptions.Vars` or `AddVars` before `AddTemplate`, as TTP's `vars=` allows; one added after `AddTemplate`, or passed only to `Parse`, is too late, as in TTP ([#357](https://github.com/roc-ops/gottp/issues/357)). With `CompileTemplateWithOptions`, give such variables in the new `CompileOptions.Vars` ([#372](https://github.com/roc-ops/gottp/issues/372)).
- Two or more regex-less `default()` columns ending a line after a `PHRASE`, `ORPHRASE` or `re()` that can match spaces split as TTP does when every column is there (`desc: "foo bar", a: "1", b: "2"` for `D foo bar 1 2`); a line with missing columns keeps gottp's right-aligned columns ([#351](https://github.com/roc-ops/gottp/issues/351)).
- The same goes for a run of two or more columns ending a line with a `default()` column, in which the others have a `default()` or a regex of their own (`DIGIT`): `D {{ desc | ORPHRASE }} {{ a | DIGIT | default("") }} {{ b | default("") }}` gives `desc: "foo bar 1", a: "2", b: "3"` for `D foo bar 1 2 3`, as TTP does; gottp gave `desc: "foo bar", a: "1", b: "2 3"` ([#381](https://github.com/roc-ops/gottp/issues/381)). `D {{ desc | ORPHRASE }} {{ a | DIGIT }} {{ b | default("") }}` gives `desc: "foo bar 1 2", a: "3", b: "4"` for `D foo bar 1 2 3 4`, where gottp gave `desc: "foo bar", a: "1", b: "2 3 4"`. A line TTP doesn't match keeps gottp's split. Check templates that end a line with such columns after a `PHRASE` or `ORPHRASE`: a description with digits in it now keeps its last digit word when every column is there.
- On a line of text whose only variables are `set()` variables, the functions after `set()` run on the value it sets, as in TTP ([#380](https://github.com/roc-ops/gottp/issues/380)): `shutdown {{ state | set("down") | upper }}` gives `"DOWN"`, `set("10") | to_int` gives the int `10`, and `set(True) | to_str` gives `"True"`; gottp kept the set value as written. A filter after `set()` tests the set value: `set("abc") | contains("z")` drops the line (gottp ran it on the empty match, with the same result), and `set("abc") | contains("b")` now keeps it (gottp dropped it). `record` and `let` after `set()` see the set value too: `foo {{ y | set("abc") | record("rv") }}` records `"abc"`, so a later `bar {{ z | set("rv") }}` gives `"abc"` (gottp recorded the empty match and gave `""`), and `baz {{ w | set("q") | let("zz") }}` gives `"zz"` (gottp kept `"q"`). A `default()` before `set()` no longer replaces an empty set value: `{{ f | default("d") | set("") }}` gives `""`, as in TTP (gottp gave `"d"`).
- On such a line, the functions before `set()` run on the matched line, and `set()` sets its value only when what reaches it is still the line's text, as TTP's `set_func` checks ([#394](https://github.com/roc-ops/gottp/issues/394)): `foo {{ y | upper | set("abc") }}` and `ch {{ c | set("v") | set("w") }}` drop the line, where gottp set the value; `contains("o") | set("v")` and `lower | set("v")` on `foo` keep it. A function there that turns the text into a list or an int (`to_list | set("x")`) fails the parse with TTP's `AttributeError`. Take the function out, or move it after `set()`. `mac_eui` no longer strips the value, as TTP's doesn't, so `aa:bb:cc:dd:ee:ff {{ y | mac_eui | set("a") }}` sets `y` (gottp dropped the line); elsewhere a value with spaces (`ROW | mac_eui`, `re(".*") | mac_eui` on a line with trailing spaces) is now kept as it is, an empty one stays `""` (was `"00:00:00:00:00:00"`), and one longer than 12 characters is joined in pairs. Add `strip` before `mac_eui` to get the old result.
- On such a line, the `set()` variable's own regex (`ROW`, `_line_`, `DIGIT`, `re()`, `PHRASE`) no longer counts, as TTP cuts the line's regex at the `set()` variable: `foo {{ y | ROW | set("a") }}` and `foo {{ y | _line_ | lower | set("abc") }}` set `y` on `foo`, where gottp dropped the line ([#394](https://github.com/roc-ops/gottp/issues/394)).
- A `default()` column with a regex of its own (`{{ a | DIGIT | default("") }}`) anywhere on a line makes the line try TTP's regex first, which needs the separator written before the column, and gottp's (where it is optional) only for a line TTP's doesn't match ([#395](https://github.com/roc-ops/gottp/issues/395)): `D {{ a | re(".*") }} {{ b | DIGIT | default("0") }}` gives `a: "x 1"` for `D x 1 2`, where gottp gave `"x 1 "` with the space. `D foo12` still matches `D {{ desc | ORPHRASE }} {{ a | DIGIT | default("") }}` (`desc: "foo1"`, `a: "2"`), which TTP drops.
- A list or dict argument of `contains`, `contains_re`, `exclude`, `exclude_re`, `startswith_re`, `endswith_re`, `notstartswith_re`, `notendswith_re`, `equal`, `notequal` or `sformat` (`equal([1])`), or a tuple holding one (`equal(("a", ["b"]))`), fails the compile with `TypeError: unhashable type`, as TTP's template load does, where it failed only a parse whose data reached it ([#373](https://github.com/roc-ops/gottp/issues/373)). Another tuple compares as in TTP: `equal(("a",))` drops the match, where gottp failed the parse.
- A `resub` (or `resuball`) replacement that names a group that can match empty inside a greedy repetition without a maximum (`*`, `+`, `{n,}`) whose body can match empty (`resub("(\\d*\\.?)+", "\\1")`) fails the compile, or the parse for a regex from a template variable: Python's capture is that of the repetition's last, empty, iteration, and gottp's was the one before ([#337](https://github.com/roc-ops/gottp/issues/337)). Name an outer group, make the group need a character, or bound the repetition (`{1,8}`) or make it lazy (`+?`): those capture as in Python.
- A named `<vars>` that loads no variables (`<vars name="v" load="json">{}</vars>`, a body that is only a newline) adds nothing to the results, as in TTP; gottp added `"v": {}` ([#393](https://github.com/roc-ops/gottp/issues/393)). One whose body TTP loads as `None` fails the compile with TTP's `AttributeError: 'NoneType' object has no attribute 'keys'`, where gottp added nothing: an empty body (`<vars name="v"></vars>`, `<vars name="v"/>`, in any format), a `json` body that doesn't parse or is `null`, a `yaml` body that is null (blank, only comments) and a `python` body of only comments ([#403](https://github.com/roc-ops/gottp/issues/403)). Remove the tag, or give it a variable.
- gottp's `set()` extension lines (a `set()` after a capturing variable, [#154](https://github.com/roc-ops/gottp/issues/154), or with text after it, [#338](https://github.com/roc-ops/gottp/issues/338)), where TTP never sets the variable, run the functions after `set()` on its value the same way: `up {{ cn }} {{ lc | set("abc") | upper }}` gives `lc: "ABC"` (gottp gave `"abc"`), `set("10") | to_int` gives `10`, `record`/`let` see the set value, and a filter tests the set value, so `set("abc") | contains("b")` keeps the line (gottp dropped it). A filter there that rejects the value, after `set()` or before it, now leaves only the `set()` variable out and keeps the line's captured values, as TTP does: `up {{ cn }} {{ lc | set("abc") | contains("z") }}` on `up 1` gives `cn: "1"`, where gottp dropped the whole line. Check such lines for a filter after `set()` that tests the matched text: it now tests the set value.

### Python expressions in arguments

Python TTP reads a function's arguments with `eval`, so an argument is any Python expression, and a name is its own text ([#272](https://github.com/roc-ops/gottp/issues/272)). gottp read only literals and passed any other argument's text, with a compile warning ("is a Python expression, not a literal"). It now evaluates the expressions templates use, with Python 3.12's semantics: literals, names, f-strings (with conversions and format specs), lists, tuples and dicts with `*` and `**` unpacking, arithmetic, bitwise, boolean and comparison operators, conditional expressions, subscripts and slices, and str methods (`x.upper()`, `'-'.join(...)`). This applies to match variable, group, input and output functions, output settings (`traverse="g if 1 else g"`) and `format_attributes` (`tablefmt=f'grid'`, `floatfmt='.'+'2f'`, `**{'tablefmt':'grid'}`).

- An argument whose text gottp passed now has its value: `set(1+2)` sets `3`, not `"1+2"`; `replace("a", "b"*2)` replaces with `"bb"`.
- An argument Python TTP fails on fails the compile with Python's exception or `SyntaxError`, as TTP exits: `f(1/0)`, `f(1 in 2)`, `f(01)`, `f(**x)`. A bare word such as `set(auto-decision)`, `exclude(-VM-)` or `contains(N/A)` is still its text, with the warning that suggests quoting it. An expression is not a bare word, even with names in it: `f(-x)`, `f(x - 1)`, `f(None + 1)`, `f(1.5//0.0)` and `f(...-...)` now fail the compile, where gottp passed their text with the warning. An unquoted `sformat` format string that Python fails on (`sformat(Gi{})`, `sformat({}-{})`, `sformat(vlan{})`) keeps its text with the compile warning that it isn't portable; quote it for Python TTP.
- `format_attributes` is evaluated when the template compiles, for every output, as TTP's `extract_format_attributes` does when it loads the template: one Python fails on (`format_attributes="1/0"`, `"tablefmt=a.b"`) fails the compile with any `format`, where gottp failed the parse of a `tabulate` output and ignored it for the others.
- A float power is Python's, where every platform's C `pow` gives the same float; one whose exact value is nearly halfway between two floats (`pow` on macOS and on Linux round it differently) fails the compile as unsupported. Write the float you want instead.
- An expression gottp doesn't evaluate fails the compile and says what it is: a lambda, a comprehension or generator, a set, `:=`, `"%s" % x`, a complex number, `"\N{...}"`, a method of a value other than a str, a method object without its call, and `re`, `sys`, `log`, `__name__` and the other names TTP resolves to objects of its own module. Write the value the expression gives instead. An argument that is itself a set display, such as an unquoted format string (`sformat({x}, y)`), keeps its text with a compile warning, as before.

### Outputs and formatters

- **`sformat` is Python's `str.format`** ([#316](https://github.com/roc-ops/gottp/issues/316), [#371](https://github.com/roc-ops/gottp/issues/371)). The match function formats with the value as the one positional argument: `sformat("{0}-{0}")` gives `a-a` and `sformat("{x}")` keeps the value. The group function formats with the record's values as keyword fields, then with the template's and recorded variables, and adds no field when neither has a name: `sformat="'{x}-{nokey}', y"` adds no `y`, where gottp added `ab-{nokey}`. A spec the value's type doesn't take (`{:d}` on text) fails the parse with Python's `ValueError`. A template variable whose getter found nothing (`gethostname` without a prompt) is not a field, so a group `sformat` naming it adds no field, as in TTP. An unquoted group format string (`sformat="{x}-{x}, y"`) still works, with a compile warning; quote it for Python TTP. A `to_ip` value in a group record is its text in gottp (`{ip!r}` gives `'10.1.2.3/24'`, TTP `IPv4Interface('10.1.2.3/24')`); after `to_ip` in a match variable, `sformat` formats the `ipaddress` object as Python does (`{:x}`, `{:>20s}`).
- **Python's `str()` text escapes strings** ([#265](https://github.com/roc-ops/gottp/issues/265)): the terminal returner and csv and tabulate cells write `'it\'s'` and `"a'b"` as Python does, and `returner=""` returns the results the output got, not its formatted text.
- **A dict's keys come in Python TTP's order where an output shows them** ([#414](https://github.com/roc-ops/gottp/issues/414)): `jinja2`, csv, tabulate and table cells, `dict_to_list`, `key=` rows, Python's `str()` with `returner="terminal"` or `"file"` and no format, syslog messages, `deepdiff`'s walk and report, and `validate_yangson`'s member order and `to_xml`. The order is TTP's `_results_class`'s, not the template's line order (a later line's keys come before the record's). A dict gottp doesn't know the order of (one passed to the parse or made by a custom function) has its keys sorted; `json`, `yaml` and `pprint` sort keys, as TTP's do.
- **`key=` writes the key into the results' dicts** ([#414](https://github.com/roc-ops/gottp/issues/414)): `table`, `csv`, `tabulate` and `excel` with `key=` set the key in each dict they turn into a row, as TTP's `dict_to_list` does, so the next output and the results see it, where gottp set it in copies. A key the dict has keeps its place and takes the dict's key as its value.
- **`format="yaml"` writes anchors and aliases** for a dict or list the results hold twice, as PyYAML does ([#293](https://github.com/roc-ops/gottp/issues/293)). The common case is a lookup's result added to several records: it is written in full once, `info: &id001`, and `info: *id001` after that. A YAML reader gives the same data, but code that matches the text, or a reader that doesn't resolve aliases, sees the change.
- **The records of one parse share a lookup's result** (match `lookup`, `rlookup`, `gpvlookup` and group `lookup`), and a template variable's dict or list that `set`, a group default or `<vars name>` puts in the results ([#293](https://github.com/roc-ops/gottp/issues/293)). Each record got its own copy. A dict or list a group's `default=` names is shared by that group's records of one input only, as TTP copies a group's defaults for each input; a recorded variable's value is still copied for each record. A Go macro (`Functions.Macro`), an output function, or your code after `Parse` that edits one record's copy now edits it for every record that holds it, as in TTP. The table and the variables themselves are still never edited, so each `Parse` starts from them as loaded. To edit one record's value alone, copy it first.
- **Every template is parsed before any template's outputs run** ([#303](https://github.com/roc-ops/gottp/issues/303)), for child templates and for `PythonParser`'s templates, as in TTP. A `deepdiff` `template_before` that names a later template, or the output's own, works, where it failed the parse; one that names an earlier template that has outputs now compares with its results after those outputs, where it compared with them before.
- **A `deepdiff` report holds the results' own dicts** ([#286](https://github.com/roc-ops/gottp/issues/286)), so an output function after `deepdiff` that changes the results in place (`dict_to_list` adds `key_name`) changes the report too, as in TTP. When `add_field` adds the report to the results it compares, the report holds a copy of those results as they were before it was added, where TTP's holds the results themselves (so TTP's results hold themselves). gottp's results never hold themselves, so later outputs, `json.Marshal` and your code can walk them; the `yaml`, `pprint`, `csv`, `tabulate` and `jinja2` formatters write the copy in full where TTP writes the recursion (`*id001`, `<Recursion on dict ...>`, `{...}`).
- **`include=` on `<output>` is read** ([#308](https://github.com/roc-ops/gottp/issues/308)). An output whose `include=` file sets `format`, `path` or other settings now uses them, where gottp ignored the file; a path that names no file fails the compile.
- **An output function setting whose value TTP can't evaluate fails the compile** ([#297](https://github.com/roc-ops/gottp/issues/297)): `traverse=";"`, `traverse="a b"`, `traverse="a.b"`. Quote the value (`traverse="'a.b'"`) to pass it as text. An expression TTP evaluates (`traverse="g if 1 else g"`) is evaluated ([Python expressions in arguments](#python-expressions-in-arguments)). `traverse="1"` and `traverse="None"` fail with TTP's `TypeError: 'int' object is not iterable`.
- **`format_attributes="maxcolwidths=..."` and `maxheadercolwidths=...` wrap the tabulate cells** ([#270](https://github.com/roc-ops/gottp/issues/270)), where they failed the parse.
- **`ParseWithValidation` keys of child templates that share a name are unique** ([#310](https://github.com/roc-ops/gottp/issues/310)): the second child named `x` gives `x#1/<group>`, where its entries replaced the first's under `x/<group>`.

### Removed

- **The `python` build tag and its CPython macro engine** ([#104](https://github.com/roc-ops/gottp/issues/104)). It never compiled (cgo couldn't resolve the CPython macros it used, and `initPythonEngine` was defined twice), so no build used it. `go build -tags python` now builds as without the tag. A `<macro language="python">` compiles with a warning, also with `Sandbox`, which used to refuse it. A parse that calls a macro such a block defines fails with `ErrPythonMacro`, whichever block comes first (with another `<macro>` block before it, the call used to be skipped silently), and so does a call of a macro no block defines while the template has a Python block. Leave `language` off to run the macro as Starlark, or write it as a Go macro (`CompileOptions.Functions.Macro`).
- **`internal/formatters` and `returners.TerminalReturner`** ([#284](https://github.com/roc-ops/gottp/issues/284)). They were internal and unused by the runtime. The editor's YAML, table and CSV views now use the formatters an `<output format=...>` runs, so they show TTP's output (a table or CSV of nested results is no longer empty).

### Source maps

A `[` inside a result key is escaped in `MatchMapping.ResultPath`, as `.`, `*` and `\` are: the key `Gi[1]` is `Gi\[1]`, and `Gi[1]` is item 1 of `Gi` ([#184](https://github.com/roc-ops/gottp/issues/184)). Code that splits a ResultPath should unescape `\[`; only unescaped `[n]`s at a segment's end are indices (`a[0][1]` is item 1 of item 0 of `a`).

For a template with child `<template>`s, each match now has `MatchMapping.TemplateIndex`, the position of its child among the children (`CompiledTemplate.TemplateNames`), which is the child's item of the results with the default `list` structure. Two children can have one name, so finding a child's item by `Template` takes the first of them; use `TemplateIndex`. It is 0, and left out of the JSON, for the first child and for a template without child templates. `Template` still names the child.
### Custom group functions

A custom group function (`Functions.Group`, `ParseOptions.Functions`, `PythonParser.AddFunction(fn, "group", name)`) gets a call's keyword arguments in `kwargs`, as Python TTP calls `func(data, *args, **kwargs)` ([#349](https://github.com/roc-ops/gottp/issues/349)). For `<group myFun="'a', upper=True">` or `functions="myFun('a', upper=True)"`, `args` is `["a"]` and `kwargs["upper"]` is the bool `true`; before, `args` was `["a", "upper=True"]` and `kwargs` had only the template variables. The keyword arguments override a template variable of the same name in `kwargs`. A function that parsed `key=value` out of `args` should read `kwargs` instead. Positional arguments are still text in `args` (`myFun(2)` gives `"2"`; TTP passes the int), and `kwargs` still holds the template variables, which TTP doesn't pass. Each call gets its own copies of `args` and `kwargs`, lists and dicts included, so a function may change them.

### New API

These are additions; existing code keeps working.

- `CompileOptions.Vars`: variables a template compiles with, for `chain()` and `re()`, and under its `<vars>` for every parse ([#372](https://github.com/roc-ops/gottp/issues/372)). `SaveCompiledTemplate` saves them with the template (a new `CompileVars` field in the gob, JSON and YAML); a template saved by an earlier version loads as before, without any.
- `Functions.Formatter`, `Functions.Returner` and `Functions.Variable`, and `PythonParser.AddFunction`'s scopes `"formatters"`, `"returners"` and `"variable"`: custom output formatters, returners and template variable getters, as TTP's `add_function` scopes ([#347](https://github.com/roc-ops/gottp/issues/347)). A custom `Formatter` of a name is used before a custom `Output` function of that name, which still works as a formatter.
- `PythonParser.GetTemplate()` and `GetInputLoad()`, TTP's `get_template()` and `get_input_load()` ([#347](https://github.com/roc-ops/gottp/issues/347)). A custom formatter or returner gets the output's attributes as TTP passes them (`returner`, `path` and `headers` as lists, `format="raw"` and `load="python"` by default).
- `ParserOptions.BasePath`, TTP's `ttp(base_path=...)` ([#348](https://github.com/roc-ops/gottp/issues/348)).
- `ParseOptions.DynamicPathKeyToInt` and `ParserOptions.DynamicPathKeyToInt`: TTP's `ttp(dynamic_path_key_to_int=True)`. The Go results keep string keys; `format="json"`, `"yaml"` and `"pprint"` write the keys TTP makes ints as TTP does, and an output or a path that string keys can't give TTP's results for fails the parse ([#385](https://github.com/roc-ops/gottp/issues/385)).
- `InputSourceMap.File`: the file an input's source map came from ([#312](https://github.com/roc-ops/gottp/issues/312)). A source map's JSON has a `File` key for such inputs.

## Upgrading from v0.1.14 to v0.2.0

v0.2.0 brings GoTTP to parity with Python TTP 0.10.1 for the features it ports. Many of its changes make results, errors and formatter text follow TTP, so a template that worked in v0.1.14 can give different results or fail. Re-run your templates against known inputs before you upgrade, and read `CompiledTemplate.GetWarnings()`: many of the templates that now behave differently also get a warning. This section lists the changes most likely to affect you; [CHANGELOG.md](../CHANGELOG.md#v020---2026-11-30) lists every change.

### Checklist

Work through these first. They are the changes most likely to break a template or the code that calls GoTTP:

1. **Templates with child templates give one result per child.** Code that reads the `Parse` result of a template with child `<template>` tags must read the new shape, or use `ParseOptions.Structure` ([Child templates](#templates-with-child-templates)).
2. **Outputs return TTP's values.** A formatter's text is the template's result, not a list holding it; `returner="file"` and `returner="syslog"` now write files and send packets; the excel formatter needs `import _ "github.com/roc-ops/gottp/excel"` ([Outputs](#outputs)).
3. **Match and group functions raise where TTP raises.** `to_float`, `to_ip`, `join`, `greaterthan`/`lessthan`, `{{ v | ignore }}`, a call with an argument the function doesn't take, and a list or dict argument to group `equal`, `contains_val`, `exclude_val` or `set` fail the parse; group `set="a, b"` sets the text `"a"`. Check templates that use these ([Match functions](#match-functions), [Groups](#groups)).
4. **Group `validate` adds TTP's fields.** `_validation_valid_` and `_validation_errors_` are gone: read `valid` (or the `result=` name) and pass `errors='name'` ([Cerberus validation](#cerberus-validation)).
5. **`PythonParser` works as TTP's `ttp()` class.** `AddInput` feeds only the templates named `_root_template_` and returns an error, and results add up across `Parse` calls until `ClearResult` ([The Python-style API](#the-python-style-api)).
6. **CSV data is keyed as TTP keys it.** `LoadLookupFromCSV` and `<lookup load="csv">` rows no longer hold the key column, and `<vars load="csv">` no longer gives `_items_` ([`<vars>` and `<lookup>` data](#vars-and-lookup-data)).
7. **YANG validation is stricter.** A `yang=` group that was `Valid` can now have errors ([YANG validation](#yang-validation)).
8. **Recompile saved templates.** Compile templates saved with `SaveCompiledTemplate` again from their text; some changes, Cerberus schemas among them, apply only then ([Saved compiled templates](#saved-compiled-templates)).
9. **Template text from an untrusted source needs `CompileOptions.Sandbox`.** Templates now read and write files, so compiling or parsing untrusted text without it is not safe ([Templates from an untrusted source](#templates-from-an-untrusted-source)).

### Outputs

Outputs now return what Python TTP's return ([#98](https://github.com/roc-ops/gottp/issues/98), [#110](https://github.com/roc-ops/gottp/issues/110), [#145](https://github.com/roc-ops/gottp/issues/145), [#254](https://github.com/roc-ops/gottp/issues/254), [#274](https://github.com/roc-ops/gottp/issues/274), [#275](https://github.com/roc-ops/gottp/issues/275)):

- **A formatter's text is the template's result.** With `<output format="json">`, `Parse` returns the text, not a one-item list holding it, and the template's item in `Result()` is `["<json text>"]`, not `[["<json text>"]]`. A formatter runs once, on every input's results together, so several inputs give one text or one table.
- **Formatter text is Python's.** The `tabulate`, `yaml` and `pprint` formatters write python-tabulate's, PyYAML's and `pprint.pformat`'s text, byte for byte, so code that compares their text needs updating.
- **The csv, table, tabulate and excel formatters fail where TTP raises**, such as a `path=` that isn't in the results; v0.1.14 dropped that input's results silently.
- **A group's `output=` runs on the group's results only**, and its result is added to the input's result as an item of its own, so the input's result becomes a list.
- **Returners follow TTP.** Without `self` in `returner=`, the output returns its data unchanged: `returner="terminal"` prints the value and leaves the results as they were. `returner="file"` writes the output to `url/filename` and `returner="syslog"` sends it, where v0.1.14 did nothing; an output without `name` or `filename` fails the parse.
- **The excel formatter is opt-in.** Add `import _ "github.com/roc-ops/gottp/excel"` to a program that uses `format="excel"`; without it the template fails to compile. It now writes a workbook, where v0.1.14 returned Go's text of the table.
- **`traverse` and `dict_to_list` keep the results' list level** (`[[[...]]]` in `Result()`). `traverse` fails on a missing key unless `strict=False`, and on a path through a value that isn't a dict.
- **Output functions get their arguments as written.** A string argument that names a template variable is that string, for built-in and custom output functions, so `traverse('x')` uses the key `x`, not the variable's value. A built-in output function given an argument it doesn't take fails the parse, and `traverse('path=x')` is the key `path=x`: write `traverse(path='x')`.
- **Output function attributes run**, in the tag's attribute order: `<output format="csv" traverse="x"/>` now writes the rows at `x`. An unknown `format=` warns and skips the formatter, where v0.1.14 failed the parse; `validate_yangson` and `format="n2g"` fail the parse, where `validate_yangson` was skipped silently.

### Templates, tags and `<extend>`

- **Tag names in any case are tags** ([#268](https://github.com/roc-ops/gottp/issues/268)). `<Group>`, `<Output>` and `<G>` are read as TTP reads them; v0.1.14 matched them as template text.
- **A tag that its own end tag doesn't close fails the compile** ([#305](https://github.com/roc-ops/gottp/issues/305)), as TTP fails to load the template: an `<input>` inside a group without `</input>`, or a `<group>` without `</group>`. Close the tag where it ends; v0.1.14 closed it at the next end tag, so the lines after it went into it.
- **`<template pathchar=...>` splits group paths** ([#239](https://github.com/roc-ops/gottp/issues/239)): with `pathchar="/"`, `<group name="intf/{{ name }}">` gives `{"intf": {"Gi1": ...}}`, and a `.` in the name is part of a key.
- **`<extend>` follows TTP** ([#93](https://github.com/roc-ops/gottp/issues/93)): the extended template's tags load where the `<extend>` tag is, so a later `<vars>` overrides its variables; `vars="x"` keeps its `<vars name="x">` tag; and a relative `template=` path starts from the working directory, not `base_path`.

#### `set()` on a line of text

A template line of text whose only variables are `set()` variables now matches, and sets them, only when the data line is the line's text, as in Python TTP ([#291](https://github.com/roc-ops/gottp/issues/291)). v0.1.14 matched any data line its regex matched, which reads digits as `\d+` and takes any text at the `set()` variable:

- ` mtu 9000 {{ jumbo | set(True) }}` no longer matches ` mtu 1500`, and ` shutdown {{ disabled | set(True) }}` no longer matches ` shutdown now`. Another line of the group can now match such a line.
- Trailing whitespace and the width of the runs of spaces and tabs inside the line still don't matter: ` mtu  9000` matches.
- Lines with a capturing variable before the `set()` variable, or text or a variable after it, match as before. `GetWarnings()` says once per template that text or a variable after a `set()` variable isn't portable to Python TTP.

To find the templates it affects, look for lines of text that end with `set()` variables whose data lines can have other digits or more text.

#### `default()` and `_exact_`

Two match-variable cases now give TTP's values, or the raw default ([#218](https://github.com/roc-ops/gottp/issues/218), [#219](https://github.com/roc-ops/gottp/issues/219)):

- **A `default()` variable without a regex next to a `PHRASE`, `ORPHRASE`, `ROW`, `_line_` or a `re()` that can match a space** splits the line as TTP's `WORD` does when TTP matches the line: ` {{ a | default("x") }} {{ b | PHRASE }}` gives `a: "p"`, `b: "q r"` for ` p q r`, where it gave `a: "x"`, `b: "p q r"`, and ` desc {{ b | ORPHRASE }} {{ a | default("x") }}` gives `b: "p q"`, `a: "r"` for ` desc p q r`, where it gave `b: "p"`, `a: "q r"`. A line TTP drops matches as before. Give the variable a regex of its own (`{{ a | ORPHRASE | default("x") }}`) if it should take more than a word.
- **A missing last column's default skips the functions after `default()`**: `{{ d | default("abc") | upper }}` gives `"abc"` for a missing column, as for a record without the line, where it gave `"ABC"`. This changes the type too: `{{ n | default("0") | to_int }}` gives the string `"0"` for a missing column, where it gave the integer `0`. Put the function before `default()`, or write the default as you want it saved (`default(0)` gives the integer).

A standalone `{{ _exact_ }}` or `{{ _exact_space_ }}` still captures nothing, and no longer needs a space before it: `mtu {{ x }} {{ _exact_ }}` now matches `mtu 1500`, where it matched only `mtu 1500` with trailing spaces. The template gets one warning that it isn't portable to Python TTP ([#160](https://github.com/roc-ops/gottp/issues/160)).

### Templates with child templates

A template with child `<template>` tags (or several top-level `<template>` tags) now gives one result per child template, as Python TTP's `result()` does ([#77](https://github.com/roc-ops/gottp/issues/77)). `CompiledTemplate.Parse` returns a `[]interface{}` with one item per child, in template order, each that child's results; it used to return the children's results merged into one, the shape of a template without child templates. `Parse` returns an `interface{}`, so code written for the old shape still compiles and fails, or reads the wrong data, only when it runs: `result.([]interface{})[0]` is now the first child's results, not the first input's.

- **Find the templates it affects** with `ct.HasChildTemplates()`. It is false for a template without child templates, whose `Parse` result is unchanged.
- **Pick a shape that doesn't depend on the template** with `ParseOptions.Structure`:
  - `Structure: "dictionary"` gives a `map[string]interface{}` from template name to results, as TTP's `result(structure="dictionary")`. `ct.TemplateNames()` lists the keys: each child's `name` attribute, or its index (`"0"`, `"1"`, ...) when it has none, and the template's own name for a template without child templates. Use it to read one child's results by name.
  - `Structure: "list"` gives a `[]interface{}` with one item per template for every template: one item for a template without child templates, one per child otherwise.
- **A top template with groups of its own** gives its own results as the last item, after the children's (TTP drops them). The children's items are TTP's, at TTP's positions, so code ported from TTP that reads `result[0]` gets the first child's results.
- **The top template's tags don't reach the children**, as in TTP ([#281](https://github.com/roc-ops/gottp/issues/281)): a child sees only its own `<vars>`, `<lookup>`, `<macro>` and `<output>` tags, and the top template's `<input>` data is parsed only by the top template's own groups. Data and vars passed to `Parse` reach every child.
- **`ParseWithValidation`** prefixes each `ValidationResults` key with the child's name and `/` (`"t1/interfaces"`), and a source-map `ResultPath` is a path in the results of the child that `MatchMapping.Template` names.

A compiled template saved by v0.1.14 loads and parses with the new shape, but an unnamed child, which v0.1.14 named `_root_template_`, can't be told from one really named `_root_template_`; compile such a template again from its text.

### Templates that name files

A template's `<input url=...>`, a top-level group's `input=` naming a path, and an `<input>` body with `url = ...` (in a `load="python"`, `"yaml"` or `"json"` body) now read the files they name, as Python TTP does ([#246](https://github.com/roc-ops/gottp/issues/246), [#94](https://github.com/roc-ops/gottp/issues/94), [#240](https://github.com/roc-ops/gottp/issues/240)). v0.1.14 ignored them, so such a template gave no results from them.

- **Results change** for a template that names files: each file is an input datum of its own (a directory's files in name order), so with `results="per_input"` the result has one item per file. A `url` that names no file or directory now fails the parse.
- **Body parameters apply.** An `<input>` body is read as input parameters unless the tag has `load="text"`, so a `groups = "..."` or `extract_commands = "..."` there now takes effect. A body that is data without `load="text"` fails the compile when it loads as a value that isn't a dict (a YAML or JSON string, a list, a number), as TTP fails, and otherwise gets a `GetWarnings()` entry and is ignored, as in TTP. Give such a body `load="text"`.
- **`include=` that names no file fails the compile** ([#96](https://github.com/roc-ops/gottp/issues/96)), on `<vars>` too, where v0.1.14 read nothing without a word.
- **`extract_commands` works** ([#211](https://github.com/roc-ops/gottp/issues/211)): an input with it keeps only the named commands' output, where v0.1.14 parsed the whole data. Remove the attribute if you relied on the whole data being parsed.
- **Files are read with the process's permissions**, relative paths from the working directory, by `CompileTemplate` and `Parse` too. See [Templates from an untrusted source](#templates-from-an-untrusted-source).

### `<vars>` and `<lookup>` data

CSV tables and `lookup()` now give TTP's data ([#250](https://github.com/roc-ops/gottp/issues/250), [#75](https://github.com/roc-ops/gottp/issues/75)):

- **`LoadLookupFromCSV` rows no longer hold the key column.** As in a `<lookup load="csv">` table, a row is keyed by its key column and holds the other columns: `asn,as_name` / `65100,Subs` gives `{"65100": {"as_name": "Subs"}}`, where it gave `{"65100": {"asn": "65100", "as_name": "Subs"}}`. Read the key from the match, or use `add_field` to keep the match next to the row. It loads CSV as the tag does, so a short row now loads and a blank row is skipped.
- **`<vars load="csv">` no longer gives `_items_`.** The rows are a dict keyed by their first column (or the `key=` column), each its other columns: `key,value` / `hostname,router1` gives the variable `hostname` = `{"value": "router1"}`, where it gave `{"_items_": [{"key": "hostname", "value": "router1"}]}`. Read `vars["hostname"]["value"]`, or write the vars in another loader.
- **`add_field` keeps every field of the looked-up dict.** gottp dropped a field whose value equalled the match. That changes the results of tables from any loader, JSON and YAML tables and `ParseOptions.Lookups` too: a row `{"Gi1": {"name": "Gi1", "desc": "uplink"}}` now adds `{"name": "Gi1", "desc": "uplink"}`, where it added `{"desc": "uplink"}`.
- **`lookup()` finds a value by its Python value**, as in TTP. A value after `to_int` no longer finds an ini, csv or json table's key, or a `ParseOptions.Lookups` key, which are strings; drop the `to_int` before the lookup, or write the table's keys as ints in a python or yaml table. A string match no longer finds a yaml table's int key (`65100:`); quote the key (`"65100":`).
- **A lookup's result is a copy**, so a macro that edits it no longer changes the table for later parses.

### Groups

Groups read their attributes, child tags and function arguments as Python TTP does:

- **An attribute that is not a group option or a group function fails the parse** ([#298](https://github.com/roc-ops/gottp/issues/298)). `<group Contains="m">`, `Void=""`, `Macro=` or a typo such as `contians=` fails `Parse` with `KeyError: 'Contains'` once the group saves a record, as in TTP; gottp ignored the attribute, so the function didn't run. Look for `GetWarnings()` entries saying `is not a group option or a group function` before you upgrade: write group functions in lower case, fix the name, or pass a custom group function of that name in `CompileOptions.Functions` or `ParseOptions.Functions`. The options (`name`, `input`, `output`, `method`, `default`, `chain`, `functions`) are still read in any case, and `yang=`, `keys=` and `delete=` still work.
- **`<output>`, `<input>`, `<vars>`, `<lookup>`, `<macro>`, `<doc>` and `<template>` inside a group are child groups** ([#305](https://github.com/roc-ops/gottp/issues/305)). gottp dropped such a tag, and its lines, without a warning; now its lines match as a child group's, with its `name=` as the path. Move a tag that was meant for the template out of the group. Other attributes on it (`load=`, `format=`) fail the parse as above.
- **A child `<group name="">` gives the key `""`** ([#244](https://github.com/roc-ops/gottp/issues/244)). Its records go under `""` in the parent's record, not beside the parent's records. Leave out `name=` to keep them as records of their own.
- **The `lookup=` attribute and `functions="lookup(...)"` run** ([#75](https://github.com/roc-ops/gottp/issues/75)), so a template that had them gets the looked-up values, and `ParseStream` refuses a group with `lookup=`.

#### Group function arguments

The built-in group functions now take their arguments as their Python definitions do ([#261](https://github.com/roc-ops/gottp/issues/261), [#220](https://github.com/roc-ops/gottp/issues/220)): by position or keyword, and a call Python rejects fails the parse with TTP's `TypeError`. A template that passed an extra argument, such as `equal="k, a, b"` or `expand="k"`, or an unknown keyword, such as `to_int="k, foo=1"`, now fails; drop the argument. `set`'s third positional argument is now its default, and `contains_val` with an unquoted number (`contains_val="n, 1"`) raises `TypeError`, as in TTP; quote it (`'1'`). A list or dict value for `equal`, `contains_val`, `exclude_val` or `set` (`equal="a, [1]"`) raises `TypeError: unhashable type`, as in TTP.

- **`set` with a target no longer reads the record.** `set="a, b"` on a record that matched `a`, with no template variable, recorded variable or default named `a`, sets `b` to the text `"a"`, as TTP does; v0.1.14 set it to the record's `a`. To copy a field, use a macro, or `record="a"` in one group and `set="a, b"` in a later one. `set="a"` without a target still keeps the record's `a`.

### Cerberus validation

The group functions `validate` and `cerberus` and the output function `validate` now run Cerberus 1.3.8 as Python TTP does ([#80](https://github.com/roc-ops/gottp/issues/80), [#114](https://github.com/roc-ops/gottp/issues/114), [#195](https://github.com/roc-ops/gottp/issues/195), [#259](https://github.com/roc-ops/gottp/issues/259)):

- **Group `validate` adds TTP's fields** ([#259](https://github.com/roc-ops/gottp/issues/259)). `functions="validate('sch')"` adds `valid` (or the `result=` name), `info` (with `info=`) and the `errors=` field, holding Cerberus's errors dict (`{"description": ["required field"]}`). v0.1.14 added `_validation_valid_` and, for an invalid record, `_validation_errors_` (a list of `{"error", "field", "message"}` dicts). Code that reads `_validation_valid_` reads `valid` now; to get the errors, pass `errors='name'` and read Cerberus's dict under that name.
- **The `validate=` and `cerberus=` attributes run** ([#114](https://github.com/roc-ops/gottp/issues/114), [#195](https://github.com/roc-ops/gottp/issues/195)); v0.1.14 ignored them, so `cerberus="s"` now drops the records that don't validate.
- **The schema is the variable the `schema` argument names** ([#195](https://github.com/roc-ops/gottp/issues/195)). `cerberus(schema='s1')` validates against `s1`, and a `<vars>` variable that happens to be named `schema` no longer replaces the one named. A name with no variable leaves the records as they are.
- **The rules are Cerberus's.** v0.1.14 checked a few rules its own way: `min` and `max` compared a string's length, an unknown `type` passed, and any other rule was ignored. Now every rule follows Cerberus 1.3.8 (`min: 5` on a string never fails; `minlength` does), so some records validate differently.
- **A schema Cerberus rejects fails the compile**, with Cerberus's `SchemaError` (an unknown type or rule, a constraint of the wrong type), as does a schema with Python code in it (a lambda), which gottp's `<vars>` can't hold. v0.1.14 ran such a schema without a word.
- **A schema gottp can't run as Cerberus does fails too**: a `regex` with a lookaround, a backreference or a possessive quantifier (Go's RE2 can't express them) fails the compile. A record that has two fields of a rename chain or collision (both `desc` and `descr` with `{'desc': {'rename': 'description'}, 'descr': {'rename': 'description'}}`), whose renamed result depends on the record's field order, fails the parse, naming the fields and the record. A schema passed in `Parse` vars is a Go map, with no order, so it also fails the parse when a field has a rule that can stop its other rules (`dependencies`, `schema`, `items`, `keysrules`, `valuesrules`, `anyof` and the other logical rules) and another rule besides `nullable`, `readonly`, `type` and `empty`: put such a schema in `<vars>`, which keeps its written order.
- **Output `validate` runs** ([#80](https://github.com/roc-ops/gottp/issues/80)): `<output validate="sch"/>` replaces the results with `{"valid": ..., "info": ..., "errors": ...}` per input, where v0.1.14 warned and returned them unchanged.

### Match functions

Match variable functions now bind their arguments as their Python definitions do, and several follow TTP's results ([#317](https://github.com/roc-ops/gottp/issues/317), [#234](https://github.com/roc-ops/gottp/issues/234), [#235](https://github.com/roc-ops/gottp/issues/235), [#243](https://github.com/roc-ops/gottp/issues/243), [#248](https://github.com/roc-ops/gottp/issues/248), [#318](https://github.com/roc-ops/gottp/issues/318), [#92](https://github.com/roc-ops/gottp/issues/92), [#290](https://github.com/roc-ops/gottp/issues/290), [#217](https://github.com/roc-ops/gottp/issues/217)). A template that worked in v0.1.14 can fail the parse or lose records. Check your templates for these calls:

- **A call with arguments the function doesn't take fails the parse** with TTP's `TypeError`, when a match reaches it: `to_int(5)`, `to_int(foo=1)`, `lessthan("2", "3")`. Remove the extra argument.
- **`join` needs its argument.** `join` alone fails with `join() missing 1 required positional argument: 'char'`; v0.1.14 joined with `,`. Write `join(",")`.
- **`unrange` needs both arguments.** Write `unrange("-", ",")`; `unrange` alone fails.
- **Keyword arguments are used.** `resub(old="a", new="X")`, `item(item_index=0)`, `equal(value="x")` and the like now pass the argument, where v0.1.14 ignored it. A keyword argument is never a template variable's name, so `equal(value="V")` compares with the text `V`; write `equal("V")` to compare with the variable `V`.
- **`greaterthan` and `lessthan` pass digits only** ([#235](https://github.com/roc-ops/gottp/issues/235)). The match and the argument, stripped, must be digits, so a record whose value is `-5`, `+5`, `1.5`, `3.0` or `1e1` no longer passes `greaterthan("2")` or `lessthan("100")`; v0.1.14 compared them as numbers. To compare such values, use a macro.
- **`to_int | greaterthan("100")` fails the parse** with TTP's `AttributeError: 'int' object has no attribute 'strip'`, since `greaterthan` reads only a string. Drop `to_int` (`greaterthan` reads the digits itself), or put `greaterthan` first: `greaterthan("100") | to_int`. An unquoted argument, `greaterthan(100)`, fails the same way on a digit match; quote it.
- **`join` returns a value that isn't a list unchanged** ([#234](https://github.com/roc-ops/gottp/issues/234)): `to_int | join(",")` keeps the int, where v0.1.14 gave a string.
- **A function that raises fails the parse**, as in TTP, where v0.1.14 dropped the variable or went on: `to_list | to_int` (`TypeError`: `int()` of a list) and `to_int | to_list | join(",")` (`TypeError`: `join` of ints). Convert after joining (`to_list | join(",")`), or drop `to_int`.
- **`to_ip` reads "address netmask" and fails on text that isn't an IP address.** `10.0.0.1 255.255.255.0` gives `10.0.0.1/24`, as TTP's `ip_interface` does, and `abc` fails the parse with TTP's `ValueError`, where v0.1.14 kept the text. `is_ip` now accepts IPv6 and rejects leading zeros (`010.0.0.1`).
- **`to_float` fails on text that isn't a number** (`ValueError`), as `to_ip` does on text that isn't an IP address. For a column that is sometimes text (a value with a `!` suffix, `N/A`), drop `to_float` and convert in a macro that checks the text first. gottp runs macros in Starlark, which has no `try`, so a macro written with `try: float(data) except ValueError:` doesn't compile: gottp skips the macro block with only a `GetWarnings()` warning and the value stays text. Check instead, which works the same in TTP and gottp:

  ```
  <macro>
  def safe_float(data):
      text = data.rstrip("!")
      body = text[1:] if text[:1] in ("-", "+") else text
      if body.replace(".", "", 1).isdigit():
          return float(text)
      return data
  </macro>
  ... {{ rx | macro("safe_float") }} ...
  ```

  On `1.5`, `-`, `-3.2!`, `N/A` and `.5` it gives `1.5`, `"-"`, `-3.2`, `"N/A"` and `0.5` in both. A `re=` guard before `to_float` also avoids the error, but drops the rows whose value isn't a number.
- **`{{ v | ignore }}` fails the parse** with `KeyError: 'v'`. Write `{{ ignore }}` (or `{{ ignore("regex") }}`) to skip a value.
- **`void` drops the line's match.** v0.1.14 saved the variable as `null` and kept the line's other values. Remove `void` to keep them.
- **`truncate(n)` keeps `n` words**, not `n` characters. For characters, use a macro or `re()`.
- **`raise` fails the parse** with `RuntimeError`, as in TTP; v0.1.14 dropped the variable.
- **`contains` without arguments drops the match.**
- **`append(1)`, `prepend(1)`, `truncate("1")` and a `resub` count that isn't an int fail the parse** with TTP's `TypeError`. Quote the `append`/`prepend` argument, and leave the `truncate` and `resub` numbers unquoted.
- **A bytes argument (`b"x"`) fails the compile.** Use a str.

A function that `CompileOptions.Functions` or `ParseOptions.Functions` overrides gets its call as written, unchecked. A compiled template saved by v0.1.14 binds its calls when it loads, so it gets these changes without compiling it again.

#### Integers past 64 bits

`to_int` (the match variable function and the group function) now gives an integer of any size, as Python's `int()` does ([#278](https://github.com/roc-ops/gottp/issues/278)). Code that reads its results in Go sees these types:

- match `to_int`: an `int64`; a `uint64` from 2\*\*63 to 2\*\*64-1; a `*big.Int` (from `math/big`) above 2\*\*64-1 or below -2\*\*63. Such a value used to stay a `string`.
- group `to_int=`: an `int`; a `uint64` from 2\*\*63 to 2\*\*64-1; a `*big.Int` past that.

A type switch over the results needs a `*big.Int` case (`v.String()` gives the digits). `encoding/json` writes a `*big.Int` as a JSON number, and the text formatters write its digits, as TTP does; the excel formatter writes it as a float (`1e+20`), as openpyxl does. A JSON `<vars>` or `<lookup>` value past the int64 range was already a `*big.Int`.

### Macros

Starlark macros run more of TTP's macro code, which can change the results of a template whose macros used to be skipped or failed ([#190](https://github.com/roc-ops/gottp/issues/190), [#205](https://github.com/roc-ops/gottp/issues/205), [#206](https://github.com/roc-ops/gottp/issues/206), [#228](https://github.com/roc-ops/gottp/issues/228), [#233](https://github.com/roc-ops/gottp/issues/233), [#188](https://github.com/roc-ops/gottp/issues/188), [#85](https://github.com/roc-ops/gottp/issues/85)):

- **Blocks that were skipped now run.** A `<macro>` block with top-level `if`, `for` or `while`, a top-level name assigned twice, a `while` loop, a generator expression in its own parentheses as a call's argument (`sum((x for x in y))`), adjacent string literals (`"a" "b"`) or a `\N{name}` escape compiled with a `GetWarnings()` entry and was skipped, so its macros were "not found" and the data was kept. Now the macros run. Check the templates that had such a warning. A generator expression that isn't a call's argument (`g = (x for x in y)`), which was skipped the same way, now fails the compile: write a list comprehension.
- **A macro that calls itself, or changes a module-level dict or list, runs.** It used to fail the parse (`called recursively`, `cannot insert into frozen hash table`). A block's globals start afresh for each `Parse`, so a counter counts within one parse, also when parses of one compiled template run at once.
- **`_ttp_` holds data.** `_ttp_["vars"]` and `_ttp_["global_vars"]` are the parse's variables, so a macro that read them, which failed (`key "vars" not in dict`) or, in a match variable macro, kept the value, gets the value. `_ttp_` is read-only: a macro that wrote to it, which did nothing, now fails the parse. Write the value with `record()`. Reading `_ttp_["match"]` or TTP's other functions and objects fails with an error naming the key.
- **`str(b"x")` and `repr(b"x")` are `"b'x'"`**, as in Python; `str` gave the bytes decoded (`"x"`).
- **A JavaScript group or output macro keeps its in-place changes** when it returns `undefined`, `null`, `true` or `1`. A group macro that returned `1` used to replace the record with `1`.
- **A macro passed in `ParseOptions.Functions.Macro` runs only in that `Parse`.** It stayed registered on the compiled template, so a later `Parse` without it, or a concurrent one, could run it. Pass it to every `Parse` that needs it, or use `CompileOptions.Functions.Macro`.

### YANG validation

`ParseWithValidation` checks more of RFC 7950, so a `yang=` group that was `Valid` can now have errors and be `Valid: false` ([#170](https://github.com/roc-ops/gottp/issues/170), [#171](https://github.com/roc-ops/gottp/issues/171), [#123](https://github.com/roc-ops/gottp/issues/123), [#183](https://github.com/roc-ops/gottp/issues/183)). These new errors can turn `Valid` from true to false:

- **A mandatory leaf or choice under an absent non-presence container**, `config false` ones included: `Required field 'oper' is missing in item 0` at `<path>/state`, or `Required choice '<c>' is missing: ...`. Such a container exists whenever its parent does. Add the container's nodes to the template, or, if the container is optional, make it a `presence` container: in your model, or with a `refine` on the `uses` that adds it (`refine state { presence "optional"; }`). A `deviation` that replaces the leaf's `mandatory` with `false` works too.
- **`min-elements` and `max-elements` of a list or leaf-list inside a record**: `Field 'vlans' has 5 entries, more than max-elements 4 in item 0`, and `has 0 entries, fewer than min-elements 1` for an absent list.
- **A union value that meets none of its member types' `range` or `length`**: `Field 'u' has invalid value 50 in item 0, expected a value of one of the union member types`.
- **Records that a `**` path merges, and the records `itemize` takes values from**, are now checked, so they can get any type, range, length or pattern error. A merged record is checked with what its child groups save; an itemized record of a group with child groups only for the fields it holds.

A `uses` statement's `refine` is honoured: a refine's `presence`, `mandatory false`, `if-feature`, `min-elements` and `max-elements` decide what its target needs, so a node a refine makes optional is not reported missing. A refine gottp can't apply leaves its target and the nodes under it out of these checks.

A missing list key is a new warning, which leaves `Valid` as it is: `List key 'name' is missing in 120 of 400 items (first: item 3); YANG requires it in instance data`. For a nested group it is counted per parent result (`name[N]`). With `ParseOptions.YANGStrictListKeys: true` it is an error per entry and turns `Valid` false.

One check is gone: a mandatory node under `when` or `if-feature` is no longer reported missing. Warnings now come in the same order on every run, so code that compared them as a set can compare them as a list.

### The Python-style API

`PythonParser` now works as Python TTP's `ttp()` class ([#198](https://github.com/roc-ops/gottp/issues/198), [#199](https://github.com/roc-ops/gottp/issues/199), [#311](https://github.com/roc-ops/gottp/issues/311)). Code that adds one template, then its input, then parses once gets the same results, unless the template has a `name` attribute or child templates. Check these:

- **An input goes only to the templates named `"_root_template_"`**, as TTP's `add_input` default does. It used to go to every template. A template with a `name` attribute, or child `<template>` tags, now gets no data from `AddInput`, so its results are empty: add the input with `AddInputWithOptions(data, &gottp.InputOptions{InputName: name, TemplateName: gottp.AllTemplates})`, or the template's name. `GetWarnings()` reports an input added to no template.
- **An input goes only to the templates added before it.** Call `AddTemplate` first. An input added before any template is parsed by none.
- **Results add up across `Parse` calls**, as in TTP: a second `Parse` adds its results to the first's. Call `ClearResult()` before parsing new data if you read `Result()` after each parse.
- **Variables added before a template are defaults** that the template's `<vars>` override. Variables added after the template still override its `<vars>`. Call `AddVars` after `AddTemplate` to keep the old precedence.
- **`ClearInput` also clears the template's own `<input>` data**, so a later `Parse` reads only inputs added after it.
- **`AddInput` returns an error**, and reads a file or directory when the data is the path of one; a parser made with `ParserOptions{Sandbox: true}` takes the data only as text. Calls that ignore the result still compile; a method value of type `func(string, string)` doesn't. It returns an error wrapping `gottp.ErrInputNotBound` when the input goes to no template (`errors.Is(err, gottp.ErrInputNotBound)`), where TTP logs and goes on; ignore that error to keep TTP's behaviour.
- **`ClearInput` and `ClearResult` take template names** (`ClearInput(names ...string)`); calls with none clear every template, as before, but a method value of type `func()` no longer compiles.
- **`AddTemplate` with a directory** adds each file in it as a template ([#296](https://github.com/roc-ops/gottp/issues/296)); it used to fail.

#### `ValidateTemplate`

`ValidateTemplate` now compiles the template and returns `CompileTemplate`'s error ([#245](https://github.com/roc-ops/gottp/issues/245)), so it costs as much as `CompileTemplate`. It used to return an error only for text without a `<template>` or `<group>` tag, so it now rejects broken templates it passed, and accepts text with no tag (top-level match variables, as TTP does). `ValidateTemplateWithOptions` also returns the warnings.

### Saved compiled templates

Compile templates saved with `SaveCompiledTemplate` by v0.1.14 again from their text, and save them again. A saved template still loads, but:

- **Cerberus schemas** whose rule order matters (a field with `dependencies`, `schema`, `items`, `anyof` or the like and another rule after it, such as `{'a': {'schema': {...}, 'maxlength': 1}}`) fail every parse, with an error telling to recompile, since a saved template doesn't keep the written order of its `<vars>` dicts.
- **`<vars>` and `<lookup>` tables** keep the data they loaded when they were compiled, so they don't get the new CSV keys or `add_field` behaviour.
- **`<input>` bodies** were read when the template was compiled, so their parameters apply only after compiling again. The files an input's `url` names are read in either case.
- **Output function attributes** (`traverse=` and the others) run after the `functions` and `macro` attributes, in alphabetical order, instead of in the tag's order.
- **An unnamed child template** gets its index name when it loads; a save can't tell it from a child really named `_root_template_`.

A template with child templates gets the new result shape, and match function calls are bound to TTP's arguments when the template loads, without compiling it again.

## Upgrading to v0.1.14

v0.1.14 makes GoTTP's matching and results follow Python TTP 0.10.1 much more closely. Several changes alter the results of existing templates. Re-run your templates against known inputs before you upgrade, and read `CompiledTemplate.GetWarnings()`: many templates that now behave differently also produce a warning. This section lists the changes most likely to affect you; [CHANGELOG.md](../CHANGELOG.md#v0114---2026-11-29) lists every change, and its Breaking changes section the ones most likely to change a working template.

Templates saved with `SaveCompiledTemplate` keep the regexes they were compiled with. Compile them again from the template text to get the new matching.

### Matching

- **Captures keep trailing whitespace** ([#33](https://github.com/roc-ops/gottp/issues/33)). `{{ x | re(".*") }}` on `a 1  ` gives `"1  "`; it used to give `"1"`. A trailing `{{ ignore(".*") }}` now matches a line with trailing whitespace. Add `| strip` (or `rstrip`) where you relied on the trimming.
- **Indented template lines match the exact indent** ([#30](https://github.com/roc-ops/gottp/issues/30)). A template line indented by two spaces used to match any indent. Now it matches exactly two spaces, and a tab matches only a tab. Make the template's indent match the data. Whitespace inside a line still matches any run of spaces and tabs.
- **A template with no tags keeps its first line's indent.** ` Core {{ c }}` matches ` Core 1` but not `Core 1`.
- **Blank data lines are matched** ([#162](https://github.com/roc-ops/gottp/issues/162)). A template line whose regex can match the blank line now matches it: `{{ x | re(".*") }}` matches an empty line, and `_line_` or `re("[ ]+")` matches a line of only spaces.
- **One template line per data line.** When several template lines match the same data line, only one is used, as in TTP. A `_start_` line wins first, then other start lines, then ordinary and `_end_` lines (`_end_` first), then `_line_` lines.
- **Regexes are Python's** ([#151](https://github.com/roc-ops/gottp/issues/151)). `\d`, `\s` and `\w` match Unicode characters. `{,n}` is a repeat count (it was literal text), and `[[:alpha:]]` is a set of characters followed by `]`, not a POSIX class. Strings in function arguments use Python's escapes.

### Functions and Arguments

- **Function arguments are Python literals.** `default(False)` is `false`, `default(5)` is the number `5`, and `equal(1)` no longer matches the text `1` until `to_int` turns it into a number. A broken call (an unterminated quote, unbalanced brackets, `f(a,,b)`) is a compile error.
- **`upper`, `lower`, `strip`, `lstrip`, `rstrip`, `split`, `replace`, `startswith` and `endswith` are Python's `str` methods.** `split()` without an argument splits on whitespace; it used to split on `,`. `split` no longer trims each part. `strip(chars)` strips those characters.
- **A `|` inside quotes splits the function chain**, as in TTP, and now warns. `re("UP|DOWN")` is two broken calls. Put the regex in `<vars>` and pass its name.
- **Unknown function names warn and are skipped**, including the TTP functions GoTTP doesn't support (group `lookup` and `str_to_unicode`; output `validate`). Written as attributes (`lookup="..."`, `<output validate="..."/>`), these are skipped without a warning ([#251](https://github.com/roc-ops/gottp/issues/251)).
- **Several `re()` or pattern names on one variable are alternatives**, as in TTP. GoTTP used to use the first.

### Groups and Results

- **Defaults are filled before group functions run**, and group function attributes run in template order.
- **`record=` no longer merges records**; it records the variable for later groups, as TTP's `record` does.
- **A group macro's in-place changes are kept.** A group macro returning `False` drops the record; `True` or `None` keeps it with its changes.
- **Child group functions no longer see the parent's values.** A child's `default=`, `contains_val=`, `exclude_val=`, `macro=` and `set=` resolve names against template variables, recorded values and the parse's vars, as in TTP. `record` a parent value in the parent to use it in a child.
- **Child groups only see their parent's region** of the input, and records are saved at their own paths, as in TTP.
- **Values on an `_end_` line are discarded**, and matches past the last `_end_` are dropped.
- **A repeated start line starts a new record**, and a start line rejected by a condition ends the current record.
- **Top-level anonymous groups have TTP's result shape** (one more list level), and every input keeps its own entry.
- **Text outside any `<group>`** is parsed only in a template with no XML tags at all.
- **There is no line-gap limit.** A line more than 100 lines after its record's start line is now added to the record.
- **`_headers_` is new** ([#68](https://github.com/roc-ops/gottp/issues/68)). `{{ _headers_ }}` parses fixed-width tables, with TTP's rules. Some templates that compiled before now fail: another variable on the `_headers_` line, or two headers with the same name.

### API

- **`Parse` no longer validates YANG** ([#58](https://github.com/roc-ops/gottp/issues/58)). `CompiledTemplate.Parse` and `Runtime.Parse` used to run YANG validation and drop the results. They now ignore `ParseOptions.YANGModules`. Use `ParseWithValidation` to get `ValidationResults`. See [YANG Validation](USER_GUIDE.md#yang-validation).
- **YANG validation is stricter.** `pattern`, `enumeration` and `identityref` are checked. Leaves under `choice`/`case` are type-checked, and only one case may be present. A `yang=` path one level too high (the container instead of the list) is an error. Integer leaves reject fractions. `length` counts characters.
- **`ParseStream` refuses more templates.** Templates that use group features the streaming path doesn't implement, or a `yang=` group with `YANGModules` set, now return `*TemplateNotStreamableError` instead of streaming records that differ from `Parse`.
- **The Python-style API keeps every input**, even under a repeated name ([#192](https://github.com/roc-ops/gottp/issues/192)).
- **Source maps**: a match's `EndCol` includes the line's trailing whitespace.

## Migrating from Python TTP

### Stateless Design

**Python TTP** (stateful):

```python
from ttp import ttp

parser = ttp()
parser.add_template(template)
parser.add_input(data)
parser.parse()
result = parser.result()
parser.clear_input()  # Must reset for next parse
```

**GoTTP** (stateless):

```go
import "github.com/roc-ops/gottp"

// Compile once
compiled, _ := gottp.CompileTemplate(template)

// Parse multiple times - no reset needed
result1, _ := compiled.Parse(gottp.Inputs{"input": data1}, nil, nil)
result2, _ := compiled.Parse(gottp.Inputs{"input": data2}, nil, nil)
```

### Python-Style API

GoTTP also has a stateful API close to TTP's. Note the argument order of `AddInput`: the data comes first, then the input name.

```go
parser := gottp.NewParser()
if err := parser.AddTemplate(template); err != nil {
	log.Fatal(err)
}
if err := parser.AddInput(data, "Default_Input"); err != nil {
	log.Fatal(err)
}
if err := parser.Parse(); err != nil {
	log.Fatal(err)
}
result := parser.Result()
parser.ClearInput()
parser.ClearResult()
```

As in TTP, `AddTemplate` reads a template file when its argument is the path of one, absolute, relative to the working directory or inside the `TTP_TEMPLATES_DIR` directory, in that order; otherwise the argument is the template text. A directory adds each file in it as a template, as in TTP, in name order where TTP takes the file system's order. `CompileTemplate` takes template text only, never a path. Neither is safe for template text from an untrusted source: in either, a template's `<extend template=...>`, `<vars include=...>`, `<lookup include=...>`, `<input url=...>` and group `input=` read any file the process can, and the file's text can show in warnings, results and errors, as in TTP. A parser made with `NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})` reads `AddTemplate`'s argument only as template text and refuses such reads (see [Templates from an untrusted source](#templates-from-an-untrusted-source)).

`PythonParser` has a method for each of `ttp()`'s, with TTP's keyword arguments in an options struct:

| Python TTP | gottp |
|---|---|
| `ttp(vars=v, base_path=b)` | `NewParserWithOptions(&gottp.ParserOptions{Vars: v, BasePath: b})` |
| `ttp(template=t, data=d)` | `AddTemplate(t)`, then `AddInputWithOptions(d, &gottp.InputOptions{TemplateName: gottp.AllTemplates})` |
| `add_template(t, template_name=n, filters=f)` | `AddTemplateWithOptions(t, &gottp.TemplateOptions{Name: n, Filters: f})` |
| `add_input(d, input_name=i, template_name=n, groups=g)` | `AddInputWithOptions(d, &gottp.InputOptions{InputName: i, TemplateName: n, Groups: g})` |
| `set_input(...)` | `SetInput(d, &gottp.InputOptions{...})` |
| `clear_input(template_name=n)` | `ClearInput(n)` |
| `add_vars(v)` | `AddVars(v)` |
| `add_lookup(name, text_data=..., include=..., load=..., key=...)` | `AddLookup(name, &gottp.LookupOptions{...})` |
| `add_function(fun, scope, name)` | `AddFunction(fn, scope, name)`, with a `MatchFunc`, `GroupFunc`, `InputFunc`, `OutputFunc`, `MacroFunc`, `FormatterFunc` (`formatters`), `ReturnerFunc` (`returners`) or `VariableFunc` (`variable`) |
| `get_template()`, `get_input_load()` | `GetTemplate()`, `GetInputLoad()` |
| `parse()` | `Parse()` |
| `result()`, `result(structure="dictionary")` | `Result()`, `ResultDictionary()` |
| `result(templates=..., structure=..., format=..., returner=..., functions=...)` | `ResultWithOptions(&gottp.ResultOptions{...})` |
| `clear_result(templates=...)` | `ClearResult(names...)` |

It works as TTP does: an input goes only to the templates already added whose name is the one given (`"_root_template_"` by default, `gottp.AllTemplates` for every one), so a template with a `name` attribute or child templates needs its name or `AllTemplates`; variables added before a template are defaults its `<vars>` override, and those added after override them; a lookup goes to the templates already added; and results add up across `Parse` calls until `ClearResult`. As in TTP, `AddInput` reads a file or directory when its data is the path of one. `parse(one, multi)` has no counterpart (gottp parses in the calling goroutine), nor does `add_function`'s `add_ttp`. `ttp()`'s `dynamic_path_key_to_int` is `ParserOptions.DynamicPathKeyToInt`: the results keep string keys, and the json, yaml and pprint formatters write TTP's int keys ([#385](https://github.com/roc-ops/gottp/issues/385)).

### Templates from an untrusted source

TTP has no way to stop a template from reading files or writing them. gottp adds one, off by default: compile with `CompileOptions{Sandbox: true}` (the Python-style API: `NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})`). The compile then fails, with an error that matches `gottp.ErrSandbox` and names the tag, on a template that would:

- read files: `<extend template=...>`, `<vars include=...>`, `<lookup include=...>`, `<input url=...>` (and so look in `TTP_TEMPLATES_DIR`);
- write files: `returner="file"`, and `format="excel"` with `update`, which reads the workbook it updates;
- use the network: `returner="syslog"`, and the `dns` and `rdns` match functions;
- print: `returner="terminal"`, the `print` match function and the `test` input function;
- run Python: `<macro language="python">`.

A group's `input=` then names only an input you pass to `Parse`, never a file, and a Starlark macro's `print` prints nothing. `AddTemplate` reads its argument only as template text, and fails with `ErrSandbox` for one line that looks like a path (a `/` or `\`, `.ttp` or `.txt` at the end, or `ttp://` at the start, with no tag or match variable); it decides from the text alone, so the error doesn't tell whether the file exists. A custom function you give in `CompileOptions.Functions` is allowed whatever its name. The option is saved with the template; load bytes from an untrusted source with `LoadCompiledTemplateWithOptions(data, format, &gottp.CompileOptions{Sandbox: true})`, which checks them as the compile checks text. It doesn't bound a parse's time or memory.

```go
ct, err := gottp.CompileTemplateWithOptions(untrusted, &gottp.CompileOptions{Sandbox: true})
if errors.Is(err, gottp.ErrSandbox) {
    // the template asked for a side effect
}
```

### Result Shape

- `CompiledTemplate.Parse` returns a list with one item per input: `[{"interfaces": [...]}]`. TTP's `result()` wraps that in one more list, one item per template: `[[{"interfaces": [...]}]]`. `PythonParser.Result()` returns TTP's shape.
- With `<template results="per_template">`, `Parse` returns the merged dict, not a list.
- A template with child `<template>` tags (or several top-level `<template>` tags) gives one result per child template, as TTP's `result()` does: `Parse` returns `[[{"interfaces": [...]}], [{"vlans": [...]}]]`, one item per child, each that child's results. `ParseOptions{Structure: "dictionary"}` and `PythonParser.ResultDictionary()` key them by template name, as `result(structure="dictionary")` does, and `Structure: "flat_list"` gives `result(structure="flat_list")`'s one list. Each child has its own inputs, vars, lookups, macros and outputs. With `PythonParser`, the own results of a root template that has groups of its own (which TTP ignores) come after every added template's results, so the templates TTP has keep its positions.
- Go's `encoding/json` sorts map keys. TTP keeps insertion order; `KeyOrder` (`ParseOptions.KeyOrder`, `PythonParser.KeyOrder()`) gives it.

### Templates

GoTTP reads TTP templates, and most give the same results. These are the differences you are most likely to meet. The full list, with tests, is in [KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md).

- **Regexes run on RE2.** Backreferences and lookaround fail to compile.
- **`\r` is removed** from the end of each data line. With CRLF input, TTP's `.*` captures the `\r`; GoTTP's doesn't.
- **`default()` without a regex** keeps a lazy `.*?` regex, so it also matches an empty or missing last column. TTP uses `WORD` and drops the line. Next to a variable that can match spaces, gottp tries TTP's regex first.
- **`set()` on a line with text** after a capturing variable is applied whenever the line matches, and text or variables after a `set()` variable must match too, and capture. TTP applies `set()` only when the line is exactly that text, and ends the line's regex at the `set()` variable. A line of only text and `set()` variables matches only its text in both. GoTTP warns where the two differ.
- **`{{ _start_ | re(...) }}`** applies the `re()`. TTP ignores it.
- **`_ttp_` in macros** holds `vars`, `global_vars`, `macro` and `python_major_version`, read-only, but not TTP's functions (`_ttp_["match"]["to_ip"]`) or Python objects ([#206](https://github.com/roc-ops/gottp/issues/206)).
- **`format="n2g"` draws only yEd diagrams** ([#277](https://github.com/roc-ops/gottp/issues/277)): the draw.io module, `algo` layouts and SVG nodes fail the parse. Output `validate_yangson` reports the last line of TTP's traceback as its `exception`, and fails the parse where gottp can't decide what yangson does ([#276](https://github.com/roc-ops/gottp/issues/276)).
- **Cerberus validation** (group `validate` and `cerberus`, output `validate`) fails the compile for a schema Cerberus rejects, where TTP raises when the function runs, for a schema with Python code in it, such as a lambda for `coerce`, and for a `regex` Go's RE2 can't express; a record with two fields of a rename chain or collision, whose renamed result depends on the record's field order, fails the parse ([KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md#cerberus-validation)).
- **A top `<template>` with child templates and groups of its own** has its own tags (its `<input>` tags included) parsed as a template of their own, the last item of the results, after the children's, where TTP ignores them. The children's results are TTP's, in TTP's positions. A child's own child templates are part of that child; TTP drops them ([KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md)). `GetWarnings()` names the case.
- **`<extend>`** keeps template content that TTP drops while it expands the tag: the template lines after the tag, an `<extend>` right after one that adds no tags, and the `<vars>`, `<input>`, `<lookup>`, `<output>` and `<macro>` tags of a template that an extended template extends ([KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md)).
- **Short tag names** (`<o>`, `<out>`, `<i>`, `<in>`, `<v>`, `<g>`, `<grp>`) are tags only where their long form would make sense. In a data line (`<i>` inside a group, `{{` in an attribute TTP doesn't read such as `id`, a `<g>` among markup lines such as `<svg>`, other text on the line) or a `<macro>`, `<doc>`, `<input>`, `<vars>` or `<lookup>` body they are template text, as in v0.1.14, and `GetWarnings()` names the line; TTP reads them as tags and fails or gives other results. If the short tags left don't all nest as XML tags, all of them are text. Check `GetWarnings()` for a template with `<i>`, `<g>` or `<o>` in its data lines.
- **`format="yaml"`** writes an address from `to_ip`/`to_net` as a plain string, where TTP writes a `!!python/object/apply:ipaddress...` tag (pprint: `IPv4Interface(...)`); otherwise its text is PyYAML's.
- **A group's `output=` with `results="per_template"`** and several inputs: gottp keeps every input's records in the first item of the result and adds the group's output results after it. TTP adds the later inputs' records to the last group output result.

Compile each template and read `GetWarnings()`. GoTTP warns about many constructs it reads differently from TTP, or not at all.

### Functions

Most TTP match, group, input and output functions are available with the same names and arguments. The exceptions are the unsupported functions listed above. See `docs/source/Match Variables/Functions.rst` and `docs/source/Groups/Functions.rst`.

`IP`, `IPV6`, `MAC`, `PREFIX`, `WORD`, `PHRASE`, `ORPHRASE`, `DIGIT` and `ROW` are patterns, as in TTP: `{{ ip | IP }}` sets the regex, it doesn't validate the value after matching.

### Macros

A TTP `<macro>` usually runs unchanged. GoTTP runs a `<macro>` without a `language` attribute as Starlark, with Python built-ins added (`round`, `isinstance`, `sum`, `map`, `filter`, `divmod`, `pow`, `hex`, `bin`) and some Python-only syntax read as Python. You don't need to add a `language` attribute.

**Python TTP**:

```xml
<macro>
def process(data):
    return data.upper()
</macro>
```

**GoTTP**: the same text.

Macros that won't run:

- macros that use TTP's functions or objects through `_ttp_` (`_ttp_["match"]["to_ip"]`, `_ttp_["results_object"]`), or write to `_ttp_` ([#206](https://github.com/roc-ops/gottp/issues/206)); reading `_ttp_["vars"]` and `_ttp_["global_vars"]` works
- macros that use f-strings, `import`, `try`, `with`, classes or the other syntax Starlark lacks ([#228](https://github.com/roc-ops/gottp/issues/228)). The block is skipped, and `GetWarnings()` says why.

gottp doesn't run `language="python"` macros ([#104](https://github.com/roc-ops/gottp/issues/104)): the template compiles with a warning, and a parse that calls one fails with `ErrPythonMacro`. While the template has such a block, a call of a macro no block defines fails too, where TTP skips it. Rewrite such macros for Starlark, or as Go functions with `CompileOptions.Functions.Macro`. See [Macro Tag](source/Macro%20Tag/).

GoTTP also runs JavaScript macros (`language="javascript"`). TTP doesn't have them.

### Migration Steps

#### Step 1: Install GoTTP

```bash
go get github.com/roc-ops/gottp
```

#### Step 2: Convert Your Code

**Before (Python)**:

```python
from ttp import ttp

parser = ttp(data="config.txt", template="template.txt")
parser.parse()
result = parser.result(format="json")
print(result)
```

**After (Go)**:

```go
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/roc-ops/gottp"
)

func main() {
	template, err := os.ReadFile("template.txt")
	if err != nil {
		log.Fatal(err)
	}

	compiled, err := gottp.CompileTemplate(string(template))
	if err != nil {
		log.Fatal(err)
	}
	for _, w := range compiled.GetWarnings() {
		log.Println("warning:", w)
	}

	data, err := os.ReadFile("config.txt")
	if err != nil {
		log.Fatal(err)
	}

	result, err := compiled.Parse(gottp.Inputs{"Default_Input": string(data)}, nil, nil)
	if err != nil {
		log.Fatal(err)
	}

	jsonData, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(jsonData))
}
```

#### Step 3: Compare the Results

Run both on the same inputs and compare. Remember that `Parse` returns one list level less than TTP's `result()`.

#### Step 4: Compile Once

```go
// Compile once at startup
var compiled *gottp.CompiledTemplate

func init() {
	template, err := os.ReadFile("template.txt")
	if err != nil {
		log.Fatal(err)
	}
	compiled, err = gottp.CompileTemplate(string(template))
	if err != nil {
		log.Fatal(err)
	}
}

// Use in request handlers - no state to manage
func handleRequest(data string) (interface{}, error) {
	return compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
}
```

### Common Patterns

#### Batch Processing

**Python TTP**:

```python
parser = ttp(template=template)
for data in data_list:
    parser.clear_input()
    parser.clear_result()
    parser.add_input(data)
    parser.parse()
    process(parser.result())
```

**GoTTP**:

```go
compiled, _ := gottp.CompileTemplate(template)
for _, data := range dataList {
	result, _ := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	process(result)
}
```

#### Concurrent Processing

**Python TTP** (multiprocessing):

```python
from multiprocessing import Pool

def parse_data(data):
    parser = ttp(data=data, template=template)
    parser.parse()
    return parser.result()

with Pool() as pool:
    results = pool.map(parse_data, data_list)
```

**GoTTP** (goroutines):

```go
compiled, _ := gottp.CompileTemplate(template)

var wg sync.WaitGroup
results := make([]interface{}, len(dataList))

for i, data := range dataList {
	wg.Add(1)
	go func(idx int, d string) {
		defer wg.Done()
		result, _ := compiled.Parse(gottp.Inputs{"Default_Input": d}, nil, nil)
		results[idx] = result
	}(i, data)
}

wg.Wait()
```

#### Saving Compiled Templates

TTP reads template text each time. GoTTP can also save a compiled template:

```go
compiled, _ := gottp.CompileTemplate(template)
data, _ := gottp.SaveCompiledTemplate(compiled, "gob")
os.WriteFile("template.gob", data, 0644)

data, _ = os.ReadFile("template.gob")
compiled, _ = gottp.LoadCompiledTemplate(data, "gob")
```

### Troubleshooting

**A template doesn't match.** Check the indent of each template line against the data: it must match exactly. Read `GetWarnings()`. Check the differences listed above.

**A value has trailing spaces.** Greedy captures keep them, as in TTP. Add `| rstrip`.

**A function doesn't work.** Read `GetWarnings()`: unknown and unsupported functions are reported there and skipped.

**A macro doesn't run.** Read `GetWarnings()`: a macro block that fails to compile as Starlark is skipped. Check the macro name and that it doesn't read `_ttp_`.

### Getting Help

- The [User Guide](USER_GUIDE.md)
- The [examples](../examples/)
- The [API documentation](https://pkg.go.dev/github.com/roc-ops/gottp)
- [KNOWN_DIFFERENCES.md](../test/comparison/KNOWN_DIFFERENCES.md)

### Feature Parity

| Feature | Python TTP | GoTTP | Notes |
|---------|------------|-------|-------|
| Template syntax | ✅ | ✅ | See the differences above |
| Match, group, input, output functions | ✅ | ✅ | Except group `str_to_unicode`, and the `n2g` formatter's draw.io module and layouts |
| Python macros | ✅ | ⚠️ | Run as Starlark; `_ttp_` has no TTP functions or objects; some syntax unsupported |
| JavaScript macros | ❌ | ✅ | GoTTP only |
| Go functions | ❌ | ✅ | `CompileOptions.Functions` / `ParseOptions.Functions` |
| Template extension | ✅ | ✅ | gottp keeps some template content TTP drops; `ttp://` paths aren't read from the ttp_templates package |
| YANG validation | `validate_yangson` | `validate_yangson`, `ParseWithValidation` | `ParseWithValidation` (group `yang=`) is gottp's own; see the User Guide |
| Stateless parsing | ❌ | ✅ | |
| Saved compiled templates | ❌ | ✅ | gob, JSON, YAML |
| Streaming | ❌ | ✅ | `ParseStream` |
| Concurrent parsing | ⚠️ | ✅ | Goroutines |
