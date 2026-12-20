package parser

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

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
	// input= that names no <input>, a <lookup database="geoip2"> (its
	// .mmdb files), and an output's validate_yangson (YANG module files)
	// or excel update (the workbook).
	TTPExportReadsFile = "reads-file"
	// TTPExportDNS: a match variable's dns or rdns, which makes DNS
	// queries.
	TTPExportDNS = "dns"
	// TTPExportJinja2: an output with format="jinja2", whose body Python
	// TTP renders with a Jinja2 environment that has no sandbox.
	TTPExportJinja2 = "jinja2"
)

// TTPExportHostKinds are the warning kinds of what a Python TTP export
// keeps that runs as code or touches the host in Python TTP.
var TTPExportHostKinds = []string{TTPExportMacro, TTPExportPythonCode, TTPExportReturner, TTPExportReadsFile, TTPExportDNS, TTPExportJinja2}

// hostElem is a tag of the template text as Python TTP reads it.
type hostElem struct {
	name string // lowercase
	raw  string // as written
	// role is what Python TTP reads the tag as: its lowercase name for a
	// tag of a template (Python TTP lowercases those), "group" for a tag
	// in a group (a child group), "extend" for an <extend> (written so)
	// that Python TTP extends, "" for a tag it ignores (in a <doc>, a
	// <vars>, an <output>...).
	role  string
	line  int
	attrs map[string]string // by name as written
	attrN []string          // attribute names as written, in order
	body  strings.Builder
	// top: a group whose parent is a template (or the text's top level),
	// whose input= Python TTP reads.
	top bool
	// extends: a <group> (written so) or template, whose <extend> tags
	// Python TTP extends (Template.handle_extend).
	extends bool
}

// attr returns the attribute named name, as Python TTP reads most
// attributes: by its exact name.
func (e *hostElem) attr(name string) (string, bool) {
	v, ok := e.attrs[name]
	return v, ok
}

// option returns the values of the attributes named name in any case, as
// Python TTP's <input>, <group> and <output> read their options (by
// lowercase name), in written order.
func (e *hostElem) option(name string) []string {
	var out []string
	for _, n := range e.attrN {
		if strings.ToLower(n) == name {
			out = append(out, e.attrs[n])
		}
	}
	return out
}

// tagText returns the tag as the warning names it: <name a="v">, with
// only the attributes it has whose lowercase names are given.
func (e *hostElem) tagText(attrs ...string) string {
	var b strings.Builder
	b.WriteString("<" + e.raw)
	for _, n := range e.attrN {
		if slices.Contains(attrs, strings.ToLower(n)) {
			fmt.Fprintf(&b, " %s=%q", n, e.attrs[n])
		}
	}
	b.WriteString(">")
	return b.String()
}

