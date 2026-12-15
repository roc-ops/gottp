package match

import (
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/variable"
)

// lookupArgs are the arguments of rlookup and gpvlookup as Python reads
// the call; the runtime passes them in kwargs["_lookup_args"].
type lookupArgs struct {
	name                         string
	addField, record, multimatch interface{}
}

// lookupCallArgs returns the arguments of rlookup or gpvlookup: the
// runtime's (kwargs["_lookup_args"], a map of parameter to Python value)
// or else args, read as text.
func lookupCallArgs(args []string, kwargs map[string]interface{}) (lookupArgs, bool) {
	out := lookupArgs{addField: false, record: false, multimatch: false}
	if m, ok := kwargs["_lookup_args"].(map[string]interface{}); ok {
		name, isStr := m["name"].(string)
		if !isStr {
			return out, false
		}
		out.name = name
		for k, dst := range map[string]*interface{}{"add_field": &out.addField, "record": &out.record, "multimatch": &out.multimatch} {
			if v, given := m[k]; given {
				*dst = v
			}
		}
		return out, true
	}
	if len(args) == 0 {
		return out, false
	}
	out.name = args[0]
	if len(args) > 1 {
		out.addField = args[1]
	}
	return out, true
}

// recordKey is the variable gpvlookup's record saves its keys under: the
// value as a key string (pyKeyString, so True is "true" and None "null"),
// and none when record is False.
func recordKey(record interface{}) (string, bool) {
	if isFalse(record) {
		return "", false
	}
	return pyKeyString(record), true
}

// LookupRecordName returns the variable a gpvlookup call c saves the keys
// it finds under, as the runtime binds the call (BoundArgs) and gpvlookup
// keys it (recordKey); false when c saves none, or Python's binding
// rejects it, so that it never runs.
func LookupRecordName(c *call.Call) (string, bool) {
	bound := BoundArgs(c)
	if bound == nil {
		return "", false
	}
	return recordKey(bound["record"])
}

// isFalse is Python's v is False.
func isFalse(v interface{}) bool {
	b, ok := v.(bool)
	return ok && !b
}

// lookupTable returns the dict a dotted lookup name leads to (see
// LookupTableKeysAt), and its keys in the order the lookup wrote them;
// ordered is false when gottp doesn't know that order (the keys are then
// sorted).
func lookupTable(name string, kwargs map[string]interface{}) (table map[string]interface{}, keys []string, ordered, ok bool) {
	tables, _ := kwargs["_lookup_tables"].(map[string]map[string]interface{})
	table, _, path, ok := LookupTableKeysAt(tables, nil, name)
	if !ok {
		return nil, nil, false, false
	}
	parts := strings.Split(name, ".")
	if _, byFirst := tables[strings.TrimSpace(parts[0])]; byFirst && len(path) == 0 {
		// The lookup's own top level (#370).
		if tops, isMap := kwargs["_lookup_top_orders"].(map[string][]string); isMap {
			if written := tops[strings.TrimSpace(parts[0])]; len(written) == len(table) {
				return table, written, true, true
			}
		}
	}
	if orders, isMap := kwargs["_lookup_orders"].(map[string]variable.VarsOrder); isMap && len(path) > 0 {
		sub := make([]interface{}, len(path)-1)
		for i, p := range path[1:] {
			sub[i] = p
		}
		if written, known := orders[strings.TrimSpace(parts[0])].Var(path[0]).Keys(sub); known && len(written) == len(table) {
			return table, written, true, true
		}
	}
	keys = make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return table, keys, len(keys) < 2, true
}

// errLookupOrder is the error for a result that depends on the order of a
// lookup table's keys, which gottp doesn't know for that table.
func errLookupOrder(fn, name string) error {
	return fmt.Errorf("%s(%q): more than one key of the table matches, and Python TTP takes them in the order the table is written, which gottp doesn't know for this table (it knows it for a table written in a <lookup> tag or added with AddLookup, but not for a yaml mapping with a << merge key or a key that isn't a string, a table given in ParseOptions.Lookups, or one in a template saved by a gottp before v0.3): %w", fn, name, ErrNotPorted)
}

