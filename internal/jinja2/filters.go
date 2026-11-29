package jinja2

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/pymethod"
)

type filterFn func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error)

// bind binds a filter's arguments to its parameters, as Python does.
func bind(name string, params []string, defaults []interface{}, args []interface{}, kwargs []kwargValue, line int) (map[string]interface{}, error) {
	if len(args) > len(params) {
		return nil, errorf("TypeError", line, "%s() takes up to %d arguments (%d given)", name, len(params)+1, len(args)+1)
	}
	vals := map[string]interface{}{}
	for i, a := range args {
		vals[params[i]] = a
	}
	for _, k := range kwargs {
		found := false
		for _, p := range params {
			if p == k.key {
				found = true
			}
		}
		if !found {
			return nil, errorf("TypeError", line, "%s() got an unexpected keyword argument '%s'", name, k.key)
		}
		if _, dup := vals[k.key]; dup {
			return nil, errorf("TypeError", line, "%s() got multiple values for argument '%s'", name, k.key)
		}
		vals[k.key] = k.value
	}
	for i, p := range params {
		if _, ok := vals[p]; !ok {
			if i >= len(defaults) || defaults[i] == required {
				return nil, errorf("TypeError", line, "%s() missing required argument: '%s'", name, p)
			}
			vals[p] = defaults[i]
		}
	}
	return vals, nil
}

type requiredT struct{}

var required = &requiredT{}

// softStr is Jinja2's soft_str: str() of a value.
func softStr(v interface{}, line int) (string, error) { return toStr(v, line) }

var filters map[string]filterFn

// knownJinjaFilters are Jinja2 3.1's other built-in filters.
var knownJinjaFilters = setOf("attr batch e escape filesizeformat forceescape groupby pprint random safe slice striptags urlencode urlize wordwrap xmlattr")

func strMethodFilter(method string) filterFn {
	return func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
		if _, err := bind(method, nil, nil, args, kwargs, line); err != nil {
			return nil, err
		}
		str, err := softStr(v, line)
		if err != nil {
			return nil, err
		}
		return callMethod(str, method, nil, nil, line)
	}
}

