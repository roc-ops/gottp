package parser

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
)

// templateInfo is the structure of a template that gate 1 and the template
// allowlist check: its groups and their lines, each tied to its line in the
// template text. It comes from gottp's own compiler, so a group's lines are
// exactly the patterns a source map's PatternIndex counts.
type templateInfo struct {
	compiled *compiler.CompiledTemplate
	lines    []string // the template text's lines
	groups   []*tmplGroup
	// byName lists every group (at any depth) by its name, the source
	// map's GroupName.
	byName map[string][]*tmplGroup
	// outside is the first template line outside any group (0 if none),
	// and outsideText its text.
	outside     int
	outsideText string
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
	text   string
	vars   []*tmplVar
	cp     *pattern.CompiledPattern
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

func analyzeTemplate(text string) (*templateInfo, error) {
	ct, err := compiler.CompileTextWithOptions(text, compiler.Options{Sandbox: true})
	if err != nil {
		return nil, err
	}
	info := &templateInfo{
		compiled: ct,
		lines:    strings.Split(text, "\n"),
		byName:   map[string][]*tmplGroup{},
	}
	cursor := 0
	var build func(cg *compiler.CompiledGroup, parent *tmplGroup) *tmplGroup
	build = func(cg *compiler.CompiledGroup, parent *tmplGroup) *tmplGroup {
		g := &tmplGroup{cg: cg, parent: parent, depth: 1, void: isVoid(cg)}
		if parent != nil {
			g.depth = parent.depth + 1
			g.void = g.void || parent.void
		}
		if i := info.find(cursor, func(l string) bool { return groupTagRe.MatchString(l) }); i >= 0 {
			g.tagLine = i + 1
			cursor = i + 1
		}
		g.lines = make([]*tmplLine, len(cg.Patterns))
		place := func(tail bool) {
			for i, cp := range cg.Patterns {
				if cp.Tail != tail {
					continue
				}
				l := &tmplLine{group: g, text: strings.TrimSpace(cp.Original), cp: cp, vars: lexVars(cp.Original)}
				want := l.text
				if j := info.find(cursor, func(s string) bool { return strings.TrimSpace(s) == want }); j >= 0 {
					l.number = j + 1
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
		info.byName[cg.Name] = append(info.byName[cg.Name], g)
		return g
	}
	for _, cg := range ct.Groups {
		info.groups = append(info.groups, build(cg, nil))
	}

	// Lines outside any group: gottp warns about the first (Python TTP
	// drops them); a template with no tags at all is one implicit group.
	for _, w := range ct.Warnings {
		for _, prefix := range outsideWarningPrefixes {
			if rest, ok := strings.CutPrefix(w, prefix); ok {
				if q, err := strconv.Unquote(strings.TrimSpace(rest)); err == nil && info.outside == 0 {
					info.outsideText = q
					if i := info.find(0, func(s string) bool { return strings.TrimSpace(s) == q }); i >= 0 {
						info.outside = i + 1
					}
				}
			}
		}
	}
	if info.outsideText == "" && !groupTagRe.MatchString(text) {
		for i, l := range info.lines {
			if strings.TrimSpace(l) != "" {
				info.outside, info.outsideText = i+1, strings.TrimSpace(l)
				break
			}
		}
	}
	return info, nil
}

// The compile warnings about template text outside any group
// (internal/parser TopTextIgnoredWarning and its nested-template variant),
// up to the quoted line.
var outsideWarningPrefixes = []string{
	"top-level text outside any <group> is ignored because the template has XML tags (as in Python TTP): ",
	"text outside any <group> in a nested <template> is ignored (as in Python TTP): ",
}

var groupTagRe = regexp.MustCompile(`(?i)<group(\s|>|/)`)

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

// catchAll reports whether v's pattern is a catch-all: ROW, PHRASE,
// ORPHRASE, _line_, or a re() of arbitrary text.
func (v *tmplVar) catchAll() bool {
	for _, c := range v.calls {
		switch c.Name {
		case "ROW", "PHRASE", "ORPHRASE", "_line_":
			return true
		case "re":
			if len(c.Strs) > 0 {
				switch arg := c.Strs[0]; arg {
				case "ROW", "PHRASE", "ORPHRASE", "_line_":
					return true
				default:
					if arbitraryTextRegex(arg) {
						return true
					}
				}
			}
		}
	}
	return false
}

// arbitraryTextRegex reports whether a regex can match arbitrary text: it
// has an unescaped "." or a negated class "[^...]" under an unbounded or
// repeating quantifier, or a class such as [\s\S].
func arbitraryTextRegex(re string) bool {
	if strings.Contains(re, `\s\S`) || strings.Contains(re, `\S\s`) || strings.Contains(re, `\w\W`) || strings.Contains(re, `\W\w`) || strings.Contains(re, `\d\D`) || strings.Contains(re, `\D\d`) {
		return true
	}
	for i := 0; i < len(re); i++ {
		switch re[i] {
		case '\\':
			i++
		case '.':
			if quantified(re, i+1) {
				return true
			}
		case '[':
			end := classEnd(re, i)
			if end < 0 {
				return false
			}
			if i+1 < len(re) && re[i+1] == '^' && quantified(re, end+1) {
				return true
			}
			i = end
		}
	}
	return false
}

// classEnd returns the index of the "]" closing the class opened at re[i].
func classEnd(re string, i int) int {
	j := i + 1
	if j < len(re) && re[j] == '^' {
		j++
	}
	if j < len(re) && re[j] == ']' {
		j++
	}
	for ; j < len(re); j++ {
		switch re[j] {
		case '\\':
			j++
		case ']':
			return j
		}
	}
	return -1
}

// quantified reports whether re has a repeating quantifier at i.
func quantified(re string, i int) bool {
	if i >= len(re) {
		return false
	}
	switch re[i] {
	case '*', '+':
		return true
	case '{':
		end := strings.IndexByte(re[i:], '}')
		if end < 0 {
			return false
		}
		body := re[i+1 : i+end]
		lo, hi, comma := strings.Cut(body, ",")
		if !comma {
			n, err := strconv.Atoi(lo)
			return err == nil && n > 1
		}
		if hi == "" {
			return true
		}
		n, err := strconv.Atoi(hi)
		return err == nil && n > 1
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
