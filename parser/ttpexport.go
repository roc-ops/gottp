package parser

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/tmpllayout"
	"github.com/roc-ops/gottp/internal/variable"
)

// What a TTPExportWarning removed.
const (
	// TTPExportColumn: a match variable's column() calls (ADR 0007).
	TTPExportColumn = "column"
	// TTPExportColumnInvalid: a match variable's column() calls, one of
	// which gottp reads no header from (column(1), column(), column):
	// gottp never matched the line, and Python TTP reads it.
	TTPExportColumnInvalid = "column-invalid"
	// TTPExportYANG: a group's yang= schema binding.
	TTPExportYANG = "yang"
	// TTPExportExtend: an <extend template=...> the export doesn't read,
	// kept as written; nothing is removed from what it brings in.
	TTPExportExtend = "extend"
	// TTPExportColumnInVars is a column() call in a <vars> value, kept:
	// the export changes no <vars> value, and a chain() of the variable
	// in another template (one that extends this one) brings it in.
	TTPExportColumnInVars = "column-in-vars"
	// TTPExportColumnGroups: sibling groups of one name, one at least
	// with a column() the export removed (as Generate writes a table it
	// pins, one group per line, #838). Without column() each of them
	// reads the rows the others read, so Python TTP returns such a row
	// more than once, with values under another column's name. One per
	// template.
	TTPExportColumnGroups = "column-groups"
)

// TTPExportWarning is one gottp-only feature a Python TTP export removed.
type TTPExportWarning struct {
	// Line is the 1-based template line: the variable's line, the line
	// of the group's <group> tag, or the tag's line (<extend>, and the tag
	// a TTPExportHostKinds warning names) (0 when the
	// export can't tell which tag it is).
	Line int `json:"line"`
	// Kind is what was removed: TTPExportColumn, TTPExportColumnInvalid
	// or TTPExportYANG; TTPExportColumnGroups, what a removed column()
	// leaves same-named groups to do; or what was kept: TTPExportExtend, an extended
	// template the export didn't read, or TTPExportColumnInVars, a
	// column() in a <vars> value; or a part kept that Python TTP runs
	// as code or that touches the host (TTPExportHostKinds, #930).
	Kind string `json:"kind"`
	// Name is the match variable's name as gottp reads it (column), the
	// group's name attribute (yang, and column-groups' first such group;
	// "" for a group without one), the
	// extended template's path (extend), or the template variable's name
	// (column-in-vars); for a TTPExportHostKinds warning, the tag's
	// name as written in lowercase ("macro", "vars", "output", "group",
	// ...), or the match variable's name (dns).
	Name string `json:"name"`
	// Values are the header texts the variable's column() calls named, in
	// template order (a call gottp reads no header from, such as column
	// with no argument, as written), the group's yang= value, or the
	// names of the same-named groups (column-groups); for a
	// TTPExportHostKinds warning, what was found: the statement
	// (python-code), the returner, the path or setting read
	// (reads-file), dns or rdns.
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
//   - every column() call from every match variable, with the "|" before
//     it, and warns once per variable: Python TTP logs "match variable
//     function 'column' failed" for every match and keeps the value
//     unchecked. The export can't see the compile or parse options a
//     template is run with, so it takes every column() for gottp's
//     built-in check (ADR 0007), also one a custom function of that name
//     would replace. A variable whose column() gottp reads no header
//     from (column(1), column(name="A"), column("A", "B"), column())
//     never matched in gottp; its warning (TTPExportColumnInvalid) says
//     Python TTP will read the line;
//   - the yang= attribute of every <group> tag, with the spaces before it
//     on its line (never a line break, so no line moves), and warns once
//     per group: Python TTP exits on a "module:path" binding (SystemExit,
//     no results) and fails on any other yang= value.
//
// It reads no file, prints nothing and uses no network: an <extend>, and
// the include= of a <vars>, <lookup> or <output>, are not read, and the
// template's outputs, inputs and functions don't run. An <extend> is kept
// as written, with a TTPExportExtend warning: what it brings in is not
// looked at (export that template too).
//
// It also warns, without changing anything, about each part it keeps
// that Python TTP, which has no sandbox, runs as code or that touches the
// host (#930): a <macro>, a python body gottp doesn't read as name =
// value lines with literal values, a file, syslog or terminal returner,
// a file read and dns or rdns (TTPExportHostKinds; hostAccess).
//
// Where they are is read from gottp's own compile of the template: a
// column() is removed only from a template line gottp compiles as a
// group's line, and only where it is a function of one of its {{ ... }}
// variables (split on "|" as TTP splits it; the variable's name is not a
// function). So a variable named column ({{ column }}), a macro named
// column (macro("column")), literal text, a comment and a regex holding
// "column(" are kept as written.
//
// It fails when the template doesn't compile (its error then also says
// what of the above the template text holds), when a line with a column()
// or a group with yang= can't be placed in the template text, when a
// column() comes from somewhere the export can't rewrite (a chain() of a
// template variable), when a chain() names a variable the export can't
// see (one a <vars include=...> may define), or when the exported
// template doesn't compile to the same template less what was removed.
func ExportTTP(template []byte) ([]byte, []TTPExportWarning, error) {
	text := string(template)
	cc, skipped, err := compileForExport(text)
	if err != nil {
		// What Python TTP runs as code or that touches the host is read
		// from the text, so it is still said, in the error (#952 review
		// r952c: a jinja2 format set in a YAML body is no output gottp
		// compiles).
		var host []string
		for _, w := range hostAccess(text, nil, nil) {
			host = append(host, w.String())
		}
		if len(host) > 0 {
			return nil, nil, fmt.Errorf("gottp can't compile the template, and the export finds what to remove in gottp's compiled template: %v; in Python TTP, which has no sandbox, the template also holds: %s", err, strings.Join(host, "; "))
		}
		return nil, nil, fmt.Errorf("gottp can't compile the template, and the export finds what to remove in gottp's compiled template: %v", err)
	}
	// The layout reads an <extend> as lines it can't see; the compile
	// read none, so it is placed in the text without them.
	layout := tmpllayout.Analyze(blankExtends(text), cc)
	warnings, err := skippedFiles(text, cc, skipped)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, columnInVars(text, cc)...)
	unread, err := varsNotRun(text, cc)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, unread...)
	warnings = append(warnings, hostAccess(text, cc, layout)...)
	sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Line < warnings[j].Line })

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
				return fmt.Errorf("the template line %q of group %s uses column(), and the export can't place it in the template text (a line written more than once in the group): remove its column() by hand", strings.TrimSpace(cp.Original), groupLabel(cg))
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
		return template, warnings, nil
	}

	// column(): line by line, so no line moves; never in a comment.
	slices.Sort(lines)
	out := strings.Split(text, "\n")
	blank := strings.Split(blankComments(text), "\n")
	for _, n := range lines {
		stripped, ws := stripColumnLine(out[n-1], blank[n-1], n)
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
	}
	if w, ok := columnGroups(cc, layout, lines); ok {
		warnings = append(warnings, w)
	}
	sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Line < warnings[j].Line })

	// The export must compile to the same template less what was
	// removed: no column() left (one a chain() brings in stays), no
	// yang=, and every group, attribute, line and variable as before.
	cc2, _, err := compileForExport(result)
	if err != nil {
		return nil, nil, fmt.Errorf("the exported template doesn't compile: %v", err)
	}
	if err := sameLessGottpOnly(cc.Groups, cc2.Groups); err != nil {
		return nil, nil, err
	}
	return []byte(result), warnings, nil
}

