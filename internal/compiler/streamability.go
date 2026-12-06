package compiler

import (
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// streamableGroupFunctions lists the group-level functions (the ones in
// CompiledGroup.Functions) that operate per-record and are therefore safe
// in streaming mode. The allowlist approach is conservative — any group
// function not in this set makes the group non-streamable, so unknown
// functions fail closed rather than open.
//
// macro is per-record: Python TTP runs a chain macro() on each record, and
// Parse and the stream path run the same per-record steps
// (internal/compiled/pipeline.go), so they agree.
//
// Aggregating functions deliberately excluded:
//   - itemize: builds a dict of records keyed by a field, needs the full set
//   - expand:  reshapes the result list structure
var streamableGroupFunctions = map[string]bool{
	"contains":     true,
	"containsall":  true,
	"contains_val": true,
	"exclude":      true,
	"excludeall":   true,
	"exclude_val":  true,
	"equal":        true,
	"set":          true,
	"record":       true,
	"to_int":       true,
	"to_ip":        true,
	"sformat":      true,
	"cerberus":     true,
	"validate":     true,
	"delete":       true,
	"del":          true,
	"macro":        true,
}

// attributeGroupFunctions are the group functions parseGroup applies when
// they are given as group attributes (contains="ip", record="vrf", ...).
// parseGroupStream applies only the chain/functions attribute and the group
// macro, so a streamable group may use none of these.
var attributeGroupFunctions = []string{
	"containsall", "contains", "del", "delete", "exclude", "excludeall", "equal",
	"to_int", "contains_val", "exclude_val", "sformat", "itemize", "set",
	"expand", "items2dict", "to_ip", "record", "lookup",
}

// parseGroupFunctionNames returns the names of the functions in a group's
// functions= or chain= attribute, read as the group pipeline reads them
// (package call): the chain is split on every "|", and a part that isn't a
// call the pipeline can read is skipped, as the pipeline skips it. So is a
// name no group function can have (the "[" of a <vars> list the loader
// kept as a string): the pipeline finds no function by that name.
func parseGroupFunctionNames(functions string) []string {
	var names []string
	for _, part := range call.Split(functions) {
		if c, err := call.Parse(part); err == nil && isFunctionName(c.Name) {
			names = append(names, c.Name)
		}
	}
	return names
}

// isFunctionName reports whether s can name a group function: a letter or
// '_' followed by letters, digits, '_', '-' or '.'.
func isFunctionName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
		case i > 0 && (r == '-' || r == '.' || (r >= '0' && r <= '9')):
		default:
			return false
		}
	}
	return true
}

// ResolveGroupChain returns the function strings a group's chain= (or
// functions=) attribute names, resolved the way the group pipeline
// resolves them at parse time: if the attribute is the name of a variable in
// vars, a string value is the chain and a list value is one function per
// string item; otherwise the attribute text is the chain. Each returned
// string may still hold several "|"-separated functions.
func ResolveGroupChain(g *CompiledGroup, vars map[string]interface{}) []string {
	chain := g.Chain
	if chain == "" {
		chain = g.Functions
	}
	if chain == "" {
		return nil
	}
	if v, ok := vars[chain]; ok {
		switch val := v.(type) {
		case string:
			return []string{val}
		case []interface{}:
			var items []string
			for _, item := range val {
				if s, ok := item.(string); ok {
					items = append(items, s)
				}
			}
			return items
		}
	}
	return []string{chain}
}

// NonStreamableChainReasons returns one reason for each function in the
// group's resolved chain (see ResolveGroupChain) that is not in the
// streamable allowlist.
func NonStreamableChainReasons(g *CompiledGroup, vars map[string]interface{}) []string {
	var reasons []string
	for _, item := range ResolveGroupChain(g, vars) {
		for _, fn := range parseGroupFunctionNames(item) {
			if !streamableGroupFunctions[fn] {
				reasons = append(reasons, fmt.Sprintf("group %q uses group function %q which is not in the streamable allowlist", g.Name, fn))
			}
		}
	}
	return reasons
}

// hasStartIndicator returns true if some line of the group asks to start a
// record itself (_start_ or _headers_), per the group's indicator profile.
func hasStartIndicator(g *CompiledGroup) bool {
	return g.Profile().HasIndicatedStart()
}

// allPatternsAnchored returns true if every pattern in the group has
// regex anchors (^ or $), meaning each pattern matches at most one line.
func allPatternsAnchored(g *CompiledGroup) bool {
	if len(g.Patterns) == 0 {
		return false
	}
	for _, p := range g.Patterns {
		if !p.HasAnchors {
			return false
		}
	}
	return true
}

