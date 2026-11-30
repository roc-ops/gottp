package match

import (
	"errors"
	"fmt"
	"math/big"
	"math/bits"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/keyorder"
	"github.com/roc-ops/gottp/internal/pyipaddr"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// Env holds what TTP's built-in match functions read besides the value
// and their arguments: the datum's template variables (TTP's
// _ttp_["vars"]) and the parse-wide recorded ones (_ttp_["global_vars"]).
type Env struct {
	Vars, Global map[string]interface{}
	// Keys gives a dict's keys in the order Python TTP's dict has them,
	// for the functions that write one as text (to_str, sformat; #414);
	// nil means sorted.
	Keys keyorder.KeysFunc
}

// templateValue is _ttp_["vars"].get(name, name) after
// _ttp_["global_vars"].get(name, name), as append and prepend read their
// argument; ok is false for a name neither holds.
func (e Env) templateValue(name string) (interface{}, bool) {
	if v, ok := e.Vars[name]; ok {
		return v, true
	}
	v, ok := e.Global[name]
	return v, ok
}

// PyCall runs TTP's built-in match function name the way Python runs it
// for a value or arguments that aren't strings (#326): an int after
// to_int, a list after to_list, an ipaddress object after to_ip or to_net
// (#324), a None or int argument. args are the bound call's positional
// arguments as Python values, a template variable's value in place of a
// string that names one where TTP reads it (get_arg_from_vars). handled is
// false when the value and the arguments are strings and the function
// isn't one PyCall ports entirely: the caller then runs the registry's
// function on the arguments' text. A filter's result is a
// *ConditionResult; err is the Python exception TTP's function raises,
// which fails TTP's parse.
func PyCall(name string, value interface{}, args []interface{}, env Env) (result interface{}, handled bool, err error) {
	switch name {
	case "to_ip":
		v, err := pyToIP(value, args)
		if err != nil {
			return nil, true, err
		}
		return v, true, nil
	case "is_ip":
		if ip, ok := value.(pyipaddr.Value); ok {
			// gottp reads an ipaddress object as its text, which is an
			// address (TTP's to_ip raises on the object, so its is_ip
			// drops the match).
			value = ip.String()
		}
		_, err := pyToIP(value, args)
		return &ConditionResult{Value: value, Condition: err == nil}, true, nil
	case "to_net":
		v, err := pyToNet(value, args)
		if err != nil {
			return nil, true, err
		}
		return v, true, nil
	case "cidr_match":
		return pyCidrMatch(value, args, env)
	case "ip_info":
		v, err := pyIPInfo(value, args)
		return v, true, err
	case "to_str":
		return pymethod.StrOrdered(value, env.Keys), true, nil
	case "to_list":
		return []interface{}{value}, true, nil
	case "to_cidr":
		return pyToCIDR(value), true, nil
	case "item":
		if len(args) == 0 {
			return nil, false, nil
		}
		v, err := pyItem(value, args[0])
		return v, true, err
	case "to_int":
		if ip, ok := value.(pyipaddr.Value); ok {
			return pyIPInt(ip)
		}
		return nil, false, nil
	case "to_float":
		if _, ok := value.(pyipaddr.Value); ok {
			// float() of an ipaddress object raises TypeError, which
			// to_float catches.
			return value, true, nil
		}
		return nil, false, nil
	case "greaterthan", "lessthan":
		if _, ok := value.(pyipaddr.Value); ok {
			// data.strip() raises on the object before the argument is
			// read. The registry's function would get the object's text
			// and drop the match instead.
			return nil, true, noAttr(value, "strip")
		}
		return nil, false, nil
	case "append", "prepend":
		return pyAppend(name, value, args, env)
	case "unrange":
		return pyUnrange(value, args)
	case "sformat":
		if len(args) == 0 {
			return nil, false, nil
		}
		return pySformat(value, args[0], env.Keys)
	case "mac_eui":
		if _, ok := value.(string); !ok {
			v, err := macEUI(pymethod.Str(value), nil, nil)
			if err == nil && v == pymethod.Str(value) {
				v = value
			}
			return v, true, err
		}
		return nil, false, nil
	}

	_, isStr := value.(string)
	if isStr && allStrings(args) {
		return nil, false, nil
	}
	switch name {
	case "exclude":
		if len(args) == 0 {
			return nil, false, nil
		}
		in, err := pyIn(args[0], value)
		if err != nil {
			return nil, true, err
		}
		return &ConditionResult{Value: value, Condition: !in}, true, nil
	case "contains":
		for _, p := range args {
			in, err := pyIn(p, value)
			if err != nil {
				return nil, true, err
			}
			if in {
				return &ConditionResult{Value: value, Condition: true}, true, nil
			}
		}
		return &ConditionResult{Value: value, Condition: false}, true, nil
	case "contains_re", "exclude_re":
		if len(args) == 0 {
			return nil, false, nil
		}
		if _, ok := args[0].(string); !ok {
			return nil, true, pymethod.Raise("TypeError", "first argument must be string or compiled pattern")
		}
		if err := reString(value); err != nil {
			return nil, true, err
		}
		return nil, false, nil
	case "startswith_re", "endswith_re", "notstartswith_re", "notendswith_re", "uptimeparse":
		// "^{}".format(pattern) makes any pattern a string; re.search
		// then needs a string value.
		if err := reString(value); err != nil {
			return nil, true, err
		}
		return nil, false, nil
	case "equal", "notequal":
		if len(args) == 0 {
			return nil, false, nil
		}
		eq := pyEqual(value, args[0])
		if name == "notequal" {
			eq = !eq
		}
		return &ConditionResult{Value: value, Condition: eq}, true, nil
	case "isdigit", "notdigit":
		if !isStr {
			return nil, true, noAttr(value, "strip")
		}
		return nil, false, nil
	case "join":
		if _, isList := value.([]interface{}); !isList {
			// join returns any other value as it is.
			return value, true, nil
		}
		if len(args) > 0 {
			if _, ok := args[0].(string); !ok {
				return nil, true, noAttr(args[0], "join")
			}
		}
		return nil, false, nil
	case "replaceall":
		return pyReplaceall(value, args, env)
	case "truncate":
		if !isStr {
			return nil, true, noAttr(value, "split")
		}
		return nil, false, nil
	case "resub":
		return pyResub(value, args, env)
	case "resuball":
		return pyResuball(value, args, env)
	case "record":
		if len(args) > 0 && unhashable(args[0]) {
			return nil, true, unhashableError(args[0])
		}
		return nil, false, nil
	}
	return nil, false, nil
}

func allStrings(args []interface{}) bool {
	for _, a := range args {
		if _, ok := a.(string); !ok {
			return false
		}
	}
	return true
}

// noAttr is Python's AttributeError for v's missing attribute name.
func noAttr(v interface{}, name string) error {
	return pymethod.Raise("AttributeError", "'%s' object has no attribute '%s'", pymethod.TypeName(v), name)
}

func unhashable(v interface{}) bool {
	switch v.(type) {
	case []interface{}, map[string]interface{}:
		return true
	}
	return false
}

func unhashableError(v interface{}) error {
	return pymethod.Raise("TypeError", "unhashable type: '%s'", pymethod.TypeName(v))
}

// reString is the TypeError re.search, re.match and re.sub raise for a
// value that isn't a string.
func reString(value interface{}) error {
	if _, ok := value.(string); ok {
		return nil
	}
	return pymethod.Raise("TypeError", "expected string or bytes-like object, got '%s'", pymethod.TypeName(value))
}

// replString is the TypeError re.sub raises for a replacement that isn't
// a string.
func replString(repl interface{}) error {
	if _, ok := repl.(string); ok {
		return nil
	}
	return pymethod.Raise("TypeError", "decoding to str: need a bytes-like object, %s found", pymethod.TypeName(repl))
}

// patternString is the TypeError re.compile raises for a pattern that
// isn't a string.
func patternString(p interface{}) error {
	if _, ok := p.(string); ok {
		return nil
	}
	return pymethod.Raise("TypeError", "first argument must be string or compiled pattern")
}

// pyIn is Python's item in container.
func pyIn(item, container interface{}) (bool, error) {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			return false, pymethod.Raise("TypeError", "'in <string>' requires string as left operand, not %s", pymethod.TypeName(item))
		}
		return strings.Contains(c, s), nil
	case []interface{}:
		for _, x := range c {
			if pyEqual(item, x) {
				return true, nil
			}
		}
		return false, nil
	case map[string]interface{}:
		if unhashable(item) {
			return false, unhashableError(item)
		}
		s, ok := item.(string)
		if !ok {
			return false, nil
		}
		_, in := c[s]
		return in, nil
	case pyipaddr.Network:
		switch x := item.(type) {
		case pyipaddr.Address:
			return c.Contains(x), nil
		case pyipaddr.Interface:
			return c.Contains(x.Address), nil
		case pyipaddr.Network:
			return false, nil
		}
		return false, pymethod.Raise("AttributeError", "'%s' object has no attribute '_version'", pymethod.TypeName(item))
	}
	return false, pymethod.Raise("TypeError", "argument of type '%s' is not iterable", pymethod.TypeName(container))
}

