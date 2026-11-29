package compiled

import (
	"fmt"
	"sort"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/deepdiff"
)

// deepdiffParams are the parameters of Python TTP's deepdiff_func
// (ttp/output/deepdiffer.py) after data, in order. Its other keyword
// arguments go to DeepDiff.
var deepdiffParams = []string{"input_before", "input_after", "template_before", "mode", "add_field", "var_before"}

// runDeepdiff runs Python TTP's deepdiff output function on data: it
// compares the results of one input, or a template variable, with data or
// the results of another input, with DeepDiff (package deepdiff), and
// returns the comparison, or data with the comparison added under
// add_field.
//
// Where TTP logs an error and returns data unchanged (input_before with
// results="per_template", an unknown mode), gottp fails the parse: the
// caller asked for a comparison and would otherwise get none, silently.
// template_before compares with the results of the first template of
// that name parsed before this one (ParseOptions.TemplateResults): an
// earlier child <template>, or an earlier template of the Python-style
// API. TTP runs every template's outputs after all of them are parsed, so
// a later template's results, before its outputs, would do there too;
// gottp parses a template and runs its outputs together, so naming a
// template not parsed yet fails the parse (in TTP an unknown name raises
// UnboundLocalError).
func (r *Runtime) runDeepdiff(c *call.Call, data interface{}, vars map[string]interface{}) (interface{}, error) {
	fail := func(format string, a ...interface{}) (interface{}, error) {
		return nil, fmt.Errorf("output function deepdiff failed: "+format, a...)
	}
	params := map[string]interface{}{"mode": "bulk", "add_field": false}
	if len(c.Args) > len(deepdiffParams) {
		return fail("takes at most %d positional arguments but %d were given (TypeError)", len(deepdiffParams)+1, len(c.Args)+1)
	}
	set := map[string]bool{}
	for i, a := range c.Args {
		params[deepdiffParams[i]] = a
		set[deepdiffParams[i]] = true
	}
	kwargs := map[string]interface{}{}
	for _, kw := range c.Kwargs {
		isParam := false
		for _, p := range deepdiffParams {
			if kw.Key == p {
				isParam = true
			}
		}
		if !isParam {
			kwargs[kw.Key] = kw.Value
			continue
		}
		if set[kw.Key] {
			return fail("got multiple values for argument '%s' (TypeError)", kw.Key)
		}
		params[kw.Key] = kw.Value
		set[kw.Key] = true
	}
	opts, err := deepdiff.OptionsFromKwargs(kwargs)
	if err != nil {
		return nil, fmt.Errorf("output function deepdiff failed: %w", err)
	}

	var before interface{}
	var inputIndexes map[string][]int
	switch {
	case truthy(params["input_before"]):
		if r.compiled.ResultsMethod != "per_input" {
			return fail("input_before needs results=\"per_input\"; with results=%q Python TTP logs an error and returns the results unchanged", r.compiled.ResultsMethod)
		}
		inputIndexes = r.inputResultIndexes()
		if before, err = pickResults(data, inputIndexes, params["input_before"]); err != nil {
			return fail("input_before: %v", err)
		}
	case truthy(params["template_before"]):
		name := call.Str(params["template_before"])
		var ok bool
		if r.templateResults != nil {
			before, ok = r.templateResults(name)
		}
		if !ok {
			return fail("template_before=%s names no template parsed before this one (gottp compares only with an earlier template's results)", call.Repr(params["template_before"]))
		}
	case truthy(params["var_before"]):
		name := call.Str(params["var_before"])
		v, ok := vars[name]
		if !ok {
			return fail("no template variable %s (KeyError)", call.Repr(params["var_before"]))
		}
		before = v
	default:
		return fail("give input_before, template_before or var_before, the data to compare with (Python TTP raises UnboundLocalError)")
	}

	after := data
	if truthy(params["input_after"]) {
		if inputIndexes == nil {
			return fail("input_after needs input_before (Python TTP raises NameError)")
		}
		if after, err = pickResults(data, inputIndexes, params["input_after"]); err != nil {
			return fail("input_after: %v", err)
		}
	}

	var result interface{}
	switch mode := params["mode"]; {
	case mode == "bulk":
		if result, err = deepdiff.Diff(before, after, opts); err != nil {
			return nil, fmt.Errorf("output function deepdiff failed: %w", err)
		}
	case mode == "iterate":
		first, err := pyIndex0(before)
		if err != nil {
			return fail("mode=iterate: %v", err)
		}
		var diffs []interface{}
		for _, item := range pyIter(after) {
			d, err := deepdiff.Diff(first, item, opts)
			if err != nil {
				return nil, fmt.Errorf("output function deepdiff failed: %w", err)
			}
			diffs = append(diffs, d)
		}
		if diffs == nil {
			diffs = []interface{}{}
		}
		result = diffs
	default:
		return fail("unsupported compare mode: %s, supported are 'bulk' or 'iterate'", call.Repr(mode))
	}

	if field := params["add_field"]; truthy(field) {
		switch d := data.(type) {
		case []interface{}:
			return append(d, map[string]interface{}{call.Str(field): result}), nil
		case map[string]interface{}:
			d[call.Str(field)] = result
			return d, nil
		}
		return data, nil
	}
	return result, nil
}

