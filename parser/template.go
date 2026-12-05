package parser

import (
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	ttpparser "github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pyre"
)

// templateInfo is the structure of a template that gate 1 and the template
// allowlist check: its groups and their lines, each tied to its line in the
// template text. It is read from the compiled template gate 1 parses with,
// so a group's lines are exactly the patterns a source map's PatternIndex
// counts, and a source map match's group (internal/smhook) is one of them.
type templateInfo struct {
	compiled *compiler.CompiledTemplate
	lines    []string // the template text's lines
	// unliteralLines are lines with comments, CDATA sections and
	// processing instructions blanked out, when findGroupTag needs them.
	unliteralLines []string
	groups         []*tmplGroup
	// byGroup maps each compiled group (at any depth) to its tmplGroup.
	byGroup map[*compiler.CompiledGroup]*tmplGroup
	// outside lists the 1-based template lines outside any group: lines
	// gottp and Python TTP drop. A template with no tags at all is one
	// implicit group, and all its lines are outside.
	outside []int
	// outsideText is the text of the line outside any group that gottp
	// warned about, when its line can't be found (outside is then [0]).
	outsideText string
	// xml is the template read as XML: its <template> tags' attributes and
	// the lines outside any group.
	xml *templateXML
}

type tmplGroup struct {
	cg       *compiler.CompiledGroup
	parent   *tmplGroup
	depth    int // 1 for a top-level group
	void     bool
	tagLine  int // 1-based line of the <group> tag; 0 if not found
	lines    []*tmplLine
	children []*tmplGroup
}

// tmplLine is one template line of a group: one compiled pattern.
type tmplLine struct {
	group  *tmplGroup
	number int // 1-based line in the template text; 0 if not found
	// text is the line as the template has it, for reports; src is the
	// line as gottp compiled it, with XML entities decoded.
	text string
	src  string
	vars []*tmplVar
	cp   *pattern.CompiledPattern
}

// tmplVar is one {{ ... }} on a template line.
type tmplVar struct {
	// name is the variable's name; for {{ ignore("x") }} it is "ignore"
	// and nameCall is the call.
	name     string
	nameCall *call.Call
	// calls are the functions after the name, in order.
	calls []*call.Call
	// text is the variable's text inside the braces.
	text string
}

// Names TTP reads as indicators or special variables rather than captures.
var indicatorNames = map[string]bool{
	"_start_": true, "_end_": true, "_exact_": true, "_exact_space_": true,
	"_line_": true, "_headers_": true,
}

var varRe = regexp.MustCompile(`\{\{([\S\s]+?)\}\}`)

