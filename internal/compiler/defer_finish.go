package compiler

import (
	"regexp"
	"strings"
	"unicode"
)

// Python TTP matches every group of an input (run_re) before it makes any
// group's records (make_results). gottp parses one group at a time, which
// gives the same output unless a variable a group writes is read by a group
// at a time the two orders differ. FinishAfterAllMatched reports whether a
// template has such a variable, so the parser matches every group of an
// input before it finishes any. Holding every group's matches costs memory
// on a large input, so the parser does it only then.

// FinishAfterAllMatched reports whether a parse must match every group of
// an input before it finishes any (TTP's run_re for every group, then
// update_groups_runs, then make_results), because finishing one group
// before the next is matched could change the output. That is so when a
// variable is written by a match's record() or count, or by a group's
// record (WrittenVars), and read where the two orders see different
// values:
//
//   - a default naming it (a text-less set(), default=), which TTP resolves
//     once every group matched;
//   - a dynamic path naming it;
//   - a group function attribute (equal=, set=, sformat=, functions=,
//     chain=, ...) mentioning it, the value a chain= or functions= naming a
//     template variable holds included;
//   - a <vars name> tag, whose results hold the values once every group
//     matched;
//   - a match function argument naming a variable a group's record writes,
//     which TTP's run_re runs before any group's record.
//
// customGroupFuncs reports whether the parse has custom group functions,
// which get the variables too.
func FinishAfterAllMatched(t *CompiledTemplate, customGroupFuncs bool) bool {
	return FinishAfterAllMatchedVars(t, customGroupFuncs, t.Vars)
}

// FinishAfterAllMatchedVars is FinishAfterAllMatched with the template
// variables vars, which a chain= or functions= may name: the template's
// <vars> merged with the variables a parse passes (#227).
func FinishAfterAllMatchedVars(t *CompiledTemplate, customGroupFuncs bool, vars map[string]interface{}) bool {
	matchWritten, groupWritten := WrittenVars(t.Groups, vars)
	if len(matchWritten) == 0 && len(groupWritten) == 0 {
		return false
	}
	if len(t.VarsWithName) > 0 || customGroupFuncs {
		return true
	}
	written := make(map[string]bool, len(matchWritten)+len(groupWritten))
	for k := range matchWritten {
		written[k] = true
	}
	for k := range groupWritten {
		written[k] = true
	}
	found := false
	var walk func(g *CompiledGroup)
	walk = func(g *CompiledGroup) {
		if found {
			return
		}
		if readsAtFinish(g, written, vars) || len(groupWritten) > 0 && matchArgsRead(g, groupWritten) {
			found = true
			return
		}
		for _, child := range g.Groups {
			walk(child)
		}
	}
	for _, g := range t.Groups {
		walk(g)
	}
	return found
}

// recordCallRe finds record(...) calls in a group's functions= or chain=
// text, with their first two arguments.
var recordCallRe = regexp.MustCompile(`\brecord\s*\(\s*['"]?([^'",\s)]+)['"]?\s*(?:,\s*['"]?([^'",\s)]+)['"]?)?`)

