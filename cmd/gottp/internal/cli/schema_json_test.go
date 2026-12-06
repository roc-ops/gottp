package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const nxosMany = `{"TABLE_interface": {"ROW_interface": [
  {"interface": "Ethernet1/1", "state": "up", "eth_mtu": 1500, "ip_addr": "192.0.2.1"},
  {"interface": "Ethernet1/2", "state": "down", "eth_mtu": 9216, "ip_addr": "198.51.100.1"}]},
 "hostname": "leaf-a1"}`

const nxosOne = `{"TABLE_interface": {"ROW_interface":
  {"interface": "Ethernet1/1", "state": "up", "eth_mtu": 9216, "ip_addr": "203.0.113.1"}},
 "hostname": "leaf-b2"}`

func jsonSampleDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"many.json": nxosMany, "one.json": nxosOne})
	return dir
}

func TestSchemaInferJSONWritesSchema(t *testing.T) {
	dir := jsonSampleDir(t)
	r := run(t, dir, "schema", "infer", "--json", "--platform", "Cisco NX-OS", "--command-stem", "show-interface-brief", "--revision", "2026-12-06", "--out", "out/schema.yang", "many.json", "one.json")
	if r.code != 0 {
		t.Fatalf("schema infer --json: %+v", r)
	}
	schema := readFile(t, filepath.Join(dir, "out", "schema.yang"))
	for _, want := range []string{
		"module cisco-nx-os-show-interface-brief {",
		`namespace "urn:gottp:parser:cisco-nx-os:show-interface-brief";`,
		"revision 2026-12-06;",
		"container show-interface-brief {",
		"list ROW_interface {",
		"type ipv4-address;",
		"type uint32;",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schema lacks %q:\n%s", want, schema)
		}
	}
	if strings.Contains(schema, " key ") {
		t.Errorf("schema writes a key:\n%s", schema)
	}
	for _, want := range []string{"wrote ", "module cisco-nx-os-show-interface-brief", "key candidates (reported, not written):", "/cisco-nx-os-show-interface-brief:show-interface-brief/TABLE_interface/ROW_interface: eth_mtu, interface, ip_addr, state"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}

	// Again: refused without --replace; with it, the same samples and a
	// new date change nothing.
	r = run(t, dir, "schema", "infer", "--json", "--platform", "Cisco NX-OS", "--command-stem", "show-interface-brief", "--out", "out/schema.yang", "many.json", "one.json")
	if r.code != 2 || !strings.Contains(r.stderr, "refusing to overwrite") {
		t.Fatalf("second run without --replace: %+v", r)
	}
	r = run(t, dir, "schema", "infer", "--json", "--replace", "--revision", "2027-01-01", "--platform", "Cisco NX-OS", "--command-stem", "show-interface-brief", "--out", "out/schema.yang", "one.json", "many.json")
	if r.code != 0 || !strings.Contains(r.stdout, "unchanged ") {
		t.Fatalf("re-infer: %+v", r)
	}
	if got := readFile(t, filepath.Join(dir, "out", "schema.yang")); got != schema {
		t.Errorf("re-inferring changed the schema:\n%s", got)
	}
}

func TestSchemaInferJSONFormatAndDryRun(t *testing.T) {
	dir := jsonSampleDir(t)
	r := run(t, dir, "schema", "infer", "--json", "--dry-run", "--format", "json", "--platform", "nxos", "--command-stem", "show interface brief", "--namespace-base", "urn:example:x", "--out", "s.yang", "many.json")
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	var out struct {
		DryRun        bool `json:"dry_run"`
		File          struct{ Content, Path string }
		KeyCandidates []struct {
			List   string   `json:"list"`
			Leaves []string `json:"leaves"`
		} `json:"key_candidates"`
		Module, Namespace string
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("%v: %s", err, r.stdout)
	}
	if !out.DryRun || out.Module != "nxos-show-interface-brief" || out.Namespace != "urn:example:x:nxos:show-interface-brief" || !strings.Contains(out.File.Content, "list ROW_interface") || len(out.KeyCandidates) != 1 {
		t.Errorf("%+v", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "s.yang")); err == nil {
		t.Error("--dry-run wrote the schema")
	}
}