// hasAnyJoinMatches returns true if any variable in any pattern uses
// the joinmatches function (which aggregates across records).
func hasAnyJoinMatches(g *CompiledGroup) bool {
	for _, p := range g.Patterns {
		for _, v := range p.Variables {
			if v.HasJoinMatches {
				return true
			}
		}
	}
	return false
}

// countedVars returns the variables the count calls of groups (and their
// descendants) add to: var= (or the first argument) and globvar= (or the
// second).
func countedVars(groups []*CompiledGroup) map[string]bool {
	var out map[string]bool
	var walk func(g *CompiledGroup)
	walk = func(g *CompiledGroup) {
		for _, p := range g.Patterns {
			for _, v := range p.Variables {
				for _, c := range v.Calls().All {
					if c.Name != "count" {
						continue
					}
					for _, name := range countTargets(c) {
						if out == nil {
							out = make(map[string]bool)
						}
						out[name] = true
					}
				}
			}
		}
		for _, child := range g.Groups {
			walk(child)
		}
	}
	for _, g := range groups {
		walk(g)
	}
	return out
}

// countTargets returns the variables one count call adds to.
func countTargets(c *call.Call) []string {
	var out []string
	for i, key := range [...]string{"var", "globvar"} {
		var v interface{}
		if kv, ok := c.Kwarg(key); ok {
			v = kv
		} else if i < len(c.Args) {
			v = c.Args[i]
		} else {
			continue
		}
		if name := call.Str(v); name != "" && name != "None" {
			out = append(out, name)
		}
	}
	return out
}

// countReader returns how g reads one of the counted variables, or "": a
// default naming it, a match function argument naming it (set("c") on a
// matched line, say; count's own targets excepted), a dynamic path naming
// it, or a group function attribute mentioning it (a functions= or chain=
// naming a template variable reads the functions the variable holds,
// #221). In Parse the variable holds its total
// (every line of the datum matched first, as in TTP's run_re) when it is
// read; ParseStream reads it line by line, so such a group doesn't stream.
// A count nobody reads streams: count keeps the matched value. ParseStream
// never emits <vars name> results, so a tag saving the total doesn't
// matter.
func countReader(g *CompiledGroup, counted map[string]bool, vars map[string]interface{}) string {
	for k, v := range g.Defaults {
		if s, ok := v.(string); ok && counted[s] {
			return fmt.Sprintf("default of %q names it (%q)", k, s)
		}
	}
	for _, p := range g.Patterns {
		for _, name := range p.VariableOrder {
			v := p.Variables[name]
			if v == nil {
				continue
			}
			for _, c := range v.Calls().All {
				// A macro() argument names a macro, not a variable (#147).
				if c.Name == "macro" {
					continue
				}
				targets := map[string]bool{}
				switch c.Name {
				case "count":
					for _, t := range countTargets(c) {
						targets[t] = true
					}
				case "record":
					// record()'s last argument is the variable it writes.
					if len(c.Strs) > 0 {
						targets[c.Strs[len(c.Strs)-1]] = true
					}
				}
				args := append([]interface{}{}, c.Args...)
				for _, kw := range c.Kwargs {
					args = append(args, kw.Value)
				}
				for _, a := range args {
					if s, ok := a.(string); ok && counted[s] && !targets[s] {
						return fmt.Sprintf("variable %q's %s() reads %q", v.Name, c.Name, s)
					}
				}
			}
		}
	}
	for _, m := range dynPathVarRe.FindAllStringSubmatch(g.Name, -1) {
		if counted[m[1]] {
			return fmt.Sprintf("its path names %q", m[1])
		}
	}
	attrs := make([]string, 0, len(g.Attributes))
	for attr := range g.Attributes {
		if !nonReadingGroupAttrs[attr] && attr != "functions" && attr != "chain" {
			attrs = append(attrs, attr)
		}
	}
	sort.Strings(attrs)
	for _, attr := range attrs {
		if name := firstMentioned(g.Attributes[attr], counted); name != "" {
			return fmt.Sprintf("its %s= attribute mentions %q", attr, name)
		}
	}
	// A chain= or functions= naming a template variable runs the
	// functions the variable holds.
	for _, text := range groupFunctionTexts(g, vars) {
		if name := firstMentioned(text, counted); name != "" {
			return fmt.Sprintf("its functions mention %q", name)
		}
	}
	return ""
}

