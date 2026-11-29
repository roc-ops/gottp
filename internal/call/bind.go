package call

import (
	"fmt"
	"slices"
	"strings"
)

// Signature is a Python function's parameters after its first one (data,
// which TTP passes itself), as its def gives them: Params are the
// positional-or-keyword parameters, the last len(Defaults) of them with a
// default; VarArgs marks a *args parameter after them; KwOnly are the
// keyword-only parameters after *args, the last len(KwOnlyDefaults) with
// a default.
type Signature struct {
	Params         []string
	Defaults       []interface{}
	VarArgs        bool
	KwOnly         []string
	KwOnlyDefaults []interface{}
}

// Bind binds a call's arguments (Python values, as Call holds them) to sig
// as Python's call of the function name does. It returns each named
// parameter's value, the defaults filled in, and the positional arguments
// *args takes. It fails with Python's TypeError message (without the
// "TypeError: " prefix), checking in Python's order: an unexpected keyword
// argument or one given twice, too many positional arguments, then a
// missing positional and a missing keyword-only argument.
func (sig Signature) Bind(name string, args []interface{}, kwargs []Kwarg) (bound map[string]interface{}, extra []interface{}, err error) {
	bound = make(map[string]interface{}, len(sig.Params)+len(sig.KwOnly))
	for i, a := range args {
		if i < len(sig.Params) {
			bound[sig.Params[i]] = a
		} else if sig.VarArgs {
			extra = append(extra, a)
		}
	}
	for _, kw := range kwargs {
		i := slices.Index(sig.Params, kw.Key)
		switch {
		case kw.Key == "data" || (i >= 0 && i < len(args)):
			return nil, nil, fmt.Errorf("%s() got multiple values for argument '%s'", name, kw.Key)
		case i < 0 && !slices.Contains(sig.KwOnly, kw.Key):
			return nil, nil, fmt.Errorf("%s() got an unexpected keyword argument '%s'", name, kw.Key)
		}
		bound[kw.Key] = kw.Value
	}
	required := len(sig.Params) - len(sig.Defaults)
	if len(args) > len(sig.Params) && !sig.VarArgs {
		// data counts as a positional argument in Python's message.
		given := len(args) + 1
		if required == len(sig.Params) {
			return nil, nil, fmt.Errorf("%s() takes %d positional argument%s but %d were given", name, required+1, plural(required+1), given)
		}
		return nil, nil, fmt.Errorf("%s() takes from %d to %d positional arguments but %d were given", name, required+1, len(sig.Params)+1, given)
	}
	if err := missingError(name, "positional", sig.Params[:required], bound); err != nil {
		return nil, nil, err
	}
	kwRequired := len(sig.KwOnly) - len(sig.KwOnlyDefaults)
	if err := missingError(name, "keyword-only", sig.KwOnly[:kwRequired], bound); err != nil {
		return nil, nil, err
	}
	for i, d := range sig.Defaults {
		if p := sig.Params[required+i]; !hasKey(bound, p) {
			bound[p] = d
		}
	}
	for i, d := range sig.KwOnlyDefaults {
		if p := sig.KwOnly[kwRequired+i]; !hasKey(bound, p) {
			bound[p] = d
		}
	}
	return bound, extra, nil
}

func hasKey(m map[string]interface{}, k string) bool {
	_, ok := m[k]
	return ok
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// missingError is Python's TypeError for the required parameters of kind
// ("positional", "keyword-only") that bound lacks, or nil.
func missingError(name, kind string, required []string, bound map[string]interface{}) error {
	var missing []string
	for _, p := range required {
		if !hasKey(bound, p) {
			missing = append(missing, "'"+p+"'")
		}
	}
	var list string
	switch len(missing) {
	case 0:
		return nil
	case 1:
		list = missing[0]
	case 2:
		list = missing[0] + " and " + missing[1]
	default:
		list = strings.Join(missing[:len(missing)-1], ", ") + ", and " + missing[len(missing)-1]
	}
	return fmt.Errorf("%s() missing %d required %s argument%s: %s", name, len(missing), kind, plural(len(missing)), list)
}
