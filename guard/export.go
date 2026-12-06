package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// Blocked is the error ExportFailureReports returns when the guard blocks:
// its Result lists the findings and problems.
type Blocked struct {
	Result *Result
}

func (b *Blocked) Error() string {
	return fmt.Sprintf("the sample guard blocked: %d %s, %d %s",
		len(b.Result.Findings), plural(len(b.Result.Findings), "finding", "findings"),
		len(b.Result.Problems), plural(len(b.Result.Problems), "problem", "problems"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ExportFailureReports turns failure reports into a file to leave the
// machine, through the sample guard; there is no unguarded way to export
// them. fsys is the library (or standalone parser) the reports came from:
// its guard.yaml files hold the acceptances, and each report's parser
// supplies its sensitive tags. name is the exported file's path, for the
// findings.
//
// The file is the reports as an indented JSON array, with a trailing
// newline; the same reports give the same bytes. The guard scans it with the
// pattern layer, and with the field layer each report's input (through its
// template, as are its context samples; a template that can't parse them is
// a problem that blocks) and its approved output and output. A multi-input
// parser's report carries a set of captures (inputs): the set is parsed as
// one, each capture under its input's name, and a value is found in its
// capture's string, scoped to that capture's file. A
// finding in a report is accepted by an acceptance of the library, of the
// report's parser, or of a file of that parser the report carries the text of
// (the sample, its approved output, the template, the schema, a context
// sample).
//
// When the guard blocks it returns a nil file and a *Blocked error holding
// the result. It reads only and never writes.
func ExportFailureReports(fsys fs.FS, name string, reports []parser.FailureReport) (*parser.File, *Result, error) {
	if reports == nil {
		reports = []parser.FailureReport{}
	}
	data, err := encodeJSON(reports)
	if err != nil {
		return nil, nil, err
	}
	embedded := make([]embeddedReport, len(reports))
	for i, r := range reports {
		embedded[i] = embeddedReport{pointer: "/" + strconv.Itoa(i), report: r}
	}
	res, err := checkJSON(fsys, name, data, embedded, false, nil)
	if err != nil {
		return nil, nil, err
	}
	if !res.Passed {
		return nil, res, &Blocked{Result: res}
	}
	return &parser.File{Path: name, Data: data}, res, nil
}

// CheckOutput runs the sample guard over a JSON document about to leave the
// machine (a command's --format json output): the exact bytes that will be
// printed. name is what the findings call it ("stdout").
//
// The pattern layer scans every string, number and key of the document.
// Each failure report in it (an object whose kind is "failure-report") is
// checked as ExportFailureReports checks one: scoped to its parser's files,
// with its input, context samples and outputs checked by variable. A value
// elsewhere is accepted by an acceptance of the library, or of the parser
// the enclosing result names (any of that parser's files), or of the file
// an enclosing object's path names (a problem, a change).
//
// When the guard blocks it returns the result and a *Blocked error. It
// returns another error when data isn't one JSON document. It reads only and
// never writes.
func CheckOutput(fsys fs.FS, name string, data []byte) (*Result, error) {
	return CheckOutputWithOptions(fsys, name, data, nil)
}

// CheckOutputWithOptions is CheckOutput with options; it uses only
// opts.Limits (opts.Paths selects nothing here). nil is CheckOutput.
func CheckOutputWithOptions(fsys fs.FS, name string, data []byte, opts *Options) (*Result, error) {
	if opts == nil {
		opts = &Options{}
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s is not JSON: %w", name, err)
	}
	var embedded []embeddedReport
	var find func(ptr string, v any) error
	find = func(ptr string, v any) error {
		switch v := v.(type) {
		case map[string]any:
			if v["kind"] == parser.KindFailureReport {
				b, err := json.Marshal(v)
				if err != nil {
					return err
				}
				var r parser.FailureReport
				if err := json.Unmarshal(b, &r); err != nil {
					return fmt.Errorf("%s %s: a failure report that doesn't decode: %w", name, ptr, err)
				}
				embedded = append(embedded, embeddedReport{pointer: ptr, report: r})
				return nil
			}
			for k, c := range v {
				if err := find(ptr+"/"+escapePointer(k), c); err != nil {
					return err
				}
			}
		case []any:
			for i, c := range v {
				if err := find(ptr+"/"+strconv.Itoa(i), c); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := find("", doc); err != nil {
		return nil, err
	}
	sort.Slice(embedded, func(i, j int) bool { return embedded[i].pointer < embedded[j].pointer })
	res, err := checkJSON(fsys, name, data, embedded, true, opts.Limits)
	if err != nil {
		return nil, err
	}
	if !res.Passed {
		return res, &Blocked{Result: res}
	}
	return res, nil
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func escapePointer(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

func unescapePointer(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~1", "/"), "~0", "~")
}

// embeddedReport is a failure report inside a JSON document, at pointer.
type embeddedReport struct {
	pointer string
	report  parser.FailureReport
}

// checkJSON runs the guard over a JSON document holding failure reports
// at the given pointers. With outside, a value outside every report is
// scoped by what encloses it (CheckOutput); otherwise only the library's
// acceptances cover it.
func checkJSON(fsys fs.FS, name string, data []byte, reports []embeddedReport, outside bool, limits *parser.Limits) (*Result, error) {
	res := &Result{Kind: KindGuard, FormatVersion: parser.ResultFormatVersion, Paths: []string{}, Findings: []Finding{}, Problems: []parser.Problem{}, Files: 1}
	s := &scanner{fsys: fsys, res: res, parserDirs: map[string]bool{}, limits: limits}
	for _, e := range reports {
		dir := path.Clean(e.report.Parser.Path)
		if !fs.ValidPath(dir) {
			return nil, fmt.Errorf("failure report for parser %q: not a path relative to the root", e.report.Parser.Path)
		}
		s.parserDirs[dir] = true
	}
	// Every parser of the library, so an enclosing result's parser has its
	// acceptances too.
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if !d.IsDir() && d.Name() == parser.ManifestFile && !inDotFolder(p) {
			s.parserDirs[path.Dir(p)] = true
		}
		return nil
	})
	var files []string
	if _, err := fs.Stat(fsys, FileName); err == nil {
		files = append(files, FileName)
	}
	for dir := range s.parserDirs {
		g := path.Join(dir, FileName)
		if _, err := fs.Stat(fsys, g); err == nil && g != FileName {
			files = append(files, g)
		}
	}
	sort.Strings(files)
	s.loadAcceptances(files)

	leaves, err := walkJSON(data)
	if err != nil {
		return nil, err
	}
	var doc any
	if outside {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			return nil, err
		}
	}
	// reportAt returns the report a pointer is inside, and the pointer's
	// rest within it ("/input", "/context_samples/0/input").
	reportAt := func(ptr string) (int, string) {
		for i, e := range reports {
			if ptr == e.pointer || strings.HasPrefix(ptr, e.pointer+"/") {
				return i, strings.TrimPrefix(ptr, e.pointer)
			}
		}
		return -1, ""
	}
	parserFiles := map[string][]string{}
	filesOf := func(dir string) []string {
		if fl, ok := parserFiles[dir]; ok {
			return fl
		}
		fl := []string{}
		_ = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				fl = append(fl, p)
			}
			return nil
		})
		parserFiles[dir] = fl
		return fl
	}
	ctxOf := func(l jsonLeaf) leafCtx {
		i, rest := reportAt(l.pointer)
		if i < 0 {
			if outside {
				return s.outsideCtx(doc, l.pointer, filesOf)
			}
			return leafCtx{scoped: true, scopes: []string{}}
		}
		r := reports[i].report
		dir := path.Clean(r.Parser.Path)
		in := func(rel string) string { return path.Join(dir, rel) }
		sample := in(parser.SamplesDir + "/" + r.Sample + ".txt")
		expected := in(parser.ExpectedDir + "/" + r.Sample + ".json")
		// A multi-input parser's sample is a folder of captures.
		captures := func(name string, inputs map[string]string) []string {
			var out []string
			for _, n := range slices.Sorted(maps.Keys(inputs)) {
				out = append(out, in(parser.SamplesDir+"/"+name+"/"+n+".txt"))
			}
			return out
		}
		sampleFiles := []string{sample}
		if r.Inputs != nil {
			sampleFiles = captures(r.Sample, r.Inputs)
		}
		parts := strings.SplitN(strings.TrimPrefix(rest, "/"), "/", 3)
		field := parts[0]
		c := leafCtx{scoped: true, parserDir: dir}
		switch field {
		case "input":
			c.scopes = []string{sample}
		case "inputs":
			c.scopes = sampleFiles
			if len(parts) > 1 {
				if _, ok := r.Inputs[unescapePointer(parts[1])]; ok {
					c.scopes = []string{in(parser.SamplesDir + "/" + r.Sample + "/" + unescapePointer(parts[1]) + ".txt")}
				}
			}
		case "approved_output":
			c.scopes = []string{expected}
		case "output":
			c.scopes = append(append([]string{}, sampleFiles...), expected)
		case "template", "template_excerpt":
			// An excerpt (a reduced sample's report) is lines of the file,
			// read as the file is.
			c.scopes = []string{in(parser.TemplateFile)}
			c.mode = modeTemplate
		case "schema", "schema_excerpt":
			c.scopes = []string{in(parser.SchemaFile)}
			c.mode = modeYANG
		case "parser":
			c.scopes = []string{in(parser.ManifestFile)}
		case "context_samples":
			if len(parts) > 1 {
				if j, err := strconv.Atoi(parts[1]); err == nil && j < len(r.ContextSamples) {
					if cs := r.ContextSamples[j]; cs.Inputs != nil {
						c.scopes = captures(cs.Name, cs.Inputs)
					} else {
						c.scopes = []string{in(parser.SamplesDir + "/" + cs.Name + ".txt")}
					}
				}
			}
		default:
			// failures and the rest quote what the report carries.
			c.scopes = append(append([]string{}, sampleFiles...), expected, in(parser.TemplateFile), in(parser.SchemaFile))
			for _, cs := range r.ContextSamples {
				if cs.Inputs != nil {
					c.scopes = append(c.scopes, captures(cs.Name, cs.Inputs)...)
				} else {
					c.scopes = append(c.scopes, in(parser.SamplesDir+"/"+cs.Name+".txt"))
				}
			}
		}
		if r.Sample == "" {
			c.scopes = []string{in(parser.TemplateFile), in(parser.SchemaFile), in(parser.ManifestFile)}
		}
		if c.scopes == nil {
			c.scopes = []string{}
		}
		return c
	}
	s.patternJSON(name, data, leaves, ctxOf)

	pos := newPositions(data)
	// A command-line prompt's device name in the texts a report carries
	// (its input or inputs, its context samples') is a host name, and a
	// value after a label a finding of its name's kind, as in the
	// library's samples (promptFindings, labelFindings), scoped to the
	// sample.
	for _, l := range leaves {
		if l.isKey || l.number {
			continue
		}
		i, rest := reportAt(l.pointer)
		if i < 0 || !reportText(rest) {
			continue
		}
		c := ctxOf(l)
		line, col := pos.at(l.offset)
		for _, ln := range strings.Split(l.value, "\n") {
			for _, p := range linePrompts(strings.TrimSuffix(ln, "\r")) {
				s.add(Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: KindHostname, Layer: LayerPattern, value: p.names[0], scopes: c.scopes, parserDir: c.parserDir})
			}
			for _, h := range labelHits(strings.TrimSuffix(ln, "\r")) {
				s.add(Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: h.kind, Layer: LayerPattern, value: h.value, scopes: c.scopes, parserDir: c.parserDir})
			}
		}
	}

	// The field layer: each report's input and context samples through its
	// template, and its approved output and output by key.
	for i, e := range reports {
		before := len(s.findings)
		r := e.report
		tags := sensitiveTags(fsys, path.Clean(r.Parser.Path))
		dyn := dynamicKeysOf(r.Template)
		prefix := e.pointer + "/"
		skip := len(pointerKeys(e.pointer)) + 1
		var sub []jsonLeaf
		for _, l := range leaves {
			if strings.HasPrefix(l.pointer, prefix+"approved_output") || strings.HasPrefix(l.pointer, prefix+"output") {
				sub = append(sub, l)
			}
		}
		s.fieldJSON(name, data, sub, skip, tags, dyn, ctxOf)
		// Each text the report carries through the template: its sample
		// and its context samples, each a single text (input) or a
		// multi-input parser's set of captures (inputs), parsed together
		// as the check parses a set.
		type text struct {
			ptr    string
			inputs map[string]string
		}
		texts := []text{{ptr: prefix + "input"}}
		if r.Inputs != nil {
			texts[0] = text{ptr: prefix + "inputs", inputs: r.Inputs}
		}
		for j, cs := range r.ContextSamples {
			at := prefix + "context_samples/" + strconv.Itoa(j)
			if cs.Inputs != nil {
				texts = append(texts, text{ptr: at + "/inputs", inputs: cs.Inputs})
			} else {
				texts = append(texts, text{ptr: at + "/input"})
			}
		}
		leafAt := func(ptr string) *jsonLeaf {
			for j := range leaves {
				if leaves[j].pointer == ptr && !leaves[j].isKey {
					return &leaves[j]
				}
			}
			return nil
		}
		var single *parser.Parser
		for _, t := range texts {
			if t.inputs == nil {
				leaf := leafAt(t.ptr)
				if leaf == nil || leaf.value == "" {
					continue
				}
				if single == nil {
					single = &parser.Parser{Template: []byte(r.Template), Manifest: parser.Manifest{Sensitive: tags}, Limits: s.limits}
				}
				caps, err := single.Captures([]byte(leaf.value))
				if err != nil {
					// Loud: what the guard can't check by variable blocks.
					// The engine's error isn't quoted: it can quote the
					// input (a macro's fail message, for one).
					s.problem(name, "report %d (%s): the template couldn't read %s, so the guard can't check it by variable", i, r.Parser.Path, t.ptr)
					continue
				}
				s.reportCaptures(name, pos, *leaf, ctxOf, caps, tags)
				continue
			}
			// A set: one parse, each capture under its input's name. The
			// set's inputs are the parser's, so the parse's own inputs
			// are exactly the set's.
			set := make(map[string][]byte, len(t.inputs))
			decl := make(map[string]string, len(t.inputs))
			for n, v := range t.inputs {
				set[n], decl[n] = []byte(v), n
			}
			multi := &parser.Parser{Template: []byte(r.Template), Manifest: parser.Manifest{FormatVersion: parser.MultiInputFormatVersion, Inputs: decl, Sensitive: tags}, Limits: s.limits}
			caps, err := multi.CaptureInputs(set)
			if err != nil {
				s.problem(name, "report %d (%s): the template couldn't read the set of captures at %s, so the guard can't check it by variable", i, r.Parser.Path, t.ptr)
				continue
			}
			byInput := map[string][]parser.Capture{}
			for _, c := range caps {
				byInput[c.Input] = append(byInput[c.Input], c)
			}
			for _, n := range slices.Sorted(maps.Keys(byInput)) {
				leaf := leafAt(t.ptr + "/" + escapePointer(n))
				if leaf == nil {
					continue
				}
				s.reportCaptures(name, pos, *leaf, ctxOf, byInput[n], tags)
			}
		}
		// The values the field layer flags in the report, and in its
		// parser's samples in the library, are looked for in the
		// template and schema it carries, as in the parser's own files.
		var values []sampleValue
		seen := map[string]bool{}
		for _, f := range s.findings[before:] {
			v := FoundValue{Kind: f.Kind, Value: f.value}
			if f.Layer == LayerField && copySought(v) && !seen[v.Value] {
				seen[v.Value] = true
				values = append(values, sampleValue{v, f.Variable})
			}
		}
		if dir := path.Clean(r.Parser.Path); dir != "." || fileExists(fsys, parser.ManifestFile) {
			for _, v := range s.sampleValues(dir) {
				if !seen[v.Value] {
					seen[v.Value] = true
					values = append(values, v)
				}
			}
		}
		var carried []jsonLeaf
		for _, l := range leaves {
			if !l.isKey && !l.number && (l.pointer == prefix+"template" || l.pointer == prefix+"schema") {
				carried = append(carried, l)
			}
		}
		copiesInLeaves(carried, values, func(l jsonLeaf, v sampleValue, copy string, _ [2]int) {
			c := ctxOf(l)
			line, col := pos.at(l.offset)
			s.add(Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: v.Kind, Layer: LayerField, Variable: v.variable, value: v.Value, copy: copy, scopes: c.scopes, parserDir: c.parserDir})
		})
	}
	s.finish()
	return res, nil
}

