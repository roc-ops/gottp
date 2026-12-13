package compiler

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/jinja2"
	"github.com/roc-ops/gottp/internal/n2g"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"
	"github.com/roc-ops/gottp/internal/variable"
)

// Function calls are read at compile time with package call, the one call
// reader for every scope (refactor F1, #36). checkCalls reads each call
// the runtime will run and fails on the first one Python TTP can't read
// either; it also warns about a "|" inside quotes (#23) and about function
// names that aren't known in their scope, with TTP's suggestions.

// BuiltinAttrGroupFunctions are the group functions a group runs when they
// are given as group attributes. A group whose attribute order is unknown
// runs them in this order.
var BuiltinAttrGroupFunctions = []string{"record", "containsall", "contains", "del", "delete", "exclude", "excludeall", "equal", "to_int", "contains_val", "exclude_val", "sformat", "itemize", "set", "expand", "items2dict", "to_ip", "cerberus", "validate"}

// Scope names a kind of function, as the warnings and the compile-time
// function overrides name it.
type Scope string

const (
	ScopeMatch  Scope = "match"
	ScopeGroup  Scope = "group"
	ScopeInput  Scope = "input"
	ScopeOutput Scope = "output"
	// ScopeFormatter, ScopeReturner and ScopeVariable are Python TTP's
	// add_function scopes formatters, returners and variable: an output's
	// format=, its returner= and a template variable getter.
	ScopeFormatter Scope = "formatters"
	ScopeReturner  Scope = "returners"
	ScopeVariable  Scope = "variable"
	// ScopeMacro names a compile-time Go macro (Options.Custom), which an
	// <extend macro=...> can't run (#295).
	ScopeMacro Scope = "macro"
)

// UnknownCall is a function name that isn't known in its scope (or is a
// Python TTP function gottp doesn't support), and the warning given for it.
type UnknownCall struct {
	Scope   Scope
	Name    string
	Warning string
}

// UnknownCalls returns the unknown function names found when the template
// compiled (nil for a template loaded or built by hand). Their warnings are
// in Warnings; a caller that provides a function of that name itself
// (compile-time functions) can drop them.
func (t *CompiledTemplate) UnknownCalls() []UnknownCall {
	return t.unknownCalls
}

// knownNames are the function names each scope knows besides its built-in
// functions, and the candidates TTP's guess suggests from.
type knownNames struct {
	known      map[string]bool
	candidates []string
	// unsupported are Python TTP's functions of the scope that gottp
	// doesn't implement (ttpFunctionNames).
	unsupported map[string]bool
}

var scopeNames = sync.OnceValue(func() map[Scope]knownNames {
	build := func(s Scope, registry []string, extra ...string) knownNames {
		k := knownNames{known: make(map[string]bool), candidates: registry, unsupported: make(map[string]bool)}
		for _, n := range registry {
			k.known[n] = true
		}
		for _, n := range extra {
			k.known[n] = true
		}
		for _, n := range ttpFunctionNames[s] {
			if !k.known[n] {
				k.unsupported[n] = true
			}
		}
		return k
	}
	matchExtra := []string{
		// handled when the template compiles (TTP's extract_funcs)
		"re", "chain", "set", "default", "joinmatches", "ignore", "columns",
		// run by the runtime (runMatchMacro)
		"macro",
		pattern.IndicatorStart, pattern.IndicatorEnd, pattern.IndicatorLine,
		pattern.IndicatorExact, pattern.IndicatorExactSpace, pattern.IndicatorHeaders,
	}
	matchExtra = append(matchExtra, pattern.NewEngine().PatternNames()...)
	return map[Scope]knownNames{
		ScopeMatch: build(ScopeMatch, match.NewRegistry().Names(), matchExtra...),
		ScopeGroup: build(ScopeGroup, group.NewRegistry().Names(), "macro", "void", "itemize", "lookup"),
		ScopeInput: build(ScopeInput, input.NewRegistry().Names(), "macro"),
		// macro, deepdiff, validate and validate_yangson are run by
		// the runtime (runOutput).
		ScopeOutput: build(ScopeOutput, output.NewRegistry().FunctionNames(), "macro", "deepdiff", "validate", "validate_yangson"),
	}
})

// matchTypeMethodName reports whether name is a method or attribute of a
// match value's type that gottp ports, which Python TTP falls back to for a
// name that isn't a match function (getattr(data, name), ttp.py:2464).
// Such a name isn't unknown.
func matchTypeMethodName(name string) bool {
	return pymethod.IsName(name)
}

// callChecker collects what checkCalls finds.
type callChecker struct {
	vars map[string]interface{}
	// varsOrder is the written order of vars' dicts.
	varsOrder variable.VarsOrder
	// schemaVars are the variables a Cerberus validation names as its
	// schema.
	schemaVars map[string]bool
	// readsTemplates is set when a lookup() reads another template's
	// results (lookupSource).
	readsTemplates bool
	// orderVars are the dict variables whose written key order a match
	// function reads: resuball's and replaceall's dicts (#336, #369).
	orderVars map[string]bool
	// orderLookups are the <lookup> names whose written key order a
	// match function reads: rlookup's and gpvlookup's tables (#370).
	orderLookups map[string]bool
	unknown      []UnknownCall
	warnings     []string
	// afterSetLines are the template lines with text or a variable after
	// a set() variable (afterSet), warned about once per template.
	afterSetLines []string
	// exactLines are the template lines with a standalone {{ _exact_ }}
	// or {{ _exact_space_ }} that Python TTP reads as a variable (#160),
	// warned about once per template.
	exactLines []string
	// noRun is Options.NoRun: the template is never parsed.
	noRun bool
}

