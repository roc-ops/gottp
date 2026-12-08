package bridge_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/parser"
)

// The standard model is the invented module set of parser/testdata/standard.
const stdDir = "../../../parser/testdata/standard"

func stdFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(stdDir + "/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestCheckWithLoadedModules: a bound parser is checked against a module
// folder the editor holds in memory, and the load result shows its
// binding.
func TestCheckWithLoadedModules(t *testing.T) {
	types, ifs := stdFile(t, "ex-types@2024-01-10.yang"), stdFile(t, "ex-interfaces@2024-02-01.yang")
	manifest := "format_version: 1\nplatform: Example OS\nsoftware_version: \"1.0\"\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: \"1.0\"\n    version_source: asserted\nbinding:\n" +
		"  - name: ex-interfaces\n    revision: 2024-02-01\n    sha256: " + parser.ModuleSHA256(ifs) + "\n" +
		"  - name: ex-types\n    revision: 2024-01-10\n    sha256: " + parser.ModuleSHA256(types) + "\n"
	files := bridge.Files{
		"p/manifest.yaml":      []byte(manifest),
		"p/template.ttp":       []byte("<group name=\"interface*\" yang=\"ex-interfaces:interfaces/interface\">\nInterface {{ name }}\n<group name=\"config\">\n  config name {{ name }} mtu {{ mtu | to_int }}\n</group>\n</group>\n"),
		"p/samples/edge-1.txt": []byte("Interface eth0\n  config name eth0 mtu 1500\n"),
	}
	rules := func(r *bridge.Response) string {
		if r.Error != "" {
			t.Fatalf("check: %s", r.Error)
		}
		var c parser.CheckResult
		if err := json.Unmarshal(r.Result, &c); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range c.Failures {
			out = append(out, f.Rule)
		}
		return strings.Join(out, ",")
	}
	if got := rules(bridge.Check(files, "p")); !strings.Contains(got, parser.RuleStandardModuleMissing) {
		t.Errorf("want %s without modules, got %q", parser.RuleStandardModuleMissing, got)
	}
	mods := bridge.Files{"ex-types@2024-01-10.yang": types, "ex-interfaces@2024-02-01.yang": ifs}
	if got := rules(bridge.Check(files, "p", mods)); got != "" {
		t.Errorf("want no parser failure with the modules loaded, got %q", got)
	}
	// The library's own yang/ folder among the files is read too.
	files["yang/ex-types@2024-01-10.yang"] = types
	files["yang/ex-interfaces@2024-02-01.yang"] = ifs
	if got := rules(bridge.Check(files, "p")); got != "" {
		t.Errorf("want the library's yang/ modules read, got %q", got)
	}
}
