package compiled

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/call"
)

// copyVarValue returns a copy of a variable's value that a record can hold:
// a dict or list is copied deeply, so a change to the record never reaches
// the template's variables, which every parse shares.
func copyVarValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{}, len(t))
		for k, e := range t {
			m[k] = copyVarValue(e)
		}
		return m
	case []interface{}:
		l := make([]interface{}, len(t))
		for i, e := range t {
			l[i] = copyVarValue(e)
		}
		return l
	}
	return v
}

// Python TTP keeps one variables dict per input datum (_parser_class.vars,
// also _ttp_["vars"]): set_data copies the template's variables for each
// datum and runs the variable getters on its text (run_var_functions), and
// match functions such as count update it while the datum is parsed. The
// datum's <vars name> tags are then saved from it (save_vars). datumVars
// builds that dict.

// datumVars returns the variables of one input datum: a copy of the parse's
// variables vars (template <vars> overridden by the passed ones), with each
// template variable whose value names a TTP variable getter (gethostname,
// getfilename, get_time, ...) set to the getter's result on data, the
// datum's text before input functions. As in TTP, a getter that finds
// nothing (gethostname without a prompt) leaves the variable undefined. A
// passed variable is never a getter: TTP's add_vars adds variables after
// the template picked its getters (get_var_functions).
func (r *Runtime) datumVars(vars map[string]interface{}, data string) map[string]interface{} {
	dv := make(map[string]interface{}, len(vars))
	for k, v := range vars {
		dv[k] = v
	}
	text := ""
	for k, v := range r.compiled.Vars {
		name, isStr := v.(string)
		getter, isGetter := varGetters[name]
		if !isStr || !isGetter || r.parseVarsOverride([]string{k}) {
			continue
		}
		if text == "" {
			// TTP's DATATEXT for text data.
			text = "\n" + data + "\n\n"
		}
		if res := getter(text); truthy(res) {
			dv[k] = res
		} else {
			delete(dv, k)
		}
	}
	return dv
}

// varGetters are TTP's variable functions (ttp/variable), run on the
// datum's DATATEXT. gottp's inputs are all text, whose DATANAME is
// "text_data".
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

// pyNotSpace is Python's \S for str patterns: anything but Python's
// whitespace (str.isspace).
const pyNotSpace = `[^\t\n\v\f\r\x1c-\x1f \x{85}\p{Z}]`

// hostnameREs are TTP's gethostname regexes, tried in order; the first
// match's group 1 is the hostname. TTP ends each with .*(?=\n), the rest of
// the line followed by a newline; RE2 has no lookahead, so the newline is
// matched instead, which finds the same first match.
var hostnameREs = func() []*regexp.Regexp {
	S := pyNotSpace
	res := []string{
		`\n` + S + `{1,2}:(` + S + `+?)[>#].*\n`, // alu_sros: A:hostname>, *A:hostname#
		`\n` + S + `+:(` + S + `+)#.*\n`,         // ios_xr: RP/0/4/CPU0:hostname#
		`\n(` + S + `+)#.*\n`,                    // ios_priv: hostname#
		`\n` + S + `*@(` + S + `+)>.*\n`,         // juniper: user@hostname>
		`\n<(` + S + `+)>.*\n`,                   // huawei: <hostname>
		`\n(` + S + `+)>.*\n`,                    // ios_exec: hostname>
		`\n(` + S + `+ \(` + S + `+\)) #.*\n`,    // fortigate: hostname (Default) #
	}
	out := make([]*regexp.Regexp, len(res))
	for i, re := range res {
		out[i] = regexp.MustCompile(re)
	}
	return out
}()

// getHostname ports TTP's gethostname: the hostname from the first prompt
// one of hostnameREs finds, with leading byte order mark characters
// stripped, or False.
func getHostname(text string) interface{} {
	for _, re := range hostnameREs {
		m := re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		h := m[1]
		// TTP strips each BOM with str.lstrip, which takes a set of
		// characters.
		for _, bom := range []string{"\u00ef\u00bb\u00bf", "\u00fe\u00ff", "\u00ff\u00fe", "\ufeff"} {
			h = strings.TrimLeft(h, bom)
		}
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
	arg := func(i int, key string) string {
		if v, ok := c.Kwarg(key); ok {
			return call.Str(v)
		}
		if i < len(c.Args) {
			return call.Str(c.Args[i])
		}
		return ""
	}
	for i, key := range [...]string{"var", "globvar"} {
		name := arg(i, key)
		store := dv
		if i == 1 {
			store = r.recordedVars
		}
		if name == "" || name == "None" || store == nil {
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
		return nil, fmt.Errorf(`TypeError: can only concatenate list (not "int") to list`)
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
func (r *Runtime) storeVarsWithName(results map[string]interface{}, dv map[string]interface{}) error {
	byPath := make(map[string][]string)
	for _, vw := range r.compiled.VarsWithName {
		for k := range vw.Vars {
			byPath[vw.Name] = append(byPath[vw.Name], k)
		}
		if _, ok := byPath[vw.Name]; !ok {
			byPath[vw.Name] = nil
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
				result[k] = copyVarValue(v)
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
		if _, err := saveCurElements(results, parts, result); err != nil {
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