// readHostElems reads the template text's tags as Python TTP does: each
// with its line, attributes, text body and what Python TTP reads it as
// (role). It is false when the text isn't XML it can read.
func readHostElems(text string) ([]*hostElem, bool) {
	const open, closing = "<_root_>", "</_root_>"
	input := open + bareLessThanRe.ReplaceAllString(text, " $1") + closing
	d := xml.NewDecoder(strings.NewReader(input))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	var out []*hostElem
	var stack []*hostElem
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
			e := &hostElem{name: strings.ToLower(t.Name.Local), raw: t.Name.Local, line: line, attrs: map[string]string{}}
			for _, a := range t.Attr {
				n := a.Name.Local
				if _, ok := e.attrs[n]; !ok {
					e.attrN = append(e.attrN, n)
				}
				e.attrs[n] = a.Value
			}
			if len(stack) == 0 {
				e.role, e.extends = "template", true
			} else {
				p := stack[len(stack)-1]
				switch {
				case e.raw == "extend" && p.extends:
					e.role = "extend"
				case p.role == "template" && isGroupTag(e.name):
					e.role, e.top = "group", true
				case p.role == "template" && (templateTags[e.name] || loadTags[e.name]):
					e.role = e.name
				case p.role == "group":
					e.role = "group"
				}
				e.extends = e.role == "template" || e.raw == "group" && p.extends
				out = append(out, e)
			}
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, false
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

func isGroupTag(n string) bool { return n == "group" || n == "g" || n == "grp" }

// templateTags are the tags of a template Python TTP reads, besides
// groups and loadTags (Template.collect_tags), by lowercase name.
var templateTags = map[string]bool{"template": true, "macro": true, "doc": true}

// loadTags are the tags whose body Python TTP loads with its loaders
// (load="python" by default).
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

// settings returns the values of e's setting name: its attributes', then
// the value its loaded body sets (Python TTP reads both), as text: a
// list's items or a mapping's keys (what Python iterates; a csv or ini
// body's settings are mappings) joined with ",". With option, names are
// matched in any case, as Python TTP's <input>, <group> and <output>
// match their options; else exactly.
func settings(e *hostElem, body map[string]interface{}, name string, option bool) []string {
	var out []string
	for _, parts := range settingParts(e, body, name, option) {
		out = append(out, strings.Join(parts, ","))
	}
	return out
}

// settingParts returns the values of e's setting name as settings does,
// each a list's items or a mapping's keys apart (each one a path to
// Python TTP's url, #952 review r952d).
func settingParts(e *hostElem, body map[string]interface{}, name string, option bool) [][]string {
	var out [][]string
	if option {
		for _, v := range e.option(name) {
			out = append(out, []string{v})
		}
	} else if v, ok := e.attr(name); ok {
		out = append(out, []string{v})
	}
	keys := make([]string, 0, len(body))
	for k := range body {
		if k == name || option && strings.ToLower(k) == name {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := body[k].(type) {
		case string:
			out = append(out, []string{v})
		case []interface{}:
			var parts []string
			for _, p := range v {
				parts = append(parts, fmt.Sprint(p))
			}
			out = append(out, parts)
		case map[string]interface{}:
			parts := make([]string, 0, len(v))
			for p := range v {
				parts = append(parts, p)
			}
			sort.Strings(parts)
			out = append(out, parts)
		default:
			out = append(out, []string{fmt.Sprint(v)})
		}
	}
	return out
}

// returnerEffects says what each host returner does.
var returnerEffects = map[string]string{
	"file":     "writes the results to a file",
	"syslog":   "sends the results in UDP packets",
	"terminal": "prints the results to stdout",
}

// bodyLoader returns the loader Python TTP loads e's body with: its load=
// (written so, lowercased; python when it has none), text for an output
// with format="jinja2" (written so).
func bodyLoader(e *hostElem) string {
	if isOutputTag(e.role) {
		if f, _ := e.attr("format"); f == "jinja2" {
			return "text"
		}
	}
	v, ok := e.attr("load")
	if !ok {
		return "python"
	}
	if isInputTag(e.role) && strings.TrimSpace(v) == "text" {
		return "text"
	}
	return strings.ToLower(v)
}

// hostAccess returns a warning for each part of the template text that
// Python TTP runs as code, or that touches the host there (#930): the
// export keeps them as written. Tags are read from the text as Python TTP
// reads them (readHostElems): a tag in a comment, a CDATA section or a
// <doc> is none, a template's tag names are read in any case, a tag in a
// group is a child group, and attribute names are matched exactly but
// for the options of an <input>, <group> or <output>. dns and rdns come
// from gottp's compile, placed by layout. When the text can't be read as
// XML, what gottp's compile holds is warned about, with line 0.
func hostAccess(text string, cc *compiler.CompiledTemplate, layout *tmpllayout.Layout) []TTPExportWarning {
	var warnings []TTPExportWarning
	add := func(line int, kind, name string, values []string, format string, args ...interface{}) {
		warnings = append(warnings, TTPExportWarning{Line: line, Kind: kind, Name: name, Values: values, Message: fmt.Sprintf(format, args...)})
	}
	elems, ok := readHostElems(text)
	if !ok && cc != nil {
		warnings = hostAccessCompiled(cc)
	}
	inputs := map[string]bool{}
	for _, e := range elems {
		if isInputTag(e.role) {
			name := "Default_Input"
			if v, ok := e.attr("name"); ok {
				name = strings.TrimSpace(v)
			}
			for _, v := range e.option("name") {
				inputs[strings.TrimSpace(v)] = true
			}
			inputs[name] = true
		}
	}
	for _, e := range elems {
		switch {
		case e.role == "macro":
			add(e.line, TTPExportMacro, "macro", nil, "%s kept: Python TTP runs its body as Python code, with no sandbox; check the code before you run the export", e.tagText())
			continue
		case e.role == "extend":
			path, _ := e.attr("template")
			add(e.line, TTPExportReadsFile, "extend", []string{path}, "%s kept: Python TTP reads the file %s", e.tagText("template"), path)
			continue
		case e.role == "group":
			if !e.top {
				continue
			}
			for _, in := range e.option("input") {
				for _, n := range strings.Split(in, ",") {
					n = strings.TrimSpace(n)
					if n == "" || inputs[n] {
						continue
					}
					add(e.line, TTPExportReadsFile, "group", []string{n}, "%s kept: no <input> of the template is named %s, so Python TTP reads it as a file or directory path (relative to its base path) and reads the file, unless the input is added by name (add_input)", e.tagText("input"), n)
				}
			}
			continue
		case !loadTags[e.role]:
			continue
		}
		if _, named := e.attr("name"); e.role == "lookup" && !named {
			// Python TTP skips a lookup without its name.
			continue
		}
		load := bodyLoader(e)
		if path, ok := e.attr("include"); ok && load != "text" {
			add(e.line, TTPExportReadsFile, e.name, []string{path}, "%s kept: Python TTP reads the file %s", e.tagText("name", "include"), path)
		}
		var body map[string]interface{}
		switch load {
		case "python":
			var stmt string
			body, stmt = pythonBody(e.body.String())
			if stmt != "" {
				add(e.line, TTPExportPythonCode, e.name, []string{stmt}, "%s body kept: Python TTP loads it with exec as Python code, with no sandbox, and gottp reads only name = value lines with literal values: %q is code; check the body before you run the export", e.tagText("name", "load", "format"), stmt)
			}
		case "yaml", "json", "csv", "ini":
			// An <input>'s or <output>'s settings may be set in a YAML,
			// JSON, csv or ini body too: Python TTP loads it and reads its
			// top-level keys as the tag's attributes (#952 review): a csv
			// row's key cell, an ini section.
			if isInputTag(e.role) || isOutputTag(e.role) {
				key, _ := e.attr("key")
				body = structuredBody(e.body.String(), load, key)
			}
		}
		if e.role == "lookup" {
			if db, _ := e.attr("database"); strings.ToLower(db) == "geoip2" {
				add(e.line, TTPExportReadsFile, e.name, []string{"geoip2"}, "%s kept: Python TTP opens the GeoIP2 database (.mmdb) files whose paths its body gives", e.tagText("name", "database"))
			}
		}
		if isInputTag(e.role) {
			for _, urls := range settingParts(e, body, "url", true) {
				for _, url := range urls {
					if url != "" {
						add(e.line, TTPExportReadsFile, e.name, []string{url}, "%s url=%q kept: Python TTP reads the files it names", e.tagText("name"), url)
					}
				}
			}
		}
		if !isOutputTag(e.role) {
			continue
		}
		formats := settings(e, body, "format", false)
		if slices.Contains(formats, "jinja2") {
			add(e.line, TTPExportJinja2, e.name, []string{"jinja2"}, "%s kept: Python TTP renders its body with a Jinja2 environment that has no sandbox, so template code there can reach Python objects and run code; check the body before you run the export", e.tagText("name", "format"))
		}
		for _, r := range settings(e, body, "returner", true) {
			for _, one := range strings.Split(r, ",") {
				one = strings.TrimSpace(one)
				if effect, ok := returnerEffects[one]; ok {
					add(e.line, TTPExportReturner, e.name, []string{one}, "%s returner=%q kept: Python TTP %s", e.tagText("name"), one, effect)
				}
			}
		}
		yangson := len(settings(e, body, "validate_yangson", false)) > 0
		for _, f := range settings(e, body, "functions", true) {
			yangson = yangson || strings.Contains(f, "validate_yangson")
		}
		if yangson {
			add(e.line, TTPExportReadsFile, e.name, []string{"validate_yangson"}, "%s validate_yangson kept: Python TTP reads YANG module files (and a YANG library) from the paths it names", e.tagText("name"))
		}
		if slices.Contains(formats, "n2g") {
			for _, m := range settings(e, body, "method", false) {
				if m = strings.TrimSpace(m); m != "" && !n2gDataMethods[m] {
					add(e.line, TTPExportReadsFile, e.name, []string{m}, "%s format=\"n2g\" method=%q kept: Python TTP calls the N2G diagram's method of that name with the results, and N2G's methods may read or write files (from_file, dump_file)", e.tagText("name"), m)
				}
			}
		}
		if slices.Contains(formats, "excel") && updates(e, body, load) {
			add(e.line, TTPExportReadsFile, e.name, []string{"update"}, "%s format=\"excel\" update kept: Python TTP reads the workbook it updates", e.tagText("name"))
		}
	}
	if cc != nil {
		warnings = append(warnings, dnsWarnings(cc, layout)...)
	}
	sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Line < warnings[j].Line })
	return warnings
}

