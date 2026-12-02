package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// e.json refuses any value whose type can hold a failure report, however
// deep, empty or behind an interface: such a value is printed only through
// guardedJSON, so a command that prints reports without the guard fails.
func TestJSONRefusesFailureReports(t *testing.T) {
	type wrapper struct{ V any }
	report := parser.FailureReport{Input: "Gi0/0 10.0.3.77 up\n"}
	for name, v := range map[string]any{
		"report":         report,
		"report pointer": &report,
		"reports":        []parser.FailureReport{},
		"test result":    &library.TestResult{},
		"check result":   parser.CheckResult{},
		"parse result":   &parser.ParseResult{},
		"approve result": &parser.ApproveResult{},
		"stamp result":   &library.StampResult{},
		"map":            map[string][]*parser.FailureReport{},
		"interface":      wrapper{V: []any{map[string]any{"r": &report}}},
		"anonymous":      struct{ Reports []parser.FailureReport }{},
	} {
		var out bytes.Buffer
		e := &env{inv: Invocation{Stdout: &out}}
		if err := e.json(v); err == nil || !strings.Contains(err.Error(), "sample guard") {
			t.Errorf("%s: printed without the guard (err %v)", name, err)
		}
		if out.Len() > 0 {
			t.Errorf("%s: wrote %q", name, out.String())
		}
	}
	for name, v := range map[string]any{
		"guard result": &guard.Result{},
		"nil":          nil,
		"empty iface":  wrapper{},
		"strings":      map[string]string{"a": "b"},
	} {
		var out bytes.Buffer
		e := &env{inv: Invocation{Stdout: &out}}
		if err := e.json(v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
