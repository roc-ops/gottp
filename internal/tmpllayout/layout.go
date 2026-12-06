// Package tmpllayout ties a compiled template to its text: the template
// line of each group's <group> tag and of each of its patterns, and the
// template's tags read as XML, as Python TTP's parser reads them. gottp's
// parser package (gate 1, the template allowlist) and the public source
// map's MatchMapping.TemplateLine both read it, so they agree on every
// line.
package tmpllayout

import (
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
)

// Layout is where a compiled template's groups and patterns stand in its
// text (Analyze).
type Layout struct {
	// Lines are the template text's lines.
	Lines []string
	// XML is the template read as XML.
	XML *XML
	// Groups maps each compiled group (at any depth) to where it stands.
	Groups map[*compiler.CompiledGroup]*Group
	// unliteralLines are Lines with comments, CDATA sections and
	// processing instructions blanked out, when findGroupTag needs them.
	unliteralLines []string
}

// Group is where one compiled group stands in the template text.
type Group struct {
	// TagLine is the 1-based line of the <group> tag; 0 if not found.
	TagLine int
	// PatternLines holds, for each of the group's patterns (by
	// PatternIndex), its 1-based template line; 0 when it isn't found, and
	// for the empty pattern whitespace before a nested <group> tag
	// compiles to, which is on no line of its own.
	PatternLines []int
}

// Analyze finds where the groups of ct, compiled from text, stand in text.
// It walks the groups in template order (each group's own lines, its
// children, then its lines after the children), each found at or after the
// line the last one was found on: a pattern's line is the next line whose
// text, trimmed and with XML entities decoded, is the pattern's.
func Analyze(text string, ct *compiler.CompiledTemplate) *Layout {
	l := &Layout{
		Lines:  strings.Split(text, "\n"),
		XML:    ReadXML(text),
		Groups: map[*compiler.CompiledGroup]*Group{},
	}
	if ct == nil {
		return l
	}
	cursor := 0
	var build func(cg *compiler.CompiledGroup)
	build = func(cg *compiler.CompiledGroup) {
		g := &Group{PatternLines: make([]int, len(cg.Patterns))}
		if i := l.findGroupTag(cursor); i >= 0 {
			g.TagLine = i + 1
			cursor = i + 1
		}
		place := func(tail bool) {
			for i, cp := range cg.Patterns {
				if cp.Tail != tail {
					continue
				}
				src := strings.TrimSpace(cp.Original)
				// The compiled pattern has the line's XML entities
				// decoded ("&amp;" is "&"); the template text doesn't.
				// The whitespace before a nested <group> tag compiles to
				// an empty pattern, which is on no line of its own:
				// searching for it would match the next blank line and
				// skip every group tag before it.
				if src == "" {
					continue
				}
				if j := l.Find(cursor, func(s string) bool { return strings.TrimSpace(html.UnescapeString(s)) == src }); j >= 0 {
					g.PatternLines[i] = j + 1
					cursor = j + 1
				}
			}
		}
		place(false)
		for _, child := range cg.Groups {
			build(child)
		}
		place(true)
		l.Groups[cg] = g
	}
	for _, cg := range ct.Groups {
		build(cg)
	}
	l.aliasOwn(ct)
	return l
}

// aliasOwn gives the groups of ct.Own, the template a template with child
// templates parses its own groups with, compiled apart from ct.Groups, the
// places of the groups they were compiled from: ct's own top groups
// (Template 0), in order, and their children, pairwise.
func (l *Layout) aliasOwn(ct *compiler.CompiledTemplate) {
	if ct.Own == nil {
		return
	}
	var top []*compiler.CompiledGroup
	for _, g := range ct.Groups {
		if g.Template == 0 {
			top = append(top, g)
		}
	}
	if len(top) != len(ct.Own.Groups) {
		return
	}
	var alias func(own, orig *compiler.CompiledGroup)
	alias = func(own, orig *compiler.CompiledGroup) {
		if g := l.Groups[orig]; g != nil && len(own.Patterns) == len(orig.Patterns) {
			l.Groups[own] = g
		}
		if len(own.Groups) != len(orig.Groups) {
			return
		}
		for i := range own.Groups {
			alias(own.Groups[i], orig.Groups[i])
		}
	}
	for i, own := range ct.Own.Groups {
		alias(own, top[i])
	}
}