// analyzeTemplate reads the structure of text, compiled as ct.
func analyzeTemplate(text string, ct *compiler.CompiledTemplate) *templateInfo {
	info := &templateInfo{
		compiled: ct,
		lines:    strings.Split(text, "\n"),
		byGroup:  map[*compiler.CompiledGroup]*tmplGroup{},
		xml:      readTemplateXML(text),
	}
	cursor := 0
	var build func(cg *compiler.CompiledGroup, parent *tmplGroup) *tmplGroup
	build = func(cg *compiler.CompiledGroup, parent *tmplGroup) *tmplGroup {
		// void comes from the group's own attribute: TTP outputs the
		// data of a data group inside a void group.
		g := &tmplGroup{cg: cg, parent: parent, depth: 1, void: isVoid(cg)}
		if parent != nil {
			g.depth = parent.depth + 1
		}
		if i := info.findGroupTag(cursor); i >= 0 {
			g.tagLine = i + 1
			cursor = i + 1
		}
		g.lines = make([]*tmplLine, len(cg.Patterns))
		place := func(tail bool) {
			for i, cp := range cg.Patterns {
				if cp.Tail != tail {
					continue
				}
				src := strings.TrimSpace(cp.Original)
				l := &tmplLine{group: g, text: src, src: src, cp: cp, vars: lexVars(cp.Original)}
				// The compiled pattern has the line's XML entities
				// decoded ("&amp;" is "&"); the template text doesn't.
				// The whitespace before a nested <group> tag compiles to
				// an empty pattern, which is on no line of its own:
				// searching for it would match the next blank line and
				// skip every group tag before it.
				if src == "" {
					g.lines[i] = l
					continue
				}
				if j := info.find(cursor, func(s string) bool { return strings.TrimSpace(html.UnescapeString(s)) == src }); j >= 0 {
					l.number = j + 1
					l.text = strings.TrimSpace(info.lines[j])
					cursor = j + 1
				}
				g.lines[i] = l
			}
		}
		place(false)
		for _, child := range cg.Groups {
			g.children = append(g.children, build(child, g))
		}
		place(true)
		info.byGroup[cg] = g
		return g
	}
	for _, cg := range ct.Groups {
		info.groups = append(info.groups, build(cg, nil))
	}

	// Lines outside any group. gottp warns about the first one only
	// (ttpparser.IsTextOutsideGroupWarning); the XML read finds them all.
	// A template with no tags at all is one implicit group in TTP.
	warned := ""
	for _, w := range ct.Warnings {
		if ttpparser.IsTextOutsideGroupWarning(w) && warned == "" {
			_, rest, _ := strings.Cut(w, ": ")
			warned = rest
			if q, err := strconv.Unquote(strings.TrimSpace(rest)); err == nil {
				warned = q
			}
		}
	}
	switch {
	case !groupTagRe.MatchString(text):
		for i, l := range info.lines {
			if strings.TrimSpace(l) != "" {
				info.outside = append(info.outside, i+1)
			}
		}
	case info.xml.err == nil:
		info.outside = info.xml.outside
	}
	if warned != "" && len(info.outside) == 0 {
		// The XML read found none (or failed): report the line gottp
		// warned about.
		n := 0
		if i := info.find(0, func(s string) bool { return strings.TrimSpace(s) == warned }); i >= 0 {
			n = i + 1
		}
		info.outside = []int{n}
		if n == 0 {
			info.outsideText = warned
		}
	}
	return info
}

// line returns template line n's text, trimmed ("" for none).
func (t *templateInfo) line(n int) string {
	if n < 1 || n > len(t.lines) {
		return t.outsideText
	}
	return strings.TrimSpace(t.lines[n-1])
}

// lineOf returns the template line of pattern idx of the compiled group cg,
// or nil when cg is not one of the template's groups.
func (t *templateInfo) lineOf(cg *compiler.CompiledGroup, idx int) *tmplLine {
	g := t.byGroup[cg]
	if g == nil || idx < 0 || idx >= len(g.lines) {
		return nil
	}
	return g.lines[idx]
}

// templateXML is a template read as XML (readTemplateXML).
type templateXML struct {
	// templates are the <template> tags, in order, each with its 1-based
	// line and attribute names; nested ones have nested set.
	templates []xmlTemplateTag
	// outside lists the 1-based lines holding text outside any <group>,
	// <macro>, <doc> or other tag's body.
	outside []int
	// groupTags holds the 1-based line each <group> tag starts on, for
	// the tags that are groups: not in a comment, <doc>, <vars> or any
	// other tag's body.
	groupTags map[int]bool
	// vars and lookups are the <vars> (or <variables>, <v>) and <lookup>
	// tags, in order.
	vars, lookups []xmlTag
	// docs are the <doc> tags, in order (#562).
	docs []xmlDoc
	// err is set when the template isn't XML gate 1 can read.
	err error
}

// xmlTag is a tag's 1-based line and attributes, by lowercase name.
type xmlTag struct {
	line  int
	attrs map[string]string
}