// pyEqual is Python's a == b (call.Equal), with an ipaddress object
// compared as its text with a string: gottp's extension, as gottp's to_ip
// value was text before #324 (Python's object never equals a string, so
// TTP's equal drops the match).
func pyEqual(a, b interface{}) bool {
	if ip, ok := a.(pyipaddr.Value); ok {
		if s, ok := b.(string); ok {
			return ip.String() == s
		}
	}
	return call.Equal(a, b)
}

// pyIPInt is int() of an ipaddress object: an address's or interface's
// integer; a network has none (TypeError, which to_int doesn't catch).
func pyIPInt(v pyipaddr.Value) (interface{}, bool, error) {
	switch x := v.(type) {
	case pyipaddr.Address:
		return x.Int(), true, nil
	case pyipaddr.Interface:
		return x.Int(), true, nil
	}
	return nil, true, pymethod.Raise("TypeError", "int() argument must be a string, a bytes-like object or a real number, not '%s'", v.PyType())
}

// pyAppend is TTP's append(data, char) and prepend(data, char): char is a
// template variable's value when it names one (global_vars, then vars); a
// string gets char added, a list gets it as an item, and any other value
// is kept.
func pyAppend(name string, value interface{}, args []interface{}, env Env) (interface{}, bool, error) {
	if len(args) == 0 {
		return nil, false, nil
	}
	char := args[0]
	if unhashable(char) {
		return nil, true, unhashableError(char)
	}
	if s, ok := char.(string); ok {
		if v, ok := env.templateValue(s); ok {
			char = v
		}
	}
	switch v := value.(type) {
	case string:
		c, ok := char.(string)
		if !ok {
			if name == "append" {
				return nil, true, pymethod.Raise("TypeError", "can only concatenate str (not \"%s\") to str", pymethod.TypeName(char))
			}
			if _, isList := char.([]interface{}); isList {
				// A list variable: list + str.
				return nil, true, pymethod.Raise("TypeError", "can only concatenate list (not \"str\") to list")
			}
			return nil, true, pymethod.Raise("TypeError", "unsupported operand type(s) for +: '%s' and 'str'", pymethod.TypeName(char))
		}
		if name == "append" {
			return v + c, true, nil
		}
		return c + v, true, nil
	case []interface{}:
		out := make([]interface{}, 0, len(v)+1)
		if name == "prepend" {
			out = append(out, char)
		}
		out = append(out, v...)
		if name == "append" {
			out = append(out, char)
		}
		return out, true, nil
	}
	return value, true, nil
}

