package tabulate

import (
	"fmt"

	"github.com/roc-ops/gottp/internal/call"
)

// FromCall reads tabulate's options from the arguments of a call, as
// Python TTP passes format_attributes to tabulate:
// tabulate(table, headers=headers, *args, **kwargs). Any positional
// argument fills headers a second time, and headers or tabular_data in
// kwargs do too, so they are errors, as in Python (TypeError); so are an
// unknown keyword and a value of a kind tabulate can't use.
func FromCall(c *call.Call) (Options, error) {
	o := NewOptions()
	if len(c.Args) > 0 {
		return o, fmt.Errorf("TypeError: tabulate() got multiple values for argument 'headers'")
	}
	for _, kw := range c.Kwargs {
		if err := o.set(kw.Key, kw.Value); err != nil {
			return o, err
		}
	}
	return o, nil
}

func typeErr(key string, v interface{}) error {
	return fmt.Errorf("tabulate: %s=%s is not supported", key, call.Repr(v))
}

// strList reads a string or a list (or tuple) of strings.
func strList(key string, v interface{}) (vals []string, isList bool, err error) {
	switch x := v.(type) {
	case string:
		return []string{x}, false, nil
	case []interface{}:
		out := make([]string, len(x))
		for i, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, false, typeErr(key, v)
			}
			out[i] = s
		}
		return out, true, nil
	}
	return nil, false, typeErr(key, v)
}

// alignValue reads an alignment: a string, or None ("").
func alignValue(key string, v interface{}) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	}
	return "", typeErr(key, v)
}

func (o *Options) set(key string, v interface{}) error {
	var err error
	switch key {
	case "headers":
		return fmt.Errorf("TypeError: tabulate() got multiple values for keyword argument 'headers'")
	case "tabular_data":
		return fmt.Errorf("TypeError: tabulate() got multiple values for argument 'tabular_data'")
	case "tablefmt":
		// tabulate looks the value up in a dict: an unhashable value
		// raises, and any other non-string draws "simple".
		switch s := v.(type) {
		case string:
			o.TableFmt = s
		case []interface{}, map[string]interface{}:
			return typeErr(key, v)
		default:
			o.TableFmt = "simple"
		}
	case "floatfmt":
		o.FloatFmt, o.FloatFmtList, err = strList(key, v)
	case "intfmt":
		o.IntFmt, o.IntFmtList, err = strList(key, v)
	case "missingval":
		o.MissingVal, o.MissingValList, err = strList(key, v)
	case "numalign":
		o.NumAlign, err = alignValue(key, v)
	case "stralign":
		o.StrAlign, err = alignValue(key, v)
	case "showindex":
		switch x := v.(type) {
		case string:
			o.ShowIndex = x
		case bool:
			o.ShowIndex = map[bool]string{true: "always", false: "never"}[x]
		case int:
			o.ShowIndex = map[bool]string{true: "always", false: "never"}[x != 0]
		case []interface{}:
			o.Index = x
			if o.Index == nil {
				o.Index = []interface{}{}
			}
		case nil:
			o.ShowIndex = "never"
		default:
			return typeErr(key, v)
		}
	case "disable_numparse":
		switch x := v.(type) {
		case bool:
			o.DisableNumparse = x
		case int:
			o.DisableNumparse = x != 0
		case nil:
			o.DisableNumparse = false
		case []interface{}:
			o.NoNumparse = make([]int, 0, len(x))
			for _, item := range x {
				i, ok := item.(int)
				if !ok {
					return typeErr(key, v)
				}
				o.NoNumparse = append(o.NoNumparse, i)
			}
		default:
			return typeErr(key, v)
		}
	case "colalign":
		switch x := v.(type) {
		case nil:
			o.ColAlign = nil
		case string:
			// A string is an iterable of its characters.
			o.ColAlign = nil
			for _, r := range x {
				o.ColAlign = append(o.ColAlign, string(r))
			}
		case []interface{}:
			o.ColAlign = make([]string, len(x))
			for i, item := range x {
				if o.ColAlign[i], err = alignValue(key, item); err != nil {
					return typeErr(key, v)
				}
			}
		default:
			return typeErr(key, v)
		}
	case "rowalign":
		switch x := v.(type) {
		case nil:
			o.RowAlign, o.RowAlignList = nil, false
		case string:
			o.RowAlign, o.RowAlignList = []string{x}, false
		case []interface{}:
			o.RowAlign, o.RowAlignList = make([]string, len(x)), true
			for i, item := range x {
				if o.RowAlign[i], err = alignValue(key, item); err != nil {
					return typeErr(key, v)
				}
			}
		default:
			return typeErr(key, v)
		}
	case "maxcolwidths":
		o.MaxColWidths, err = readColWidths(key, v)
	case "maxheadercolwidths":
		o.MaxHeaderColWidths, err = readColWidths(key, v)
	default:
		return fmt.Errorf("TypeError: tabulate() got an unexpected keyword argument '%s'", key)
	}
	return err
}