// xmlDoc is a <doc> tag and where it stands.
type xmlDoc struct {
	xmlTag
	// top is set when only blank text and comments come before it in
	// the template, or in its one <template> wrapper.
	top bool
	// inGroup is set when it is inside a <group>.
	inGroup bool
	// text is set when its body holds text that isn't blank; child is set
	// when it holds a tag.
	text, child bool
	// literal names the first comment, CDATA section, processing
	// instruction or directive in its body, or is empty; endTag is set
	// when its body holds a literal "</doc" in any case (#581: until
	// #582, gottp's engine ended a <doc> at the first, even inside a
	// comment or CDATA section, where Python TTP's XML parser doesn't).
	literal string
	endTag  bool
	// bodyStart is the offset, in readTemplateXML's input, just after
	// its start tag.
	bodyStart int
}

type xmlTemplateTag struct {
	line   int
	attrs  []string
	nested bool
}

// readTemplateXML reads a template's tags as XML, as Python TTP's parser
// does, skipping comments. A bare "<" that can't start a tag ("for
// <{{ vr }}>") is read as text, and a missing end tag is supplied.
func readTemplateXML(text string) *templateXML {
	out := &templateXML{groupTags: map[int]bool{}}
	escaped := bareLessThanRe.ReplaceAllString(text, "&lt;$1")
	input := "<_root_>" + escaped + "</_root_>"
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	var stack []string
	// content[i] is set once stack[i] holds a tag, or text that isn't
	// blank (a <doc> must come before both; #562).
	var content []bool
	doc := -1 // the open <doc>'s index in out.docs, or -1
	// inDoc reports whether the open tag is the open <doc>.
	inDoc := func() bool { return doc >= 0 && len(stack) > 0 && stack[len(stack)-1] == "doc" }
	// closeDoc notes a literal "</doc" in the open <doc>'s body, which
	// ends at end.
	closeDoc := func(end int) {
		dt := &out.docs[doc]
		if end > dt.bodyStart && strings.Contains(strings.ToLower(input[dt.bodyStart:end]), "</doc") {
			dt.endTag = true
		}
		doc = -1
	}
	seen := map[int]bool{}
	for {
		// Tokens are contiguous, so a token starts where the last ended.
		line, _ := d.InputPos()
		off := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			if doc >= 0 {
				closeDoc(len(input))
			}
			break
		}
		if err != nil {
			out.err = err
			return out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if name == "template" {
				nested := false
				for _, s := range stack {
					nested = nested || s == "template"
				}
				tag := xmlTemplateTag{line: line, nested: nested}
				for _, a := range t.Attr {
					tag.attrs = append(tag.attrs, a.Name.Local)
				}
				out.templates = append(out.templates, tag)
			}
			if name == "vars" || name == "variables" || name == "v" || name == "lookup" {
				tag := xmlTag{line: line, attrs: map[string]string{}}
				for _, a := range t.Attr {
					tag.attrs[strings.ToLower(a.Name.Local)] = a.Value
				}
				if name == "lookup" {
					out.lookups = append(out.lookups, tag)
				} else {
					out.vars = append(out.vars, tag)
				}
			}
			if name == "doc" {
				dt := xmlDoc{xmlTag: xmlTag{line: line, attrs: map[string]string{}}, top: true}
				for _, a := range t.Attr {
					dt.attrs[strings.ToLower(a.Name.Local)] = a.Value
				}
				for i, s := range stack {
					dt.inGroup = dt.inGroup || s == "group"
					dt.top = dt.top && (s == "_root_" || s == "template") && (i < len(stack)-1 || !content[i])
				}
				out.docs = append(out.docs, dt)
			}
			if len(stack) > 0 {
				content[len(content)-1] = true
				if inDoc() {
					out.docs[doc].child = true
				}
			}
			if name == "group" {
				inGroups := true
				for _, s := range stack {
					inGroups = inGroups && (s == "_root_" || s == "template" || s == "group")
				}
				if inGroups {
					out.groupTags[line] = true
				}
			}
			stack = append(stack, name)
			content = append(content, false)
			if name == "doc" {
				doc = len(out.docs) - 1
				out.docs[doc].bodyStart = int(d.InputOffset())
			}
		case xml.EndElement:
			if len(stack) > 0 {
				if inDoc() {
					closeDoc(off)
				}
				stack = stack[:len(stack)-1]
				content = content[:len(content)-1]
			}
		case xml.Comment:
			if inDoc() && out.docs[doc].literal == "" {
				out.docs[doc].literal = "a comment"
			}
		case xml.ProcInst, xml.Directive:
			if len(content) > 0 {
				content[len(content)-1] = true
			}
			if inDoc() && out.docs[doc].literal == "" {
				out.docs[doc].literal = "a processing instruction"
				if _, ok := t.(xml.Directive); ok {
					out.docs[doc].literal = "a directive"
				}
			}
		case xml.CharData:
			if inDoc() && out.docs[doc].literal == "" && strings.HasPrefix(input[off:], "<![CDATA[") {
				out.docs[doc].literal = "a CDATA section"
			}
			if strings.TrimSpace(string(t)) != "" && len(content) > 0 {
				content[len(content)-1] = true
				if inDoc() {
					out.docs[doc].text = true
				}
			}
			outside := true
			for _, s := range stack {
				if s != "_root_" && s != "template" {
					outside = false
				}
			}
			if !outside {
				continue
			}
			for i, p := range strings.Split(string(t), "\n") {
				if strings.TrimSpace(p) == "" {
					continue
				}
				n := line + i
				if !seen[n] {
					seen[n] = true
					out.outside = append(out.outside, n)
				}
			}
		}
	}
	sort.Ints(out.outside)
	return out
}

