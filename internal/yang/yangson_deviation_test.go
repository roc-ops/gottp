package yang

// Deviations in validate_yangson's port (#631 G8). The repros are on
// invented modules.

import (
	"errors"
	"strings"
	"testing"
)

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

// #631 G8: the repro (a replaced range and a not-supported node); the
// cases of testdata/yangson-review/d1 check the rest against yangson.
func TestYangsonDeviation(t *testing.T) {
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

// #631 G8: the deviations gottp can't apply exactly are refused, never
// ignored.
func TestYangsonDeviationRefused(t *testing.T) {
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