// n2gDataMethods are the N2G diagram methods that build the diagram from
// the results alone, touching no file.
var n2gDataMethods = map[string]bool{"from_list": true, "from_dict": true}

// structuredBody reads a YAML, JSON, csv or ini body as Python TTP's
// loader of that name would (key: a csv body's key= column): the settings
// it reads (nil when the body isn't a mapping, or can't be read).
func structuredBody(body, load, key string) map[string]interface{} {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	vals, err := variable.NewLoader().LoadTag(body, nil, load, key)
	if err != nil {
		return nil
	}
	return vals
}

// updates says whether an excel output updates its workbook: whether its
// update, the body's when the body sets one (Python TTP puts the body's
// settings over the attributes), is true as Python reads it: an
// attribute's text unless it's empty, a body's value by Python's truth
// (a YAML body's plain scalar as PyYAML resolves it: off, no, ~ are false
// or None there).
func updates(e *hostElem, body map[string]interface{}, load string) bool {
	v, ok := body["update"]
	if !ok {
		a, ok := e.attr("update")
		return ok && a != ""
	}
	if load == "yaml" {
		if t, ok := yamlTruth(e.body.String(), "update"); ok {
			return t
		}
	}
	return pyTruth(v)
}

// pyTruth is a loaded value's truth in Python.
func pyTruth(v interface{}) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case int:
		return v != 0
	case int64:
		return v != 0
	case uint64:
		return v != 0
	case float64:
		return v != 0
	case string:
		return v != ""
	case []interface{}:
		return len(v) > 0
	case map[string]interface{}:
		return len(v) > 0
	}
	return true
}