// rlookup is TTP's rlookup(data, name, add_field=False)
// (ttp/match/lookup.py, #328): the value of the first key of the table
// name that is in the value (key in data, a substring of a string),
// which replaces the value, or with add_field is added as that field. A
// key whose value is None counts as no match, as does a name that leads
// to no dict.
func rlookup(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	la, ok := lookupCallArgs(args, kwargs)
	if !ok {
		return value, nil
	}
	table, keys, ordered, ok := lookupTable(la.name, kwargs)
	if !ok {
		return value, nil
	}
	var found interface{}
	matched := false
	for _, k := range keys {
		in, err := pyIn(k, value)
		if err != nil {
			return nil, err
		}
		if !in {
			continue
		}
		if !matched {
			matched, found = true, table[k]
			if ordered {
				break
			}
			continue
		}
		// gottp doesn't know which key the table writes first.
		if !pyEqual(table[k], found) {
			return nil, errLookupOrder("rlookup", la.name)
		}
	}
	if found == nil {
		return value, nil
	}
	found = sharedCopy(kwargs, found)
	if !isFalse(la.addField) {
		if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
			matchData[pyKeyString(la.addField)] = found
		}
		return value, nil
	}
	return found, nil
}

// gpvlookup is TTP's gpvlookup(data, name, add_field=False, record=False,
// multimatch=False) (ttp/match/lookup.py, #328): the table name maps keys
// to glob patterns (fnmatch); the result is the list of the first key
// with a pattern matching the value or, with multimatch=True, of every key
// once per matching pattern. A non-empty result replaces the value, or
// with add_field is added as that field; record saves it (even empty) in
// that template variable.
func gpvlookup(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	la, ok := lookupCallArgs(args, kwargs)
	if !ok {
		return value, nil
	}
	table, keys, ordered, ok := lookupTable(la.name, kwargs)
	if !ok {
		return value, nil
	}
	multi, isBool := la.multimatch.(bool)
	all := isBool && multi
	none := !isFalse(la.multimatch) && !all // neither branch runs in TTP
	found := []interface{}{}
	matched := 0
	if !none {
		for _, k := range keys {
			patterns, err := iterPatterns(table[k])
			if err != nil {
				return nil, err
			}
			hits := 0
			for _, p := range patterns {
				ok, err := fnmatch(value, p)
				if err != nil {
					return nil, err
				}
				if ok {
					hits++
					if !all {
						break
					}
				}
			}
			if hits == 0 {
				continue
			}
			matched++
			for i := 0; i < hits; i++ {
				found = append(found, k)
			}
			if !all && ordered {
				break
			}
		}
		if matched > 1 && !ordered {
			return nil, errLookupOrder("gpvlookup", la.name)
		}
		if !all && len(found) > 1 {
			found = found[:1]
		}
	}
	if name, ok := recordKey(la.record); ok {
		for _, key := range []string{"_datum_vars", "_recorded_vars"} {
			if m, ok := kwargs[key].(map[string]interface{}); ok && m != nil {
				m[name] = append([]interface{}(nil), found...)
			}
		}
	}
	if len(found) == 0 {
		return value, nil
	}
	if !isFalse(la.addField) {
		if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
			matchData[pyKeyString(la.addField)] = found
		}
		return value, nil
	}
	return found, nil
}

// iterPatterns is Python's for pattern in patterns of a table value: a
// list's items, a string's characters, a dict's keys (sorted: gottp's
// dicts don't keep the order, which doesn't change which keys match).
func iterPatterns(v interface{}) ([]interface{}, error) {
	switch x := v.(type) {
	case []interface{}:
		return x, nil
	case string:
		out := make([]interface{}, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	case map[string]interface{}:
		out := make([]interface{}, 0, len(x))
		for k := range x {
			out = append(out, k)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].(string) < out[j].(string) })
		return out, nil
	}
	return nil, pymethod.Raise("TypeError", "'%s' object is not iterable", pymethod.TypeName(v))
}

