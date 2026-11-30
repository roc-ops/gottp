package compiler

import (
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// sideEffectFunctions are the built-in functions, by scope, that act on
// the host: what each does.
var sideEffectFunctions = map[Scope]map[string]string{
	ScopeMatch: {
		"print": "prints to stdout",
		"dns":   "makes DNS queries",
		"rdns":  "makes DNS queries",
	},
	ScopeInput: {
		"test": "prints to stdout",
	},
}

// SideEffectFunction reports whether the built-in function name of scope
// acts on the host (prints, or makes network queries), and what it does.
func SideEffectFunction(scope Scope, name string) (effect string, ok bool) {
	effect, ok = sideEffectFunctions[scope][name]
	return effect, ok
}

// CheckSandbox returns the Sandbox option's refusal (a *sandbox.Error) of
// the first side effect t has that shows in the compiled template, and nil
// when it has none:
//   - an <input url=...>, which reads files when it is parsed;
//   - an output whose returner is "terminal" (prints to stdout), "file"
//     (writes a file) or "syslog" (sends UDP packets);
//   - an output with format="excel" and update set, which reads the
//     workbook it updates;
//   - an output that runs validate_yangson, which reads YANG modules
//     (and a YANG library) from files;
//   - a built-in function that prints or makes network queries
//     (SideEffectFunction), unless custom says the caller provides a
//     function of that name.
//
// The template's <extend> and include= tags read their files when it is
// parsed (parser.ParseTemplateWithOptions refuses them), and a group's
// input= reads no file in a sandboxed parse, so neither is checked here.
// A template loaded from bytes has its <extend>s and include= files
// already read in.
func CheckSandbox(t *CompiledTemplate, custom func(scope Scope, name string) bool) error {
	refuse := func(format string, args ...interface{}) error {
		return &sandbox.Error{What: fmt.Sprintf(format, args...)}
	}
	sideEffect := func(scope Scope, where, name string) error {
		effect, ok := SideEffectFunction(scope, name)
		if !ok || (custom != nil && custom(scope, name)) {
			return nil
		}
		return refuse("%s: %s function %s %s", where, scope, name, effect)
	}
	var group func(g *CompiledGroup) error
	group = func(g *CompiledGroup) error {
		for _, cp := range g.Patterns {
			for _, name := range variableNames(cp) {
				v := cp.Variables[name]
				if v == nil {
					continue
				}
				for _, f := range v.Functions {
					cl, err := call.Parse(f)
					if err != nil {
						continue
					}
					where := fmt.Sprintf("group %q, match variable %q", g.Name, v.Name)
					if err := sideEffect(ScopeMatch, where, cl.Name); err != nil {
						return err
					}
				}
			}
		}
		for _, c := range g.Groups {
			if err := group(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, g := range t.Groups {
		if err := group(g); err != nil {
			return err
		}
	}
	for _, in := range t.Inputs {
		if urls := InputURLs(in); len(urls) > 0 {
			return refuse("<input name=%q url=%q> reads files", in.Name, urls[0])
		}
		for _, cl := range in.Calls() {
			if err := sideEffect(ScopeInput, fmt.Sprintf("input %q", in.Name), cl.Name); err != nil {
				return err
			}
		}
	}
	for i, out := range t.Outputs {
		label := fmt.Sprintf("output %q", out.Name)
		if out.Name == "" {
			label = fmt.Sprintf("output %d", i+1)
		}
		for _, r := range strings.Split(out.Returner, ",") {
			r = strings.TrimSpace(r)
			if custom != nil && custom(ScopeReturner, r) {
				// The caller's returner of the name runs instead.
				continue
			}
			switch r {
			case "terminal":
				return refuse("%s: returner=%q prints to stdout", label, r)
			case "file":
				return refuse("%s: returner=%q writes a file", label, r)
			case "syslog":
				return refuse("%s: returner=%q sends UDP packets", label, r)
			}
		}
		if UsesValidateYangson(out) && (custom == nil || !custom(ScopeOutput, "validate_yangson")) {
			return refuse("%s: output function validate_yangson reads YANG module files", label)
		}
		if out.Format == "excel" && (custom == nil || !custom(ScopeOutput, "excel") && !custom(ScopeFormatter, "excel")) {
			if update, ok := out.Setting("update"); ok && !output.PythonFalsy(update) {
				return refuse("%s: format=\"excel\" with update reads a workbook file", label)
			}
		}
	}
	for _, c := range t.Templates {
		if err := CheckSandbox(c, custom); err != nil {
			return err
		}
	}
	if t.Own != nil {
		return CheckSandbox(t.Own, custom)
	}
	return nil
}

// InputURLs returns the paths an <input>'s url parameter names. A template
// saved before URLs existed has only URL, one path.
func InputURLs(in *CompiledInput) []string {
	if len(in.URLs) > 0 || in.URL == "" {
		return in.URLs
	}
	return []string{in.URL}
}

// SetSandbox marks t, and its child templates, as compiled or loaded with
// the Sandbox option, for the parse (Sandbox).
func (t *CompiledTemplate) SetSandbox() {
	t.Sandbox = true
	for _, c := range t.Templates {
		c.SetSandbox()
	}
	if t.Own != nil {
		t.Own.SetSandbox()
	}
}