func init() {
	filters = map[string]filterFn{
		"abs": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("abs", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			switch x := v.(type) {
			case float64:
				return math.Abs(x), nil
			case bool, int, *big.Int:
				b, _ := toBig(x)
				return bigOrInt(new(big.Int).Abs(b)), nil
			}
			return nil, errorf("TypeError", line, "bad operand type for abs(): '%s'", typeName(v))
		},
		"capitalize": strMethodFilter("capitalize"),
		"lower":      strMethodFilter("lower"),
		"upper":      strMethodFilter("upper"),
		"center": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("center", []string{"width"}, []interface{}{80}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			return callMethod(str, "center", []interface{}{b["width"]}, nil, line)
		},
		"length":  lengthFilter,
		"count":   lengthFilter,
		"default": defaultFilter,
		"d":       defaultFilter,
		"dictsort": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("dictsort", []string{"case_sensitive", "by", "reverse"}, []interface{}{false, "key", false}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			m, ok := v.(*dict)
			if !ok {
				if u, isU := v.(*undefined); isU {
					return nil, errorf("UndefinedError", line, "%s", u.msg)
				}
				return nil, errorf("AttributeError", line, "'%s' object has no attribute 'items'", typeName(v))
			}
			pos := 0
			switch b["by"] {
			case "key":
			case "value":
				pos = 1
			default:
				return nil, errorf("FilterArgumentError", line, "You can only sort by either \"key\" or \"value\"")
			}
			var items []interface{}
			for _, k := range m.keys {
				items = append(items, tuple{k, m.m[k]})
			}
			out, err := sortItems(items, func(it interface{}) interface{} {
				key := it.(tuple)[pos]
				if !truthy(b["case_sensitive"]) {
					key = ignoreCase(key)
				}
				return key
			}, truthy(b["reverse"]), line)
			return out, err
		},
		"first": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("first", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			if g, ok := v.(*gen); ok {
				// next(iter(seq)): one item.
				it, ok, err := g.Next(line)
				if err != nil || ok {
					return it, err
				}
				return undef("No first item, sequence was empty."), nil
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			if len(items) == 0 {
				return undef("No first item, sequence was empty."), nil
			}
			return items[0], nil
		},
		"last": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("last", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			if g, ok := v.(*gen); ok {
				return nil, errorf("TypeError", line, "'%s' object is not reversible", g.kind)
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			if len(items) == 0 {
				return undef("No last item, sequence was empty."), nil
			}
			return items[len(items)-1], nil
		},
		"float": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			// Jinja2's do_float: float(value), or default where float()
			// raises TypeError or ValueError.
			b, err := bind("float", []string{"default"}, []interface{}{0.0}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			f, ok, err := pyFloat(v, line)
			if err != nil {
				return nil, err
			}
			if ok {
				return f, nil
			}
			return b["default"], nil
		},
		"int": intFilter,
		"items": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("items", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			// do_items is a generator: it checks its value when it is
			// consumed.
			return newGen("generator", v, func() (genNext, error) {
				if _, ok := v.(*undefined); ok {
					return emptyNext, nil
				}
				m, ok := v.(*dict)
				if !ok {
					return nil, errorf("TypeError", line, "Can only get item pairs from a mapping.")
				}
				out := make([]interface{}, len(m.keys))
				for i, k := range m.keys {
					out[i] = tuple{k, m.m[k]}
				}
				return sliceNext(out), nil
			}), nil
		},
		"join": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("join", []string{"d", "attribute"}, []interface{}{"", nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			if b["attribute"] != nil {
				if items, err = mapAttribute(items, b["attribute"], nil, line); err != nil {
					return nil, err
				}
			}
			sep, err := softStr(b["d"], line)
			if err != nil {
				return nil, err
			}
			parts := make([]string, len(items))
			for i, it := range items {
				if parts[i], err = softStr(it, line); err != nil {
					return nil, err
				}
			}
			return strings.Join(parts, sep), nil
		},
		"list": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("list", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			return append([]interface{}{}, items...), nil
		},
		"map": mapFilter,
		"max": minmax("max"),
		"min": minmax("min"),
		"replace": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("replace", []string{"old", "new", "count"}, []interface{}{required, required, nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			old, err := softStr(b["old"], line)
			if err != nil {
				return nil, err
			}
			nw, err := softStr(b["new"], line)
			if err != nil {
				return nil, err
			}
			count := b["count"]
			if count == nil {
				count = -1
			}
			return callMethod(str, "replace", []interface{}{old, nw, count}, nil, line)
		},
		"reverse": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("reverse", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			if str, ok := v.(string); ok {
				r := []rune(str)
				for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
					r[i], r[j] = r[j], r[i]
				}
				return string(r), nil
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			out := make([]interface{}, len(items))
			for i, it := range items {
				out[len(items)-1-i] = it
			}
			if _, isGen := v.(*gen); isGen {
				// reversed() fails, so list(value) reversed: a list.
				return out, nil
			}
			// reversed(value), an iterator.
			return listGen(reverseKind(v), out), nil
		},
		"round": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("round", []string{"precision", "method"}, []interface{}{0, "common"}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			method := b["method"]
			if method != "common" && method != "ceil" && method != "floor" {
				return nil, errorf("FilterArgumentError", line, "method must be common, ceil or floor")
			}
			if method == "common" {
				if b["precision"] == nil {
					// round(value, None) is round(value): an int.
					return pyRoundInt(v, line)
				}
				prec, ok := toBig(b["precision"])
				if !ok {
					return nil, errorf("TypeError", line, "'%s' object cannot be interpreted as an integer", typeName(b["precision"]))
				}
				if !prec.IsInt64() {
					return nil, errorf("OverflowError", line, "Python int too large to convert to C ssize_t")
				}
				return pyRound(v, int(prec.Int64()), line)
			}
			// math.ceil(value * 10**precision) / 10**precision: ceil and
			// floor give an int, so -0.0 comes back as 0.0.
			scale, err := binop("**", 10, b["precision"], line)
			if err != nil {
				return nil, err
			}
			scaled, err := binop("*", v, scale, line)
			if err != nil {
				return nil, err
			}
			var whole interface{}
			switch x := scaled.(type) {
			case bool, int, *big.Int:
				whole = x
			case float64:
				switch {
				case math.IsNaN(x):
					return nil, errorf("ValueError", line, "cannot convert float NaN to integer")
				case math.IsInf(x, 0):
					return nil, errorf("OverflowError", line, "cannot convert float infinity to integer")
				}
				r := math.Floor(x)
				if method == "ceil" {
					r = math.Ceil(x)
				}
				bi, _ := new(big.Float).SetFloat64(r).Int(nil)
				whole = bigOrInt(bi)
			default:
				return nil, errorf("TypeError", line, "must be real number, not %s", typeName(scaled))
			}
			return binop("/", whole, scale, line)
		},
		"select":     selectFilter(false, false),
		"reject":     selectFilter(true, false),
		"selectattr": selectFilter(false, true),
		"rejectattr": selectFilter(true, true),
		"sort": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("sort", []string{"reverse", "case_sensitive", "attribute"}, []interface{}{false, false, nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			// Jinja2 sorts by make_multi_attrgetter's key, a list.
			var post func(interface{}) interface{}
			if !truthy(b["case_sensitive"]) {
				post = ignoreCase
			}
			keys := make([]interface{}, len(items))
			for i, it := range items {
				if keys[i], err = multiAttrGetter(it, b["attribute"], post, line); err != nil {
					return nil, err
				}
			}
			idx := make([]interface{}, len(items))
			for i := range items {
				idx[i] = i
			}
			sorted, err := sortItems(idx, func(it interface{}) interface{} {
				return keys[it.(int)]
			}, truthy(b["reverse"]), line)
			if err != nil {
				return nil, err
			}
			out := make([]interface{}, len(sorted))
			for i, it := range sorted {
				out[i] = items[it.(int)]
			}
			return out, nil
		},
		"string": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("string", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			return softStr(v, line)
		},
		"sum": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("sum", []string{"attribute", "start"}, []interface{}{nil, 0}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			items, err := iterate(v, line)
			if err != nil {
				return nil, err
			}
			if b["attribute"] != nil {
				if items, err = mapAttribute(items, b["attribute"], nil, line); err != nil {
					return nil, err
				}
			}
			return pySum(items, b["start"], line)
		},
		"title": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("title", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			return jinjaTitle(str)
		},
		"trim": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("trim", []string{"chars"}, []interface{}{nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			if b["chars"] == nil {
				return callMethod(str, "strip", nil, nil, line)
			}
			return callMethod(str, "strip", []interface{}{b["chars"]}, nil, line)
		},
		"truncate": truncateFilter,
		"unique": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("unique", []string{"case_sensitive", "attribute"}, []interface{}{false, nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			// sync_do_unique is a generator: it runs as it is consumed.
			return newGen("generator", v, func() (genNext, error) {
				it, err := iterNext(v, line)
				if err != nil {
					return nil, err
				}
				var seen []interface{}
				return func() (interface{}, bool, error) {
					for {
						item, ok, err := it()
						if err != nil || !ok {
							return nil, false, err
						}
						k := item
						if b["attribute"] != nil {
							if k, err = attrGetter(item, b["attribute"], nil, line); err != nil {
								return nil, false, err
							}
						}
						if !truthy(b["case_sensitive"]) {
							k = ignoreCase(k)
						}
						if t, ok := unhashable(k); ok {
							return nil, false, errorf("TypeError", line, "unhashable type: '%s'", t)
						}
						dup := false
						for _, sk := range seen {
							if equal(sk, k) {
								dup = true
								break
							}
						}
						if !dup {
							seen = append(seen, k)
							return item, true, nil
						}
					}
				}, nil
			}), nil
		},
		"wordcount": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if _, err := bind("wordcount", nil, nil, args, kwargs, line); err != nil {
				return nil, err
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			n, in := 0, false
			for _, r := range str {
				w := r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.No, r)
				if w && !in {
					n++
				}
				in = w
			}
			return n, nil
		},
		"tojson": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			b, err := bind("tojson", []string{"indent"}, []interface{}{nil}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			if b["indent"] != nil {
				return nil, errorf("unsupported", line, "tojson(indent=...)")
			}
			var sb strings.Builder
			if err := writeJSON(&sb, v, line); err != nil {
				return nil, err
			}
			out := sb.String()
			out = strings.NewReplacer("<", "\\u003c", ">", "\\u003e", "&", "\\u0026", "'", "\\u0027").Replace(out)
			return &markup{out}, nil

		},
		"indent": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			// Jinja2's do_indent, which works on a str only: s += "\n"
			// raises for the other values (a list gets the newline and
			// then has no splitlines).
			b, err := bind("indent", []string{"width", "first", "blank"}, []interface{}{4, false, false}, args, kwargs, line)
			if err != nil {
				return nil, err
			}
			var ind string
			switch w := b["width"].(type) {
			case string:
				ind = w
			case *undefined:
				return nil, errorf("UndefinedError", line, "%s", w.msg)
			case bool, int, *big.Int:
				n, _ := toBig(w)
				if !n.IsInt64() || n.Int64() > 1<<20 {
					return nil, errorf("OverflowError", line, "cannot fit 'int' into an index-sized integer")
				}
				if n.Sign() > 0 {
					ind = strings.Repeat(" ", int(n.Int64()))
				}
			default:
				return nil, errorf("TypeError", line, "can't multiply sequence by non-int of type '%s'", typeName(w))
			}
			str, ok := v.(string)
			if !ok {
				switch x := v.(type) {
				case *undefined:
					return nil, errorf("UndefinedError", line, "%s", x.msg)
				case []interface{}:
					return nil, errorf("AttributeError", line, "'list' object has no attribute 'splitlines'")
				}
				return nil, errorf("TypeError", line, "unsupported operand type(s) for +=: '%s' and 'str'", typeName(v))
			}
			lines, err := callMethod(str+"\n", "splitlines", nil, nil, line)
			if err != nil {
				return nil, err
			}
			ls := lines.([]interface{})
			var rv string
			if truthy(b["blank"]) {
				parts := make([]string, len(ls))
				for i, l := range ls {
					parts[i] = l.(string)
				}
				rv = strings.Join(parts, "\n"+ind)
			} else {
				rv = ls[0].(string)
				if len(ls) > 1 {
					parts := make([]string, len(ls)-1)
					for i, l := range ls[1:] {
						if l.(string) != "" {
							parts[i] = ind + l.(string)
						}
					}
					rv += "\n" + strings.Join(parts, "\n")
				}
			}
			if truthy(b["first"]) {
				rv = ind + rv
			}
			return rv, nil
		},
		"format": func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if len(args) > 0 && len(kwargs) > 0 {
				return nil, errorf("FilterArgumentError", line, "can't handle positional and keyword arguments at the same time")
			}
			str, err := softStr(v, line)
			if err != nil {
				return nil, err
			}
			if len(kwargs) > 0 {
				m := newDict(len(kwargs))
				for _, k := range kwargs {
					m.set(k.key, k.value)
				}
				return percentFormat(str, m, line)

			}
			return percentFormat(str, tuple(args), line)
		},
	}
}

func lengthFilter(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	if _, err := bind("length", nil, nil, args, kwargs, line); err != nil {
		return nil, err
	}
	return pyLen(v, line)
}

func defaultFilter(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	b, err := bind("default", []string{"default_value", "boolean"}, []interface{}{"", false}, args, kwargs, line)
	if err != nil {
		return nil, err
	}
	if _, ok := v.(*undefined); ok || (truthy(b["boolean"]) && !truthy(v)) {
		return b["default_value"], nil
	}
	return v, nil
}

// pyFloat is float(v): false where Python raises TypeError or
// ValueError, and an error where it raises something else (UndefinedError
// for an undefined value, OverflowError for an int too large).
func pyFloat(v interface{}, line int) (float64, bool, error) {
	switch x := v.(type) {
	case float64, bool, int, *big.Int:
		f, err := toFloatChecked(x, line)
		return f, err == nil, err
	case string:
		f, ok := parsePyFloat(x)
		return f, ok, nil
	case *undefined:
		return 0, false, errorf("UndefinedError", line, "%s", x.msg)
	}
	return 0, false, nil
}

func parsePyFloat(s string) (float64, bool) {
	s = strings.TrimFunc(s, unicode.IsSpace)
	low := strings.ToLower(strings.TrimLeft(s, "+-"))
	neg := strings.HasPrefix(s, "-")
	switch low {
	case "inf", "infinity":
		if neg {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	case "nan":
		return math.NaN(), true
	}
	if s == "" || strings.Contains(s, "__") || strings.HasPrefix(s, "_") || strings.HasSuffix(s, "_") || strings.ContainsAny(s, "xXpP") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

// parsePyInt is int(s, base) for a string; false where Python raises
// ValueError.
func parsePyInt(s string, base int) (interface{}, bool) {
	s = strings.TrimFunc(s, unicode.IsSpace)
	sign := ""
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = "-"
		}
		s = s[1:]
	}
	low := strings.ToLower(s)
	prefix := map[int]string{2: "0b", 8: "0o", 16: "0x"}
	if base == 0 {
		switch {
		case strings.HasPrefix(low, "0b"):
			base, s = 2, strings.TrimPrefix(s[2:], "_")
		case strings.HasPrefix(low, "0o"):
			base, s = 8, strings.TrimPrefix(s[2:], "_")
		case strings.HasPrefix(low, "0x"):
			base, s = 16, strings.TrimPrefix(s[2:], "_")
		default:
			base = 10
			if len(s) > 1 && strings.TrimLeft(s, "0_") != "" && s[0] == '0' {
				return nil, false
			}
		}
	} else if p, ok := prefix[base]; ok && strings.HasPrefix(low, p) {
		// After the prefix, one underscore may come first ("0x_1f").
		s = strings.TrimPrefix(s[2:], "_")
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return nil, false
	}
	digits := strings.ReplaceAll(s, "_", "")
	if base&(base-1) != 0 && len(digits) > maxStrDigits {
		// ValueError: past the limit on an int's digits.
		return nil, false
	}
	b, ok := new(big.Int).SetString(sign+digits, base)
	if !ok {
		return nil, false
	}
	return bigOrInt(b), true
}

// intFilter is Jinja2's do_int:
//
//	try:
//	    if isinstance(value, str):
//	        return int(value, base)
//	    return int(value)
//	except (TypeError, ValueError):
//	    try:
//	        return int(float(value))
//	    except (TypeError, ValueError, OverflowError):
//	        return default
func intFilter(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	b, err := bind("int", []string{"default", "base"}, []interface{}{0, 10}, args, kwargs, line)
	if err != nil {
		return nil, err
	}
	// truncFloat is int(f): false for nan (ValueError) and infinity
	// (OverflowError).
	truncFloat := func(f float64) (interface{}, bool) {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		bi, _ := new(big.Float).SetFloat64(math.Trunc(f)).Int(nil)
		return bigOrInt(bi), true
	}
	switch x := v.(type) {
	case string:
		// int(value, base) raises TypeError for a base that isn't an
		// int and ValueError for one that isn't 0 or 2 to 36; both fall
		// back to int(float(value)).
		if base, ok := toBig(b["base"]); ok && base.IsInt64() {
			if n := base.Int64(); n == 0 || (n >= 2 && n <= 36) {
				if n, ok := parsePyInt(x, int(n)); ok {
					return n, nil
				}
			}
		}
		if f, ok := parsePyFloat(x); ok {
			if n, ok := truncFloat(f); ok {
				return n, nil
			}
		}
		return b["default"], nil
	case bool, int, *big.Int:
		n, _ := toBig(x)
		return bigOrInt(n), nil
	case float64:
		if n, ok := truncFloat(x); ok {
			return n, nil
		}
		if math.IsInf(x, 0) {
			// int(inf) raises OverflowError, which the first except
			// doesn't catch.
			return nil, errorf("OverflowError", line, "cannot convert float infinity to integer")
		}
		return b["default"], nil
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", x.msg)
	}
	// int() and float() raise TypeError for the other values.
	return b["default"], nil
}

// truncateFilter is Jinja2's do_truncate, which takes s as it is (a list
// short enough comes back unchanged):
//
//	assert length >= len(end)
//	assert leeway >= 0
//	if len(s) <= length + leeway:
//	    return s
//	if killwords:
//	    return s[: length - len(end)] + end
//	return s[: length - len(end)].rsplit(" ", 1)[0] + end
func truncateFilter(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	b, err := bind("truncate", []string{"length", "killwords", "end", "leeway"}, []interface{}{255, false, "...", nil}, args, kwargs, line)
	if err != nil {
		return nil, err
	}
	length, end, leeway := b["length"], b["end"], b["leeway"]
	if leeway == nil {
		leeway = 5
	}
	endLen, err := pyLen(end, line)
	if err != nil {
		return nil, err
	}
	if ok, err := compareOp(">=", length, endLen, line); err != nil {
		return nil, err
	} else if !ok {
		lstr, _ := toStr(length, line)
		return nil, errorf("AssertionError", line, "expected length >= %d, got %s", endLen, lstr)
	}
	if ok, err := compareOp(">=", leeway, 0, line); err != nil {
		return nil, err
	} else if !ok {
		lstr, _ := toStr(leeway, line)
		return nil, errorf("AssertionError", line, "expected leeway >= 0, got %s", lstr)
	}
	n, err := pyLen(v, line)
	if err != nil {
		return nil, err
	}
	limit, err := binop("+", length, leeway, line)
	if err != nil {
		return nil, err
	}
	if ok, err := compareOp("<=", n, limit, line); err != nil {
		return nil, err
	} else if ok {
		return v, nil
	}
	str, ok := v.(string)
	if !ok {
		// s[:k] + end: a list, tuple or range slice plus a str, or a
		// dict, which can't be sliced.
		return nil, errorf("TypeError", line, "can't truncate a %s: s[:n] + end raises TypeError", typeName(v))
	}
	stop, err := binop("-", length, endLen, line)
	if err != nil {
		return nil, err
	}
	k, ok := toBig(stop)
	if !ok {
		return nil, errorf("TypeError", line, "slice indices must be integers or None or have an __index__ method")
	}
	endStr, ok := end.(string)
	if !ok {
		return nil, errorf("TypeError", line, "can only concatenate str (not \"%s\") to str", typeName(end))
	}
	r := []rune(str)
	// k >= 0 (length >= len(end)) and k < len(s) (len(s) > length + leeway).
	cut := string(r[:k.Int64()])
	if truthy(b["killwords"]) {
		return cut + endStr, nil
	}
	if i := strings.LastIndex(cut, " "); i >= 0 {
		cut = cut[:i]
	}
	return cut + endStr, nil
}

// pySum is Python 3.12's sum(items, start): ints add exactly, and once the
// total is a float, floats add with Neumaier's compensated summation and
// ints that fit a C long add as floats, as CPython's builtin sum does.
func pySum(items []interface{}, start interface{}, line int) (interface{}, error) {
	if _, ok := start.(string); ok {
		return nil, errorf("TypeError", line, "sum() can't sum strings [use ''.join(seq) instead]")
	}
	total := start
	i := 0
	for {
		if f, ok := total.(float64); ok {
			c := 0.0
			for ; i < len(items); i++ {
				switch x := items[i].(type) {
				case float64:
					t := f + x
					if math.Abs(f) >= math.Abs(x) {
						c += (f - t) + x
					} else {
						c += (x - t) + f
					}
					f = t
					continue
				case bool, int:
					n, _ := toBig(x)
					f += float64(n.Int64())
					continue
				}
				break
			}
			if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
				f += c
			}
			total = f
			if i == len(items) {
				return total, nil
			}
		}
		if i == len(items) {
			return total, nil
		}
		var err error
		if total, err = binop("+", total, items[i], line); err != nil {
			return nil, err
		}
		i++
	}
}

// ignoreCase is Jinja2's ignore_case: a string's lower().
func ignoreCase(v interface{}) interface{} {
	if s, ok := v.(string); ok {
		r, err := callMethod(s, "lower", nil, nil, 0)
		if err == nil {
			return r
		}
	}
	return v
}

// sortItems sorts items stably by key, as Python's sorted does; an
// incomparable pair is a TypeError.
func sortItems(items []interface{}, key func(interface{}) interface{}, reverse bool, line int) ([]interface{}, error) {
	out := append([]interface{}{}, items...)
	keys := make([]interface{}, len(out))
	for i, it := range out {
		keys[i] = key(it)
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	var cmpErr error
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := keys[idx[a]], keys[idx[b]]
		if reverse {
			x, y = y, x
		}
		c, err := compare(x, y, "<", line)
		if err != nil && cmpErr == nil {
			cmpErr = err
		}
		return c == -1
	})
	if cmpErr != nil {
		return nil, cmpErr
	}
	res := make([]interface{}, len(out))
	for i, j := range idx {
		res[i] = out[j]
	}
	return res, nil
}

// attributeParts is Jinja2's _prepare_attribute_parts: a string split on
// dots, with each all-digit part an int item.
func attributeParts(attribute interface{}) []interface{} {
	if attribute == nil {
		return nil
	}
	a, ok := attribute.(string)
	if !ok {
		return []interface{}{attribute}
	}
	var parts []interface{}
	for _, p := range strings.Split(a, ".") {
		if p != "" && strings.Trim(p, "0123456789") == "" {
			n, _ := new(big.Int).SetString(p, 10)
			parts = append(parts, bigOrInt(n))
		} else {
			parts = append(parts, p)
		}
	}
	return parts
}

// attrGetter is Jinja2's make_attrgetter: a dotted path of attributes or
// integer items. A part that is undefined becomes dflt when dflt isn't
// None.
func attrGetter(item interface{}, attribute interface{}, dflt interface{}, line int) (interface{}, error) {
	var err error
	for _, p := range attributeParts(attribute) {
		if item, err = getitem(item, p, line); err != nil {
			return nil, err
		}
		if _, ok := item.(*undefined); ok && dflt != nil {
			item = dflt
		}
	}
	return item, nil
}

// multiAttrGetter is Jinja2's make_multi_attrgetter, for sort: the
// attribute split on commas, each a dotted path, as a list (lists compare
// item by item, equal items first, so two undefined keys are equal).
func multiAttrGetter(item interface{}, attribute interface{}, postprocess func(interface{}) interface{}, line int) (interface{}, error) {
	split := []interface{}{attribute}
	if a, ok := attribute.(string); ok {
		split = nil
		for _, p := range strings.Split(a, ",") {
			split = append(split, p)
		}
	}
	out := make([]interface{}, len(split))
	for i, attr := range split {
		v, err := attrGetter(item, attr, nil, line)
		if err != nil {
			return nil, err
		}
		if postprocess != nil {
			v = postprocess(v)
		}
		out[i] = v
	}
	return out, nil
}

func mapAttribute(items []interface{}, attribute interface{}, dflt interface{}, line int) ([]interface{}, error) {
	out := make([]interface{}, len(items))
	for i, it := range items {
		v, err := attrGetter(it, attribute, dflt, line)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func mapFilter(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	// sync_do_map is a generator, so it runs as it is consumed: it reads
	// its arguments and iterates only a value that is true (a false one,
	// None, 0, false or "", gives nothing), and looks up the filter for
	// each item.
	g := newGen("generator", v, func() (genNext, error) {
		if !truthy(v) {
			return emptyNext, nil
		}
		var f func(it interface{}) (interface{}, error)
		attrKw := false
		for _, k := range kwargs {
			attrKw = attrKw || k.key == "attribute"
		}
		if len(args) == 0 && attrKw {
			var attr, dflt interface{}
			for _, k := range kwargs {
				switch k.key {
				case "attribute":
					attr = k.value
				case "default":
					dflt = k.value
				}
			}
			for _, k := range kwargs {
				if k.key != "attribute" && k.key != "default" {
					return nil, errorf("FilterArgumentError", line, "Unexpected keyword argument %s", reprOr(k.key))
				}
			}
			f = func(it interface{}) (interface{}, error) { return attrGetter(it, attr, dflt, line) }
		} else {
			if len(args) == 0 {
				return nil, errorf("FilterArgumentError", line, "map requires a filter argument")
			}
			f = func(it interface{}) (interface{}, error) {
				name, ok := args[0].(string)
				if !ok {
					return nil, errorf("TypeError", line, "map filter name must be a string")
				}
				fn, ok := filters[name]
				if !ok {
					if knownJinjaFilters[name] {
						return nil, errorf("unsupported", line, "the filter '%s'", name)
					}
					return nil, errorf("TemplateRuntimeError", line, "No filter named '%s'.", name)
				}
				return fn(s, it, args[1:], kwargs, line)
			}
		}
		it, err := iterNext(v, line)
		if err != nil {
			return nil, err
		}
		return func() (interface{}, bool, error) {
			item, ok, err := it()
			if err != nil || !ok {
				return nil, false, err
			}
			out, err := f(item)
			return out, err == nil, err
		}, nil
	})
	// A filter's value may be a Markup string (tojson's).
	g.markup = g.markup || (len(args) > 0 && args[0] == "tojson") || hasMarkup(args) || kwargsMarkup(kwargs)
	return g, nil
}

func kwargsMarkup(kwargs []kwargValue) bool {
	for _, k := range kwargs {
		if hasMarkup(k.value) {
			return true
		}
	}
	return false
}

func minmax(name string) filterFn {
	return func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
		b, err := bind(name, []string{"case_sensitive", "attribute"}, []interface{}{false, nil}, args, kwargs, line)
		if err != nil {
			return nil, err
		}
		items, err := iterate(v, line)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return undef("No aggregated item, sequence was empty."), nil
		}
		keys := items
		if b["attribute"] != nil {
			if keys, err = mapAttribute(items, b["attribute"], nil, line); err != nil {
				return nil, err
			}
		}
		best := 0
		key := func(i int) interface{} {
			k := keys[i]
			if !truthy(b["case_sensitive"]) {
				k = ignoreCase(k)
			}
			return k
		}
		for i := 1; i < len(items); i++ {
			c, err := compare(key(i), key(best), "<", line)
			if err != nil {
				return nil, err
			}
			if (name == "min" && c == -1) || (name == "max" && c == 1) {
				best = i
			}
		}
		return items[best], nil
	}
}

func selectFilter(reject, attr bool) filterFn {
	return func(s *scope, v interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
		// select_or_reject is a generator, so it runs as it is consumed:
		// it reads its arguments and iterates only a value that is true
		// (a false one gives nothing), and looks up the test for each
		// item.
		g := newGen("generator", v, func() (genNext, error) {
			if !truthy(v) {
				return emptyNext, nil
			}
			if len(kwargs) > 0 {
				return nil, errorf("unsupported", line, "keyword arguments to select/reject filters")
			}
			targs := args
			var attribute interface{}
			if attr {
				if len(targs) == 0 {
					return nil, errorf("FilterArgumentError", line, "Missing parameter for attribute name")
				}
				attribute, targs = targs[0], targs[1:]
			}
			check := func(v interface{}) (bool, error) { return truthy(v), nil }
			if len(targs) > 0 {
				check = func(v interface{}) (bool, error) {
					name, ok := targs[0].(string)
					if !ok {
						return false, errorf("TypeError", line, "test name must be a string")
					}
					t, ok := tests[name]
					if !ok {
						if knownJinjaTests[name] {
							return false, errorf("unsupported", line, "the test '%s'", name)
						}
						return false, errorf("TemplateRuntimeError", line, "No test named '%s'.", name)
					}
					return t(v, targs[1:], nil, line)
				}
			}
			it, err := iterNext(v, line)
			if err != nil {
				return nil, err
			}
			return func() (interface{}, bool, error) {
				for {
					item, ok, err := it()
					if err != nil || !ok {
						return nil, false, err
					}
					val := item
					if attr {
						if val, err = attrGetter(item, attribute, nil, line); err != nil {
							return nil, false, err
						}
					}
					ok, err = check(val)
					if err != nil {
						return nil, false, err
					}
					if ok != reject {
						return item, true, nil
					}
				}
			}, nil
		})
		g.markup = g.markup || hasMarkup(args)
		return g, nil
	}
}

// pyRound is Python's round(v, ndigits).
func pyRound(v interface{}, nd int, line int) (interface{}, error) {
	switch x := v.(type) {
	case bool, int, *big.Int:
		n, _ := toBig(x)
		if nd >= 0 {
			return bigOrInt(n), nil
		}
		pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-nd)), nil)
		q, r := new(big.Int).DivMod(n, pow, new(big.Int))
		switch c := new(big.Int).Lsh(r, 1).Cmp(pow); {
		case c > 0, c == 0 && q.Bit(0) == 1:
			q.Add(q, big.NewInt(1))
		}
		return bigOrInt(q.Mul(q, pow)), nil
	case float64:
		return roundFloat(x, nd, line)
	}
	return nil, errorf("TypeError", line, "type %s doesn't define __round__ method", typeName(v))
}

