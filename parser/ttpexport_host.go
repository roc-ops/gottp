package parser

import (
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/tmpllayout"
	"github.com/roc-ops/gottp/internal/variable"
)

// What a Python TTP export keeps that Python TTP runs as code, or that
// touches the host there (#930). Python TTP has no sandbox: the export
// keeps each of these as written and warns, so the user can check it
// before running the copy.
const (
	// TTPExportMacro: a <macro> tag, whose body Python TTP runs as
	// Python code.
	TTPExportMacro = "macro"
	// TTPExportPythonCode: a <vars>, <lookup>, <input> or <output> body
	// Python TTP loads with exec (load="python", the default) and that
	// holds a statement gottp doesn't read as a name = value line with a
	// literal value (an import, a call, a def, attribute access).
	TTPExportPythonCode = "python-code"
	// TTPExportReturner: an output whose returner writes a file ("file"),
	// sends UDP packets ("syslog") or prints ("terminal").
	TTPExportReturner = "returner"
	// TTPExportReadsFile: a tag Python TTP reads a file for: an
	// <extend>, an include=, an <input url=...>, a top-level group's
	// input= that names no <input>, and an output's validate_yangson
	// (YANG module files) or excel update (the workbook).
	TTPExportReadsFile = "reads-file"
	// TTPExportDNS: a match variable's dns or rdns, which makes DNS
	// queries.
	TTPExportDNS = "dns"
)

// TTPExportHostKinds are the warning kinds of what a Python TTP export
// keeps that runs as code or touches the host in Python TTP.
var TTPExportHostKinds = []string{TTPExportMacro, TTPExportPythonCode, TTPExportReturner, TTPExportReadsFile, TTPExportDNS}

// hostElem is a tag of the template text as Python TTP reads it.
type hostElem struct {
	name  string // lowercase
	line  int
	attrs map[string]string // by lowercase name
	attrN []string          // attribute names as written, in order
	body  strings.Builder
	// top: a group whose parent is a template (or the text's top level),
	// whose input= Python TTP reads.
	top bool
}

// tagText returns the tag as the warning names it: <name a="v">, with
// only the given attributes that it has.
func (e *hostElem) tagText(attrs ...string) string {
	var b strings.Builder
	b.WriteString("<" + e.name)
	for _, a := range attrs {
		if v, ok := e.attrs[a]; ok {
			fmt.Fprintf(&b, " %s=%q", a, v)
		}
	}
	b.WriteString(">")
	return b.String()
}

// readHostElems reads the template text's tags as Python TTP does, but
// those in a <doc>'s body (which Python TTP ignores): each with its line,
// attributes and text body. It is false when the text isn't XML it can
// read.
func readHostElems(text string) ([]*hostElem, bool) {
	const open, closing = "<_root_>", "</_root_>"
	input := open + bareLessThanRe.ReplaceAllString(text, " $1") + closing
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	var out []*hostElem
	var stack []*hostElem
	doc := 0 // open <doc> tags
	for {
		line, _ := d.InputPos()
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := &hostElem{name: strings.ToLower(t.Name.Local), line: line, attrs: map[string]string{}}
			for _, a := range t.Attr {
				n := strings.ToLower(a.Name.Local)
				e.attrs[n] = a.Value
				e.attrN = append(e.attrN, n)
			}
			if len(stack) > 0 && isGroupTag(e.name) {
				switch p := stack[len(stack)-1].name; {
				case p == "_root_" || isTemplateTag(p):
					e.top = true
				}
			}
			if e.name == "doc" {
				doc++
			}
			if doc == 0 && len(stack) > 0 {
				out = append(out, e)
			}
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, false
			}
			if stack[len(stack)-1].name == "doc" {
				doc--
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].body.Write(t)
			}
		}
	}
	return out, true
}

func isGroupTag(n string) bool    { return n == "group" || n == "g" || n == "grp" }
func isTemplateTag(n string) bool { return n == "template" || n == "t" }

// loadTags are the tags whose body Python TTP loads with its loaders
// (load="python" by default): their kind, for the message.
var loadTags = map[string]bool{"vars": true, "variables": true, "v": true, "lookup": true, "input": true, "in": true, "i": true, "output": true, "out": true, "o": true}

func isInputTag(n string) bool  { return n == "input" || n == "in" || n == "i" }
func isOutputTag(n string) bool { return n == "output" || n == "out" || n == "o" }

// pythonBody reads body as Python TTP's load="python" would, with
// gottp's reader of python bodies (#904): the settings it reads, and the
// first statement it can't read as a name = value line with a literal
// value ("" when there is none).
func pythonBody(body string) (map[string]interface{}, string) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return nil, ""
	}
	l := variable.NewLoader()
	vals, err := l.LoadPythonLenient(body)
	switch {
	case err != nil && len(vals) == 0:
		if v, ok := variable.PythonLiteral(trimmed); ok {
			m, _ := v.(map[string]interface{})
			return m, ""
		}
		return nil, firstBodyLine(trimmed)
	case len(l.Skipped) > 0:
		return vals, l.Skipped[0]
	case len(l.NotLiteral) > 0:
		return vals, l.NotLiteral[0].Line
	case len(l.UnsureSet()) > 0:
		return vals, l.UnsureSet()[0].Line
	case err != nil:
		return vals, firstBodyLine(trimmed)
	case len(vals) == 0:
		if v, ok := variable.PythonLiteral(trimmed); ok {
			m, _ := v.(map[string]interface{})
			return m, ""
		}
		return nil, firstBodyLine(trimmed)
	}
	return vals, ""
}

