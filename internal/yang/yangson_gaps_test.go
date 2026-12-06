package yang

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The gaps #631 found in validate_yangson's port and the yang= validator
// (#634): G1 (a module whose data comes from a top-level uses), G2
// (oc-ext:posix-pattern), G3 (an identityref compared with a prefixed
// literal) and G8 (deviations). The repros are on invented modules.

// gapDir writes files into a new directory.
func gapDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// gapValidate validates doc against the model of dir, with the library
// MakeYangsonLibraryWith makes: "valid", or the error.
func gapValidate(t *testing.T, dir, doc string, opts YangsonOptions) string {
	t.Helper()
	lib, err := MakeYangsonLibraryWith(osFS{}, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadYangsonModelWith(osFS{}, lib, dir, opts)
	if err != nil {
		return err.Error()
	}
	got, _ := ysRun(t, m, ysTestCase{data: doc})
	return got
}

// conformance is the conformance-type the library gives each module.
func conformance(t *testing.T, lib string) map[string]string {
	t.Helper()
	var l struct {
		MS struct {
			Module []struct {
				Name string `json:"name"`
				CT   string `json:"conformance-type"`
			} `json:"module"`
		} `json:"ietf-yang-library:modules-state"`
	}
	if err := json.Unmarshal([]byte(lib), &l); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range l.MS.Module {
		out[m.Name] = m.CT
	}
	return out
}

var rfc7950 = YangsonOptions{RFC7950: true}

// G1: TTP's _make_library lists a module whose only top-level data comes
// from uses import-only; with RFC7950 it is implemented.
func TestYangsonGapG1UsesOnlyTop(t *testing.T) {
	dir := gapDir(t, map[string]string{
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  grouping top { container top { leaf a { type string; } } }
  uses top;
}`,
		"t.yang": `module t {
  yang-version 1.1; namespace "urn:example:t"; prefix t;
  grouping g { leaf x { type string; } }
}`,
		// A module whose data is all in a submodule, and a submodule
		// without data (OpenConfig's BGP and others are written so).
		"s.yang": `module s {
  yang-version 1.1; namespace "urn:example:s"; prefix s;
  include s-data; include s-groupings;
}`,
		"s-data.yang": `submodule s-data {
  yang-version 1.1; belongs-to s { prefix s; }
  include s-groupings;
  uses s-top;
}`,
		"s-groupings.yang": `submodule s-groupings {
  yang-version 1.1; belongs-to s { prefix s; }
  grouping s-top { container stop { leaf b { type string; } } }
}`,
	})
	ttp, err := MakeYangsonLibrary(osFS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := conformance(t, ttp); got["m"] != "import" || got["t"] != "import" || got["s"] != "import" {
		t.Errorf("TTP's library: %v, want m, s and t import-only (TTP's _make_library)", got)
	}
	if got := gapValidate(t, dir, `{"m:top": {"a": "x"}}`, YangsonOptions{}); got != "yangson.exceptions.RawMemberError: /m:top" {
		t.Errorf("TTP's library: %s", got)
	}
	std, err := MakeYangsonLibraryWith(osFS{}, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	if got := conformance(t, std); got["m"] != "implement" || got["t"] != "import" || got["s"] != "implement" {
		t.Errorf("RFC 7950 library: %v, want m and s implemented, t import-only", got)
	}
	for _, c := range []struct{ doc, want string }{
		{`{"m:top": {"a": "x"}}`, "valid"},
		{`{"s:stop": {"b": "x"}}`, "valid"},
		{`{"m:top": {"zz": "x"}}`, "yangson.exceptions.RawMemberError: /m:top/zz"},
	} {
		if got := gapValidate(t, dir, c.doc, rfc7950); got != c.want {
			t.Errorf("RFC 7950 %s: got %s, want %s", c.doc, got, c.want)
		}
	}
}

// G3: a when comparing an identityref with a literal written with the
// importing module's prefix ('ift:eth'), as OpenConfig's augments do.
// yangson compares strings, so the when is never true; with RFC7950 the
// identities are compared.
func TestYangsonGapG3IdentityrefWhen(t *testing.T) {
	dir := gapDir(t, map[string]string{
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
    container noeth { when "../type != 'ift:eth'"; leaf x { type string; } }
    container named { when "../type = 'ids:eth'"; leaf x { type string; } }
  }
}`,
	})
	eth := `{"m:top": {"type": "ids:eth", "eth": {"speed": 10}}}`
	lo := `{"m:top": {"type": "ids:lo", "eth": {"speed": 10}}}`
	// yangson's verdicts (validate_yangson keeps them).
	for _, c := range []struct{ doc, want string }{
		{eth, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
		{lo, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
	} {
		if got := gapValidate(t, dir, c.doc, YangsonOptions{}); got != c.want {
			t.Errorf("yangson %s: got %s, want %s", c.doc, got, c.want)
		}
	}
	for _, c := range []struct{ doc, want string }{
		{eth, "valid"},
		{lo, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
		{`{"m:top": {"type": "ids:lo", "noeth": {"x": "a"}}}`, "valid"},
		{`{"m:top": {"type": "ids:eth", "noeth": {"x": "a"}}}`, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: noeth"},
		// 'ids:eth' names no declared prefix: the strings are compared,
		// as before, and the RFC 7951 value matches.
		{`{"m:top": {"type": "ids:eth", "named": {"x": "a"}}}`, "valid"},
	} {
		if got := gapValidate(t, dir, c.doc, rfc7950); got != c.want {
			t.Errorf("RFC 7950 %s: got %s, want %s", c.doc, got, c.want)
		}
	}
}

// G3 over a record (a yang= group, gate 2): the when is decided.
func TestValidatorIdentityrefWhen(t *testing.T) {
	ms := NewModuleSet()
	for name, body := range map[string]string{
		"ids": `module ids {
  yang-version 1.1; namespace "urn:example:ids"; prefix ift;
  identity iftype; identity eth { base iftype; } identity lo { base iftype; }
}`,
		"m": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  import ids { prefix ift; }
  container top {
    leaf type { type identityref { base ift:iftype; } }
    container eth { when "../type = 'ift:eth'"; leaf speed { type uint32; } }
  }
}`,
	} {
		if err := ms.AddModule(name, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	rec := func(ty string) []map[string]interface{} {
		return []map[string]interface{}{{"type": ty, "eth": map[string]interface{}{"speed": int64(10)}}}
	}
	for _, c := range []struct {
		ty   string
		fail bool
	}{{"ids:eth", false}, {"ids:lo", true}} {
		res := NewValidator(ms).Validate(rec(c.ty), "m:top", "g")
		var msgs []string
		for _, e := range append(res.Errors, res.Warnings...) {
			msgs = append(msgs, e.Error())
		}
		failed := false
		for _, m := range msgs {
			if strings.Contains(m, "eth") {
				failed = true
			}
		}
		if failed != c.fail {
			t.Errorf("type %s: errors %q, want a when failure: %v", c.ty, msgs, c.fail)
		}
	}
}

// G2: an oc-ext:posix-pattern is an extension, which yangson ignores: the
// XSD pattern is checked. (testdata/yangson-review/p1 has the oracle's
// cases.)
func TestYangsonGapG2PosixPattern(t *testing.T) {
	dir := filepath.Join("testdata", "yangson-review", "p1")
	m := reviewModel(t, dir)
	for _, c := range []struct{ doc, want string }{
		{`{"p:top": {"mac": "00:00:5e:00:53:01"}}`, "valid"},
		{`{"p:top": {"mac": "00-00-5e-00-53-01"}}`, "yangson.exceptions.YangTypeError: {/p:top/mac} invalid-type: pattern '[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}': 00-00-5e-00-53-01"},
	} {
		got, _ := ysRun(t, m, ysTestCase{data: c.doc})
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.doc, got, c.want)
		}
	}
}

const gapDevBase = `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  container top {
    leaf mtu { type uint16; }
    leaf gone { type string; }
    leaf st { type string; config false; }
    leaf-list ll { type string; default "a"; }
    container chk { must "n > 0"; leaf n { type int32; } }
    list l { key k; leaf k { type string; } leaf v { type string; } }
  }
}`

// gapDevLib implements m and m-dev.
const gapDevLib = `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [
  {"name": "m", "revision": "", "namespace": "urn:example:m", "conformance-type": "implement"},
  {"name": "m-dev", "revision": "", "namespace": "urn:example:m-dev", "conformance-type": "implement"}]}}`

func gapDevModel(t *testing.T, deviations, library string) (*YangsonModel, error) {
	t.Helper()
	dir := gapDir(t, map[string]string{"m.yang": gapDevBase, "m-dev.yang": `module m-dev {
  yang-version 1.1; namespace "urn:example:m-dev"; prefix md;
  import m { prefix m; }
` + deviations + `
}`})
	if library == "" {
		library = gapDevLib
	}
	return LoadYangsonModel(osFS{}, library, dir)
}

// G8: the repro of #631 (a replaced range and a not-supported node); the
// cases of testdata/yangson-review/d1 check the rest against yangson.
func TestYangsonGapG8Deviation(t *testing.T) {
	m, err := gapDevModel(t, `deviation "/m:top/m:mtu" { deviate replace { type uint16 { range "68..9216"; } } }
  deviation "/m:top/m:gone" { deviate not-supported; }`, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ doc, want string }{
		{`{"m:top": {"mtu": 70}}`, "valid"},
		{`{"m:top": {"mtu": 20000}}`, "yangson.exceptions.YangTypeError: {/m:top/mtu} invalid-type: not in range"},
		{`{"m:top": {"mtu": 70, "gone": "x"}}`, "yangson.exceptions.RawMemberError: /m:top/gone"},
	} {
		if got, _ := ysRun(t, m, ysTestCase{data: c.doc}); got != c.want {
			t.Errorf("%s: got %s, want %s", c.doc, got, c.want)
		}
	}
	// The library MakeYangsonLibraryWith makes with RFC7950 implements a
	// module that only deviates.
	dir := gapDir(t, map[string]string{"m.yang": gapDevBase, "m-dev.yang": `module m-dev {
  yang-version 1.1; namespace "urn:example:m-dev"; prefix md;
  import m { prefix m; }
  deviation "/m:top/m:gone" { deviate not-supported; }
}`})
	if got := gapValidate(t, dir, `{"m:top": {"gone": "x"}}`, rfc7950); got != "yangson.exceptions.RawMemberError: /m:top/gone" {
		t.Errorf("RFC 7950 library: %s", got)
	}
	// TTP's library lists it import-only, and yangson ignores an
	// import-only module's deviations, which goyang applies: refused.
	if got := gapValidate(t, dir, `{"m:top": {"gone": "x"}}`, YangsonOptions{}); !strings.Contains(got, "module m-dev has a deviation statement, but the YANG library lists it import-only") {
		t.Errorf("TTP's library: %s", got)
	}
}

// G8: the deviations gottp can't apply exactly are refused, never
// ignored.
func TestYangsonGapG8DeviationRefused(t *testing.T) {
	for _, c := range []struct{ name, dev, want string }{
		{"config true on a config false node", `deviation "/m:top/m:st" { deviate replace { config true; } }`, "yangson leaves a config false node nonconfig"},
		{"replace a must", `deviation "/m:top/m:chk" { deviate replace { must "m:n > 1"; } }`, "a must can only be added or deleted"},
		{"delete a must yangson doesn't match", `deviation "/m:top/m:chk" { deviate delete { must "n > 0"; } }`, "so it doesn't delete the must"},
		{"delete a must that isn't there", `deviation "/m:top/m:chk" { deviate delete { must "m:n > 5"; } }`, "the node has no must"},
		{"add a must with an unprefixed name", `deviation "/m:top/m:chk" { deviate add { must "n < 5"; } }`, "a name without a prefix"},
		{"unique", `deviation "/m:top/m:l" { deviate add { unique "m:v"; } }`, "doesn't apply a deviated unique"},
		{"type to an enumeration", `deviation "/m:top/m:mtu" { deviate replace { type enumeration { enum a; } } }`, "is or holds a enumeration"},
		{"add a type", `deviation "/m:top/m:mtu" { deviate add { type string; } }`, "deviate add type"},
		{"delete a mandatory the node hasn't", `deviation "/m:top/m:mtu" { deviate delete { mandatory true; } }`, "the node's mandatory is not 'true'"},
		{"mandatory on a container", `deviation "/m:top/m:chk" { deviate add { mandatory true; } }`, "the node has no such property"},
		{"replace a leaf-list's defaults with two", `deviation "/m:top/m:ll" { deviate replace { default "b"; default "c"; } }`, "default: already set"}, // goyang refuses it
		{"relative target", `deviation "m:top/m:mtu" { deviate not-supported; }`, "cannot find target node to deviate"},                                  // goyang refuses it
	} {
		_, err := gapDevModel(t, c.dev, "")
		var ue *UnsupportedError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an UnsupportedError with %q", c.name, err, c.want)
		}
	}
	// A submodule's deviation.
	dir := gapDir(t, map[string]string{
		"m.yang":  `module m { yang-version 1.1; namespace "urn:m"; prefix m; include ms; container top { leaf gone { type string; } } }`,
		"ms.yang": `submodule ms { yang-version 1.1; belongs-to m { prefix m; } deviation "/m:top/m:gone" { deviate not-supported; } }`,
	})
	lib := `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "m", "revision": "", "namespace": "urn:m", "conformance-type": "implement", "submodule": [{"name": "ms", "revision": ""}]}]}}`
	if _, err := LoadYangsonModel(osFS{}, lib, dir); err == nil || !strings.Contains(err.Error(), "submodule ms has a deviation statement") {
		t.Errorf("submodule deviation: %v", err)
	}
}