// bareLessThanRe finds a "<" that can't start a tag, a comment or an end
// tag.
var bareLessThanRe = regexp.MustCompile(`<([^A-Za-z_/!?]|$)`)

// groupTagRe finds a "<group" that may start a <group> tag, its
// attributes perhaps on the lines after.
var groupTagRe = regexp.MustCompile(`(?im)<group(\s|>|/|$)`)

// findGroupTag returns the index of the first template line at or after
// from that starts a <group> tag, or -1. A "<group" in a comment, a <doc>
// or <vars> is not one; when the template can't be read as XML, any
// "<group" outside a comment, CDATA section or processing instruction
// counts (#586 review).
func (t *templateInfo) findGroupTag(from int) int {
	if t.xml.err != nil {
		if t.unliteralLines == nil {
			t.unliteralLines = strings.Split(blankLiterals(strings.Join(t.lines, "\n")), "\n")
		}
		for i := from; i < len(t.unliteralLines); i++ {
			if groupTagRe.MatchString(t.unliteralLines[i]) {
				return i
			}
		}
		return -1
	}
	for i := from; i < len(t.lines); i++ {
		if t.xml.groupTags[i+1] {
			return i
		}
	}
	return -1
}

// blankLiterals returns text with each closed comment, CDATA section and
// processing instruction blanked out, but its newlines, so its lines
// stay where they are. Once one kind's end isn't found, no later one of
// that kind is closed, so that kind is no longer looked for.
func blankLiterals(text string) string {
	kinds := [...]struct{ open, close string }{{"<!--", "-->"}, {"<![CDATA[", "]]>"}, {"<?", "?>"}}
	var unclosed [len(kinds)]bool
	b := []byte(text)
	for i := 0; i < len(text); i++ {
		if text[i] != '<' {
			continue
		}
		for k, kind := range kinds {
			if unclosed[k] || !strings.HasPrefix(text[i:], kind.open) {
				continue
			}
			end := strings.Index(text[i+len(kind.open):], kind.close)
			if end < 0 {
				unclosed[k] = true
				break
			}
			end += i + len(kind.open) + len(kind.close)
			for j := i; j < end; j++ {
				if b[j] != '\n' {
					b[j] = ' '
				}
			}
			i = end - 1
			break
		}
	}
	return string(b)
}

// find returns the index of the first template line at or after from that
// ok accepts, or -1.
func (t *templateInfo) find(from int, ok func(string) bool) int {
	for i := from; i < len(t.lines); i++ {
		if ok(t.lines[i]) {
			return i
		}
	}
	return -1
}

