package yang

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// RFC 7951's encodings the validator accepts besides the values a parse's
// output holds (#635): an int64, uint64 or decimal64 value as a JSON
// string (6.1, G4), and a member named "<module>:<name>" (4, G5). The
// plain forms TTP output uses (numbers, bare member names) are still
// accepted.

// integerLexical reports whether s is an integer in the lexical form of
// RFC 7950 9.2.1: an optional sign and decimal digits, nothing else (no
// space, point or exponent).
func integerLexical(s string) bool {
	if s != "" && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// decimalLexical reports whether s is a decimal64 value in the lexical
// form of RFC 7950 9.3.1: an optional sign, decimal digits, and optionally
// a point and more digits.
func decimalLexical(s string) bool {
	whole, frac, point := strings.Cut(s, ".")
	if !integerLexical(whole) {
		return false
	}
	if !point {
		return true
	}
	if frac == "" {
		return false
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return false
		}
	}
	return true
}

// decimalRat is a number's exact value: an integer's, a float64's as
// Python's repr and Go's shortest formatting write it (1.1, not the
// binary fraction nearest to it), or a string's in the lexical form of
// decimal64. ok is false for anything else.
func decimalRat(value interface{}) (*big.Rat, bool) {
	if n := exactInt(value); n != nil {
		return n, true
	}
	switch val := value.(type) {
	case float64:
		r, ok := new(big.Rat).SetString(strconv.FormatFloat(val, 'f', -1, 64))
		return r, ok
	case float32:
		r, ok := new(big.Rat).SetString(strconv.FormatFloat(float64(val), 'f', -1, 32))
		return r, ok
	case string:
		if decimalLexical(val) {
			return new(big.Rat).SetString(val)
		}
	}
	return nil, false
}

// fractionDigitsOK reports whether value has at most fd digits after the
// point (RFC 7950 9.3.4): its value times 10^fd is an integer. A value
// that isn't a number is left to the type check. (Only RFC 7951 data is
// held to it: see validateConstraints.)
func fractionDigitsOK(value interface{}, fd int) bool {
	r, ok := decimalRat(value)
	if !ok {
		return true
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(fd)), nil)
	return new(big.Rat).Mul(r, new(big.Rat).SetInt(scale)).IsInt()
}

// quoteValue writes a value for a message: a string quoted, anything else
// as it is.
func quoteValue(value interface{}) string {
	switch val := value.(type) {
	case string:
		return strconv.Quote(val)
	case *big.Int:
		return val.String()
	}
	return fmt.Sprint(value)
}

// requiredMessage is the message of the missing mandatory node name under
// the data node at path: it names the node by its path from the record
// (G10), so state/type and config/type are told apart.
func (w *walker) requiredMessage(path, name string) string {
	return fmt.Sprintf("Required field '%s' is missing", w.relPath(path, name))
}

// relPath is the path of the node name under the data node at path, from
// the validated record.
func (w *walker) relPath(path, name string) string {
	rel := strings.Trim(strings.TrimPrefix(path, w.root), "/")
	if rel == "" || !strings.HasPrefix(path, w.root) {
		return name
	}
	return rel + "/" + name
}

// localNames returns data, a data node of entry, with each member that
// RFC 7951 names "<module>:<name>" named by its local name, at every depth
// (G5): the module must be the one that defines the node (an augment's,
// for a node an augment adds). Such a name is how RFC 7951 names a node of
// another module than its parent's; a node of its parent's own module
// takes the simple name, so a qualified one is an error (renamed all the
// same, so its subtree is checked). A member given under both names is an
// error, and the qualified one is dropped. A qualifier that names another
// module is left as it is: the member is no node of the schema, which
// validateFieldTypes warns about. data is copied only where a name
// changes.
func (w *walker) localNames(data map[string]interface{}, entry *yang.Entry, s scope) map[string]interface{} {
	if entry == nil || entry.Dir == nil || len(data) == 0 {
		return data
	}
	if !w.strict && s.top == "" && !hasQualifiedName(data, 0) {
		// A parse's records rarely have one: no copy, no lookups.
		return data
	}
	names := make([]string, 0, len(data))
	for k := range data {
		names = append(names, k)
	}
	sort.Strings(names)
	var out map[string]interface{}
	set := func(k string, val interface{}) {
		if out == nil {
			out = make(map[string]interface{}, len(data))
			for k2, v2 := range data {
				out[k2] = v2
			}
		}
		out[k] = val
	}
	for _, k := range names {
		val := data[k]
		name := k
		child, ok := lookupChild(entry, k)
		if ok && w.strict {
			// RFC 7951 4: a node of another module than its parent's
			// is named "<module>:<name>".
			cm, _ := entryModule(child)
			if pm, _ := entryModule(entry); cm != "" && pm != "" && cm != pm {
				w.fail(s, k, fmt.Sprintf("Field '%s' is a node of module %s, not of its parent's module %s: RFC 7951 names it '%s:%s'", k, cm, pm, cm, k)+s.inItem())
			}
		}
		if mod, local, qualified := strings.Cut(k, ":"); !ok && qualified && mod != "" && local != "" {
			if c, found := lookupChild(entry, local); found {
				if cm, _ := entryModule(c); cm == mod {
					if pm, _ := entryModule(entry); pm == mod {
						w.fail(s, k, fmt.Sprintf("Field '%s' is a node of its parent's module %s: RFC 7951 gives it the simple name '%s'", k, mod, local)+s.inItem())
					}
					if _, dup := data[local]; dup {
						w.fail(s, local, fmt.Sprintf("Field '%s' is given twice, as '%s' and '%s'", local, local, k)+s.inItem())
						set(k, nil)
						delete(out, k)
						continue
					}
					name, child, ok = local, c, true
				}
			}
		}
		nv := val
		if ok && child.Dir != nil {
			switch x := val.(type) {
			case map[string]interface{}:
				if m := w.localNames(x, child, s.child(name, s.index)); !sameMap(m, x) {
					nv = m
				}
			case []interface{}:
				var items []interface{}
				for i, it := range x {
					m, isMap := it.(map[string]interface{})
					if !isMap {
						continue
					}
					if lm := w.localNames(m, child, s.child(name, i)); !sameMap(lm, m) {
						if items == nil {
							items = append([]interface{}(nil), x...)
						}
						items[i] = lm
					}
				}
				if items != nil {
					nv = items
				}
			}
		}
		if name != k {
			set(k, nil)
			delete(out, k)
			set(name, nv)
		} else if !sameValue(nv, val) {
			set(name, nv)
		}
	}
	if out == nil {
		return data
	}
	return out
}

