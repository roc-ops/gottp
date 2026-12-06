package yang

// Research harness for roc-ops/gottp#631 (throwaway, research branch
// only): does every XSD pattern in a real model set translate on both
// YANG paths? RES631_DIR as in the root package's
// research_standard_models_test.go.
//
//	RES631_DIR=/tmp/res631-upstream go test -run Res631 -v ./internal/yang

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/openconfig/goyang/pkg/yang"
)

func res631Patterns(e *yang.Entry, seen map[*yang.Entry]bool, out map[string]bool) {
	if e == nil || seen[e] {
		return
	}
	seen[e] = true
	var typ func(t *yang.YangType)
	typ = func(t *yang.YangType) {
		if t == nil {
			return
		}
		for _, p := range t.Pattern {
			out[p] = true
		}
		for _, u := range t.Type {
			typ(u)
		}
	}
	typ(e.Type)
	for _, c := range e.Dir {
		res631Patterns(c, seen, out)
	}
}

func TestRes631PatternsTranslate(t *testing.T) {
	root := os.Getenv("RES631_DIR")
	if root == "" {
		t.Skip("RES631_DIR not set")
	}
	for _, sub := range []string{"oc-all", "ietf-ip"} {
		files, _ := filepath.Glob(filepath.Join(root, sub, "*.yang"))
		ms := NewModuleSet()
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			name, err := ExtractModuleName(string(b))
			if err != nil {
				t.Fatal(err)
			}
			if err := ms.AddModule(name, string(b)); err != nil {
				t.Fatal(err)
			}
		}
		if err := ms.ProcessAllModules(); err != nil {
			t.Fatal(err)
		}
		pats := map[string]bool{}
		seen := map[*yang.Entry]bool{}
		for _, n := range ms.ListModules() {
			if e, ok := ms.GetSchema(n); ok {
				res631Patterns(e, seen, pats)
			}
		}
		var list []string
		for p := range pats {
			list = append(list, p)
		}
		sort.Strings(list)
		bad := 0
		for _, p := range list {
			cp := compilePattern(p)
			yp := compileYangsonPattern(p)
			if cp.err != nil || yp.kind != ysPatternOK {
				bad++
				t.Logf("%s: goyang-path err=%v; yangson-port kind=%d why=%q: %s", sub, cp.err, yp.kind, yp.why, p)
			}
		}
		t.Logf("%s: %d distinct patterns in data-node types, %d not fully supported", sub, len(list), bad)
	}
}
