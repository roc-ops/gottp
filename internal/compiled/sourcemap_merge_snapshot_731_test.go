package compiled

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/parser"
)

// TestSnapshotMergeMatchesFull731 checks that the merge_with_last snapshot
// left without what the merge can't replace (snapshotMerge, #731) gives
// the very results and source map, every field and the detail, that the
// full snapshot of the target gave before it: nested repeats, "**" and
// "_" paths, merges into a dict, and macros that copy, edit or reorder
// what they return (#187).
func TestSnapshotMergeMatchesFull731(t *testing.T) {
	withMacro := func(body string) string {
		return "<macro>\ndef f(data):\n" + body + "\n    return data\n</macro>\n"
	}
	cases := []struct {
		name, tmpl, input string
	}{
		{"growing child list",
			"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\ninterface e2\n description x\n ip address 192.0.2.3\n description y\n"},
		{"growing child dict",
			"<group name=\"ifs\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\n"},
		{"nested repeats",
			"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"units*\">\n unit {{ unit }}\n  vlan {{ vlan }}\n<group name=\"addrs*\">\n  address {{ ip }}\n</group>\n</group>\n</group>",
			"interface e1\n description a\n unit 0\n  vlan 10\n  address 192.0.2.1\n  vlan 11\n  address 192.0.2.2\n  vlan 12\n unit 1\n  address 198.51.100.1\n description b\n unit 2\n description c\n"},
		{"double star path",
			"<group name=\"ifs.{{ name }}**\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\ninterface e1\n description d\n ip address 192.0.2.9\n description e\n"},
		{"underscore child",
			"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"_\">\n speed {{ speed }}\n</group>\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n speed 10\n ip address 192.0.2.1\n description b\n speed 20\n ip address 192.0.2.2\n description c\n"},
		{"merge into child dict",
			"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"cfg\">\n mtu {{ mtu }}\n<group name=\"opts*\">\n  opt {{ opt }}\n</group>\n</group>\n<group name=\"cfg.extra\">\n speed {{ speed }}\n</group>\n</group>",
			"interface e1\n description a\n mtu 1500\n  opt x\n  opt y\n description b\n speed 10\n description c\n mtu 9000\n description d\n"},
		{"macro returns data", withMacro("    pass") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n description {{ desc }}\n</group>",
			"interface e1\n ip address 192.0.2.1\n ip address 192.0.2.2\n description a\n ip address 192.0.2.3\n description b\n"},
		{"macro reverses children", withMacro("    if \"ipv4\" in data:\n        data[\"ipv4\"] = list(reversed(data[\"ipv4\"]))") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n description {{ desc }}\n</group>",
			"interface e1\n ip address 192.0.2.1\n ip address 192.0.2.2\n description a\n ip address 192.0.2.3\n description b\n"},
		{"macro edits a child", withMacro("    if \"ipv4\" in data:\n        data[\"ipv4\"][0][\"ip\"] = \"x\"") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n description {{ desc }}\n</group>",
			"interface e1\n ip address 192.0.2.1\n ip address 192.0.2.2\n description a\n ip address 192.0.2.3\n description b\n"},
		{"macro renames", withMacro("    if \"desc\" in data:\n        data[\"d\"] = data.pop(\"desc\")") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\n"},
		// Macros that build new dicts: the source map rebinds each child
		// record to its copy (#187; a macro that returns its data, or
		// edits it, keeps the dicts' identity since #383).
		{"macro copies children", withMacro("    data[\"ipv4\"] = [dict(e) for e in data.get(\"ipv4\", [])]") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\n ip address 192.0.2.3\n description d\n"},
		{"macro copies and reverses", withMacro("    data[\"ipv4\"] = [dict(e) for e in reversed(data.get(\"ipv4\", []))]") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\n ip address 192.0.2.3\n description d\n"},
		{"macro copies grandchildren", withMacro("    data[\"units\"] = [dict(u, addrs=[dict(a) for a in u.get(\"addrs\", [])]) for u in data.get(\"units\", [])]") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"units*\">\n unit {{ unit }}\n<group name=\"addrs*\">\n  address {{ ip }}\n</group>\n</group>\n</group>",
			"interface e1\n description a\n unit 0\n  address 192.0.2.1\n  address 192.0.2.2\n description b\n unit 1\n  address 198.51.100.1\n description c\n"},
		{"macro copies a child dict", withMacro("    if type(data.get(\"cfg\")) == \"dict\":\n        data[\"cfg\"] = dict(data[\"cfg\"])") +
			"<group name=\"ifs*\" macro=\"f\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"cfg\">\n mtu {{ mtu }}\n</group>\n</group>",
			"interface e1\n description a\n mtu 1500\n description b\n mtu 9000\n description c\n"},
		{"go macro deep-copies", "<group name=\"ifs*\" macro=\"gocopy\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n<group name=\"cfg\">\n mtu {{ mtu }}\n<group name=\"opts*\">\n  opt {{ opt }}\n</group>\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n mtu 1500\n  opt x\n  opt y\n description b\n ip address 192.0.2.2\n description c\n"},
		{"duplicate children", "<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.1\n description c\n ip address 192.0.2.1\n description d\n"},
	}
	// #187's repros: a parent macro whose copies the source map rebinds.
	repros, err := filepath.Glob("../../test/ttpsuite/testdata/gottp-repros/issue187_*.ttp")
	if err != nil || len(repros) == 0 {
		t.Fatalf("no #187 repros: %v", err)
	}
	for _, r := range repros {
		tmpl, err := os.ReadFile(r)
		if err != nil {
			t.Fatal(err)
		}
		in, err := os.ReadFile(strings.TrimSuffix(r, ".ttp") + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct{ name, tmpl, input string }{filepath.Base(r), string(tmpl), string(in)})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := parser.ParseTemplate(tc.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			ct, err := compiler.NewCompiler().CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			rt := NewRuntimeWithFunctions(ct, &RuntimeFunctions{Macro: map[string]macro.GoMacroFunc{
				"gocopy": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
					return deepCopy(data).(map[string]interface{}), true, nil
				},
			}})
			for _, detail := range []bool{false, true} {
				run := func() (interface{}, string) {
					res, sm, err := rt.ParseWithSourceMap(map[string]string{"Default_Input": tc.input}, nil,
						&ParseOptions{EnableSourceMap: true, SourceMapDetail: detail})
					if err != nil {
						t.Fatal(err)
					}
					return res, dumpSourceMap(sm)
				}
				gotRes, got := run()
				wantRes, want := func() (interface{}, string) {
					withLastSnapshot = func(target, _ map[string]interface{}) *smShape { return snapshotShape(target) }
					defer func() { withLastSnapshot = snapshotMerge }()
					return run()
				}()
				if !reflect.DeepEqual(gotRes, wantRes) {
					t.Errorf("detail %v: results differ:\n got %v\nwant %v", detail, gotRes, wantRes)
				}
				if got != want {
					t.Errorf("detail %v: source maps differ:\n got:\n%s\nwant:\n%s", detail, got, want)
				}
				if !strings.Contains(got, "ResultPath") {
					t.Fatalf("empty source map:\n%s", got)
				}
			}
		})
	}
}

// dumpSourceMap prints every field of sm, the detail of each match beside
// it, in a fixed order.
func dumpSourceMap(sm *SourceMap) string {
	var b strings.Builder
	names := make([]string, 0, len(sm.Inputs))
	for n := range sm.Inputs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		in := sm.Inputs[n]
		fmt.Fprintf(&b, "input %q file %q\n", n, in.File)
		for _, l := range in.Lines {
			fmt.Fprintf(&b, " line %d matched %v\n", l.LineNumber, l.Matched)
			for _, m := range l.Matches {
				vars := make([]string, 0, len(m.Variables))
				for v, r := range m.Variables {
					vars = append(vars, fmt.Sprintf("%s:%d-%d", v, r.StartCol, r.EndCol))
				}
				sort.Strings(vars)
				fmt.Fprintf(&b, "  %d-%d group %q/%p pattern %d ResultPath %q template %q/%d vars %v\n",
					m.StartCol, m.EndCol, m.GroupName, m.Group, m.PatternIndex, m.ResultPath, m.Template, m.TemplateIndex, vars)
				if d, ok := sm.Detail[m]; ok {
					fmt.Fprintf(&b, "   detail %p dropped %v mergeDropped %+v overwritten %+v\n", d.Group, d.Dropped, d.MergeDropped, d.MergeOverwritten)
				}
			}
		}
		for _, u := range sm.Unused[n] {
			fmt.Fprintf(&b, " unused %d %p %d\n", u.Line, u.Group, u.PatternIndex)
		}
	}
	fmt.Fprintf(&b, "detail entries %d, unused inputs %d\n", len(sm.Detail), len(sm.Unused))
	return b.String()
}
