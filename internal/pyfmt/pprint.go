package pyfmt

import (
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// PFormat returns data as Python 3.12's pprint.pformat(data, indent=4)
// writes it, which is Python TTP's pprint formatter
// (ttp/formatters/pprint_formatter.py): PrettyPrinter's defaults width=80,
// sort_dicts=True and compact=False, with an indent of 4. A value whose
// repr fits in what is left of the line is written as its repr; a dict or
// a list that doesn't is written an item to a line, its items indented
// under the first, and a str that doesn't is split into several adjacent
// literals at line breaks and at the end of runs of whitespace (in
// parentheses at the top level).
func PFormat(data interface{}) (string, error) {
	v, err := newVal(data, 0)
	if err != nil {
		return "", err
	}
	p := &printer{width: 80, perLevel: 4, context: map[*val]bool{}}
	p.format(v, 0, 0, 0)
	return p.b.String(), nil
}

// printer is pprint.PrettyPrinter; its methods are those of the same name.
type printer struct {
	b        strings.Builder
	width    int
	perLevel int
	// context holds the lists and dicts being written, the ancestors of
	// the value being written: one of them met again is written as
	// "<Recursion on ...>", as pprint writes a value that holds itself.
	context map[*val]bool
}

func (p *printer) format(v *val, indent, allowance, level int) {
	if p.context[v] {
		p.b.WriteString(v.recursion())
		return
	}
	rep, _ := v.reprIn(p.context)
	if pyLen(rep) > p.width-indent-allowance {
		switch v.k {
		case kDict:
			p.context[v] = true
			p.pprintDict(v, indent, allowance, level+1)
			delete(p.context, v)
			return
		case kList:
			p.context[v] = true
			p.pprintList(v, indent, allowance, level+1)
			delete(p.context, v)
			return
		case kStr:
			p.pprintStr(v.s, indent, allowance, level+1)
			return
		}
	}
	p.b.WriteString(rep)
}

func (p *printer) pprintDict(v *val, indent, allowance, level int) {
	p.b.WriteByte('{')
	if p.perLevel > 1 {
		p.b.WriteString(strings.Repeat(" ", p.perLevel-1))
	}
	if len(v.keys) > 0 {
		p.formatDictItems(v, indent, allowance+1, level)
	}
	p.b.WriteByte('}')
}

func (p *printer) formatDictItems(v *val, indent, allowance, level int) {
	indent += p.perLevel
	delimnl := ",\n" + strings.Repeat(" ", indent)
	last := len(v.keys) - 1
	for i, k := range v.keys {
		rep := call.Repr(k)
		p.b.WriteString(rep)
		p.b.WriteString(": ")
		a := 1
		if i == last {
			a = allowance
		}
		p.format(v.items[i], indent+pyLen(rep)+2, a, level)
		if i != last {
			p.b.WriteString(delimnl)
		}
	}
}

func (p *printer) pprintList(v *val, indent, allowance, level int) {
	p.b.WriteByte('[')
	p.formatItems(v.items, indent, allowance+1, level)
	p.b.WriteByte(']')
}

func (p *printer) formatItems(items []*val, indent, allowance, level int) {
	indent += p.perLevel
	if p.perLevel > 1 {
		p.b.WriteString(strings.Repeat(" ", p.perLevel-1))
	}
	delimnl := ",\n" + strings.Repeat(" ", indent)
	delim := ""
	for i, item := range items {
		a := 1
		if i == len(items)-1 {
			a = allowance
		}
		p.b.WriteString(delim)
		delim = delimnl
		p.format(item, indent, a, level)
	}
}

func (p *printer) pprintStr(s string, indent, allowance, level int) {
	if s == "" {
		p.b.WriteString(call.Repr(s))
		return
	}
	var chunks []string
	lines := splitlinesKeep(s)
	if level == 1 {
		indent++
		allowance++
	}
	maxWidth := p.width - indent
	maxWidth1 := maxWidth
	var rep string
	for i, line := range lines {
		rep = call.Repr(line)
		lastLine := i == len(lines)-1
		if lastLine {
			maxWidth1 -= allowance
		}
		if pyLen(rep) <= maxWidth1 {
			chunks = append(chunks, rep)
			continue
		}
		parts := spaceRuns(line)
		maxWidth2 := maxWidth
		current := ""
		for j, part := range parts {
			candidate := current + part
			if j == len(parts)-1 && lastLine {
				maxWidth2 -= allowance
			}
			if pyLen(call.Repr(candidate)) > maxWidth2 {
				if current != "" {
					chunks = append(chunks, call.Repr(current))
				}
				current = part
			} else {
				current = candidate
			}
		}
		if current != "" {
			chunks = append(chunks, call.Repr(current))
		}
	}
	if len(chunks) == 1 {
		p.b.WriteString(rep)
		return
	}
	if level == 1 {
		p.b.WriteByte('(')
	}
	for i, c := range chunks {
		if i > 0 {
			p.b.WriteString("\n" + strings.Repeat(" ", indent))
		}
		p.b.WriteString(c)
	}
	if level == 1 {
		p.b.WriteByte(')')
	}
}

// splitlinesKeep is Python's s.splitlines(True).
func splitlinesKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexFunc(s, isLineBoundary)
		if i < 0 {
			out = append(out, s)
			break
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			w = 2
		}
		out = append(out, s[:i+w])
		s = s[i+w:]
	}
	return out
}

// isLineBoundary is a line boundary of Python's str.splitlines.
func isLineBoundary(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// spaceRuns is re.findall(r'\S*\s*', s) without its last, empty, match:
// each run of non-whitespace with the whitespace after it.
func spaceRuns(s string) []string {
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); {
		j := i
		for j < len(rs) && !pymethod.IsSpace(rs[j]) {
			j++
		}
		for j < len(rs) && pymethod.IsSpace(rs[j]) {
			j++
		}
		out = append(out, string(rs[i:j]))
		i = j
	}
	return out
}