// pyReplaceall checks TTP's replaceall(data, *args) for arguments or a
// value that aren't strings: data.replace(old, new) needs a string value
// and string arguments, and an argument is first looked up in the
// template variables (unhashable raises).
func pyReplaceall(value interface{}, args []interface{}, env Env) (interface{}, bool, error) {
	newValue := interface{}("")
	olds := args
	if len(args) > 1 {
		newValue, olds = args[0], args[1:]
	}
	if len(olds) == 0 {
		return value, true, nil
	}
	for _, old := range olds {
		if unhashable(old) {
			return nil, true, unhashableError(old)
		}
		if s, ok := old.(string); ok {
			if v, isVar := env.Vars[s]; isVar {
				switch v.(type) {
				case []interface{}, map[string]interface{}:
					if _, isStr := value.(string); !isStr {
						return nil, true, noAttr(value, "replace")
					}
				}
				continue
			}
		}
		if _, isStr := value.(string); !isStr {
			return nil, true, noAttr(value, "replace")
		}
		if _, ok := old.(string); !ok {
			return nil, true, pymethod.Raise("TypeError", "replace() argument 1 must be str, not %s", pymethod.TypeName(old))
		}
		if _, ok := newValue.(string); !ok {
			return nil, true, pymethod.Raise("TypeError", "replace() argument 2 must be str, not %s", pymethod.TypeName(newValue))
		}
	}
	return nil, false, nil
}