// columnGroups returns the template's one TTPExportColumnGroups warning:
// when two sibling groups (of one parent, or both top-level) have the
// same name= and one of them has a line whose column() the export
// removed (a template line in stripped). gottp told their lines apart by
// column(); Python TTP reads a row with each line that matches it. The
// warning is on the first such group's <group> tag line and names every
// such group name, in template order.
func columnGroups(cc *compiler.CompiledTemplate, layout *tmpllayout.Layout, stripped []int) (TTPExportWarning, bool) {
	var names []string
	first := 0
	var walk func(gs []*compiler.CompiledGroup)
	walk = func(gs []*compiler.CompiledGroup) {
		byName := map[string][]*compiler.CompiledGroup{}
		var order []string
		for _, cg := range gs {
			n := cg.Attributes["name"]
			if n == "" {
				continue
			}
			if _, ok := byName[n]; !ok {
				order = append(order, n)
			}
			byName[n] = append(byName[n], cg)
		}
		for _, n := range order {
			same := byName[n]
			if len(same) < 2 || !slices.ContainsFunc(same, func(cg *compiler.CompiledGroup) bool { return strippedIn(cg, layout, stripped) }) {
				continue
			}
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
			if at := layout.Groups[same[0]]; at != nil && at.TagLine > 0 && (first == 0 || at.TagLine < first) {
				first = at.TagLine
			}
		}
		for _, cg := range gs {
			walk(cg.Groups)
		}
	}
	walk(cc.Groups)
	if len(names) == 0 {
		return TTPExportWarning{}, false
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return TTPExportWarning{
		Line:    first,
		Kind:    TTPExportColumnGroups,
		Name:    names[0],
		Values:  names,
		Message: fmt.Sprintf("groups of the same name (%s) had their lines told apart by the removed column(): Python TTP reads a row with every line that matches it, so it will return such rows more than once, with values under another column's name", strings.Join(quoted, ", ")),
	}, true
}

// strippedIn reports whether a line of group cg (not of its children) is
// one whose column() the export removed.
func strippedIn(cg *compiler.CompiledGroup, layout *tmpllayout.Layout, stripped []int) bool {
	at := layout.Groups[cg]
	if at == nil {
		return false
	}
	for i, cp := range cg.Patterns {
		if i < len(at.PatternLines) && usesColumn(cp) && slices.Contains(stripped, at.PatternLines[i]) {
			return true
		}
	}
	return false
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
// the inside of each variable split on every "|", as TTP splits it, the
// first part the name, each other part a function. A removed function
// takes the "|" before it, so ` x | column("A") | upper ` becomes
// ` x | upper `. blank is the line with comments and processing
// instructions blanked out (blankComments): a variable there is kept as
// written. A CDATA section's text is template text, so it is read. It returns one warning per variable
// it changed.
func stripColumnLine(line, blank string, n int) (string, []TTPExportWarning) {
	var warnings []TTPExportWarning
	var b strings.Builder
	last := 0
	for _, loc := range varRe.FindAllStringIndex(line, -1) {
		m := line[loc[0]:loc[1]]
		if loc[1] > len(blank) || blank[loc[0]:loc[1]] != m {
			continue // in a comment: text, not a variable
		}
		stripped, w, ok := stripColumnVar(m, n)
		if !ok {
			continue
		}
		b.WriteString(line[last:loc[0]])
		b.WriteString(stripped)
		last = loc[1]
		warnings = append(warnings, w)
	}
	if warnings == nil {
		return line, nil
	}
	b.WriteString(line[last:])
	return b.String(), warnings
}

// stripColumnVar removes the column() functions of one {{ ... }} variable
// m of template line n, and returns its warning; ok is false when it has
// none.
func stripColumnVar(m string, n int) (string, TTPExportWarning, bool) {
	parts := strings.Split(m[2:len(m)-2], "|")
	kept := []string{parts[0]}
	var headers, calls []string
	invalid := false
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
		} else {
			invalid = true
		}
		calls = append(calls, h)
	}
	if headers == nil {
		return m, TTPExportWarning{}, false
	}
	name := variableName(html.UnescapeString(strings.TrimSpace(parts[0])))
	w := TTPExportWarning{
		Line:    n,
		Kind:    TTPExportColumn,
		Name:    name,
		Values:  headers,
		Message: fmt.Sprintf("variable %s: removed %s; Python TTP won't check that its value sits under that column's header", name, strings.Join(calls, ", ")),
	}
	if invalid {
		w.Kind = TTPExportColumnInvalid
		w.Message = fmt.Sprintf("variable %s: removed %s; gottp never matched this line: column() has no valid header argument; Python TTP will read it", name, strings.Join(calls, ", "))
	}
	return "{{" + strings.Join(kept, "|") + "}}", w, true
}