// PyYAML's (YAML 1.1) false, null and zero plain scalars.
var yamlFalsy = regexp.MustCompile(`^(?:no|No|NO|false|False|FALSE|off|Off|OFF|~|null|Null|NULL|[-+]?0b[0_]+|[-+]?0[0-7_]*|0x[0_]+|[-+]?0[0_]*\.[0_]*(?:[eE][-+][0-9]+)?|\.[0_]+(?:[eE][-+][0-9]+)?)?$`)

// yamlTruth is the truth in Python of the value a YAML body's top-level
// mapping gives key (the last, as PyYAML keeps it), when it is there
// itself (not by a merge key) and as PyYAML reads it (ok false else).
func yamlTruth(body, key string) (truth, ok bool) {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(body), &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return false, false
	}
	root := doc.Content[0]
	if root.Kind == yaml.AliasNode {
		root = root.Alias
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return false, false
	}
	var v *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
			v = root.Content[i+1]
		}
	}
	if v != nil && v.Kind == yaml.AliasNode {
		v = v.Alias
	}
	if v == nil {
		return false, false
	}
	switch v.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		return len(v.Content) > 0, true
	case yaml.ScalarNode:
		if v.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return v.Value != "", true
		}
		if v.Style&yaml.TaggedStyle != 0 {
			// A tag of its own: as yaml.v3 decoded it.
			return false, false
		}
		return !yamlFalsy.MatchString(v.Value), true
	}
	return false, false
}

// dnsWarnings returns a TTPExportDNS warning for each match variable of
// cc (and its child templates) with a dns or rdns, on its line (0 when
// layout can't place it).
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
	// cc.Groups holds every group: its child templates' are hoisted into
	// it (their compiles hold the same groups, and Own copies of its own),
	// so each is walked once, and placed by layout.
	for _, cg := range cc.Groups {
		group(cg)
	}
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
		for _, l := range ct.Lookups {
			if strings.ToLower(l.Attributes["database"]) == "geoip2" {
				add(TTPExportReadsFile, "lookup", []string{"geoip2"}, "<lookup name=%q database=\"geoip2\"> kept: Python TTP opens the GeoIP2 database (.mmdb) files whose paths its body gives", l.Name)
			}
		}
		for _, o := range ct.Outputs {
			for _, r := range strings.Split(o.Returner, ",") {
				r = strings.TrimSpace(r)
				if effect, ok := returnerEffects[r]; ok {
					add(TTPExportReturner, "output", []string{r}, "<output> returner=%q kept: Python TTP %s", r, effect)
				}
			}
			if o.Format == "jinja2" {
				add(TTPExportJinja2, "output", []string{"jinja2"}, "<output format=\"jinja2\"> kept: Python TTP renders its body with a Jinja2 environment that has no sandbox, so template code there can reach Python objects and run code; check the body before you run the export")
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