// pyUnrange is TTP's unrange(data, rangechar, joinchar)
// (ttp/match/unrange.py): "8,10-13" with "-" and "," is "8,10,11,12,13".
// rangechar not in data keeps the value. An item before a rangechar that
// int() can't read raises ValueError; an item after one keeps the value
// (TTP catches that ValueError).
func pyUnrange(value interface{}, args []interface{}) (interface{}, bool, error) {
	if len(args) < 2 {
		return nil, false, nil
	}
	rangechar, joinchar := args[0], args[1]
	in, err := pyIn(rangechar, value)
	if err != nil {
		return nil, true, err
	}
	if !in {
		return value, true, nil
	}
	data, ok := value.(string)
	if !ok {
		return nil, true, noAttr(value, "split")
	}
	rc := rangechar.(string)
	if rc == "" {
		return nil, true, pymethod.Raise("ValueError", "empty separator")
	}
	split := func(s string) ([]string, error) {
		switch j := joinchar.(type) {
		case nil:
			return strings.Fields(s), nil
		case string:
			if j == "" {
				return nil, pymethod.Raise("ValueError", "empty separator")
			}
			return strings.Split(s, j), nil
		}
		return nil, pymethod.Raise("TypeError", "must be str or None, not %s", pymethod.TypeName(joinchar))
	}
	var result []string
	for _, item := range strings.Split(data, rc) {
		parts, err := split(item)
		if err != nil {
			return nil, true, err
		}
		var itemSplit []string
		for _, p := range parts {
			if p != "" {
				itemSplit = append(itemSplit, p)
			}
		}
		if len(result) == 0 {
			result = itemSplit
			continue
		}
		start, err := pymethod.Int(result[len(result)-1])
		if err != nil {
			return nil, true, err
		}
		if len(itemSplit) == 0 {
			return nil, true, pymethod.Raise("IndexError", "list index out of range")
		}
		end, err := pymethod.Int(itemSplit[0])
		if err != nil {
			// TTP logs the ValueError and returns the value.
			return value, true, nil
		}
		s, sok := start.(int)
		e, eok := end.(int)
		if !sok || !eok || e-s > maxUnrange {
			return nil, true, fmt.Errorf("unrange(%q): a range of more than %d items: %w", data, maxUnrange, ErrNotPorted)
		}
		for n := s + 1; n < e; n++ {
			result = append(result, strconv.Itoa(n))
		}
		result = append(result, itemSplit...)
	}
	j, _ := joinchar.(string)
	if joinchar == nil {
		// " ".join is not what None.join does: Python raises.
		return nil, true, noAttr(nil, "join")
	}
	return strings.Join(result, j), true, nil
}