// reportText reports whether a pointer within a failure report is a
// sample text it carries: its input, one of its inputs, or a context
// sample's input or one of its inputs.
func reportText(rest string) bool {
	parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	switch {
	case len(parts) == 1 && parts[0] == "input", len(parts) == 2 && parts[0] == "inputs":
		return true
	case len(parts) >= 3 && parts[0] == "context_samples":
		return len(parts) == 3 && parts[2] == "input" || len(parts) == 4 && parts[2] == "inputs"
	}
	return false
}

// fileExists reports whether name is a file of fsys.
func fileExists(fsys fs.FS, name string) bool {
	st, err := fs.Stat(fsys, name)
	return err == nil && !st.IsDir()
}

// pointerKeys lists the object keys (not array indexes) on a pointer's way,
// as jsonLeaf.keys does.
func pointerKeys(ptr string) []string {
	var out []string
	if ptr == "" {
		return out
	}
	for _, p := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
		if _, err := strconv.Atoi(p); err == nil {
			continue
		}
		out = append(out, unescapePointer(p))
	}
	return out
}

// outsideCtx scopes a value of an output document that is in no failure
// report: by the nearest enclosing object naming a parser ("parser":
// {"path": …}), covered by any acceptance of that parser; or naming a file
// of the library ("path": …), covered by that file's acceptances; else by
// the library's alone.
func (s *scanner) outsideCtx(doc any, ptr string, filesOf func(string) []string) leafCtx {
	var chain []any
	node := doc
	chain = append(chain, node)
	if ptr != "" {
		for _, seg := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
			switch n := node.(type) {
			case map[string]any:
				node = n[unescapePointer(seg)]
			case []any:
				i, err := strconv.Atoi(seg)
				if err != nil || i < 0 || i >= len(n) {
					node = nil
				} else {
					node = n[i]
				}
			default:
				node = nil
			}
			chain = append(chain, node)
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		m, ok := chain[i].(map[string]any)
		if !ok {
			continue
		}
		if pm, ok := m["parser"].(map[string]any); ok {
			if dir, ok := pm["path"].(string); ok && fs.ValidPath(path.Clean(dir)) && s.parserDirs[path.Clean(dir)] {
				dir = path.Clean(dir)
				c := leafCtx{scoped: true, scopes: filesOf(dir), parserDir: dir}
				// The parser's "template" and "schema" beside it (a
				// read_parser reply) are its template and YANG text, read
				// as such, as a failure report's are (#501, #511).
				if i == len(chain)-2 {
					switch ptr[strings.LastIndexByte(ptr, '/')+1:] {
					case "template":
						c.mode = modeTemplate
					case "schema":
						c.mode = modeYANG
					}
				}
				return c
			}
		}
		if p, ok := m["path"].(string); ok && fs.ValidPath(p) {
			if fi, err := fs.Stat(s.fsys, p); err == nil && fi.Mode().IsRegular() {
				return leafCtx{scoped: true, scopes: []string{p}, parserDir: s.parserOf(p)}
			}
		}
	}
	return leafCtx{scoped: true, scopes: []string{}}
}

