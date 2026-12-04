package parser

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pyre"
)

// Version 4 of the template allowlist (#561): legend lookups and named
// regexes.
//
// A <lookup> (TagConditions "sample-legend") is a flat text -> text table
// whose every KEY -> meaning pair the samples themselves give, written
// "KEY - meaning" in a line a void group of the same template ignores: the
// legend over a table (show ip route's "Codes: L - local, C - connected"). It
// is read only by lookup("NAME", add_field="FIELD") (Conditions "add-field"),
// so the captured code stays as the sample has it and a code missing from
// the legend still passes through.
//
// <vars> (TagConditions "named-regexes") holds only regex strings, each
// compiling in gottp and Python TTP, each used only as re("NAME"): the way
// to write a regex with "|", which splits a variable's function chain when
// written inline.

// identRe is a name a table or a variable may have: a Python identifier.
var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// addFieldRe finds add_field= with a quoted value in a call's text.
var addFieldRe = regexp.MustCompile(`\badd_field\s*=\s*["']`)

// legendLookups returns the template's lookups that the sample-legend
// condition covers (all of them, when the allowlist allows <lookup> under
// it), in template order.
func (g *gate1) legendLookups() []*compiler.CompiledLookup {
	if !g.allow.allowsTag("lookup") || g.allow.TagConditions["lookup"] != conditionSampleLegend {
		return nil
	}
	return g.info.compiled.Lookups
}

// lookupLine returns the 1-based template line of the <lookup> tag named
// name (0 when it can't be found).
func (g *gate1) lookupLine(name string) int {
	for _, t := range g.info.xml.lookups {
		if t.attrs["name"] == name {
			return t.line
		}
	}
	return 0
}

// lookupStatic checks each <lookup> against the sample-legend condition's
// form: its name and attributes, and a flat text -> text table. The pairs
// are checked against the samples after them (legendCondition).
func (g *gate1) lookupStatic() {
	for _, lk := range g.legendLookups() {
		n := g.lookupLine(lk.Name)
		at := func(format string, args ...any) {
			g.breach(nil, n, g.templateLine(n), "<lookup name=%q>: "+format, append([]any{lk.Name}, args...)...)
		}
		if !identRe.MatchString(lk.Name) {
			at("a lookup table's name is a plain name (letters, digits and _), which lookup() reads as one table, not a path")
		}
		for _, a := range sortedKeys(lk.Attributes) {
			switch v := lk.Attributes[a]; {
			case a == "name":
			case a == "load" && (v == "python" || v == "json"):
			case a == "load":
				at("load=%q is not on the template allowlist (allowed: \"python\", \"json\")", v)
			default:
				at("attribute %s= is not on the template allowlist (allowed: name, load)", a)
			}
		}
		if len(lk.PyKeys) > 0 {
			at("every key of the table must be text")
		}
		table, ok := lk.Data.(map[string]interface{})
		switch {
		case !ok:
			at("the table must be a flat text -> text map, such as {\"C\": \"connected\"}")
			continue
		case len(table) == 0:
			at("the table is empty")
		}
		for _, k := range sortedKeys(table) {
			v, ok := table[k].(string)
			switch {
			case !ok:
				at("%q maps to %s, not text: the table must be a flat text -> text map", k, pyTypeName(table[k]))
			case strings.TrimSpace(k) == "" || strings.ContainsAny(k, " \t\r\n"):
				at("key %q must be one word, as a legend writes it", k)
			case strings.TrimSpace(v) == "" || v != strings.TrimSpace(v) || strings.ContainsAny(v, "\r\n"):
				at("%q maps to %q: a meaning is the legend's text, with no leading or trailing space", k, v)
			}
		}
	}
}

func pyTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "None"
	case bool:
		return "a bool"
	case int, int64, float64:
		return "a number"
	case []interface{}:
		return "a list"
	case map[string]interface{}:
		return "a table"
	}
	return fmt.Sprintf("%T", v)
}