// variableName is the name gottp gives a variable whose name part is
// text: ignore for ignore("regex"), the function a name runs ({{
// default("x") }} is default), or text.
func variableName(text string) string {
	if name := call.Name(text); name == pattern.VarIgnore || pattern.NameFunction(name) {
		return name
	}
	return text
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

// stripYANG removes the yang= attribute, with the spaces before it on its
// line, from the <group> tag of each group of bound in text, whose lines are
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
		// The spaces before it on its line only: a line break before it
		// stays, so no later line moves.
		start := tag.yang.wsStart
		if i := strings.LastIndexByte(text[start:tag.yang.end], '\n'); i >= 0 {
			start += i + 1
		}
		edits = append(edits, edit{start, tag.yang.end})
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

// compileForExport compiles text as ExportTTP reads it: with no side
// effect, so the file reads of its <extend> and include= tags are skipped
// (returned, each as the reader names it, such as `<extend
// template="base.ttp"> reads a file`), and a Starlark macro's top-level
// print prints nothing. Its outputs, inputs and functions don't run in a
// compile.
func compileForExport(text string) (*compiler.CompiledTemplate, []string, error) {
	var skipped []string
	cc, err := compiler.CompileTextWithOptions(text, compiler.Options{
		Quiet:     true,
		SkipFiles: func(what string) { skipped = append(skipped, what) },
		NoRun:     true,
	})
	return cc, skipped, err
}

// extendElemRe finds an <extend> element: a self-closing tag, or a tag
// and its end tag.
var extendElemRe = regexp.MustCompile(`(?is)<extend\b[^>]*?/>|<extend\b[^>]*>.*?</extend\s*>`)

// blankExtends returns text with each <extend> element outside a comment
// blanked out but its newlines, so every line stays where it is.
func blankExtends(text string) string {
	blank := tmpllayout.BlankLiterals(text)
	locs := extendElemRe.FindAllStringIndex(blank, -1)
	if locs == nil {
		return text
	}
	b := []byte(text)
	for _, loc := range locs {
		for i := loc[0]; i < loc[1]; i++ {
			if b[i] != '\n' && b[i] != '\r' {
				b[i] = ' '
			}
		}
	}
	return string(b)
}

// skippedRe reads a skipped file read: the tag and the path it names.
var skippedRe = regexp.MustCompile(`^<(\w+) (?:template|include)=("(?:[^"\\]|\\.)*")`)

// extendTagRe finds an <extend> tag, and extendPathRe its template=.
var (
	extendTagRe  = regexp.MustCompile(`(?i)<extend[\s/>]`)
	extendPathRe = regexp.MustCompile(`(?i)\stemplate\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// skippedFiles returns the warning of each <extend> compileForExport
// skipped (the template kept as written), and fails when a <vars
// include=...> or an <extend> was skipped and the template has any
// chain(): the file may define the variable with a column(), or redefine
// one the template's own <vars> define (a definition read later wins, and
// where the file's come in relative to the template's own is the
// engine's business, not the text's), so no chain() is safe.
func skippedFiles(text string, cc *compiler.CompiledTemplate, skipped []string) ([]TTPExportWarning, error) {
	// The <extend> tags outside comments: each one's line and path.
	type tag struct {
		line int
		path string
		used bool
	}
	var tags []*tag
	blank := tmpllayout.BlankLiterals(text)
	for _, loc := range extendTagRe.FindAllStringIndex(blank, -1) {
		t := &tag{line: strings.Count(blank[:loc[0]], "\n") + 1}
		end := strings.IndexByte(blank[loc[0]:], '>')
		if end < 0 {
			end = len(blank) - loc[0]
		}
		if m := extendPathRe.FindStringSubmatch(blank[loc[0] : loc[0]+end]); m != nil {
			t.path = html.UnescapeString(m[1] + m[2])
		}
		tags = append(tags, t)
	}
	var extends []string
	varsInclude := ""
	for _, what := range skipped {
		m := skippedRe.FindStringSubmatch(what)
		if m == nil {
			return nil, fmt.Errorf("the export can't tell what %s is", what)
		}
		path, err := strconv.Unquote(m[2])
		if err != nil {
			path = m[2]
		}
		switch m[1] {
		case "extend":
			extends = append(extends, path)
		case "vars":
			if varsInclude == "" {
				varsInclude = path
			}
		}
	}
	var warnings []TTPExportWarning
	for _, path := range extends {
		line := 0
		for _, t := range tags {
			if !t.used && t.path == path {
				t.used, line = true, t.line
				break
			}
		}
		warnings = append(warnings, TTPExportWarning{
			Line:    line,
			Kind:    TTPExportExtend,
			Name:    path,
			Values:  []string{path},
			Message: fmt.Sprintf("<extend template=%q> kept as written: the export doesn't read it, so a column() or yang= the extended template brings in is still there; export that template too (gottp export ttp %s)", path, path),
		})
	}
	if varsInclude != "" || len(extends) > 0 {
		if name, line := firstChain(cc); name != "" {
			unread := fmt.Sprintf("<extend template=%q>", firstExtend(extends))
			if len(extends) == 0 {
				unread = fmt.Sprintf("<vars include=%q>", varsInclude)
			}
			return nil, fmt.Errorf("the template line %q has chain(%q), and the export doesn't read %s, which may define that variable, or redefine one the template's own <vars> define, with a column() (in gottp and Python TTP a definition read later wins): remove the chain() by hand", line, name, unread)
		}
	}
	return warnings, nil
}

// firstChain returns the first chain() of a template line of cc, in a
// variable's functions or as its name ({{ chain("v") }}), and that line.
func firstChain(cc *compiler.CompiledTemplate) (name, line string) {
	var walk func(groups []*compiler.CompiledGroup) bool
	walk = func(groups []*compiler.CompiledGroup) bool {
		for _, cg := range groups {
			for _, cp := range cg.Patterns {
				for _, m := range varRe.FindAllStringSubmatch(cp.Original, -1) {
					for _, part := range strings.Split(m[1], "|") {
						c, err := call.Parse(html.UnescapeString(strings.TrimSpace(part)))
						if err != nil || c.Name != "chain" {
							continue
						}
						name, line = strings.TrimSpace(part), strings.TrimSpace(cp.Original)
						if len(c.Strs) > 0 {
							name = c.Strs[0]
						}
						return true
					}
				}
			}
			if walk(cg.Groups) {
				return true
			}
		}
		return false
	}
	walk(cc.Groups)
	return name, line
}

// varsNotRun checks the statements of cc's python <vars> bodies gottp
// doesn't run, or whose value it keeps as text (#904): Python TTP runs
// them, and may give a variable a value with a column() that gottp
// doesn't see. A chain() of a variable one of them may set (or of any,
// for one whose variables gottp can't tell) fails the export, as for a
// <vars include=...>; with no such chain(), a statement whose text holds
// "column" is a TTPExportColumnInVars warning, as a value with column()
// is.
func varsNotRun(text string, cc *compiler.CompiledTemplate) ([]TTPExportWarning, error) {
	var unread []parser.VarsUnread
	var walk func(ct *compiler.CompiledTemplate)
	walk = func(ct *compiler.CompiledTemplate) {
		unread = append(unread, ct.VarsUnread...)
		for _, child := range ct.Templates {
			walk(child)
		}
	}
	walk(cc)
	if len(unread) == 0 {
		return nil, nil
	}
	for _, c := range allChains(cc) {
		for _, u := range unread {
			if u.Any || len(u.Names) == 0 || slices.Contains(u.Names, c.name) {
				return nil, fmt.Errorf("the template line %q has chain(%q), and gottp doesn't run the <vars> statement %q, which may set that variable (Python TTP runs it, so the variable may hold a column() gottp doesn't see): remove the chain() by hand, or write the variable as name = value", c.line, c.name, u.Statement)
			}
		}
	}
	var warnings []TTPExportWarning
	for _, u := range unread {
		if !strings.Contains(u.Statement, "column") {
			continue
		}
		name := ""
		if len(u.Names) > 0 {
			name = u.Names[0]
		}
		line := 0
		first := strings.TrimSpace(strings.SplitN(u.Statement, "\n", 2)[0])
		if i := strings.Index(text, first); first != "" && i >= 0 {
			line = strings.Count(text[:i], "\n") + 1
		} else {
			line = varsLine(text, name, nil)
		}
		what := "the variables it sets"
		if len(u.Names) > 0 && !u.Any {
			what = strings.Join(u.Names, ", ")
		}
		warnings = append(warnings, TTPExportWarning{
			Line:    line,
			Kind:    TTPExportColumnInVars,
			Name:    name,
			Message: fmt.Sprintf("gottp doesn't run the <vars> statement %q, which may give %s a value with column(), kept: the export changes no <vars> value, so a chain() of such a variable, in a template that extends this one, may bring the check into Python TTP, which fails it; check the statement by hand", u.Statement, what),
		})
	}
	return warnings, nil
}

type chainUse struct{ name, line string }

// allChains returns every chain() of a template line of cc and its child
// templates, as firstChain finds one.
func allChains(cc *compiler.CompiledTemplate) []chainUse {
	var out []chainUse
	var walk func(groups []*compiler.CompiledGroup)
	walk = func(groups []*compiler.CompiledGroup) {
		for _, cg := range groups {
			for _, cp := range cg.Patterns {
				for _, m := range varRe.FindAllStringSubmatch(cp.Original, -1) {
					for _, part := range strings.Split(m[1], "|") {
						c, err := call.Parse(html.UnescapeString(strings.TrimSpace(part)))
						if err != nil || c.Name != "chain" {
							continue
						}
						u := chainUse{strings.TrimSpace(part), strings.TrimSpace(cp.Original)}
						if len(c.Strs) > 0 {
							u.name = c.Strs[0]
						}
						out = append(out, u)
					}
				}
			}
			walk(cg.Groups)
		}
	}
	var tmpl func(ct *compiler.CompiledTemplate)
	tmpl = func(ct *compiler.CompiledTemplate) {
		walk(ct.Groups)
		for _, child := range ct.Templates {
			tmpl(child)
		}
	}
	tmpl(cc)
	return out
}

func firstExtend(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// blankComments returns text with each closed comment and processing
// instruction blanked out, but its newlines, as tmpllayout.BlankLiterals
// does, except that a CDATA section is skipped over, not blanked: its
// text is template text (a pattern line in a group), and a "<!--" in it
// is no comment.
func blankComments(text string) string {
	kinds := [...]struct {
		open, close string
		blank       bool
	}{{"<!--", "-->", true}, {"<![CDATA[", "]]>", false}, {"<?", "?>", true}}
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
			if kind.blank {
				for j := i; j < end; j++ {
					if b[j] != '\n' {
						b[j] = ' '
					}
				}
			}
			i = end - 1
			break
		}
	}
	return string(b)
}

// columnInVars returns a warning for each definition, in the template's
// or a child <template>'s <vars>, of a variable whose value holds a
// column() call: the export changes no <vars> value, so a chain() of it,
// here (refused) or in a template that extends this one, brings the check
// into Python TTP, which fails it.
//
// Each <vars> element is read on its own, as the engine reads it (a
// compile of the element alone), in the template it belongs to as Python
// TTP reads the text: the text's top level is a template, and each
// <template> element in it, or in one of those, is a template of its own
// with its own variables, a later <vars> of a template redefining an
// earlier one's variable. So each variable of each template whose value
// holds a column() gets one warning, on its definition's line in the
// <vars> element that last defines it there: a child's variable named
// like the parent's isn't placed on the parent's line, and a name two
// templates define with a column() gets a warning in each (#842). When
// the export can't read the text so, it reads every <vars> as one
// template's (columnInVarsFlat).
func columnInVars(text string, cc *compiler.CompiledTemplate) []TTPExportWarning {
	root, ok := readVarsScopes(text)
	if !ok {
		return columnInVarsFlat(text, cc)
	}
	blank := blankComments(text)
	var warnings []TTPExportWarning
	var walk func(s *varsScope) bool
	walk = func(s *varsScope) bool {
		// name's value and the element defining it last, in s.
		type def struct {
			value any
			elem  varsElem
		}
		defs := map[string]def{}
		for _, e := range s.vars {
			ec, _, err := compileForExport(text[e.start:e.end])
			if err != nil {
				return false
			}
			for name, value := range ec.Vars {
				defs[name] = def{value, e}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(defs)) {
			d := defs[name]
			if holdsColumn(d.value) {
				warnings = append(warnings, columnInVarsWarning(d.elem.defLine(text, blank, name, d.value), name, d.value))
			}
		}
		for _, child := range s.children {
			if !walk(child) {
				return false
			}
		}
		return true
	}
	if !walk(root) || missed(cc, warnings) {
		return columnInVarsFlat(text, cc)
	}
	slices.SortStableFunc(warnings, func(a, b TTPExportWarning) int { return a.Line - b.Line })
	return warnings
}

// missed reports whether a variable of ct, or of a template under it,
// holds a column() and none of warnings names it: the scoped reading
// missed its definition (XML the compile reads, but not so: a tag never
// closed puts a <vars> in its body), so no warning is lost.
func missed(ct *compiler.CompiledTemplate, warnings []TTPExportWarning) bool {
	for name, value := range ct.Vars {
		if holdsColumn(value) && !slices.ContainsFunc(warnings, func(w TTPExportWarning) bool { return w.Name == name }) {
			return true
		}
	}
	return slices.ContainsFunc(ct.Templates, func(child *compiler.CompiledTemplate) bool { return missed(child, warnings) })
}

// columnInVarsFlat is columnInVars reading the compiled template's
// variables and its child templates' as one template's: one warning per
// variable name, on the first definition of that name in any <vars>
// (varsLine).
func columnInVarsFlat(text string, cc *compiler.CompiledTemplate) []TTPExportWarning {
	type found struct {
		name  string
		value any
	}
	var all []found
	seen := map[string]bool{}
	scan := func(vars map[string]any) {
		for _, name := range slices.Sorted(maps.Keys(vars)) {
			if !seen[name] && holdsColumn(vars[name]) {
				seen[name] = true
				all = append(all, found{name, vars[name]})
			}
		}
	}
	scan(cc.Vars)
	for _, t := range cc.Templates {
		scan(t.Vars)
	}
	var warnings []TTPExportWarning
	for _, f := range all {
		warnings = append(warnings, columnInVarsWarning(varsLine(text, f.name, f.value), f.name, f.value))
	}
	slices.SortStableFunc(warnings, func(a, b TTPExportWarning) int { return a.Line - b.Line })
	return warnings
}

// holdsColumn reports whether a chain() of a template variable with value
// brings in a column() call.
func holdsColumn(value any) bool {
	for _, f := range chainValueFuncs(value) {
		if c, err := call.Parse(strings.TrimSpace(f)); err == nil && c.Name == "column" {
			return true
		}
	}
	return false
}

// columnInVarsWarning is the TTPExportColumnInVars warning for template
// variable name, with value, defined on line.
func columnInVarsWarning(line int, name string, value any) TTPExportWarning {
	return TTPExportWarning{
		Line:    line,
		Kind:    TTPExportColumnInVars,
		Name:    name,
		Values:  chainValueFuncs(value),
		Message: fmt.Sprintf("template variable %s holds column(), kept: the export changes no <vars> value, so a chain(%q) of it, in this template or one that extends it, brings the check into Python TTP, which fails it; remove the column() from the value by hand", name, name),
	}
}

// bareLessThanRe finds a "<" that can't start a tag, a comment or an end
// tag, as tmpllayout.ReadXML reads one.
var bareLessThanRe = regexp.MustCompile(`<([^A-Za-z_/!?]|$)`)

// varsScope is a template's <vars> elements, in order, and its child
// <template> elements' scopes, in order.
type varsScope struct {
	vars     []varsElem
	children []*varsScope
}

// varsElem is a <vars> (or <variables>, <v>) element: the offsets, in the
// template text, of its start, just after its start tag, and its end; its
// start tag's 1-based line.
type varsElem struct {
	start, body, end, line int
}

// defLine returns the line of the definition, in the element, of
// template variable name, whose value the element gives it (defIn), in
// the template text (blank: with its comments blanked); else the
// element's start tag's line.
func (e varsElem) defLine(text, blank, name string, value any) int {
	// From the tag's ">", so a definition on the tag's line counts.
	if line, n, _ := defIn(text, blank, e.start, e.body-1, e.end, name, value); n > 0 {
		return line
	}
	return e.line
}

// defIn returns the line, in the template text (blank: with its comments
// blanked), of the definition of template variable name with value in the
// <vars> element from start to end, whose start tag's ">" is at from, and
// how many lines of the element read like one: whose text, from the line
// start or the tag's ">", is the name and "=" or ":" (varsDefRe). One
// such line is the definition. Of several, the value is the last real
// definition's, in gottp and in Python TTP (a later definition replaces
// an earlier one), and a line of another value can read like one (a
// nested "name:" key, a block scalar's line): the definition is the last
// that, with the name of every other such line renamed, still gives the
// name value in the element (matched), read in place; else, with matched
// false, the last such line (#888).
//
// Before those, a python body gottp runs gives the line of the statement
// that last sets the name, when that gives it value (pySetLine): the
// live definition, though it doesn't read like one (k += ..., if c:
// k = ..., a = 1; k = ...) or its value reads the name's earlier one
// (k = k + ...), with matched true and n at least 1 (#907).
func defIn(text, blank string, start, from, end int, name string, value any) (line, n int, matched bool) {
	defs := varsDefRe(name).FindAllStringIndex(blank[from:end], -1)
	lineOf := func(d []int) int { return strings.Count(blank[:from+d[0]], "\n") + 1 }
	if line, ok := pySetLine(blank, start, from, end, name, value); ok {
		return line, max(len(defs), 1), true
	}
	switch len(defs) {
	case 0:
		return 0, 0, false
	case 1:
		return lineOf(defs[0]), 1, true
	}
	// The name's offset in each such line, and a name the element doesn't
	// hold to rename it to.
	at := make([]int, len(defs))
	for i, d := range defs {
		at[i] = from + d[0] + strings.Index(blank[from+d[0]:from+d[1]], name)
	}
	other := name + "_"
	for strings.Contains(text[start:end], other) {
		other += "_"
	}
	for i := len(defs) - 1; i >= 0; i-- {
		var b strings.Builder
		prev := start
		for j, o := range at {
			if j == i {
				continue
			}
			b.WriteString(text[prev:o])
			b.WriteString(other)
			prev = o + len(name)
		}
		b.WriteString(text[prev:end])
		ec, _, err := compileForExport(b.String())
		if err != nil {
			continue
		}
		if v, ok := ec.Vars[name]; ok && reflect.DeepEqual(v, value) {
			return lineOf(defs[i]), len(defs), true
		}
	}
	return lineOf(defs[len(defs)-1]), len(defs), false
}

// varsLoadRe finds a start tag's load attribute: its value is the
// second or third submatch.
var varsLoadRe = regexp.MustCompile(`(?i)\sload\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// varsIncludeRe finds a start tag's include attribute.
var varsIncludeRe = regexp.MustCompile(`(?i)\sinclude\s*=`)

// pySetLine returns the line, in the template text (blank: with its
// comments blanked), of the statement that last sets template variable
// name in the <vars> element from start to end, whose start tag's ">" is
// at from, when the element's body is python (no load, or load="python",
// and no include) that gottp runs, setting name to value
// (variable.PythonSetLine; a CDATA section's markers are blanked, so its
// lines keep their places). It is false otherwise: the caller places the
// definition by the lines that read like one (#907).
func pySetLine(blank string, start, from, end int, name string, value any) (int, bool) {
	tag := blank[start : from+1]
	if m := varsLoadRe.FindStringSubmatch(tag); m != nil && !strings.EqualFold(strings.TrimSpace(m[1]+m[2]), "python") {
		return 0, false
	}
	if varsIncludeRe.MatchString(tag) {
		return 0, false
	}
	closeAt := strings.LastIndex(blank[from+1:end], "</")
	if closeAt < 0 {
		return 0, false
	}
	body := blank[from+1 : from+1+closeAt]
	body = strings.NewReplacer("<![CDATA[", "         ", "]]>", "   ").Replace(body)
	line, v, ok := variable.PythonSetLine(body, name)
	if !ok || !reflect.DeepEqual(v, value) {
		return 0, false
	}
	// The statement's line in the body counts "\r" as a line break
	// (variable.PythonSetLine reads it as Python does); the template's
	// lines count "\n" only, as the export's other warnings do (#953).
	return strings.Count(blank[:from+1+pyLineStart(body, line)], "\n") + 1, true
}

// pyLineStart is the offset in body of the start of its line'th line
// (from 1), with lines broken as Python reads them: at "\r\n", "\r"
// or "\n".
func pyLineStart(body string, line int) int {
	off := 0
	for ; line > 1; line-- {
		i := strings.IndexAny(body[off:], "\r\n")
		if i < 0 {
			break
		}
		off += i + 1
		if body[off-1] == '\r' && off < len(body) && body[off] == '\n' {
			off++
		}
	}
	return off
}

// readVarsScopes reads the template text's <vars> elements as Python TTP
// does, each in the template it belongs to: the text's top level, or a
// <template> element in it, or in one of those (another tag's body
// holds none). It is false when the text isn't XML it can read.
func readVarsScopes(text string) (*varsScope, bool) {
	const open, closing = "<_root_>", "</_root_>"
	// A bare "<" that can't start a tag ("for <{{ vr }}>") is blanked,
	// so every offset stays the text's.
	input := open + bareLessThanRe.ReplaceAllString(text, " $1") + closing
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	type frame struct {
		name  string
		scope *varsScope // set on a template's frame (the root's too)
		vars  *varsElem  // set on a <vars> element's frame
	}
	root := &varsScope{}
	var stack []frame
	// inTemplates reports whether every open element is a template.
	inTemplates := func() bool {
		for _, f := range stack {
			if f.scope == nil {
				return false
			}
		}
		return true
	}
	for {
		line, _ := d.InputPos()
		off := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			f := frame{name: strings.ToLower(t.Name.Local)}
			switch {
			case len(stack) == 0:
				f.scope = root
			case !inTemplates():
			case f.name == "template":
				f.scope = &varsScope{}
				parent := stack[len(stack)-1].scope
				parent.children = append(parent.children, f.scope)
			case f.name == "vars" || f.name == "variables" || f.name == "v":
				f.vars = &varsElem{start: off - len(open), body: int(d.InputOffset()) - len(open), line: line}
			}
			stack = append(stack, f)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, false
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if f.vars != nil {
				f.vars.end = int(d.InputOffset()) - len(open)
				if f.vars.end > len(text) || f.vars.body > f.vars.end {
					return nil, false
				}
				scope := stack[len(stack)-1].scope
				scope.vars = append(scope.vars, *f.vars)
			}
		}
	}
	return root, true
}

// chainValueFuncs returns the functions a chain() of a template variable
// with value brings in, as the engine reads them
// (pattern.Engine.extractFunctionsFromChainValue): a string split on "|"
// with call.Split, or each string of a list so split; nothing for any
// other value.
func chainValueFuncs(value any) []string {
	var funcs []string
	switch v := value.(type) {
	case string:
		funcs = call.Split(v)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				funcs = append(funcs, call.Split(s)...)
			}
		}
	case []string:
		for _, s := range v {
			funcs = append(funcs, call.Split(s)...)
		}
	}
	return funcs
}