// checkCalls reads every function call of t's own groups, inputs and outputs
// (child templates check their own) and returns the first error. It fills
// t.unknownCalls and appends its warnings to t.Warnings.
func checkCalls(t *CompiledTemplate, compileVars map[string]interface{}, noRun bool) error {
	// The groups see the variables the template is compiled with
	// (Options.Vars), which its <vars> override, as compileGroup does.
	vars := t.Vars
	if len(compileVars) > 0 {
		vars = make(map[string]interface{}, len(compileVars)+len(t.Vars))
		maps.Copy(vars, compileVars)
		maps.Copy(vars, t.Vars)
	}
	c := &callChecker{vars: vars, varsOrder: t.VarsKeyOrder, noRun: noRun}
	for _, g := range t.Groups {
		if err := c.group(g, ""); err != nil {
			return err
		}
	}
	if w := afterSetWarning(c.afterSetLines); w != "" {
		c.warnings = append(c.warnings, w)
	}
	if w := exactVariableWarning(c.exactLines); w != "" {
		c.warnings = append(c.warnings, w)
	}
	for _, in := range t.Inputs {
		scope := fmt.Sprintf("input %q", in.Name)
		calls, err := c.chain(scope, ScopeInput, "input", in.Functions)
		if err != nil {
			return err
		}
		for _, cl := range calls {
			if cl.Name == "macro" {
				if err := checkMacroName(scope, cl); err != nil {
					return err
				}
			}
		}
		in.calls.Store(&calls)
		if v, ok := in.Attributes["macro"]; ok {
			if err := checkMacroAttr(scope, v); err != nil {
				return err
			}
		}
	}
	for i, out := range t.Outputs {
		scope := fmt.Sprintf("output %q", out.Name)
		if out.Name == "" {
			scope = fmt.Sprintf("output %d", i+1)
		}
		calls, err := c.chain(scope, ScopeOutput, "output", out.Functions)
		if err != nil {
			return err
		}
		for _, cl := range calls {
			if cl.Name == "macro" {
				if err := checkMacroName(scope, cl); err != nil {
					return err
				}
			}
			if err := c.checkCerberus(scope, ScopeOutput, cl); err != nil {
				return err
			}
		}
		out.calls.Store(&calls)
		if _, _, _, err := out.Condition(); err != nil {
			return fmt.Errorf("%s: %v", scope, err)
		}
		if v, ok := out.Setting("format_attributes"); ok {
			// Python TTP's extract_format_attributes evaluates it when
			// the template loads, whatever the format, and exits when
			// that fails.
			if s, ok := v.(string); ok {
				if _, err := ReadFormatAttributes(s); err != nil {
					return fmt.Errorf("%s: %w", scope, err)
				}
			}
		}
		if out.Format == "excel" && !output.ExcelEnabled() && !c.noRun {
			return fmt.Errorf("%s: %w", scope, output.ErrExcelNotEnabled)
		}
		if runtime.GOOS == "js" {
			// js/wasm (the editor, in a browser) has no filesystem and
			// no UDP.
			for _, returner := range strings.Split(out.Returner, ",") {
				if returner = strings.TrimSpace(returner); returner == "file" || returner == "syslog" {
					c.warnings = append(c.warnings, fmt.Sprintf("%s: returner=%q does nothing in the browser (js/wasm) build, which has no filesystem or network; as in Python TTP, the output returns its data unchanged unless the returners include \"self\"", scope, returner))
				}
			}
			if UsesValidateYangson(out) {
				c.warnings = append(c.warnings, fmt.Sprintf("%s: output function validate_yangson reads YANG module files, which the browser (js/wasm) build can't; the parse fails", scope))
			}
		}
		if v, ok := out.Attributes["macro"]; ok {
			if err := checkMacroAttr(scope, v); err != nil {
				return err
			}
		}
		if err := UnportedOutput(out); err != nil {
			c.warnings = append(c.warnings, fmt.Sprintf("%s: %v; the parse fails", scope, err))
		}
		// The output functions written as attributes, traverse="x" as
		// traverse(x) (functions and macro are checked above).
		for _, name := range out.FuncAttrs {
			if name == "functions" || name == "macro" {
				continue
			}
			cl, err := OutputAttrCall(out, name)
			if err != nil {
				return fmt.Errorf("%s: %w", scope, err)
			}
			c.notes(scope, cl)
			c.checkName(scope, ScopeOutput, "output", name)
			if err := c.checkCerberus(scope, ScopeOutput, cl); err != nil {
				return err
			}
		}
		c.checkFormat(scope, out)
		if err := checkOutputFormat(scope, out); err != nil {
			return err
		}
	}
	t.unknownCalls = append(t.unknownCalls, c.unknown...)
	t.callWarnings = append(t.callWarnings, c.warnings...)
	t.cerberusVars = c.schemaVars
	t.ReadsTemplateResults = t.ReadsTemplateResults || c.readsTemplates
	t.orderVars = c.orderVars
	t.orderLookups = c.orderLookups
	t.Warnings = append(t.Warnings, c.warnings...)
	return nil
}

// group checks g, whose parent's label (parser.GroupLabel) is parent, ""
// for a top group.
func (c *callChecker) group(g *CompiledGroup, parent string) error {
	_, named := g.Attributes["name"]
	scope := parser.GroupLabel(g.Name, named, parent)
	for _, cp := range g.Patterns {
		if w := noVariableWarning(scope, cp); w != "" {
			c.warnings = append(c.warnings, w)
		}
		for _, name := range variableNames(cp) {
			if err := c.variable(scope, cp.Variables[name]); err != nil {
				return err
			}
		}
		indicator, cut := pattern.CutVariables(cp)
		for _, name := range cut {
			c.warnings = append(c.warnings, cutWarning(scope, cp, indicator, name))
		}
		if w := conditionalSetWarning(scope, cp); w != "" {
			c.warnings = append(c.warnings, w)
		}
		c.uncalledSetWarnings(scope, cp)
		if afterSet(cp) {
			c.afterSetLines = append(c.afterSetLines, fmt.Sprintf("%s, line %q", scope, strings.TrimSpace(cp.Original)))
		}
		if exactVariable(cp) {
			c.exactLines = append(c.exactLines, fmt.Sprintf("%s, line %q", scope, strings.TrimSpace(cp.Original)))
		}
	}
	// An attribute that is no option and no group function fails TTP's
	// parse (#298); a custom group function of that name drops the
	// warning, as for an unknown name in functions=.
	attrNames := g.AttrOrder
	if attrNames == nil {
		for name := range g.Attributes {
			attrNames = append(attrNames, name)
		}
		slices.Sort(attrNames)
	}
	for _, name := range attrNames {
		switch {
		case UnknownGroupAttr(name):
			w := unknownGroupAttrWarning(scope, name)
			c.unknown = append(c.unknown, UnknownCall{Scope: ScopeGroup, Name: name, Warning: w})
			c.warnings = append(c.warnings, w)
		case scopeNames()[ScopeGroup].unsupported[name]:
			// A Python TTP group function gottp doesn't support, written
			// as an attribute (str_to_unicode=""), warns as in functions=
			// (#251).
			c.checkName(scope, ScopeGroup, "group", name)
		}
	}
	// Function attributes are read as name(value), as TTP's
	// extract_function reads them.
	for name, value := range g.Attributes {
		if !slices.Contains(BuiltinAttrGroupFunctions, name) || (value == "" && name != "expand") {
			continue
		}
		cl, err := call.Parse(name + "(" + value + ")")
		if err != nil {
			return fmt.Errorf("%s: attribute %s=%q: %v", scope, name, value, err)
		}
		c.notes(fmt.Sprintf("%s, attribute %s", scope, name), cl)
		if err := c.checkCerberus(fmt.Sprintf("%s, attribute %s", scope, name), ScopeGroup, cl); err != nil {
			return err
		}
		if err := c.groupSetKey(fmt.Sprintf("%s, attribute %s", scope, name), cl); err != nil {
			return err
		}
	}
	if value, ok := g.Attributes["lookup"]; ok {
		cl, err := call.Parse("lookup(" + value + ")")
		if err != nil {
			return fmt.Errorf("%s: attribute lookup=%q: %v", scope, value, err)
		}
		c.notes(scope+", attribute lookup", cl)
		c.lookupSource(cl, GroupLookupParams)
	}
	if value, ok := g.Attributes["macro"]; ok && value != "" {
		mc, err := call.Parse("macro(" + value + ")")
		if err != nil {
			return fmt.Errorf("%s: attribute macro=%q: %v", scope, value, err)
		}
		c.notes(scope+", attribute macro", mc)
		if err := checkMacroKwargs(scope, mc); err != nil {
			return err
		}
	}
	chainAttr, chainName := "chain", strings.TrimSpace(g.Chain)
	if g.Chain == "" {
		chainAttr, chainName = "functions", strings.TrimSpace(g.Functions)
	}
	for _, item := range ResolveGroupChain(g, c.vars) {
		if c.parseVarChain(scope, chainAttr, chainName, item) {
			continue
		}
		calls, err := c.chain(scope, ScopeGroup, "group", item)
		if err != nil {
			return err
		}
		for _, cl := range calls {
			if cl.Name == "macro" {
				if err := checkMacroKwargs(scope, cl); err != nil {
					return err
				}
			}
			if cl.Name == "lookup" {
				c.lookupSource(cl, GroupLookupParams)
			}
			if err := c.checkCerberus(scope, ScopeGroup, cl); err != nil {
				return err
			}
			if err := c.groupSetKey(scope, cl); err != nil {
				return err
			}
		}
	}
	for _, child := range g.Groups {
		if err := c.group(child, scope); err != nil {
			return err
		}
	}
	return nil
}

// lookupSource records that a lookup() call reads its table from another
// template's results (template= without name=; params are the call's
// parameters in order), so a parse keeps every template's results as they
// were before its outputs ran (CompiledTemplate.ReadsTemplateResults,
// #306).
func (c *callChecker) lookupSource(cl *call.Call, params []string) {
	vals := map[string]interface{}{}
	for i, a := range cl.Args {
		if i < len(params) {
			vals[params[i]] = a
		}
	}
	for _, kw := range cl.Kwargs {
		vals[kw.Key] = kw.Value
	}
	if !pyTruthy(vals["name"]) && pyTruthy(vals["template"]) {
		c.readsTemplates = true
	}
}

