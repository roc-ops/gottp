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
	for _, t := range g.info.xml.Lookups {
		if t.Attrs["name"] == name {
			return t.Line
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
			case strings.Contains(v, "\t") || swallowedEntryRe.MatchString(v):
				at("%q maps to %q, which holds what reads as the legend's next entry (a tab, or \"KEY - \" after a , or ; or two blanks): a meaning is one entry's text", k, v)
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

// addFieldProblem says what is wrong with c, a lookup() call of a
// variable of gr, under the add-field condition, or returns "".
func (g *gate1) addFieldProblem(c *call.Call, gr *tmplGroup) string {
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
	case strings.HasPrefix(f, "_"):
		return fmt.Sprintf("add_field=%q: a name starting with _ is reserved for TTP's own names (_line_, _start_, ...): name the field with a letter first", f)
	}
	// TTP adds the field after the variable's value, in the same record:
	// it would replace that key's value (#570 review). A "_" group's
	// record is the one it merges into: its nearest ancestor not named
	// "_" (#570 review 3); for a top-level one, the results' top level,
	// which holds every top-level group's results (#577).
	rec := gr
	for rec != nil && rec.parent != nil && mergesIntoParent(rec) {
		rec = rec.parent
	}
	top := rec != nil && rec.parent == nil && mergesIntoParent(rec)
	if top {
		rec = &tmplGroup{children: g.info.groups}
	}
	if what := groupKeyKind(rec, f); what != "" {
		switch {
		case top:
			kind := "a top-level group"
			if strings.HasPrefix(what, "a variable") {
				kind = "a variable of a top-level \"_\" group"
			}
			what = kind + ", a key of the results' top level, where this top-level \"_\" group's results go too"
		case rec != gr:
			what += ", the record this \"_\" group's results merge into"
		}
		return fmt.Sprintf("add_field=%q is the name of %s, whose value the meaning would replace: name the field something else", f, what)
	}
	for _, lk := range g.legendLookups() {
		if lk.Name == name {
			return ""
		}
	}
	return fmt.Sprintf("%q names no <lookup> of the template", name)
}

// groupKeyKind says what in gr's records already has the key name: "a
// variable of the group" or "a group of the group" (a child group's
// results); "" for nothing. TTP merges a child group named "_" into its
// parent's record, so its variables and groups count as gr's own; for a
// "_" inside a "_", too (#570 review 2: TTP keeps that one apart, but
// treating it as the group's is the safe side).
func groupKeyKind(gr *tmplGroup, name string) string {
	if gr == nil {
		return ""
	}
	for _, l := range gr.lines {
		for _, v := range l.vars {
			if v.name == name {
				return "a variable of the group"
			}
		}
	}
	for _, ch := range gr.children {
		parts := pathSegments(ch)
		if mergesIntoParent(ch) {
			if what := groupKeyKind(ch, name); what != "" {
				return what + ` (through its child group "_", which TTP merges into it)`
			}
			continue
		}
		// The key the child's results go under: its path's first
		// segment, or, after a "_" (which TTP's path walk skips), the
		// next one.
		key := parts[0]
		if key == "_" {
			key = parts[1]
		}
		if key == name {
			return "a group of the group"
		}
	}
	return ""
}

// pathSegments is gr's name split at its path separator, each segment
// without its trailing "*"s.
func pathSegments(gr *tmplGroup) []string {
	sep := gr.cg.PathChar
	if sep == "" {
		sep = "."
	}
	parts := strings.Split(gr.cg.Name, sep)
	for i := range parts {
		parts[i] = strings.TrimRight(parts[i], "*")
	}
	return parts
}

// mergesIntoParent reports whether TTP merges gr's results into its
// parent's record: a group whose path is "_" alone ("_", "_*", "_**").
func mergesIntoParent(gr *tmplGroup) bool {
	parts := pathSegments(gr)
	return len(parts) == 1 && parts[0] == "_"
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
			out = append(out, legendPair{lookup: lk.Name, key: k, meaning: v})
		}
	}
	return out
}

// legendEntryRe finds where a legend entry starts, "KEY - ": at the line's
// start (after blanks and perhaps a "Label:" of words), after a comma or
// a semicolon, or after two or more blanks; then KEY, one word; blanks,
// "-", blanks.
var legendEntryRe = regexp.MustCompile(`(?:^[ \t]*(?:[A-Za-z][A-Za-z0-9 _]*:[ \t]+)?|[,;][ \t]*|[ \t]{2,})(\S+)[ \t]+-[ \t]+`)