// pyRoundInt is Python's round(v): an int, a float rounded half to even.
func pyRoundInt(v interface{}, line int) (interface{}, error) {
	switch x := v.(type) {
	case bool, int, *big.Int:
		n, _ := toBig(x)
		return bigOrInt(n), nil
	case float64:
		switch {
		case math.IsNaN(x):
			return nil, errorf("ValueError", line, "cannot convert float NaN to integer")
		case math.IsInf(x, 0):
			return nil, errorf("OverflowError", line, "cannot convert float infinity to integer")
		}
		bi, _ := new(big.Float).SetFloat64(math.RoundToEven(x)).Int(nil)
		return bigOrInt(bi), nil
	}
	return nil, errorf("TypeError", line, "type %s doesn't define __round__ method", typeName(v))
}

// roundFloat is float.__round__(ndigits): the float's exact binary value
// rounded half to even (see internal/macro's roundFloat).
func roundFloat(x float64, n int, line int) (interface{}, error) {
	const ndMax = (53 - (-1021)) * 30103 / 100000
	const ndMin = -(1024 + 1) * 30103 / 100000
	if x == 0 || math.IsInf(x, 0) || math.IsNaN(x) || n > ndMax {
		return x, nil
	}
	if n < ndMin {
		return math.Copysign(0, x), nil
	}
	an := n
	if an < 0 {
		an = -an
	}
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(an)), nil))
	r := new(big.Rat).SetFloat64(x)
	if n >= 0 {
		r.Mul(r, scale)
	} else {
		r.Quo(r, scale)
	}
	q, m := new(big.Int).DivMod(r.Num(), r.Denom(), new(big.Int))
	switch c := new(big.Int).Lsh(m, 1).Cmp(r.Denom()); {
	case c > 0, c == 0 && q.Bit(0) == 1:
		q.Add(q, big.NewInt(1))
	}
	r.SetInt(q)
	if n >= 0 {
		r.Quo(r, scale)
	} else {
		r.Mul(r, scale)
	}
	f, _ := r.Float64()
	if math.IsInf(f, 0) {
		return nil, errorf("OverflowError", line, "rounded value too large to represent")
	}
	if f == 0 {
		f = math.Copysign(0, x)
	}
	return f, nil
}