// groupSetKey warns about a group set() whose key (target, or source
// without target) is None, a bool or a number: Python TTP's record then
// has that Python value as a key, which Python's json.dumps and TTP's
// yaml output write as null, true, false or the number (TTP's own json
// output raises TypeError on it, sorting it with string keys), and
// gottp's string key is that text (#322). A tuple key fails the compile:
// no output of gottp's can write it.
func (c *callChecker) groupSetKey(scope string, cl *call.Call) error {
	if cl.Name != "set" || len(cl.Args) == 0 && len(cl.Kwargs) == 0 {
		return nil
	}
	var key interface{}
	keyArg := -1 // the key's positional index
	switch {
	case len(cl.Args) > 1:
		keyArg = 1
	case len(cl.Args) == 1:
		keyArg = 0
	}
	hasTarget := len(cl.Args) > 1
	for _, kw := range cl.Kwargs {
		if kw.Key == "target" {
			key, keyArg, hasTarget = kw.Value, -1, true
		}
	}
	if !hasTarget {
		for _, kw := range cl.Kwargs {
			if kw.Key == "source" {
				key, keyArg = kw.Value, -1
			}
		}
	}
	if keyArg >= 0 {
		key = cl.Args[keyArg]
	}
	switch key.(type) {
	case []interface{}:
		// A list (or a keyword argument's tuple, which the call doesn't
		// tell from a list) raises TTP's unhashable type at the parse.
		if cl.IsTuple(keyArg) {
			return fmt.Errorf("%s: %s: TypeError: keys must be str, int, float, bool or None, not tuple: Python TTP keeps the tuple as the record's key, which no output of gottp's can write (#322)", scope, cl.Text)
		}
	case nil, bool, int, *big.Int, float64:
		c.warnings = append(c.warnings, fmt.Sprintf("%s: %s: the record's key is Python's %s, not a string: Python TTP keeps that value as the key (Python's json.dumps and TTP's yaml output write it as %q, its pprint as %s; TTP's json output raises TypeError on it); gottp's results have string keys, so the key is %q (#322)", scope, cl.Text, call.Repr(key), group.PyKey(key), call.Repr(key), group.PyKey(key)))
	}
	return nil
}

// matchLookupParams are the match function lookup()'s parameters after
// data, in order (TTP's ttp/match/lookup.py).
var matchLookupParams = []string{"name", "template", "group", "add_field"}

// GroupLookupParams are the group function lookup()'s parameters after
// data, in order (TTP's ttp/group/lookup.py).
var GroupLookupParams = []string{"key", "name", "template", "group", "add_field", "replace", "update"}

// pyTruthy is Python's bool(v) for a call argument.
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

// variableNames returns the pattern's variable names in order.
func variableNames(cp *pattern.CompiledPattern) []string {
	if len(cp.VariableOrder) == len(cp.Variables) {
		return cp.VariableOrder
	}
	names := append([]string(nil), cp.VariableOrder...)
	for name := range cp.Variables {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names[len(cp.VariableOrder):])
	return names
}

func (c *callChecker) variable(groupScope string, v *pattern.MatchVariable) error {
	if v == nil {
		return nil
	}
	scope := fmt.Sprintf("%s, match variable %q", groupScope, v.Name)
	if v.NameCall != "" {
		c.warnings = append(c.warnings, nameFunctionWarning(scope, v.Name, v.NameCall))
	}
	var funcs []string
	for _, f := range v.Functions {
		if !strings.HasPrefix(f, "pattern:") {
			funcs = append(funcs, f)
		}
	}
	// The variable's functions were split from one chain; joined again, a
	// "|" inside quotes shows.
	broken := call.QuotedPipes(strings.Join(funcs, "|"))
	for _, b := range broken {
		if call.Name(b.Call) == pattern.ColumnFunction {
			c.warnings = append(c.warnings, columnPipeWarning(scope, b))
			continue
		}
		c.warnings = append(c.warnings, call.QuotedPipeWarning(scope, b))
	}
	for _, f := range funcs {
		cl, err := call.Parse(f)
		if err != nil {
			if b, ok := brokenColumn(broken, f); ok {
				return fmt.Errorf("%s: %v (column() can't check a header that contains \"|\": the \"|\" inside quotes in %s splits the chain, as in Python TTP)", scope, err, b.Call)
			}
			return callError(scope, err, broken)
		}
		c.notes(scope, cl)
		if err := unhashableVarsArg(scope, cl); err != nil {
			return err
		}
		if cl.Name == "macro" {
			if err := checkMacroName(scope, cl); err != nil {
				return err
			}
		}
		if err := c.regexArgs(scope, cl); err != nil {
			return err
		}
		c.varNameArgs(scope, cl)
		if cl.Name == "lookup" {
			c.lookupSource(cl, matchLookupParams)
		}
		if cl.Name == pattern.ColumnFunction {
			if w := columnArgWarning(scope, cl); w != "" {
				// A custom function of the name drops the warning, as for
				// an unknown name.
				c.unknown = append(c.unknown, UnknownCall{Scope: ScopeMatch, Name: cl.Name, Warning: w})
				c.warnings = append(c.warnings, w)
			}
		}
		if cl.Name == "geoip_lookup" {
			// Not ported (#698): the parse fails where it runs. A custom
			// function of the name drops the warning, as for an unknown
			// name.
			w := fmt.Sprintf("%s: %s; the parse fails", scope, match.GeoipLookupNotPorted)
			c.unknown = append(c.unknown, UnknownCall{Scope: ScopeMatch, Name: cl.Name, Warning: w})
			c.warnings = append(c.warnings, w)
			continue
		}
		if scopeNames()[ScopeMatch].known[cl.Name] || matchTypeMethodName(cl.Name) {
			continue
		}
		if w, ok := pymethod.NotPorted(scope, cl.Name); ok {
			// A Python method gottp doesn't port: the value is kept. A
			// custom function of the name drops the warning, as for an
			// unknown name.
			c.unknown = append(c.unknown, UnknownCall{Scope: ScopeMatch, Name: cl.Name, Warning: w})
			c.warnings = append(c.warnings, w)
			continue
		}
		c.checkName(scope, ScopeMatch, "match variable", cl.Name)
	}
	v.Calls() // read once, now
	return nil
}

// getArgFromVars are the match functions whose positional arguments
// Python TTP's extract_functions looks up among the template variables
// (get_arg_from_vars, self.group.vars.get(arg, arg)) when it loads the
// template, whatever function of the name runs.
var getArgFromVars = map[string]bool{
	"contains_re": true, "startswith_re": true, "endswith_re": true, "notstartswith_re": true,
	"notendswith_re": true, "exclude_re": true, "exclude": true, "contains": true,
	"equal": true, "notequal": true, "sformat": true,
}

// unhashableVarsArg fails the compile on a list or dict positional
// argument of a getArgFromVars function, or a tuple holding one at any
// depth (equal(("a", ["b"]))): TTP's dict lookup of it raises TypeError
// when the template loads, whatever the data (#373). gottp raised it only
// when a match reached the call.
func unhashableVarsArg(scope string, cl *call.Call) error {
	if !getArgFromVars[cl.Name] {
		return nil
	}
	for i := range cl.Args {
		kind := cl.Unhashable(i)
		if kind == "" {
			continue
		}
		what := "a " + kind
		if cl.IsTuple(i) {
			what = "a tuple holding a " + kind
		}
		return fmt.Errorf("%s: %s: TypeError: unhashable type: '%s': Python TTP looks argument %d up among the template variables when it loads the template, which fails on %s", scope, cl.Text, kind, i+1, what)
	}
	return nil
}