// In a library, the namespace base is the platform's, matched by cleaned
// name as the module name is made; a platform the library lacks is refused.
func TestSchemaInferJSONLibraryNamespace(t *testing.T) {
	root := inferLibrary(t, "", "")
	writeTree(t, root, map[string]string{"../many.json": nxosMany})
	for _, plat := range []string{"Example OS", "example-os", "example os", "EXAMPLE OS"} {
		r := run(t, root, "schema", "infer", "--json", "--dry-run", "--platform", plat, "--command-stem", "show interface brief", "--out", "../s.yang", "../many.json")
		if r.code != 0 || !strings.Contains(r.stdout, "module example-os-show-interface-brief, namespace urn:example:os:example-os:show-interface-brief") {
			t.Errorf("--platform %q: %+v", plat, r)
		}
	}
	r := run(t, root, "schema", "infer", "--json", "--dry-run", "--platform", "Other OS", "--command-stem", "show interface brief", "--out", "../s.yang", "../many.json")
	if r.code != 2 || !strings.Contains(r.stderr, `no platform "Other OS"`) || !strings.Contains(r.stderr, "--namespace-base") {
		t.Fatalf("unknown platform: %+v", r)
	}
	r = run(t, root, "schema", "infer", "--json", "--dry-run", "--platform", "Other OS", "--namespace-base", "urn:x", "--command-stem", "show interface brief", "--out", "../s.yang", "../many.json")
	if r.code != 0 || !strings.Contains(r.stdout, "namespace urn:x:other-os:show-interface-brief") {
		t.Fatalf("--namespace-base: %+v", r)
	}
}

// A path that is an object in every sample is reported as a container.
func TestSchemaInferJSONSingleObjectPaths(t *testing.T) {
	dir := jsonSampleDir(t)
	r := run(t, dir, "schema", "infer", "--json", "--dry-run", "--platform", "nxos", "--command-stem", "c", "--out", "s.yang", "one.json")
	if r.code != 0 || !strings.Contains(r.stdout, "containers (an object in every sample, never an array;") || !strings.Contains(r.stdout, "  /nxos-c:c/TABLE_interface/ROW_interface\n") {
		t.Fatalf("%+v", r)
	}
	r = run(t, dir, "schema", "infer", "--json", "--dry-run", "--format", "json", "--platform", "nxos", "--command-stem", "c", "--out", "s.yang", "one.json", "many.json")
	var out struct {
		SingleObjectPaths []string `json:"single_object_paths"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || len(out.SingleObjectPaths) != 1 || out.SingleObjectPaths[0] != "/nxos-c:c/TABLE_interface" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestSchemaInferJSONRefuses(t *testing.T) {
	dir := jsonSampleDir(t)
	writeTree(t, dir, map[string]string{"big.json": `{"octets": 4294967296}`})
	r := run(t, dir, "schema", "infer", "--json", "--platform", "nxos", "--command-stem", "c", "--out", "s.yang", "big.json")
	if r.code != 1 || !strings.Contains(r.stderr, "/octets") || !strings.Contains(r.stderr, "past 32 bits") {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "s.yang")); err == nil {
		t.Error("a refused inference wrote a schema")
	}
	for _, args := range [][]string{
		{"--json", "--command-stem", "c", "--out", "s.yang", "many.json"},
		{"--json", "--platform", "p", "--out", "s.yang", "many.json"},
		{"--json", "--platform", "p", "--command-stem", "c", "many.json"},
		{"--json", "--platform", "p", "--command-stem", "c", "--out", "s.yang"},
		{"--json", "--platform", "p", "--command-stem", "c", "--out", "s.yang", "--revision", "2026-02-30", "many.json"},
		{"--json", "--platform", "p", "--command-stem", "c", "--out", "s.yang", "missing.json"},
		{"--platform", "p", "example/x/y"},
	} {
		if r := run(t, dir, append([]string{"schema", "infer"}, args...)...); r.code != 2 {
			t.Errorf("%v: %+v", args, r)
		}
	}
}