// varsElemRe finds a <vars> (or <variables>, <v>) element: its body is
// the submatch varsBody gives.
var varsElemRe = regexp.MustCompile(`(?is)<vars\b[^>]*>(.*?)</vars\s*>|<variables\b[^>]*>(.*?)</variables\s*>|<v\b[^>]*>(.*?)</v\s*>`)

// varsBody returns the offsets of the body in a varsElemRe submatch
// index.
func varsBody(loc []int) (int, int) {
	for i := 2; i+1 < len(loc); i += 2 {
		if loc[i] >= 0 {
			return loc[i], loc[i+1]
		}
	}
	return loc[1], loc[1]
}

// varsLine returns the line of template variable name's definition, with
// value, in a <vars> (or <variables>, <v>) element of text (outside
// comments; a CDATA body is read): in the first with one line that reads
// like one, or with several of which one gives the name value (defIn);
// else the last such line of an element with several; else the first
// <vars> tag's line; 0 when there is none.
func varsLine(text, name string, value any) int {
	blank := blankComments(text)
	first, last := 0, 0
	for _, loc := range varsElemRe.FindAllStringSubmatchIndex(blank, -1) {
		if first == 0 {
			first = strings.Count(blank[:loc[0]], "\n") + 1
		}
		// From the tag's ">", so a definition on the tag's line counts.
		start, _ := varsBody(loc)
		from := strings.LastIndexByte(blank[:start], '>')
		line, n, matched := defIn(text, blank, loc[0], from, loc[1], name, value)
		if matched {
			return line
		}
		if n > 0 {
			last = line
		}
	}
	if last != 0 {
		return last
	}
	return first
}

// varsDefRe finds a definition of template variable name: from a line's
// start or a tag's ">", the name and "=" or ":".
func varsDefRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)(?:^|>)[ \t]*` + regexp.QuoteMeta(name) + `[ \t]*[=:]`)
}
