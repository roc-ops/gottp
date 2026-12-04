package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/input"
)

// shareCopy returns the parse's copy of a variable's value, for a record
// (or the results) to hold: a template variable's dict or list is copied
// deeply once per parse (match.SharedCopies), so a change to the record
// never reaches the template, which every parse shares, while the records
// of one parse share the copy, as in TTP they share the value itself (each
// datum's vars are a shallow copy of the template's, #293). Any other dict
// or list, such as a recorded variable's, is copied for each record.
func (r *Runtime) shareCopy(v interface{}) interface{} {
	return r.sharedCopies.Copy(nil, v)
}

// defaultsScope is the scope a group's defaults are shared in
// (shareDefault): one group and one datum.
type defaultsScope struct {
	group    *compiler.CompiledGroup
	datumKey string
}

// shareDefault returns the record's copy of the group's default v, which
// the template gives as raw: a value, or a string naming the variable v
// is the value of. TTP copies a group's defaults deeply for each datum
// (set_runs), so the records of one group and one datum share a dict or
// list the template gives, and no others do. A default naming a variable
// takes the variable's value after that copy (update_runs), so it is
// shared as set() shares it (shareCopy).
func (r *Runtime) shareDefault(g *compiler.CompiledGroup, v, raw interface{}) interface{} {
	if _, named := raw.(string); named {
		return r.shareCopy(v)
	}
	return r.sharedCopies.Share(defaultsScope{group: g, datumKey: r.datumKey}, v)
}

// Python TTP keeps one variables dict per input datum (_parser_class.vars,
// also _ttp_["vars"]): set_data copies the template's variables for each
// datum and runs the variable getters on its text (run_var_functions), and
// match functions such as count update it while the datum is parsed. The
// datum's <vars name> tags are then saved from it (save_vars). datumVars
// builds that dict.

// datumVars returns the variables of one input datum: a copy of the parse's
// variables vars (template <vars> overridden by the passed ones), with each
// template variable that is a getter (templateGetter) set to the getter's
// result on data, the datum's text before input functions. As in TTP, a
// getter that finds nothing (gethostname without a prompt) leaves the
// variable undefined, or the value added after the template
// (ParseOptions.LateVars) when there is one.
func (r *Runtime) datumVars(vars map[string]interface{}, d inputDatum) (map[string]interface{}, error) {
	data := d.data
	dv := make(map[string]interface{}, len(vars))
	for k, v := range vars {
		dv[k] = v
	}
	text := ""
	for _, k := range r.getterNames() {
		name, ok := r.templateGetter(k)
		if !ok {
			continue
		}
		if text == "" {
			// TTP's DATATEXT for text data.
			text = "\n" + data + "\n\n"
		}
		var res interface{}
		if custom, ok := r.customVariable(name); ok {
			// A custom getter (Python TTP's add_function scope
			// "variable") gets DATATEXT and DATANAME.
			dataName := "text_data"
			if d.file != "" {
				dataName = d.file
			}
			var err error
			if res, err = custom(text, dataName); err != nil {
				return nil, fmt.Errorf("template variable %s: custom variable getter %s failed: %w", k, name, err)
			}
		} else {
			res = varGetters[name](text)
			if name == "getfilename" && d.file != "" {
				res = d.file
			}
		}
		if truthy(res) {
			dv[k] = res
		} else if late, ok := r.parseLateVars[k]; ok {
			dv[k] = late
		} else {
			delete(dv, k)
		}
	}
	return dv, nil
}