// addFieldProblem says what is wrong with c, a lookup() call, under the
// add-field condition, or returns "".
func (g *gate1) addFieldProblem(c *call.Call) string {
	const form = `lookup("NAME", add_field="FIELD")`
	if c == nil || len(c.Args) != 1 || len(c.BareWords) != 0 || !(&callArgs{c}).quotedFirst() {
		return "needs the form " + form + ", with NAME one quoted <lookup> name"
	}
	name, _ := c.Args[0].(string)
	var field any
	for _, kw := range c.Kwargs {
		if kw.Key != "add_field" {
			return fmt.Sprintf("keyword %s= is not on the template allowlist: use %s", kw.Key, form)
		}
		field = kw.Value
	}
	f, ok := field.(string)
	switch {
	case field == nil:
		return "replaces the captured code with its meaning, which is not on the template allowlist: add the meaning beside it with " + form
	case !ok || !addFieldRe.MatchString(c.Text) || !identRe.MatchString(f):
		return "add_field needs a quoted field name (letters, digits and _): " + form
	}
	for _, lk := range g.legendLookups() {
		if lk.Name == name {
			return ""
		}
	}
	return fmt.Sprintf("%q names no <lookup> of the template", name)
}

// quotedFirst reports whether the call's one positional argument is a
// string written inline in quotes.
func (a *callArgs) quotedFirst() bool {
	if a.c == nil || len(a.c.Args) == 0 {
		return false
	}
	if _, ok := a.c.Args[0].(string); !ok {
		return false
	}
	_, arg, _ := strings.Cut(a.c.Text, "(")
	arg = strings.TrimSpace(arg)
	return strings.HasPrefix(arg, `"`) || strings.HasPrefix(arg, `'`)
}

// legendPair is one KEY -> meaning pair of a legend lookup.
type legendPair struct {
	lookup, key, meaning string
	re                   *regexp.Regexp
}

// legendPairs lists every text pair of every legend lookup, by lookup in
// template order and by key.
func (g *gate1) legendPairs() []legendPair {
	var out []legendPair
	for _, lk := range g.legendLookups() {
		table, _ := lk.Data.(map[string]interface{})
		for _, k := range sortedKeys(table) {
			v, ok := table[k].(string)
			if !ok || strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
				continue // already a breach
			}
			out = append(out, legendPair{lookup: lk.Name, key: k, meaning: v, re: legendPairRe(k, v)})
		}
	}
	return out
}