// hasQualifiedName reports whether a member name at any depth of v holds
// a colon.
func hasQualifiedName(v interface{}, depth int) bool {
	if depth > 256 {
		return true
	}
	switch x := v.(type) {
	case map[string]interface{}:
		for k, val := range x {
			if strings.IndexByte(k, ':') >= 0 || hasQualifiedName(val, depth+1) {
				return true
			}
		}
	case []interface{}:
		for _, val := range x {
			if hasQualifiedName(val, depth+1) {
				return true
			}
		}
	}
	return false
}

// sameMap reports whether a and b are the same map (not a copy).
func sameMap(a, b map[string]interface{}) bool {
	return dataIdentity(a) == dataIdentity(b)
}

// sameValue reports whether localNames left a member's value as it was.
func sameValue(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		return ok && sameMap(x, y)
	case []interface{}:
		y, ok := b.([]interface{})
		return ok && len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
	}
	return true
}

// checkEncoding checks, for RecordOptions.RFC7951, that value, of the
// field name whose schema node is e, is encoded as RFC 7951 says, and
// fails the field when it isn't (its value isn't checked further then).
func (w *walker) checkEncoding(name string, value interface{}, e *yang.Entry, s scope) bool {
	fail := func(msg string) bool {
		w.fail(s, name, fmt.Sprintf("Field '%s' %s (RFC 7951)", name, msg)+s.inItem())
		return false
	}
	arr, isArr := value.([]interface{})
	_, isObj := value.(map[string]interface{})
	switch {
	case e.IsList():
		if !isArr {
			return fail("is a list, whose value is a JSON array of objects")
		}
		for i, it := range arr {
			if _, ok := it.(map[string]interface{}); !ok {
				return fail(fmt.Sprintf("is a list, whose entries are JSON objects, but entry [%d] isn't", i))
			}
		}
	case e.Dir != nil:
		if !isObj {
			return fail("is a container, whose value is a JSON object")
		}
	case e.Type == nil:
	case e.ListAttr != nil:
		if !isArr {
			return fail("is a leaf-list, whose value is a JSON array")
		}
		typ, _ := w.v.effectiveType(e)
		for i, it := range arr {
			if msg := scalarEncoding(w.v, it, typ, e); msg != "" {
				return fail(fmt.Sprintf("element [%d] %s", i, msg))
			}
		}
	default:
		typ, _ := w.v.effectiveType(e)
		if typ.Kind == yang.Yempty {
			if !isArr || len(arr) != 1 || arr[0] != nil {
				return fail("is of type empty, whose value is [null]")
			}
			return true
		}
		if isArr || isObj {
			return fail("is a leaf, whose value is no JSON array or object")
		}
		if msg := scalarEncoding(w.v, value, typ, e); msg != "" {
			return fail(msg)
		}
	}
	return true
}

// scalarEncoding says why value, of type t, isn't encoded as RFC 7951 6.1
// says: a JSON number for an int64, uint64 or decimal64 value (of a union
// member when no member of another numeric type takes it), which RFC 7951
// writes as a string. It is "" when it is.
func scalarEncoding(v *Validator, value interface{}, t *yang.YangType, e *yang.Entry) string {
	if _, ok := decimalRat(value); !ok {
		return ""
	}
	if _, isString := value.(string); isString {
		return ""
	}
	wide, narrow := false, false
	var walk func(t *yang.YangType)
	walk = func(t *yang.YangType) {
		switch t.Kind {
		case yang.Yint64, yang.Yuint64, yang.Ydecimal64:
			wide = true
		case yang.Yunion:
			for _, m := range t.Type {
				if m.Kind == yang.Yunion {
					walk(m)
					continue
				}
				switch m.Kind {
				case yang.Yint64, yang.Yuint64, yang.Ydecimal64:
					wide = true
				default:
					if v.valueOfType(value, m, e, true) {
						narrow = true
					}
				}
			}
		}
	}
	walk(t)
	if wide && !narrow {
		return fmt.Sprintf("has the JSON number %s, but RFC 7951 writes a 64-bit or decimal64 value as a string", quoteValue(value))
	}
	return ""
}