// jinjaTitle is Jinja2's do_title: each word (split before runs of "-",
// whitespace and "({[<") gets its first character upper-cased and the rest
// lower-cased.
func jinjaTitle(s string) (interface{}, error) {
	var b strings.Builder
	sep := func(r rune) bool { return r == '-' || r == '(' || r == '{' || r == '[' || r == '<' || isPySpace(r) }
	rs := []rune(s)
	i := 0
	for i < len(rs) {
		j := i
		if sep(rs[i]) {
			for j < len(rs) && sep(rs[j]) {
				j++
			}
		} else {
			for j < len(rs) && !sep(rs[j]) {
				j++
			}
		}
		first, _ := callMethod(string(rs[i]), "upper", nil, nil, 0)
		rest, _ := callMethod(string(rs[i+1:j]), "lower", nil, nil, 0)
		b.WriteString(first.(string) + rest.(string))
		i = j
	}
	return b.String(), nil
}

// writeJSON is json.dumps(v, sort_keys=True) (ensure_ascii, default
// separators).
func writeJSON(b *strings.Builder, v interface{}, line int) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		b.WriteByte('"')
		for _, r := range x {
			switch r {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			default:
				switch {
				case r < 0x20 || (r > 0x7e && r <= 0xffff):
					fmt.Fprintf(b, `\u%04x`, r)
				case r > 0xffff:
					r -= 0x10000
					fmt.Fprintf(b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
				default:
					b.WriteRune(r)
				}
			}
		}
		b.WriteByte('"')
	case int:
		b.WriteString(pyIntStr(x))
	case *big.Int:
		str, err := intStr(x, line)
		if err != nil {
			return err
		}
		b.WriteString(str)
	case float64:
		switch {
		case math.IsNaN(x):
			b.WriteString("NaN")
		case math.IsInf(x, 1):
			b.WriteString("Infinity")
		case math.IsInf(x, -1):
			b.WriteString("-Infinity")
		default:
			b.WriteString(floatStr(x))
		}
	case []interface{}, tuple:
		items, _ := iterate(x, line)
		b.WriteByte('[')
		for i, it := range items {
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeJSON(b, it, line); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case *dict:
		b.WriteByte('{')
		for i, k := range sortedKeys(x.m) {
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeJSON(b, k, line); err != nil {
				return err
			}
			b.WriteString(": ")
			if err := writeJSON(b, x.m[k], line); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return errorf("TypeError", line, "Object of type %s is not JSON serializable", typeName(v))
	}
	return nil
}

// percentFormat is Python's printf-style str % args.
func percentFormat(format string, args interface{}, line int) (interface{}, error) {
	var list []interface{}
	var mapping map[string]interface{}
	switch a := args.(type) {
	case tuple:
		list = a
	case *dict:
		mapping = a.m
	default:
		list = []interface{}{a}
	}
	// A value that isn't a tuple is the one argument, also where it is a
	// mapping ('%s' % {} is '{}'); a %(key) conversion uses it up.
	_, isTuple := args.(tuple)
	single := true
	next := 0
	nextArg := func() (interface{}, error) {
		if !isTuple {
			if !single {
				return nil, errorf("TypeError", line, "not enough arguments for format string")
			}
			single = false
			return args, nil
		}
		if next >= len(list) {
			return nil, errorf("TypeError", line, "not enough arguments for format string")
		}
		next++
		return list[next-1], nil
	}
	var b strings.Builder
	rs := []rune(format)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '%' {
			b.WriteRune(rs[i])
			continue
		}
		i++
		if i >= len(rs) {
			return nil, errorf("ValueError", line, "incomplete format")
		}
		var arg interface{}
		haveArg := false
		if rs[i] == '(' {
			if mapping == nil {
				return nil, errorf("TypeError", line, "format requires a mapping")
			}
			depth, j := 1, i+1
			for j < len(rs) && depth > 0 {
				if rs[j] == '(' {
					depth++
				} else if rs[j] == ')' {
					depth--
				}
				j++
			}
			if depth > 0 {
				return nil, errorf("ValueError", line, "incomplete format key")
			}
			key := string(rs[i+1 : j-1])
			v, ok := mapping[key]
			if !ok {
				return nil, errorf("KeyError", line, "%s", reprOr(key))
			}
			arg, haveArg = v, true
			single = false
			i = j
		}
		flags := ""
		for i < len(rs) && strings.ContainsRune("-+ #0", rs[i]) {
			flags += string(rs[i])
			i++
		}
		width := ""
		if i < len(rs) && rs[i] == '*' {
			return nil, errorf("unsupported", line, "a * width in %%-formatting")
		}
		for i < len(rs) && rs[i] >= '0' && rs[i] <= '9' {
			width += string(rs[i])
			i++
		}
		prec := ""
		hasPrec := false
		if i < len(rs) && rs[i] == '.' {
			hasPrec = true
			i++
			if i < len(rs) && rs[i] == '*' {
				return nil, errorf("unsupported", line, "a * precision in %%-formatting")
			}
			for i < len(rs) && rs[i] >= '0' && rs[i] <= '9' {
				prec += string(rs[i])
				i++
			}
			if prec == "" {
				prec = "0"
			}
		}
		for i < len(rs) && (rs[i] == 'h' || rs[i] == 'l' || rs[i] == 'L') {
			i++
		}
		if i >= len(rs) {
			return nil, errorf("ValueError", line, "incomplete format")
		}
		conv := rs[i]
		if conv == '%' {
			b.WriteByte('%')
			continue
		}
		if !haveArg {
			v, err := nextArg()
			if err != nil {
				return nil, err
			}
			arg = v
		}
		s, err := formatOne(conv, flags, width, prec, hasPrec, arg, line)
		if err != nil {
			return nil, err
		}
		b.WriteString(s)
	}
	// Python raises only when the argument isn't a mapping: anything with
	// __getitem__ (a list, a range, an Undefined) but a tuple or a str.
	switch args.(type) {
	case []interface{}, rangeV, *undefined, *dict:
		return b.String(), nil
	}
	if (isTuple && next < len(list)) || (!isTuple && single) {
		return nil, errorf("TypeError", line, "not all arguments converted during string formatting")
	}
	return b.String(), nil
}