// swallowedEntryRe finds, in a meaning, what reads as the start of the
// legend's next entry: a , or ; or two or more blanks (where
// legendEntryRe starts an entry too; #570 review 3), then one or two
// words, blanks, "-", blanks ("BGP, B I - iBGP"; "Cluster List, LL Nexthop - Link Local
// Nexthop"). legendEntries' one-word keys don't end such a meaning, so a
// table holding it would give a code its neighbours' meanings too (#570
// review 2).
var swallowedEntryRe = regexp.MustCompile(`(?:[,;][ \t]*|[ \t]{2,})[^\s,;]+(?:[ \t]+[^\s,;]+)?[ \t]+-[ \t]+`)

// legendEntries reads a legend line as its KEY -> meaning entries, in
// order. An entry starts where legendEntryRe matches, and its meaning
// runs to where the next entry starts, or to the line's end; the blanks,
// commas and semicolons it ends with are not part of it. So a meaning
// ends where the legend's entry ends: "C - connected route - x, L - local"
// gives C "connected route - x", and "N - not in use, no aggregation"
// gives N "not in use, no aggregation". The editor's Generate heuristic
// reads legends with the same rule (legendPairs in generate-core.js).
func legendEntries(line string) [][2]string {
	line = strings.TrimRight(line, " \t\r")
	ms := legendEntryRe.FindAllStringSubmatchIndex(line, -1)
	var out [][2]string
	for i, m := range ms {
		end := len(line)
		if i+1 < len(ms) {
			end = ms[i+1][0]
		}
		meaning := strings.TrimRight(line[m[1]:end], " \t,;")
		if meaning == "" {
			continue
		}
		out = append(out, [2]string{line[m[2]:m[3]], meaning})
	}
	return out
}

