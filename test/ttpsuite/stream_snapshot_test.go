package ttpsuite

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"github.com/roc-ops/gottp"
)

// updateStreamSnapshots rewrites the stream snapshots instead of comparing:
//
//	go test ./test/ttpsuite -run TestStreamSnapshots -update-stream-snapshots
var updateStreamSnapshots = flag.Bool("update-stream-snapshots", false, "rewrite testdata/stream-snapshots instead of comparing against them")

var streamSnapshotsDir = filepath.Join("testdata", "stream-snapshots")

// streamRow is one ParseStream callback: the record, its source range and
// its group path.
type streamRow struct {
	GroupPath string                 `json:"group_path"`
	SrcRange  [2]int                 `json:"src_range"`
	Record    map[string]interface{} `json:"record"`
}

// TestStreamSnapshots pins what ParseStream emits for every source-map
// parity case that the streaming gate accepts (suite, repros and
// sourcemap-parity cases): each record with its srcRange and groupPath, in
// callback order, against testdata/stream-snapshots/<case>.json. It also
// checks that the streamed records are the leaf records Parse returns (as a
// multiset), so the two pipelines can't drift apart. A case the gate rejects
// has no snapshot; a snapshot for such a case, or for no case, fails. After a
// deliberate change, rerun with -update-stream-snapshots and review the diff.
func TestStreamSnapshots(t *testing.T) {
	cases := sourceMapCases(t)
	absSnapshots, err := filepath.Abs(streamSnapshotsDir)
	if err != nil {
		t.Fatal(err)
	}
	streamable := map[string]bool{}
	abs := enterPytestDir(t)

	var changed, streamed int
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for k, v := range c.Env {
				t.Setenv(k, filepath.Join(abs, v))
			}
			rows, parsed, err := streamCase(c)
			if errors.Is(err, errNotStreamable) {
				return
			}
			streamable[filepath.FromSlash(c.Name)+".json"] = true
			streamed++
			_, skip := streamParityExceptions[c.Name]
			if err == nil && !skip {
				checkStreamMatchesParse(t, rows, parsed)
			}
			snap := renderStreamSnapshot(rows, err)
			path := filepath.Join(absSnapshots, filepath.FromSlash(c.Name)+".json")
			if *updateStreamSnapshots {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, snap) {
					return
				}
				changed++
				if err := os.WriteFile(path, snap, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("no stream snapshot for %s (%v): run with -update-stream-snapshots", c.Name, err)
			}
			if !bytes.Equal(want, snap) {
				t.Errorf("ParseStream output differs from %s (rerun with -update-stream-snapshots after reviewing):\n%s",
					filepath.ToSlash(filepath.Join(streamSnapshotsDir, c.Name+".json")), firstLineDiff(string(want), string(snap)))
			}
		})
	}
	_ = filepath.WalkDir(absSnapshots, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(absSnapshots, path)
		if !streamable[rel] {
			if *updateStreamSnapshots {
				_ = os.Remove(path)
			} else {
				t.Errorf("%s names no streamable case: delete it (or run with -update-stream-snapshots)", filepath.ToSlash(filepath.Join(streamSnapshotsDir, rel)))
			}
		}
		return nil
	})
	t.Logf("stream snapshots: %d streamable of %d cases", streamed, len(cases))
	if *updateStreamSnapshots {
		t.Logf("stream snapshots: %d rewritten", changed)
	}
}