func formatOne(conv rune, flags, width, prec string, hasPrec bool, arg interface{}, line int) (string, error) {
	for _, n := range []string{width, prec} {
		if v, err := strconv.Atoi(n); n != "" && (err != nil || v > maxAlloc) {
			return "", errorf("MemoryError", line, "a format width or precision this large (gottp renders at most %d characters)", maxAlloc)
		}
	}
	pad := func(s string, numeric bool) string {
		w, _ := strconv.Atoi(width)
		n := utf8.RuneCountInString(s)
		if n >= w {
			return s
		}
		if strings.Contains(flags, "-") {
			return s + strings.Repeat(" ", w-n)
		}
		if numeric && strings.Contains(flags, "0") {
			sign := ""
			if s != "" && (s[0] == '-' || s[0] == '+' || s[0] == ' ') {
				sign, s = s[:1], s[1:]
			}
			return sign + strings.Repeat("0", w-n) + s
		}
		return strings.Repeat(" ", w-n) + s
	}
	sign := func(s string, neg bool) string {
		if neg {
			return s
		}
		switch {
		case strings.Contains(flags, "+"):
			return "+" + s
		case strings.Contains(flags, " "):
			return " " + s
		}
		return s
	}
	switch conv {
	case 's', 'r':
		var s string
		var err error
		if conv == 's' {
			s, err = toStr(arg, line)
		} else {
			s, err = toRepr(arg, line)
		}
		if err != nil {
			return "", err
		}
		if hasPrec {
			p, _ := strconv.Atoi(prec)
			if r := []rune(s); len(r) > p {
				s = string(r[:p])
			}
		}
		return pad(s, false), nil
	case 'd', 'i', 'u':
		var n *big.Int
		switch x := arg.(type) {
		case bool, int, *big.Int:
			n, _ = toBig(x)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return "", errorf("ValueError", line, "cannot convert float to integer")
			}
			n, _ = new(big.Float).SetFloat64(math.Trunc(x)).Int(nil)
		default:
			return "", errorf("TypeError", line, "%%%c format: a real number is required, not %s", conv, typeName(arg))
		}
		if hasPrec || strings.Contains(flags, "#") {
			return "", errorf("unsupported", line, "%%-formatting %%%c with a precision or #", conv)
		}
		s, err := intStr(new(big.Int).Abs(n), line)
		if err != nil {
			return "", err
		}
		if n.Sign() < 0 {
			s = "-" + s
		}
		return pad(sign(s, n.Sign() < 0), true), nil
	case 'x', 'X', 'o':
		n, ok := toBig(arg)
		if !ok {
			return "", errorf("TypeError", line, "%%%c format: an integer is required, not %s", conv, typeName(arg))
		}
		if hasPrec {
			return "", errorf("unsupported", line, "%%-formatting %%%c with a precision", conv)
		}
		base := map[rune]int{'x': 16, 'X': 16, 'o': 8}[conv]
		s := new(big.Int).Abs(n).Text(base)
		if conv == 'X' {
			s = strings.ToUpper(s)
		}
		if strings.Contains(flags, "#") {
			s = map[rune]string{'x': "0x", 'X': "0X", 'o': "0o"}[conv] + s
		}
		if n.Sign() < 0 {
			s = "-" + s
		}
		return pad(sign(s, n.Sign() < 0), true), nil
	case 'f', 'F', 'e', 'E', 'g', 'G':
		if !isNum(arg) {
			return "", errorf("TypeError", line, "must be real number, not %s", typeName(arg))
		}
		f, err := toFloatChecked(arg, line)
		if err != nil {
			return "", err
		}
		spec := ""
		if strings.Contains(flags, "#") {
			spec += "#"
		}
		p := "6"
		if hasPrec {
			p = prec
		}
		spec += "." + p + string(conv)
		s, err := pymethod.Format(f, spec)
		if err != nil {
			return "", errorf("ValueError", line, "%v", err)
		}
		return pad(sign(s, strings.HasPrefix(s, "-")), !math.IsInf(f, 0) && !math.IsNaN(f)), nil
	case 'c':
		switch x := arg.(type) {
		case string:
			if utf8.RuneCountInString(x) != 1 {
				return "", errorf("TypeError", line, "%%c requires int or char")
			}
			return pad(x, false), nil
		case bool, int, *big.Int:
			n, _ := toBig(x)
			if !n.IsInt64() || n.Int64() < 0 || n.Int64() > unicode.MaxRune {
				return "", errorf("OverflowError", line, "%%c arg not in range(0x110000)")
			}
			if r := rune(n.Int64()); utf8.ValidRune(r) {
				return pad(string(r), false), nil
			}
			return "", errorf("unsupported", line, "%%c of a surrogate code point")
		}
		return "", errorf("TypeError", line, "%%c requires int or char")
	case 'a':
		return "", errorf("unsupported", line, "%%a in %%-formatting")
	}
	return "", errorf("ValueError", line, "unsupported format character '%c' (0x%x)", conv, conv)
}