// fnmatch is Python's fnmatch.fnmatch(name, pat) on POSIX: the whole name
// matches the shell pattern pat (* any text, ? one character, [seq] and
// [!seq] a character class; a [ without its ] is literal).
func fnmatch(name, pat interface{}) (bool, error) {
	n, ok := name.(string)
	if !ok {
		return false, pymethod.Raise("TypeError", "expected str, bytes or os.PathLike object, not %s", pymethod.TypeName(name))
	}
	p, ok := pat.(string)
	if !ok {
		return false, pymethod.Raise("TypeError", "expected str, bytes or os.PathLike object, not %s", pymethod.TypeName(pat))
	}
	return globMatch([]rune(p), []rune(n)), nil
}

func globMatch(p, s []rune) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if len(p) == 0 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if globMatch(p, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			p, s = p[1:], s[1:]
		case '[':
			match, rest, ok := globClass(p, s)
			if !ok {
				// No closing ]: a literal [.
				if len(s) == 0 || s[0] != '[' {
					return false
				}
				p, s = p[1:], s[1:]
				continue
			}
			if !match {
				return false
			}
			p, s = rest, s[1:]
		default:
			if len(s) == 0 || s[0] != p[0] {
				return false
			}
			p, s = p[1:], s[1:]
		}
	}
	return len(s) == 0
}

// globClass matches s[0] against the class p starts with; rest is the
// pattern after it; ok is false when the class has no closing ].
func globClass(p, s []rune) (match bool, rest []rune, ok bool) {
	j := 1
	negate := j < len(p) && p[j] == '!'
	if negate {
		j++
	}
	start := j
	if j < len(p) && p[j] == ']' {
		j++
	}
	for j < len(p) && p[j] != ']' {
		j++
	}
	if j >= len(p) {
		return false, nil, false
	}
	set := p[start:j]
	rest = p[j+1:]
	if len(s) == 0 {
		return false, rest, true
	}
	if len(set) == 0 {
		// [] never matches; [!] matches any character.
		return negate, rest, true
	}
	c := s[0]
	in := false
	for i := 0; i < len(set); i++ {
		if i+2 < len(set) && set[i+1] == '-' {
			if set[i] <= c && c <= set[i+2] {
				in = true
			}
			i += 2
			continue
		}
		if set[i] == c {
			in = true
		}
	}
	return in != negate, rest, true
}

// LookupArgError is the Python exception TTP's lookup, rlookup or
// gpvlookup (name) raises before reading its table, or nil. bound is the
// call's arguments bound to the function's parameters (BoundArgs), as
// written, and value the match's value:
//
//   - the table name is split on "." (name.split), which raises
//     AttributeError for a name that isn't a string: rlookup and gpvlookup
//     always split their name, lookup the first of name, template and
//     group that is true (lookup(0) returns the value);
//   - lookup then indexes its table with the value, which raises TypeError
//     for a list or a dict (to_list | lookup("t")).
func LookupArgError(name string, bound map[string]interface{}, value interface{}) error {
	if bound == nil {
		return nil
	}
	var table interface{}
	switch name {
	case "lookup":
		found := false
		for _, p := range [...]string{"name", "template", "group"} {
			if pyTruthy(bound[p]) {
				table, found = bound[p], true
				break
			}
		}
		if !found {
			return nil
		}
	case "rlookup", "gpvlookup":
		table = bound["name"]
	default:
		return nil
	}
	if _, ok := table.(string); !ok {
		return noAttr(table, "split")
	}
	if name == "lookup" && unhashable(value) {
		return unhashableError(value)
	}
	return nil
}

// pyTruthy is Python's bool(v) for the values a call's arguments hold.
func pyTruthy(v interface{}) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	case []interface{}:
		return len(t) > 0
	case map[string]interface{}:
		return len(t) > 0
	}
	return true
}