// inputResultIndexes maps each input's name to the indexes of its results
// in the per_input results list, as deepdiff_func does: inputs in order,
// each with as many results as it has data.
func (r *Runtime) inputResultIndexes() map[string][]int {
	out := map[string][]int{}
	var order []string
	counts := map[string]int{}
	for _, name := range r.datumNames {
		if _, ok := counts[name]; !ok {
			order = append(order, name)
		}
		counts[name]++
	}
	i := 0
	for _, name := range order {
		for k := 0; k < counts[name]; k++ {
			out[name] = append(out[name], i)
			i++
		}
	}
	return out
}

// pickResults is [data[index] for index in indexes[name]].
func pickResults(data interface{}, indexes map[string][]int, name interface{}) (interface{}, error) {
	idx, ok := indexes[call.Str(name)]
	if !ok {
		return nil, fmt.Errorf("no input named %s (KeyError)", call.Repr(name))
	}
	list, ok := data.([]interface{})
	if !ok {
		return nil, fmt.Errorf("the results are a %s, not a list of per-input results (Python TTP raises KeyError)", pyTypeName(data))
	}
	out := make([]interface{}, 0, len(idx))
	for _, i := range idx {
		if i >= len(list) {
			return nil, fmt.Errorf("list index out of range (IndexError)")
		}
		out = append(out, list[i])
	}
	return out, nil
}

// pyIndex0 is v[0].
func pyIndex0(v interface{}) (interface{}, error) {
	switch x := v.(type) {
	case []interface{}:
		if len(x) == 0 {
			return nil, fmt.Errorf("list index out of range (IndexError)")
		}
		return x[0], nil
	case string:
		if x == "" {
			return nil, fmt.Errorf("string index out of range (IndexError)")
		}
		return string([]rune(x)[0]), nil
	case map[string]interface{}:
		return nil, fmt.Errorf("0 (KeyError)")
	}
	return nil, fmt.Errorf("'%s' object is not subscriptable (TypeError)", pyTypeName(v))
}

// pyIter is iter(v): a list's items, a dict's keys (in sorted order) or a
// string's characters.
func pyIter(v interface{}) []interface{} {
	switch x := v.(type) {
	case []interface{}:
		return x
	case map[string]interface{}:
		var out []interface{}
		for _, k := range sortedMapKeys(x) {
			out = append(out, k)
		}
		return out
	case string:
		var out []interface{}
		for _, r := range x {
			out = append(out, string(r))
		}
		return out
	}
	return nil
}

func sortedMapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