// maxUnrange is the most items one range of unrange expands to; Python
// has no limit, but a range that large is no data's.
const maxUnrange = 1 << 20

// pyResub checks TTP's resub(data, old, new, count=1): old is looked up in
// the template variables (unhashable raises), then re.sub checks the
// pattern, the replacement and the value, in that order.
func pyResub(value interface{}, args []interface{}, env Env) (interface{}, bool, error) {
	if len(args) < 2 {
		return nil, false, nil
	}
	old := args[0]
	if unhashable(old) {
		return nil, true, unhashableError(old)
	}
	isVar := false
	if s, ok := old.(string); ok {
		_, isVar = env.Vars[s]
	}
	if !isVar {
		if err := patternString(old); err != nil {
			return nil, true, err
		}
	}
	if len(args) > 2 {
		// Pattern.sub reads count, an index, before the replacement.
		switch args[2].(type) {
		case int, int64, bool:
		default:
			return nil, true, pymethod.Raise("TypeError", "'%s' object cannot be interpreted as an integer", pymethod.TypeName(args[2]))
		}
	}
	if err := replString(args[1]); err != nil {
		return nil, true, err
	}
	if err := reString(value); err != nil {
		return nil, true, err
	}
	return nil, false, nil
}

// pyResuball checks TTP's resuball(data, *args) the same way, for each
// pattern in turn.
func pyResuball(value interface{}, args []interface{}, env Env) (interface{}, bool, error) {
	newValue := interface{}("")
	olds := args
	if len(args) > 1 {
		newValue, olds = args[0], args[1:]
	}
	for _, old := range olds {
		if unhashable(old) {
			return nil, true, unhashableError(old)
		}
		if s, ok := old.(string); ok {
			if _, isVar := env.Vars[s]; isVar {
				continue
			}
		}
		if err := patternString(old); err != nil {
			return nil, true, err
		}
		if err := replString(newValue); err != nil {
			return nil, true, err
		}
		if err := reString(value); err != nil {
			return nil, true, err
		}
	}
	if len(olds) == 0 {
		return value, true, nil
	}
	return nil, false, nil
}

// pyItem is TTP's item(data, item_index) (ttp/match/item.py): the item at
// int(item_index), the last one past the end and the first one before the
// start. A dict raises KeyError for an int key, which check_matches
// catches: the value is kept.
func pyItem(value interface{}, index interface{}) (interface{}, error) {
	n, err := pymethod.Int(index)
	if err != nil {
		return nil, err
	}
	i, ok := n.(int)
	if !ok {
		// Python compares the huge int with the length and indexes with
		// it: the first or last item, as for any index past the ends.
		if b, isBig := n.(*big.Int); isBig && b.Sign() < 0 {
			i = -1 << 62
		} else {
			i = 1 << 62
		}
	}
	var items []interface{}
	switch v := value.(type) {
	case string:
		for _, r := range v {
			items = append(items, string(r))
		}
	case []interface{}:
		items = v
	case map[string]interface{}:
		return value, nil
	default:
		return nil, pymethod.Raise("TypeError", "object of type '%s' has no len()", pymethod.TypeName(value))
	}
	last := len(items) - 1
	switch {
	case i >= 0 && i <= last:
		return items[i], nil
	case i >= 0:
		if len(items) == 0 {
			return nil, pymethod.Raise("IndexError", "%s index out of range", indexKind(value))
		}
		return items[last], nil
	case -i <= last:
		return items[len(items)+i], nil
	}
	if len(items) == 0 {
		return nil, pymethod.Raise("IndexError", "%s index out of range", indexKind(value))
	}
	return items[0], nil
}