type testFn func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error)

var tests map[string]testFn

// knownJinjaTests are Jinja2 3.1's other built-in tests.
var knownJinjaTests = setOf("callable escaped filter test")

func noArgTest(name string, fn func(v interface{}) bool) testFn {
	return func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
		if len(args)+len(kwargs) > 0 {
			return false, errorf("TypeError", line, "%s() takes 1 positional argument but %d were given", name, 1+len(args)+len(kwargs))
		}
		return fn(v), nil
	}
}

func oneArgTest(name string, fn func(v, other interface{}, line int) (bool, error)) testFn {
	return func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
		if len(kwargs) > 0 || len(args) != 1 {
			return false, errorf("TypeError", line, "%s() takes 2 positional arguments but %d were given", name, 1+len(args)+len(kwargs))
		}
		return fn(v, args[0], line)
	}
}

func cmpTest(op string) testFn {
	return oneArgTest(op, func(v, other interface{}, line int) (bool, error) {
		return compareOp(op, v, other, line)
	})
}

func init() {
	isUndef := func(v interface{}) bool { _, ok := v.(*undefined); return ok }
	tests = map[string]testFn{
		"defined":   noArgTest("defined", func(v interface{}) bool { return !isUndef(v) }),
		"undefined": noArgTest("undefined", isUndef),
		"none":      noArgTest("none", func(v interface{}) bool { return v == nil }),
		"boolean":   noArgTest("boolean", func(v interface{}) bool { _, ok := v.(bool); return ok }),
		"false":     noArgTest("false", func(v interface{}) bool { b, ok := v.(bool); return ok && !b }),
		"true":      noArgTest("true", func(v interface{}) bool { b, ok := v.(bool); return ok && b }),
		"integer": noArgTest("integer", func(v interface{}) bool {
			switch v.(type) {
			case int, *big.Int:
				return true
			}
			return false
		}),
		"float":   noArgTest("float", func(v interface{}) bool { _, ok := v.(float64); return ok }),
		"number":  noArgTest("number", isNum),
		"string":  noArgTest("string", isStr),
		"mapping": noArgTest("mapping", func(v interface{}) bool { _, ok := v.(*dict); return ok }),
		"iterable": noArgTest("iterable", func(v interface{}) bool {
			switch v.(type) {
			case string, []interface{}, tuple, *dict, *view, rangeV, *gen, *undefined:
				return true
			}
			return false
		}),
		"sequence": noArgTest("sequence", func(v interface{}) bool {
			// len(value) and value.__getitem__: an Undefined has both.
			switch v.(type) {
			case string, []interface{}, tuple, *dict, rangeV, *undefined:
				return true
			}
			return false
		}),
		"lower": func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
			return caseTest("lower", v, args, kwargs, line)
		},
		"upper": func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
			return caseTest("upper", v, args, kwargs, line)
		},
		"even": func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
			return parity(v, args, kwargs, line, 0)
		},
		"odd": func(v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
			return parity(v, args, kwargs, line, 1)
		},
		"divisibleby": oneArgTest("divisibleby", func(v, other interface{}, line int) (bool, error) {
			m, err := binop("%", v, other, line)
			if err != nil {
				return false, err
			}
			return equal(m, 0), nil
		}),
		"in": oneArgTest("in", func(v, other interface{}, line int) (bool, error) {
			return contains(other, v, line)
		}),
		"sameas": oneArgTest("sameas", func(v, other interface{}, line int) (bool, error) {
			switch other.(type) {
			case nil, bool:
				return v == other, nil
			}
			return false, errorf("unsupported", line, "'sameas' with a value that isn't None, True or False")
		}),
		"eq": cmpTest("=="), "equalto": cmpTest("=="), "==": cmpTest("=="),
		"ne": cmpTest("!="), "!=": cmpTest("!="),
		"lt": cmpTest("<"), "lessthan": cmpTest("<"), "<": cmpTest("<"),
		"le": cmpTest("<="), "<=": cmpTest("<="),
		"gt": cmpTest(">"), "greaterthan": cmpTest(">"), ">": cmpTest(">"),
		"ge": cmpTest(">="), ">=": cmpTest(">="),
	}
}