// LineOf returns the 1-based template line of pattern idx of the compiled
// group cg, or 0 when cg is not one of the template's groups or the line
// wasn't found.
func (l *Layout) LineOf(cg *compiler.CompiledGroup, idx int) int {
	if l == nil {
		return 0
	}
	g := l.Groups[cg]
	if g == nil || idx < 0 || idx >= len(g.PatternLines) {
		return 0
	}
	return g.PatternLines[idx]
}

// Find returns the index of the first template line at or after from that
// ok accepts, or -1.
func (l *Layout) Find(from int, ok func(string) bool) int {
	for i := from; i < len(l.Lines); i++ {
		if ok(l.Lines[i]) {
			return i
		}
	}
	return -1
}

// findGroupTag returns the index of the first template line at or after
// from that starts a <group> tag, or -1. A "<group" in a comment, a <doc>
// or <vars> is not one; when the template can't be read as XML, any
// "<group" outside a comment, CDATA section or processing instruction
// counts (#586 review).
func (l *Layout) findGroupTag(from int) int {
	if l.XML.Err != nil {
		if l.unliteralLines == nil {
			l.unliteralLines = strings.Split(BlankLiterals(strings.Join(l.Lines, "\n")), "\n")
		}
		for i := from; i < len(l.unliteralLines); i++ {
			if GroupTagRe.MatchString(l.unliteralLines[i]) {
				return i
			}
		}
		return -1
	}
	for i := from; i < len(l.Lines); i++ {
		if l.XML.GroupTags[i+1] {
			return i
		}
	}
	return -1
}

// XML is a template read as XML (ReadXML).
type XML struct {
	// Templates are the <template> tags, in order, each with its 1-based
	// line and attribute names; nested ones have Nested set.
	Templates []TemplateTag
	// Outside lists the 1-based lines holding text outside any <group>,
	// <macro>, <doc> or other tag's body.
	Outside []int
	// GroupTags holds the 1-based line each <group> tag starts on, for
	// the tags that are groups: not in a comment, <doc>, <vars> or any
	// other tag's body.
	GroupTags map[int]bool
	// Vars and Lookups are the <vars> (or <variables>, <v>) and <lookup>
	// tags, in order.
	Vars, Lookups []Tag
	// Docs are the <doc> tags, in order (#562).
	Docs []Doc
	// Err is set when the template isn't XML that can be read.
	Err error
}

// Tag is a tag's 1-based line and attributes, by lowercase name.
type Tag struct {
	Line  int
	Attrs map[string]string
}

// Doc is a <doc> tag and where it stands.
type Doc struct {
	Tag
	// Top is set when only blank text and comments come before it in
	// the template, or in its one <template> wrapper.
	Top bool
	// InGroup is set when it is inside a <group>.
	InGroup bool
	// Text is set when its body holds text that isn't blank; Child is set
	// when it holds a tag.
	Text, Child bool
	// Literal names the first comment, CDATA section, processing
	// instruction or directive in its body, or is empty; EndTag is set
	// when its body holds a literal "</doc" in any case (#581: until
	// #582, gottp's engine ended a <doc> at the first, even inside a
	// comment or CDATA section, where Python TTP's XML parser doesn't).
	Literal string
	EndTag  bool
	// BodyStart is the offset, in ReadXML's input, just after its start
	// tag.
	BodyStart int
}

// TemplateTag is a <template> tag: its 1-based line, its attribute names,
// and whether it is inside another <template>.
type TemplateTag struct {
	Line   int
	Attrs  []string
	Nested bool
}