// varNameArgs warns about a positional string argument that names a
// template variable where TTP's match function reads it as text, which
// gottp does since v0.3 and read the variable's value before (#327):
// such a template's results change on upgrading.
func (c *callChecker) varNameArgs(scope string, cl *call.Call) {
	c.orderArgs(cl)
	for i, a := range cl.Args {
		s, ok := a.(string)
		if !ok {
			continue
		}
		v, isVar := c.vars[s]
		if !isVar {
			continue
		}
		switch {
		case match.ArgReadAsText(cl.Name):
			c.warnings = append(c.warnings, fmt.Sprintf("%s: %s: argument %d, %q, names a template variable, but Python TTP's %s reads it as the text %q, and so does gottp since v0.3 (gottp before v0.3 read the variable's value)", scope, cl.Text, i+1, s, cl.Name, s))
		case cl.Name == "replaceall" && i == 0 && len(cl.Args) > 1:
			c.warnings = append(c.warnings, fmt.Sprintf("%s: %s: argument 1, %q, names a template variable, but Python TTP's replaceall reads its replacement as the text %q, and so does gottp since v0.3 (gottp before v0.3 read the variable's value)", scope, cl.Text, s, s))
		case cl.Name == "replaceall":
			switch v.(type) {
			case []interface{}, map[string]interface{}:
			default:
				c.warnings = append(c.warnings, fmt.Sprintf("%s: %s: argument %d, %q, names a template variable that is neither a list nor a dict, for which Python TTP's replaceall replaces nothing, and so does gottp since v0.3 (gottp before v0.3 replaced the variable's value)", scope, cl.Text, i+1, s))
			}
		}
	}
}

// orderArgs records the dict variables and the lookups whose written key
// order cl reads (callChecker.orderVars, orderLookups), so that the
// compiled template keeps the order of those only.
func (c *callChecker) orderArgs(cl *call.Call) {
	switch cl.Name {
	case "resuball", "replaceall":
		// With more than one argument the first is the replacement.
		first := 0
		if len(cl.Args) > 1 {
			first = 1
		}
		for _, a := range cl.Args[first:] {
			if s, ok := a.(string); ok {
				if _, isDict := c.vars[s].(map[string]interface{}); isDict {
					if c.orderVars == nil {
						c.orderVars = map[string]bool{}
					}
					c.orderVars[s] = true
				}
			}
		}
	case "rlookup", "gpvlookup":
		var name interface{}
		if len(cl.Args) > 0 {
			name = cl.Args[0]
		}
		for _, kw := range cl.Kwargs {
			if kw.Key == "name" {
				name = kw.Value
			}
		}
		s, ok := name.(string)
		if !ok {
			return
		}
		names := []string{s}
		if v, isStr := c.vars[s].(string); isStr {
			// A table name naming a template variable is its value
			// (gottp's extension, #327).
			names = append(names, v)
		}
		if c.orderLookups == nil {
			c.orderLookups = map[string]bool{}
		}
		for _, n := range names {
			c.orderLookups[n] = true
			c.orderLookups[strings.TrimSpace(strings.Split(n, ".")[0])] = true
		}
	}
}

// regexArgs checks the regexes a match function takes as arguments, as
// written (an argument naming a template variable is read when the
// function runs). A regex Go's RE2 can't express fails the compile, as
// gottp can't run it (#151). A regex Python rejects too is a warning:
// TTP's parse fails when the function runs, and so does gottp's.
func (c *callChecker) regexArgs(scope string, cl *call.Call) error {
	// arg is a regex argument: src is what the function compiles, the
	// argument with prefix and suffix around it.
	type arg struct {
		n              int // argument number, from 1
		src            string
		prefix, suffix string
	}
	var regexes []arg
	literal := func(i int) (string, bool) {
		if i >= len(cl.Args) {
			return "", false
		}
		s, ok := cl.Args[i].(string)
		if !ok {
			return "", false
		}
		if _, isVar := c.vars[s]; isVar {
			return "", false
		}
		return s, true
	}
	repl := ""
	matchOnly := false
	switch cl.Name {
	case "contains_re", "exclude_re", "startswith_re", "notstartswith_re", "endswith_re", "notendswith_re":
		matchOnly = true
	}
	switch cl.Name {
	case "contains_re", "exclude_re":
		if s, ok := literal(0); ok {
			regexes = append(regexes, arg{n: 1, src: s})
		}
	case "startswith_re", "notstartswith_re":
		if s, ok := literal(0); ok {
			regexes = append(regexes, arg{n: 1, src: s, prefix: "^"})
		}
	case "endswith_re", "notendswith_re":
		if s, ok := literal(0); ok {
			regexes = append(regexes, arg{n: 1, src: s, suffix: "$"})
		}
	case "resub":
		if s, ok := literal(0); ok && len(cl.Strs) > 1 {
			regexes = append(regexes, arg{n: 1, src: s})
			repl = cl.Strs[1]
		}
	case "resuball":
		first := 0
		if len(cl.Args) > 1 {
			first = 1
		}
		for i := first; i < len(cl.Args); i++ {
			if s, ok := literal(i); ok {
				regexes = append(regexes, arg{n: i + 1, src: s})
			}
		}
	}
	for _, a := range regexes {
		// The function runs the regex from the cache.
		cached := pyre.Cached
		if matchOnly {
			// These only test for a match (#337 changes spans, not that).
			cached = pyre.CachedMatchOnly
		}
		re, err := cached(a.prefix + a.src + a.suffix)
		what := fmt.Sprintf("%s argument %d %q", cl.Name, a.n, a.src)
		if err == nil && repl != "" {
			err = re.CheckReplacement(repl)
			what = fmt.Sprintf("%s argument 2 %q", cl.Name, repl)
		}
		if err == nil {
			continue
		}
		var rerr *pyre.Error
		if !errors.As(err, &rerr) {
			return fmt.Errorf("%s: %s: %w", scope, what, err)
		}
		msg := rerr.Msg
		if rerr.Pos >= 0 {
			pos := rerr.Pos
			if !rerr.Replacement {
				pos -= len(a.prefix)
			}
			msg += fmt.Sprintf(" at position %d", pos)
		}
		if !rerr.Unsupported {
			c.warnings = append(c.warnings, fmt.Sprintf("%s: %s: %s (Python TTP's parse fails when the function runs, and so does gottp's)", scope, what, msg))
			continue
		}
		return fmt.Errorf("%s: %s: %s is not supported: Go's RE2 regex engine can't express it, so the template can't run (TTP would run the function)", scope, what, msg)
	}
	return nil
}

// columnPipeWarning is the compile warning for a column() call whose
// argument holds a "|" (#844). The "|" splits the chain, as in Python TTP,
// so column() never runs, and a piece that is a function name runs on its
// own: the warning lists the pieces, as call.QuotedPipeWarning does.
// column() takes only a quoted header, so that warning's <vars> workaround
// doesn't apply. The call is rejoined from the split, so it can differ
// from the text as written; the warning quotes neither it nor its header.
func columnPipeWarning(scope string, b call.Broken) string {
	what := "argument"
	if cl, err := call.Parse(b.Call); err == nil && len(cl.Args) == 1 && len(cl.Kwargs) == 0 && len(cl.BareWords) == 0 {
		if _, ok := cl.Args[0].(string); ok {
			what = "header"
		}
	}
	parts := make([]string, len(b.Parts))
	for i, p := range b.Parts {
		parts[i] = strconv.Quote(p)
	}
	return fmt.Sprintf(`%s: column() is dropped because its %s contains "|": the "|" splits the function chain, as in Python TTP, so %s are read as separate functions and no column check runs for this variable; column() can't check a header that contains "|"`,
		scope, what, strings.Join(parts, " and "))
}

// columnArgWarning is the compile warning for a column() call (#863), or
// "" when it has one quoted header string that can name a header cell.
// pattern's populateColumns reads the header as cl reads it, and fails
// the check on every row for an argument that isn't one string or a
// header pattern.ValidColumnHeader rejects. A bare name (column(H)) is
// read as its own text, not looked up in <vars>, so it is warned about
// too: it checks a header named H, which a table rarely has.
func columnArgWarning(scope string, cl *call.Call) string {
	h, isStr := "", false
	if len(cl.Args) == 1 && len(cl.Kwargs) == 0 && len(cl.BareWords) == 0 {
		h, isStr = cl.Args[0].(string)
	}
	if !isStr || cl.NameArg(0) {
		return fmt.Sprintf(`%s: %s: column() needs one quoted header string, such as column("Status"); a bare word is read as its own text, not as a <vars> name (column(H) checks a header named "H"), and any other argument (a number, a keyword argument, none or several) fails the column check on every row of this line`,
			scope, cl.Text)
	}
	if pattern.ValidColumnHeader(h) {
		return ""
	}
	var why string
	switch {
	case h == "":
		why = "it is empty"
	case strings.ContainsAny(h, "\t\r\n"):
		why = "it holds a tab or a line break"
	case h[0] == ' ' || h[len(h)-1] == ' ':
		why = "it has a space at its start or end"
	default:
		why = "it holds two spaces in a row"
	}
	return fmt.Sprintf(`%s: %s: column()'s header %s can't name a header cell (one line's text, its words set apart by single spaces): %s, so the column check fails on every row of this line`,
		scope, cl.Text, strconv.Quote(h), why)
}

