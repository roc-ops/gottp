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
	tree := &elementTree{anonymous: map[int]bool{}}
	escaped := bareLessThanRe.ReplaceAllString(text, "&lt;$1")
	d := xml.NewDecoder(strings.NewReader("<_root_>" + escaped + "</_root_>"))
	d.Strict = false
	d.Entity = xml.HTMLEntity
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
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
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
	// template.
	wrapper := rootTemplates == 1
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
