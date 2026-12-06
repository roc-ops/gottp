package parser_test

import (
	"encoding/json"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

var (
	resultSchemas   = map[string]*jsonschema.Schema{}
	resultSchemasMu sync.Mutex
)

// resultSchema compiles the published result schema, or (for a def name)
// a schema that applies one of its $defs.
func resultSchema(t *testing.T, def string) *jsonschema.Schema {
	t.Helper()
	resultSchemasMu.Lock()
	defer resultSchemasMu.Unlock()
	if s := resultSchemas[def]; s != nil {
		return s
	}
	raw := parser.ResultSchema()
	if def != "" {
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatalf("result schema: %v", err)
		}
		raw, _ = json.Marshal(map[string]any{"$defs": root["$defs"], "$ref": "#/$defs/" + def})
	}
	s, err := jsonschema.Compile(raw)
	if err != nil {
		t.Fatalf("compile result schema (%q): %v", def, err)
	}
	resultSchemas[def] = s
	return s
}

// checkResultJSON validates v's JSON against the published result schema:
// the whole schema for def "" (a check, parse or failure report), else its
// $defs entry def. Every result a test gets from the engine goes through
// it.
func checkResultJSON(t *testing.T, def string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := resultSchema(t, def).Validate(doc); err != nil {
		t.Fatalf("%T JSON doesn't fit the published result schema: %v\n%s", v, err, b)
	}
	recordGate2(t, v)
}

// The schema rejects documents that break it, so passing means something.
func TestResultSchemaRejects(t *testing.T) {
	bad := map[string]string{
		"unknown kind":             `{"kind": "other", "format_version": 1}`,
		"wrong version":            `{"kind": "check", "format_version": 2}`,
		"missing fields":           `{"kind": "check", "format_version": 1}`,
		"unknown rule":             `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "made-up", "message": "x"}]}`,
		"extra field":              `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [], "extra": 1}`,
		"bad pointer":              `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "output-mismatch", "message": "x", "differences": [{"path": "/a~2", "kind": "changed", "expected": 1, "actual": 2}]}]}`,
		"bad digest":               `{"kind": "failure-report", "format_version": 1, "library_digest": "sha256:abc", "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "generator": "human", "strict_allowlist": false, "failures": []}`,
		"bad library id":           `{"kind": "failure-report", "format_version": 1, "library_id": "lab", "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "generator": "human", "strict_allowlist": false, "failures": []}`,
		"test no selection_empty":  `{"kind": "test", "format_version": 1, "paths": [], "passed": true, "summary": {"parsers": 0, "parsers_passed": 0, "parsers_failed": 0, "samples": 0, "samples_passed": 0, "samples_failed": 0, "samples_unapproved": 0, "problems": 0, "information": 0}, "parsers": [], "problems": [], "information": []}`,
		"test empty passed":        `{"kind": "test", "format_version": 1, "paths": ["a"], "selection_empty": true, "passed": true, "summary": {"parsers": 0, "parsers_passed": 0, "parsers_failed": 0, "samples": 0, "samples_passed": 0, "samples_failed": 0, "samples_unapproved": 0, "problems": 0, "information": 0}, "parsers": [], "problems": [], "information": []}`,
		"test no summary":          `{"kind": "test", "format_version": 1, "paths": [], "selection_empty": false, "passed": true, "parsers": [], "problems": [], "information": []}`,
		"test bad info":            `{"kind": "test", "format_version": 1, "paths": [], "selection_empty": false, "passed": true, "summary": {"parsers": 0, "parsers_passed": 0, "parsers_failed": 0, "samples": 0, "samples_passed": 0, "samples_failed": 0, "samples_unapproved": 0, "problems": 0, "information": 1}, "parsers": [], "problems": [], "information": [{"kind": "other", "parser": "a/b/c", "message": "x"}]}`,
		"approve failed w/changes": `{"kind": "approve", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "gottp_version": "v0.5.0", "accepted": "2026-12-02T09:30:00Z", "passed": false, "allowlist_version": 2, "failures": [], "warnings": [], "samples": [], "reports": [], "changes": [{"path": "manifest.yaml", "status": "changed", "data": "x"}]}`,
		"stamp refused w/changes":  `{"kind": "stamp", "format_version": 1, "gottp_version": "v0.5.0", "refused": true, "test": {"kind": "test", "format_version": 1, "paths": [], "selection_empty": false, "passed": false, "summary": {"parsers": 0, "parsers_passed": 0, "parsers_failed": 0, "samples": 0, "samples_passed": 0, "samples_failed": 0, "samples_unapproved": 0, "problems": 1, "information": 0}, "parsers": [], "problems": [{"path": "x", "message": "y"}], "information": []}, "changes": [{"path": "a/b/c/manifest.yaml", "status": "changed", "data": "x"}], "current": []}`,
		"missing w/actual":         `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "output-mismatch", "message": "x", "differences": [{"path": "/a", "kind": "missing", "expected": 1, "actual": 2}]}]}`,
	}
	s := resultSchema(t, "")
	for name, doc := range bad {
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.Validate(v); err == nil {
			t.Errorf("%s: the schema accepted %s", name, doc)
		}
	}
}

// The result schema's rule enum lists exactly the parser.Rule* constants,
// read from the package's source.
func TestResultSchemaRuleEnumMatchesConstants(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := goparser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if !strings.HasPrefix(n.Name, "Rule") || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Fatalf("%s is not a string literal", n.Name)
					}
					v, _ := strconv.Unquote(lit.Value)
					want = append(want, v)
				}
			}
		}
	}
	var doc struct {
		Defs struct {
			Failure struct {
				Properties struct {
					Rule struct {
						Enum []string `json:"enum"`
					} `json:"rule"`
				} `json:"properties"`
			} `json:"failure"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(parser.ResultSchema(), &doc); err != nil {
		t.Fatal(err)
	}
	got := doc.Defs.Failure.Properties.Rule.Enum
	sort.Strings(got)
	sort.Strings(want)
	if len(want) < 10 || !reflect.DeepEqual(got, want) {
		t.Errorf("schema rule enum = %v\nRule* constants = %v", got, want)
	}
}