// brokenColumn returns the column() call of broken that piece f is a part
// of, if any.
func brokenColumn(broken []call.Broken, f string) (call.Broken, bool) {
	f = strings.TrimSpace(f)
	for _, b := range broken {
		if call.Name(b.Call) == pattern.ColumnFunction && slices.Contains(b.Parts, f) {
			return b, true
		}
	}
	return call.Broken{}, false
}

// chain reads a "|"-separated chain of scope's functions.
func (c *callChecker) chain(scope string, s Scope, kind, chain string) ([]*call.Call, error) {
	if strings.TrimSpace(chain) == "" {
		return nil, nil
	}
	broken := call.QuotedPipes(chain)
	for _, b := range broken {
		c.warnings = append(c.warnings, call.QuotedPipeWarning(scope, b))
	}
	var calls []*call.Call
	for _, part := range call.Split(chain) {
		cl, err := call.Parse(part)
		if err != nil {
			return nil, callError(scope, err, broken)
		}
		c.notes(scope, cl)
		c.checkName(scope, s, kind, cl.Name)
		calls = append(calls, cl)
	}
	return calls, nil
}

// parseVarChain handles a group's chain= or functions= attribute (attr)
// whose value name is a bare name that is no group function and no <vars>
// variable, item being what ResolveGroupChain made of it. A variable the
// parse passes can hold the chain (#227), so the warning says that instead
// of calling the name an unknown function. It reports whether it did.
func (c *callChecker) parseVarChain(scope, attr, name, item string) bool {
	if item != name || !bareName.MatchString(name) {
		return false
	}
	if _, ok := c.vars[name]; ok {
		return false
	}
	names := scopeNames()[ScopeGroup]
	if names.known[name] || names.unsupported[name] {
		return false
	}
	w := fmt.Sprintf("%s: %s=%q is no group function and no <vars> variable: it is skipped unless the parse passes a variable %q that holds the functions", scope, attr, name, name)
	c.unknown = append(c.unknown, UnknownCall{Scope: ScopeGroup, Name: name, Warning: w})
	c.warnings = append(c.warnings, w)
	return true
}

var bareName = regexp.MustCompile(`^\w+$`)

// notes warns about the arguments of cl that aren't Python literals.
func (c *callChecker) notes(scope string, cl *call.Call) {
	if w := unquotedSformat(cl); w != "" {
		// sformat({x}, y): Python TTP evaluates {x} as a set
		// expression and fails; gottp formats with the text, so
		// existing templates keep working.
		c.warnings = append(c.warnings, scope+": "+w)
		return
	}
	for _, n := range cl.Notes {
		c.warnings = append(c.warnings, scope+": "+n)
	}
}

func (c *callChecker) checkName(scope string, s Scope, kind, name string) {
	names := scopeNames()[s]
	if names.known[name] {
		return
	}
	var w string
	if names.unsupported[name] {
		w = call.UnsupportedWarning(scope, kind, name)
	} else {
		w = call.UnknownWarning(scope, kind, name, names.candidates)
	}
	c.unknown = append(c.unknown, UnknownCall{Scope: s, Name: name, Warning: w})
	c.warnings = append(c.warnings, w)
}

func callError(scope string, err error, broken []call.Broken) error {
	if len(broken) > 0 {
		return fmt.Errorf("%s: %v (a \"|\" inside quotes splits the chain, as in Python TTP: see the warning for %s)", scope, err, broken[0].Call)
	}
	return fmt.Errorf("%s: %v", scope, err)
}

// checkMacroKwargs rejects keyword arguments to macro(), which takes macro
// names only (TTP: "macro() got an unexpected keyword argument").
func checkMacroKwargs(scope string, cl *call.Call) error {
	for _, kw := range cl.Kwargs {
		return fmt.Errorf("%s: %s: Python TTP fails with \"macro() got an unexpected keyword argument '%s'\"", scope, cl.Text, kw.Key)
	}
	return nil
}

// checkMacroName checks a match variable's, input's or output's macro():
// Python TTP's is macro(data, macro_name), so it takes exactly one name,
// positional or as macro_name=, and the call raises TypeError otherwise
// (#146).
func checkMacroName(scope string, cl *call.Call) error {
	fail := func(msg string) error {
		return fmt.Errorf("%s: %s: Python TTP fails with \"%s\"", scope, cl.Text, msg)
	}
	named := false
	for _, kw := range cl.Kwargs {
		if kw.Key != "macro_name" {
			return fail(fmt.Sprintf("macro() got an unexpected keyword argument '%s'", kw.Key))
		}
		named = true
	}
	switch {
	case named && len(cl.Args) > 0:
		return fail("macro() got multiple values for argument 'macro_name'")
	case !named && len(cl.Args) == 0:
		return fail("macro() missing 1 required positional argument: 'macro_name'")
	case len(cl.Args) > 1:
		return fail(fmt.Sprintf("macro() takes 2 positional arguments but %d were given", len(cl.Args)+1))
	}
	return nil
}

// checkMacroAttr checks an input's or output's macro attribute, which TTP
// reads as the call macro(value): macro="" and macro="a, b" raise TypeError.
func checkMacroAttr(scope, value string) error {
	cl, err := call.Parse("macro(" + value + ")")
	if err != nil {
		return fmt.Errorf("%s: attribute macro=%q: %v", scope, value, err)
	}
	return checkMacroName(scope+", attribute macro", cl)
}

// MacroName returns the macro name of a call checkMacroName accepted: its
// positional argument or macro_name=, as written (Python TTP doesn't read
// it as a template variable, #147).
func MacroName(cl *call.Call) string {
	if len(cl.Strs) > 0 {
		return cl.Strs[0]
	}
	if v, ok := cl.Kwarg("macro_name"); ok {
		return call.Str(v)
	}
	return ""
}

// MacroAttrName returns the macro name of an input's or output's macro
// attribute (see checkMacroAttr).
func MacroAttrName(value string) string {
	cl, err := call.Parse("macro(" + value + ")")
	if err != nil {
		return ""
	}
	return MacroName(cl)
}

// Calls returns the input's functions= read as calls. The compiler reads
// them; for an input loaded or built by hand they are read on first use,
// and a call that can't be read is left out.
func (in *CompiledInput) Calls() []*call.Call {
	return loadCalls(&in.calls, in.Functions)
}

// Calls returns the output's functions= read as calls (see
// CompiledInput.Calls).
func (out *CompiledOutput) Calls() []*call.Call {
	return loadCalls(&out.calls, out.Functions)
}

// outputCondition is an output's condition= as read (Condition).
type outputCondition struct {
	set        bool
	name, want interface{}
	err        error
}

// Condition returns the output's condition= as Python TTP's
// extract_condition reads it: the arguments of condition(value), the name
// of a template variable and the value it must equal. ok is false when the
// output has no condition, or one with no positional arguments (TTP skips an
// empty condition). A condition without exactly two arguments is an error:
// TTP raises ValueError when the output runs. The compiler reads it; for an
// output loaded or built by hand it is read on first use.
func (out *CompiledOutput) Condition() (name, want interface{}, ok bool, err error) {
	c := out.condition.Load()
	if c == nil {
		c = readCondition(out.Attributes)
		out.condition.CompareAndSwap(nil, c)
		c = out.condition.Load()
	}
	return c.name, c.want, c.set, c.err
}

