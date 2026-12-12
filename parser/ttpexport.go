package parser

import (
	"fmt"
	"html"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/smhook"
	"github.com/roc-ops/gottp/internal/tmpllayout"
)

// What a TTPExportWarning removed.
const (
	// TTPExportColumn: a match variable's column() calls (ADR 0007).
	TTPExportColumn = "column"
	// TTPExportYANG: a group's yang= schema binding.
	TTPExportYANG = "yang"
)

// TTPExportWarning is one gottp-only feature a Python TTP export removed.
type TTPExportWarning struct {
	// Line is the 1-based template line: the variable's line, or the
	// line of the group's <group> tag.
	Line int `json:"line"`
	// Kind is what was removed: TTPExportColumn or TTPExportYANG.
	Kind string `json:"kind"`
	// Name is the match variable's name (column), or the group's name
	// attribute (yang; "" for a group without one).
	Name string `json:"name"`
	// Values are the header texts the variable's column() calls named, in
	// template order (a call gottp reads no header from, such as column
	// with no argument, as written), or the group's yang= value.
	Values []string `json:"values"`
	// Message says what Python TTP won't do.
	Message string `json:"message"`
}

func (w TTPExportWarning) String() string {
	return fmt.Sprintf("template line %d: %s", w.Line, w.Message)
}

// ExportTTP returns template as a template Python TTP 0.10.1 runs, with a
// warning for each gottp-only feature it removed. Every other byte of the
// template is kept, and a template with none comes back byte-identical,
// with no warning. It removes:
//
//   - every column() call (gottp's built-in column check, ADR 0007; gottp
//     runs no other match variable function by that name) from every match
//     variable, with the "|" before it, and warns once per variable: Python
//     TTP logs "match variable function 'column' failed" for every match
//     and keeps the value unchecked;
//   - the yang= attribute of every <group> tag, and warns once per group:
//     Python TTP exits on a "module:path" binding (SystemExit, no results)
//     and fails on any other yang= value.
//
// Where they are is read from gottp's own compile of the template: a
// column() is removed only from a template line gottp compiles as a
// group's line, and only where it is a function of one of its {{ ... }}
// variables (split on "|" as TTP splits it; the variable's name is not a
// function). So a variable named column ({{ column }}), a macro named
// column (macro("column")), literal text and a regex holding "column(" are
// kept as written.
//
// It fails when the template doesn't compile, when a line with a column()
// or a group with yang= can't be placed in the template text (a line an
// <extend> brings in, say), when a column() comes from somewhere the
// export can't rewrite (a chain() of a template variable), or when the
// exported template doesn't compile to the same template less what was
// removed.
func ExportTTP(template []byte) ([]byte, []TTPExportWarning, error) {
	text := string(template)
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, nil, fmt.Errorf("the template doesn't compile: %v", err)
	}
	cc := smhook.Compiled(ct)
	if cc == nil {
		return nil, nil, fmt.Errorf("gottp can't read the compiled template")
	}
	layout := tmpllayout.Analyze(text, cc)

	// The template lines whose column() calls go, and the groups whose
	// yang= goes.
	var lines []int
	var bound []*compiler.CompiledGroup
	var place func(cg *compiler.CompiledGroup) error
	place = func(cg *compiler.CompiledGroup) error {
		at := layout.Groups[cg]
		if _, ok := cg.Attributes["yang"]; ok {
			if at == nil || at.TagLine < 1 {
				return fmt.Errorf("group %s has yang=, and the export can't find its <group> tag in the template text: remove yang= by hand", groupLabel(cg))
			}
			bound = append(bound, cg)
		}
		for i, cp := range cg.Patterns {
			if !usesColumn(cp) {
				continue
			}
			n := 0
			if at != nil && i < len(at.PatternLines) {
				n = at.PatternLines[i]
			}
			if n < 1 || n > len(layout.Lines) {
				return fmt.Errorf("the template line %q of group %s uses column(), and the export can't place it in the template text (a line an <extend> brings in, or one written more than once in the group): remove its column() by hand", strings.TrimSpace(cp.Original), groupLabel(cg))
			}
			if !slices.Contains(lines, n) {
				lines = append(lines, n)
			}
		}
		for _, child := range cg.Groups {
			if err := place(child); err != nil {
				return err
			}
		}
		return nil
	}
	for _, cg := range cc.Groups {
		if err := place(cg); err != nil {
			return nil, nil, err
		}
	}
	if len(lines) == 0 && len(bound) == 0 {
		return template, nil, nil
	}

	// column(): line by line, so no line moves.
	slices.Sort(lines)
	out := slices.Clone(layout.Lines)
	var warnings []TTPExportWarning
	for _, n := range lines {
		stripped, ws := stripColumnLine(out[n-1], n)
		out[n-1] = stripped
		warnings = append(warnings, ws...)
	}
	result := strings.Join(out, "\n")

	// yang=: each tag's attribute with the whitespace before it, last
	// first, after the column() edits (which no tag line holds).
	if len(bound) > 0 {
		var err error
		var ws []TTPExportWarning
		if result, ws, err = stripYANG(result, bound, layout); err != nil {
			return nil, nil, err
		}
		warnings = append(warnings, ws...)
		sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Line < warnings[j].Line })
	}

	// The export must compile to the same template less what was
	// removed: no column() left (one a chain() brings in stays), no
	// yang=, and every group, attribute, line and variable as before.
	ct2, err := gottp.CompileTemplateWithOptions(result, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, nil, fmt.Errorf("the exported template doesn't compile: %v", err)
	}
	cc2 := smhook.Compiled(ct2)
	if cc2 == nil {
		return nil, nil, fmt.Errorf("gottp can't read the compiled template")
	}
	if err := sameLessGottpOnly(cc.Groups, cc2.Groups); err != nil {
		return nil, nil, err
	}
	return []byte(result), warnings, nil
}