func firstBodyLine(s string) string {
	return strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
}

// setting returns e's setting name: its attribute, else the value its
// loaded body sets (Python TTP reads both), as text.
func setting(e *hostElem, body map[string]interface{}, name string) (string, bool) {
	if v, ok := e.attrs[name]; ok {
		return v, true
	}
	if v, ok := body[name]; ok {
		switch v := v.(type) {
		case string:
			return v, true
		case []interface{}:
			var parts []string
			for _, p := range v {
				parts = append(parts, fmt.Sprint(p))
			}
			return strings.Join(parts, ","), true
		default:
			return fmt.Sprint(v), true
		}
	}
	return "", false
}

// returnerEffects says what each host returner does.
var returnerEffects = map[string]string{
	"file":     "writes the results to a file",
	"syslog":   "sends the results in UDP packets",
	"terminal": "prints the results to stdout",
}

// hostAccess returns a warning for each part of the template text that
// Python TTP runs as code, or that touches the host there (#930): the
// export keeps them as written. Tags are read from the text (a tag in a
// comment, a CDATA section or a <doc> is none); dns and rdns from gottp's
// compile, placed by layout. When the text can't be read as XML, what
// gottp's compile holds is warned about, with line 0.
func hostAccess(text string, cc *compiler.CompiledTemplate, layout *tmpllayout.Layout) []TTPExportWarning {
	var warnings []TTPExportWarning
	add := func(line int, kind, name string, values []string, format string, args ...interface{}) {
		warnings = append(warnings, TTPExportWarning{Line: line, Kind: kind, Name: name, Values: values, Message: fmt.Sprintf(format, args...)})
	}
	elems, ok := readHostElems(text)
	if !ok {
		warnings = hostAccessCompiled(cc)
	}
	inputs := map[string]bool{}
	for _, e := range elems {
		if isInputTag(e.name) {
			name := strings.TrimSpace(e.attrs["name"])
			if name == "" {
				name = "Default_Input"
			}
			inputs[name] = true
		}
	}
	for _, e := range elems {
		if e.name == "macro" {
			add(e.line, TTPExportMacro, "macro", nil, "<macro> kept: Python TTP runs its body as Python code, with no sandbox; check the code before you run the export")
			continue
		}
		if e.name == "extend" {
			path := e.attrs["template"]
			add(e.line, TTPExportReadsFile, "extend", []string{path}, "%s kept: Python TTP reads the file %s", e.tagText("template"), path)
		}
		if path, ok := e.attrs["include"]; ok {
			add(e.line, TTPExportReadsFile, e.name, []string{path}, "%s kept: Python TTP reads the file %s", e.tagText("name", "include"), path)
		}
		if isGroupTag(e.name) && e.top {
			if in, ok := e.attrs["input"]; ok {
				for _, n := range strings.Split(in, ",") {
					n = strings.TrimSpace(n)
					if n == "" || inputs[n] {
						continue
					}
					add(e.line, TTPExportReadsFile, "group", []string{n}, "<group input=%q> kept: no <input> of the template is named %s, so Python TTP reads it as a file or directory path (relative to its base path) and reads the file, unless the input is added by name (add_input)", in, n)
				}
			}
			continue
		}
		if !loadTags[e.name] {
			continue
		}
		load := strings.ToLower(strings.TrimSpace(e.attrs["load"]))
		if load == "" {
			load = "python"
		}
		if isOutputTag(e.name) && e.attrs["format"] == "jinja2" {
			load = "text"
		}
		var body map[string]interface{}
		if load == "python" {
			var stmt string
			body, stmt = pythonBody(e.body.String())
			if stmt != "" {
				add(e.line, TTPExportPythonCode, e.name, []string{stmt}, "%s body kept: Python TTP loads it with exec as Python code, with no sandbox, and gottp reads only name = value lines with literal values: %q is code; check the body before you run the export", e.tagText("name"), stmt)
			}
		}
		if isInputTag(e.name) {
			if url, ok := setting(e, body, "url"); ok && url != "" {
				add(e.line, TTPExportReadsFile, e.name, []string{url}, "%s url=%q kept: Python TTP reads the files it names", e.tagText("name"), url)
			}
		}
		if isOutputTag(e.name) {
			if r, ok := setting(e, body, "returner"); ok {
				for _, one := range strings.Split(r, ",") {
					one = strings.TrimSpace(one)
					if effect, ok := returnerEffects[one]; ok {
						add(e.line, TTPExportReturner, e.name, []string{one}, "%s returner=%q kept: Python TTP %s", e.tagText("name"), one, effect)
					}
				}
			}
			yangson := false
			if _, ok := setting(e, body, "validate_yangson"); ok {
				yangson = true
			} else if f, ok := setting(e, body, "functions"); ok && strings.Contains(f, "validate_yangson") {
				yangson = true
			}
			if yangson {
				add(e.line, TTPExportReadsFile, e.name, []string{"validate_yangson"}, "%s validate_yangson kept: Python TTP reads YANG module files (and a YANG library) from the paths it names", e.tagText("name"))
			}
			if f, _ := setting(e, body, "format"); f == "excel" {
				if u, ok := setting(e, body, "update"); ok && !falsy(u) {
					add(e.line, TTPExportReadsFile, e.name, []string{"update"}, "%s format=\"excel\" update kept: Python TTP reads the workbook it updates", e.tagText("name"))
				}
			}
		}
	}
	warnings = append(warnings, dnsWarnings(cc, layout)...)
	sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Line < warnings[j].Line })
	return warnings
}