// streamParityExceptions are streamable cases whose Parse result is not just
// the group records, so checkStreamMatchesParse doesn't apply. ParseStream
// emits group records only; it never runs outputs, <vars name> or lookups
// that add data.
var streamParityExceptions = map[string]string{
	"gottp-repros/issue414_add_line_keys_first":                                                "<output format=jinja2> turns Parse's result into text",
	"gottp-repros/issue293_lookup_macro_edit_shared":                                           "a later record's macro edits a dict the records share after ParseStream emitted the first record (#383)",
	"gottp-repros/issue355_cerberus_tuple_output":                                              "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue383_macro_shared_dict_drop_replace":                                     "a later record's macro edits a dict the records share after ParseStream emitted the first record (#383)",
	"test_extend_tag/test_extend_tag_from_file_output_filter":                                  "<output> filters Parse's result",
	"test_lookups/test_lookup_include_yaml":                                                    "lookup add_field nests the record in Parse's result",
	"test_output_formatters/test_csv_formatter_simple":                                         "<output format=csv> turns Parse's result into text",
	"test_output_formatters/test_csv_formatter_simple_empty_tag":                               "<output format=csv> turns Parse's result into text",
	"test_output_formatters/test_table_formatter_multiple_input":                               "<output format=table> reshapes Parse's result",
	"test_output_functions/test_cerberus_validate_per_input":                                   "<output validate> replaces Parse's result with the validation verdicts",
	"test_output_functions/test_cerberus_validate_per_template":                                "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue80_output_validate_allow_unknown_false":                                 "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue80_output_validate_functions_attribute":                                 "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue80_output_validate_nonstring_keys":                                      "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue80_output_validate_per_input_list":                                      "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue80_output_validate_per_template_info_from_vars":                         "<output validate> replaces Parse's result with the validation verdict",
	"gottp-repros/issue276_validate_yangson_dq_escape_metadata_false":                          "<output validate_yangson> replaces Parse's result with False",
	"gottp-repros/issue276_validate_yangson_python_space_escape":                               "<output validate_yangson> replaces Parse's result with False",
	"gottp-repros/issue200_json_output_escapes":                                                "<output format=json> turns Parse's result into text",
	"gottp-repros/issue200_json_output_macro_keys":                                             "<output format=json> turns Parse's result into text",
	"gottp-repros/issue208_json_output_whole_float":                                            "<output format=json> turns Parse's result into text",
	"gottp-repros/issue98_csv_output_is_the_result":                                            "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue98_pprint_output_is_the_result":                                         "<output format=pprint> turns Parse's result into text",
	"gottp-repros/issue98_table_output_is_the_result":                                          "<output format=table> reshapes Parse's result",
	"gottp-repros/issue98_table_duplicate_headers":                                             "<output format=table> reshapes Parse's result",
	"gottp-repros/issue98_two_json_outputs_chain":                                              "<output format=json> turns Parse's result into text",
	"gottp-repros/issue98_yaml_output_is_the_result":                                           "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue110_group_output_and_global_output":                                     "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue263_json_then_yaml_output":                                              "<output format=json> turns Parse's result into text",
	"gottp-repros/issue263_yaml_scalar_quoting":                                                "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue279_pprint_splits_long_strings":                                         "<output format=pprint> turns Parse's result into text",
	"gottp-repros/issue279_pprint_wraps_at_width_80":                                           "<output format=pprint> turns Parse's result into text",
	"gottp-repros/issue110_group_output_csv":                                                   "a group-specific <output format=csv> turns the group's result into text",
	"gottp-repros/issue110_group_output_json_formatter":                                        "a group-specific <output format=json> turns the group's result into text",
	"gottp-repros/issue110_group_two_outputs_chain":                                            "group-specific <output format=json> outputs turn the group's result into text",
	"gottp-repros/issue98_csv_output_two_inputs":                                               "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue98_json_output_per_template":                                            "<output format=json> turns Parse's result into text",
	"gottp-repros/issue98_json_output_two_inputs":                                              "<output format=json> turns Parse's result into text",
	"gottp-repros/issue98_pprint_output_two_inputs":                                            "<output format=pprint> turns Parse's result into text",
	"gottp-repros/issue110_group_output_and_global_json_two_inputs":                            "<output format=json> turns Parse's result into text",
	"gottp-repros/issue98_csv_output_skips_empty_input":                                        "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue145_returner_list_with_self":                                            "<output format=json returner=\"terminal, self\"> turns Parse's result into text",
	"gottp-repros/issue145_condition_bool_value":                                               "an <output format=json> whose condition holds turns Parse's result into text",
	"gottp-repros/issue145_condition_chained_outputs":                                          "an <output format=json> whose condition holds turns Parse's result into text",
	"gottp-repros/issue145_condition_empty_is_ignored":                                         "<output format=json> turns Parse's result into text",
	"gottp-repros/issue145_condition_int_value":                                                "an <output format=json> whose condition holds turns Parse's result into text",
	"gottp-repros/issue145_condition_true_runs_group_output":                                   "a group-specific <output format=json> whose condition holds turns the group's result into text",
	"gottp-repros/issue145_condition_true_runs_macro":                                          "an output macro whose condition holds replaces Parse's result",
	"gottp-repros/issue190_global_counter_output_macro":                                        "an output macro adds a record to Parse's result",
	"gottp-repros/issue206_global_vars_output_macro":                                           "an output macro adds a record to Parse's result",
	"gottp-repros/issue145_condition_undef_value_runs":                                         "an <output format=json> whose condition holds turns Parse's result into text",
	"gottp-repros/issue145_functions_json_then_format":                                         "<output format=json> turns Parse's result into text",
	"gottp-repros/issue145_multiple_outputs_returners":                                         "<output format=json> turns Parse's result into text",
	"gottp-repros/issue167_static_double_star_merges":                                          "a \"**\" path merges the records into one in Parse's result (#167)",
	"gottp-repros/null_path_mid_list":                                                          "a mid-path \"_\" adds an empty \"_\" branch to Parse's result, as TTP's list_to_dict_fwd does",
	"gottp-repros/issue277_n2g_from_dict":                                                      "<output format=n2g> turns Parse's result into text",
	"gottp-repros/issue277_n2g_from_dict_update":                                               "<output format=n2g> turns Parse's result into text",
	"gottp-repros/issue277_n2g_link_id":                                                        "<output format=n2g> turns Parse's result into text",
	"gottp-repros/issue277_n2g_two_inputs_per_input":                                           "<output format=n2g> turns Parse's result into text",
	"gottp-repros/issue277_n2g_update_labels_description":                                      "<output format=n2g> turns Parse's result into text",
	"test_N2G_formatter/test_n2g_formatter":                                                    "<output format=n2g> turns Parse's result into text",
	"gottp-repros/issue272_format_attributes_concat":                                           "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue272_format_attributes_dict_unpacking":                                   "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue272_format_attributes_fstring":                                          "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_colalign_disable_numparse":                                 "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_floatfmt_numalign":                                         "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_group_output_tablefmt":                                     "a group-specific <output format=tabulate> turns the group's result into text",
	"gottp-repros/issue102_tabulate_showindex":                                                 "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_stralign_center":                                           "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_tablefmt_bare_word":                                        "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_unknown_tablefmt_is_simple":                                "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue270_tabulate_maxcolwidths":                                              "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue270_tabulate_maxcolwidths_list_and_headers":                             "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_decimal_alignment":                                         "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_missing_cells":                                             "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_signed_nan_is_text":                                        "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue102_tabulate_tablefmt_none_is_simple":                                   "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_mixed_column_is_text":                                      "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_number_strings":                                            "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_numbers_right_aligned":                                     "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_to_int_values":                                             "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_two_inputs":                                                "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue255_tabulate_wide_characters":                                           "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/null_path_twice":                                                             "a \"_._\" path merges the later records into the root of Parse's result",
	"gottp-repros/issue268_upper_case_output_and_group":                                        "<Output format=json> turns Parse's result into text",
	"gottp-repros/issue268_upper_case_short_tags":                                              "<O format=json> turns Parse's result into text",
	"gottp-repros/issue268_upper_case_vars_tags":                                               "<Vars name>, <VARIABLES name> and <V name> add their vars to Parse's result",
	"gottp-repros/issue288_group_output_name_any_case":                                         "the group's output=, <output NAME=...format=json>, turns its results into text",
	"test_output_formatters/test_csv_formatter_with_is_equal":                                  "group-specific <out> outputs (format=csv, then is_equal) turn the group's result into text",
	"gottp-repros/issue101_output_attribute_and_body_combine":                                  "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue101_output_body_comment_and_headers_string":                             "<output> format = \"csv\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_csv_sep_int":                                            "<output> format = \"csv\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_float_csv":                                              "<output> format = \"csv\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_missing_int_csv":                                        "<output> format = \"csv\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_missing_int_table":                                      "<output> format = \"table\" reshapes Parse's result",
	"gottp-repros/issue101_output_body_missing_int_tabulate":                                   "<output> format = \"tabulate\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_strict_zero":                                            "<output> format = \"table\" reshapes Parse's result",
	"gottp-repros/issue101_output_is_equal_json_list_body":                                     "an is_equal output replaces Parse's result",
	"gottp-repros/issue101_output_is_equal_python_list_body":                                   "an is_equal output replaces Parse's result",
	"gottp-repros/issue101_output_is_equal_yaml_list_body":                                     "an is_equal output replaces Parse's result",
	"gottp-repros/issue101_output_body_format":                                                 "<output> format = \"json\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_json_load":                                              "<output> format = \"json\" turns Parse's result into text",
	"gottp-repros/issue302_flat_list_children_with_text_output":                                "child template j's <output format=json> turns its results into text",
	"gottp-repros/issue308_output_include_yaml":                                                "<output include=...> loads format: json, which turns Parse's result into text",
	"gottp-repros/issue308_output_include_after_body":                                          "<output include=...> loads format: json, which turns Parse's result into text",
	"gottp-repros/issue308_output_include_python":                                              "<output include=...> loads format = \"json\", which turns Parse's result into text",
	"gottp-repros/issue101_output_body_name_for_group_output":                                  "a group-specific <output> format = \"json\" turns the group's result into text",
	"gottp-repros/issue101_output_body_overrides_attribute":                                    "<output> format = \"json\" turns Parse's result into text",
	"gottp-repros/issue101_output_body_strict_false_is_bool":                                   "<output> format = \"table\" reshapes Parse's result",
	"gottp-repros/issue101_output_body_yaml_load":                                              "<output> format = \"json\" turns Parse's result into text",
	"gottp-repros/issue101_output_is_equal_python_body":                                        "a group-specific is_equal output replaces the group's result",
	"gottp-repros/issue101_output_is_equal_text_body":                                          "a group-specific is_equal output replaces the group's result",
	"gottp-repros/issue262_short_output_tag_body":                                              "<out> format = \"json\" turns Parse's result into text",
	"gottp-repros/issue262_short_output_tag_quoted_gt":                                         "<out format=\"json\"> turns Parse's result into text",
	"gottp-repros/issue262_short_output_tags":                                                  "<out format=csv> and <o format=json> turn Parse's result into text",
	"gottp-repros/issue254_file_returner_with_self_returns_text":                               "<output format=json returner=\"file, self\"> turns Parse's result into text",
	"gottp-repros/issue254_file_returner_default_url_and_filename":                             "a second <output format=table> reshapes Parse's result",
	"test_output_formatters/test_jinja2_formatter":                                             "<output format=jinja2> turns Parse's result into text",
	"test_output_functions/test_global_output_deepdiff_with_var_before":                        "<output deepdiff> replaces Parse's result with the comparison",
	"test_output_functions/test_group_specific_output_deepdiff_with_var_before":                "<output deepdiff> replaces the group's results with the comparison",
	"test_output_functions/test_group_specific_output_deepdiff_with_var_before_with_add_field": "<output deepdiff add_field> adds the comparison to the group's results",
	"gottp-repros/issue80_deepdiff_add_field_verbose2":                                         "<output deepdiff add_field> adds the comparison to Parse's result",
	"gottp-repros/issue80_deepdiff_functions_attribute":                                        "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_ignore_order":                                               "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_in_order_reordered":                                         "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_input_before_after":                                         "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_iterate":                                                    "<output deepdiff add_field> adds the comparison to Parse's result",
	"gottp-repros/issue80_deepdiff_macro_then_deepdiff":                                        "<output macro deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_multiline_diff":                                             "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_deepdiff_var_before_types":                                           "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue80_jinja2_config_loop":                                                  "<output format=jinja2> turns Parse's result into text",
	"gottp-repros/issue80_jinja2_group_output":                                                 "<output format=jinja2> turns the group's results into text",
	"gottp-repros/issue80_jinja2_namespace_counts":                                             "<output format=jinja2> turns Parse's result into text",
	"gottp-repros/issue80_deepdiff_verbose0":                                                   "<output deepdiff> replaces Parse's result with the comparison",
	"gottp-repros/issue77_root_groups_alongside_children":                                      "the top template's <output format=json> turns its own item of Parse's result into text",
	"gottp-repros/issue80_deepdiff_template_before":                                            "<output deepdiff add_field> adds the comparison with the earlier child template to Parse's result",
	"gottp-repros/issue303_template_before_later":                                              "child template after's <output deepdiff> adds the comparison to its results",
	"gottp-repros/issue303_template_before_earlier_after_outputs":                              "child template first's <output macro> replaces its results, and second's <output deepdiff> adds the comparison",
	"gottp-repros/issue303_template_before_later_with_outputs":                                 "child template second's <output macro> replaces its results, and first's <output deepdiff> adds the comparison",
	"gottp-repros/issue303_template_before_own":                                                "<output macro> changes Parse's result, and <output deepdiff> adds the comparison",
	"gottp-repros/issue286_deepdiff_then_dict_to_list_shares_dicts":                            "<output deepdiff> adds the comparison to Parse's result, and dict_to_list reshapes it",
	"gottp-repros/issue286_deepdiff_verbose_then_dict_to_list":                                 "<output deepdiff> adds the comparison to Parse's result, and dict_to_list reshapes it",
	"gottp-repros/issue293_yaml_lookup_add_field_anchor":                                       "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue293_yaml_lookup_replace_anchor":                                         "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue293_yaml_two_inputs_lookup_anchor":                                      "<output format=yaml> turns Parse's result into text",
	"gottp-repros/issue266_dict_to_list_then_deepdiff":                                         "<output deepdiff> adds the comparison to Parse's result",
	"gottp-repros/issue266_is_equal_attr":                                                      "<output is_equal> replaces Parse's result with the comparison's outcome",
	"gottp-repros/issue266_macro_then_traverse":                                                "<output macro> replaces Parse's result",
	"gottp-repros/issue265_csv_cell_escapes_strings":                                           "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue265_pprint_escapes_strings":                                             "<output format=pprint> turns Parse's result into text",
	"gottp-repros/issue265_tabulate_cell_escapes_strings":                                      "<output format=tabulate> turns Parse's result into text",
	"gottp-repros/issue266_traverse_attr_csv":                                                  "<output format=csv> turns Parse's result into text",
	"gottp-repros/issue266_traverse_attr_not_strict_missing_key":                               "<output traverse> to a missing key replaces each record with {}",
	"gottp-repros/issue266_traverse_then_json_output":                                          "<output format=json> turns Parse's result into text",
	"gottp-repros/issue266_traverse_then_macro":                                                "<output macro> wraps Parse's result in a dict",
	"gottp-repros/issue274_traverse_strict_false_positional":                                   "<output traverse> to a missing key replaces each record with {}",
	"gottp-repros/issue274_traverse_strict_zero_positional":                                    "<output traverse> to a missing key replaces each record with {}",
}

