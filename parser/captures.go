package parser

import (
	"errors"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/smhook"
)

// Capture is one value a data group's variable captured from a sample line,
// read from the parse's source map. The sample guard uses captures to flag
// sensitive variables by name (its field layer).
type Capture struct {
	// Line and Column are 1-based; Column counts bytes from the start of
	// the line.
	Line   int
	Column int
	// Variable is the variable path: the names of the groups that hold the
	// variable, outermost first, each without its trailing "*", then the
	// variable's name, joined by "." ("interfaces.description"). A group
	// name that is itself a path (name="bgp.neighbors") keeps its dots.
	Variable string
	// Name is the variable's name, the last part of Variable.
	Name string
	// Value is the sample text the variable captured, before any function
	// changed it.
	Value string
}

// Captures parses text with the parser's template (compiled with Sandbox, as
// gate 1 does) and returns every value a data group's variable captured,
// sorted by line, column and variable path. Void groups capture nothing, and
// indicators (_start_, ignore and the like) are not captures. It returns an
// error when the template doesn't compile or the parse fails.
func (p *Parser) Captures(text []byte) ([]Capture, error) {
	if p.Manifest.MultiInput() {
		return nil, ErrMultiInputUnsupported
	}
	ct, err := gottp.CompileTemplateWithOptions(string(p.Template), &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, err
	}
	cc := smhook.Compiled(ct)
	if cc == nil {
		return nil, errors.New("can't read the compiled template")
	}
	info := analyzeTemplate(string(p.Template), cc)
	sm, err := smhook.Parse(ct, map[string]string{sampleInput: string(text)}, p.Limits.parseOptions(nil))
	if err != nil {
		p.Limits.note(err)
		return nil, err
	}
	in := sm.Inputs[sampleInput]
	if in == nil {
		return nil, nil
	}
	lines := strings.Split(string(text), "\n")
	var out []Capture
	seen := map[Capture]bool{}
	for i, lm := range in.Lines {
		if lm == nil || i >= len(lines) {
			continue
		}
		line := strings.TrimSuffix(lines[i], "\r")
		for _, m := range lm.Matches {
			var d *compiled.MatchDetail
			if sm.Detail != nil {
				d = sm.Detail[m]
			}
			if d == nil {
				continue
			}
			g := info.byGroup[d.Group]
			if g == nil || g.void {
				continue
			}
			prefix := groupPath(g)
			for name, r := range m.Variables {
				if r == nil || pattern.IsNonCapturingVar(name) || pattern.IsMarkerVar(name) {
					continue
				}
				if r.StartCol < 0 || r.EndCol > len(line) || r.StartCol >= r.EndCol {
					continue
				}
				c := Capture{Line: i + 1, Column: r.StartCol + 1, Name: name, Value: line[r.StartCol:r.EndCol]}
				c.Variable = name
				if prefix != "" {
					c.Variable = prefix + "." + name
				}
				if !seen[c] {
					seen[c] = true
					out = append(out, c)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Variable < b.Variable
	})
	return out, nil
}

// groupPath is the dotted path of g's group names, outermost first, each
// without its trailing "*". An unnamed group adds nothing.
func groupPath(g *tmplGroup) string {
	var parts []string
	for ; g != nil; g = g.parent {
		name := strings.TrimRight(g.cg.Name, "*")
		if pc := g.cg.PathChar; pc != "" && pc != "." {
			name = strings.ReplaceAll(name, pc, ".")
		}
		if name != "" {
			parts = append(parts, name)
		}
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, ".")
}