// isVoid is gottp's own test for a void group.
func isVoid(cg *compiler.CompiledGroup) bool {
	v, ok := cg.Attributes["void"]
	return ok && (v == "" || v == "true" || v == "True" || v == "TRUE")
}

// lexVars reads the {{ ... }} variables of a template line as gottp's
// compiler reads them: split on "|", the first part the name.
func lexVars(line string) []*tmplVar {
	var out []*tmplVar
	for _, m := range varRe.FindAllStringSubmatch(line, -1) {
		parts := call.Split(m[1])
		if len(parts) == 0 {
			continue
		}
		v := &tmplVar{name: parts[0], text: strings.TrimSpace(m[1])}
		if strings.Contains(parts[0], "(") {
			if c, err := call.Parse(parts[0]); err == nil {
				v.nameCall, v.name = c, c.Name
			} else if n := call.Name(parts[0]); n != "" {
				v.nameCall, v.name = &call.Call{Name: n, Text: parts[0]}, n
			}
		}
		for _, part := range parts[1:] {
			c, err := call.Parse(part)
			if err != nil {
				name := call.Name(part)
				if name == "" {
					name = part
				}
				c = &call.Call{Name: name, Text: part}
			}
			v.calls = append(v.calls, c)
		}
		out = append(out, v)
	}
	return out
}

// isIgnore reports whether v is an ignore variable ({{ ignore }} or
// {{ ignore("...") }}).
func (v *tmplVar) isIgnore() bool { return v.name == "ignore" }

// captures reports whether v captures a value.
func (v *tmplVar) captures() bool { return !v.isIgnore() && !indicatorNames[v.name] }

// has reports whether v names fn, as its name or one of its functions.
func (v *tmplVar) has(fn string) bool {
	if v.name == fn {
		return true
	}
	for _, c := range v.calls {
		if c.Name == fn {
			return true
		}
	}
	return false
}

// catchAllProbes are runs of words and spaces, in several cases, with and
// without punctuation: a capture whose regex fully matches one of them
// captures arbitrary text. A value's typed shape (WORD, DIGIT, IP, MAC,
// "Gi\S+") matches none of them.
var catchAllProbes = []string{
	"foo bar baz", "Foo Bar 12", "FOO BAR",
	"foo/bar baz", "foo-bar baz",
	"foo bar-baz x/y, z", "foo bar-baz x/y",
}

// catchAll reports whether v, a capturing variable of line l, is a
// catch-all capture: its compiled regex fully matches a catch-all probe or
// the empty string. _line_ always is. It tests the regex gottp compiled
// for the variable, not its syntax.
func (l *tmplLine) catchAll(v *tmplVar) bool {
	if v.has("_line_") {
		return true
	}
	mv := l.cp.Variables[v.name]
	if mv == nil {
		return false
	}
	return catchAllRegex(mv.Pattern)
}

// catchAllRegex reports whether the Python regex re fully matches the empty
// string or a catch-all probe.
func catchAllRegex(re string) bool {
	r, err := pyre.Cached(`\A(?:` + re + `)\Z`)
	if err != nil {
		return false // the template compiled, so gottp reads it some other way
	}
	if r.MatchString("") {
		return true
	}
	for _, p := range catchAllProbes {
		if r.MatchString(p) {
			return true
		}
	}
	return false
}