// legendPairRe matches "KEY - meaning" in a legend line: KEY at the line's
// start or after whitespace, a comma or a semicolon; one or more blanks,
// "-" and one or more blanks; then the meaning, followed by the line's end,
// a comma, a semicolon, two blanks or a tab, or the next "KEY - " pair.
func legendPairRe(key, meaning string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[\s,;])` + regexp.QuoteMeta(key) + `[ \t]+-[ \t]+` + regexp.QuoteMeta(meaning) + `(?:$|[,;]|[ \t]{2}|\t|[ \t]+\S+[ \t]+-[ \t])`)
}

// legendIn reports whether a line sample ignored holds the pair; any
// sample for "".
func (g *gate1) legendIn(sample string, p legendPair) bool {
	for _, ig := range g.ignored {
		if (sample == "" || ig.sample == sample) && p.re.MatchString(strings.TrimRight(ig.text, " \t")) {
			return true
		}
	}
	return false
}

// legendCondition checks the sample-legend condition: each pair of each
// legend lookup is written "KEY - meaning" in a line a void group ignores,
// in at least one sample.
func (g *gate1) legendCondition() {
	for _, p := range g.legendPairs() {
		if !g.legendIn("", p) {
			n := g.lookupLine(p.lookup)
			g.breach(nil, n, g.templateLine(n), "<lookup name=%q>: %q -> %q is allowed only as the samples' own legend, and no line a void group ignores, in any sample, holds %q", p.lookup, p.key, p.meaning, p.key+" - "+p.meaning)
		}
	}
}

// varsStatic checks <vars> against the named-regexes condition: no named
// <vars> (whose variables go into the results), no attribute but
// load="python", and each variable a regex string that compiles in gottp
// and Python TTP, named as a plain name no pattern or function has, used
// as re("NAME") at least once and by no other function.
func (g *gate1) varsStatic() {
	if !g.allow.allowsTag("vars") || g.allow.TagConditions["vars"] != conditionNamedRegexes {
		return
	}
	ct := g.info.compiled
	tagLine := func() int {
		if len(g.info.xml.vars) > 0 {
			return g.info.xml.vars[0].line
		}
		return 0
	}
	for _, t := range g.info.xml.vars {
		for _, a := range sortedKeys(t.attrs) {
			v := t.attrs[a]
			switch {
			case a == "load" && v == "python":
			case a == "name":
				// Reported with VarsWithName below.
			case a == "load":
				g.breach(nil, t.line, g.templateLine(t.line), "<vars load=%q>: only load=\"python\" is on the template allowlist", v)
			default:
				g.breach(nil, t.line, g.templateLine(t.line), "<vars> attribute %s= is not on the template allowlist", a)
			}
		}
	}
	for _, vw := range ct.VarsWithName {
		n := tagLine()
		for _, t := range g.info.xml.vars {
			if t.attrs["name"] == vw.Name {
				n = t.line
			}
		}
		g.breach(nil, n, g.templateLine(n), "<vars name=%q> adds its variables to the results, which is not on the template allowlist: <vars> holds only regexes read by re()", vw.Name)
	}
	// Uses of each variable: re("NAME") and any other function argument.
	reUses := map[string]int{}
	type use struct {
		l *tmplLine
		v *tmplVar
		c *call.Call
	}
	var other []use
	g.eachLine(func(l *tmplLine) {
		for _, v := range l.vars {
			cs := append([]*call.Call{v.nameCall}, v.calls...)
			for _, c := range cs {
				if c == nil {
					continue
				}
				for i, s := range c.Strs {
					if _, ok := ct.Vars[s]; !ok {
						continue
					}
					if c.Name == "re" && i == 0 && c != v.nameCall {
						reUses[s]++
						continue
					}
					other = append(other, use{l, v, c})
				}
				for _, kw := range c.Kwargs {
					if s, ok := kw.Value.(string); ok {
						if _, isVar := ct.Vars[s]; isVar {
							other = append(other, use{l, v, c})
						}
					}
				}
			}
		}
	})
	for _, u := range other {
		g.breach(u.l, 0, "", "{{ %s }}: %s reads a <vars> variable, which is allowed only as re(\"NAME\")", u.v.text, u.c.Text)
	}
	named := map[string]bool{}
	for _, vw := range ct.VarsWithName {
		for k := range vw.Vars {
			named[k] = true
		}
	}
	n := tagLine()
	for _, name := range sortedKeys(ct.Vars) {
		if named[name] {
			continue // reported above
		}
		at := func(format string, args ...any) {
			g.breach(nil, n, g.templateLine(n), "<vars> %s: "+format, append([]any{name}, args...)...)
		}
		val, ok := ct.Vars[name].(string)
		switch {
		case !ok:
			at("%s is a constant, not a regex: <vars> holds only regex strings read by re(\"%s\") (constants are outside the template allowlist)", pyTypeName(ct.Vars[name]), name)
			continue
		case compiled.IsVarGetter(val):
			at("%q is TTP's %s getter, not a regex: getters are outside the template allowlist", val, val)
			continue
		case !identRe.MatchString(name):
			at("a <vars> name is a plain name (letters, digits and _)")
		case isPatternName(name) || indicatorNames[name] || g.allow.allowsFunction(name) || name == "ignore":
			at("the name is a pattern or function name, which TTP would read as this regex wherever it is used: rename it")
		}
		if err := pyre.CheckInline(val); err != nil {
			at("regex %q does not compile in both gottp and Python TTP: %v", val, err)
		}
		if reUses[name] == 0 {
			at("is never used as re(\"%s\"): <vars> holds only regexes a variable reads", name)
		}
	}
}

// ignoredNeeds calls fn for each text a template-level rule needs a line
// a void group ignores to hold, with a test of whether sample's ignored
// lines hold it ("" for any sample): each exclude() text, each legend
// pair.
func (g *gate1) ignoredNeeds(fn func(in func(sample string) bool)) {
	g.excludeTexts(func(_ *tmplLine, _ *tmplVar, _, text string) {
		fn(func(s string) bool { return g.ignoredIn(s, text) })
	})
	for _, p := range g.legendPairs() {
		fn(func(s string) bool { return g.legendIn(s, p) })
	}
}