// WrittenVars returns the variables groups (and their descendants) write:
// by a match's record() or count (match), or by a group's record= attribute
// or a record() in its functions= or chain= (group). vars are the template
// variables a chain= or functions= may name.
func WrittenVars(groups []*CompiledGroup, vars map[string]interface{}) (match, group map[string]bool) {
	add := func(m *map[string]bool, name string) {
		if name == "" || name == "None" {
			return
		}
		if *m == nil {
			*m = make(map[string]bool)
		}
		(*m)[name] = true
	}
	var walk func(g *CompiledGroup)
	walk = func(g *CompiledGroup) {
		for _, p := range g.Patterns {
			for _, v := range p.Variables {
				for _, c := range v.Calls().All {
					switch c.Name {
					case "count":
						for _, name := range countTargets(c) {
							add(&match, name)
						}
					case "record":
						if len(c.Strs) > 0 {
							add(&match, c.Strs[len(c.Strs)-1])
						}
					}
				}
			}
		}
		if rec, ok := g.Attributes["record"]; ok {
			parts := strings.Split(rec, ",")
			add(&group, strings.Trim(strings.TrimSpace(parts[len(parts)-1]), `'"`))
		}
		for _, text := range groupFunctionTexts(g, vars) {
			for _, m := range recordCallRe.FindAllStringSubmatch(text, -1) {
				if m[2] != "" {
					add(&group, m[2])
				} else {
					add(&group, m[1])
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
	return match, group
}

// groupFunctionTexts returns the text of g's functions= and chain=
// attributes, and of the template variable each names.
func groupFunctionTexts(g *CompiledGroup, vars map[string]interface{}) []string {
	var out []string
	for _, attr := range [...]string{"functions", "chain"} {
		text := g.Attributes[attr]
		if text == "" {
			continue
		}
		out = append(out, text)
		switch v := vars[strings.TrimSpace(text)].(type) {
		case string:
			out = append(out, v)
		case []interface{}:
			for _, item := range v {
				if s, ok := item.(string); ok {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// nonReadingGroupAttrs are group attributes that never read a variable
// when a record is made. Every other attribute counts as reading the
// variables it mentions.
var nonReadingGroupAttrs = map[string]bool{
	"name": true, "input": true, "output": true, "method": true,
	"record": true, "macro": true,
}

// readsAtFinish reports whether g reads one of the written variables when
// its records are made: a default (or a match variable's default())
// naming it, a dynamic path naming it, or
// a group function attribute (or the variable a chain= or functions=
// names) mentioning it.
func readsAtFinish(g *CompiledGroup, written map[string]bool, vars map[string]interface{}) bool {
	for _, v := range g.Defaults {
		if s, ok := v.(string); ok && written[s] {
			return true
		}
	}
	// A match variable's default("v") naming a written variable: TTP
	// resolves it with the group's other defaults (update_groups_runs),
	// once every group of the input matched.
	for _, p := range g.Patterns {
		for _, v := range p.Variables {
			for _, c := range v.Calls().All {
				if c.Name != "default" {
					continue
				}
				for _, a := range c.Args {
					if s, ok := a.(string); ok && written[s] {
						return true
					}
				}
			}
		}
	}
	for _, m := range dynPathVarRe.FindAllStringSubmatch(g.Name, -1) {
		if written[m[1]] {
			return true
		}
	}
	for attr, text := range g.Attributes {
		if nonReadingGroupAttrs[attr] || attr == "functions" || attr == "chain" {
			continue
		}
		if mentionsAny(text, written) {
			return true
		}
	}
	for _, text := range groupFunctionTexts(g, vars) {
		if mentionsAny(text, written) {
			return true
		}
	}
	return false
}

// dynPathVarRe finds a dynamic path's {{ variables }}, as TTP's form_path.
var dynPathVarRe = regexp.MustCompile(`{{\s*(\S+)\s*}}`)

// matchArgsRead reports whether a match function of g has a string
// argument naming one of the variables a group's record writes.
func matchArgsRead(g *CompiledGroup, groupWritten map[string]bool) bool {
	for _, p := range g.Patterns {
		for _, v := range p.Variables {
			for _, c := range v.Calls().All {
				for _, a := range c.Args {
					if s, ok := a.(string); ok && groupWritten[s] {
						return true
					}
				}
				for _, kw := range c.Kwargs {
					if s, ok := kw.Value.(string); ok && groupWritten[s] {
						return true
					}
				}
			}
		}
	}
	return false
}

// mentionsAny reports whether text has one of names as a whole word
// (letters, digits and _).
func mentionsAny(text string, names map[string]bool) bool {
	return firstMentioned(text, names) != ""
}

// firstMentioned returns the first of names text has as a whole word
// (letters, digits and _), or "".
func firstMentioned(text string, names map[string]bool) string {
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !isWord(r) }) {
		if names[w] {
			return w
		}
	}
	return ""
}