func readCondition(attrs map[string]string) *outputCondition {
	value, ok := attrs["condition"]
	if !ok {
		return &outputCondition{}
	}
	cl, err := call.Parse("condition(" + value + ")")
	if err != nil {
		return &outputCondition{err: fmt.Errorf("condition=%q: %v", value, err)}
	}
	switch n := len(cl.Args); {
	case n == 0:
		return &outputCondition{}
	case n < 2:
		return &outputCondition{err: fmt.Errorf("condition=%q: Python TTP fails with \"ValueError: not enough values to unpack (expected 2, got %d)\"", value, n)}
	case n > 2:
		return &outputCondition{err: fmt.Errorf("condition=%q: Python TTP fails with \"ValueError: too many values to unpack (expected 2)\"", value)}
	}
	return &outputCondition{set: true, name: cl.Args[0], want: cl.Args[1]}
}

// ReadFormatAttributes reads an output's format_attributes= as Python
// TTP's extract_format_attributes does: the arguments of the first call
// of the chain format_attributes(value). An argument Python TTP fails on,
// a bare word (tablefmt=a.b) too, is an error: TTP logs it and exits when
// the template loads.
func ReadFormatAttributes(value string) (*call.Call, error) {
	calls, err := call.ParseChain("format_attributes(" + value + ")")
	if err != nil {
		return nil, fmt.Errorf("format_attributes=%q: %w", value, err)
	}
	if len(calls) == 0 {
		return &call.Call{Name: "format_attributes"}, nil
	}
	if c := calls[0]; len(c.Notes) > 0 {
		return nil, fmt.Errorf("format_attributes=%q: argument %s is not a Python literal: Python TTP evaluates it as Python, fails and exits when the template loads; quote it to pass it as text", value, c.BareWords[0])
	}
	return calls[0], nil
}

func loadCalls(p *atomic.Pointer[[]*call.Call], chain string) []*call.Call {
	if c := p.Load(); c != nil {
		return *c
	}
	var calls []*call.Call
	for _, part := range call.Split(chain) {
		if cl, err := call.Parse(part); err == nil {
			calls = append(calls, cl)
		}
	}
	p.CompareAndSwap(nil, &calls)
	return *p.Load()
}

// CheckCustomAttrCalls reads the group attributes that name one of the
// custom group functions isCustom reports (CompileOptions.Functions), as
// the group pipeline will read them (name(value)), and returns the first
// that can't be read. The compiler can't check these itself: it doesn't
// know the custom functions. Its warnings (arguments that aren't Python
// literals) are appended to t.Warnings.
func CheckCustomAttrCalls(t *CompiledTemplate, isCustom func(name string) bool) error {
	var check func(g *CompiledGroup) error
	check = func(g *CompiledGroup) error {
		for name, value := range g.Attributes {
			if slices.Contains(BuiltinAttrGroupFunctions, name) || NonFunctionGroupAttrs[name] || !isCustom(name) {
				continue
			}
			cl, err := call.Parse(name + "(" + value + ")")
			if err != nil {
				return fmt.Errorf("group %q: attribute %s=%q: %v", g.Name, name, value, err)
			}
			for _, n := range cl.Notes {
				t.Warnings = append(t.Warnings, fmt.Sprintf("group %q, attribute %s: %s", g.Name, name, n))
			}
		}
		for _, child := range g.Groups {
			if err := check(child); err != nil {
				return err
			}
		}
		return nil
	}
	for _, g := range t.Groups {
		if err := check(g); err != nil {
			return err
		}
	}
	return nil
}

// CustomOutputSetting reports whether an output setting of this name runs
// as the custom output function of that name, as Python TTP's
// get_attributes runs any setting that names an output function: every
// setting but functions and the ones TTP reads itself (name, returner,
// filename, format_attributes, path, headers and condition, in any case).
// format and load aren't either: TTP gives every output them, so it would
// run a custom function of that name on every output.
func CustomOutputSetting(name string) bool {
	switch strings.ToLower(name) {
	case "name", "returner", "filename", "format_attributes", "path", "headers", "condition":
		return false
	}
	return name != "functions" && name != "format" && name != "load"
}

// CheckCustomOutputAttrCalls reads the output settings that name one of the
// custom output functions isCustom reports (CompileOptions.Functions) and
// that aren't a built-in output function's (those are read when the
// template compiles), as the output will run them (name(value)), and
// returns the first that can't be read, as Python TTP exits when it can't
// read one. Its warnings (arguments that aren't Python literals) are
// appended to t.Warnings.
func CheckCustomOutputAttrCalls(t *CompiledTemplate, isCustom func(name string) bool) error {
	for i, out := range t.Outputs { // a child <template>'s too
		scope := fmt.Sprintf("output %q", out.Name)
		if out.Name == "" {
			scope = fmt.Sprintf("output %d", i+1)
		}
		for _, name := range out.SettingOrder {
			if parser.OutputFuncAttrs[name] || !CustomOutputSetting(name) || !isCustom(name) {
				continue
			}
			cl, err := OutputAttrCall(out, name)
			if err != nil {
				return fmt.Errorf("%s: %w", scope, err)
			}
			for _, n := range cl.Notes {
				t.Warnings = append(t.Warnings, fmt.Sprintf("%s, setting %s: %s", scope, name, n))
			}
		}
	}
	return nil
}

// groupOptionNames are the group attributes TTP's _group_class reads as
// options, in any case (get_attributes); every other attribute is a group
// function call by that exact name.
var groupOptionNames = map[string]bool{
	"method": true, "input": true, "output": true, "name": true,
	"default": true, "chain": true, "functions": true,
}

// GroupAttrExtensions are the group attributes only gottp reads: yang=
// (YANG validation), keys= (ParseResult.KeyFields) and delete=, gottp's
// alias of the group function del.
var GroupAttrExtensions = map[string]bool{"yang": true, "keys": true, "delete": true}

// UnknownGroupAttr reports whether a group attribute is none of TTP's group
// options (in any case), TTP's group functions (by its exact name) or
// gottp's own attributes (GroupAttrExtensions). Python TTP calls such an
// attribute as a group function of that name, and fails the parse with
// KeyError when the group saves a record (#298): Contains=, Void=, foo=.
// A custom group function of that name (CompileOptions.Functions,
// ParseOptions.Functions) runs instead.
func UnknownGroupAttr(name string) bool {
	if groupOptionNames[strings.ToLower(name)] || GroupAttrExtensions[name] {
		return false
	}
	return !slices.Contains(ttpFunctionNames[ScopeGroup], name)
}

// UnknownGroupAttrError is the error a group attribute UnknownGroupAttr
// reports fails the parse with when the group saves a record, as Python
// TTP's does.
func UnknownGroupAttrError(name string) error {
	return fmt.Errorf("KeyError: %s", pyStrRepr(name))
}

// pyStrRepr is Python's repr of a str of printable characters.
func pyStrRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}

// unknownGroupAttrWarning is the compile warning for an attribute
// UnknownGroupAttr reports.
func unknownGroupAttrWarning(scope, name string) string {
	msg := fmt.Sprintf("%s: attribute %s= is not a group option or a group function: Python TTP calls it as the group function %q and fails the parse with \"%v\" when the group saves a record, and so does gottp", scope, name, name, UnknownGroupAttrError(name))
	candidates := append([]string(nil), ttpFunctionNames[ScopeGroup]...)
	for opt := range groupOptionNames {
		candidates = append(candidates, opt)
	}
	slices.Sort(candidates)
	if lower := strings.ToLower(name); lower != name && slices.Contains(ttpFunctionNames[ScopeGroup], lower) {
		return msg + fmt.Sprintf("; TTP reads group function names in lower case only: write %s=", lower)
	}
	if similar := call.Guess(name, candidates); len(similar) > 0 {
		msg += "; the most similar: " + strings.Join(similar, ", ")
	}
	return msg
}

// NonFunctionGroupAttrs are group attributes that are never a custom group
// function.
var NonFunctionGroupAttrs = map[string]bool{
	"name": true, "input": true, "method": true, "output": true, "default": true,
	"chain": true, "functions": true, "macro": true,
}