// usesColumn reports whether a compiled line has a column() call.
func usesColumn(cp *pattern.CompiledPattern) bool {
	if len(cp.ColumnHeaders) > 0 {
		return true
	}
	for _, v := range cp.Variables {
		if slices.ContainsFunc(v.Functions, isColumnCall) {
			return true
		}
	}
	return false
}

func isColumnCall(f string) bool { return pattern.FunctionName(f) == pattern.ColumnFunction }

// stripColumnLine removes every column() function from the {{ ... }}
// variables of template line line (number n), as the compiler reads them:
// the inside of each variable split on every "|", the first part the
// name, each other part a function. A removed function takes the "|"
// before it, so ` x | column("A") | upper ` becomes ` x | upper `. It
// returns one warning per variable it changed.
func stripColumnLine(line string, n int) (string, []TTPExportWarning) {
	var warnings []TTPExportWarning
	out := varRe.ReplaceAllStringFunc(line, func(m string) string {
		parts := strings.Split(m[2:len(m)-2], "|")
		kept := []string{parts[0]}
		var headers, calls []string
		for _, part := range parts[1:] {
			fn := html.UnescapeString(strings.TrimSpace(part))
			if !isColumnCall(fn) {
				kept = append(kept, part)
				continue
			}
			h, ok := columnHeader(fn)
			headers = append(headers, h)
			if ok {
				h = fmt.Sprintf("column(%q)", h)
			}
			calls = append(calls, h)
		}
		if headers == nil {
			return m
		}
		name := html.UnescapeString(strings.TrimSpace(parts[0]))
		warnings = append(warnings, TTPExportWarning{
			Line:    n,
			Kind:    TTPExportColumn,
			Name:    name,
			Values:  headers,
			Message: fmt.Sprintf("variable %s: removed %s; Python TTP won't check that its value sits under that column's header", name, strings.Join(calls, ", ")),
		})
		return "{{" + strings.Join(kept, "|") + "}}"
	})
	return out, warnings
}

// columnHeader is the header text a column() call names, and true; or the
// call as written, and false, when gottp reads no header from it (gottp's
// check then fails every value).
func columnHeader(fn string) (string, bool) {
	c, err := call.Parse(fn)
	if err == nil && len(c.Args) == 1 && len(c.Kwargs) == 0 && len(c.BareWords) == 0 {
		if h, ok := c.Args[0].(string); ok && pattern.ValidColumnHeader(h) {
			return h, true
		}
	}
	return fn, false
}