// markCountReaders makes each top group (or descendant) that reads a
// variable some group's count adds to, or a match record() writes,
// non-streamable (countReader).
func markCountReaders(groups []*CompiledGroup, vars map[string]interface{}) {
	counted := countedVars(groups)
	// A match record() writes the input's variables too, and Parse reads
	// them once every group matched (FinishAfterAllMatched), so its
	// readers don't stream either. A group record= is refused by rule 6.
	if matchWritten, _ := WrittenVars(groups, vars); len(matchWritten) > 0 {
		if counted == nil {
			counted = make(map[string]bool, len(matchWritten))
		}
		for k := range matchWritten {
			counted[k] = true
		}
	}
	if counted == nil {
		return
	}
	var walk func(g *CompiledGroup)
	walk = func(g *CompiledGroup) {
		if how := countReader(g, counted, vars); how != "" {
			g.NonStreamableReasons = append(g.NonStreamableReasons, fmt.Sprintf("group %q reads a variable count or record() writes: %s (its value is known only after the whole input)", g.Name, how))
			g.Streamable = false
		}
		for _, child := range g.Groups {
			walk(child)
		}
	}
	for _, g := range groups {
		walk(g)
	}
}

// analyzeStreamability runs the strict streamability check defined in
// docs/superpowers/specs/2026-04-27-streaming-parsegroup-design.md and
// populates g.Streamable, g.NonStreamableReasons, and g.NormalizedPath.
//
// Each failed rule contributes one reason. Order matches the spec for
// reviewability.
//
// vars are the template's <vars>, used to resolve a chain= or functions=
// attribute that names a template variable.
func analyzeStreamability(g *CompiledGroup, vars map[string]interface{}) {
	name := g.Name
	if g.PathChar != "" && g.PathChar != "." {
		// The callback's path is TTP's group name: the path split on the
		// pathchar, joined with ".".
		name = strings.Join(g.SplitPath(name), ".")
	}
	g.NormalizedPath = strings.TrimSuffix(name, "*")
	if g.NormalizedPath == "_anonymous_" {
		// The implicit group of a template without group tags is named
		// "_anonymous_", as in Python TTP (#62). It streams like an unnamed
		// <group>, with an empty path.
		g.NormalizedPath = ""
	}

	var reasons []string

	// Rule 1: top-level only in v1.
	if g.IsNested {
		reasons = append(reasons, fmt.Sprintf("group %q is nested (nested groups deferred to v2)", g.Name))
	}

	// Rule 2: no nested children in v1.
	if len(g.Groups) > 0 {
		reasons = append(reasons, fmt.Sprintf("group %q has %d nested child group(s) (deferred to v2)", g.Name, len(g.Groups)))
	}

	// Rule 3: no joinmatches anywhere in the group's variables.
	if hasAnyJoinMatches(g) {
		// Find which variable for a clearer message.
		for _, p := range g.Patterns {
			for _, v := range p.Variables {
				if v.HasJoinMatches {
					reasons = append(reasons, fmt.Sprintf("group %q variable %q uses joinmatches (aggregates across records)", g.Name, v.Name))
					goto joinmatchesDone
				}
			}
		}
	joinmatchesDone:
	}

	// A group reading a variable that a count adds to is rejected by
	// markCountReaders, which sees every group of the template.

	// Rule 4: must have a record boundary, and the stream path matches line
	// by line, so every pattern must be line-anchored.
	if !allPatternsAnchored(g) {
		if !hasStartIndicator(g) {
			reasons = append(reasons, fmt.Sprintf("group %q has no record boundary: no _start_ indicator and not all patterns are line-anchored", g.Name))
		} else {
			reasons = append(reasons, fmt.Sprintf("group %q has a pattern that is not line-anchored (the stream path matches line by line)", g.Name))
		}
	}

	// Rule 5: group functions (functions= or chain=; parseGroup uses chain
	// when both are set) must all be in the streamable allowlist. A chain
	// naming a template variable is resolved against the template's <vars>
	// first, as the group pipeline does; ParseStream repeats the check
	// with the parse's vars, which can override them.
	reasons = append(reasons, NonStreamableChainReasons(g, vars)...)

	// Rules 6-13 reject the group features parseGroup applies and
	// parseGroupStream does not (#130), so a template either streams with
	// the records Parse would give or fails up front.

	// Rule 6: group functions given as attributes (contains="ip", record=...).
	for _, attr := range attributeGroupFunctions {
		if v, ok := g.Attributes[attr]; ok && (v != "" || attr == "expand") {
			reasons = append(reasons, fmt.Sprintf("group %q uses the %s= attribute, which streaming does not apply", g.Name, attr))
		}
	}

	// Rule 7: default= fills in missing variables (and makes a record when
	// nothing matched).
	if v := g.Attributes["default"]; v != "" {
		reasons = append(reasons, fmt.Sprintf("group %q uses the default= attribute, which streaming does not apply", g.Name))
	}

	// Rule 8: a void group's records are not part of the result.
	if v, ok := g.Attributes["void"]; ok && (v == "" || v == "true" || v == "True" || v == "TRUE") {
		reasons = append(reasons, fmt.Sprintf("group %q is void (its records are not returned by Parse)", g.Name))
	}

	// Rule 9: defaults from set() on a line without other text. A
	// default() after the set() replaces its value (#580), so the rule
	// reads the lines.
	hasSetOnly := false
	for _, p := range g.Patterns {
		hasSetOnly = hasSetOnly || p.UnconditionalSet
	}
	if len(g.Defaults) > 0 || hasSetOnly {
		reasons = append(reasons, fmt.Sprintf("group %q has set() defaults on a line without text, which streaming does not apply", g.Name))
	}

	// Rule 10: method="table" keeps only the first pattern per line.
	if g.Method == "table" {
		reasons = append(reasons, fmt.Sprintf("group %q uses method=\"table\", which streaming does not implement", g.Name))
	}

	// Rule 11: a dynamic path is resolved per record, and its variables are
	// removed from the records.
	if strings.Contains(g.Name, "{{") {
		reasons = append(reasons, fmt.Sprintf("group %q has a dynamic path, which streaming does not resolve", g.Name))
	}

	// Rule 12: a match variable lookup() reading parse results (template=
	// or group=, #306) needs the results of the inputs parsed before,
	// which streaming doesn't keep.
	if v := resultsLookupVariable(g); v != "" {
		reasons = append(reasons, fmt.Sprintf("group %q variable %q uses lookup() with template= or group=, which reads results streaming does not keep", g.Name, v))
	}

	// A start line with default() makes a record of defaults when the group
	// matches nothing; parseGroupStream gives that record too.

	g.NonStreamableReasons = reasons
	g.Streamable = len(reasons) == 0
}