// sensitiveTags reads a parser's manifest sensitive map, or nil when the
// manifest can't be read.
func sensitiveTags(fsys fs.FS, dir string) map[string]string {
	data, err := fs.ReadFile(fsys, path.Join(dir, parser.ManifestFile))
	if err != nil {
		return nil
	}
	m, err := parser.ParseManifest(data)
	if err != nil {
		return nil
	}
	return m.Sensitive
}

// IsBlocked reports whether err is the guard blocking.
func IsBlocked(err error) (*Result, bool) {
	var b *Blocked
	if errors.As(err, &b) {
		return b.Result, true
	}
	return nil, false
}

// reportCaptures adds the field layer's findings for caps, the values a
// report's text (the JSON string leaf) captured: each at the string's
// start, scoped as the string is.
func (s *scanner) reportCaptures(name string, pos positions, leaf jsonLeaf, ctxOf func(jsonLeaf) leafCtx, caps []parser.Capture, tags map[string]string) {
	line, col := pos.at(leaf.offset)
	c := ctxOf(leaf)
	for _, cp := range caps {
		f := Finding{File: name, Line: line, Column: col, Pointer: leaf.pointer, Layer: LayerField, Variable: cp.Variable, value: cp.Value}
		f.scopes, f.parserDir = c.scopes, c.parserDir
		s.fieldValue(f, cp.Variable, cp.Name, tags)
	}
}