// caseTest is Jinja2's test_lower and test_upper: str(value).islower() or
// isupper(). A generator's str() ("<generator object ...>") is lower
// case, and so is a dict view's ("dict_items([...])") when its items' repr
// has no upper-case letter; neither is upper case.
func caseTest(name string, v interface{}, args []interface{}, kwargs []kwargValue, line int) (bool, error) {
	if len(args)+len(kwargs) > 0 {
		return false, errorf("TypeError", line, "test_%s() takes 1 positional argument but %d were given", name, 1+len(args)+len(kwargs))
	}
	var str string
	switch x := v.(type) {
	case *gen:
		// str() is "<generator object ... at 0x...>".
		return name == "lower", nil
	case *view:
		if name == "upper" {
			return false, nil
		}
		r, err := toRepr(x.items, line)
		if err != nil {
			return false, err
		}
		str = "dict_" + x.kind + "(" + r + ")"
	default:
		var err error
		if str, err = toStr(v, line); err != nil {
			return false, err
		}
	}
	r, err := callMethod(str, "is"+name, nil, nil, line)
	return err == nil && r == true, err
}

func parity(v interface{}, args []interface{}, kwargs []kwargValue, line int, want int64) (bool, error) {
	if len(args)+len(kwargs) > 0 {
		return false, errorf("TypeError", line, "takes 1 positional argument")
	}
	m, err := binop("%", v, 2, line)
	if err != nil {
		return false, err
	}
	return equal(m, int(want)), nil
}