var errNotStreamable = errors.New("not streamable")

// varsNameAttrRe finds the name= attribute of a <vars> tag (also written
// <variables> or <v>).
var varsNameAttrRe = regexp.MustCompile(`(<(?:vars|variables|v)\b[^>]*?)\s+name\s*=\s*(?:"[^"]*"|'[^']*')`)

// withoutVarsResults returns tpl with its <vars> tags' name= attributes
// removed: the tags' variables are the same, but Parse no longer saves them
// in the results (TTP's save_vars), which ParseStream never emits.
func withoutVarsResults(tpl string) string {
	return varsNameAttrRe.ReplaceAllString(tpl, "$1")
}

// streamCase runs ParseStream on c, and Parse for comparison. It returns
// errNotStreamable when the gate rejects the template.
func streamCase(c ttpCase) ([]streamRow, interface{}, error) {
	type out struct {
		rows   []streamRow
		parsed interface{}
	}
	res, err := runWithTimeout(func() (interface{}, error) {
		ct, err := gottp.CompileTemplate(c.Template)
		if err != nil {
			return nil, fmt.Errorf("CompileTemplate: %w", err)
		}
		inputs := gottp.Inputs{}
		for _, in := range c.Inputs {
			inputs[in.Name] = in.Data
		}
		var o out
		err = ct.ParseStream(inputs, nil, nil, func(m map[string]interface{}, sr [2]int, gp string) error {
			rec, err := jsonRoundTrip(m)
			if err != nil {
				return err
			}
			o.rows = append(o.rows, streamRow{GroupPath: gp, SrcRange: sr, Record: rec.(map[string]interface{})})
			return nil
		})
		var gateErr *gottp.TemplateNotStreamableError
		if errors.As(err, &gateErr) {
			return nil, errNotStreamable
		}
		if err != nil {
			return nil, fmt.Errorf("ParseStream: %w", err)
		}
		// Parse is compared with the <vars name> results left out, since
		// ParseStream emits group records only.
		pct := ct
		if stripped := withoutVarsResults(c.Template); stripped != c.Template {
			if pct, err = gottp.CompileTemplate(stripped); err != nil {
				return nil, fmt.Errorf("CompileTemplate without <vars name>: %w", err)
			}
		}
		parsed, err := pct.Parse(inputs, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("Parse: %w", err)
		}
		if o.parsed, err = jsonRoundTrip(parsed); err != nil {
			return nil, err
		}
		return o, nil
	})
	if err != nil {
		return nil, nil, err
	}
	o := res.(out)
	return o.rows, o.parsed, nil
}

