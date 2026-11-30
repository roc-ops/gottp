package match

import (
	"slices"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// signature is a built-in match function's Python name (for its TypeError
// messages) and its parameters after data (ttp/match/*.py). keepKwargs is
// true for a function whose gottp implementation reads its keyword
// arguments itself (count, let, copy, the lookups, dns, geoip_lookup):
// Bind then only checks the call. For any other function Bind passes a
// keyword argument for a parameter as the positional argument gottp's
// function reads.
type signature struct {
	py         string
	sig        call.Signature
	keepKwargs bool
}

func params(names ...string) call.Signature { return call.Signature{Params: names} }

var (
	noParams = call.Signature{}
	varArgs  = call.Signature{VarArgs: true}
)

// signatures are TTP 0.10.1's match functions that check_matches calls as
// func(data, *args, **kwargs). The names TTP's variable class handles
// itself (re, default, joinmatches, chain,
// ignore, _start_, _end_, _line_, _exact_, _exact_space_, _headers_,
// columns) and gottp's own functions (to, IP, notstartswith, notendswith)
// aren't bound. set is called only on a line with text to match, which
// TTP passes as the keyword argument match_line, replacing one the call
// gives.
var signatures = map[string]signature{
	"copy":             {py: "copy_func", sig: params("name"), keepKwargs: true},
	"count":            {py: "count", sig: call.Signature{Params: []string{"var", "globvar"}, Defaults: []interface{}{nil, nil}}, keepKwargs: true},
	"set":              {py: "set_func", sig: params("value", "match_line")},
	"geoip_lookup":     {py: "geoip_lookup", sig: call.Signature{Params: []string{"db_name", "add_field"}, Defaults: []interface{}{"geoip_lookup"}}, keepKwargs: true},
	"to_ip":            {py: "to_ip", sig: varArgs},
	"is_ip":            {py: "is_ip", sig: varArgs},
	"to_net":           {py: "to_net", sig: varArgs},
	"to_cidr":          {py: "to_cidr", sig: noParams},
	"ip_info":          {py: "ip_info", sig: varArgs},
	"cidr_match":       {py: "cidr_match", sig: params("prefix")},
	"item":             {py: "item", sig: params("item_index")},
	"macro":            {py: "macro", sig: params("macro_name")},
	"let":              {py: "let", sig: call.Signature{Params: []string{"name_or_value", "var_value"}, Defaults: []interface{}{"__Undefined_Var_Value__"}}, keepKwargs: true},
	"mac_eui":          {py: "mac_eui", sig: noParams},
	"raise":            {py: "raise_func", sig: call.Signature{Params: []string{"message"}, Defaults: []interface{}{""}}},
	"lookup":           {py: "lookup", sig: call.Signature{Params: []string{"name", "template", "group", "add_field"}, Defaults: []interface{}{nil, nil, nil, false}}, keepKwargs: true},
	"rlookup":          {py: "rlookup", sig: call.Signature{Params: []string{"name", "add_field"}, Defaults: []interface{}{false}}, keepKwargs: true},
	"gpvlookup":        {py: "gpvlookup", sig: call.Signature{Params: []string{"name", "add_field", "record", "multimatch"}, Defaults: []interface{}{false, false, false}}, keepKwargs: true},
	"record":           {py: "record", sig: params("record")},
	"uptimeparse":      {py: "uptimeparse", sig: call.Signature{Params: []string{"format"}, Defaults: []interface{}{"seconds"}}},
	"startswith_re":    {py: "startswith_re", sig: params("pattern")},
	"endswith_re":      {py: "endswith_re", sig: params("pattern")},
	"contains_re":      {py: "contains_re", sig: params("pattern")},
	"notstartswith_re": {py: "notstartswith_re", sig: params("pattern")},
	"notendswith_re":   {py: "notendswith_re", sig: params("pattern")},
	"exclude_re":       {py: "exclude_re", sig: params("pattern")},
	"resub":            {py: "resub", sig: call.Signature{Params: []string{"old", "new", "count"}, Defaults: []interface{}{1}}},
	"resuball":         {py: "resuball", sig: varArgs},
	"exclude":          {py: "exclude", sig: params("pattern")},
	"equal":            {py: "equal", sig: params("value")},
	"notequal":         {py: "notequal", sig: params("value")},
	"contains":         {py: "contains", sig: varArgs},
	"sformat":          {py: "sformat", sig: params("string")},
	"isdigit":          {py: "isdigit", sig: noParams},
	"notdigit":         {py: "notdigit", sig: noParams},
	"greaterthan":      {py: "greaterthan", sig: params("value")},
	"lessthan":         {py: "lessthan", sig: params("value")},
	"join":             {py: "join", sig: params("char")},
	"append":           {py: "append", sig: params("char")},
	"prepend":          {py: "prepend", sig: params("char")},
	"print":            {py: "sprint", sig: noParams},
	"replaceall":       {py: "replaceall", sig: varArgs},
	"truncate":         {py: "truncate", sig: params("truncate")},
	"unrange":          {py: "unrange", sig: params("rangechar", "joinchar")},
	"to_str":           {py: "to_str", sig: noParams},
	"to_list":          {py: "to_list", sig: noParams},
	"to_int":           {py: "to_int", sig: noParams},
	"to_float":         {py: "to_float", sig: noParams},
	"to_unicode":       {py: "to_unicode", sig: noParams},
	"void":             {py: "void", sig: noParams},
	"dns":              {py: "dns_forward", sig: call.Signature{Params: []string{"record", "timeout", "servers", "add_field"}, Defaults: []interface{}{"A", 1, nil, false}}, keepKwargs: true},
	"rdns":             {py: "dns_reverse", sig: call.Signature{Params: []string{"timeout", "servers", "add_field"}, Defaults: []interface{}{1, nil, false}}, keepKwargs: true},
}

// Binding is a match function call bound to the Python signature of the
// built-in function it names.
type Binding struct {
	// Call is the call as the built-in function takes it: a keyword
	// argument for one of its parameters is passed as that positional
	// argument (an earlier parameter left out gets its default).
	Call *call.Call
	// Err is the TypeError Python raises for the call (a missing, extra
	// or unknown argument), a *pymethod.Error; Call is nil then.
	Err error
}

// Bind binds c to the signature of TTP's built-in match function of its
// name, as Python's call func(data, *args, **kwargs) in check_matches
// does. It returns nil for a name that isn't one of TTP's match functions
// (signatures). The binding depends only on c, so it is done once, when
// the call is read; a function a parse or compile option overrides runs
// the call as written.
func Bind(c *call.Call) *Binding {
	s, ok := signatures[c.Name]
	if !ok {
		return nil
	}
	kwargs := c.Kwargs
	if c.Name == "set" {
		kwargs = append(withoutKwarg(kwargs, "match_line"), call.Kwarg{Key: "match_line", Value: ""})
	}
	if getArgFromVars[c.Name] {
		// get_arg_from_vars looks each positional argument up in a dict:
		// a list or a dict, or a tuple holding one, raises when TTP builds
		// the template. Any other tuple is hashable (equal(("a",))).
		for i, a := range c.Args {
			if kind := c.Unhashable(i); kind != "" {
				return &Binding{Err: pymethod.Raise("TypeError", "unhashable type: '%s'", kind)}
			}
			if !c.IsTuple(i) && unhashable(a) {
				return &Binding{Err: unhashableError(a)}
			}
		}
	}
	bound, extra, err := s.sig.Bind(s.py, c.Args, kwargs)
	if err != nil {
		return &Binding{Err: pymethod.Raise("TypeError", "%s", err.Error())}
	}
	if c.Name == "set" {
		// match_line is TTP's own; the call's value is set's argument.
		_, positional := bound["value"].(string)
		positional = positional && len(c.Args) > 0
		return &Binding{Call: c.WithArgs([]interface{}{bound["value"]}, nil, []bool{!positional})}
	}
	if s.keepKwargs || len(c.Kwargs) == 0 {
		return &Binding{Call: c}
	}
	// Pass each parameter up to the last one given, positionally.
	last := min(len(c.Args), len(s.sig.Params)) - 1
	kwargs = nil
	for _, kw := range c.Kwargs {
		if i := slices.Index(s.sig.Params, kw.Key); i >= 0 {
			last = max(last, i)
		} else {
			kwargs = append(kwargs, kw)
		}
	}
	// TTP reads only the positional arguments as template variables
	// (get_arg_from_vars); a keyword argument or a default is literal,
	// unless the function looks its parameter up itself (selfLookup).
	args := make([]interface{}, 0, last+1+len(extra))
	literal := make([]bool, last+1)
	for i, p := range s.sig.Params[:last+1] {
		args = append(args, bound[p])
		literal[i] = i >= len(c.Args) && selfLookup[c.Name] != p
	}
	args = append(args, extra...)
	return &Binding{Call: c.WithArgs(args, kwargs, literal)}
}

// argFromVars are the functions whose positional string arguments are
// read as template variables: TTP's get_arg_from_vars list (ttp.py), and,
// as gottp's extension, greaterthan, lessthan and the lookups' table
// names. With those, Python TTP reads the argument as text, which drops
// the match (greaterthan, lessthan) or finds no table (lookup); gottp
// kept reading a variable there, which v0.3 keeps (#327).
var argFromVars = map[string]bool{
	"contains_re": true, "startswith_re": true, "endswith_re": true, "notstartswith_re": true,
	"notendswith_re": true, "exclude_re": true, "exclude": true, "contains": true,
	"equal": true, "notequal": true, "sformat": true,
	"greaterthan": true, "lessthan": true, "lookup": true, "rlookup": true, "gpvlookup": true,
}

// BoundArgs returns c's arguments bound to the parameters of TTP's match
// function of its name, defaults filled in; nil when c isn't one of TTP's
// functions or Python's binding rejects it.
func BoundArgs(c *call.Call) map[string]interface{} {
	s, ok := signatures[c.Name]
	if !ok {
		return nil
	}
	bound, _, err := s.sig.Bind(s.py, c.Args, c.Kwargs)
	if err != nil {
		return nil
	}
	return bound
}

// getArgFromVars is TTP's get_arg_from_vars list.
var getArgFromVars = map[string]bool{
	"contains_re": true, "startswith_re": true, "endswith_re": true, "notstartswith_re": true,
	"notendswith_re": true, "exclude_re": true, "exclude": true, "contains": true,
	"equal": true, "notequal": true, "sformat": true,
}

// ArgFromVars reports whether the built-in match function name reads its
// positional string arguments as template variables (argFromVars).
func ArgFromVars(name string) bool { return argFromVars[name] }

// ArgReadAsText reports whether the built-in match function name reads a
// positional string argument as text even when it names a template
// variable, as Python TTP does, where gottp before v0.3 read the
// variable's value (#327): every built-in function but those in
// argFromVars and those that read a variable themselves (set, append,
// prepend, cidr_match, resub, resuball, replaceall) or never did (record,
// copy, let, count, macro).
func ArgReadAsText(name string) bool {
	if _, ok := signatures[name]; !ok || argFromVars[name] {
		return false
	}
	switch name {
	case "set", "append", "prepend", "cidr_match", "resub", "resuball", "replaceall", "record", "copy", "let", "count", "macro":
		return false
	}
	return true
}

// selfLookup maps the functions that look one parameter up among the
// template variables themselves (_ttp_["vars"].get(char, char)), however
// it is passed, to that parameter: append, prepend and cidr_match look up
// their only one, resub only old.
var selfLookup = map[string]string{"append": "char", "prepend": "char", "cidr_match": "prefix", "resub": "old"}

// withoutKwarg returns kwargs without the keyword argument key.
func withoutKwarg(kwargs []call.Kwarg, key string) []call.Kwarg {
	out := make([]call.Kwarg, 0, len(kwargs))
	for _, kw := range kwargs {
		if kw.Key != key {
			out = append(out, kw)
		}
	}
	return out
}
