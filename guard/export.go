package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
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
// a problem that blocks) and its approved output and output. A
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
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(reports); err != nil {
		return nil, nil, err
	}
	data := buf.Bytes()

	res := &Result{Kind: KindGuard, FormatVersion: parser.ResultFormatVersion, Paths: []string{}, Findings: []Finding{}, Problems: []parser.Problem{}, Files: 1}
	s := &scanner{fsys: fsys, res: res, parserDirs: map[string]bool{}}
	var files []string
	for _, r := range reports {
		dir := path.Clean(r.Parser.Path)
		if !fs.ValidPath(dir) {
			return nil, nil, fmt.Errorf("failure report for parser %q: not a path relative to the root", r.Parser.Path)
		}
		s.parserDirs[dir] = true
	}
	if _, err := fs.Stat(fsys, FileName); err == nil {
		files = append(files, FileName)
	}
	for dir := range s.parserDirs {
		g := path.Join(dir, FileName)
		if _, err := fs.Stat(fsys, g); err == nil && g != FileName {
			files = append(files, g)
		}
	}
	s.loadAcceptances(files)

	leaves, err := walkJSON(data)
	if err != nil {
		return nil, nil, err
	}
	scopeOf := func(l jsonLeaf) ([]string, string) {
		i, field := reportField(l.pointer)
		if i < 0 || i >= len(reports) {
			return []string{}, ""
		}
		r := reports[i]
		dir := path.Clean(r.Parser.Path)
		in := func(rel string) string { return path.Join(dir, rel) }
		sample := in(parser.SamplesDir + "/" + r.Sample + ".txt")
		expected := in(parser.ExpectedDir + "/" + r.Sample + ".json")
		var scopes []string
		switch field {
		case "input":
			scopes = []string{sample}
		case "approved_output":
			scopes = []string{expected}
		case "output":
			scopes = []string{sample, expected}
		case "template":
			scopes = []string{in(parser.TemplateFile)}
		case "schema":
			scopes = []string{in(parser.SchemaFile)}
		case "parser":
			scopes = []string{in(parser.ManifestFile)}
		case "context_samples":
			if j, ok := contextIndex(l.pointer); ok && j < len(r.ContextSamples) {
				scopes = []string{in(parser.SamplesDir + "/" + r.ContextSamples[j].Name + ".txt")}
			}
		default:
			// failures and the rest quote what the report carries.
			scopes = []string{sample, expected, in(parser.TemplateFile), in(parser.SchemaFile)}
			for _, c := range r.ContextSamples {
				scopes = append(scopes, in(parser.SamplesDir+"/"+c.Name+".txt"))
			}
		}
		if r.Sample == "" {
			scopes = []string{in(parser.TemplateFile), in(parser.SchemaFile), in(parser.ManifestFile)}
		}
		return scopes, dir
	}
	s.patternJSON(name, data, leaves, scopeOf)

	// The field layer: each report's input and context samples through its
	// template, and its approved output and output by key.
	pos := newPositions(data)
	for i, r := range reports {
		tags := sensitiveTags(fsys, path.Clean(r.Parser.Path))
		dyn := dynamicKeysOf(r.Template)
		var sub []jsonLeaf
		prefix := "/" + strconv.Itoa(i) + "/"
		for _, l := range leaves {
			if strings.HasPrefix(l.pointer, prefix+"approved_output") || strings.HasPrefix(l.pointer, prefix+"output") {
				sub = append(sub, l)
			}
		}
		s.fieldJSON(name, data, sub, 1, tags, dyn, scopeOf)
		texts := []string{prefix + "input"}
		for j := range r.ContextSamples {
			texts = append(texts, prefix+"context_samples/"+strconv.Itoa(j)+"/input")
		}
		var p *parser.Parser
		for _, ptr := range texts {
			var leaf *jsonLeaf
			for j := range leaves {
				if leaves[j].pointer == ptr && !leaves[j].isKey {
					leaf = &leaves[j]
				}
			}
			if leaf == nil || leaf.value == "" {
				continue
			}
			if p == nil {
				p = &parser.Parser{Template: []byte(r.Template), Manifest: parser.Manifest{Sensitive: tags}}
			}
			caps, err := p.Captures([]byte(leaf.value))
			if err != nil {
				// Loud: what the guard can't check by variable blocks.
				s.problem(name, "report %d (%s): the template can't parse %s, so the guard can't check it by variable: %v", i, r.Parser.Path, strings.TrimPrefix(ptr, prefix), err)
				continue
			}
			line, col := pos.at(leaf.offset)
			for _, c := range caps {
				f := Finding{File: name, Line: line, Column: col, Pointer: leaf.pointer, Layer: LayerField, Variable: c.Variable, value: c.Value}
				f.scopes, f.parserDir = scopeOf(*leaf)
				s.fieldValue(f, c.Variable, c.Name, tags)
			}
		}
	}
	s.finish()
	if !res.Passed {
		return nil, res, &Blocked{Result: res}
	}
	return &parser.File{Path: name, Data: data}, res, nil
}

// reportField splits a pointer into the exported array a report's index and
// its top-level field.
func reportField(ptr string) (int, string) {
	parts := strings.SplitN(strings.TrimPrefix(ptr, "/"), "/", 3)
	if len(parts) < 2 {
		return -1, ""
	}
	i, err := strconv.Atoi(parts[0])
	if err != nil {
		return -1, ""
	}
	return i, parts[1]
}

func contextIndex(ptr string) (int, bool) {
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	if len(parts) < 3 {
		return 0, false
	}
	j, err := strconv.Atoi(parts[2])
	return j, err == nil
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