// analyzeStreamabilityRecursive runs analyzeStreamability on a group and
// all its descendants. Called by the compiler after group assembly.
func analyzeStreamabilityRecursive(g *CompiledGroup, vars map[string]interface{}) {
	analyzeStreamability(g, vars)
	for _, child := range g.Groups {
		analyzeStreamabilityRecursive(child, vars)
	}
}

// computeTemplateStreamable sets t.Streamable = true iff every top-level
// group is streamable.
func computeTemplateStreamable(t *CompiledTemplate) {
	t.Streamable = true
	for _, g := range t.Groups {
		if !g.Streamable {
			t.Streamable = false
			return
		}
	}
}

// markGroupPathCollisions makes a top group not streamable when another
// top group with a different literal name has the same result path
// (foo and foo*, foo*.bar and foo.bar, foo and foo**): ParseStream names
// a record's group by its path, which would then name two groups, and
// Parse merges their results. Python TTP accepts such a template, and so
// does Parse (#315). Groups with the same literal name (the deliberate
// alternative-pattern synthesis) don't collide, and child groups, which
// never stream, aren't compared.
func markGroupPathCollisions(t *CompiledTemplate) {
	names := map[string]map[string]bool{}
	for _, g := range t.Groups {
		if g.IsNested {
			continue
		}
		key := resultPathKey(g.NormalizedPath)
		if names[key] == nil {
			names[key] = map[string]bool{}
		}
		names[key][g.Name] = true
	}
	for _, g := range t.Groups {
		key := resultPathKey(g.NormalizedPath)
		if g.IsNested || len(names[key]) < 2 {
			continue
		}
		others := make([]string, 0, len(names[key])-1)
		for n := range names[key] {
			if n != g.Name {
				others = append(others, n)
			}
		}
		sort.Strings(others)
		g.NonStreamableReasons = append(g.NonStreamableReasons, fmt.Sprintf("group %q shares the result path %q with group(s) of another name (%s), so a streamed record's group path would be ambiguous", g.Name, key, strings.Join(others, ", ")))
		g.Streamable = false
	}
}

// resultPathKey is the result path a group's normalized path saves to:
// each "."-separated segment without its trailing "*"s (TTP's list and
// path markers), as Parse merges the results of groups whose paths are
// equal so.
func resultPathKey(path string) string {
	segs := strings.Split(path, ".")
	for i, seg := range segs {
		segs[i] = strings.TrimRight(seg, "*")
	}
	return strings.Join(segs, ".")
}

// resultsLookupVariable returns the name of a match variable of g whose
// lookup() reads parse results (template= or group= without name=), or "".
func resultsLookupVariable(g *CompiledGroup) string {
	for _, p := range g.Patterns {
		for _, name := range variableNames(p) {
			v := p.Variables[name]
			if v == nil {
				continue
			}
			for _, f := range v.Functions {
				cl, err := call.Parse(f)
				if err != nil || cl.Name != "lookup" {
					continue
				}
				vals := map[string]interface{}{}
				for i, a := range cl.Args {
					if i < len(matchLookupParams) {
						vals[matchLookupParams[i]] = a
					}
				}
				for _, kw := range cl.Kwargs {
					vals[kw.Key] = kw.Value
				}
				if !pyTruthy(vals["name"]) && (pyTruthy(vals["template"]) || pyTruthy(vals["group"])) {
					return name
				}
			}
		}
	}
	return ""
}