// getterNames returns the names of the variables that can be getters, in
// sorted order: the template's <vars> and the variables it was compiled
// with (CompileVars).
func (r *Runtime) getterNames() []string {
	names := make([]string, 0, len(r.compiled.Vars)+len(r.compiled.CompileVars))
	for k := range r.compiled.Vars {
		names = append(names, k)
	}
	for k := range r.compiled.CompileVars {
		if _, ok := r.compiled.Vars[k]; !ok {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

// templateGetter returns the getter the template variable k runs on each
// datum, as Python TTP's get_var_functions picks them when the template is
// created, from the template's variables: its <vars>, over the variables
// it was compiled with (CompileVars: CompileOptions.Vars, the Python-style
// API's ttp(vars=...) and AddVars before AddTemplate, #399). The variable
// is a getter when its value is a string naming a getter the template
// knows (isVarGetter). A value passed to the parse (Parse's vars,
// ParseOptions.Vars) overrides it, so the variable is no getter, except a
// compile variable passed again with its own value (the native API passes
// CompileOptions.Vars as the parse's defaults). ParseOptions.LateVars
// don't stop a getter (datumVars falls back to them).
func (r *Runtime) templateGetter(k string) (string, bool) {
	v, inVars := r.compiled.Vars[k]
	if !inVars {
		var ok bool
		if v, ok = r.compiled.CompileVars[k]; !ok {
			return "", false
		}
	}
	name, isStr := v.(string)
	if !isStr || !r.isVarGetter(name) {
		return "", false
	}
	if _, ok := r.parseOptVars[k]; ok {
		return "", false
	}
	if pv, ok := r.parseVars[k]; ok {
		if s, isStr := pv.(string); inVars || !isStr || s != name {
			return "", false
		}
	}
	return name, true
}

// varGetters are TTP's variable functions (ttp/variable), run on the
// datum's DATATEXT. getfilename gives the DATANAME of text data,
// "text_data"; datumVars gives a file's path instead.
var varGetters = map[string]func(text string) interface{}{
	"gethostname": getHostname,
	"getfilename": func(string) interface{} { return "text_data" },
	"get_time":    func(string) interface{} { return time.Now().Format("15:04:05") },
	"get_date":    func(string) interface{} { return time.Now().Format("2006-01-02") },
	"get_timestamp": func(string) interface{} {
		return time.Now().Format("2006-01-02 15:04:05")
	},
	"get_timestamp_ms": func(string) interface{} {
		now := time.Now()
		// TTP appends the first three digits after the point of
		// str(time.time()).
		secs := strconv.FormatFloat(float64(now.UnixNano())/1e9, 'f', -1, 64)
		ms := ""
		if i := strings.IndexByte(secs, '.'); i >= 0 {
			ms = secs[i+1:]
		}
		if len(ms) > 3 {
			ms = ms[:3]
		}
		return now.Format("2006-01-02 15:04:05") + "." + ms
	},
	"get_time_ns": func(string) interface{} { return int(time.Now().UnixNano()) },
	"get_timestamp_iso": func(string) interface{} {
		now := time.Now().UTC()
		if now.Nanosecond()/1000 == 0 {
			return now.Format("2006-01-02T15:04:05+00:00")
		}
		return now.Format("2006-01-02T15:04:05.000000+00:00")
	},
}

// IsVarGetter reports whether name is one of TTP's variable functions
// (gethostname, getfilename, get_time, ...): a <vars> variable whose value
// is that name gets the function's result in place of its text.
func IsVarGetter(name string) bool {
	_, ok := varGetters[name]
	return ok
}

// getHostname is TTP's gethostname (input.Hostname): the hostname, or
// False.
func getHostname(text string) interface{} {
	if h, ok := input.Hostname(text); ok {
		return h
	}
	return false
}

// countMatch runs TTP's count match function (ttp/match/count.py) for the
// call c: var= (or the first argument) adds one to that variable of the
// datum (dv), and globvar= (or the second) to that recorded variable, which
// lasts the whole parse (TTP's _ttp_["global_vars"]). A variable not set
// yet becomes 1. Adding one to a value that isn't a number fails the parse
// with Python's TypeError, as in TTP. The match's value is kept.
func (r *Runtime) countMatch(c *call.Call, dv map[string]interface{}) error {
	arg := func(i int, key string) interface{} {
		if v, ok := c.Kwarg(key); ok {
			return v
		}
		if i < len(c.Args) {
			return c.Args[i]
		}
		return nil
	}
	for i, key := range [...]string{"var", "globvar"} {
		v := arg(i, key)
		switch v.(type) {
		case []interface{}, map[string]interface{}:
			// _ttp_["vars"][var]: a list or dict can't be a key.
			return fmt.Errorf("TypeError: unhashable type: '%s'", pyTypeName(v))
		}
		name := call.Str(v)
		store := dv
		if i == 1 {
			store = r.recordedVars
		}
		if v == nil || name == "" || name == "None" || store == nil {
			continue
		}
		old, ok := store[name]
		if !ok {
			store[name] = 1
			continue
		}
		n, err := pyAddOne(old)
		if err != nil {
			return err
		}
		store[name] = n
	}
	return nil
}

// pyAddOne is Python's v += 1.
func pyAddOne(v interface{}) (interface{}, error) {
	switch t := v.(type) {
	case int:
		return t + 1, nil
	case int64:
		return int(t) + 1, nil
	case float64:
		return t + 1, nil
	case bool:
		if t {
			return 2, nil
		}
		return 1, nil
	case string:
		return nil, fmt.Errorf(`TypeError: can only concatenate str (not "int") to str`)
	case []interface{}:
		// list += 1 is list.extend(1).
		return nil, fmt.Errorf(`TypeError: 'int' object is not iterable`)
	}
	return nil, fmt.Errorf("TypeError: unsupported operand type(s) for +=: '%s' and 'int'", pyTypeName(v))
}

// storeVarsWithName is TTP's save_vars for one datum: each <vars name> tag's
// variables, with their values in the datum's variables dv (so a count or
// a getter's result, and a later tag's value for the same name), are saved
// at the tag's path in the datum's results like a record, the paths in
// sorted order. The path's {{ variables }} take the tag's own values (which
// are then not saved) or the datum's variables; a path that can't be formed
// is skipped. A variable dv lacks (a getter that found nothing) is left out.
// A path whose tags load no variables saves nothing.
func (r *Runtime) storeVarsWithName(results map[string]interface{}, dv map[string]interface{}) error {
	byPath := make(map[string][]string)
	for _, vw := range r.compiled.VarsWithName {
		// A tag that loads no variables adds no path, as TTP's
		// parse_vars adds the path only for the keys it loaded (#393).
		// In the order the tag wrote them, as TTP's parse_vars appends
		// them (#414); others sorted.
		if len(vw.Vars) > 0 {
			byPath[vw.Name] = append(byPath[vw.Name], keyorder.Ordered(vw.KeyOrder, vw.Vars)...)
		}
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if path == "" {
			continue
		}
		result := make(map[string]interface{}, len(byPath[path]))
		for _, k := range byPath[path] {
			if v, ok := dv[k]; ok {
				r.keyOrder.Add(result, k)
				result[k] = r.shareCopy(v)
			}
		}
		segs := strings.Split(path, ".")
		for i := range segs {
			segs[i] = strings.TrimSpace(segs[i])
		}
		parts, ok := r.formPath(segs, result, dv)
		if !ok {
			continue
		}
		if _, err := saveCurElements(results, parts, result, r.intKeys, r.keyOrder); err != nil {
			return err
		}
	}
	return nil
}

// datumMatched is called when a group of the datum being parsed has a match
// (or a default record), before any of its records is saved in
// r.treeResults: the first call for a results map saves the datum's <vars
// name> tags there. TTP's make_results calls save_vars before the records,
// if any of its groups matched, once for the main results map and once for
// each group-specific output's map; so a map no group saves in gets none.
func (r *Runtime) datumMatched() error {
	if !r.datumVarsPending || r.saveDatumVars == nil {
		return nil
	}
	r.datumVarsPending = false
	return r.saveDatumVars(r.treeResults)
}