// stripYANG removes the yang= attribute, with the whitespace before it,
// from the <group> tag of each group of bound in text, whose lines are
// those of layout.
func stripYANG(text string, bound []*compiler.CompiledGroup, layout *tmpllayout.Layout) (string, []TTPExportWarning, error) {
	starts := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	type edit struct{ start, end int }
	var edits []edit
	var warnings []TTPExportWarning
	for _, cg := range bound {
		n := layout.Groups[cg].TagLine
		if n > len(starts) {
			return "", nil, fmt.Errorf("can't find the <group> tag of group %s in the template", groupLabel(cg))
		}
		lineEnd := len(text)
		if n < len(starts) {
			lineEnd = starts[n]
		}
		locs := tmpllayout.GroupTagRe.FindAllStringIndex(text[starts[n-1]:lineEnd], -1)
		if len(locs) != 1 {
			return "", nil, fmt.Errorf("template line %d holds %d <group> tags; the export removes yang= only where a line holds one: remove it by hand", n, len(locs))
		}
		tag, err := readGroupTag(text, starts[n-1]+locs[0][0])
		if err != nil {
			return "", nil, fmt.Errorf("template line %d: %v", n, err)
		}
		if tag.yang == nil || html.UnescapeString(tag.attr("name")) != cg.Attributes["name"] {
			return "", nil, fmt.Errorf("template line %d: the <group> tag there is not the tag of group %s", n, groupLabel(cg))
		}
		edits = append(edits, edit{tag.yang.wsStart, tag.yang.end})
		v := cg.Attributes["yang"]
		warnings = append(warnings, TTPExportWarning{
			Line:    n,
			Kind:    TTPExportYANG,
			Name:    cg.Attributes["name"],
			Values:  []string{v},
			Message: fmt.Sprintf("group %s: removed yang=%q; Python TTP stops on a yang= attribute, and has no schema binding to check its output against", groupLabel(cg), v),
		})
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	for _, e := range edits {
		text = text[:e.start] + text[e.end:]
	}
	return text, warnings, nil
}

// sameLessGottpOnly checks that groups b, compiled from the exported
// template, are groups a with every column() call and yang= removed and
// nothing else changed.
func sameLessGottpOnly(a, b []*compiler.CompiledGroup) error {
	if len(a) != len(b) {
		return fmt.Errorf("the export changed the template's groups")
	}
	for i := range a {
		ga, gb := a[i], b[i]
		if _, ok := gb.Attributes["yang"]; ok {
			return fmt.Errorf("group %s keeps a yang= the export can't remove: remove it by hand", groupLabel(ga))
		}
		attrs := maps.Clone(ga.Attributes)
		delete(attrs, "yang")
		if !maps.Equal(attrs, gb.Attributes) || len(ga.Patterns) != len(gb.Patterns) {
			return fmt.Errorf("the export changed more than yang= and column() in group %s", groupLabel(ga))
		}
		for j, pa := range ga.Patterns {
			pb := gb.Patterns[j]
			if usesColumn(pb) {
				return fmt.Errorf("the template line %q keeps a column() the export can't remove (one a chain() brings in from a template variable): remove it from the variable by hand", strings.TrimSpace(pa.Original))
			}
			if !slices.Equal(pa.VariableOrder, pb.VariableOrder) {
				return fmt.Errorf("the export changed the variables of the template line %q", strings.TrimSpace(pa.Original))
			}
			for name, va := range pa.Variables {
				vb := pb.Variables[name]
				if vb == nil || !slices.Equal(slices.DeleteFunc(slices.Clone(va.Functions), isColumnCall), vb.Functions) {
					return fmt.Errorf("the export changed more than column() on the template line %q", strings.TrimSpace(pa.Original))
				}
			}
		}
		if err := sameLessGottpOnly(ga.Groups, gb.Groups); err != nil {
			return err
		}
	}
	return nil
}