// hasAnchorWord reports whether the line holds a literal word that
// anchors a line of catch-all captures (#41 addendum 2): a word of two or
// more letters with no digit ("description", "Total:", "IP-Address"; not
// "Gi0/0"), set apart by whitespace from every variable ("Gi{{ a | ROW }}"
// has none), and not between two capturing variables ("{{ a | ORPHRASE }}
// up {{ b | ORPHRASE }}" has none). Rule 5 asks only when every capture on
// the line is a catch-all.
func (l *tmplLine) hasAnchorWord() bool {
	// Each variable becomes one NUL, so a word touching a variable holds
	// a NUL; caps[i] is whether the i-th variable captures.
	var caps []bool
	masked := varRe.ReplaceAllStringFunc(l.src, func(m string) string {
		vs := lexVars(m)
		caps = append(caps, len(vs) == 1 && (vs[0].captures() || vs[0].has("_line_")))
		return "\x00"
	})
	seen := 0 // variables before the current word
	for _, tok := range strings.FieldsFunc(masked, func(r rune) bool { return r == ' ' || r == '\t' }) {
		if strings.ContainsRune(tok, 0) {
			seen += strings.Count(tok, "\x00")
			continue
		}
		if !literalWord(tok) {
			continue
		}
		before, after := false, false
		for i, c := range caps {
			if c && i < seen {
				before = true
			}
			if c && i >= seen {
				after = true
			}
		}
		if !(before && after) {
			return true
		}
	}
	return false
}

// literalText is the line's text outside its variables, as gottp
// compiled it (XML entities decoded), each capturing variable a NUL and
// each indicator ({{ _start_ }}, which matches no text) removed.
func (l *tmplLine) literalText() string {
	return varRe.ReplaceAllStringFunc(l.src, func(m string) string {
		vs := lexVars(m)
		if len(vs) == 1 && !vs[0].captures() && !vs[0].has("_line_") {
			return ""
		}
		return "\x00"
	})
}

// literalWord reports whether tok is a word of two or more letters with no
// digit.
func literalWord(tok string) bool {
	if strings.ContainsAny(tok, "0123456789") {
		return false
	}
	run := 0
	for _, c := range tok {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			run++
			if run >= 2 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

// patternEngine is gottp's pattern registry (WORD, DIGIT, _line_, ...).
var patternEngine = pattern.NewEngine()

// isPatternName reports whether s names one of gottp's patterns, which
// gottp and Python TTP read as that pattern rather than as text.
func isPatternName(s string) bool {
	if _, ok := patternEngine.GetBuiltinPattern(s); ok {
		return true
	}
	for _, n := range patternEngine.PatternNames() {
		if n == s {
			return true
		}
	}
	return false
}

const regexMeta = `.^$*+?()[]{}|\`

// literalRegex reports whether re matches only one fixed text: no
// metacharacter unless escaped, and no escape that is a class (\d, \S, ...).
func literalRegex(re string) bool {
	if re == "" {
		return false
	}
	for i := 0; i < len(re); i++ {
		c := re[i]
		if c == '\\' {
			if i+1 >= len(re) {
				return false
			}
			n := re[i+1]
			if (n >= 'a' && n <= 'z') || (n >= 'A' && n <= 'Z') || (n >= '0' && n <= '9') {
				return false
			}
			i++
			continue
		}
		if strings.IndexByte(regexMeta, c) >= 0 {
			return false
		}
	}
	return true
}

// separatorRegex reports whether re is made only of separator characters
// (- = _ ~ # : / * + . | and spaces, escaped where they are
// metacharacters, or \s), each optionally repeated: "-+", "=+", "\s+",
// "-+\s+-+".
func separatorRegex(re string) bool {
	if re == "" {
		return false
	}
	for i := 0; i < len(re); {
		switch c := re[i]; {
		case c == '\\':
			if i+1 >= len(re) || !strings.ContainsRune(`-=_~#:/*+.| s`, rune(re[i+1])) {
				return false
			}
			i += 2
		case strings.ContainsRune(`-=_~#:/ `, rune(c)):
			i++
		default:
			return false
		}
		// An optional quantifier.
		if i < len(re) {
			switch re[i] {
			case '+', '*', '?':
				i++
			case '{':
				end := strings.IndexByte(re[i:], '}')
				if end < 0 {
					return false
				}
				for _, d := range re[i+1 : i+end] {
					if (d < '0' || d > '9') && d != ',' {
						return false
					}
				}
				i += end + 1
			}
		}
	}
	return true
}

// literalText reports whether s is plain text: non-empty, with no regex or
// wildcard character.
func literalText(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, regexMeta)
}