func falsy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "false", "0", "none", "no":
		return true
	}
	return false
}

// dnsWarnings returns a TTPExportDNS warning for each match variable of
// cc (and its child templates) with a dns or rdns, on its line.
func dnsWarnings(cc *compiler.CompiledTemplate, layout *tmpllayout.Layout) []TTPExportWarning {
	var out []TTPExportWarning
	var group func(cg *compiler.CompiledGroup)
	group = func(cg *compiler.CompiledGroup) {
		var at *tmpllayout.Group
		if layout != nil {
			at = layout.Groups[cg]
		}
		for i, cp := range cg.Patterns {
			line := 0
			if at != nil && i < len(at.PatternLines) {
				line = at.PatternLines[i]
			}
			names := make([]string, 0, len(cp.Variables))
			for n := range cp.Variables {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				v := cp.Variables[n]
				if v == nil {
					continue
				}
				for _, f := range v.Functions {
					c, err := call.Parse(f)
					if err != nil || (c.Name != "dns" && c.Name != "rdns") {
						continue
					}
					out = append(out, TTPExportWarning{
						Line:    line,
						Kind:    TTPExportDNS,
						Name:    v.Name,
						Values:  []string{c.Name},
						Message: fmt.Sprintf("match variable %q's %s kept: Python TTP makes DNS queries for each match", v.Name, c.Name),
					})
				}
			}
		}
		for _, c := range cg.Groups {
			group(c)
		}
	}
	var tmpl func(ct *compiler.CompiledTemplate)
	tmpl = func(ct *compiler.CompiledTemplate) {
		for _, cg := range ct.Groups {
			group(cg)
		}
		for _, c := range ct.Templates {
			tmpl(c)
		}
	}
	tmpl(cc)
	return out
}

// hostAccessCompiled returns the warnings hostAccess gives for the tags
// of cc, with line 0, for a text it can't read as XML: its macros, the
// <vars> statements gottp doesn't run, and its outputs' and inputs' host
// access.
func hostAccessCompiled(cc *compiler.CompiledTemplate) []TTPExportWarning {
	var out []TTPExportWarning
	add := func(kind, name string, values []string, format string, args ...interface{}) {
		out = append(out, TTPExportWarning{Kind: kind, Name: name, Values: values, Message: fmt.Sprintf(format, args...)})
	}
	var tmpl func(ct *compiler.CompiledTemplate)
	tmpl = func(ct *compiler.CompiledTemplate) {
		for range ct.Macros {
			add(TTPExportMacro, "macro", nil, "<macro> kept: Python TTP runs its body as Python code, with no sandbox; check the code before you run the export")
		}
		for _, u := range ct.VarsUnread {
			add(TTPExportPythonCode, "vars", []string{u.Statement}, "<vars> body kept: Python TTP loads it with exec as Python code, with no sandbox, and gottp reads only name = value lines with literal values: %q is code; check the body before you run the export", u.Statement)
		}
		for _, in := range ct.Inputs {
			if urls := compiler.InputURLs(in); len(urls) > 0 {
				add(TTPExportReadsFile, "input", urls, "<input name=%q> url kept: Python TTP reads the files it names", in.Name)
			}
		}
		for _, o := range ct.Outputs {
			for _, r := range strings.Split(o.Returner, ",") {
				r = strings.TrimSpace(r)
				if effect, ok := returnerEffects[r]; ok {
					add(TTPExportReturner, "output", []string{r}, "<output> returner=%q kept: Python TTP %s", r, effect)
				}
			}
			if compiler.UsesValidateYangson(o) {
				add(TTPExportReadsFile, "output", []string{"validate_yangson"}, "<output> validate_yangson kept: Python TTP reads YANG module files (and a YANG library) from the paths it names")
			}
		}
		for _, c := range ct.Templates {
			tmpl(c)
		}
		if ct.Own != nil {
			tmpl(ct.Own)
		}
	}
	tmpl(cc)
	add(TTPExportPythonCode, "", nil, "the template text can't be read as XML, so the export can't check every <vars>, <lookup>, <input> and <output> body, include= and input= for what Python TTP runs as code or reads from files; check the template by hand")
	return out
}
