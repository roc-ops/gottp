package tmpllayout

import (
	"encoding/xml"
	"io"
	"strings"
)

// element is a <group> of the template text, or a tag inside a group that
// gottp's compiler may read as a child group (<input>, <macro>, <doc> and
// the other lower-case long tags, #305; <g>, <i>, <Group> and other tags it
// reads as a tag or as text by where they are), as readElements reads it.
type element struct {
	line    int    // 1-based line of its start tag
	endLine int    // 1-based line of its end tag (line for <x/>)
	name    string // its name attribute ("" for none)
	// either is set for a tag gottp reads as a tag or as text by where it
	// is (scanShortTags): which one is decided by the compiled groups'
	// count (Analyze).
	either bool
	// tmpl is, for a top-level group, the 1-based index of the child
	// <template> it is in, as compiler.CompiledGroup.Template counts them;
	// 0 for a group of the top template.
	tmpl     int
	children []*element
	// own holds the 1-based lines holding text of its own: text directly
	// in it, or in a tag gottp reads as text (<td>), but not in a comment,
	// a child group or another tag.
	own map[int]bool
	// doubt is set when it holds a tag inside a tag gottp reads as text,
	// which gottp may read either way: its lines and children are then not
	// placed.
	doubt bool
}

// allOwn returns the lines of el's own text and its descendants': its
// text when gottp reads el as text.
func (el *element) allOwn(into map[int]bool) {
	into[el.line], into[el.endLine] = true, true
	for n := range el.own {
		into[n] = true
	}
	for _, c := range el.children {
		c.allOwn(into)
	}
}

// elementTree is the template's groups as readElements reads them.
type elementTree struct {
	top []*element
	// anonymous holds the lines of text outside any tag (or in the top
	// template only): the implicit group of a template without groups.
	anonymous map[int]bool
	// doubt is set when the groups can't be tied to the compiled ones
	// without doubt: an <extend> outside a group (which adds groups the
	// text doesn't show), or a <template> inside a child <template>.
	doubt bool
	// text holds, by 1-based line, the character data the XML reader gave
	// on the line, read as gottp's compiler reads it (internal/parser
	// xmlReader: the XML entities decoded, others such as &nbsp; kept, a
	// CDATA section's text kept, a comment dropped).
	text map[int]string
	// tag, literal and pi mark the lines holding (part of) a tag, a
	// comment or CDATA section, and a processing instruction or directive.
	tag, literal, pi map[int]bool
}

// lineText returns the text gottp's compiler reads on line n, trimmed, or
// ok false when it can't be told: a line holding a tag (which may be text
// to gottp) is read raw, and only when it holds nothing the XML reader
// changes (an entity, a comment, a CDATA section); a line holding a
// processing instruction is never read.
func (t *elementTree) lineText(lines []string, n int) (string, bool) {
	switch {
	case n < 1 || n > len(lines), t.pi[n]:
		return "", false
	case t.tag[n]:
		raw := lines[n-1]
		if strings.ContainsRune(raw, '&') || t.literal[n] {
			return "", false
		}
		return strings.TrimSpace(raw), true
	}
	return strings.TrimSpace(t.text[n]), true
}

// childGroupTags are the tags gottp's compiler reads as a child group when
// they are inside a group (internal/parser parseGroupIn, #305).
var childGroupTags = map[string]bool{
	"group": true, "vars": true, "variables": true, "input": true, "output": true,
	"lookup": true, "macro": true, "doc": true, "template": true,
}

// eitherWayTags are tag names gottp reads as a tag or as text by where
// they are (internal/parser scanShortTags): TTP's short names, and the
// long names in another case than lower case.
var eitherWayTags = map[string]bool{
	"v": true, "g": true, "grp": true, "i": true, "in": true, "o": true, "out": true,
	"template": true, "group": true, "vars": true, "variables": true, "input": true,
	"output": true, "lookup": true, "macro": true, "doc": true,
}

func eitherWay(raw string) bool {
	lower := strings.ToLower(raw)
	return eitherWayTags[lower] && (raw != lower || !childGroupTags[lower])
}

// groupish reports whether raw may be read as a <group> tag.
func groupish(raw string) bool {
	lower := strings.ToLower(raw)
	return lower == "group" || lower == "g" || lower == "grp"
}

