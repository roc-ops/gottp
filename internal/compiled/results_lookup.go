package compiled

import (
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// The lookup sources template= and group= (#306): Python TTP 0.10.1's
// lookup, the match function (ttp/match/lookup.py) and the group function
// (ttp/group/lookup.py), can take its table from parse results instead of
// a <lookup> tag:
//
//	template="t.path": for template in _ttp_["ttp_object"]._templates,
//	    the first named t: template.results[0] when its results are a
//	    list (per_input: its first input's results), else the results
//	    (per_template); then path is walked with dict.get(i, {}).
//	group="g.path", the group function: the current input's results
//	    built so far (_ttp_["parser_object"].main_results) when they have
//	    the key g, else the first result of the template's earlier inputs
//	    (_ttp_["template_obj"].results) that has it.
//	group="g.path", the match function: only the template's earlier
//	    inputs' results.
//
// A template's results are those of its inputs parsed so far, before its
// outputs run: TTP parses every template before it runs any output.

// LookupTemplates finds the template lookup(template=name) reads: the
// first template named name, in the order TTP's _templates holds them
// (child templates in order, or the templates in the order they were
// added). results are its results before its outputs ran: a []interface{}
// of per_input results, or a per_template template's results. self is
// true when that template is the one being parsed, whose results so far
// the runtime has. With ok false no template has the name. A template
// not parsed yet has no results: (nil, false, true).
type LookupTemplates func(name string) (results interface{}, self bool, ok bool)

// lookupSource is the table source of a lookup call: template= or
// group=, when name= is not given (Python's "if name: ... elif template:
// ... elif group:").
type lookupSource struct {
	template, group interface{}
}

// active reports whether the call reads results: name is falsy and
// template or group is truthy.
func (s lookupSource) active(name interface{}) bool {
	return !truthy(name) && (truthy(s.template) || truthy(s.group))
}

// matchLookupSource reads a match function lookup(name=None,
// template=None, group=None, add_field=False) call's source.
func matchLookupSource(c *call.Call) (name interface{}, src lookupSource) {
	params := []string{"name", "template", "group"}
	vals := map[string]interface{}{}
	for i, a := range c.Args {
		if i < len(params) {
			vals[params[i]] = a
		}
	}
	for _, kw := range c.Kwargs {
		vals[kw.Key] = kw.Value
	}
	return vals["name"], lookupSource{template: vals["template"], group: vals["group"]}
}

// splitLookupPath is TTP's [i.strip() for i in s.split(".")]; s must be a
// string, as Python's split needs one.
func splitLookupPath(s interface{}) ([]string, error) {
	str, ok := s.(string)
	if !ok {
		return nil, noAttrRaw(s, "split")
	}
	parts := strings.Split(str, ".")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts, nil
}

// ownResult is item i of the template_obj.results TTP's lookup reads for
// the template being parsed: a per_input template's results of earlier
// parses and of the inputs parsed so far; a per_template template's
// results are set only when its parse ends, so there are none. ok is
// false past the last item.
func (r *Runtime) ownResult(i int) (interface{}, bool) {
	if r.earlierResult == nil {
		return nil, false
	}
	return r.earlierResult(i)
}

// resultsLookupData returns the lookup data a lookup with the source src
// reads, walked along its path, as TTP's lookup does; groupFunc picks the
// group function's group= (which reads the current input's results first)
// over the match function's. An error is the exception TTP raises.
func (r *Runtime) resultsLookupData(src lookupSource, groupFunc bool) (interface{}, error) {
	var data interface{} = map[string]interface{}{}
	var path []string
	var err error
	if truthy(src.template) {
		if path, err = splitLookupPath(src.template); err != nil {
			return nil, err
		}
		if r.lookupTemplates != nil {
			if results, self, ok := r.lookupTemplates(path[0]); ok {
				if self {
					// results[0]: only the first item is needed.
					first, ok := r.ownResult(0)
					if !ok {
						return nil, noResultsYet(path[0])
					}
					results = []interface{}{first}
				}
				switch x := results.(type) {
				case map[string]interface{}:
					data = x
				case nil:
					return nil, noResultsYet(path[0])
				case []interface{}:
					if len(x) == 0 {
						return nil, noResultsYet(path[0])
					}
					data = x[0]
				default:
					data = x
				}
				path = path[1:]
			}
		}
	} else {
		if path, err = splitLookupPath(src.group); err != nil {
			return nil, err
		}
		found := false
		if groupFunc && r.treeResults != nil {
			if v, ok := r.treeResults[path[0]]; ok {
				data, found = v, true
			}
		}
		if !found {
			// The first result that has the key, as TTP walks them.
			for i := 0; ; i++ {
				res, ok := r.ownResult(i)
				if !ok {
					break
				}
				// Python's "path[0] in result": a dict's key; a list's
				// items are results, never the string.
				if m, ok := res.(map[string]interface{}); ok {
					if v, ok := m[path[0]]; ok {
						data = v
						break
					}
				}
			}
		}
		path = path[1:]
	}
	for _, p := range path {
		m, ok := data.(map[string]interface{})
		if !ok {
			return nil, noAttrRaw(data, "get")
		}
		next, ok := m[p]
		if !ok {
			next = map[string]interface{}{}
		}
		data = next
	}
	return data, nil
}

// noResultsYet is the IndexError TTP's lookup(template=name) raises on
// template.results[0] when the template has no results, with the template
// named.
func noResultsYet(name string) error {
	return pyExc("IndexError", "list index out of range (lookup template %q has no results yet: parsed later or not yet parsed)", name)
}

// ReadsTemplateResults reports whether a lookup of r's template reads a
// template's results (compiler.CompiledTemplate.ReadsTemplateResults).
func (r *Runtime) ReadsTemplateResults() bool {
	return r.compiled != nil && r.compiled.ReadsTemplateResults
}

// KeepFormed returns formed, a template's results before its outputs ran
// (ParseOptions.FormedResults), as a later template's lookup(template=)
// reads them: a copy when the template has outputs, which may change the
// results in place, as TTP runs outputs only after every template parsed.
func (r *Runtime) KeepFormed(formed interface{}) interface{} {
	if r.compiled != nil && len(r.compiled.Outputs) > 0 {
		return deepCopyValue(formed)
	}
	return formed
}