func indexKind(v interface{}) string {
	if _, ok := v.(string); ok {
		return "string"
	}
	return "list"
}

// pyToCIDR is TTP's to_cidr (ttp/match/ip.py): the sum of the 1 bits of
// int() of each "."-separated part; a value without split() or a part
// int() can't read keeps the value (TTP catches every exception).
func pyToCIDR(value interface{}) interface{} {
	s, ok := value.(string)
	if !ok {
		return value
	}
	total := 0
	for _, part := range strings.Split(s, ".") {
		n, ok := pymethod.IntString(part)
		if !ok {
			return value
		}
		switch x := n.(type) {
		case int:
			if x < 0 {
				x = -x
			}
			total += bits.OnesCount64(uint64(x))
		case uint64:
			total += bits.OnesCount64(x)
		case *big.Int:
			for _, w := range new(big.Int).Abs(x).Bits() {
				total += bits.OnesCount64(uint64(w))
			}
		}
	}
	return total
}

// pyToIP is TTP's to_ip(data, *args) (ttp/match/ip.py): the address
// ipaddress.ip_address(data) or, for data with a "/" or a space, the
// interface ipaddress.ip_interface(data.replace(" ", "/")), so "address
// netmask" is an interface too (#92). An "ipv4" or "ipv6" argument limits
// it to that version (IPv6 text takes no space). An address that isn't
// one raises, as in TTP, which fails the parse.
func pyToIP(value interface{}, args []interface{}) (pyipaddr.Value, error) {
	has := func(s string) bool {
		for _, a := range args {
			if a == s {
				return true
			}
		}
		return false
	}
	slash, err := pyIn("/", value)
	if err != nil {
		return nil, err
	}
	// "/" in data or " " in data: the second test can't raise once the
	// first didn't.
	space := false
	if !slash && !has("ipv6") {
		space, _ = pyIn(" ", value)
	}
	data, isStr := value.(string)
	replaced := func() (string, error) {
		if !isStr {
			return "", noAttr(value, "replace")
		}
		return strings.ReplaceAll(data, " ", "/"), nil
	}
	switch {
	case has("ipv4"):
		if slash || space {
			t, err := replaced()
			if err != nil {
				return nil, err
			}
			return ipValue(pyipaddr.NewInterface(false, t))
		}
		return ipValue(pyipaddr.NewAddress(false, value))
	case has("ipv6"):
		if slash {
			return ipValue(pyipaddr.NewInterface(true, value))
		}
		return ipValue(pyipaddr.NewAddress(true, value))
	case slash || space:
		t, err := replaced()
		if err != nil {
			return nil, err
		}
		return ipValue(pyipaddr.IPInterface(t))
	}
	return ipValue(pyipaddr.IPAddress(value))
}

// ipValue converts a constructor's result and exception.
func ipValue[T pyipaddr.Value](v T, err *pyipaddr.Error) (pyipaddr.Value, error) {
	if err != nil {
		return nil, pymethod.Raise(err.Type, "%s", err.Msg)
	}
	return v, nil
}

// pyToNet is TTP's to_net(data, *args): ipaddress.ip_network(data), or
// IPv4Network or IPv6Network with an "ipv4" or "ipv6" argument (strict: a
// network with host bits set raises ValueError).
func pyToNet(value interface{}, args []interface{}) (pyipaddr.Value, error) {
	for _, a := range args {
		switch a {
		case "ipv4":
			return ipValue(pyipaddr.NewNetwork(false, value))
		case "ipv6":
			return ipValue(pyipaddr.NewNetwork(true, value))
		}
	}
	return ipValue(pyipaddr.IPNetwork(value))
}

