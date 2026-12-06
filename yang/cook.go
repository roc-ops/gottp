package yang

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	goyang "github.com/openconfig/goyang/pkg/yang"
)

// cook turns a decoded RFC 7951 value v of the schema node e (nil when the
// document has a node the schema lacks) into the values gottp's validator
// checks, which are those of a parse's output:
//
//   - a JSON number is an int64, a *big.Int beyond it, or a float64;
//   - an int64 or uint64 leaf's value, a string in RFC 7951 (6.1), is the
//     integer it spells (a union's when no member of the union takes a
//     string);
//   - an empty leaf's [null] (6.9) is nil;
//   - a member named "<module>:<name>" (4), of a module of the context, is
//     named by its local name, as the validator looks it up.
func (c *Context) cook(v any, e *goyang.Entry) any {
	switch x := v.(type) {
	case json.Number:
		return number(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			name := c.localName(k)
			var child *goyang.Entry
			if e != nil {
				child = dataChild(e, name)
			}
			out[name] = c.cook(val, child)
		}
		return out
	case []any:
		if e != nil && e.Type != nil && e.Type.Kind == goyang.Yempty && len(x) == 1 && x[0] == nil {
			return nil
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = c.cook(val, e)
		}
		return out
	case string:
		if e != nil && e.Type != nil && wantsInteger(e.Type, x) {
			if n, ok := integer(x); ok {
				return n
			}
		}
	}
	return v
}

// localName is a member name without its module qualifier, when the
// qualifier is a module of the context.
func (c *Context) localName(k string) string {
	if mod, name, ok := strings.Cut(k, ":"); ok && name != "" && c.roots[mod] != nil {
		return name
	}
	return k
}

// dataChild is the data node called name under e, looking through choices
// and cases, which aren't data nodes; nil when there is none.
func dataChild(e *goyang.Entry, name string) *goyang.Entry {
	if ch, ok := e.Dir[name]; ok && !ch.IsChoice() && !ch.IsCase() {
		return ch
	}
	for _, ch := range e.Dir {
		if ch.IsChoice() || ch.IsCase() {
			if found := dataChild(ch, name); found != nil {
				return found
			}
		}
	}
	return nil
}

// wantsInteger reports whether the string s, of type t, is an integer in
// RFC 7951: t is int64 or uint64, or a union with such a member and no
// member that takes s as a string.
func wantsInteger(t *goyang.YangType, s string) bool {
	switch t.Kind {
	case goyang.Yint64, goyang.Yuint64:
		return true
	case goyang.Yunion:
		wide := false
		var walk func(ts []*goyang.YangType) bool
		walk = func(ts []*goyang.YangType) bool {
			for _, m := range ts {
				switch m.Kind {
				case goyang.Yint64, goyang.Yuint64:
					wide = true
				case goyang.Yunion:
					if !walk(m.Type) {
						return false
					}
				case goyang.Yenum:
					if m.Enum != nil && m.Enum.IsDefined(s) {
						return false
					}
				case goyang.Ybits:
					if m.Bit != nil && allBits(m.Bit, s) {
						return false
					}
				case goyang.Yint8, goyang.Yint16, goyang.Yint32, goyang.Yuint8, goyang.Yuint16, goyang.Yuint32, goyang.Ybool, goyang.Yempty:
				default:
					// string, identityref, decimal64, binary, leafref,
					// instance-identifier: a string may be a value of the
					// member as it is.
					return false
				}
			}
			return true
		}
		return walk(t.Type) && wide
	}
	return false
}

// allBits reports whether s names only bits of b.
func allBits(b *goyang.EnumType, s string) bool {
	for _, f := range strings.Fields(s) {
		if !b.IsDefined(f) {
			return false
		}
	}
	return true
}

// integer parses s as an integer, as number does a JSON number's text.
func integer(s string) (any, bool) {
	if s == "" || strings.TrimSpace(s) != s {
		return nil, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if b, ok := new(big.Int).SetString(s, 10); ok {
		return b, true
	}
	return nil, false
}

// number is a JSON number's value: an int64 when it is an integer that
// fits, a *big.Int for a larger one, else a float64.
func number(n json.Number) any {
	if !strings.ContainsAny(string(n), ".eE") {
		if v, ok := integer(string(n)); ok {
			return v
		}
	}
	if f, err := n.Float64(); err == nil {
		return f
	}
	return string(n)
}
