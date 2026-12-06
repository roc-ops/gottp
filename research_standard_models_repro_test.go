package gottp

// Minimal repros for the gaps roc-ops/gottp#631 found, on invented
// modules. Each test logs what both YANG paths say; none fails, they
// record behaviour. See docs/research/standard-models.md.
//
//	go test -run Res631Repro -v .

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/yang"
)

var res631N int

func res631Seq() int { res631N++; return res631N }

func res631WriteDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if out := os.Getenv("RES631_OUT"); out != "" {
		// Keep the modules for the yangson oracle.
		dir = filepath.Join(out, "mods", strings.ReplaceAll(t.Name(), "/", "_"), fmt.Sprint(len(files), "-", res631Seq()))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// both runs doc through the yangson port (whole document) and the goyang
// validator (records at path, from the record list at top/list).
func res631Both(t *testing.T, files map[string]string, doc string, implement []string, path string, records []map[string]interface{}) {
	t.Helper()
	dir := res631WriteDir(t, files)
	lib, err := yang.MakeYangsonLibrary(res631FS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(implement) > 0 {
		lib = res631Implement(t, lib, implement)
	}
	res631Dump(t, fmt.Sprint(t.Name(), "-", res631Seq()), dir, lib, doc, "all")
	m, err := yang.LoadYangsonModel(res631FS{}, lib, dir)
	if err == nil {
		var inst *yang.YangsonInstance
		inst, err = m.Cook(res631JSON(t, doc))
		if err == nil {
			ct, _ := yang.ContentType("all")
			err = inst.Validate(yang.ScopeAll, ct)
		}
	}
	t.Logf("yangson port: %v", err)
	if path == "" {
		return
	}
	ms := yang.NewModuleSet()
	for name, body := range files {
		n, _ := yang.ExtractModuleName(body)
		_ = name
		if err := ms.AddModule(n, body); err != nil {
			t.Logf("goyang AddModule: %v", err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Logf("goyang ProcessAllModules: %v", err)
		return
	}
	res631Report(t, "goyang validator", yang.NewValidator(ms).Validate(records, path, "g"))
}

// G1: a module whose only top-level data node comes from "uses" is listed
// as import-only by MakeYangsonLibrary (TTP's _make_library), so its data
// is unknown. Every OpenConfig model is written this way.
func TestRes631ReproG1UsesOnlyTop(t *testing.T) {
	files := map[string]string{"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  grouping top { container top { leaf a { type string; } } }
  uses top;
}`}
	doc := `{"m:top": {"a": "x"}}`
	res631Both(t, files, doc, nil, "m:top", []map[string]interface{}{{"a": "x"}})
	t.Log("-- with m forced to implement:")
	res631Both(t, files, doc, []string{"m"}, "", nil)
}

const res631FakeOCExt = `module openconfig-extensions {
  yang-version 1; namespace "http://openconfig.net/yang/openconfig-ext"; prefix oc-ext;
  extension posix-pattern { argument pattern; }
}`

// G2: an oc-ext:posix-pattern on a type makes the yangson port refuse to
// check the leaf (yangson itself ignores the extension and checks the XSD
// pattern).
func TestRes631ReproG2PosixPattern(t *testing.T) {
	files := map[string]string{
		"openconfig-extensions.yang": res631FakeOCExt,
		"m.yang": `module m {
  yang-version 1; namespace "urn:example:m"; prefix m;
  import openconfig-extensions { prefix oc-ext; }
  container top { leaf mac { type string {
    pattern '[0-9a-f]{2}(:[0-9a-f]{2}){5}';
    oc-ext:posix-pattern '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$';
  } } }
}`}
	res631Both(t, files, `{"m:top": {"mac": "00:00:5e:00:53:01"}}`, nil, "m:top", []map[string]interface{}{{"mac": "00:00:5e:00:53:01"}})
	res631Both(t, files, `{"m:top": {"mac": "00-00-5e-00-53-01"}}`, nil, "m:top", []map[string]interface{}{{"mac": "00-00-5e-00-53-01"}})
}

// G3: a when comparing an identityref to a literal written with the
// importing module's prefix ('ift:eth'), as OpenConfig's augments do.
// The RFC 7951 value is "ids:eth" (module name), so yangson's string
// compare is false and the augmented node is "member-not-allowed".
func TestRes631ReproG3IdentityrefWhen(t *testing.T) {
	files := map[string]string{
		"ids.yang": `module ids {
  yang-version 1.1; namespace "urn:example:ids"; prefix ift;
  identity iftype; identity eth { base iftype; } identity lo { base iftype; }
}`,
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  import ids { prefix ift; }
  container top {
    leaf type { type identityref { base ift:iftype; } }
    container eth { when "../type = 'ift:eth'"; leaf speed { type uint32; } }
  }
}`}
	rec := func(ty string) []map[string]interface{} {
		return []map[string]interface{}{{"type": ty, "eth": map[string]interface{}{"speed": int64(10)}}}
	}
	t.Log("type = eth (when should be true):")
	res631Both(t, files, `{"m:top": {"type": "ids:eth", "eth": {"speed": 10}}}`, nil, "m:top", rec("ids:eth"))
	t.Log("type = lo (when should be false):")
	res631Both(t, files, `{"m:top": {"type": "ids:lo", "eth": {"speed": 10}}}`, nil, "m:top", rec("ids:lo"))
}

// G4/G5 (goyang validator): RFC 7951 encodings. 64-bit integers are JSON
// strings, and members from another module (augments) are
// module-qualified.
func TestRes631ReproG4G5RFC7951Encoding(t *testing.T) {
	files := map[string]string{
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  container top { list item { key name; leaf name { type string; } leaf octets { type uint64; } } }
}`,
		"a.yang": `module a {
  yang-version 1.1; namespace "urn:example:a"; prefix a;
  import m { prefix m; }
  augment "/m:top/m:item" { leaf extra { type uint8; } }
}`}
	doc := `{"m:top": {"item": [{"name": "x", "octets": "18446744073709551615", "a:extra": 300}]}}`
	res631Both(t, files, doc, nil, "m:top/item", []map[string]interface{}{{"name": "x", "octets": "18446744073709551615", "a:extra": int64(300)}})
}

// G6 (goyang validator): a when on an augment from another module is not
// enforced when the condition is false.
func TestRes631ReproG6AugmentWhen(t *testing.T) {
	files := map[string]string{
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  container top { list item { key name; leaf name { type string; } leaf kind { type string; } } }
}`,
		"a.yang": `module a {
  yang-version 1.1; namespace "urn:example:a"; prefix a;
  import m { prefix m; }
  augment "/m:top/m:item" { when "m:kind = 'eth'"; container eth { leaf speed { type uint32; } } }
}`}
	doc := `{"m:top": {"item": [{"name": "x", "kind": "lo", "a:eth": {"speed": 10}}]}}`
	res631Both(t, files, doc, nil, "m:top/item", []map[string]interface{}{{"name": "x", "kind": "lo", "eth": map[string]interface{}{"speed": int64(10)}}})
}

// G7 (goyang validator): leafref values are not checked against their
// targets (OpenConfig list keys are leafrefs to ../config/<key>).
func TestRes631ReproG7Leafref(t *testing.T) {
	files := map[string]string{"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  container top { list item { key name;
    leaf name { type leafref { path "../config/name"; } }
    container config { leaf name { type string; } }
  } }
}`}
	doc := `{"m:top": {"item": [{"name": "x", "config": {"name": "y"}}]}}`
	res631Both(t, files, doc, nil, "m:top/item", []map[string]interface{}{{"name": "x", "config": map[string]interface{}{"name": "y"}}})
}

// Deviations: an invented deviation module replacing a range and removing
// a node. Both paths load deviations; check they apply.
func TestRes631ReproDeviation(t *testing.T) {
	files := map[string]string{
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  container top { leaf mtu { type uint16; } leaf gone { type string; } }
}`,
		"m-dev.yang": `module m-dev {
  yang-version 1.1; namespace "urn:example:m-dev"; prefix md;
  import m { prefix m; }
  deviation "/m:top/m:mtu" { deviate replace { type uint16 { range "68..9216"; } } }
  deviation "/m:top/m:gone" { deviate not-supported; }
}`}
	t.Log("mtu 70 (in range), no gone:")
	res631Both(t, files, `{"m:top": {"mtu": 70}}`, []string{"m-dev"}, "m:top", []map[string]interface{}{{"mtu": int64(70)}})
	t.Log("mtu 20000 (deviated range):")
	res631Both(t, files, `{"m:top": {"mtu": 20000}}`, []string{"m-dev"}, "m:top", []map[string]interface{}{{"mtu": int64(20000)}})
	t.Log("gone present (not-supported):")
	res631Both(t, files, `{"m:top": {"mtu": 70, "gone": "x"}}`, []string{"m-dev"}, "m:top", []map[string]interface{}{{"mtu": int64(70), "gone": "x"}})
}

// Features: if-feature on both paths. The goyang validator takes
// YANGModules.Features; the yangson port takes the features the YANG
// library lists (MakeYangsonLibrary lists every feature a module defines).
func TestRes631ReproFeatures(t *testing.T) {
	body := `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  feature fancy;
  container top { leaf plain { type string; } leaf extra { if-feature fancy; type string; } }
}`
	res631Both(t, map[string]string{"m.yang": body}, `{"m:top": {"extra": "x"}}`, nil, "", nil)
	for _, feats := range [][]string{nil, {}, {"m:fancy"}} {
		ms := yang.NewModuleSet()
		if err := ms.AddModule("m", body); err != nil {
			t.Fatal(err)
		}
		if err := ms.ProcessAllModules(); err != nil {
			t.Fatal(err)
		}
		if feats != nil {
			ms.SetFeatures(feats)
		}
		res631Report(t, "goyang features="+strings.Join(feats, ",")+map[bool]string{true: "(nil)", false: ""}[feats == nil],
			yang.NewValidator(ms).Validate([]map[string]interface{}{{"extra": "x"}}, "m:top", "g"))
	}
}