// cutWarning is the warning for a variable that comes after the {{ _start_ }}
// or {{ _end_ }} its line's regex is cut at (pattern.CutVariables). It says
// what the variable gets, as in Python TTP: nothing on a _start_ line (the
// line starts an empty record); on an _end_ line with no capture left, the
// whole matched line, newline first (TTP's check_matches with an empty
// groupdict); otherwise nothing.
func cutWarning(scope string, cp *pattern.CompiledPattern, indicator, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, line %q: variable %q comes after {{ %s }}, where the line's regex ends (as in Python TTP), so it isn't captured from the data", scope, strings.TrimSpace(cp.Original), name, indicator)
	if indicator == pattern.IndicatorEnd && cp.WholeMatch {
		fmt.Fprintf(&b, ". The line has no capture left, so, as in Python TTP, %q and _end_ are set to the whole matched line with a newline first (\"\\n exit\" for a line \" exit\")", name)
	} else {
		fmt.Fprintf(&b, ": it gets no value from the line")
	}
	v := cp.Variables[name]
	if v != nil && hasFunction(v, "default") {
		if indicator == pattern.IndicatorEnd && cp.WholeMatch {
			b.WriteString("; its default() value still applies to a record without such a line")
		} else {
			b.WriteString("; its default() value still applies")
		}
	}
	if indicator == pattern.IndicatorEnd && lineProfile(cp).Action != ActionEnd {
		b.WriteString(". The variable also makes the line an ordinary line, so it no longer ends the group")
	}
	if name == pattern.IndicatorLine {
		fmt.Fprintf(&b, ". To keep the rest of the line, capture it in a named variable instead: {{ rest | ORPHRASE | %s }}", indicator)
	} else {
		fmt.Fprintf(&b, ". Move {{ %s }} to the end of the line, or make it a function of the variable ({{ %s | %s }})", indicator, name, indicator)
	}
	return b.String()
}

// hasFunction reports whether v has a function named fn.
func hasFunction(v *pattern.MatchVariable, fn string) bool {
	for _, f := range v.Functions {
		if pattern.FunctionName(f) == fn {
			return true
		}
	}
	return false
}

// uncalledSetWarnings warns about each set() call Python's binding rejects
// on a line whose set() TTP never calls (pattern.CompiledPattern.
// SetUncalled): gottp skips it, so the variable isn't set (#352).
func (c *callChecker) uncalledSetWarnings(scope string, cp *pattern.CompiledPattern) {
	if !cp.SetUncalled {
		return
	}
	for _, name := range variableNames(cp) {
		v := cp.Variables[name]
		if v == nil || !v.HasSet {
			continue
		}
		vc := v.Calls()
		for i, cl := range vc.All {
			if b := vc.AllBound[i]; cl.Name == "set" && b != nil && b.Err != nil {
				c.warnings = append(c.warnings, fmt.Sprintf("%s, match variable %q: %s is skipped: Python TTP never calls a set() on a line with a capturing variable, and its call would raise %v", scope, name, cl.Text, b.Err))
			}
		}
	}
}

// conditionalSetWarning warns about a set() variable on a line with text
// that a capturing variable comes before (#154). TTP's conditional set
// compares the whole matched text with the line's text, which that
// variable's value makes differ, so TTP never sets it; gottp sets it
// whenever the line matches, and keeps doing so on purpose (real templates
// rely on it).
func conditionalSetWarning(scope string, cp *pattern.CompiledPattern) string {
	if strings.TrimSpace(variableSyntax.ReplaceAllString(cp.Original, "")) == "" {
		return "" // an unconditional set(): a group default
	}
	if cp.SetRejects {
		return setRejectsWarning(scope, cp)
	}
	before := ""
	for _, name := range cp.VariableOrder {
		v := cp.Variables[name]
		if v == nil {
			continue
		}
		// {{ ignore }} matches text without saving it, which makes the
		// matched text differ from the line's text just as a capturing
		// variable does.
		if name == pattern.VarIgnore {
			before = name
			continue
		}
		if pattern.IsNonCapturingVar(name) || hasFunction(v, "ignore") {
			continue
		}
		if hasFunction(v, "set") {
			if before != "" {
				return fmt.Sprintf("%s, line %q: not portable to Python TTP: gottp sets %q whenever the line matches, but TTP never does, because %q comes before it on the line (TTP's set() on a line with text applies only when the matched line is exactly that text)", scope, strings.TrimSpace(cp.Original), name, before)
			}
			continue
		}
		before = name
	}
	return ""
}

// setRejectsWarning is the warning for a line that rejects every match
// (pattern.CompiledPattern.SetRejects, #588): a name's last use has set()
// and an earlier use captures.
func setRejectsWarning(scope string, cp *pattern.CompiledPattern) string {
	name := ""
	seen := map[string]bool{}
	for _, loc := range variableSyntax.FindAllStringSubmatchIndex(cp.Original, -1) {
		n, _, _ := strings.Cut(cp.Original[loc[2]:loc[3]], "|")
		n = strings.TrimSpace(n)
		if seen[n] && pattern.IsSetVariable(cp.Original[loc[2]:loc[3]], cp.Variables) {
			name = n
			break
		}
		seen[n] = true
	}
	return fmt.Sprintf("%s, line %q: line never matches: %q is used twice and its last use has set(), so the value its first use captures goes through set(), whose check of the line's text never passes, as in Python TTP; name the set() variable differently, or drop it", scope, strings.TrimSpace(cp.Original), name)
}

// ttpVariable is Python TTP's test for a variable on a template line
// (group.get_regexes): a line it doesn't match has no variable.
var ttpVariable = regexp.MustCompile(`{{([\S\s]+?)}}`)

// noVariableWarning is the warning for a template line with no {{ }}
// variable, or "" for another line (#430). Python TTP skips such a line, so
// it never matches, and logs "variable not found in line"; gottp skips it
// too. Blank lines and ## comments are no template lines, as in TTP.
func noVariableWarning(scope string, cp *pattern.CompiledPattern) string {
	line := strings.TrimRight(cp.Original, " \t\r\n")
	if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimLeft(line, " \t"), "##") || ttpVariable.MatchString(line) {
		return ""
	}
	return fmt.Sprintf("%s, line %q: line has no variables and never matches; add {{ _start_ }} to match it as literal text (Python TTP skips it too, and logs \"variable not found in line\")", scope, strings.TrimSpace(line))
}

// exactVariable reports whether cp has a standalone {{ _exact_ }} or
// {{ _exact_space_ }}, which Python TTP reads as a match variable of that
// name: a WORD variable the line needs and the results get, or, on a line
// whose regex is cut before it with no capture left (a set() line), the
// whole matched line. gottp reads it as an indicator that only keeps the
// line's digits (or spaces) exact, captures nothing and needs no space
// before it (#160).
func exactVariable(cp *pattern.CompiledPattern) bool {
	return cp.Variables[pattern.IndicatorExact] != nil || cp.Variables[pattern.IndicatorExactSpace] != nil
}

// exactVariableWarning is the one warning for a template's lines with a
// standalone {{ _exact_ }} or {{ _exact_space_ }} (exactVariable), or ""
// for none.
func exactVariableWarning(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	more := ""
	if len(lines) > 1 {
		more = fmt.Sprintf(" (and %d more lines)", len(lines)-1)
	}
	return fmt.Sprintf("%s%s: not portable to Python TTP: TTP reads a standalone {{ _exact_ }} (or {{ _exact_space_ }}) as a WORD variable of that name, so the line needs another word and the results get it (after a set(), the whole line); gottp reads it as an indicator (#160)", lines[0], more)
}

// afterSet reports whether cp, a line with text, has text or a variable
// other than set() and indicators ({{ _start_ }}, {{ _exact_ }}) after its
// first set() variable (#213, #338). TTP cuts such a line's regex at the
// set() variable, so the line matches data that ends there and the later
// variables capture nothing; gottp keeps matching the whole line and
// capturing (gottp extension). An indicator after the set() changes
// nothing TTP matches. {{ ignore }} counts, since it still changes which
// lines gottp matches. A set() a chain() brings in counts as set().
func afterSet(cp *pattern.CompiledPattern) bool {
	if cp.SetRejects {
		return false // TTP's regex, cut at the set() variable (#588)
	}
	line := cp.Original
	if strings.TrimSpace(variableSyntax.ReplaceAllString(line, "")) == "" {
		return false // an unconditional set(): a group default
	}
	locs := variableSyntax.FindAllStringSubmatchIndex(line, -1)
	for k, loc := range locs {
		if !pattern.IsSetVariable(line[loc[2]:loc[3]], cp.Variables) {
			continue
		}
		prev := loc[1]
		for _, next := range locs[k+1:] {
			if strings.TrimSpace(line[prev:next[0]]) != "" {
				return true
			}
			inner := line[next[2]:next[3]]
			if !pattern.IsSetVariable(inner, cp.Variables) && !pattern.IsLineIndicator(inner) {
				return true
			}
			prev = next[1]
		}
		return strings.TrimSpace(line[prev:]) != ""
	}
	return false
}