// ReadXML reads a template's tags as XML, as Python TTP's parser
// does, skipping comments. A bare "<" that can't start a tag ("for
// <{{ vr }}>") is read as text, and a missing end tag is supplied.
func ReadXML(text string) *XML {
	out := &XML{GroupTags: map[int]bool{}}
	escaped := bareLessThanRe.ReplaceAllString(text, "&lt;$1")
	input := "<_root_>" + escaped + "</_root_>"
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	var stack []string
	// content[i] is set once stack[i] holds a tag, or text that isn't
	// blank (a <doc> must come before both; #562).
	var content []bool
	doc := -1 // the open <doc>'s index in out.Docs, or -1
	// inDoc reports whether the open tag is the open <doc>.
	inDoc := func() bool { return doc >= 0 && len(stack) > 0 && stack[len(stack)-1] == "doc" }
	// closeDoc notes a literal "</doc" in the open <doc>'s body, which
	// ends at end.
	closeDoc := func(end int) {
		dt := &out.Docs[doc]
		if end > dt.BodyStart && strings.Contains(strings.ToLower(input[dt.BodyStart:end]), "</doc") {
			dt.EndTag = true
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
			out.Err = err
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
				tag := TemplateTag{Line: line, Nested: nested}
				for _, a := range t.Attr {
					tag.Attrs = append(tag.Attrs, a.Name.Local)
				}
				out.Templates = append(out.Templates, tag)
			}
			if name == "vars" || name == "variables" || name == "v" || name == "lookup" {
				tag := Tag{Line: line, Attrs: map[string]string{}}
				for _, a := range t.Attr {
					tag.Attrs[strings.ToLower(a.Name.Local)] = a.Value
				}
				if name == "lookup" {
					out.Lookups = append(out.Lookups, tag)
				} else {
					out.Vars = append(out.Vars, tag)
				}
			}
			if name == "doc" {
				dt := Doc{Tag: Tag{Line: line, Attrs: map[string]string{}}, Top: true}
				for _, a := range t.Attr {
					dt.Attrs[strings.ToLower(a.Name.Local)] = a.Value
				}
				for i, s := range stack {
					dt.InGroup = dt.InGroup || s == "group"
					dt.Top = dt.Top && (s == "_root_" || s == "template") && (i < len(stack)-1 || !content[i])
				}
				out.Docs = append(out.Docs, dt)
			}
			if len(stack) > 0 {
				content[len(content)-1] = true
				if inDoc() {
					out.Docs[doc].Child = true
				}
			}
			if name == "group" {
				inGroups := true
				for _, s := range stack {
					inGroups = inGroups && (s == "_root_" || s == "template" || s == "group")
				}
				if inGroups {
					out.GroupTags[line] = true
				}
			}
			stack = append(stack, name)
			content = append(content, false)
			if name == "doc" {
				doc = len(out.Docs) - 1
				out.Docs[doc].BodyStart = int(d.InputOffset())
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
			if inDoc() && out.Docs[doc].Literal == "" {
				out.Docs[doc].Literal = "a comment"
			}
		case xml.ProcInst, xml.Directive:
			if len(content) > 0 {
				content[len(content)-1] = true
			}
			if inDoc() && out.Docs[doc].Literal == "" {
				out.Docs[doc].Literal = "a processing instruction"
				if _, ok := t.(xml.Directive); ok {
					out.Docs[doc].Literal = "a directive"
				}
			}
		case xml.CharData:
			if inDoc() && out.Docs[doc].Literal == "" && strings.HasPrefix(input[off:], "<![CDATA[") {
				out.Docs[doc].Literal = "a CDATA section"
			}
			if strings.TrimSpace(string(t)) != "" && len(content) > 0 {
				content[len(content)-1] = true
				if inDoc() {
					out.Docs[doc].Text = true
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
					out.Outside = append(out.Outside, n)
				}
			}
		}
	}
	sort.Ints(out.Outside)
	return out
}

// bareLessThanRe finds a "<" that can't start a tag, a comment or an end
// tag.
var bareLessThanRe = regexp.MustCompile(`<([^A-Za-z_/!?]|$)`)

// GroupTagRe finds a "<group" that may start a <group> tag, its
// attributes perhaps on the lines after.
var GroupTagRe = regexp.MustCompile(`(?im)<group(\s|>|/|$)`)

// BlankLiterals returns text with each closed comment, CDATA section and
// processing instruction blanked out, but its newlines, so its lines
// stay where they are. Once one kind's end isn't found, no later one of
// that kind is closed, so that kind is no longer looked for.
func BlankLiterals(text string) string {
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