// checkStreamMatchesParse requires the streamed records to be the leaf
// records of Parse's result, ignoring order.
func checkStreamMatchesParse(t *testing.T, rows []streamRow, parsed interface{}) {
	t.Helper()
	var got, want []string
	streamed := map[string]bool{}
	for _, r := range rows {
		b, _ := json.Marshal(r.Record)
		got = append(got, string(b))
		streamed[string(b)] = true
	}
	var leaves []map[string]interface{}
	collectLeafRecords(parsed, streamed, &leaves)
	for _, m := range leaves {
		b, _ := json.Marshal(m)
		want = append(want, string(b))
	}
	sort.Strings(got)
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ParseStream records differ from Parse's\nParse:       %v\nParseStream: %v", want, got)
	}
}

// collectLeafRecords collects the records of groups without children: every
// map equal to a streamed record, and every other non-empty map whose values
// hold no maps (directly or in a list). The first rule keeps a record whose
// value is a dict (a default({...}), say) from being taken apart; a record
// Parse has and the stream doesn't still turns up through the second.
func collectLeafRecords(v interface{}, streamed map[string]bool, out *[]map[string]interface{}) {
	switch t := v.(type) {
	case []interface{}:
		for _, item := range t {
			collectLeafRecords(item, streamed, out)
		}
	case map[string]interface{}:
		if b, err := json.Marshal(t); err == nil && len(t) > 0 && streamed[string(b)] {
			*out = append(*out, t)
			return
		}
		leaf := true
		for _, val := range t {
			switch vt := val.(type) {
			case map[string]interface{}:
				leaf = false
			case []interface{}:
				for _, e := range vt {
					if _, ok := e.(map[string]interface{}); ok {
						leaf = false
					}
				}
			}
		}
		if leaf {
			if len(t) > 0 {
				*out = append(*out, t)
			}
			return
		}
		for _, val := range t {
			collectLeafRecords(val, streamed, out)
		}
	}
}

// renderStreamSnapshot writes the callbacks (or the error) as JSON, one
// callback per row.
func renderStreamSnapshot(rows []streamRow, streamErr error) []byte {
	var b bytes.Buffer
	b.WriteString("{\n")
	if streamErr != nil {
		e, _ := json.Marshal(streamErr.Error())
		fmt.Fprintf(&b, " \"error\": %s\n}\n", e)
		return b.Bytes()
	}
	b.WriteString(" \"records\": [")
	for i, r := range rows {
		if i > 0 {
			b.WriteString(",")
		}
		l, _ := json.Marshal(r)
		fmt.Fprintf(&b, "\n  %s", l)
	}
	if len(rows) > 0 {
		b.WriteString("\n ")
	}
	b.WriteString("]\n}\n")
	return b.Bytes()
}