// pyCidrMatch is TTP's cidr_match(data, prefix) (ttp/match/ip.py): prefix
// (a template variable's value when it names one) is read with to_net, and
// the match is kept when the value's network overlaps it, an address being
// a /32 or /128 network. Text to_ip can't read is kept without a check, as
// is a value that is no ipaddress object (an int after to_int). A prefix
// to_net can't read raises ValueError, which fails the parse.
func pyCidrMatch(value interface{}, args []interface{}, env Env) (interface{}, bool, error) {
	if len(args) == 0 {
		return nil, true, pymethod.Raise("TypeError", "cidr_match() missing 1 required positional argument: 'prefix'")
	}
	prefix := args[0]
	if unhashable(prefix) {
		return nil, true, unhashableError(prefix)
	}
	if s, ok := prefix.(string); ok {
		if v, ok := env.Vars[s]; ok {
			prefix = v
		}
	}
	ip, _ := value.(pyipaddr.Value)
	if s, ok := value.(string); ok {
		v, err := pyToIP(s, nil)
		if err != nil {
			return value, true, nil
		}
		ip = v
	}
	netValue, err := pyToNet(prefix, nil)
	if err != nil {
		return nil, true, err
	}
	network := netValue.(pyipaddr.Network)
	var own pyipaddr.Network
	switch x := ip.(type) {
	case pyipaddr.Interface:
		own = x.Network()
	case pyipaddr.Address:
		// An address is the interface "address/32" (or /128).
		prefix := 32
		if x.V6 {
			prefix = 128
		}
		own = pyipaddr.Interface{Address: x, Prefix: prefix}.Network()
	default:
		// A network, or no ipaddress object: check is None.
		return value, true, nil
	}
	return &ConditionResult{Value: value, Condition: own.Overlaps(network)}, true, nil
}

// pyIPInfo is TTP's ip_info(data, *args): a dict of an address's or
// interface's attributes. Text to_ip can't read (ValueError) is kept, as
// is a value that is neither (a network, an int).
func pyIPInfo(value interface{}, args []interface{}) (interface{}, error) {
	obj, ok := value.(pyipaddr.Value)
	if s, isStr := value.(string); isStr {
		v, err := pyToIP(s, args)
		if err != nil {
			if pe, ok := err.(*pymethod.Error); ok && (pe.Type == "ValueError" || pe.Type == "AddressValueError" || pe.Type == "NetmaskValueError") {
				return value, nil
			}
			return nil, err
		}
		obj, ok = v, true
	}
	if !ok {
		return value, nil
	}
	// The first exception an attribute raises fails ip_info, as in Python
	// (exploded of an IPv6 address with a scope id).
	var attrErr *pyipaddr.Error
	attr := func(v pyipaddr.Value, name string) interface{} {
		r, _, err := pyipaddr.Attr(v, name)
		if err != nil && attrErr == nil {
			attrErr = err
		}
		if ipv, isIP := r.(pyipaddr.Value); isIP {
			return ipv.String()
		}
		return r
	}
	switch x := obj.(type) {
	case pyipaddr.Interface:
		n := x.Network()
		num, _, _ := pyipaddr.Attr(n, "num_addresses")
		out := map[string]interface{}{
			"broadcast_address": attr(n, "broadcast_address"),
			"network_address":   attr(n, "network_address"),
			"num_addresses":     num,
			"hosts":             minusTwo(num),
			"prefixlen":         x.Prefix,
		}
		for _, k := range []string{"compressed", "exploded", "hostmask", "ip", "is_link_local", "is_loopback", "is_multicast", "is_private", "is_reserved", "is_unspecified", "max_prefixlen", "netmask", "network", "version", "with_hostmask", "with_netmask", "with_prefixlen"} {
			out[k] = attr(x, k)
		}
		if attrErr != nil {
			return nil, pymethod.Raise(attrErr.Type, "%s", attrErr.Msg)
		}
		return out, nil
	case pyipaddr.Address:
		out := map[string]interface{}{"ip": x.String()}
		for _, k := range []string{"compressed", "exploded", "is_link_local", "is_loopback", "is_multicast", "is_private", "is_reserved", "is_unspecified", "max_prefixlen", "version"} {
			out[k] = attr(x, k)
		}
		if attrErr != nil {
			return nil, pymethod.Raise(attrErr.Type, "%s", attrErr.Msg)
		}
		return out, nil
	}
	return value, nil
}