// afterSetWarning is the one warning for a template's lines with text or a
// variable after a set() variable (afterSet), or "" for none.
func afterSetWarning(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	more := ""
	if len(lines) > 1 {
		more = fmt.Sprintf(" (and %d more lines)", len(lines)-1)
	}
	return fmt.Sprintf("%s%s: not portable to Python TTP: gottp matches the text and variables after a set() variable on a line with text, but TTP ends the line's regex at the set() variable, so the two can match different lines and give different values (#338)", lines[0], more)
}

// UnportedOutput returns the error for an output that uses a Python TTP
// output feature gottp doesn't port: format="n2g" with the drawio module,
// an algo layout or a diagram method other than from_list and from_dict
// (n2g.Check). The compiler warns about it and the parse fails, rather
// than skip it and return the results unformatted.
func UnportedOutput(out *CompiledOutput) error {
	if out.Format != "n2g" {
		return nil
	}
	settings := out.Settings
	if settings == nil {
		settings = map[string]interface{}{}
		for k, v := range out.Attributes {
			settings[k] = v
		}
	}
	return n2g.Check(settings)
}

// UsesValidateYangson reports whether out runs the output function
// validate_yangson: as an attribute (or a setting in the tag's body) or
// in its functions.
func UsesValidateYangson(out *CompiledOutput) bool {
	if _, ok := out.Attributes["validate_yangson"]; ok {
		return true
	}
	for _, cl := range out.Calls() {
		if cl.Name == "validate_yangson" {
			return true
		}
	}
	return false
}

// checkFormat warns about an output whose format names no formatter, which
// Python TTP logs ("output.run: unsupported formatter") and skips, so the
// output's data goes through unformatted (#273). A custom output function
// or formatter of that name (CompileOptions, ParseOptions) is used as the
// formatter, so the warning is an UnknownCall (ScopeFormatter) the caller
// drops for it. format="" is
// warned about too, as TTP logs "unsupported formatter ”".
func (c *callChecker) checkFormat(scope string, out *CompiledOutput) {
	if _, written := out.Setting("format"); !written || output.IsFormatter(out.Format) {
		return
	}
	w := fmt.Sprintf("%s: unknown output format %q, which Python TTP logs and skips, so the output's data goes through unformatted; TTP's formatters are %s", scope, out.Format, strings.Join(output.FormatterNames(), ", "))
	c.unknown = append(c.unknown, UnknownCall{Scope: ScopeFormatter, Name: out.Format, Warning: w})
	c.warnings = append(c.warnings, w)
}

// checkOutputFormat fails the compile for a format="jinja2" template that
// doesn't compile or uses Jinja2 that gottp doesn't support.
func checkOutputFormat(scope string, out *CompiledOutput) error {
	if out.Format == "jinja2" {
		text := out.JinjaTemplate()
		if text == "" {
			return fmt.Errorf("%s: format=\"jinja2\" needs the Jinja2 template in the output tag's text (Python TTP raises TypeError: Can't compile non template nodes)", scope)
		}
		if _, err := jinja2.Compile(text); err != nil {
			return fmt.Errorf("%s: format=\"jinja2\": %w", scope, err)
		}
	}
	return nil
}

// JinjaTemplate returns the template of a format="jinja2" output: its
// TagLoad, the body's text, as Python TTP's jinja2 formatter renders the
// output's tag_load (the body is loaded as text for format="jinja2").
func (out *CompiledOutput) JinjaTemplate() string {
	text, _ := out.TagLoad.(string)
	return text
}

// OutputAttrCall reads output attribute name, an output function written
// as an attribute (deepdiff="var_before='before'"), as the call
// name(value), as Python TTP's extract_function does.
func OutputAttrCall(out *CompiledOutput, name string) (*call.Call, error) {
	c, err := call.Parse(name + "(" + out.Attributes[name] + ")")
	if err != nil {
		return nil, fmt.Errorf("output function %s=%q: %w", name, out.Attributes[name], err)
	}
	if len(c.Notes) > 0 {
		// A bare word Python TTP fails to evaluate (a.b, a b): TTP's
		// get_attributes logs the error and exits. A match variable's
		// argument keeps its text with a warning; an output setting's
		// would be a path or key that isn't TTP's, so it fails.
		return nil, fmt.Errorf("output function %s=%q: argument %s is not a Python literal: Python TTP evaluates it as Python, fails and exits; quote it to pass it as text", name, out.Attributes[name], c.BareWords[0])
	}
	return c, nil
}

// unquotedSformat is the warning for an sformat call whose format string
// is written without quotes (sformat="{x}-{x}, y"), or "" for any other
// call. Python TTP evaluates the unquoted text as a Python expression ({x}
// is a set) and fails; gottp formats with the text.
func unquotedSformat(cl *call.Call) string {
	if cl.Name != "sformat" || len(cl.Notes) == 0 || len(cl.Args) == 0 {
		return ""
	}
	f, ok := cl.Args[0].(string)
	open := strings.IndexByte(cl.Text, '(')
	if !ok || !strings.Contains(f, "{") || open < 0 {
		return ""
	}
	if first := strings.TrimSpace(cl.Text[open+1:]); strings.HasPrefix(first, `"`) || strings.HasPrefix(first, "'") {
		return ""
	}
	return fmt.Sprintf("%s: not portable to Python TTP: the format string must be quoted (sformat(%q, ...)); Python TTP evaluates %s as a Python expression and fails, while gottp formats with its text", cl.Text, f, f)
}

// nameFunctionWarning is the compile warning of a match variable named
// like a function of TTP's extract_functions table (#779): TTP looks the
// name up there and runs the function, written as fn (the variable's name
// as the template writes it, with any arguments). gottp runs it too; where
// gottp's result still differs from TTP's, the warning says how.
func nameFunctionWarning(scope, name, fn string) string {
	effect := ""
	switch {
	case name == "chain":
		effect = fmt.Sprintf("it brings in the functions of the template variable it names, as a written %s does", fn)
	case fn != name && name == "default":
		effect = fmt.Sprintf("the variable gets the group default %s gives; unlike a written default(), it doesn't change the variable's regex, which stays a word, as in TTP", fn)
	case fn != name:
		effect = fmt.Sprintf("it runs %s before the functions written after it", fn)
	case name == "default":
		effect = `the variable gets the group default "None", so a record whose line doesn't match has default: "None"; unlike a written default(), it doesn't change the variable's regex, which stays a word, as in TTP`
	case name == "set":
		effect = "set() without a value captures nothing, and on a line with no other variable it fails, without text when the template loads (IndexError) and with text when the line matches (TypeError); after a capturing variable TTP's regex ends at the variable, so the line matches only data that ends there, where gottp keeps matching the whole line (its extension for a set() TTP's binding rejects)"
	case name == "re":
		effect = `re() without a regex: the variable's regex is the text "re" (or the template variable re), so it matches only that`
	case name == "contains":
		effect = "contains() without a pattern rejects every value, so the line never matches"
	case name == "joinmatches":
		effect = "joinmatches() joins the variable's matches into one value"
	default:
		effect = name + "() without an argument fails the parse (TypeError) when the line matches"
	}
	return fmt.Sprintf("%s: a match variable named %s runs %s in Python TTP, which looks the name up in its function table, and in gottp: %s; rename the variable to capture a plain value", scope, name, callText(fn), effect)
}

// callText writes fn as a call: "default" as "default()".
func callText(fn string) string {
	if strings.Contains(fn, "(") {
		return fn
	}
	return fn + "()"
}