// readElements reads text's groups as XML, as ReadXML reads its tags. It
// returns nil when the text can't be read as XML.
func readElements(text string) *elementTree {
	type frameKind int
	const (
		root frameKind = iota
		tmplFrame
		groupFrame
		transparent // a tag gottp reads as text, inside a group
		other
	)
	type frame struct {
		kind frameKind
		el   *element
		// rootTmpl is, for a template frame, its index among the
		// templates at the top of the text (1-based), and child its index
		// among the templates inside it.
		rootTmpl, child int
	}
	type topGroup struct {
		el              *element
		rootTmpl, child int
	}
	tree := &elementTree{anonymous: map[int]bool{}, text: map[int]string{}, tag: map[int]bool{}, literal: map[int]bool{}, pi: map[int]bool{}}
	input := "<_root_>" + escapeOutsideCDATA(text) + "</_root_>"
	// As gottp's compiler reads the template: not strict, and no entity
	// but XML's own (an unknown one, &nbsp;, stays as it is).
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	mark := func(set map[int]bool, from, to int) {
		for n := from; n <= to; n++ {
			set[n] = true
		}
	}
	var stack []frame
	var tops []topGroup
	rootTemplates := 0
	childCount := map[int]int{} // children seen so far, by root template
	// owner is the frame text and tags in the open tag belong to: the
	// nearest frame that isn't a tag read as text.
	owner := func() frame {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].kind != transparent {
				return stack[i]
			}
		}
		return frame{kind: other}
	}
	for {
		line, _ := d.InputPos()
		off := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		last, _ := d.InputPos()
		switch t := tok.(type) {
		case xml.StartElement, xml.EndElement:
			if len(stack) > 0 {
				mark(tree.tag, line, last)
			}
		case xml.Comment:
			mark(tree.literal, line, last)
		case xml.ProcInst, xml.Directive:
			mark(tree.pi, line, last)
		case xml.CharData:
			if strings.HasPrefix(input[off:], "<![CDATA[") {
				mark(tree.literal, line, last)
			}
			for i, p := range strings.Split(string(t), "\n") {
				tree.text[line+i] += p
			}
		}
		switch t := tok.(type) {
		case xml.StartElement:
			raw := t.Name.Local
			if len(stack) == 0 {
				stack = append(stack, frame{kind: root})
				continue
			}
			name := ""
			for _, a := range t.Attr {
				if strings.EqualFold(a.Name.Local, "name") {
					name = a.Value
				}
			}
			own := owner()
			direct := stack[len(stack)-1].kind != transparent
			switch own.kind {
			case groupFrame:
				switch {
				case !direct && (childGroupTags[raw] || eitherWay(raw) || raw == "extend"):
					own.el.doubt = true
					stack = append(stack, frame{kind: other})
				case childGroupTags[raw], eitherWay(raw):
					el := &element{line: line, name: name, own: map[int]bool{}, either: eitherWay(raw)}
					own.el.children = append(own.el.children, el)
					stack = append(stack, frame{kind: groupFrame, el: el})
				case raw == "extend":
					// The extend's lines are not in the text; the count
					// rule (Analyze) and the children's count find it.
					stack = append(stack, frame{kind: other})
				default:
					// Read as text: its tag's line is a line of text.
					own.el.own[line] = true
					stack = append(stack, frame{kind: transparent})
				}
			case root, tmplFrame:
				switch {
				case groupish(raw):
					el := &element{line: line, name: name, own: map[int]bool{}, either: raw != "group"}
					tops = append(tops, topGroup{el: el, rootTmpl: own.rootTmpl, child: own.child})
					stack = append(stack, frame{kind: groupFrame, el: el})
				case strings.EqualFold(raw, "template"):
					f := frame{kind: tmplFrame}
					switch {
					case own.kind == root:
						rootTemplates++
						f.rootTmpl = rootTemplates
					case own.child == 0:
						childCount[own.rootTmpl]++
						f.rootTmpl, f.child = own.rootTmpl, childCount[own.rootTmpl]
					default:
						// A template inside a child template.
						tree.doubt = true
					}
					stack = append(stack, f)
				case raw == "extend":
					tree.doubt = true
					stack = append(stack, frame{kind: other})
				default:
					stack = append(stack, frame{kind: other})
				}
			default:
				stack = append(stack, frame{kind: other})
			}
		case xml.EndElement:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				switch {
				case top.kind == transparent:
					if own := owner(); own.kind == groupFrame {
						own.el.own[line] = true
					}
				case top.el != nil:
					top.el.endLine = line
				}
			}
		case xml.CharData:
			own := owner()
			var into map[int]bool
			switch {
			case own.kind == groupFrame:
				into = own.el.own
			case own.kind == root || (own.kind == tmplFrame && own.child == 0):
				into = tree.anonymous
			default:
				continue
			}
			for i, p := range strings.Split(string(t), "\n") {
				if strings.TrimSpace(p) != "" {
					into[line+i] = true
				}
			}
		}
	}
	// One template at the top of the text, with every group in it, is the
	// top template, whose child templates are numbered 1, 2, ...;
	// otherwise each is a child template of the text's implicit top
	// template. gottp's compiler (internal/parser parseRoot) reads the
	// text as its own top template only when it starts with the template
	// tag: one after a <vars> or a <macro> is a child template.
	wrapper := rootTemplates == 1 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "<template")
	for _, g := range tops {
		wrapper = wrapper && g.rootTmpl == 1
	}
	for _, g := range tops {
		switch {
		case wrapper:
			g.el.tmpl = g.child
		case g.child > 0:
			tree.doubt = true
		default:
			g.el.tmpl = g.rootTmpl
		}
		tree.top = append(tree.top, g.el)
	}
	return tree
}

// escapeOutsideCDATA writes each bare "<" of text (bareLessThanRe) as
// &lt;, as ReadXML does, but not inside a CDATA section, whose text the
// XML reader keeps as it is.
func escapeOutsideCDATA(text string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, "<![CDATA[")
		if i < 0 {
			b.WriteString(bareLessThanRe.ReplaceAllString(text, "&lt;$1"))
			return b.String()
		}
		b.WriteString(bareLessThanRe.ReplaceAllString(text[:i], "&lt;$1"))
		end := strings.Index(text[i:], "]]>")
		if end < 0 {
			b.WriteString(text[i:])
			return b.String()
		}
		end += i + len("]]>")
		b.WriteString(text[i:end])
		text = text[end:]
	}
}