// ipInfoInterfaceKeys and ipInfoAddressKeys are the keys of ip_info's
// dict, in the order TTP's has them.
var (
	ipInfoInterfaceKeys = []string{"compressed", "exploded", "hostmask", "ip", "is_link_local", "is_loopback", "is_multicast", "is_private", "is_reserved", "is_unspecified", "max_prefixlen", "netmask", "network", "version", "with_hostmask", "with_netmask", "with_prefixlen", "broadcast_address", "network_address", "num_addresses", "hosts", "prefixlen"}
	ipInfoAddressKeys   = []string{"ip", "compressed", "exploded", "is_link_local", "is_loopback", "is_multicast", "is_private", "is_reserved", "is_unspecified", "max_prefixlen", "version"}
)

// DictKeyOrder is the order Python TTP's match function name gives the
// keys of m, a dict it returned, or nil when it isn't known (#414).
func DictKeyOrder(name string, m map[string]interface{}) []string {
	if name != "ip_info" {
		return nil
	}
	if _, ok := m["hostmask"]; ok {
		return ipInfoInterfaceKeys
	}
	if _, ok := m["is_loopback"]; ok {
		return ipInfoAddressKeys
	}
	return nil
}

func minusTwo(n interface{}) interface{} {
	switch x := n.(type) {
	case int:
		return x - 2
	case *big.Int:
		return new(big.Int).Sub(x, big.NewInt(2))
	}
	return n
}

// IPText returns the text of v when it is an ipaddress object.
func IPText(v interface{}) (string, bool) {
	if ip, ok := v.(pyipaddr.Value); ok {
		return ip.String(), true
	}
	return "", false
}

// Textify returns v with each ipaddress object in it (in a list or a dict
// too) replaced by its str(): gottp keeps a match variable's ipaddress
// value as its text once the variable's functions are done (#324), the
// text TTP's json and yaml outputs print. v itself is returned when it
// holds none.
func Textify(v interface{}) interface{} {
	if !holdsIP(v) {
		return v
	}
	switch x := v.(type) {
	case pyipaddr.Value:
		return x.String()
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = Textify(item)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, item := range x {
			out[k] = Textify(item)
		}
		return out
	}
	return v
}

// holdsIP reports whether v is or holds an ipaddress object.
func holdsIP(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return false
	case pyipaddr.Value:
		return true
	case []interface{}:
		for _, item := range x {
			if holdsIP(item) {
				return true
			}
		}
	case map[string]interface{}:
		for _, item := range x {
			if holdsIP(item) {
				return true
			}
		}
	}
	return false
}

// pySformat is TTP's sformat(data, string): string.format(data), Python's
// str.format with the value as its one positional argument ({}, {0},
// {0[1]}, {:>5}, {!r}). A KeyError (a named field such as {x}) is caught
// by TTP's check_matches, which takes it for a missing match function,
// logs it and keeps the value as it was; any other exception (a format
// spec the value's type doesn't take, {1}) fails the parse. A dict is
// written with its keys in keys's order (#414).
func pySformat(value, format interface{}, keys keyorder.KeysFunc) (interface{}, bool, error) {
	f, ok := format.(string)
	if !ok {
		return nil, true, pymethod.Raise("AttributeError", "'%s' object has no attribute 'format'", pymethod.TypeName(format))
	}
	out, err := pymethod.FormatArgsOrdered(f, keys, value)
	if err != nil {
		var pe *pymethod.Error
		if errors.As(err, &pe) && pe.Type == "KeyError" {
			return value, true, nil
		}
		return nil, true, err
	}
	return out, true, nil
}