// legendIn reports whether a line sample ignored holds the pair as one of
// its entries (legendEntries); any sample for "".
func (g *gate1) legendIn(sample string, p legendPair) bool {
	for _, ig := range g.ignored {
		if sample != "" && ig.sample != sample {
			continue
		}
		for _, e := range legendEntries(ig.text) {
			if e[0] == p.key && e[1] == p.meaning {
				return true
			}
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
		if len(g.info.xml.Vars) > 0 {
			return g.info.xml.Vars[0].Line
		}
		return 0
	}
	for _, t := range g.info.xml.Vars {
		for _, a := range sortedKeys(t.Attrs) {
			v := t.Attrs[a]
			switch {
			case a == "load" && v == "python":
			case a == "name":
				// Reported with VarsWithName below.
			case a == "load":
				g.breach(nil, t.Line, g.templateLine(t.Line), "<vars load=%q>: only load=\"python\" is on the template allowlist", v)
			default:
				g.breach(nil, t.Line, g.templateLine(t.Line), "<vars> attribute %s= is not on the template allowlist", a)
			}
		}
	}
	for _, vw := range ct.VarsWithName {
		n := tagLine()
		for _, t := range g.info.xml.Vars {
			if t.Attrs["name"] == vw.Name {
				n = t.Line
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
			for i, c := range cs {
				// A name that runs its function has its call among its
				// calls too (pattern.NameFunction).
				if c == nil || (i > 0 && c == v.nameCall) {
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
	// A group attribute's {{ NAME }} (a dynamic path: name="{{ NAME }}*")
	// reads a variable too, putting its value in the results.
	g.eachGroup(func(gr *tmplGroup) {
		vals := []string{gr.cg.Name}
		for _, a := range sortedKeys(gr.cg.Attributes) {
			vals = append(vals, gr.cg.Attributes[a])
		}
		seen := map[string]bool{}
		for _, val := range vals {
			for _, m := range attrVarRe.FindAllStringSubmatch(val, -1) {
				if _, isVar := ct.Vars[m[1]]; isVar && !seen[m[1]] {
					seen[m[1]] = true
					g.breach(nil, gr.tagLine, g.templateLine(gr.tagLine), "group attribute %q reads the <vars> variable %s, which is allowed only as re(\"%s\")", val, m[1], m[1])
				}
			}
		}
	})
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
		switch err := pyre.CheckInline(val); {
		case namedGroup(val):
			at("regex %q has a named group, which Python TTP rejects or reads as a field of its own: use (?:...)", val)
		case err != nil:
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

// attrVarRe finds a {{ NAME }} in a group attribute, as TTP's form_path
// reads one.
var attrVarRe = regexp.MustCompile(`\{\{\s*(\S+?)\s*\}\}`)

// namedGroup reports whether the regex src defines a named group,
// (?P<name>...) or Go's (?<name>...): Python TTP joins a re() regex into
// its line's regex, whose groups are the line's variables, so a named
// group there is a redefinition error or a field of its own.
func namedGroup(src string) bool {
	inClass := false
	for i := 0; i < len(src); i++ {
		switch c := src[i]; {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
			if i+1 < len(src) && src[i+1] == '^' {
				i++
			}
			if i+1 < len(src) && src[i+1] == ']' {
				i++
			}
		case strings.HasPrefix(src[i:], "(?P<"):
			return true
		case strings.HasPrefix(src[i:], "(?<") && i+3 < len(src) && src[i+3] != '=' && src[i+3] != '!':
			return true
		}
	}
	return false
}

// regexStaticV4 checks, under version 4 and later, what Python TTP can't
// read in the template: a named group in an inline re("...") (a <vars>
// regex's is checked by varsStatic), and anything in the template's text
// that breaks TTP's XML parse of it (xmlTextProblems). Versions 1-3 keep
// their verdicts.
func (g *gate1) regexStaticV4() {
	if g.allow.Version < 4 {
		return
	}
	ct := g.info.compiled
	g.eachLine(func(l *tmplLine) {
		for _, v := range l.vars {
			for _, c := range v.calls {
				if c.Name != "re" || len(c.Strs) == 0 {
					continue
				}
				if _, isVar := ct.Vars[c.Strs[0]]; isVar {
					continue
				}
				if namedGroup(c.Strs[0]) {
					g.breach(l, 0, "", "{{ %s }}: regex %q has a named group, which Python TTP rejects or reads as a field of its own: use (?:...)", v.text, c.Strs[0])
				}
			}
		}
	})
	for _, p := range xmlTextProblems(string(g.p.Template)) {
		g.breach(nil, p.line, g.templateLine(p.line), "%s, which breaks Python TTP's XML parse of the template: %s", p.what, p.fix)
	}
}

// docStatic checks each <doc> against the top-of-template condition
// (#562): at most one, first in the template (only blank lines and
// comments before it, inside the optional <template> wrapper), outside
// groups, with no attribute, holding plain text: no tag, comment, CDATA
// section, processing instruction or literal "</doc" (#581). Its text is for
// people: gate 1 never reads it for meaning, only, under version 4, that
// it doesn't break Python TTP's XML parse (regexStaticV4).
func (g *gate1) docStatic() {
	if !g.allow.allowsTag("doc") || g.allow.TagConditions["doc"] != conditionTopOfTemplate {
		return
	}
	for i, d := range g.info.xml.Docs {
		at := func(format string, args ...any) {
			g.breach(nil, d.Line, g.templateLine(d.Line), "<doc>: "+format, args...)
		}
		switch {
		case i > 0:
			at("a template holds at most one <doc>: put every note in the first")
			continue
		case d.InGroup:
			at("a <doc> inside a group is not on the template allowlist: put it at the top of the template, before any group")
		case !d.Top:
			at("a <doc> goes at the top of the template, before any group or other tag, with only blank lines and comments before it")
		}
		for _, a := range sortedKeys(d.Attrs) {
			at("attribute %s= is not on the template allowlist (a <doc> has none)", a)
		}
		if d.Literal != "" {
			at("%s inside a <doc> is not on the template allowlist: a <doc> holds plain text (write &lt; and &amp; for a literal < and &)", d.Literal)
		}
		if d.EndTag {
			// A "</doc" outside a comment, CDATA section or PI ends the
			// <doc> or breaks Python TTP's parse; inside one, gottp read
			// it differently until #582. Gate 1 refuses it anywhere (#581).
			at("a <doc> holds a literal \"</doc\", which gottp and Python TTP read differently: delete it, or write &lt;/doc")
		}
		switch {
		case d.Child:
			at("a tag inside a <doc> is not on the template allowlist: a <doc> holds text (write &lt; for a literal <)")
		case !d.Text:
			// Python TTP fails on it: its text is None.
			at("the <doc> holds no text, which Python TTP can't load: write the notes in it, or delete it")
		}
	}
}
