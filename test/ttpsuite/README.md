# TTP 0.10.1 test suite

Python TTP 0.10.1's own test suite (`test/pytest` in [dmulyalin/ttp](https://github.com/dmulyalin/ttp)), replayed through gottp. This is the compliance measure for the baseline (#60).

Current result (Baseline v0.1.14: #68, #136, #121, #139, #76, #87, #155, #167, #112, #97, #147, #192, #146, #203, #71, #66, #72, #159, #140, #67, #154, #165, #166, #151, #168, #135, #169, #182, #191, #194, #73, #212, #200, #208, #187, #197, #209; v0.2 TTP parity: #98, #110, #102, #255, #101, #262, #80, #145, #254, #266, #273, #274, #275, #74, #93, #202, #239, #95, #268, #288, #77, #281, #96, #247, #250, #289, #299, #246, #94, #240, #211, #296, #196, #220, #261, #234, #278, #222, #235, #75, #298, #244, #305, #317, #243, #248, #290, #318, #92, #217, #85, #188, #190, #205, #206, #228, #233, #215, #216, #224, #225, #291, #177, #181, #218, #219, #226, #227, #114, #195, #259; v0.3 TTP parity: #324, #325, #326, #327, #328, #329, #352, #357, #351, #270, #286, #293, #297, #302, #303, #308, #310, #347, #315, #322, #380, #381, #306, #336, #369, #370, #307, #242, #276, #394, #395, #373, #393, #337, #403, #265, #316, #371, #385, #399, #400, #383, #376, #377, #396, #277, #355, #272, #402, #406, #407, #412, #413, #416, #343):
Current result (Baseline v0.1.14: #68, #136, #121, #139, #76, #87, #155, #167, #112, #97, #147, #192, #146, #203, #71, #66, #72, #159, #140, #67, #154, #165, #166, #151, #168, #135, #169, #182, #191, #194, #73, #212, #200, #208, #187, #197, #209; v0.2 TTP parity: #98, #110, #102, #255, #101, #262, #80, #145, #254, #266, #273, #274, #275, #74, #93, #202, #239, #95, #268, #288, #77, #281, #96, #247, #250, #289, #299, #246, #94, #240, #211, #296, #196, #220, #261, #234, #278, #222, #235, #75, #298, #244, #305, #317, #243, #248, #290, #318, #92, #217, #85, #188, #190, #205, #206, #228, #233, #215, #216, #224, #225, #291, #177, #181, #218, #219, #226, #227, #114, #195, #259; v0.3 TTP parity: #324, #325, #326, #327, #328, #329, #352, #357, #351, #270, #286, #293, #297, #302, #303, #308, #310, #347, #315, #322, #380, #381, #306, #336, #369, #370, #307, #242, #276, #394, #395, #373, #393, #337, #403, #265, #316, #371, #385, #399, #400, #383, #376, #377, #396, #277, #355, #272, #402, #406, #407, #412, #413, #416, #414, #409, #410, #382):

```
go test ./test/ttpsuite -v | grep -E 'suite:|repros:|parity:|snapshots:'
```

```
TTP 0.10.1 suite: pass 198 / skipped-by-issue 1 / design 6 of 205
gottp repros: pass 1085 / skipped-by-issue 2 / design 36 of 1123
source-map parity: same 1279 / diverge 0 of 1279
stream snapshots: 828 streamable of 1279 cases
TTP 0.10.1 suite: pass 199 / skipped-by-issue 0 / design 6 of 205
gottp repros: pass 1124 / skipped-by-issue 0 / design 37 of 1161
source-map parity: same 1317 / diverge 0 of 1317
stream snapshots: 841 streamable of 1317 cases
```

The Go tests need no Python, so they run in plain `go test ./...` and in CI. There are six:

- `TestTTPSuite`: TTP's own 205 cases against TTP 0.10.1's results (below).
- `TestGottpRepros`: gottp bug repros against TTP 0.10.1's results ([gottp repros](#gottp-repros)).
- `TestSourceMapParity`: every case from both, plus the gottp-only cases in `testdata/sourcemap-parity`, parsed with source maps off and on, must give the same data and key fields ([Source-map parity](#source-map-parity)).
- `TestSourceMapSnapshots`: the source map of every parity case must match its snapshot in `testdata/sourcemap-snapshots` ([Source-map snapshots](#source-map-snapshots)).
- `TestStreamSnapshots`: what `ParseStream` emits for every parity case it accepts must match its snapshot in `testdata/stream-snapshots`, and the streamed records must be the records `Parse` returns ([Stream snapshots](#stream-snapshots)).
- `TestOutputResultShape`: result shapes of `<output>` and of a group's `output=` that a repro can't hold (two templates, `returner="terminal"`, which prints), against TTP 0.10.1's results written into the test (#98, #110).

## How it works

- `testdata/cases/<module>.json` holds 205 cases, one file per TTP test module. Each case has the template, the inputs, the TTP test it came from (`source`) and the result Python TTP 0.10.1 returned (`expected`). A case with `method` (`get_template` or `get_input_load`) calls that method instead of parsing, and `expected` is what TTP's method returned; the source-map and stream tests leave such a case out.
- `ttpsuite_test.go` runs each case as a subtest through gottp's Python-style API (`NewParser`, `AddTemplate`, `AddInput`, `Parse`, `Result`) with the working directory set to a temporary copy of `testdata/pytest`, so the templates' `./assets/...` paths resolve and an output with `returner="file"` writes into the copy, not the repository (`record.py` runs TTP in a copy too). The result is compared **strictly**: there is no list-unwrapping normalization, because that normalization hid #62. (`test/comparison` is strict too now, except for the tests in its `looseListLevels` table.)
- A case whose result matches is also checked for key order (`key_order_test.go`, #414): each dict of the result must give its keys (`PythonParser.KeyOrder`) in the order the recorded JSON has them, which is the order TTP's dicts had them, as `record.py` writes them with `json.dump` without sorting. A difference is a failure (`key order (#414): ...`), listed in `known_failures.json` like any other. `record.py expect --check` compares the recorded JSON with its key order too.
- `known_failures.json` lists every case that doesn't match yet. `issue` is the issue its first strict difference belongs to, `also` lists issues the case hits after that, and `reason` is one line. A reason starting with `design:` marks a deliberate difference.
- The test fails when a case differs and isn't listed, when a listed case passes ("remove it from known_failures.json"), and when the table names a case that doesn't exist. So the table can't go stale: fixing an issue makes its cases fail until their entries are removed.
- `TTPSUITE_REPORT=/tmp/report.json go test ./test/ttpsuite` writes every case's outcome, first difference and gottp result, for triage (`TTPSUITE_REPROS_REPORT` does the same for the repros).

## gottp repros

`testdata/gottp-repros/` holds minimal repros of gottp bugs: `NAME.ttp` (template), `NAME.txt` (the `Default_Input` data) or `NAME.inputs.json` (several inputs: a list of `{"name", "data"}`, added in order, each with an optional `"template_name"` for TTP's `add_input`) and `NAME.expected.json` (Python TTP 0.10.1's result, written by `record.py expect`). An optional `NAME.options.json` (`{"structure": "dictionary"}`) gives the `structure` argument of TTP's `result()`, and the Go runner then calls `ResultDictionary()`; `{"method": "get_template"}` (or `"get_input_load"`) calls that method instead of parsing, as a suite case's `method` does. `"vars"` is TTP's `ttp(vars=...)` (`ParserOptions.Vars`), `"vars_after"` an `add_vars` after the template is added (`AddVars`), and `"dynamic_path_key_to_int": true` TTP's `ttp()` argument (`ParserOptions.DynamicPathKeyToInt`); the source-map and stream tests, which parse with `CompiledTemplate`, leave out a repro that sets any of them. A repro of a template with child `<template>`s gives its inputs `"template_name": "_all_"`: TTP's `add_input` adds data to the top template by default, which TTP drops when it has child templates, while gottp's `AddInput` adds it to every template, so the Go runner accepts only `""` and `"_all_"` as `template_name` and fails the repro on any other value. The case name is `gottp-repros/NAME`; `NAME` starts with the issue number. `TestGottpRepros` runs them like the suite cases, through the Python-style API, and they share `known_failures.json`, so each one turns on when its issue is fixed. To add one, write the `.ttp` and the `.txt` (or `.inputs.json`) and run `record.py expect`. A template that a repro `<extend>`s, or a file or directory that it reads (an `<input url=...>`, a group's `input=`, a template given as a path), is `NAME.extended` in the same directory: both runners copy those files and directories to `../gottp-repros/` beside the copy of `testdata/pytest` they run in, so the repro names it `../gottp-repros/NAME.extended`. A repro that reads a directory with several files keeps its result independent of their order (`results="per_template"` with a dynamic path, or filters that keep one file), since TTP takes the file system's order and gottp sorts the names; the key order of such a dynamic path still follows the files, so those repros are `design:` (#414). An optional `NAME.env.json` sets environment variables for the repro, like a suite case's `env`: an object whose values are paths relative to `testdata/pytest` (`{"TTP_TEMPLATES_DIR": "../gottp-repros"}`).

| Repro | Issue |
|---|---|
| `issue28_parent_start_line_without_variables` | passes; #28 is fixed |
| `issue29_joinmatches_on_start_line` | passes; #29 is fixed |
| `issue30_indented_line_matches_any_indentation` | passes; #30 is fixed |
| `issue31_ignore_vars_name` | passes; #31 is fixed |
| `issue32_one_line_fills_several_template_lines` | passes; #32 is fixed |
| `issue33_trailing_ignore_with_trailing_whitespace` | passes; #33 is fixed |
| `issue33_vlan_name_keeps_trailing_space` | passes; a greedy `re()` keeps the line's trailing space (#33) |
| `issue33_re_dotstar_keeps_trailing_spaces` | passes; `re(".*")` keeps trailing spaces (#33) |
| `issue33_exact_space_trailing_whitespace` | passes; an `_exact_space_` line allows trailing whitespace (#33) |
| `issue33_untagged_indented_first_line_matches` | passes; a template with no tags keeps its first line's indent (#33) |
| `issue33_untagged_indented_first_line_no_unindented_match` | passes; ...so it doesn't match the line without the indent (#33) |
| `issue33_untagged_leading_blank_lines_keep_indent` | passes; leading blank lines are dropped, the first real line keeps its indent (#33) |
| `issue34_split_joinmatches` | passes; #34 is fixed |
| `issue35_strip_characters_argument` | passes; #35 is fixed |
| `issue36_unknown_function_falls_back_to_str_method` | passes; #36 is fixed (refactor F2: Python type methods) |
| `sourcemap_void_group` | passes; covers `void` for source-map parity (#108) |
| `issue60_first_line_starts_record_after_start_indicator` | passes; the first line starts a record even after a `_start_` line (refactor B, #60) |
| `issue60_table_tail_line_is_ordinary` | passes; a `method="table"` line after a child group is not a start pattern (#60) |
| `issue60_tail_start_line_starts_own_record` | passes; a `_start_` line after a child group starts its own record (#60) |
| `issue128_end_line_values_are_saved` | passes; #128 is fixed |
| `issue128_end_line_values_no_children` | passes; #128 in a group without children |
| `issue60_asm_table_first_pattern_wins` | passes; in a `method="table"` group the first matching line wins (#60) |
| `issue88_itemize_child_group` | passes; #88 is fixed (`itemize` on a child group) |
| `issue88_itemize_path_argument` | passes; #88 is fixed (`itemize` path argument) |
| `issue89_anonymous_child_groups` | passes; #89 is fixed (anonymous child groups are separate records) |
| `issue89_group_with_only_child_groups` | passes; #89 is fixed (a group with only child groups) |
| `issue91_child_group_defaults_without_match` | passes; #91 is fixed (a child group's defaults without a match) |
| `issue99_record_and_set_across_groups` | passes; #99 is fixed |
| `issue100_void_sibling_startempty_joinmatches` | passes; #100 is fixed |
| `issue118_joinmatches_stops_at_sibling_start` | passes; #118 is fixed |
| `issue119_second_start_line_stays_in_own_section` | passes; #119 is fixed |
| `issue120_sibling_groups_same_name` | passes; #120 is fixed |
| `issue162_user_lazy_re_default_matches_blank` | passes; #162 is fixed (a lazy `re()` with `default()` matches a blank line) |
| `issue112_group_chain_list_var` | passes; a group `chain=` naming a `<vars>` list written over several lines (#112) |
| `issue112_group_functions_list_var` | passes; the same for `functions=`, with a trailing comma (#112) |
| `issue112_group_chain_list_item_with_pipe` | passes; a list item with a `\|` is split into its functions (#112) |
| `issue112_group_chain_empty_list` | passes; an empty list adds no functions (#112) |
| `issue112_group_chain_missing_var` | passes; a `chain=` naming no variable is read as the chain itself, an unknown group function that keeps every record (#112) |
| `issue112_group_chain_list_trailing_comment` | passes; a `# comment` after the closing `]` of a multi-line list is ignored (#112) |
| `issue112_match_chain_list_var` | passes; `chain(c1)` with a one-line list (#112) |
| `issue112_match_chain_multiline_list_var` | passes; `chain(c1)` with a list written over several lines (#112) |
| `issue112_match_chain_list_item_with_pipe` | passes; a list item with a `\|` in `chain()` (#112) |
| `issue112_match_chain_list_args_commas_quotes` | passes; list items whose arguments hold commas, quotes and a `]` (#112) |
| `issue112_match_chain_empty_list` | passes; `chain()` with an empty list, on one line and over two (#112) |
| `issue112_match_chain_missing_var` | passes; a `chain()` naming no variable is dropped and the match is kept (#112) |
| `issue97_group_macro_none_keeps_inplace_change` | passes; a group macro that changes `data` in place and returns None keeps the change (#97) |
| `issue97_group_macro_true_keeps_inplace_change` | passes; the same when it returns True (#97) |
| `issue97_group_macro_one_is_true` | passes; returning `1` keeps the data, as TTP's `res in [True, None]` does (#97) |
| `issue97_group_macro_false_drops_record` | passes; returning False drops the record, in-place changes and all (#97) |
| `issue97_group_macro_new_dict_replaces_record` | passes; a returned dict replaces the record (#97) |
| `issue97_group_macro_chain_none_then_dict` | passes; with `macro="f, g"`, `g` gets the data `f` changed and returned None for (#97) |
| `issue97_group_macro_inplace_then_true` | passes; in-place changes from two chained macros, the second returning True (#97) |
| `issue97_group_macro_missing_then_inplace` | passes; a macro name that isn't defined is skipped, and the next macro still runs (#97) |
| `issue203_isinstance_match_macro` | passes; a match variable macro calls `isinstance(data, str)` (#203) |
| `issue203_round_match_macro` | passes; match variable macros return `round(x)`, `round(x, 1)` and `round(x, 2)`: half to even, from the float's binary value (#203) |
| `issue203_group_macro_round` | passes; a group macro rounds floats and ints, with negative, keyword and `None` ndigits (#203) |
| `issue151_re_digit_unicode` | passes; `re("\d+")` matches Arabic-Indic and Devanagari digits, as Python's Unicode `\d` (#151) |
| `issue151_re_word_unicode` | passes; `re("\w+")` matches `café`, `日本` and `ß_²` (#151) |
| `issue151_re_not_space_nbsp` | passes; `re("[^\s]+")` rejects a no-break and an ideographic space, not a zero-width space (#151) |
| `issue151_word_default_unicode_space` | passes; a variable's default `WORD` (`\S+`) stops at Unicode spaces and `\x85` (#151) |
| `issue151_digit_pattern_unicode` | passes; `DIGIT` matches Unicode digits, fullwidth too, not `½` (#151) |
| `issue151_class_categories_unicode` | passes; `[\w.-]` and `[^\d\s]` inside classes are Unicode (#151) |
| `issue151_ascii_flag_scoped` | passes; `(?a:\w+)` and `(?a:\d+)` are ASCII (#151) |
| `issue151_re_arg_python_strings` | passes; `re("\\d+")`, `re('\w+')`, `re(r"\S+")` and `re("\x41\u00e9")` are Python strings (#151 item 2) |
| `issue151_repeat_without_min` | passes; `{,3}` is `{0,3}`, as in Python (#151) |
| `issue151_comment_group` | passes; `(?#...)` is a comment (#151) |
| `issue151_class_nested_bracket_literal` | passes; `[[:alpha:]]` is Python's class of `[:alph` and a `]`, not a POSIX class (#151) |
| `issue151_ignore_unicode_word` | passes; `ignore("\w+")` is Unicode (#151) |
| `issue151_contains_re_unicode` | passes; `contains_re` and `exclude_re` regexes are Unicode (#151) |
| `issue151_startswith_re_unicode` | passes; `startswith_re` and `endswith_re` regexes are Unicode (#151) |
| `issue151_resub_python_replacement` | passes; `resub` replacements use Python's `\1` and `\g<n>`, and `$` is literal (#151) |
| `issue151_vars_regex_unicode` | passes; a `<vars>` regex named in `re()` is Unicode (#151) |
| `issue151_scoped_flags` | passes; `(?i:...)` and verbose `(?x:...)` (#151) |
| `issue151_dollar_final_newline` | passes; `endswith_re`, `contains_re("b$")` and `notendswith_re` find Python's `$` before a final newline (#151) |
| `issue151_resub_unicode_group_name` | passes; `resub` reads `\g<é>` for a group named in non-ASCII letters (#151) |
| `issue203_group_macro_isinstance` | passes; `isinstance` with each type and with nested tuples of types; `bool` counts as `int` (#203) |
| `issue203_group_macro_sum_map_filter` | passes; `sum` with and without `start`, float sums, and `map` and `filter` as lists (#203) |
| `issue203_group_macro_divmod_pow` | passes; `divmod` of ints and floats, and two- and three-argument `pow` (#203) |
| `issue203_top_level_builtins` | passes; a macro block's top-level code calls `round`, `sum`, `map`, `pow` and `isinstance`, so the compile check must know them (#203, #146) |
| `issue97_group_macro_string_passed_to_next` | passes; a macro's string result is the next macro's data (#97) |
| `issue97_group_macro_nested_inplace_change` | passes; an in-place change to a nested dict and list (#97) |
| `issue97_group_macro_inplace_delete` | passes; an in-place `pop` (#97) |
| `issue97_group_macro_chain_attr_inplace` | passes; `chain="macro('f') \| macro('g')"`, both changing `data` in place (#97) |
| `issue97_group_macro_inplace_then_contains` | passes; a group function after the macro sees its in-place change (#97) |
| `issue97_group_macro_none_parent_and_child` | passes; in-place changes in a parent group's macro and a child group's macro (#97) |
| `issue97_group_macro_after_itemize` | passes; a macro after `itemize` gets the itemized value (#97) |
| `issue97_group_macro_nondict_string_later` | passes; a macro's string for a later record is saved in the group's list, as TTP's `save_curelements` saves it (#97) |
| `issue97_group_macro_nondict_string_last` | passes; the same for the last record (#97) |
| `issue97_group_macro_nondict_number_later` | passes; `0` and `2.5` for later records are saved in the list too (#97) |
| `issue97_group_macro_nondict_empty_every_record` | passes; an empty string or list for every record leaves the path's empty dict: `dict.update` adds nothing (#97) |
| `issue97_group_macro_nondict_empty_after_record` | passes; an empty list after a record turns the path into a list holding it; an empty string after that is not added to the list (#97) |
| `issue97_group_macro_nondict_pairs_fill_path` | passes; a list of pairs as the first record fills the path's dict (`dict.update`); later it is saved in the list as a list (#97) |
| `issue97_group_macro_nondict_star_path` | passes; with a `g*` path a string is added to the list even as the first record, and `0` is not added (#97) |
| `issue97_group_macro_nondict_null_path_pairs` | passes; with the `_` path a list of pairs (a two-letter string is a pair) is merged into the results, and an empty string adds nothing (#97) |
| `issue97_group_macro_nondict_dynamic_path` | passes; with a `{{ n }}` path a non-dict takes `n` from the last record (the dynamic-path cache) and updates that record's dict (#97) |
| `issue97_group_macro_nondict_child_group` | passes; a child group's macro string is saved in the child's list (#97) |
| `issue97_group_macro_nondict_parent_string_drops_children` | passes; a parent's macro string is saved, and its child records are saved nowhere, as TTP's `dict_by_path` finds no dict for them (#97) |
| `issue97_group_macro_nondict_per_template` | passes; the same with `results="per_template"` (#97) |
| `issue97_group_macro_nondict_zero_later` | passes; `0` for a later record is saved in the list, though it is falsy: `value_to_list` doesn't check (#97) |
| `issue97_group_macro_nondict_empty_list_later` | passes; the same for `[]` (#97) |
| `issue97_group_macro_nondict_child_slot` | passes; a child's macro string or `0`, saved while the parent is still one dict, keeps its place when later parent records turn the parent into a list; the source map follows it (#97) |
| `issue97_group_macro_nondict_child_star_slot` | passes; the same with a `c*` child path whose first value is the string (#97) |
| `issue97_group_macro_nondict_func_contains_substring` | passes; `contains` after the macro gets its string, so `"n" in "xnx"` is a substring test that keeps it (#97) |
| `issue97_group_macro_nondict_func_contains_missing` | passes; a string without the key is dropped by `contains` (#97) |
| `issue97_group_macro_nondict_func_containsall_member` | passes; `containsall` on a list is a membership test (#97) |
| `issue97_group_macro_nondict_func_exclude_substring` | passes; `exclude` drops a string holding the key (#97) |
| `issue97_group_macro_nondict_func_passthrough` | passes; `expand`, `record`, `to_ip`, `exclude` and `excludeall` keep a string without their keys as it is (#97) |
| `issue97_group_macro_nondict_func_itemize_missing` | passes; `itemize` drops a list without its key (#97) |
| `issue97_group_macro_tuple_passed_to_next_macro` | passes; a tuple passed from one Starlark macro to the next stays a tuple, as in TTP; only a tuple left at the end of the chain is an error (#146) (#97) |
| `issue147_no_template_wrapper_three_top_groups` | passes; without a `<template>` wrapper, and after `<vars>` and `<macro>`, every top group is kept, through `NewParser` as through `CompileTemplate` (#147 item 3, fixed by #157) |
| `issue147_child_abs_path_prefix_of_dynamic_parent` | passes; the issue's case: top `intf.{{ name }}`, child `/intf`; the child's records go into a list at `intf` with the parent's, as TTP's `save_curelements` puts them (#147 item 4, fixed by #179) |
| `issue147_child_abs_path_prefix_of_static_parent` | passes; the same with a static top `intf.e` (#147) |
| `issue147_child_abs_path_equal_to_static_parent` | passes; top `intf`, child `/intf`: one list of both groups' records (#147) |
| `issue147_child_abs_path_equal_to_dynamic_parent` | passes; top and child both `intf.{{ name }}`: the child's records go under each name (#147) |
| `issue147_child_abs_path_unrelated_to_dynamic_parent` | passes; a child `/vlans` saves its own list next to `intf` (#147) |
| `issue147_child_abs_path_first_of_three_segments` | passes; top `a.b.{{ name }}`, child `/a` (#147) |
| `issue147_child_abs_path_dstar_prefix_of_dynamic_parent` | passes; a child `/intf**` merges each record into the `intf` dict, where the first `v` stays and later ones don't replace it, as in TTP (#147) |
| `issue147_child_abs_path_prefix_of_dstar_parent` | passes; top `intf**.{{ name }}`, child `/intf` (#147) |
| `issue192_inline_input_and_added_input_share_name` | passes; an `<input load="text">` tag and an added input of the same name (`Default_Input`) are both parsed, the tag's data first (#192). `AddInput` called twice with one name, which `record.py` can't replay, is pinned from TTP in `test/python_api_inputs_test.go` |
| `issue192_two_unnamed_inline_inputs` | passes; two unnamed `<input load="text">` tags and the added input are all parsed into one `per_template` result (#192, also #70) |
| `issue192_added_datum_equal_to_inline_is_dropped` | passes; an added input equal to its `<input load="text">` tag's data is dropped, as TTP's `load_data` drops a datum the input already holds (#192) |
| `issue192_group_input_runs_in_input_order` | passes; `<group input="Default_Input, x">` parses the `x` tag's data first: a group runs on its inputs in inputs-dict order, not `input=` order (#192) |
| `issue192_group_input_repeated_name_parses_once` | passes; `input="Default_Input, Default_Input"` parses the input once (#192) |
| `issue97_group_macro_tuple_passed_to_next_macro` | passes; a tuple passed from one Starlark macro to the next stays a tuple, as in TTP (#97) |
| `issue146_name_error_only_in_the_macro_that_uses_it` | passes; a name a macro block uses but never defines doesn't stop the block's other macros from running (#146) |
| `issue146_syntax_error_skips_only_its_block` | passes; a macro block with a syntax error is skipped, and the next block's macros run (#146) |
| `issue146_match_macro_keyerror_keeps_value` | passes; a match variable macro that raises `KeyError` with the text "route not found" keeps the value: TTP's match functions catch a `KeyError` (#146) |
| `issue146_match_chain_macro_keyerror_keeps_value` | passes; the same through `chain()` (#146) |
| `issue146_match_macro_missing_name_keeps_value` | passes; a match variable `macro()` naming no macro keeps the value (#146) |
| `issue146_group_macro_missing_name_keeps_record` | passes; a group `macro=` naming no macro keeps the record (#146) |
| `issue146_output_macro_missing_name_keeps_results` | passes; an output `macro=` naming no macro keeps the results (#146) |
| `issue146_input_macro_missing_name_keeps_text` | passes; an input `macro=` naming no macro keeps the text (#146) |
| `issue146_group_macro_no_arguments_keeps_record` | passes; a group `functions="macro()"` with no names keeps the record; TTP's group `macro()` takes any number of names (#146) |
| `issue146_match_macro_macro_name_keyword` | passes; a match variable `macro(macro_name='up')` runs the macro (#146) |
| `issue146_output_macro_macro_name_keyword` | passes; an output `functions="macro(macro_name='o')"` runs the macro (#146) |
| `issue146_input_macro_function` | passes; an input `functions="macro('up')"` runs the macro; gottp skipped it (#146) |
| `issue146_input_macro_false_stops_functions` | passes; an input macro that returns False keeps the text and stops the input's other functions (#146) |
| `issue146_group_macro_list_of_tuple_pairs` | passes; a group macro returning `[("k", v)]` fills the first record, and later ones are lists in the group's list (#146) |
| `issue146_group_macro_tuple_of_pairs` | passes; the same for a tuple of pairs (#146) |
| `issue146_group_macro_tuple_later_record` | passes; a tuple returned for a later record is a list in the group's list (#146) |
| `issue146_group_macro_nested_tuple_value` | passes; a nested tuple in a record is a nested list (#146) |
| `issue146_match_macro_tuple_adds_fields` | passes; a match variable macro returning `(value, {"extra": ...})` sets the value and adds the fields (#146) |
| `issue146_match_macro_tuple_fields_override` | passes; a later macro's fields update an earlier one's, and a field can replace the variable's value (#146) |
| `issue146_match_macro_tuple_fields_then_filter` | passes; a function after the macro can still drop the match (#146) |
| `issue146_match_macro_tuple_without_dict_is_list` | passes; a two-item tuple whose second item isn't a dict is the value, as a list (#146) |
| `issue146_output_macro_tuple_is_list` | passes; an output macro's tuple is a list in the results (#146) |
| `issue146_match_macro_keyerror_forms_keep_value` | passes; match variable macros raising each other Starlark form of `KeyError` (`popitem()` on an empty dict, `remove()` and `pop()` on a set, a missing key in `%` and `format()`) keep the value (#146) |
| `issue146_input_macro_attr_order_macro_first` | passes; `<input macro="s" functions="macro('r')">` runs `s`, then `r`, in attribute order (#146) |
| `issue146_input_macro_attr_order_functions_first` | passes; the same with the attributes reversed runs `r`, then `s` (#146) |
| `issue146_input_macro_false_before_functions` | passes; an input `macro=` that returns False before `functions=` stops them (#146) |
| `issue146_undefined_name_only_when_evaluated` | passes; an undefined name in an uncalled lambda, an unexecuted branch or an empty comprehension doesn't raise, and a function defined later in the block is found (#146) |
| `issue147_group_macro_var_same_name` | passes; `macro="fan"` with `<vars>fan = "zzz"</vars>` runs the macro, on a top group and its child (#147) |
| `issue147_group_macro_recorded_var_same_name` | passes; the same with a variable `fan` recorded by `record("fan")` (#147) |
| `issue147_group_chain_macro_var_same_name` | passes; the same for `macro('fan')` in a `<vars>` chain; the chain name itself is a variable, as in TTP (#147) |
| `issue147_match_macro_var_same_name` | passes; a match variable `macro('fan')` with `<vars>fan = "zzz"</vars>` runs the macro (#147) |
| `issue147_match_macro_recorded_var_same_name` | passes; the same with a recorded variable `fan` (#147) |
| `issue147_match_chain_macro_var_same_name` | passes; the same through `chain('c')` (#147) |
| `issue147_match_macro_var_holding_macro_name` | passes; `macro('mname')` with `<vars>mname = "fan"</vars>` doesn't run `fan`: the name isn't read as a variable (#147) |
| `issue147_output_macro_var_same_name` | passes; an output `macro="fan"` with a variable `fan` runs the macro (#147) |
| `issue147_output_functions_macro_var_same_name` | passes; the same for `functions="macro('fan')"` (#147) |
| `issue147_input_macro_var_same_name` | passes; an input `macro="fan"` with a variable `fan` runs the macro (#147) |
| `issue147_input_functions_macro_var_same_name` | passes; the same for `functions="macro('fan')"` (#147) |
| `issue64_default_no_leading_space` | passes; a `default()` variable doesn't capture the space before it (#64) |
| `issue64_start_end_spacing` | passes; `_start_`/`_end_` lines with extra spaces (#64) |
| `issue64_default_only_line_and_blank_lines` | passes; a line of only `default()` variables doesn't match blank lines (#64, #162) |
| `issue64_default_last_column_empty` | `design:`; a trailing `default("")` matches an empty last column, TTP drops the line (#64) |
| `issue64_default_matches_text_with_spaces` | `design:`; a `default()` variable without a regex matches text with spaces (#64) |
| `issue65_default_filled_when_line_absent` | passes; #65 is fixed |
| `issue154_set_line_without_extra_text` | passes; a line of text and a `set()` variable matches only that text, so `mtu 9000` doesn't match `mtu {{ mtu \| set(...) }}` (#154, #291) |
| `issue154_conditional_set_after_variable` | `design:`; a `set()` after a variable on a line with text is set whenever the line matches; TTP never sets it, and the compiler warns (#154) |
| `issue71_let_not_overridden_by_set_line` | passes; a data line matched by no template line doesn't fill an unconditional `set()`, so the record keeps `let()`'s value (#71) |
| `issue71_let_python_typed_arguments` | passes; `let()` values keep their Python types (`"5"`, `5`, `True`, `"True"`, `None`, `1.5`, a list); a field named as the variable wins over its value (#71) |
| `issue71_let_and_copy_args_not_template_vars` | passes; `let()` and `copy()` arguments that name a `<vars>` variable are used as written, as in TTP (#71, #66) |
| `issue66_copy_keeps_value_before_later_functions` | passes; the issue's case: `copy("ip") \| split(".") \| item(-1)` (#66) |
| `issue66_copy_several_and_list_value` | passes; several `copy()` calls in one chain, a copy of a list, and a later `let()` of the variable's own name (#66) |
| `issue72_group_to_int_float_fallback` | passes; group `to_int` reads Python `int()` then `float()` syntax (`9200.0`, `-3.5e2`, `1_000`, `.5`), turns `True` into `1`, and with `intlist=True` converts list items (#72) |
| `issue72_group_to_int_key_float` | passes; `to_int="mtu"` with a float value (#72) |
| `issue72_group_to_int_unicode_digits` | passes; group `to_int` reads Unicode decimal digits as Python's `int()` and `float()` do (`١٢` is `12`, `٣.٥` is `3.5`); `²` isn't decimal and stays a string (#72) |
| `issue159_isdigit_notdigit_unicode_digits` | passes; `isdigit` and `notdigit` read Unicode digits (`²`, `٣٤`, `߁`) as Python's `str.isdigit` does (#159) |
| `issue140_joinmatches_char_keyword_ignored` | passes; `joinmatches(char=",")` joins with `"\n"`, as TTP ignores the keyword (#140) |
| `issue67_raw_string_arguments` | passes; `r"…"` arguments to `resub`, `contains_re`, `exclude_re`, `re`, `endswith_re`, `notstartswith_re`, `sformat` and `joinmatches` (#67) |
| `issue67_raw_string_ignore_pattern` | passes; `{{ ignore(r"\s+") }}` (#67) |
| `issue165_default_keeps_matched_blank_value` | passes; a `re(".*") \| default("x")` variable keeps the blank value it matched (#165) |
| `issue166_two_defaults_separated_by_space` | passes; the issue's case: `{{ a \| default("x") }} {{ b \| default("y") }}` on `foo bar` (#166) |
| `issue166_two_trailing_defaults` | passes; ` vrf {{ v \| default }} {{ w \| default }}`, and a record without the line gets both defaults (#166) |
| `issue166_three_defaults` | passes; three adjacent `default()` variables (#166) |
| `issue166_default_before_word_variable` | passes; a `default()` variable before a plain one (#166) |
| `issue166_two_defaults_missing_columns` | `design:`; two trailing `default()` variables also match a line with one column or none (the value fills the last column), and the last takes further text, where TTP drops the line (#64, #166) |
| `issue166_trailing_defaults_tabs_and_trailing_spaces` | passes; two trailing `default()` columns, both present, separated by tabs and runs of spaces, with trailing blanks (#166) |
| `issue166_trailing_defaults_fill_from_right` | `design:`; trailing `default()` columns with a blank column before the last: `49155 US 0 <blank> 0` gives `scn: "", asfid: "0"`, where TTP drops the line (#64, #166) |
| `issue162_line_matches_whitespace_only` | passes; `_line_` matches a line of only spaces (#162) |
| `issue162_joinmatches_line_keeps_blank` | passes; `_line_ \| joinmatches` keeps a blank line (#162) |
| `issue162_re_spaces_matches_blank` | passes; `re("[ ]+")` matches a blank line (#162) |
| `issue162_re_dotstar_matches_empty_line` | passes; `re(".*")` matches empty lines (#162) |
| `issue162_indented_start_blank_line` | passes; an indented `{{ _start_ }}` keeps its indent and sees the blank line as it is (#162) |
| `issue68_headers_basic` | passes; the issue's example: fixed-width columns, an empty middle column (#68) |
| `issue68_headers_exclude_substring` | passes; a row with a header's name inside that header's column is dropped, as is the header row (#68) |
| `issue68_headers_whitespace_rows` | passes; a row of only spaces matches with empty values; an empty line doesn't (#68) |
| `issue68_headers_short_and_long_rows` | passes; short rows fill the optional columns with ""; the last column takes the rest; a too-long value spills into the next column (#68) |
| `issue68_headers_text_after_indicator` | passes; text after `{{ _headers_ }}` is dropped (#68) |
| `issue68_headers_tab_indent` | passes; a tab in the header row's indent counts as 4 characters (#68) |
| `issue68_headers_columns_all` | passes; `columns(N)` above the header count makes every column mandatory (#68) |
| `issue68_headers_columns_zero` | passes; `columns(0)` is read as `columns(1)` (#68) |
| `issue68_headers_after_other_line` | passes; a `_headers_` line that isn't the first line still starts records (#68) |
| `issue68_headers_unicode` | passes; column widths count characters, not bytes (#68) |
| `issue121_indented_end_needs_indented_blank` | passes; an indented `{{ _end_ }}` matches only blank lines with that indent (#121) |
| `issue136_capture_then_start_matches_only_that_text` | passes; `interface {{ name }} {{ _start_ }}` doesn't match a line with more text (#136) |
| `issue136_capture_after_start_is_cut` | passes; a variable after `{{ _start_ }}` is cut from the regex (#136) |
| `issue136_start_first_on_line_matches_blank` | passes; `{{ _start_ }} interface {{ name }}` matches blank lines only (#136) |
| `issue136_end_cuts_text_after_it` | passes; `exit {{ _end_ }} now` matches `exit`, not `exit later` (#136) |
| `issue136_start_after_two_spaces` | passes; the whitespace before `{{ _start_ }}` is dropped (#136) |
| `issue136_start_exact_space_keeps_space` | passes; with `_exact_space_` the space before `{{ _start_ }}` stays (#136) |
| `issue136_start_re_extension` | `design:`; `{{ _start_ \| re(...) }}` matches the `re()`, TTP ignores it (#136) |
| `issue136_capture_after_end_gets_whole_line` | passes; on `exit {{ _end_ }} {{ w }}`, `w` and `_end_` get the whole matched line, newline first (#136) |
| `issue136_end_then_vars_get_whole_line` | passes; every variable after `{{ _end_ }}` gets the whole matched line (indent and trailing spaces kept), its functions run on it, and `default()` fills a record without the line (#136) |
| `issue136_mixed_blank_before_start` | passes; a space and a tab before `{{ _start_ }}` are cut as one run (#136) |
| `mixed_blank_run_is_one_space` | passes; a run of mixed spaces and tabs in a template line is one `[ \t]+`, as in TTP |
| `issue139_line_after_last_end_dropped` | passes; `_line_` records more than one line past the last `_end_` are dropped; the line right after it is kept (#139) |
| `issue139_line_joinmatches_after_last_end_dropped` | passes; the same with `_line_ \| joinmatches` (#139) |
| `issue139_line_after_last_end_with_child` | passes; the same in a group with a child group, which dropped the line right after the end too (#139) |
| `issue139_second_end_moves_the_cut` | passes; only the last `_end_` cuts (#139) |
| `issue139_start_after_end_keeps_lines` | passes; a `_start_` match after the `_end_` means nothing is cut (#139) |
| `issue139_ordinary_line_after_end_dropped` | passes; an ordinary line past the last `_end_` is not added to the kept `_line_` record (#139) |
| `issue139_end_condition_fails_still_cuts` | passes; an `_end_` match whose `equal()` condition fails still cuts the group, in `Parse` and `ParseStream` (#139) |
| `issue139_end_contains_fails_still_cuts` | passes; the same with `contains()` (#139) |
| `issue139_end_condition_fails_with_start` | passes; the same in a group with a `_start_` line (#139) |
| `issue139_no_trailing_newline` | passes; the cut on input without a trailing newline (#139) |
| `issue139_end_last_line_no_newline` | passes; an `_end_` line that is the last line, without a newline, doesn't match, as in TTP (#139) |
| `issue139_two_end_patterns` | passes; with two `_end_` lines, the later match cuts, whichever pattern it is (#139) |
| `issue139_two_end_patterns_later_second` | passes; the same with the patterns' matches in the other order (#139) |
| `issue76_dynamic_path_value_with_dot` | passes; a path value with a `.` (`lag-4:1629.*`, `1/1/1.10`) stays one key (#76) |
| `issue76_double_star_path_value_with_dot_star` | passes; the same under `{{ sap }}**`: a value ending in `*` is not a path formatter (#76) |
| `issue87_path_vars_without_spaces` | passes; `a.{{x}}.{{y}}` substitutes both segments (#87) |
| `issue155_itemize_dynamic_path_per_record` | passes; `itemize` on `intf.{{ name }}` puts each value under its own record's name (#155) |
| `issue155_itemize_dynamic_path_with_child` | passes; the same for a group with a child group (#155) |
| `issue155_deleted_path_var_drops_record` | passes; a record whose path variable `del=` removed is dropped (#155) |
| `issue155_path_var_not_cached_from_other_group` | passes; a value another group matched (not as a path variable) doesn't name this group's path, so the record is dropped (#155) |
| `issue155_two_groups_share_dynamic_path` | passes; two top groups saving at the same path form a list, as `save_curelements` does (#155) |
| `issue155_child_path_var_from_child_record` | passes; a child's own value for the parent's path variable picks the parent path it is saved under (#155) |
| `issue167_dynamic_double_star_merges` | passes; records saved at one `vprns.{{ id }}**` key merge (#167) |
| `issue167_static_double_star_merges` | passes; records saved at a static `vprns**` merge, the first value of a key winning (#167) |
| `issue167_double_star_with_child_merges` | passes; children of merged `**` records go under the merged record (#167) |
| `null_path_mid_dynamic` | passes; a `_` mid-path (`x._.{{ intf }}`) is skipped, but the first record's branch also adds a `"_"` key, as TTP's `list_to_dict_fwd` does (it compares a tuple with `"_"`) |
| `null_path_mid_list` | passes; the same for `a._.b*`, which adds `"_": {"b": []}` |
| `null_path_twice` | passes; with `_._` the first record is saved under `"_"`, and later ones merge into the root, as TTP's `dict_by_path` pops the leading `_` from the record's path |
| `issue168_per_template_inputs_keep_records` | passes; with `results="per_template"` the records of an `<input>` tag and the added input are both kept (#168, fixed on main by #179 and #192) |
| `issue168_per_template_datum_then_group_order` | passes; each input is parsed by every group in turn, so the records come in input order, then group order, as in TTP's `parse` (#168) |
| `issue135_vars_name_per_template` | passes; a `<vars name>` tag is saved with `results="per_template"` (#135) |
| `issue135_vars_name_per_template_two_inputs` | passes; each input saves the tag, so two inputs make a list at its path (#135) |
| `issue135_vars_name_not_saved_without_match` | passes; an input no group matches gets no `<vars name>` entry, as TTP's `make_results` calls `save_vars` only then (#135) |
| `issue135_vars_name_not_saved_without_match_per_template` | passes; the same for one of two inputs with `per_template` (#135) |
| `issue135_vars_name_saved_before_group_records` | passes; the tag is saved before the input's records, so a group saving at its path adds to its list (#135) |
| `issue135_vars_name_saved_for_default_record` | passes; a group's default record counts as a match (#135) |
| `issue135_vars_name_count_from_later_group` | passes; the tag is saved once every group of the input matched, so it holds a later group's `count` total (#135) |
| `issue135_vars_name_sees_match_record` | passes; a match `record()` writes the input's variables, as TTP's `record` writes `_ttp_["vars"]`, so the tag saves the recorded value; an input without the match saves the template's value (#135, #221 review) |
| `issue135_vars_name_sorted_paths_and_later_tag_value` | passes; paths are saved in sorted order, and a later tag's value for a name is the one saved (#135) |
| `issue159_count_var_into_vars_name` | passes; `count(var=...)` adds one per match, after `equal()` keeps it, and a `<vars name>` tag saves the total; the value is kept (#159, the vars store) |
| `issue159_count_new_var_and_positional` | passes; `count("a")` names `var`, a variable not set yet starts at 1 (#159) |
| `issue159_count_keeps_value` | passes; `count` keeps the matched value (#159) |
| `issue159_count_per_template_per_datum` | passes; `var` counts per input, from the template's value for each (#159) |
| `issue159_count_globvar_in_set_default` | passes; a `set()` naming a `globvar` gets the count of the start lines, which run_re matches before the others (#159) |
| `issue159_count_before_first_start_line` | passes; a match before the group's first start line isn't counted: run_re doesn't run that regex there (#159) |
| `issue159_count_in_child_group` | passes; the same in a child group (#159) |
| `issue159_count_read_through_chain_var` | passes; a group whose `chain=` names a `<vars>` variable holding functions that read a `count` total sees the total; `ParseStream` refuses the group instead of streaming it without the total (#159, #221 review) |
| `issue159_count_read_by_match_default` | passes; a match variable's `default("v")` names a variable a later group's `count(var="v")` adds to, and gets the total, as TTP resolves defaults once every group matched; `ParseStream` refuses the group |
| `issue151_vars_python_literal_escapes` | passes; a `<vars>` dict or list is read as a Python literal before JSON, so `x\/y` keeps its backslash (#151 item 3) |
| `issue151_vars_two_unnamed_tags` | passes; every `<vars>` tag adds its variables, a later one replacing an earlier one's (#151) |
| `issue151_vars_named_tag_is_template_var` | passes; a `<vars name>` tag's variables are template variables too, as TTP's `parse_vars` adds them (#151) |
| `issue169_set_dict_var` | passes; `set("P")` with a dict variable gives the dict (#169) |
| `issue169_set_list_var` | passes; the same for a list (#169) |
| `issue169_group_set_dict_var` | passes; group `set="P"` with a dict variable (#169) |
| `issue182_gethostname_in_group_path` | passes; the issue's repro: a named `<vars>` getter forms a group's path (#182) |
| `issue182_gethostname_unnamed_vars_group_path` | passes; the same with an unnamed `<vars>` tag (#182) |
| `issue182_gethostname_not_found` | passes; without a prompt the variable is undefined: the record is dropped and the tag saves `{}` (#182) |
| `issue182_gethostname_in_vars_name_path` | passes; an IOS-XR prompt's hostname forms the tag's own path (#182) |
| `issue182_gethostname_prompts` | passes; a Junos prompt (#182) |
| `issue182_getfilename` | passes; `getfilename` gives `text_data` (#182) |
| `issue73_gethostname_set_line` | passes; an unconditional `set(hostname)` gets the getter's result, as TTP resolves group defaults per input (#73) |
| `issue73_group_record_not_seen_by_same_input_default` | passes; a group's `record=` runs while the input's results are made, after TTP's `update_groups_runs` resolved the defaults, so a `set()` default naming the variable stays `"n"` on every record of the input (#73) |
| `issue73_group_record_not_seen_by_later_group_default` | passes; the same for a later group's default (#73) |
| `issue73_group_record_seen_by_next_input_default` | passes; with `per_template`, a `record=` from the first input is seen by the second input's defaults (#73) |
| `issue73_match_record_seen_by_earlier_group_default` | passes; a match `record()` runs in run_re, before the defaults are resolved, so an earlier group's default gets the input's last recorded value (#73) |
| `issue73_count_globvar_seen_by_earlier_group_default` | passes; the same for `count(globvar=...)`: an earlier group's default gets the total (#73, #159) |
| `issue73_count_var_seen_by_earlier_group_default` | passes; the same for `count(var=...)` (#73, #159) |
| `issue73_match_record_seen_by_next_input_default` | passes; with `per_template`, a match `record()` in the first input is seen by the second input's `set()` default, through TTP's `global_vars` (#73, #221 review) |
| `issue73_sformat_and_set_read_recorded_var` | passes; group `set=` and `sformat=` read a variable an earlier input's `record=` wrote, as TTP's read `global_vars` under the input's variables (#73, #221 review) |
| `issue73_dynamic_path_ignores_earlier_input_record_per_input` | passes; a dynamic path reads only the input's own variables (TTP's `form_path` reads `self.variables`), so a group `record=` from an earlier input never names it (#73, #221 review) |
| `issue73_match_default_reads_later_group_record` | passes; a match variable's `default("v")` gets the value a later group's match `record("v")` wrote in the same input, for each input; `ParseStream` refuses the group |
| `issue73_dynamic_path_ignores_earlier_input_record_per_template` | passes; the same with `per_template` (#73, #221 review) |
| `issue73_group_equal_ignores_count_globvar` | passes; group `equal=` reads only the input's variables, as TTP's `_ttp_["vars"].get`, so a `count(globvar=...)` total isn't its value (#73, #159, #221 review) |
| `issue191_default_record_to_int` | passes; a `default=` record runs `to_int` (#191) |
| `issue191_default_record_macro` | passes; it runs the group's macro (#191) |
| `issue191_start_default_record_macro` | passes; the same for a start-line `default()` record (#191) |
| `issue191_default_record_contains_drops` | passes; `contains` drops the default record (#191) |
| `issue191_default_record_macro_false_drops` | passes; a macro returning False drops it (#191) |
| `issue191_default_record_itemize` | passes; an itemizing group itemizes it (#191) |
| `issue191_no_default_record_after_start_match` | passes; a group whose start line matched gives no default record, even when its functions dropped every record (#191) |
| `issue191_default_record_fills_all_defaults` | passes; the default record holds every default: `default=`, `default()` and `set()` values (#191) |
| `issue191_start_default_from_second_line` | passes; a `default()` on a later line joins the start line's (#191) |
| `issue194_contains_empty_attribute` | passes; `contains=""` drops every record (#194) |
| `issue194_excludeall_empty_attribute` | passes; `excludeall=""` drops every record (#194) |
| `issue194_keeping_empty_attributes` | passes; empty `containsall`, `exclude`, `del`, `to_int` and `expand` keep the record (#194) |

Record-assembly pins for refactor C (#60). Each is a minimal template for one rule of TTP's `_results_class` (one winning match per position, start/startempty/add/join/end), recorded from TTP 0.10.1. Since refactor C1 gottp assembles records with a port of `_results_class` (`internal/compiled/assembler.go`), and since C2 a group with children and all its descendants go through one assembler (`internal/compiled/tree.go`), so most of them pass. Those gottp still gets wrong are in `known_failures.json` under the issue named by their prefix; `issue60_asm_*` cases without a dedicated issue are listed under #60.

| Repro | Rule |
|---|---|
| `issue28_empty_record_after_saved_record` | a record with no values is saved once the path already holds a record (#28) |
| `issue29_joinmatches_on_first_line` | a joinmatches first line is a start pattern, so each match starts a record (#29) |
| `issue32_start_pattern_wins_position` | a start pattern beats an ordinary one on the same line (#32) |
| `issue32_first_ordinary_pattern_wins_position` | of two ordinary patterns on one line, the first template line wins (#32) |
| `issue32_end_pattern_wins_position` | an end pattern beats an ordinary one on the same line, and its values are dropped (#32) |
| `issue32_start_tie_before_and_after_first_record` | two start patterns on one line: the last wins before any record, the record's own group after (#32) |
| `issue32_ignore_only_pattern_wins_position` | a line of only `ignore` variables still wins its position (#32) |
| `issue34_joinmatches_keeps_value_types` | joinmatches keeps `to_int` values: one value stays an int, several make a list (#34) |
| `issue34_joinmatches_char_and_lists` | joinmatches with a join character, and lists that extend (#34) |
| `issue34_join_line_joins_every_variable` | on a joinmatches line, every variable of the line is joined (#34) |
| `issue69_failed_start_condition_ends_record` | a start line rejected by a condition ends the record (#69) |
| `issue79_line_joinmatches_skips_start_line` | `_line_` loses its position to the start line (#79) |
| `issue79_line_without_joinmatches_joins_lines` | `_line_` joins lines even without joinmatches (#79) |
| `issue136_start_only_line_matches_trailing_text` | passes; `text {{ _start_ }}` matches only that exact text (#136) |
| `issue136_startempty_tie_with_start_pattern` | passes; the same, where a start pattern also matches the line (#136) |
| `issue60_asm_startempty_records` | `{{ _start_ }}` starts an empty record |
| `issue60_asm_end_then_restart` | after `_end_`, lines are dropped until the next start |
| `issue60_asm_add_without_overwrite` | a repeated ordinary line keeps its first value |
| `issue60_asm_lines_before_first_start` | lines before the first start are dropped |
| `issue60_asm_repeated_identical_start` | a repeated identical start line starts a new record |
| `issue60_asm_two_start_patterns` | two `_start_` lines take turns starting records |
| `issue60_asm_table_records` / `issue60_asm_table_first_pattern_wins` | `method="table"` |
| `issue60_asm_failed_second_start_pattern` | a rejected `_start_` line ends the record, and the next start reopens the group |
| `issue60_asm_end_pattern_same_text_as_start` | an `_end_` line with the same text as the start line |
| `issue60_asm_join_after_add` | joinmatches after an ordinary line set the variable |
| `issue60_asm_joinmatches_to_list` | `to_list | joinmatches` |
| `issue60_asm_no_line_gap_limit` | no limit on the distance from the start line (gottp's `maxGapLines` is gottp-only) |
| `issue60_asm_bare_line_variable` | a `{{ _line_ }}` variable keeps its joined lines |
| `issue60_asm_line_condition_skips_line` | a `_line_` line rejected by a condition is skipped, not the rest |

Related issues with nested groups (refactor C2), each a minimal repro from the issue; all pass (`issue88_itemize_path_argument`, the path argument, since E1): `issue88_itemize_child_group`, `issue88_itemize_path_argument`, `issue89_group_with_only_child_groups`, `issue89_anonymous_child_groups`, `issue91_child_group_defaults_without_match`, `issue99_record_and_set_across_groups`, `issue100_void_sibling_startempty_joinmatches` (a reduction of `test_same_config_different_contexts`), `issue118_joinmatches_stops_at_sibling_start`, `issue119_second_start_line_stays_in_own_section`, `issue120_sibling_groups_same_name`.

Fixes on top of C2, each recorded from TTP 0.10.1; all pass:

| Repro | Rule |
|---|---|
| `issue60_c2_child_macro_runs_on_last_record` | a child `macro=` runs on every record, also once the parent record holds a key named like the macro |
| `issue60_c2_child_vars_exclude_parent_record_contains_val` | a child's `contains_val=` compares with template variables, not the parent record's values |
| `issue60_c2_child_vars_exclude_parent_record_default` | a child's `default="desc"` is the string, not the parent's `desc` |
| `issue60_c2_absolute_child_path` | `name="/vlans_abs"` saves at the results root, one list for every parent record |
| `issue60_c2_absolute_grandchild_path` | the same for a grandchild |
| `issue60_c2_absolute_child_of_anonymous_group` | under an anonymous top group, `{"vl": [...]}` is one more item of the result list |
| `issue60_c2_absolute_grandchild_of_anonymous_group` | the same for a grandchild |
| `issue60_c2_root_child_path` | `name="/"` saves at `_anonymous_*`: the records are items of the result list |
| `issue60_c2_absolute_dynamic_child_path` | an absolute path with a `{{ variable }}` |
| `issue60_c2_absolute_child_with_relative_child` | a relative child of an absolute group goes below it |
| `issue60_c2_void_top_keeps_children` | the children of a `void` top group are kept |
| `issue60_c2_record_target_no_merge` | `record="x, tgt"` records `x` as `tgt` and merges no records |
| `issue60_c2_record_same_value_no_merge` | two records with the same `record=` value stay two records |
| `issue60_c2_record_after_contains` | `contains="z" record="x"`: a record `contains=` drops records nothing |
| `issue60_c2_child_record_after_contains` | the same in a child group |
| `issue60_c2_group_functions_attribute_order` | group function attributes run in template order: `del="z" contains="z"` drops every record |

Group-function order pins for refactor E (#149), recorded from TTP 0.10.1. TTP's `processgrp` (`ttp.py:3240`) runs per record, when the record is saved: it fills in the defaults, then runs every group function in attribute order (`macro=`, `void=` and `functions=`/`chain=` included, each at its own position), and the first rejection drops the record. E1 ports that pipeline (`internal/compiled/pipeline.go`), and every one of these now passes. The *Before E1* column records which ones failed on E0.

| Repro | Rule | Before E1 |
|---|---|---|
| `issue149_macro_runs_before_contains` | `macro="m" contains="mk"`, where `m` adds `mk`: the records are kept | fails |
| `issue149_macro_runs_before_record` | `macro="m" record="desc, rd"`: a later group's `set="rd, seen"` gets the macro's value | fails |
| `issue149_void_runs_before_record` | `void="" record="desc, rd"`: the record is voided first, so nothing is recorded | fails |
| `issue149_functions_run_per_record` | `record="desc, rd" set="rd, desc"` on A (`desc z1`), B (no desc), C (`desc z`) gives `z1, z1, z`: every function runs on one record before the next | fails |
| `issue149_child_functions_run_per_record` | the same in a child group | passes |
| `issue149_itemize_then_contains_child` | `itemize="name" contains="mk"` on a child group: `contains=` still runs and drops every record | fails |
| `issue149_functions_attr_before_record` | `functions="contains('z')" record="x"`: the dropped record isn't recorded | fails |
| `issue149_functions_attr_after_record` | `record="x" functions="contains('z')"`: the record is recorded before it is dropped | passes |
| `issue149_chain_attr_before_record` | `chain="ch" record="x"`, the same with a `<vars>` chain | fails |
| `issue149_chain_attr_after_record` | `record="x" chain="ch"` | passes |
| `issue149_variable_default_before_contains_val` | a `default()` value is filled in before the functions, so `contains_val=` sees it | fails |
| `issue149_set_default_before_contains_val` | the same for a `{{ desc \| set("dflt") }}` default | fails |
| `issue149_group_default_before_record` | the same for group `default=`, seen by `record=` | fails |
| `issue149_contains_then_del_keeps_records` | `contains="z" del="z"` keeps the records with `z` and then deletes `z` (the reverse of `issue60_c2_group_functions_attribute_order`) | passes |
| `issue149_record_without_merge` | `record="x"` over three records, one without `z`: three records, and the last value is recorded | passes |
| `issue88_itemize_path_keyword` | `itemize="key='name', path='info.names'"`, the keyword form with a dotted path | fails |
| `issue88_itemize_in_functions_with_path` | `functions="itemize(key='name', path='ifs')"` | fails |
| `issue88_itemize_dynamic_path_argument` | `itemize="name, 'ifs.{{ kind }}'"`, a path with a variable | fails |
| `issue147_macro_named_like_var_top_group` | `macro="fan"` with `<vars>fan = "zzz"</vars>` runs the macro | fails |
| `issue147_macro_named_like_var_child_group` | the same on a child group | fails |

Fixes from the review of E1 (#153), each recorded from TTP 0.10.1; all pass:

| Repro | Rule |
|---|---|
| `issue149_default_names_template_var` | `default("hostname")` with `<vars>hostname="R1"</vars>` fills `"R1"` (TTP's `update_groups_runs`) |
| `issue149_set_default_names_template_var` | the same for an unconditional `{{ hn \| set("hostname") }}` line |
| `issue149_default_names_template_var_contains` | `contains="hn"` compares with the resolved default, so it keeps no record |
| `issue149_default_names_template_var_exclude` | `exclude="hn"` keeps every record, with the resolved default |
| `issue149_default_lowercase_literals` | `default(none)`, `default(true)`, `default(false)` and `default(NONE)` are `null`/`true`/`false` (TTP's `_UndefSubst`) |
| `issue149_starlark_macro_false_drops` | a Starlark `macro=` returning `False` drops the record |
| `issue149_starlark_macro_false_drops_in_chain` | the same for `macro()` in `chain=` |
| `issue149_sformat_keywords_in_functions` | `functions="sformat(string='{name}-{vrf}', add_field='nv')"` saves under `nv` |
| `issue149_items2dict_missing_key_drops` | `items2dict=` drops a record without one of its keys |

Function-call pins for refactor F (#36), recorded from TTP 0.10.1. F1 gives match, group, input and output functions one call module (`internal/call`), which splits a chain on every `|` as TTP does and reads arguments as Python literals; F2 ports the type-method fallback of TTP's `check_matches` (`ttp.py:2464`). When a match function isn't a TTP function, TTP runs `getattr(value, name)`: a callable is called with the arguments, `True`/`False` keeps or drops the match, and any other result replaces the value. Since F2 they all pass. `issue36_unknown_function_falls_back_to_str_method` (`swapcase`, above) belongs to this set too. What TTP only logs (unknown-name warnings, #144's hang and #146's `TypeError`) is pinned by Go tests in `test/function_calls_test.go`.

| Repro | Rule | Status |
|---|---|---|
| `issue36_str_title` | `title` gives `Hello-World` | passes (F2) |
| `issue36_str_zfill` | `zfill(9)` gives `000000123` | passes (F2) |
| `issue36_str_center` | `center(12, "*")` gives `****abc*****` | passes (F2) |
| `issue36_str_casefold` | `casefold` gives `strasse` | passes (F2) |
| `issue36_str_removesuffix` | `removesuffix(",")` | passes (F2) |
| `issue36_str_partition_returns_tuple` | `partition(",")` returns a tuple, saved as the list `["a", ",", "b,c"]` | passes (F2) |
| `issue36_str_find_returns_int` | `find("2")` saves the int `2` | passes (F2) |
| `issue36_str_isalpha_filters` | `isalpha` returning `False` drops the match | passes (F2) |
| `issue36_str_isupper_filters` | `isupper` returning `False` drops the match | passes (F2) |
| `issue36_str_isdigit_filters` | `isdigit` (a TTP match function) filters the same way | passes |
| `issue36_int_bit_length` | `to_int \| bit_length` gives `8` | passes (F2) |
| `issue36_int_imag_attribute` | `to_int \| imag`, an attribute that isn't callable, gives `0` | passes (F2) |
| `issue36_list_index` | `split(",") \| index("b")` gives `1` (TTP's own `count` shadows `list.count`) | passes (F2) |
| `issue36_unknown_name_keeps_value` | `nosuchfn`, a method on nothing, keeps the value | passes |
| `issue36_builtin_upper` | `upper`, the str method since F2 | passes |
| `issue36_builtin_strip_characters` | `strip("x")`, the str method since F2 | passes |
| `issue36_builtin_replace` | `replace("a", "b")`, the str method since F2 | passes |
| `issue36_builtin_split` | `split(",")`, the str method since F2 | passes |
| `issue36_builtin_join` | `join("-")` after `split` (TTP's own `join`) | passes |
| `issue36_raise_before_first_start_not_evaluated` | `rindex("-")` would raise on a line before the first start line, where run_re runs no regex but the start patterns | passes (F2 review) |
| `issue36_raise_without_start_line_not_evaluated` | the same with no start line at all: nothing but the start patterns runs | passes (F2 review) |
| `issue36_raise_before_child_start_not_evaluated` | a child group's line before the child's first start line, inside the parent's region | passes |
| `issue36_raise_child_end_line_not_evaluated` | a child's ordinary pattern would match (and raise on) the line of its last `_end_` match: TTP's region ends before that line's newline, which the regex needs | passes (F2 review) |
| `issue23_re_pipe_splits_chain` | `re("UP\|DOWN")` is split at the `\|` as TTP splits it, so `--` matches too (decision on #23: keep the result, add a warning) | passes |
| `issue23_re_noncapturing_pipe_splits_chain` | the same for `re("(?:UP\|DOWN)")` | passes |
| `issue23_sformat_pipe_in_quotes` | `sformat("a\|{}")`: both halves fail in TTP, so the value is kept | passes (F1) |
| `issue23_sformat_comma_in_quotes` | `sformat("{}, x")`: a comma inside quotes | passes |
| `issue23_sformat_equals_in_quotes` | `sformat("v={}")`: an `=` inside quotes isn't a keyword argument | passes (F1) |
| `issue151_re_double_backslash_argument` | inline `re("\\d+")` is a Python string, so it matches `\d+` | passes (F1) |
| `issue151_re_raw_string_argument` | inline `re(r"\d+")` is a Python raw string (also #67) | passes (F1) |
| `issue157_unicode_name_group_contains` | `contains="Москва"`: a bare name may use any letters | passes |
| `issue157_unicode_name_contains` | `contains(abcé)` | passes |
| `issue157_unicode_name_sformat` | `sformat(é)` | passes |
| `issue157_whitespace_group_contains` | `contains=" "` is `contains( )`, a call without arguments, which drops the record | passes |
| `issue157_group_functions_contains_no_args` | the same for `functions="contains()"` | passes |
| `issue157_equal_true_is_not_string` | `equal(true)` compares `"True" == True`, which is false | passes |
| `issue157_equal_int_is_not_string` | `equal(1)` doesn't match the text `1` | passes |
| `issue157_equal_to_int_matches_int` | `to_int \| equal(1)` matches the int | passes |
| `issue157_notequal_int_is_not_string` | `notequal(1)` keeps the text `1` | passes |
| `issue157_group_equal_int_is_not_string` | group `equal="x, 1"` doesn't match the text `1` | passes |
| `issue157_group_equal_string` | group `equal="x, foo"` keeps only `foo` | passes |
| `issue157_re_no_args_is_literal_re` | `re()` is the regex `re`, TTP's fallback to the function name | passes |
| `issue157_re_keyword_only_is_literal_re` | the same for `re(x=1)` | passes |
| `issue157_re_char_keyword_is_literal_re` | the same for `re(char="-")` | passes |
| `issue212_genexp_and_docstring_escape` | a macro block with a `\S` docstring and `any(c.isdigit() for c in s)` runs instead of being skipped (#212's repro) | passes |
| `issue212_string_iteration` | a macro iterates a string by its characters: `for`, comprehensions, `list`, `sorted`, `set`, `zip`, `min`/`max`, `"-".join(s)`, `all`/`sum` of a generator expression (#212) | passes |
| `issue212_invalid_escapes` | unknown escapes (`"\d+\.\S+"`, a triple-quoted `\s`) keep their backslash; raw strings and valid escapes are unchanged; `"\xe9\351"` is `éé` (#212) | passes |
| `issue212_bin_oct_hex` | `sum(bin(int(x)).count("1") for x in mask.split("."))`, `oct`, `hex` and a negative `bin` (#212) | passes |
| `issue200_json_output_escapes` | `<output format="json"/>` writes `&<>/` as they are and non-ASCII as `\uXXXX`, an emoji as a surrogate pair (#200) | passes |
| `issue208_json_output_whole_float` | `to_float` values in JSON output: `3.0`, `2.5`, `0.0`, `1e+16`, `1e-05` (#208) | passes |
| `issue200_json_output_lookup_ints` | ints from a JSON `<lookup>` and a `<vars>` dict stay ints (`5`, not `5.0`) in JSON output, floats keep `.0` (#200, #208) | passes |
| `issue200_json_output_macro_keys` | a macro's dict keys `True`, `False`, `None` and floats are written `"true"`, `"false"`, `"null"`, `"1.5"`, and `pow(2, 70)` is a number, in JSON output (#200) | passes |
| `issue187_parent_macro_tail_line_sourcemap` | source map: a child group's `ResultPath` is right when the parent's macro returns a dict and a tail line follows (#187; data already matched) | passes |
| `issue187_parent_macro_tail_line_nested_sourcemap` | the same with a dict child holding a list grandchild (#187) | passes |
| `issue187_parent_macro_tail_line_reverse_sourcemap` | the parent's macro reverses the child list: each line's `ResultPath` follows its record to its new index (#187) | passes |
| `issue187_parent_macro_tail_line_filter_sourcemap` | the parent's macro drops a child record: its line gets `""`, the others their new index (#187) | passes |
| `issue187_parent_macro_tail_line_edit_child_sourcemap` | the parent's macro changes a child record's field: that record's line keeps its path, as the Starlark macro edits the record itself (#187, #383) | passes |
| `issue187_parent_macro_tail_line_duplicate_sourcemap` | two equal child records and a reversed list: each line follows its own record to its new index, as the Starlark macro keeps the records' identity (#187, #383) | passes |
| `issue187_parent_macro_tail_line_reorder_grandchildren_sourcemap` | the parent's macro reverses each child's grandchild list: the child lines keep their paths (matched on their own fields), the grandchild lines follow their records (#187) | passes |
| `issue208_wide_int_group_equal` | group `equal=` with an int literal beyond int64 against a JSON var holding it (a `*big.Int`): equal ints keep the record, a different int or the nearest float drops it (#208) | passes |
| `issue208_wide_int_group_exclude_val` | the same for `exclude_val=`, with a literal and with the var's name (#208) | passes |
| `issue208_group_exclude_val_compares_values` | `exclude_val=` compares by type and value, as TTP's `data[key] == value`: `"x, 12"` doesn't drop the text `12`, `"x, '1'"` doesn't drop `12`, a missing key keeps the record | passes |
| `issue208_wide_int_vars_python` | a Python `<vars>` int beyond int64 keeps every digit and compares equal to the same literal (#208) | passes |
| `issue208_wide_int_greaterthan` | `greaterthan`/`lessthan` compare 20-digit integers exactly | passes |
| `issue197_named_input_parsed_only_by_its_groups` | an input a group names in `input=` is parsed only by that group; a group without `input=` parses the other inputs (#197's repro, `per_input`) | passes |
| `issue197_named_input_parsed_only_by_its_groups_per_template` | the same with `results="per_template"` (#197) | passes |
| `issue197_two_groups_name_same_input` | two groups name `x`: both parse it, in template order, and the group without `input=` parses `y` and `Default_Input` only (#197) | passes |
| `issue197_group_names_default_input` | a group naming `Default_Input` takes it from the groups without `input=`, which parse the `x` tag only (#197) | passes |
| `issue197_nested_child_groups` | a parent naming `x` parses it with its child (whose own `input=` is ignored); the parent without `input=` and its child parse `Default_Input` only (#197) | passes |
| `issue197_input_groups_attribute` | `<input groups="h2, top.sub">` is parsed by those groups only, matched on TTP's group name (`/top.sub` is `top.sub`); `Default_Input` gets every group (#197) | passes |
| `issue197_input_groups_skip_group_with_input` | `<input groups="g, h">` leaves out `g`, which has an `input=` naming another input (#197) | passes |
| `issue197_input_groups_matches_nothing` | `<input groups="nope">` is parsed by no group and gives `{}` with `per_input` (#197) | passes |
| `issue197_input_groups_named_input_wins` | a group naming `x` overrides `x`'s `groups=` (#197) | passes |
| `issue197_input_groups_with_added_data_is_all` | `<input load="text" groups="g">` (`Default_Input`) plus added `Default_Input` data: `add_input`'s `groups=["all"]` joins the tag's, so both datums get every group (#197) | passes |
| `issue197_anonymous_group_input_groups` | `<input groups="_anonymous_*">` names the unnamed group (#197) | passes |
| `issue209_empty_input_attribute` | a group with `input=""` parses no input (#209's repro) | passes |
| `issue209_empty_input_attribute_per_template` | the same with `per_template` and a second input (#209) | passes |
| `issue258_items2dict_keywords` | group `items2dict="key_name='k', value_name='v'"`: the keyword form, as Python binds it (#258) | passes |
| `issue258_items2dict_keywords_functions` | the same in `functions=`, keywords in the other order (#258) | passes |
| `issue258_items2dict_positional_with_equals` | a positional argument whose text has `key_name=` stays positional (#258) | passes |
| `issue98_json_output_two_inputs` | `<output format="json"/>` with two inputs is one text, the template's result (#98) | passes |
| `issue98_json_output_per_template` | the same with `results="per_template"` (#98) | passes |
| `issue98_csv_output_is_the_result` | `format="csv"`: the text is the template's result (#98) | passes |
| `issue98_csv_output_two_inputs` | ...one text for both inputs (#98) | passes |
| `issue98_table_output_is_the_result` | `format="table"`: the table is the template's result (#98) | passes |
| `issue98_table_output_two_inputs` | ...one table for both inputs (#98) | passes |
| `issue98_pprint_output_is_the_result` | `format="pprint"` (#98) | passes |
| `issue98_pprint_output_two_inputs` | ...with two inputs (#98) | passes |
| `issue98_yaml_output_is_the_result` | `format="yaml"` (#98) | passes |
| `issue98_two_json_outputs_chain` | a second `<output format="json"/>` formats the first one's text (#98) | passes |
| `issue98_raw_output_keeps_result` | `format="raw"` leaves the result as it is (#98) | passes |
| `issue110_group_output_separate_item` | a group's `output=` result is an item of its own after the other groups' results (#110) | passes |
| `issue110_group_output_json_formatter` | a group-specific `format="json"` formats the group's results only (#110) | passes |
| `issue110_group_output_csv` | the same for `format="csv"` (#110) | passes |
| `issue110_group_output_table` | the same for `format="table"` (#110) | passes |
| `issue110_group_output_only_group_matched` | only the group with `output=` matched: the result is a list of its item (#110) | passes |
| `issue110_group_output_group_not_matched` | the group with `output=` didn't match: the result is the other groups' dict (#110) | passes |
| `issue110_group_output_filtered_out` | the group matched but its record was filtered out: its item is `{}` (#110) | passes |
| `issue110_group_output_filtered_out_json` | ...and `"{}"` with `format="json"` (#110) | passes |
| `issue110_group_output_and_global_output` | a group-specific output and a template `<output format="yaml"/>` (#110) | passes |
| `issue110_group_output_and_global_json_two_inputs` | the template's `<output format="json"/>` formats both inputs' lists (#110) | passes |
| `issue110_group_output_anonymous_main_group` | the other groups' results keep `_anonymous_` as a key (#110) | passes |
| `issue110_group_output_anonymous_group` | an anonymous group with `output=` (#110) | passes |
| `issue110_two_groups_share_output` | two groups name one output: one item each (#110) | passes |
| `issue110_group_output_many_matches` | the group's records are a list in its item (#110) | passes |
| `issue110_group_two_outputs_chain` | `output="o1, o2"` runs `o2` on what `o1` returned (#110) | passes |
| `issue110_group_output_functions` | a group-specific `functions="traverse('a')"` (#110) | passes |
| `issue110_group_output_macro` | a group-specific `macro=` (#110) | passes |
| `issue110_group_output_unknown_name` | an `output=` name no output has is ignored (#110) | passes |
| `issue110_nested_group_output_ignored` | `output=` on a child group is ignored, and the output stays the template's (#110) | passes |
| `issue110_group_output_same_name_as_main_group` | the group with `output=` and another group have the same name (#110) | passes |
| `issue110_group_output_two_inputs` | each input's result is a list of its own (#110) | passes |
| `issue110_group_output_two_inputs_one_without_match` | an input the group didn't match keeps a dict result (#110) | passes |
| `issue110_group_output_per_template_one_input` | `results="per_template"` with one input (#110) | passes |
| `issue255_tabulate_numbers_right_aligned` | `format="tabulate"` right-aligns numbers, the rule is as wide as the column plus 2, and there is no final newline (#255) | passes |
| `issue255_tabulate_number_strings` | `1.50`, `1e3`, `-2`, `007`, `1_000` and `12345678` are numbers: a float column prints with `g` (#255) | passes |
| `issue255_tabulate_decimal_alignment` | a float column is aligned on the decimal point (#255) | passes |
| `issue255_tabulate_mixed_column_is_text` | a column with text in it is left-aligned and prints the numbers as they are (#255) | passes |
| `issue255_tabulate_missing_cells` | a missing cell is empty (#255) | passes |
| `issue255_tabulate_dict_and_list_cells` | a dict or list cell prints as Python's `str()` (#255) | passes |
| `issue255_tabulate_wide_characters` | `日本語` counts three columns, as tabulate without `wcwidth` counts it (#255) | passes |
| `issue255_tabulate_to_int_values` | `to_int` and `to_float` values (#255) | passes |
| `issue255_tabulate_two_inputs` | one table for both inputs (#255) | passes |
| `issue102_tabulate_tablefmt_grid` | `format_attributes="tablefmt='grid'"` (#102) | passes |
| `issue102_tabulate_tablefmt_fancy_grid` | `format_attributes="tablefmt='fancy_grid'"` (#102) | passes |
| `issue102_tabulate_tablefmt_pipe` | `format_attributes="tablefmt='pipe'"` (#102) | passes |
| `issue102_tabulate_tablefmt_github` | `format_attributes="tablefmt='github'"` (#102) | passes |
| `issue102_tabulate_tablefmt_psql` | `format_attributes="tablefmt='psql'"` (#102) | passes |
| `issue102_tabulate_tablefmt_html` | `format_attributes="tablefmt='html'"` (#102) | passes |
| `issue102_tabulate_tablefmt_rst` | `format_attributes="tablefmt='rst'"` (#102) | passes |
| `issue102_tabulate_tablefmt_orgtbl` | `format_attributes="tablefmt='orgtbl'"` (#102) | passes |
| `issue102_tabulate_tablefmt_presto` | `format_attributes="tablefmt='presto'"` (#102) | passes |
| `issue102_tabulate_tablefmt_simple_grid` | `format_attributes="tablefmt='simple_grid'"` (#102) | passes |
| `issue102_tabulate_tablefmt_bare_word` | `tablefmt=psql`: a bare word is its own text (#102) | passes |
| `issue102_tabulate_floatfmt_numalign` | `floatfmt='.2f'` and `numalign='right'` (#102) | passes |
| `issue102_tabulate_stralign_center` | `stralign='center'` (#102) | passes |
| `issue102_tabulate_showindex` | `showindex=True` adds a row-number column (#102) | passes |
| `issue102_tabulate_colalign_disable_numparse` | `colalign` and `disable_numparse=True` (#102) | passes |
| `issue102_tabulate_group_output_tablefmt` | a group-specific output with `tablefmt='outline'` (#102) | passes |
| `issue102_tabulate_unknown_tablefmt_is_simple` | an unknown `tablefmt` draws `simple` (#102) | passes |
| `issue101_output_body_format` | `<output>` with `format = "json"` in its body (#101's repro) | passes |
| `issue101_output_body_overrides_attribute` | a body setting overrides the attribute of the same name (#101) | passes |
| `issue101_output_attribute_and_body_combine` | `format=` as an attribute, `path` and a `headers` list in the body (#101) | passes |
| `issue101_output_body_strict_false_is_bool` | `strict = False` in the body is a bool, so the table formatter's strict is off (#101) | passes |
| `issue101_output_body_yaml_load` | `load="yaml"` reads the body as YAML (#101) | passes |
| `issue101_output_body_json_load` | `load="json"` reads the body as JSON (#101) | passes |
| `issue101_output_body_ini_load_nested` | `load="ini"` gives sections, so `format` under `[s]` is no setting (#101) | passes |
| `issue101_output_body_load_text_is_not_settings` | with `load="text"` the body is not settings (#101) | passes |
| `issue101_output_body_name_for_group_output` | `name = "oo"` in the body names a group-specific output (#101) | passes |
| `issue101_output_body_comment_and_headers_string` | a `#` comment line and a `headers` string in the body (#101) | passes |
| `issue101_output_is_equal_python_body` | `is_equal` compares the results with the dict the body loads (#101) | passes |
| `issue101_output_is_equal_text_body` | `is_equal` with `load="text"` compares with the body's text (#101) | passes |
| `issue101_output_is_equal_yaml_list_body` | `is_equal` compares with a list a `load="yaml"` body loads (#101) | passes |
| `issue101_output_is_equal_json_list_body` | `is_equal` compares with a list a `load="json"` body loads (#101) | passes |
| `issue101_output_is_equal_python_list_body` | a python body that is one list literal loads it, as TTP's `eval` fallback (#101) | passes |
| `issue101_output_body_ini_no_section` | an `ini` body with a key before any `[section]` doesn't load, so the attributes stay (#101) | passes |
| `issue101_output_body_missing_int_table` | `missing = 0` in the body puts the int 0 in the table's cells (#101) | passes |
| `issue101_output_body_missing_int_csv` | `missing = 0` in the body gives `"0"` in csv (#101) | passes |
| `issue101_output_body_missing_int_tabulate` | `missing = 0` with `format = "tabulate"` (#101) | passes |
| `issue101_output_body_strict_zero` | `strict = 0` turns strict off, as Python's truth test does (#101) | passes |
| `issue101_output_body_csv_sep_int` | `sep = 1` is written as its str() (#101) | passes |
| `issue101_output_body_float_csv` | `missing = 1.0` and `sep = 2.0` are written as Python's str(), `1.0` and `2.0` (#101) | passes |
| `issue262_short_output_tags` | `<out>` and `<o>` are outputs (#262's repro) | passes |
| `issue262_short_output_tag_body` | `<out>` with its settings in the body (#262, #101) | passes |
| `issue262_short_group_tags` | `<g>` and `<grp>` are groups (#262) | passes |
| `issue262_nested_short_group` | a `<g>` child group inside a `<group>` (#262) | passes |
| `issue262_short_vars_tag` | `<v name="vv">` is a named `<vars>` tag (#262) | passes |
| `issue262_short_input_tag` | `<i>` and `<in>` are inputs (#262) | passes |
| `issue262_short_tag_quoted_gt` | a quoted `>` in a short tag's attribute (`<g name="b>c">`) doesn't end the tag (#262) | passes |
| `issue262_short_output_tag_quoted_gt` | the same for `<out format="json" description="a>b"/>` (#262) | passes |
| `issue262_short_group_dynamic_path` | `{{` in a `<g>`'s `name` is TTP's dynamic path (`<g name="ifs.{{ ifname }}">`), not text (#262) | passes |
| `issue262_nested_short_group_dynamic_path` | the same for a `<g name="ips.{{ ip }}">` child of a `<group>` (#262) | passes |
| `issue262_short_group_between_text_lines` | a `<g>` with no attributes between plain template lines is a child group (#262) | passes |
| `issue262_short_input_name_in_group_is_text` | an `<i>` on its own lines inside a group is text, as on main, where TTP reads an input tag and matches each line on its own (#262) | design |
| `issue262_short_tag_after_text_is_text` | `name <i>{{ name }}</i>` is text, as on main, where TTP's group matches nothing (#262) | design |
| `issue254_file_returner_with_self_returns_text` | `returner="file, self"` writes the file and returns the json text (#254) | passes |
| `issue254_file_returner_default_url_and_filename` | a named output without `url` or `filename` writes `./Output/<name>_output_<time>.txt` and returns its data (#254) | passes |
| `issue254_excel_with_file_returner_returns_data` | `format="excel"` with `returner="file"` saves the workbook and returns the data (#254) | passes |
| `issue80_deepdiff_input_before_after` | `deepdiff` compares the results of two named inputs, with a third input between them (#80) | passes |
| `issue80_deepdiff_add_field_verbose2` | positional input names, `add_field` and `verbose_level=2`: the results get the comparison as one more item (#80) | passes |
| `issue80_deepdiff_verbose0` | `verbose_level=0`: no `values_changed`, an added key as a list of paths (#80) | passes |
| `issue80_deepdiff_iterate` | `mode='iterate'`: the first input's results against each result of an input added twice (#80) | passes |
| `issue80_deepdiff_ignore_order` | `ignore_order=True` pairs a reordered and changed record by its distance (#80) | passes |
| `issue80_deepdiff_in_order_reordered` | the same without `ignore_order`: two keys added to one dict, listed in the results' key order (#414) | passes |
| `issue80_deepdiff_functions_attribute` | `functions="deepdiff(...)"` (#80) | passes |
| `issue80_deepdiff_macro_then_deepdiff` | `macro=` before `deepdiff=` runs first, in attribute order (#80) | passes |
| `issue80_deepdiff_var_before_types` | `var_before` with `type_changes` from `to_int` and `None` (#80) | passes |
| `issue80_deepdiff_multiline_diff` | a multi-line string's change has DeepDiff's unified `diff` (#80) | passes |
| `issue80_deepdiff_per_template_input_before` | `input_before` with `results="per_template"` fails the parse; TTP logs an error and returns the results | design |
| `issue80_deepdiff_template_before` | `template_before` compares with an earlier child template's results (#77, #303) | passes |
| `issue80_jinja2_config_loop` | `format="jinja2"` with a multi-line template: loops, `if`, filters, tests and whitespace control (#80) | passes |
| `issue80_jinja2_group_output` | a group-specific jinja2 output, with `sort(attribute=...)` and `%` formatting (#80) | passes |
| `issue80_jinja2_namespace_counts` | `namespace()` counters and `selectattr('down', 'defined')` (#80) | passes |
| `issue80_jinja2_unsupported_macro` | a `{% macro %}` tag fails the compile | design (outside the subset) |
| `issue266_traverse_attr_csv` | `format="csv" traverse="x"`: the csv formatter gets the rows at `x` (#266's repro) | passes |
| `issue266_traverse_attr` | `traverse="x"` runs, keeping the per-input list level (#266) | passes |
| `issue266_traverse_attr_two_inputs` | the same with two inputs (#266) | passes |
| `issue266_traverse_attr_per_template` | the same with `results="per_template"` (#266) | passes |
| `issue266_traverse_attr_dotted_path` | a quoted dotted path, `traverse="'a.b'"` (#266) | passes |
| `issue266_traverse_attr_not_strict_missing_key` | `strict=False` gives `{}` for a missing key (#266) | passes |
| `issue266_traverse_in_output_body` | `traverse = "x"` in the tag's body (#266, #101) | passes |
| `issue266_traverse_attr_returner_terminal` | with `returner="terminal"` the output returns its data as it came in (#266, #145) | passes |
| `issue266_dict_to_list_attr_path` | `dict_to_list="key_name='k', path='x'"` (#266) | passes |
| `issue266_dict_to_list_attr_path_per_template` | the same with `results="per_template"` (#266) | passes |
| `issue266_traverse_then_dict_to_list_default_key` | `traverse=` then `dict_to_list=""`, in attribute order, with the default `key_name` (#266) | passes |
| `issue266_traverse_then_functions` | `traverse=` before `functions=` runs first (#266) | passes |
| `issue266_traverse_then_chained_output` | a second output gets what the `traverse=` output returned (#266) | passes |
| `issue266_traverse_then_json_output` | the same with a `format="json"` second output (#266) | passes |
| `issue266_macro_then_traverse` | `macro=` before `traverse=` runs first (#266) | passes |
| `issue266_traverse_then_macro` | `traverse=` before `macro=` runs first (#266) | passes |
| `issue266_traverse_then_deepdiff` | `traverse=` before `deepdiff=` (#266, #80) | passes |
| `issue266_dict_to_list_then_deepdiff` | `dict_to_list=""` before `deepdiff=` with `add_field` (#266, #80) | passes |
| `issue266_is_equal_attr` | `is_equal=""` compares with the body (#266, #101) | passes |
| `issue266_group_output_traverse` | a group-specific output with `traverse=` (#266, #110) | passes |
| `issue273_unknown_format_returns_results` | `format="nosuch"` returns the results unformatted (#273's repro) | passes |
| `issue273_unknown_format_runs_functions` | an unknown format still runs the output's functions (#273) | passes |
| `issue273_function_name_is_not_a_format` | `format="traverse"` is not a formatter (#273) | passes |
| `issue74_extend_text_in_group` | an `<extend>` of a text-only template inside a group adds its line to the group (#74's repro) | passes |
| `issue74_extend_group_in_group` | an `<extend>` of a template with a group inside a group makes it a child group (#74) | passes |
| `issue74_extend_in_nested_group` | an `<extend>` inside a child group (#74) | passes |
| `issue74_extend_in_group_loads_only_groups` | inside a group only the extended template's groups load; its `<vars>`, `<input>` and `<lookup>` don't (#74) | passes |
| `issue74_extend_in_group_groups_filter` | `groups="1"` on an `<extend>` inside a group (#74) | passes |
| `issue74_extend_text_after_child_group` | a text-only extend after a child group adds its line before the child group, as TTP does (#74) | passes |
| `issue74_lines_after_extend_in_group_are_kept` | the template lines after an `<extend>` in a group are kept | design (TTP loses them) |
| `issue93_extend_named_vars_reach_result` | an extended template's `<vars name=...>` tags reach the result (#93) | passes |
| `issue93_extend_vars_filter_picks_named_tags` | `vars="site_info"` keeps that `<vars name=...>` tag and drops the unnamed `<vars>` (#93) | passes |
| `issue93_extend_vars_in_place` | the extended `<vars>` load where the `<extend>` is: they override `<vars>` before it, and `<vars>` after it override them (#93) | passes |
| `issue93_extend_groups_inputs_lookups_filters` | `groups=`, `inputs=` and `lookups=` together (#93) | passes |
| `issue93_nested_extend_loads_all_tags` | a template that a top-level extended template extends loads all its tags | design (TTP loads only its groups) |
| `issue202_extend_macro_renames_group` | `<extend macro=...>` runs the macro on the extended template's text (#202's repro) | passes |
| `issue202_extend_macro_missing_name_is_skipped` | a `macro=` no macro block defines is skipped (#202) | passes |
| `issue202_extend_macro_in_group` | `macro=` on an `<extend>` inside a group (#202) | passes |
| `issue202_extend_macro_defined_after_extend` | the macro block may come after the `<extend>` (#202) | passes |
| `issue202_extend_macro_from_extended_template_not_used` | a macro an extended template defines isn't used by a later `<extend>`'s `macro=` (#202) | passes |
| `issue77_named_and_unnamed_children` | each child `<template>` has its own results (#77's repro) | passes |
| `issue77_children_structure_dictionary` | `result(structure="dictionary")`: an unnamed child is named by its index (#77) | passes |
| `issue77_same_name_children_dictionary` | two children with one name: the later one's results are kept (#77) | passes |
| `issue77_sibling_top_level_templates` | several top-level `<template>` tags are child templates (#77) | passes |
| `issue77_child_own_tags` | a child's `<input>`, `<vars>`, `<lookup>`, `<macro>` and `<output>` are its own (#77) | passes |
| `issue77_child_macro_not_shared` | a child can't call the top template's or another child's macro (#77) | passes |
| `issue77_child_results_per_template` | `results="per_template"` on one child only (#77) | passes |
| `issue77_child_input_routing` | a child's `<input groups=>` and a group's `input=` route within that child (#77) | passes |
| `issue77_extend_named_template` | an `<extend>` of a named `<template>` adds a child template (#77) | passes |
| `issue77_extend_named_template_dictionary` | the same with `structure="dictionary"` (#77) | passes |
| `issue77_root_groups_alongside_children` | the top template's own groups, `<input>` and output are parsed as a template of their own, the last item; the child's results stay TTP's, first | design (TTP drops them) |
| `issue77_root_input_without_root_groups` | a top template without groups of its own: its `<input>` data reaches no child, as in TTP (#77) | passes |
| `issue281_child_ignores_root_vars` | a child doesn't see the top template's `<vars>`: `set()` keeps its text and the output's `condition=` fails (#281's repro) | passes |
| `issue281_child_own_vars` | a child's own `<vars>` win over the top template's (#281) | passes |
| `issue281_child_ignores_sibling_vars` | a child doesn't see another child's `<vars>` (#281) | passes |
| `issue274_functions_traverse` | `functions="traverse('x')"` keeps the per-input list level (#274's repro) | passes |
| `issue274_functions_traverse_two_inputs` | the same with two inputs (#274) | passes |
| `issue274_functions_traverse_per_template` | the same with `results="per_template"` (#274) | passes |
| `issue274_traverse_strict_false_positional` | `traverse="'y', False"`: an unquoted `False` as positional `strict` gives `{}` (#274) | passes |
| `issue274_traverse_strict_zero_positional` | `traverse="'y', 0"`: `0` as positional `strict` gives `{}` (#274) | passes |
| `issue275_dict_to_list_no_path` | `dict_to_list` without `path` leaves the results as they are (#275's repro) | passes |
| `issue275_dict_to_list_path` | `dict_to_list` with `path` keeps the per-input list level (#275's repro) | passes |
| `issue275_dict_to_list_path_two_inputs` | the same with two inputs (#275) | passes |
| `issue275_dict_to_list_path_missing` | a missing `path` gives `[]` without `strict` (#275) | passes |
| `issue275_dict_to_list_positional_args` | `dict_to_list('k', 'y')`: positional `key_name` and `path` (#275) | passes |
| `issue266_traverse_arg_is_not_a_var` | `traverse="x"` with a `<vars>` variable `x` is the key `x`, as TTP doesn't read output function arguments as template variables (#266) | passes |
| `issue275_dict_to_list_arg_is_not_a_var` | the same for `dict_to_list('k', 'x')` with a `<vars>` variable `k` (#275) | passes |
| `issue263_yaml_scalar_quoting` | `format="yaml"` quotes strings YAML 1.1 reads as another type (`'yes'`, `'007'`, `'null'`), indicators (`'a: b'`, `'- x'`) and non-ASCII (`"caf\xE9"`) as PyYAML does (#263) | passes |
| `issue263_json_then_yaml_output` | a `format="yaml"` output after a `format="json"` one writes the JSON text as a double-quoted string (#263) | passes |
| `issue279_pprint_wraps_at_width_80` | `format="pprint"` wraps at width 80 and indents by 4 (#279's repro) | passes |
| `issue279_pprint_splits_long_strings` | a long string is split into adjacent literals (#279) | passes |
| `issue239_pathchar_group_path` | `<template pathchar="/">` splits group paths on `/` (#239's repro) | passes |
| `issue239_pathchar_dot_in_segment` | a `.` in a `pathchar="/"` path is part of a key (#239) | passes |
| `issue239_pathchar_child_groups` | child groups' relative and absolute paths split on the pathchar (#239) | passes |
| `issue239_pathchar_anonymous_absolute` | an absolute child path under an anonymous group (#239) | passes |
| `issue239_pathchar_multichar` | a two-character pathchar, `::` (#239) | passes |
| `issue239_pathchar_regex_char` | a pathchar that is a regex character, `|` (#239) | passes |
| `issue239_pathchar_child_template_not_inherited` | a child `<template>` doesn't take its parent's pathchar (#239) | passes |
| `issue239_pathchar_child_template_own` | a child `<template>` has its own pathchar (#239) | passes |
| `issue239_pathchar_input_groups` | an input's `groups=` names a pathchar group by its `.`-joined name (#239, #238) | passes |
| `issue239_pathchar_lookup_itemize_use_dot` | `lookup` and `itemize` paths split on `.` whatever the pathchar (#239) | passes |
| `issue239_pathchar_traverse_uses_dot` | output `traverse` splits on `.` whatever the pathchar (#239) | passes |
| `issue239_pathchar_per_template` | pathchar with `results="per_template"` (#239) | passes |
| `issue95_template_file_relative_to_cwd` | a template given as a file path relative to the working directory (#95) | passes |
| `issue95_template_file_in_templates_dir` | a template given as a file name inside `TTP_TEMPLATES_DIR` (`NAME.env.json`) (#95's repro) | passes |
| `issue95_template_name_without_file_is_text` | a file name with no file is template text (#95) | passes |
| `issue95_template_file_name_with_newline_is_text` | a file path with a trailing newline is template text, as `os.path.isfile` finds no such file (#95) | passes |
| `issue268_upper_case_output_and_group` | `<Output>` and `<GROUP>` are tags (#268's repro) | passes |
| `issue268_upper_case_template_root` | `<Template>` is the root template (#268) | passes |
| `issue268_upper_case_child_template` | `<TEMPLATE>` is a child template (#268) | passes |
| `issue268_upper_case_nested_group` | `<Group>` and `<GRP>` child groups (#268) | passes |
| `issue268_upper_case_short_tags` | `<G>`, `<Grp>` and `<O>` (#268) | passes |
| `issue268_upper_case_input_tags` | `<Input>` and `<IN>` (#268) | passes |
| `issue268_upper_case_vars_tags` | `<Vars>`, `<VARIABLES>` and `<V>` (#268) | passes |
| `issue268_upper_case_lookup_macro_doc` | `<Doc>`, `<Lookup>` and `<MACRO>` (#268) | passes |
| `issue268_upper_case_extend_is_not_a_tag` | `<Extend>` is no extend tag, as in TTP (#268) | passes |
| `issue268_upper_case_input_in_group_is_text` | `<Input>` inside a group is text (#268) | passes |
| `issue268_group_attribute_names` | group options `NAME=`, `Default=`, `CHAIN=`, `Input=`, `Method=` in any case (#268) | passes |
| `issue268_input_attribute_names` | input `Name=` and `Functions=` in any case; `Groups=` is overridden by TTP's default (#268) | passes |
| `issue288_output_setting_names_any_case` | output `Functions=` and `Name=` in any case (#288's repro) | passes |
| `issue288_output_body_setting_names_any_case` | output body `Functions = ...` and `Condition=` in any case (#288) | passes |
| `issue288_output_format_and_function_attrs_lower_case_only` | output `Format=` and `Traverse=` are read in lower case only, as in TTP (#288) | passes |
| `issue288_group_output_name_any_case` | a group's `Output=` names an `<output NAME=...>` (#288) | passes |
| `issue246_input_url_file` | `<input url=...>` naming a file parses it (#246's repro) | passes |
| `issue246_input_body_python` | `url = "..."` in a `load="python"` body (#246) | passes |
| `issue246_input_body_yaml` | `url:` in a `load="yaml"` body (#246) | passes |
| `issue246_input_body_json` | a `url` list in a `load="json"` body (#246) | passes |
| `issue246_input_body_groups` | `groups = "..."` in the body picks the groups (#246) | passes |
| `issue246_input_url_then_passed_input` | the url's file is parsed before data added under another name (#246) | passes |
| `issue94_input_url_directory_filters` | a url directory's files kept by `filters` (#94's repro) | passes |
| `issue94_input_url_directory_all_files` | every file of a url directory, not its subdirectory (#94); the hosts' key order follows the files, read sorted where TTP takes `os.listdir`'s order (#414) | design (file order) |
| `issue94_input_url_directory_extensions` | a url directory's files kept by `extensions` (#94) | passes |
| `issue94_input_url_template_base_path` | the template's `base_path` before the url (#94) | passes |
| `issue94_child_template_inherits_base_path` | a child `<template>`'s url and group `input=` use the top template's `base_path` (#94) | passes |
| `issue94_child_template_own_base_path` | a child `<template>`'s own `base_path` overrides its parent's (#94) | passes |
| `issue246_input_load_text_without_body_reads_url` | a `load="text"` tag without a body reads its url (#246) | passes |
| `issue246_input_load_text_with_spaces` | `load="text "` is read as `load="text"` (#246) | passes |
| `issue94_input_url_getfilename` | `getfilename` gives a url file's path (#94) | passes |
| `issue94_input_url_several_urls` | a `url` list in the body: a file and a directory (#94) | passes |
| `issue240_group_input_file` | a group's `input=` naming a file parses it (#240's repro) | passes |
| `issue240_group_input_directory` | a group's `input=` naming a directory parses its files (#240); key order as `issue94_input_url_directory_all_files` (#414) | design (file order) |
| `issue240_group_input_two_paths` | a group's `input=` naming two paths (#240) | passes |
| `issue240_group_input_glob_loads_nothing` | a glob in `input=` loads nothing, as in TTP (#240) | passes |
| `issue240_group_input_file_and_passed_input` | the group parses its file only; other groups parse the added data (#240) | passes |
| `issue211_extract_commands_ios_brief` | `extract_commands` keeps one IOS command's output (#211's repro) | passes |
| `issue211_extract_commands_two_commands` | two commands, kept in the order given (#211) | passes |
| `issue211_extract_commands_command_is_regex` | a `\|` in a command is regex alternation, as in TTP, so `show run \| section interface` keeps only the prompt line (#211) | passes |
| `issue211_extract_commands_not_found_keeps_data` | a command not in the data keeps all of it (#211) | passes |
| `issue211_extract_commands_ios_xr` | an IOS XR prompt (#211) | passes |
| `issue211_extract_commands_junos` | a Junos prompt, with the `\|` escaped (#211) | passes |
| `issue211_extract_commands_functions_attribute` | `functions="extract_commands(...)"` (#211) | passes |
| `issue211_extract_commands_body_yaml` | `extract_commands:` in a `load="yaml"` body (#211, #246) | passes |
| `issue296_template_directory` | a template given as a directory path loads its file, not its subdirectory (#296's repro) | passes |
| `issue196_group_to_int_python_int` | group `to_int` converts a float (`3.7` is `3`), a bool, `"1_000"`, Unicode digits and a float past 2\*\*64 as Python's `int()` does (#196's repro) | passes |
| `issue196_group_to_int_intlist_items` | `intlist=True` converts each list item the same way, a big int included (#196) | passes |
| `issue196_group_to_int_intlist_not_true` | `intlist=1` isn't `True`, so the list stays as it is (#196) | passes |
| `issue220_exclude_val_int_argument` | `exclude_val="n, 1"` compares the int `1` with the string `"1"`, so nothing is dropped (#220's repro) | passes |
| `issue220_contains_val_list_membership` | `contains_val="n, 1"` on a list of ints is membership (#220) | passes |
| `issue220_contains_val_string_in_list` | `contains_val="n, '1'"` on `["12"]` is membership, not a substring (#220) | passes |
| `issue261_equal_keywords` | `equal="value='a', key='k'"` binds by keyword (#261's repro) | passes |
| `issue261_equal_positional_and_keyword` | `equal="'k', value='a'"` (#261) | passes |
| `issue261_contains_val_keywords` | `contains_val="key='k', value='a'"` (#261) | passes |
| `issue261_exclude_val_keywords` | `exclude_val="key='k', value='a'"` (#261) | passes |
| `issue261_record_keywords` | `record="source='k', target='rk'"` records `rk` for a later group's `set` (#261) | passes |
| `issue261_set_keywords` | `set="source='zz', target='t', default='d'"` (#261) | passes |
| `issue261_set_source_keyword` | `set="source='zz'"` (#261) | passes |
| `issue261_set_positional_default` | `set="'zz', 't', 'd'"`: the third positional argument is the default (#261) | passes |
| `issue261_set_python_values` | `set`'s default is a Python value: `1`, `None`, `[1, 2]` (#261) | passes |
| `issue261_set_reads_record_field` | `set="k"` on a record that matched `k` keeps the match, where TTP sets the text `"k"` | design |
| `issue261_set_other_target_takes_text` | `set="a, b"` on a record that matched `a` sets `b` to the text `"a"`, as in TTP: only a `set` without a target reads the record (#261) | passes |
| `issue261_underscore_template_vars` | `set`, `equal`, `contains_val` and `exclude_val` read a template variable whose name starts with `_` (#261) | passes |
| `issue261_set_internal_names` | `set="_recorded_vars"`, `set="_args"` set the text, and `record` can save a variable named `_datum_vars`: gottp's own arguments never collide with a name (#261) | passes |
| `issue261_to_ip_positional` | `to_ip="ip, mask"` gives the interface `"ip/prefix"` for a prefix length, a netmask, a hostmask and IPv6, and keeps what isn't one (#261) | passes |
| `issue261_to_ip_keywords` | `to_ip="mask_key='mask', ip_key='ip'"` (#261) | passes |
| `issue234_join_non_list` | `join` returns a value that isn't a list unchanged (#234's repro) | passes |
| `issue278_match_to_int_big_int` | match `to_int` keeps every digit of an int past 64 bits, positive and negative (#278's repro) | passes |
| `issue278_group_to_int_big_int` | the same for the group `to_int=` (#278) | passes |
| `issue278_match_to_float_to_int_big` | `to_float \| to_int` truncates a float, `1e20` to `100000000000000000000` (#278) | passes |
| `issue222_match_to_int_python_int` | match `to_int` reads Unicode digits and `1_000`, and keeps `1__0`, `_1`, `1.5` and `0x10`, as `int()` does (#222's repro) | passes |
| `issue235_greaterthan_digits_only` | `greaterthan("2")` passes digits only: not `-5`, `+5`, `1.5`, `3.0` or `1e1`; `007`, `٣` and a 20-digit int pass (#235's repro) | passes |
| `issue235_lessthan_digits_only` | the same for `lessthan("2")` (#235) | passes |
| `issue235_greaterthan_unicode_argument` | the argument may be a Unicode digit, `greaterthan("٢")` (#235) | passes |
| `issue75_group_lookup_attr_replace_default` | group `lookup=` replaces the key's value by default (#75's repro) | passes |
| `issue75_group_lookup_attr_add_field` | `add_field` adds the value, a dict too (#75) | passes |
| `issue75_group_lookup_attr_update` | `update=True` merges a dict value; a value that isn't a dict replaces the key's (#75) | passes |
| `issue75_group_lookup_replace_false_does_nothing` | `replace=False` without `add_field` or `update` does nothing (#75) | passes |
| `issue75_group_lookup_missing_table_key_or_name` | a missing table, a missing key or no `name` keeps the record (#75) | passes |
| `issue75_group_lookup_functions_and_positional` | `functions="lookup(...)"` and positional arguments (#75) | passes |
| `issue75_group_lookup_runs_in_attribute_order` | `lookup=` runs in attribute order with `contains=` (#75) | passes |
| `issue75_group_lookup_child_group` | `lookup=` on a child group (#75) | passes |
| `issue75_group_lookup_key_by_python_value` | the key's value is looked up by its Python value: an int doesn't find an ini table's string key (#75) | passes |
| `issue75_group_lookup_int_and_str_keys` | a python table's int, float, `True` and string keys, and a yaml table's int keys (#75) | passes |
| `lookup_match_key_by_python_value` | the match `lookup()` finds a value by its Python value: `to_int`'s 1 finds a python or yaml table's int key 1, and the string `"1"` finds a string key only (#75) | passes |
| `issue244_child_group_empty_name` | a child `<group name="">` saves under the key `""` (#244's repro) | passes |
| `issue244_nested_empty_names` | nested `name=""` children, one with several records (#244) | passes |
| `issue244_top_group_empty_name_is_anonymous` | a top group's `name=""` is anonymous (#244) | passes |
| `issue298_unknown_attr_no_record_no_error` | an unknown group attribute on a group that saves no record doesn't fail the parse (#298) | passes |
| `issue305_output_tag_in_group_is_child_group` | `<output name="x">` inside a group is a child group (#305's repro) | passes |
| `issue305_known_tags_in_group_are_child_groups` | `<input>`, `<vars>`, `<lookup>`, `<macro>`, `<doc>`, `<template>` inside a group are child groups (#305) | passes |
| `issue305_known_tag_in_group_without_name_is_anonymous` | such a child without `name=` is anonymous (#305) | passes |
| `issue305_unknown_tag_in_group_is_text` | `<td>{{ v }}</td>` inside a group is text, with a warning; TTP reads it as a child group (#305) | design |
| `issue305_case_tag_in_group_is_text` | `<Output>` inside a group is text, with a warning; TTP reads it as a child group (#305) | design |
| `issue317_keyword_arguments` | match functions take keyword arguments: `item(item_index=0)`, `resub(old=, new=)`, `sformat(string=)`, `startswith_re(pattern=)`, `uptimeparse(format=)`, `unrange(rangechar=, joinchar=)` (#317's repro) | passes |
| `issue317_keyword_argument_is_literal` | a keyword argument isn't read as a template variable: `equal(value="V")` compares with the text `V` (#317) | passes |
| `issue317_contains_without_patterns` | `contains` without arguments drops the match (#317) | passes |
| `issue317_conditional_set_value_keyword` | `set(value="x")` on a line with text (#317) | passes |
| `issue317_truncate_words` | `truncate(n)` keeps the first `n` words; a negative `n` drops words from the end (#317) | passes |
| `issue317_cidr_match_keeps_text` | `cidr_match` keeps text that isn't an IP address (#317) | passes |
| `issue243_ignore_after_rejected_match` | a `{{ v \| ignore }}` line whose earlier variable rejects the match doesn't raise (#243) | passes |
| `issue248_void_discards_line_match` | `void` discards the line's whole match (#248's repro) | passes |
| `issue248_void_own_line` | `void` on its own line discards that line's match only (#248) | passes |
| `issue290_is_ip_ipv6` | `is_ip` keeps IPv6 addresses and interfaces (#290's repro) | passes |
| `issue318_to_float_python_syntax` | `to_float` reads Python's `float()` syntax: `1_000.5`, `1e3`, `.5`, surrounding spaces (#318) | passes |
| `issue92_to_ip_address_netmask` | `to_ip \| with_prefixlen` on "address netmask" (#92's repro) | passes |
| `issue92_to_ip_forms` | `to_ip` gives Python's `str()` of the address or interface, IPv6 compressed (#92) | passes |
| `issue217_fstring_argument` | `re(f"\d+")` and `rf"..."` arguments (#217's repro) | passes |
| `issue190_macro_returns_global_then_changes_it` | a macro returns a module-level dict and the next macro changes it in place (#190's repro) | passes |
| `issue190_global_counter` | a module-level counter and list that a group macro changes, record by record (#190) | passes |
| `issue190_global_cache_across_groups` | one group's macro fills a module-level dict that another group's macro reads (#190) | passes |
| `issue190_global_counter_output_macro` | a group macro counts records in a module-level dict that an output macro reads (#190) | passes |
| `issue205_recursive_function` | a function that calls itself (#205's repro) | passes |
| `issue205_recursive_walk_output_macro` | an output macro that walks the results recursively (#205) | passes |
| `issue205_top_level_reassign` | a top-level name assigned twice (#205's repro) | passes |
| `issue205_top_level_for_and_if` | a table built by a top-level `for` and `if` (#205) | passes |
| `issue205_while_loop` | a `while` loop in a macro (#205) | passes |
| `issue206_ttp_vars_group_macro` | a group macro reads `_ttp_["vars"]` (#206's repro) | passes |
| `issue206_ttp_vars_match_macro` | a match variable macro reads `_ttp_["vars"]` (#206's repro) | passes |
| `issue206_global_vars_output_macro` | an output macro reads a `count(globvar=)` total from `_ttp_["global_vars"]` (TTP's docs example, #206) | passes |
| `issue206_ttp_at_block_top_level` | a block's top-level code reads `_ttp_["python_major_version"]` and `_ttp_["macro"]`; `"match" in _ttp_` (#206) | passes |
| `issue206_record_then_read_vars` | a macro reads values `record()` saved, from `_ttp_["vars"]` and `_ttp_["global_vars"]` (#206) | passes |
| `issue228_generator_expression_in_parentheses` | generator expressions in parentheses of their own, as call arguments (#228's repro) | passes |
| `issue228_generator_implicit_concatenation` | a generator expression whose item is adjacent string literals (#228) | passes |
| `issue228_generator_reused` | a generator expression assigned to a name and iterated twice: gottp fails the compile (#228) | design |
| `issue228_implicit_string_concatenation` | adjacent string literals, with `u""`, across lines and before `%` (#228's repro) | passes |
| `issue228_named_unicode_escape` | `\N{name}` escapes (#228's repro) | passes |
| `issue233_str_of_bytes` | `str()` and `repr()` of bytes (#233's repro) | passes |
| `issue160_exact_space_variable` | `{{ _exact_space_ }}` as a variable of its own: TTP reads a `WORD` variable saved under its name, gottp an indicator that captures nothing (#160's repro) | design |
| `issue160_exact_space_variable_trailing_space` | `v {{ x }} {{ _exact_space_ }}` on `v ab ` and `v cd`: gottp matches both (the indicator needs no space before it), TTP neither, since its `WORD` needs a word (#160) | design |
| `issue160_exact_before_variable` | `mtu {{ _exact_ }} {{ x }}` captures `x` on `mtu 1500`; TTP's `WORD` `_exact_` needs two words (#160) | design |
| `issue160_exact_variable` | `{{ _exact_ }}` as a variable of its own: a `WORD` variable in TTP, an indicator in gottp (#160) | design |
| `issue160_exact_after_set` | ` shutdown{{ s | set(down) }}{{ _exact_ }}`: gottp sets `s` with no `_exact_` key, TTP gives `_exact_` the whole line (#160) | design |
| `issue177_headers_wide_column` | a `_headers_` column wider than 1000 characters (#177's repro) | passes |
| `issue181_end_cut_two_start_matches` | two start lines match one data line past the last `_end_`: TTP keeps the second (#181's repro) | passes |
| `issue181_end_cut_three_start_matches` | three start lines on one data line past the cut: the second is kept (#181) | passes |
| `issue181_end_cut_child_group` | the same in a child group, whose matches share the line with the parent's (#181) | passes |
| `issue218_default_before_phrase` | a `default()` variable without a regex before a `PHRASE` takes one word (#218's repro) | passes |
| `issue218_default_before_fixed_re` | a `default()` variable without a regex before a fixed two-word `re()` takes more than a word when it must, so the line TTP drops still matches (#218) | design |
| `issue218_orphrase_before_default` | an `ORPHRASE` before a `default()` variable without a regex takes all but the last word, as in TTP (#218's repro) | passes |
| `issue219_fallback_default_skips_chain` | a missing last column takes the default as written, without the functions after `default()`; TTP drops the line (#219's repro) | design |
| `issue226_column0_set_sees_record` | a column-0 text-less `set()` line gets the value another group's `record()` saved, per input (#226's repro) | passes |
| `issue226_column0_set_sees_count_globvar` | the same with `count(globvar=)` and a `<vars>` default (#226) | passes |
| `issue215_re_word_boundary_unicode` | `re("\\b\\w+\\b")` matches `été`, `x日本` and `١٢` (#215's repro) | passes |
| `issue215_resub_word_boundary_unicode` | `resub("\\b", "#", 0)` marks the Unicode word boundaries of `été-x` (#215) | passes |
| `issue215_ascii_flag_word_boundary` | `(?a:\\b)` is ASCII: `été` has no boundary before `é` (#215) | passes |
| `issue215_line_contains_re_word_boundary` | a `_line_` variable's `contains_re("\\bété\\b")` (#215) | passes |
| `issue215_vars_regex_word_boundary` | a `<vars>` regex with `\b` named in `re()` (#215) | passes |
| `issue216_resub_empty_match_after_match` | `resub("x*", "-", 0)` on `abxd` gives `-a-b--d-` (#216's repro) | passes |
| `issue216_resuball_empty_match_after_match` | the same for `resuball`, and `resub("b?", ...)` (#216) | passes |
| `issue224_resuball_string_var_literal` | `resuball` matches a string variable's value as plain text (#224's repro) | passes |
| `issue224_resub_string_var_literal` | so does `resub` (#224) | passes |
| `issue224_resuball_dict_and_list_vars` | dict, list (non-string items skipped) and int variables, and a replacement that names a variable (#224) | passes |
| `issue224_resuball_dict_order` | a dict whose replacements depend on their order replaces in the dict's written order, as TTP does (#336) | passes |
| `issue224_resuball_dict_three_keys` | a three-key dict that sorted order and its reverse agree on, but TTP's written order doesn't, replaces in the written order (#336) | passes |
| `issue224_resub_count_keyword` | `resub`'s `count=`, `old=` and `new=` keywords; a keyword argument is never read as a template variable (#224) | passes |
| `issue225_re_ignorecase_dotless_i` | `(?i:i\\w+)` matches `ıx`, `İx` and `Ix` (#225's repro) | passes |
| `issue225_re_ascii_ignorecase` | `(?ai:k\\w)` doesn't match the Kelvin sign, and `(?i:[^a-z]+)` doesn't match `ı` (#225) | passes |
| `issue225_contains_re_ignorecase` | `contains_re("(?i)İ")` keeps `i` and `I` (#225) | passes |
| `issue291_set_line_with_word_after` | ` shutdown {{ x \| set(True) }}` doesn't match ` shutdown now`; trailing spaces are fine (#291's repro) | passes |
| `issue291_set_lines_cisco_interfaces` | IOS interface flags: ` spanning-tree portfast edge`, ` switchport mode access trunk` and ` mtu 1500` (for ` mtu 9000 {{ j \| set(True) }}`) set nothing (#291) | passes |
| `issue291_set_lines_junos` | a Junos flag line with a comment after it (`default-address-selection; # ...`) sets nothing (#291) | passes |
| `issue291_set_line_start_indicator` | ` vlan 10 {{ v \| set(ten) }} {{ _start_ }}` starts a record only on ` vlan 10`, not ` vlan 11`: the text check runs on a line with an indicator (#291) | passes |
| `issue291_set_line_chain` | ` shutdown {{ d \| chain("s") }}`, with `s = "set(True)"`, doesn't match ` shutdown now`: a `set()` from a `chain()` gets the text check (#291) | passes |
| `issue291_set_line_spacing` | ` mtu  9000` matches ` mtu 9000 {{ j \| set(True) }}` (other spacing), TTP drops it; ` mtu 1500` and ` shutdown now` match neither (#291) | design |
| `issue338_set_cuts_line_regex` | `X {{ v }} {{ w \| set(bogus=1) }} Y {{ z }}` matches `X 1 Y 2` and skips the malformed `set()`, which TTP never calls after a capture (#352); TTP's regex ends at the `set()` (#338's repro) | design |
| `issue338_variable_after_set_gets_whole_line` | a variable after the `set()` captures on gottp's whole-line match; TTP's line ends at the `set()` and the variable gets the whole line (#338) | design |
| `issue338_capture_before_set` | text and a variable after a `set()` that follows a capture are matched; TTP's line ends at the `set()` and never sets it (#154, #338) | design |
| `issue338_text_after_set` | ` spanning-tree portfast {{ pf \| set(True) }} edge` and ` admin-status {{ a \| set(True) }} up` set on their lines; TTP sets neither (#338) | design |
| `issue324_to_ip_attributes` | `to_ip` returns an `ipaddress` object whose `network`, `ip`, `version`, `with_netmask`, `with_hostmask`, `exploded`, `netmask` and `reverse_pointer` later functions read (#324's repro) | passes |
| `issue324_to_net_attributes` | `to_net`'s `broadcast_address`, `num_addresses`, `prefixlen`, `supernet`, `hostmask`, `network_address` and `with_netmask` (#324) | passes |
| `issue324_is_private_filter` | `to_ip \| is_private` and `to_ip \| is_global` filter, as a `True`/`False` attribute does (#324) | passes |
| `issue324_ip_info_ipv6` | `ip_info` of an IPv6 interface and of a `to_ip` object (#324) | passes |
| `issue324_to_ip_text_result` | `to_list`, `copy`, `sformat` and `to_int` of an `ipaddress` object (#324) | passes |
| `issue324_ip_object_read_as_text` | `to_ip \| is_ip` and `to_ip \| equal("...")` read the object as its text; TTP's never match it (#324) | design |
| `issue325_cidr_match_ipv6` | `cidr_match` with an IPv6 prefix and IPv6 values; an IPv4 value doesn't match (#325's repro) | passes |
| `issue325_cidr_match_own_mask` | a value with its own mask matches when its network overlaps the prefix; text is kept (#325) | passes |
| `issue325_cidr_match_var_prefix` | `cidr_match(PFX)` reads a template variable, and `to_ip \| cidr_match` takes the object (#325) | passes |
| `issue326_non_string_values` | functions after `to_list`, `to_float` and `to_int` give Python's results (`append(1)`, `to_str`, `contains`, `to_list`, `cidr_match`, `unrange`) (#326's repro) | passes |
| `issue326_non_string_arguments` | `item(1.5)`, `to_cidr`, `prepend(None)` on a list, `to_int \| to_net`, `contains(1)` on a list (#326) | passes |
| `issue327_literal_arguments` | `unrange(V, ",")`, `resub("b", V)`, `replaceall("X", V)` and `join(V)` read `V` as text (#327's repro) | passes |
| `issue327_get_arg_from_vars` | `contains`, `contains_re`, `sformat`, `append` and `equal` read a template variable (#327) | passes |
| `issue327_greaterthan_lookup_read_variable` | `greaterthan(MIN)` and `lookup(TABLE)` read the variables; TTP reads the text and drops or finds nothing (#327) | design |
| `issue328_rlookup` | `rlookup` gives the first key's value, or adds it with `add_field`, from a python lookup and an ini section (#328's repro) | passes |
| `issue328_gpvlookup` | `gpvlookup` gives the list of matching keys, with `multimatch`, `add_field` and `record` (#328) | passes |
| `issue315_child_groups_normalize_to_same_name` | child groups `v*` and `v` in different parents compile and parse as in TTP (#315's repro) | passes |
| `issue315_star_child_and_empty_grandchild` | a child `*` with a grandchild `""` (#315) | passes |
| `issue315_top_groups_foo_and_foo_star` | top groups `foo` and `foo*` (#315) | passes |
| `issue322_group_set_none_bool_keys` | a group `set` with a `None`, `True`, `False` or int key gives the keys as Python's `json.dumps` writes them (#322) | passes |
| `issue306_match_lookup_group_same_input` | the match function's `lookup(group=...)` doesn't read the input being parsed, as in TTP (#306's repro) | passes |
| `issue306_match_lookup_group_earlier_input` | ...it reads the template's earlier inputs' results (#306's repro) | passes |
| `issue306_group_lookup_group_later_group_same_input` | the group function's `group=` finds no records of a group later in the template (#306) | passes |
| `issue306_group_lookup_group_earlier_input` | ...but finds them in an earlier input's results (#306) | passes |
| `issue306_group_lookup_group_per_template` | with `per_template`, an earlier input's records are in the results being built (#306) | passes |
| `issue306_group_lookup_group_dotted_path` | `group='m.x'` walks a path (#306) | passes |
| `issue306_group_lookup_group_list_adds_none` | a group whose results are a list is no table: `add_field` adds `None`, as in TTP (#306) | passes |
| `issue306_group_lookup_group_own_earlier_record` | a group looks up its own earlier record (#306) | passes |
| `issue306_match_lookup_template_self_earlier_input` | `lookup(template=...)` naming its own template reads its first input's results (#306) | passes |
| `issue306_lookup_template_path` | `template='b.maps'` in the group and the match function (#306) | passes |
| `issue306_match_lookup_template_per_template_and_missing` | a `per_template` template's results, and a name no template has (#306) | passes |
| `issue306_lookup_template_before_outputs` | a template's results are read before its outputs run (#306) | passes |
| `issue336_resuball_dict_written_order_yaml` | `resuball` with a yaml `<vars>` dict replaces in the written order (#336) | passes |
| `issue369_replaceall_dict_written_order` | `replaceall` with dict variables replaces in the written order: `Te` before `Gi`, `Gi` before `TenGi` (#369's repro) | passes |
| `issue369_replaceall_dict_in_chain` | the same through a `<vars>` `chain()` (#369) | passes |
| `issue370_rlookup_ini_section_order` | `rlookup` takes an `ini` section's keys in written order (#370's repro) | passes |
| `issue370_rlookup_top_level_order` | `rlookup` and `gpvlookup` take a python, yaml and json lookup's top-level keys in written order (#370) | passes |
| `issue307_ini_default_interpolation_continuation` | `[DEFAULT]`, `%(name)s`, `%%` and a continuation line, as configparser reads them (#307's repro) | passes |
| `issue307_ini_duplicate_section_stops_read` | a section written twice stops the read there, keeping what was read before (#307) | passes |
| `issue307_ini_lookup_default` | an `ini` `<lookup>`'s `[DEFAULT]` options are in each section (#307) | passes |
| `issue351_trailing_defaults_after_phrase` | regex-less `default()` columns ending a line after `ORPHRASE`, `PHRASE` and `re(".+")` split as TTP does (#351's repro) | passes |
| `issue381_trailing_default_with_regex_after_phrase` | a trailing run of `default()` columns, some with a regex of their own, after `ORPHRASE` or `PHRASE` splits as TTP's regex does (#381's repro) | passes |
| `issue380_set_line_functions_after_set` | on a line of text and `set()` variables the functions after `set()` run on its value: `upper`, `to_int`, `to_ip \| network`, a variable, `True \| to_str`, filters that keep and drop, `let` (#380's repro) | passes |
| `issue381_trailing_default_after_regex_column` | a trailing `default()` column after columns with a regex of their own (`DIGIT`, `WORD`), after `ORPHRASE` or `PHRASE`, splits as TTP's regex does (#381) | passes |
| `issue380_set_line_record_let_default` | on a line of text and `set()` variables, `record` and `let` after `set()` see its value, and a `default()` before or after it keeps an empty set value (#380) | passes |
| `issue154_set_after_capture_failing_filter` | a filter after or before a `set()` after a capture that rejects the value leaves only that variable out; the captured values are kept, as in TTP (#154) | passes |
| `issue352_uncalled_set_rejected_call` | `set(bogus=1)` and `set(1, 2)` after a capture are skipped, as TTP never calls them (#352's repro) | passes |
| `issue394_function_before_set_changes_text` | `foo {{ y \| upper \| set('abc') }}`: `upper` changes the line's text, so TTP's `set_func` check drops the line (#394's repro) | passes |
| `issue394_second_set_on_set_line` | `ch {{ c \| set("v") \| set("w") }}` and `baz {{ w \| upper \| set("q") }}` drop their lines (#394) | passes |
| `issue394_function_before_set_keeps_text` | `contains("foo")` and `replace("x", "y")` before `set()` leave the text, so the line sets its values (#394) | passes |
| `issue394_mac_eui_before_set` | `aa:bb:cc:dd:ee:ff {{ y \| mac_eui \| set("a") }}` sets `y`: `mac_eui` of the line's text is the text, as TTP's (which doesn't strip it) gives it (#394) | passes |
| `issue394_mac_eui_keeps_whitespace` | `mac_eui` as TTP's: a value with spaces or tabs, an empty one and `...` are kept as they are, a longer one is joined in pairs (`aa:bb:cc:dd:ee:ff:00:11`), and a non-ASCII letter counts as alphanumeric (#394) | passes |
| `issue394_set_line_regex_before_set` | a `ROW`, `_line_`, `DIGIT`, `re()` or `ORPHRASE` before `set()` on a line of text and `set()` variables doesn't count: TTP cuts the line's regex at the `set()` variable, so `foo {{ a \| ROW \| set("a") }}` sets `a` on `foo` (#394) | passes |
| `issue395_default_regex_column_after_greedy` | `D {{ a \| re(".*") }} {{ b \| DIGIT \| default("0") }}` gives `a: "x 1"` for `D x 1 2`, without the space gottp's optional separator left (#395) | passes |
| `issue395_default_regex_column_mid_line` | the same for a `default()` column with a regex in the middle of a line (#395) | passes |
| `issue395_default_regex_column_missing_separator` | `D foo12` still matches `D {{ desc \| ORPHRASE }} {{ a \| DIGIT \| default("") }}` (`desc: "foo1"`, `a: "2"`), which TTP drops; `D foo 12` splits as TTP (#395's repro, #64) | design |
| `issue393_named_vars_loads_nothing_json` | a named `<vars load="json">` with `{}` saves nothing (#393's repro) | passes |
| `issue393_named_vars_loads_nothing_ini_and_empty` | ...nor does an `ini` body with only a comment, or a body that is only a newline (#393); a body that loads `None` fails the compile (#403, `TestNamedVarsLoadingNoneFailsCompile`) | passes |
| `issue393_named_vars_empty_and_loaded_same_path` | an empty tag and a loaded one with the same name save the loaded one's variables (#393) | passes |
| `issue321_input_macro_last_line_kept` | an input macro's `rstrip()` output ends without a newline; gottp parses its last line, TTP's `run_re` drops it (#321's repro) | design |
| `issue321_extract_commands_last_line_kept` | `extract_commands`' output ends before the next prompt's hostname; gottp gives that last line (`admin@`) to a catch-all `_line_`, TTP drops it (#321's repro) | design |
| `issue114_group_validate_attribute` | the group `validate=` attribute adds `result=`, `info=` and `errors=` (#114's repro) | passes |
| `issue259_group_validate_function_fields` | `functions="validate(...)"` adds TTP's `result=`, `info=` and `errors=` fields (#259's repro) | passes |
| `issue259_group_validate_default_valid_field` | `validate('schema')` adds `valid`, from a variable named `schema` (#259) | passes |
| `issue259_group_validate_positional_args_info_uses_result` | positional `result`, `info` and `errors`; `info` formats the verdict (#259) | passes |
| `issue259_group_validate_info_missing_key_adds_no_field` | an `info=` with a field nothing has adds no `info` (#259) | passes |
| `issue259_group_validate_info_from_template_vars` | `info=` reads a template variable (#259) | passes |
| `issue259_group_validate_allow_unknown_false` | `allow_unknown=False` reports a field the schema doesn't name (#259) | passes |
| `issue259_group_validate_nested_errors` | Cerberus's errors for `anyof`, a list's `schema`, `keysrules`, `valuesrules` and `minlength` (#259) | passes |
| `issue195_cerberus_schema_keyword` | `cerberus(schema='s1')` validates against `s1` (#195's repro) | passes |
| `issue195_cerberus_unknown_name_keeps_records` | a schema name no variable has keeps the records, even with a variable named `schema` (#195's repro) | passes |
| `issue195_cerberus_attribute` | the `cerberus=` attribute drops the records that don't validate (#195) | passes |
| `issue195_cerberus_add_errors_keeps_record` | `add_errors=True` keeps an invalid record, with `validation_errors` (#195) | passes |
| `issue195_cerberus_allow_unknown_false_drops` | `allow_unknown=False` drops a record with a field the schema doesn't name (#195) | passes |
| `issue80_output_validate_per_input_list` | output `validate=` gives one verdict per input, with `errors=`; an `info=` that can't be formatted is kept as written (#80) | passes |
| `issue80_output_validate_functions_attribute` | `functions="validate(...)"` on an output, with `result=` (#80) | passes |
| `issue80_output_validate_missing_schema_keeps_results` | a schema name no variable has returns the results as they are (#80) | passes |
| `issue80_output_validate_allow_unknown_false` | output `validate` with `allow_unknown=False` (#80) | passes |
| `issue80_output_validate_per_template_info_from_vars` | output `validate` with `results="per_template"`, `info=` from a template variable and `items` (#80) | passes |
| `issue259_group_validate_rule_order_python` | a field's rules run in the order the `<vars>` schema writes them: `schema` stops `maxlength` (the reviewer's case on #356) | passes |
| `issue259_group_validate_rule_order_json` | the same with `<vars load="json">` | passes |
| `issue259_group_validate_rule_order_yaml` | the same with `<vars load="yaml">` | passes |
| `issue259_group_validate_nonstring_keys` | `result=2.5` and `errors=True` add the keys `"2.5"` and `"true"`, as TTP's JSON has them (#259) | passes |
| `issue355_cerberus_tuple_type_message` | a `<vars>` tuple is a tuple: `must be of ('boolean', 'dict') type`, and `allowed` with a tuple (#355) | passes |
| `issue355_cerberus_tuple_hashable` | a tuple where Cerberus wants a hashable value (`rename`, `dependencies`) passes the schema check (#355) | passes |
| `issue355_cerberus_tuple_items` | `items` given as a tuple of rules, and an empty tuple (#355) | passes |
| `issue355_cerberus_tuple_output` | output `validate` with a tuple `type` (#355) | passes |
| `issue355_cerberus_many_equal_errors` | 210 errors, three per field with equal paths, in Cerberus's order (#355) | passes |
| `issue355_macro_vars_tuple` | a `<vars>` tuple is a tuple in a macro's `_ttp_["vars"]`: `str()`, `repr()`, `isinstance(..., tuple)`, a tuple and an empty tuple in a dict, a list in a tuple (#355) | passes |
| `issue80_output_validate_nonstring_keys` | output `validate` with `result=None` and `errors=True` (#80) | passes |
| `issue364_is_set_pow_macro` | a group macro with `is None`, `is not None`, `type(x) is str`, set displays and comprehensions, `**` and `**=` (#364) | passes |
| `issue365_macro_data_key_order` | a macro's `data.keys()` is in TTP's order, the order the values were added, the same on every parse (#365, #376) | passes |
| `issue376_macro_key_order_lines` | `data.keys()` after add lines (their new keys first), a `joinmatches` line (after), a `lookup(add_field=...)` field, and in a child group (#376) | passes |
| `issue376_macro_key_order_defaults` | `data.keys()` with `default()` and `set()` defaults, in template order (#376) | passes |
| `issue376_macro_key_order_match_fields` | a match function's fields go right after their variable (`lookup(add_field=...)`), a match `macro()`'s in its dict's order (#376) | passes |
| `issue376_macro_key_order_merge_last` | a parent line after a child group's match (TTP's merge with last) adds its key at the end (#376) | passes |
| `issue377_chained_syntax_macro` | a group macro with chained comparisons, chained assignment, `{**d}`, `[*a]`, `a, *b = x`, `del d[k]` and `assert` (#377) | passes |
| `issue377_chained_syntax_rewritten_macro` | a chained comparison with a call in it (evaluated once), a chained assignment to subscripts, `x = *a, 1`, `return *a, 1`, `a, *b, = x`, `del d[1, 2]` and `del (d[k]), r[j]` (#377) | passes |
| `issue396_macro_self_reference_discarded` | a macro puts `data` in itself and returns a new dict: the cycle is dropped with `data`, as in TTP (#396) | passes |
| `issue396_macro_shared_dict_cycle_dropped` | a macro makes a lookup's shared dict hold itself, then returns a new dict or `False`: no result holds the cycle, so the parse succeeds, as in TTP (#383, #396) | passes |
| `issue367_type_object_and_mod_assign` | `str(type(x))`, `type(x).__name__`, calling `type(1)`, `isinstance(x, type(y))` and `s %= args` (#367) | passes |
| `issue270_tabulate_maxcolwidths` | `format_attributes="maxcolwidths=6"` wraps the cells (#270) | passes |
| `issue270_tabulate_maxcolwidths_list_and_headers` | a list of widths with `None`, `maxheadercolwidths` and `tablefmt='grid'` (#270) | passes |
| `issue286_deepdiff_then_dict_to_list_shares_dicts` | `dict_to_list` after `deepdiff` adds `key_name` to the dicts in the report too (#286) | passes |
| `issue286_deepdiff_verbose_then_dict_to_list` | the same with `verbose_level=2` and `key_name` (#286) | passes |
| `issue293_yaml_lookup_add_field_anchor` | `format="yaml"` writes a lookup's result that several records hold with anchors and aliases (#293) | passes |
| `issue293_yaml_lookup_replace_anchor` | the same for a lookup that replaces the match (#293) | passes |
| `issue293_yaml_two_inputs_lookup_anchor` | records of two inputs share the result (#293) | passes |
| `issue293_yaml_set_variable_two_inputs` | records of two inputs share the dict a `set` of a template variable gives (#293) | passes |
| `issue293_yaml_group_default_two_inputs` | a group `default=` dict is shared by one input's records only, as TTP copies a group's defaults for each input (#293) | passes |
| `issue293_yaml_group_default_per_template` | the same with `results="per_template"`, and two groups with one `default=` share no copy (#293) | passes |
| `issue293_lookup_macro_edit_shared` | a Starlark macro's edit of the shared lookup result shows in every record (#293, #383) | passes |
| `issue382_ip_info_to_str_key_order` | `ip_info \| to_str` of an address and an interface, and a macro's `str()` and `keys()` of `ip_info`'s dict, in TTP's key order (#382, #414) | passes |
| `issue382_ip_info_to_str_no_outputs` | ...in a template without outputs or macros (#382; `TestKeyOrderIPInfoToStr` checks it with no `ParseOptions.KeyOrder`) | passes |
| `issue383_macro_shared_dict_drop_replace` | the edit shows in every record also when the macro drops its record (`False`) or replaces it with a new dict (#383) | passes |
| `issue302_flat_list_children` | `result(structure="flat_list")` of two child templates (#302) | passes |
| `issue302_flat_list_children_with_text_output` | a child whose output gives text adds the text (#302) | passes |
| `issue302_flat_list_per_input` | each input's results add their items (#302) | passes |
| `issue302_flat_list_per_template` | a `per_template` template's results are one item (#302) | passes |
| `issue303_template_before_later` | `template_before` names a later child template (#303) | passes |
| `issue303_template_before_earlier_after_outputs` | an earlier template's results after its outputs (#303) | passes |
| `issue303_template_before_later_with_outputs` | a later template's results before its outputs (#303) | passes |
| `issue303_template_before_own` | the output's own template, as its results are when the output runs (#303) | passes |
| `issue308_output_include_yaml` | `<output load="yaml" include=...>` loads the file's `format: json` (#308) | passes |
| `issue308_output_include_after_body` | the file's settings come after the body's (#308) | passes |
| `issue308_output_include_python` | `include=` with the default `python` loader (#308) | passes |
| `issue347_get_template_nested_extends` | `get_template` of `<extend macro=...>` in a group and a nested group, and a top-level `<extend>`: `test_get_template_method_nested_templates` with the macros written without f-strings (#347) | passes |
| `issue347_get_template_starts_with_group` | `get_template` of a template that starts with `<group>`: TTP wraps it in `<template>` with the text beside the tags (#347) | passes |
| `issue347_get_template_template_without_tags` | `get_template` of a `<template>` without tags: TTP writes it inside an `_anonymous_` group (#347) | passes |
| `issue347_get_template_text_extend` | `get_template` of `<extend>`s of a text-only template, in a group and at the top: the text goes into the parent's text, the blank tail after the tag is dropped (#347) | passes |
| `issue276_validate_yangson_valid_metadata` | output `validate_yangson` with a YANG library file: `{"result", "exception": {}, "valid": {"0": true}, "comment": ""}` (#276) | passes |
| `issue276_validate_yangson_valid_metadata_false` | with `metadata=False`, valid results are returned as they are (#276) | passes |
| `issue276_validate_yangson_out_of_range_metadata_false` | a value outside its `range` makes `metadata=False` return `False` (#276) | passes |
| `issue276_validate_yangson_to_xml` | `to_xml=True` puts each item's XML in `result` (#276) | passes |
| `issue276_validate_yangson_to_xml_metadata_false` | `to_xml=True, metadata=False` returns the XML (#276) | passes |
| `issue276_validate_yangson_to_xml_key_order` | `to_xml` writes a record's members in the results' insertion order, as yangson does (#276, #414) | passes |
| `issue276_validate_yangson_duplicate_key_syntax_scope` | a repeated list key is valid with `validation_scope='syntax'` (#276) | passes |
| `issue276_validate_yangson_duplicate_key_metadata_false` | ...and invalid with the default scope (#276) | passes |
| `issue276_validate_yangson_config_content_type` | `content_type='config'` accepts configuration (#276) | passes |
| `issue276_validate_yangson_state_in_config_metadata_false` | `content_type='config'` rejects state data (#276) | passes |
| `issue276_validate_yangson_state_all_content` | the default content type accepts state data (#276) | passes |
| `issue276_validate_yangson_bad_scope_metadata_false` | an unknown `validation_scope` makes every item invalid (#276) | passes |
| `issue276_validate_yangson_missing_dir_metadata_false` | a missing module directory fails to load the data model: `False` (#276) | passes |
| `issue276_validate_yangson_functions_attribute` | `functions="validate_yangson(...)"` (#276) | passes |
| `issue276_validate_yangson_per_template` | `results="per_template"`: `valid` is a bool (#276) | passes |
| `issue276_validate_yangson_library_in_tag` | the YANG library in the output tag's text, with `load="text"` (#276) | passes |
| `issue276_validate_yangson_two_inputs_one_invalid` | two inputs, one invalid, with `metadata=False` (#276) | passes |
| `issue276_validate_yangson_two_inputs_to_xml` | two inputs with `to_xml=True`, a leaf-list among the members (#276) | passes |
| `issue276_validate_yangson_python_word_escape` | `pattern '\w+'` takes `a_b`: outside a class `\w` is Python's (#276) | passes |
| `issue276_validate_yangson_python_space_escape` | `pattern '\S+'` rejects a no-break space: Python's `\s` is Unicode whitespace (#276) | passes |
| `issue276_validate_yangson_multiline_string` | a multi-line double-quoted `pattern` keeps its line break and indentation, as yangson reads it (#276) | passes |
| `issue276_validate_yangson_dq_escape_metadata_false` | `pattern "\d+"` (an invalid escape in a double-quoted string) fails to load the data model: `False` (#276) | passes |
| `issue265_csv_cell_escapes_strings` | a csv cell holding a dict prints Python's `str()`, its string quoted and escaped as `repr()` writes it (#265) | passes |
| `issue265_tabulate_cell_escapes_strings` | the same for a tabulate cell (#265) | passes |
| `issue265_pprint_escapes_strings` | `format="pprint"` escapes `'`, `\\` and a tab (#265) | passes |
| `issue265_returner_empty_returns_data` | `returner=""` names no returner, so the output returns its data, not its json text (#265) | passes |
| `issue316_group_sformat_format_spec` | the group `sformat` is `str.format(**record)`: `{x:>5}`, `{x!r}` and `{x[0]}` (#316) | passes |
| `issue316_group_sformat_missing_key_adds_no_field` | a field neither the record nor the variables have adds no field (#316) | passes |
| `issue316_group_sformat_template_var_fallback` | on `KeyError` a `<vars>` variable fills the field (#316) | passes |
| `issue316_group_sformat_int_thousands` | `{x:,}` groups the digits of a `to_int` value past 64 bits (#316) | passes |
| `issue371_match_sformat_positional_fields` | the match `sformat` is `str.format(value)`: `{0}-{0}`, `{:>5}`, `{!r}`, `{0[0]}` (#371) | passes |
| `issue371_match_sformat_named_field_keeps_value` | a named field (`{x}`) keeps the value, as TTP's `KeyError` does, and later functions still run (#371) | passes |
| `issue371_match_sformat_int_format_spec` | `{:,}` and `{:08.2f}` on a `to_int` value (#371) | passes |
| `issue399_ttp_vars_getter` | `ttp(vars={"v": "gethostname"})`: `v` is the hostname (#399) | passes |
| `issue399_ttp_vars_getter_not_found` | ...and undefined for an input without a prompt (#399) | passes |
| `issue399_ttp_vars_getter_vars_tag_wins` | a `<vars>` value of the name is no getter (#399) | passes |
| `issue399_ttp_vars_getter_child_template` | child templates get the getter too (#399) | passes |
| `issue399_add_vars_after_is_text` | `add_vars` after the template: the getter's name is text (#399) | passes |
| `issue399_ttp_vars_getter_add_vars_after` | a value `add_vars` adds after the template doesn't stop a `ttp(vars=...)` getter (#399) | passes |
| `issue399_vars_tag_getter_add_vars_after` | ...nor a `<vars>` getter (#399) | passes |
| `issue399_vars_tag_getter_add_vars_after_not_found` | ...whose variable takes the added value for an input without a prompt (#399) | passes |
| `issue399_output_condition_add_vars_after` | an output `condition=` sees the value added after the template (#399) | passes |
| `issue399_output_condition_ttp_vars_getter` | ...and no value for a `ttp(vars=...)` getter (#399) | passes |
| `issue385_dynamic_key_results` | `dynamic_path_key_to_int`: the results' keys, dynamic and static, as json gives them (#385) | passes |
| `issue385_dynamic_key_json` | `format="json"` sorts the int keys by value (#385) | passes |
| `issue385_dynamic_key_yaml` | `format="yaml"` writes `9:`, `10:`, `100:` (#385) | passes |
| `issue385_dynamic_key_pprint` | `format="pprint"` writes `{9: ...}` (#385) | passes |
| `issue385_dynamic_key_leading_zero_yaml` | `010` is the int `10` (#385) | passes |
| `issue385_dynamic_key_mixed_pprint` | pprint puts int keys before str keys (#385) | passes |
| `issue385_dynamic_key_nested_yaml` | int keys at two levels (#385) | passes |
| `issue385_dynamic_key_traverse_yaml` | `traverse` keeps the int keys (#385) | passes |
| `issue385_second_record_at_int_key` | a second record at `static.5`: TTP sets `static` to `None`; gottp fails the parse (#385) | design |
| `issue385_dynamic_key_leading_zero_results` | the key `007` is `"7"` in the results, as TTP's json writes the int 7 (#385) | passes |
| `issue385_dynamic_key_unicode_digits_results` | the key `١٠` is `"10"` (#385) | passes |
| `issue385_dynamic_key_one_int_list` | `01` and `1` at a `*` path are one int key and one list (#385) | passes |
| `issue385_null_path_str_key` | a key of digits after `_` finds a str key of that text (#385) | passes |
| `issue385_lookup_group_str_misses_int_key` | `lookup` with `group=`: the str `"10"` doesn't find the int key 10 (#385) | passes |
| `issue385_lookup_group_int_finds_int_key` | ...and the int 10 (`to_int`) does (#385) | passes |
| `issue385_lookup_group_path_int_key` | ...nor does the path `a.7.vl` walk through the int key 7 (#385) | passes |
| `issue385_match_lookup_group_earlier_input` | the match function's `lookup` with `group=` on an earlier input's results misses the int key (#385) | passes |
| `issue277_n2g_from_dict` | `method = "from_dict"` with `nodes` and `links`, `module = "yEd"`: a repeated node and link are skipped, a link to an unknown node adds it (#277) | passes |
| `issue277_n2g_from_dict_update` | `from_dict` with `node_duplicates = "update"`: a repeated node's labels are replaced and empty `n`, `t` and `b` labels added, as N2G's `update_node` does (#277) | passes |
| `issue277_n2g_update_labels_description` | `from_list` with node dicts, `node_duplicates = "update"`, `link_duplicates = "log"`, descriptions (stripped), a url, `attributes` from `<vars>`, and `&`, `<`, `"` and `é` in labels (#277) | passes |
| `issue277_n2g_link_id` | `link_id` gives the edge id `link_id:N`; a repeated `link_id` is skipped (#277) | passes |
| `issue277_n2g_two_inputs_per_input` | two inputs' results go into one diagram; the second updates the first's nodes (#277) | passes |
| `issue277_n2g_unknown_module` | `module="graphviz"` returns the results unformatted, as TTP logs it and does (#277) | passes |
| `issue272_match_function_expressions` | match variable functions' arguments are Python expressions TTP evaluates: `"a"+"{}"`, `"b"*2`, `1+2`, an f-string calling a str method, `'-'.join([...])`, a conditional expression (#272) | passes |
| `issue272_format_attributes_fstring` | `format_attributes="tablefmt=f'grid'"`: an f-string (#272) | passes |
| `issue272_format_attributes_concat` | `format_attributes="floatfmt='.'+'2f'"`: string concatenation (#272) | passes |
| `issue272_format_attributes_dict_unpacking` | `format_attributes="**{'tablefmt':'grid'}"`: `**` dict unpacking (#272) | passes |
| `issue272_traverse_conditional_expression` | `traverse="g if 1 else h"` walks `g`, as TTP evaluates it (#272) | passes |
| `issue402_vars_ini_key_before_section` | a `<vars load="ini">` key before any `[section]` loads nothing, as configparser's `MissingSectionHeaderError` stops TTP's read, so `set("k")` sets the text (#402, fixed with #307) | passes |
| `issue406_int_keys_csv_key_column` | `dynamic_path_key_to_int`: a csv `key=` column holds the int key (#406) | passes |
| `issue406_int_keys_csv_dict_cell` | a csv cell holding a dict writes its int keys as ints (#406) | passes |
| `issue406_int_keys_tabulate_key_column` | a tabulate `key=` column holds the int key (#406) | passes |
| `issue406_int_keys_tabulate_int_headers` | int keys as tabulate headers, sorted by value (#406) | passes |
| `issue406_int_keys_tabulate_dict_cell` | a tabulate cell holding a dict writes its int keys as ints (#406) | passes |
| `issue406_int_keys_table_int_headers` | `format="table"`: int headers are ints (#406) | passes |
| `issue406_int_keys_table_key_column` | `format="table"`: the `key=` column holds ints (#406) | passes |
| `issue406_int_keys_csv_key_column_unsorted` | ...with the vlans in the input as 100, 9, 10: the rows keep that order, as TTP's `dict_to_list` walks the dict (#406) | passes |
| `issue406_int_keys_csv_dict_cell_unsorted` | ...and a csv cell's dict writes the int keys in that order (#406) | passes |
| `issue406_int_keys_tabulate_key_column_unsorted` | ...a tabulate `key=` column's rows in that order (#406) | passes |
| `issue406_int_keys_tabulate_int_headers_unsorted` | ...int headers still sorted by value, as TTP's table formatter sorts them (#406) | passes |
| `issue406_int_keys_tabulate_dict_cell_unsorted` | ...a tabulate cell's dict in that order (#406) | passes |
| `issue406_int_keys_tabulate_dict_cell_nested_unsorted` | ...and the int keys of a child group's dict, 7, 3 and 12, 1, in their order too (#406) | passes |
| `issue406_int_keys_table_int_headers_unsorted` | `format="table"`: int headers sorted by value (#406) | passes |
| `issue406_int_keys_table_key_column_unsorted` | `format="table"`: the `key=` column's rows in the input's order (#406) | passes |
| `issue406_int_keys_tabulate_dict_cell_mixed_keys` | a tabulate cell's dict with int keys and a str key: `{100: ..., 9: ..., 'blue': ...}`, in the order TTP's results added them (#406, #414) | passes |
| `issue412_tuple_arg_startswith_re` | `startswith_re(("a",))` is the regex `^('a',)`: `a` is dropped, `'a',z` kept (#412) | passes |
| `issue412_tuple_arg_endswith_re` | the same for `endswith_re` (#412) | passes |
| `issue412_tuple_arg_notstartswith_re` | the same for `notstartswith_re` (#412) | passes |
| `issue412_tuple_arg_notendswith_re` | the same for `notendswith_re` (#412) | passes |
| `issue413_vars_python_unclosed_bracket_loads_nothing` | an unnamed `<vars>` with a bracket left open loads nothing, as TTP logs the `SyntaxError`; a named one fails the compile (#413, `TestNamedVarsUnreadablePythonAndTextFailCompile`) | passes |
| `issue413_named_vars_python_pass_if_docstring` | a named `<vars>` with `pass`, `if x:` and a docstring loads `{x: 1, y: 2}`, as TTP's `exec` gives (#413; running the body as a macro block gives what gottp reads) | passes |
| `issue413_vars_python_unexpected_indent_loads_nothing` | an unnamed `<vars>` with an indented line loads nothing, as TTP logs the `SyntaxError`, so `set("x")` sets the text (#413) | passes |
| `issue407_macro_loop_else_starred_del` | a macro block with `for ... else` at the top level and in a macro, a starred loop target, `first, *rest = x` and `del tmp[1:], first` (#407) | passes |
| `issue407_macro_walrus` | a macro block with the walrus operator at the top level (in a comprehension, binding the block's name, and defining a macro with a lambda) and in a macro (nested in an `if` condition, in a comprehension's condition, binding the function's name, in a `while` condition and in a short-circuit operand) (#407) | passes |
| `issue416_macro_bool_is_int` | a macro with `n % 2 == 1 == True`, `True in [1, 2]`, `{1: "one"}.get(True)`, `d[True] = v` on `{1: ...}` and `[1, True, 0].count(1)` (#416) | passes |
| `issue414_add_line_keys_first` | the issue's example: `interface {{ interface }}` then ` ip address {{ ip }} {{ mask }}` prints `ip`, `mask`, `interface` in a jinja2 output (#414) | passes |
| `issue414_description_line_between` | ...with a `description` line between them: `ip`, `mask`, `d`, `interface` (#414) | passes |
| `issue414_name_start_variable` | ...with the start variable named `name` (#414) | passes |
| `issue414_repeated_line` | a line that matches twice keeps its first value and place (#414) | passes |
| `issue414_start_indicator` | a `{{ _start_ }}` line and an `_end_` (#414) | passes |
| `issue414_two_start_lines` | two `_start_` lines (#414) | passes |
| `issue414_nested_groups_tail_lines` | child groups' keys go after the record's, and lines after them (TTP's merge with the last record) after those (#414) | passes |
| `issue414_set_default_let` | `let`'s field after its variable, `set()` on a line, and defaults where the template defines them (#414) | passes |
| `issue414_contains_exclude` | `contains`, `exclude` and a match `contains` keep the order (#414) | passes |
| `issue414_joinmatches` | a `joinmatches` line's key goes after the record's (#414) | passes |
| `issue414_lookup_add_field` | a lookup's dict added with `add_field` keeps its written order (#414) | passes |
| `issue414_group_lookup_update` | a group `lookup` with `update=True` adds the table dict's keys in its order (#414) | passes |
| `issue414_macro_adds_keys` | a group `set` then a macro: `data.keys()`, and the dict the macro adds keeps its order (#410, #414) | passes |
| `issue414_output_macro_dict` | an output macro's returned dict keeps its order (#414) | passes |
| `issue414_per_template_inputs` | `results="per_template"` with two inputs: the paths' keys in the order first saved (#414) | passes |
| `issue414_child_templates` | two child templates, each with its own order (#414) | passes |
| `issue414_csv_dict_cell` | a csv cell holding a child group's dict prints its keys in TTP's order (#414) | passes |
| `issue414_tabulate_dict_cell` | the same for tabulate, with `interface` and `ip` (#414) | passes |
| `issue414_dict_to_list_order` | `dict_to_list` lists the values in the dict's key order, not sorted (#414) | passes |
| `issue414_table_key_rows_order` | `format="table"` with `key=` makes rows in the dict's key order (#414) | passes |
| `issue414_jinja2_path_keys` | jinja2 walks the paths' keys in the order they were first saved (#414) | passes |
| `issue414_vars_name_order` | a `<vars name>` tag's variables in its written order, and a dict of it in its own (#414) | passes |
| `issue414_default_dict_order` | a `default=` dict's keys after the record's, in the dict's order (#414) | passes |
| `issue414_default_dict_child_group_tail` | ...after the group's own lines and before a `set()` line after a child group (TTP's `get_regexes` adds them at the end of the group's text) (#414) | passes |
| `issue414_default_dict_tail_default` | ...and before the `default()` variables of the lines after a child group; a dict key a tail line also defaults keeps the dict's place (#414) | passes |
| `issue414_expand_order` | `expand` builds the nested dicts in the record's order (#414) | passes |
| `issue414_double_star_merge` | two groups merged at a `**` path: the second's new keys after the first's (#414) | passes |
| `issue410_group_function_keys_before_macro` | the keys group functions add before a macro come in the order of the functions (#410) | passes |
| `issue410_nested_dict_keys_in_macro` | a child group's dict inside a parent's macro `data` has TTP's key order (#410) | passes |
| `issue414_n2g_link_attributes_order` | an n2g link's `attributes` with several tags and attributes: N2G writes the new ones in the results' order (#277, #414) | passes |
| `issue414_n2g_node_attributes_order` | the same for a node's `attributes` with `from_dict` (#277, #414) | passes |
| `issue414_to_str_sformat_lookup_dict` | `to_str` and `sformat` of a lookup's dict write it in its written order, in a template without outputs or macros, so `CompiledTemplate.Parse` records the order too (#414) | passes |
| `issue414_group_sformat_dict` | a group's `sformat` of a dict value writes it in its order (#414) | passes |
| `issue414_expand_plain_after_dotted` | `expand` with `a` after `a.b`: the later `a` replaces the dict, through both APIs (#414) | passes |
| `issue414_csv_key_in_place` | csv's `key=` adds the key to the results' dicts, which the next output and the results see (#414) | passes |
| `issue414_tabulate_table_key_in_place` | the same for tabulate and table; a key the dict has keeps its place and takes the dict's key (#414) | passes |
| `issue414_excel_key_in_place` | the same for an excel sheet's `key` (#414) | passes |

## Source-map parity

`CompiledTemplate.Parse` and `ParseWithValidation` run one parse pipeline (`Runtime.parse`, `internal/compiled/orchestrator.go`) whether source maps are on or off; with `ParseOptions{EnableSourceMap: true}` it also records the source map, from the matches `parseGroup` actually uses (`internal/compiled/sourcemap_observer.go`). Before refactor A1 (#60) source maps on ran a separate copy of the orchestration that had drifted, and before A2 the source map came from a second, out-of-step matching pass. The editor turns source maps on when its source-map toggle is on. `TestSourceMapParity` parses every case (suite, repros and `testdata/sourcemap-parity`) through `CompiledTemplate.ParseWithValidation` both ways and requires the same data and the same `KeyFields`, or the same error. The source map itself isn't compared here, and it doesn't matter whether the data matches TTP.

`testdata/sourcemap-parity/` holds gottp-only cases for paths the TTP suite doesn't reach: `NAME.ttp` (template) and `NAME.txt` (the `Default_Input` data), named `sourcemap-parity/NAME`. They have no Python TTP expectation; they cover gottp's `keys=` attribute (`KeyFields`) and input functions (an input `macro=`).

`sourcemap_divergences.json` lists the cases that differ, with the same rules as `known_failures.json`: an unlisted divergence, a listed case at parity and a stale entry all fail the test. `TTPSUITE_SOURCEMAP_REPORT=/tmp/sm.json` writes both results of every diverging case.

The table is empty: refactor A1 (#60) fixed the 14 divergences it used to list (#105, #106, #107, #108, plus input functions and `KeyFields`).

## Source-map snapshots

`TestSourceMapSnapshots` parses every source-map parity case with `EnableSourceMap` and compares the source map with `testdata/sourcemap-snapshots/<case>.json`, byte for byte. A snapshot holds one row per input line (`LineNumber`, `Matched`, `Matches` exactly as the public `gottp.SourceMap` marshals to JSON, which is what the editor reads), or the parse error. Any difference fails, and so does a snapshot that names no case. After a deliberate change, rewrite them and review the diff:

```
go test ./test/ttpsuite -run TestSourceMapSnapshots -update-sourcemap-snapshots
git diff test/ttpsuite/testdata/sourcemap-snapshots
```

## Stream snapshots

`TestStreamSnapshots` runs `ParseStream` on every source-map parity case and, for each one the streaming gate accepts, compares the callbacks (record, `srcRange`, `groupPath`, in order) with `testdata/stream-snapshots/<case>.json`. A case the gate rejects has no snapshot, so a snapshot left for one fails, as does a missing snapshot. It also requires the streamed records to be the records `Parse` returns, ignoring order, except for the cases in `streamParityExceptions`, whose `Parse` result also holds outputs, `<vars name>` or lookup data that `ParseStream` never emits, or merges records (a `**` path, or the null path `_`) that `ParseStream` emits one by one. After a deliberate change:

```
go test ./test/ttpsuite -run TestStreamSnapshots -update-stream-snapshots
git diff test/ttpsuite/testdata/stream-snapshots
```

## Regenerating the data

Never edit `testdata/cases/` or the `*.expected.json` files by hand. `record.py` writes them from Python TTP, pinned in `../comparison/requirements.txt`. It needs every package in `requirements.txt` (it exits if one is missing): without the optional formatter and validation packages TTP returns different results for some cases.

```
python3 -m venv /tmp/ttpvenv && /tmp/ttpvenv/bin/pip install -r test/ttpsuite/requirements.txt
/tmp/ttpvenv/bin/python -I test/ttpsuite/record.py expect --check   # exit 1 if an expectation would change
/tmp/ttpvenv/bin/python -I test/ttpsuite/record.py expect           # rewrite the expectations
```

`record.py extract --ttp-src DIR` rebuilds `testdata/` from scratch from a TTP checkout: it runs TTP's pytest suite under the `ttprec.py` recorder, keeps the auto-portable records and copies the assets they read. Use the PyPI 0.10.1 release, which is commit `1da3a76` of dmulyalin/ttp (the git tag `v0.10.1` points at a different commit). Run `expect --check` afterwards; it confirms that replaying the cases reproduces the recorded results.

A record is **auto-portable** when the test uses one `ttp` object, calls only `__init__`/`add_input`/`parse`/`result`, calls `result()` with no arguments, adds string inputs with unique names, and gets a JSON-serializable result.

## Failures by issue

Cases per issue (first strict difference), and how many more cases hit the issue later (`also`): none. Six TTP suite cases are deliberate differences (`design:` in `known_failures.json`). No repro is listed by issue. This is counted from `known_failures.json`; recount it from there when it changes.

#62 (top-level anonymous group loses one list level) was the first difference in 65 cases. Its fix made 26 of them pass; the other 39 are listed under the issue they hit next, which for 11 of them is one of four new issues (#110, #112, #113, #114).

## Python macros (design)

24 cases use `<macro>`. gottp runs `<macro>` code as Starlark unless the tag says `language="python"` (`internal/parser/template.go`, `parseMacro`), and TTP's templates never set it. 18 of the 24 pass. Two of them (`test_tail_match_no_group_functions_processing` and `test_interface_template_not_collecting_all_data_solution`) pass since #212, which reads a generator expression argument, an unknown escape and iterating a string as Python does, and adds `bin()`.

- **6 are skipped as `design: python macro`**: their macro code isn't valid Starlark (`import ipaddress`, `import re`, f-strings, `_ttp_["match"]["to_ip"]` with the `ipaddress` object API). One of them, `test_get_template_method_nested_templates`, has a twin repro with the macros written without f-strings, `issue347_get_template_nested_extends`, which passes.
- The other 3, the `test_yangson_*` cases, pass since #276 ports `validate_yangson`.

gottp has no CPython engine: the `python` build tag meant to run one never compiled and was removed (#104). A `<macro language="python">` compiles with a warning, and a parse that calls one of its macros fails. These templates don't set `language="python"`, so they would run as Starlark in any case.

## Not ported

TTP 0.10.1's `test/pytest` has 288 tests. The recorder writes 286 records (2 tests are skipped upstream); 205 are auto-portable and live here. The other 81 need parser APIs or arguments the Python-style API doesn't have:

| Bucket | Records |
|---|---|
| `result(structure=…)` / `returner=` / `format=` kwargs | 15 |
| no `result()` call (tests that assert errors or logs) | 15 |
| `add_input(template_name=…/groups=…)` | 13 |
| `clear_result` / `set_input` / `add_template` | 7 |
| `add_function` (Python callables) | 11 |
| same input name added twice | 6 |
| several parser objects | 5 |
| failing upstream (need `ttp_templates` or the filesystem) | 5 |
| `base_path` / `dynamic_path_key_to_int` constructor arguments | 2 |
| non-string data | 1 |
| `parse()` arguments | 1 |

(The research report counts 16 for the first bucket and 3 for "other"; one test has both `parse()` arguments and `result()` kwargs and is counted once here.) With the packages in `requirements.txt` only, `extract` sees 283 records because 3 upstream tests skip without `ttp_templates`; the 205 auto-portable cases are the same.

## Licence

The templates, inputs and assets in `testdata/` come from TTP's test suite, which is MIT-licensed (Copyright (c) 2020 apraksim). The licence is in `testdata/LICENSE-TTP`.
