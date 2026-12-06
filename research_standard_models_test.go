package gottp

// Research harness for roc-ops/gottp#631: can gottp's YANG stack load real
// standard models (OpenConfig, IETF) and validate RFC 7951 JSON against
// them? Throwaway: lives only on research/standard-models.
//
// The upstream modules are not checked in. Fetch them (see
// docs/research/standard-models.md for the pinned commits) and point
// RES631_DIR at the folder holding oc-if/ and ietf-ip/. Without it every
// test skips.
//
//	RES631_DIR=/tmp/res631-upstream go test -run Res631 -v .

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/yang"
)

type res631FS struct{}

func (res631FS) ReadFile(p string) ([]byte, error)       { return os.ReadFile(p) }
func (res631FS) ReadDir(d string) ([]fs.DirEntry, error) { return os.ReadDir(d) }

func res631Dir(t *testing.T, sub string) string {
	t.Helper()
	root := os.Getenv("RES631_DIR")
	if root == "" {
		t.Skip("RES631_DIR not set")
	}
	return filepath.Join(root, sub)
}

func res631Files(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*.yang"))
	if err != nil || len(m) == 0 {
		t.Fatalf("no modules in %s: %v", dir, err)
	}
	sort.Strings(m)
	return m
}

// res631JSON decodes RFC 7951 text with numbers kept exact (int64 or
// float64, json.Number otherwise), like the yangson tests' pyJSON.
func res631JSON(t *testing.T, text string) interface{} {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return res631Numbers(v)
}

func res631Numbers(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			f, _ := x.Float64()
			return f
		}
		if i, err := x.Int64(); err == nil {
			return i
		}
		return x
	case map[string]interface{}:
		for k, e := range x {
			x[k] = res631Numbers(e)
		}
	case []interface{}:
		for i, e := range x {
			x[i] = res631Numbers(e)
		}
	}
	return v
}

// --- path 1: the goyang-based ModuleSet + Validator (yang= groups) ---

func res631ModuleSet(t *testing.T, dir string) *yang.ModuleSet {
	t.Helper()
	ms := yang.NewModuleSet()
	for _, f := range res631Files(t, dir) {
		content, err := yang.LoadModuleFromFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		name, err := yang.ExtractModuleName(content)
		if err != nil {
			t.Fatalf("module name of %s: %v", f, err)
		}
		if err := ms.AddModule(name, content); err != nil {
			t.Errorf("AddModule %s: %v", name, err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatalf("ProcessAllModules: %v", err)
	}
	return ms
}

func res631Report(t *testing.T, label string, r *yang.ValidationResult) {
	t.Helper()
	t.Logf("%s: valid=%v errors=%d warnings=%d", label, r.Valid, len(r.Errors), len(r.Warnings))
	for _, e := range r.Errors {
		t.Logf("  ERR  %s", e.Message)
	}
	for _, w := range r.Warnings {
		t.Logf("  WARN %s", w.Message)
	}
}

// res631Implement rewrites a YANG library so the named modules are
// implemented.
func res631Implement(t *testing.T, lib string, names []string) string {
	t.Helper()
	var v map[string]interface{}
	if err := json.Unmarshal([]byte(lib), &v); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	for _, m := range v["ietf-yang-library:modules-state"].(map[string]interface{})["module"].([]interface{}) {
		mm := m.(map[string]interface{})
		if want[mm["name"].(string)] {
			mm["conformance-type"] = "implement"
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// res631Dump writes the case for the yangson oracle
// (docs/research/res631_yangson_oracle.py) when RES631_OUT is set.
func res631Dump(t *testing.T, label, dir, lib, doc, ct string) {
	out := os.Getenv("RES631_OUT")
	if out == "" {
		return
	}
	b, _ := json.Marshal(map[string]string{"label": label, "dir": dir, "library": lib, "doc": doc, "ctype": ct})
	name := strings.NewReplacer("/", "_", "+", "_").Replace(label) + ".json"
	if err := os.WriteFile(filepath.Join(out, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// --- path 2: the yangson port (validate_yangson) ---

func res631Yangson(t *testing.T, dir, doc, label string) error {
	t.Helper()
	return res631YangsonCT(t, dir, doc, label, "all", nil)
}

// res631YangsonCT validates doc with content type ct ("all", "config",
// "nonconfig"). implement names modules to force to conformance-type
// "implement" in the generated YANG library (workaround for gap G1).
func res631YangsonCT(t *testing.T, dir, doc, label, ctName string, implement []string) error {
	t.Helper()
	lib, err := yang.MakeYangsonLibrary(res631FS{}, dir)
	if err != nil {
		t.Fatalf("MakeYangsonLibrary: %v", err)
	}
	if len(implement) > 0 {
		lib = res631Implement(t, lib, implement)
	}
	res631Dump(t, label, dir, lib, doc, ctName)
	m, err := yang.LoadYangsonModel(res631FS{}, lib, dir)
	if err != nil {
		t.Logf("%s: LoadYangsonModel: %v", label, err)
		return err
	}
	inst, err := m.Cook(res631JSON(t, doc))
	if err == nil {
		ct, _ := yang.ContentType(ctName)
		err = inst.Validate(yang.ScopeAll, ct)
	}
	t.Logf("%s: %v", label, err)
	return err
}

// ---------------------------------------------------------------------------
// Documents. Invented data; documentation-range addresses and the IANA
// documentation MAC block 00:00:5e:00:53:xx.

const res631OCDoc = `{
  "openconfig-interfaces:interfaces": {
    "interface": [
      {
        "name": "Ethernet1",
        "config": {
          "name": "Ethernet1",
          "type": "iana-if-type:ethernetCsmacd",
          "mtu": 1500,
          "description": "uplink to lab-core",
          "enabled": true
        },
        "state": {
          "name": "Ethernet1",
          "type": "iana-if-type:ethernetCsmacd",
          "mtu": 1500,
          "enabled": true,
          "ifindex": 1,
          "admin-status": "UP",
          "oper-status": "UP",
          "last-change": "1764547200000000000",
          "counters": {
            "in-octets": "123456789012",
            "in-pkts": "1000",
            "in-errors": "0",
            "out-octets": "987654321"
          }
        },
        "openconfig-if-ethernet:ethernet": {
          "config": {
            "mac-address": "00:00:5e:00:53:01",
            "auto-negotiate": false,
            "port-speed": "openconfig-if-ethernet:SPEED_10GB"
          },
          "state": {
            "mac-address": "00:00:5e:00:53:01",
            "port-speed": "openconfig-if-ethernet:SPEED_10GB",
            "counters": { "in-crc-errors": "0" }
          }
        },
        "subinterfaces": {
          "subinterface": [
            { "index": 0, "config": { "index": 0 },
              "state": { "index": 0, "admin-status": "UP", "oper-status": "UP" } }
          ]
        }
      },
      {
        "name": "Ethernet2",
        "config": { "name": "Ethernet2", "type": "iana-if-type:softwareLoopback" },
        "state": {
          "name": "Ethernet2",
          "type": "iana-if-type:softwareLoopback",
          "admin-status": "DOWN",
          "oper-status": "DOWN"
        }
      }
    ]
  }
}`

const res631IETFDoc = `{
  "ietf-interfaces:interfaces": {
    "interface": [
      {
        "name": "eth0",
        "description": "lab uplink",
        "type": "iana-if-type:ethernetCsmacd",
        "enabled": true,
        "admin-status": "up",
        "oper-status": "up",
        "if-index": 1,
        "phys-address": "00:00:5e:00:53:01",
        "speed": "10000000000",
        "statistics": {
          "discontinuity-time": "2026-12-01T00:00:00Z",
          "in-octets": "123456789012",
          "out-octets": "987654321"
        },
        "ietf-ip:ipv4": {
          "enabled": true,
          "mtu": 1500,
          "address": [ { "ip": "192.0.2.1", "prefix-length": 24, "origin": "static" } ]
        },
        "ietf-ip:ipv6": {
          "address": [ { "ip": "2001:db8::1", "prefix-length": 64, "origin": "static", "status": "preferred" } ]
        }
      }
    ]
  }
}`

// res631Mutate applies edit to a fresh decode of doc and re-encodes it.
func res631Mutate(t *testing.T, doc string, edit func(root map[string]interface{})) string {
	t.Helper()
	var v map[string]interface{}
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	edit(v)
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func res631OCIf0(root map[string]interface{}) map[string]interface{} {
	return root["openconfig-interfaces:interfaces"].(map[string]interface{})["interface"].([]interface{})[0].(map[string]interface{})
}

func res631IETFIf0(root map[string]interface{}) map[string]interface{} {
	return root["ietf-interfaces:interfaces"].(map[string]interface{})["interface"].([]interface{})[0].(map[string]interface{})
}

type res631Case struct {
	name string
	doc  string
	want string // "valid", or a substring of the expected error
}

func res631OCCases(t *testing.T) []res631Case {
	m := func(f func(i map[string]interface{})) string {
		return res631Mutate(t, res631OCDoc, func(r map[string]interface{}) { f(res631OCIf0(r)) })
	}
	return []res631Case{
		{"good", res631OCDoc, "valid"},
		{"mtu-out-of-range", m(func(i map[string]interface{}) { i["config"].(map[string]interface{})["mtu"] = 70000 }), "mtu"},
		{"bad-mac-pattern", m(func(i map[string]interface{}) {
			i["openconfig-if-ethernet:ethernet"].(map[string]interface{})["config"].(map[string]interface{})["mac-address"] = "00-00-5e-00-53-01"
		}), "mac-address"},
		{"counter64-as-number", m(func(i map[string]interface{}) {
			i["state"].(map[string]interface{})["counters"].(map[string]interface{})["in-octets"] = 5
		}), "in-octets"},
		{"unknown-identity", m(func(i map[string]interface{}) {
			i["openconfig-if-ethernet:ethernet"].(map[string]interface{})["config"].(map[string]interface{})["port-speed"] = "openconfig-if-ethernet:SPEED_7GB"
		}), "port-speed"},
		{"identity-wrong-base", m(func(i map[string]interface{}) {
			i["openconfig-if-ethernet:ethernet"].(map[string]interface{})["config"].(map[string]interface{})["port-speed"] = "iana-if-type:ethernetCsmacd"
		}), "port-speed"},
		{"augment-unqualified", m(func(i map[string]interface{}) {
			i["ethernet"] = i["openconfig-if-ethernet:ethernet"]
			delete(i, "openconfig-if-ethernet:ethernet")
		}), "ethernet"},
		{"augment-when-false", m(func(i map[string]interface{}) {
			i["config"].(map[string]interface{})["type"] = "iana-if-type:softwareLoopback"
			i["state"].(map[string]interface{})["type"] = "iana-if-type:softwareLoopback"
		}), "ethernet"},
		{"missing-list-key", m(func(i map[string]interface{}) { delete(i, "name") }), "name"},
		{"duplicate-key", res631Mutate(t, res631OCDoc, func(r map[string]interface{}) {
			l := r["openconfig-interfaces:interfaces"].(map[string]interface{})["interface"].([]interface{})
			l[1].(map[string]interface{})["name"] = "Ethernet1"
			l[1].(map[string]interface{})["config"].(map[string]interface{})["name"] = "Ethernet1"
		}), "Ethernet1"},
		{"leafref-key-mismatch", m(func(i map[string]interface{}) { i["name"] = "Ethernet9" }), "name"},
		{"unknown-member", m(func(i map[string]interface{}) { i["config"].(map[string]interface{})["colour"] = "blue" }), "colour"},
		// The same probes with the ethernet augment removed, so they are not
		// masked by the augment's when (gap G3).
		{"noeth-good", m(func(i map[string]interface{}) { delete(i, "openconfig-if-ethernet:ethernet") }), "valid"},
		{"noeth-leafref-key-mismatch", m(func(i map[string]interface{}) {
			delete(i, "openconfig-if-ethernet:ethernet")
			i["name"] = "Ethernet9"
		}), "Ethernet9"},
		{"noeth-type-unknown-identity", m(func(i map[string]interface{}) {
			delete(i, "openconfig-if-ethernet:ethernet")
			i["config"].(map[string]interface{})["type"] = "iana-if-type:noSuchType"
		}), "type"},
		{"noeth-enum-bad", m(func(i map[string]interface{}) {
			delete(i, "openconfig-if-ethernet:ethernet")
			i["state"].(map[string]interface{})["oper-status"] = "up"
		}), "oper-status"},
	}
}

func res631IETFCases(t *testing.T) []res631Case {
	m := func(f func(i map[string]interface{})) string {
		return res631Mutate(t, res631IETFDoc, func(r map[string]interface{}) { f(res631IETFIf0(r)) })
	}
	v4addr := func(i map[string]interface{}) map[string]interface{} {
		return i["ietf-ip:ipv4"].(map[string]interface{})["address"].([]interface{})[0].(map[string]interface{})
	}
	return []res631Case{
		{"good", res631IETFDoc, "valid"},
		{"bad-ipv4", m(func(i map[string]interface{}) { v4addr(i)["ip"] = "192.0.2.300" }), "ip"},
		{"prefix-out-of-range", m(func(i map[string]interface{}) { v4addr(i)["prefix-length"] = 33 }), "prefix-length"},
		{"ipv6-zone-ok", m(func(i map[string]interface{}) {
			i["ietf-ip:ipv6"].(map[string]interface{})["address"].([]interface{})[0].(map[string]interface{})["ip"] = "2001:db8::2"
		}), "valid"},
		{"bad-enum", m(func(i map[string]interface{}) { i["oper-status"] = "sideways" }), "oper-status"},
		{"bad-date-and-time", m(func(i map[string]interface{}) {
			i["statistics"].(map[string]interface{})["discontinuity-time"] = "yesterday"
		}), "discontinuity-time"},
		{"missing-mandatory-discontinuity", m(func(i map[string]interface{}) {
			delete(i["statistics"].(map[string]interface{}), "discontinuity-time")
		}), "discontinuity-time"},
		{"augment-unqualified", m(func(i map[string]interface{}) { i["ipv4"] = i["ietf-ip:ipv4"]; delete(i, "ietf-ip:ipv4") }), "ipv4"},
		{"type-not-identity", m(func(i map[string]interface{}) { i["type"] = "ethernet" }), "type"},
	}
}

func res631Verdict(err error, want string) string {
	got := "valid"
	if err != nil {
		got = err.Error()
	}
	switch {
	case want == "valid" && err == nil, want != "valid" && err != nil && strings.Contains(got, want):
		return "OK"
	default:
		return "MISMATCH"
	}
}

func TestRes631YangsonOpenConfig(t *testing.T) {
	dir := res631Dir(t, "oc-if")
	for _, c := range res631OCCases(t) {
		err := res631Yangson(t, dir, c.doc, "oc/"+c.name)
		t.Logf("  -> %s (want %q)", res631Verdict(err, c.want), c.want)
	}
}

// With G1 worked around (openconfig-interfaces forced to "implement").
// RES631_OC_SUB picks the module folder (default oc-if; oc-if-noposix has
// the oc-ext:posix-pattern statements stripped, the G2 workaround).
func TestRes631YangsonOpenConfigImplemented(t *testing.T) {
	sub := os.Getenv("RES631_OC_SUB")
	if sub == "" {
		sub = "oc-if"
	}
	dir := res631Dir(t, sub)
	for _, c := range res631OCCases(t) {
		err := res631YangsonCT(t, dir, c.doc, "oc+impl/"+c.name, "all", []string{"openconfig-interfaces"})
		t.Logf("  -> %s (want %q)", res631Verdict(err, c.want), c.want)
	}
}

func TestRes631YangsonIETF(t *testing.T) {
	dir := res631Dir(t, "ietf-ip")
	for _, c := range res631IETFCases(t) {
		err := res631Yangson(t, dir, c.doc, "ietf/"+c.name)
		t.Logf("  -> %s (want %q)", res631Verdict(err, c.want), c.want)
	}
}

// The goyang path validates the records of a yang= group at a schema path.
// Feed it the list entries the way a group's results would arrive.
//
// ttpShape rewrites each record the way a TTP group would produce it:
// member names without module prefixes and 64-bit numbers as JSON
// numbers, not RFC 7951 strings. It isolates the encoding gaps (G4, G5)
// from the rest.
func res631GoyangCases(t *testing.T, ms *yang.ModuleSet, cases []res631Case, top, path string, ttpShape bool) {
	v := yang.NewValidator(ms)
	for _, c := range cases {
		var root map[string]interface{}
		root = res631JSON(t, c.doc).(map[string]interface{})
		var data []map[string]interface{}
		for _, e := range root[top].(map[string]interface{})["interface"].([]interface{}) {
			if ttpShape {
				e = res631TTPShape(e)
			}
			data = append(data, e.(map[string]interface{}))
		}
		r := v.Validate(data, path, "g")
		res631Report(t, c.name, r)
		var err error
		if !r.Valid {
			msgs := []string{}
			for _, e := range r.Errors {
				msgs = append(msgs, e.Message)
			}
			err = &res631Err{strings.Join(msgs, "; ")}
		}
		t.Logf("  -> %s (want %q)", res631Verdict(err, c.want), c.want)
	}
}

// res631TTPShape strips "module:" from member names and turns all-digit
// strings into numbers (in these documents only the 64-bit leaves are
// all-digit strings).
func res631TTPShape(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := map[string]interface{}{}
		for k, e := range x {
			if i := strings.Index(k, ":"); i >= 0 {
				k = k[i+1:]
			}
			out[k] = res631TTPShape(e)
		}
		return out
	case []interface{}:
		for i, e := range x {
			x[i] = res631TTPShape(e)
		}
		return x
	case string:
		if x != "" && strings.Trim(x, "0123456789") == "" {
			var n json.Number = json.Number(x)
			if i, err := n.Int64(); err == nil {
				return i
			}
		}
	}
	return v
}

type res631Err struct{ s string }

func (e *res631Err) Error() string { return e.s }

func TestRes631GoyangOpenConfig(t *testing.T) {
	ms := res631ModuleSet(t, res631Dir(t, "oc-if"))
	t.Logf("modules: %v", ms.ListModules())
	res631GoyangCases(t, ms, res631OCCases(t), "openconfig-interfaces:interfaces", "openconfig-interfaces:interfaces/interface", os.Getenv("RES631_TTP_SHAPE") != "")
}

func TestRes631GoyangIETF(t *testing.T) {
	ms := res631ModuleSet(t, res631Dir(t, "ietf-ip"))
	t.Logf("modules: %v", ms.ListModules())
	res631GoyangCases(t, ms, res631IETFCases(t), "ietf-interfaces:interfaces", "ietf-interfaces:interfaces/interface", os.Getenv("RES631_TTP_SHAPE") != "")
}

func TestRes631LibraryDump(t *testing.T) {
	dir := res631Dir(t, "oc-if")
	lib, err := yang.MakeYangsonLibrary(res631FS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(lib)
}

// --- path 1 end to end: a template's yang= group via ParseWithValidation ---

const res631Template = `<group name="interface*" yang="openconfig-interfaces:interfaces/interface">
interface {{ name }}
<group name="config">
 type {{ type | _start_ }}
 mtu {{ mtu | to_int }}
 description {{ description | ORPHRASE }}
</group>
<group name="state">
 status {{ admin-status | _start_ }}/{{ oper-status }}
<group name="counters">
 input {{ in-octets | to_int }} bytes, {{ in-pkts | to_int }} packets
</group>
</group>
<group name="ethernet">
<group name="config">
 hardware address {{ mac-address | _start_ }}
</group>
</group>
</group>`

func TestRes631ParseWithValidationOpenConfig(t *testing.T) {
	dir := res631Dir(t, "oc-if")
	ct, err := CompileTemplate(res631Template)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, input string }{
		{"good", "interface Ethernet1\n type iana-if-type:ethernetCsmacd\n mtu 1500\n description uplink to lab-core\n status UP/UP\n input 123456789012 bytes, 1000 packets\n hardware address 00:00:5e:00:53:01\n"},
		{"bad-mtu", "interface Ethernet1\n type iana-if-type:ethernetCsmacd\n mtu 70000\n"},
		{"bad-mac", "interface Ethernet1\n type iana-if-type:ethernetCsmacd\n hardware address 00-00-5e-00-53-01\n"},
		{"bad-type", "interface Ethernet1\n type ethernetCsmacd\n"},
		{"loopback-with-ethernet", "interface Loopback0\n type iana-if-type:softwareLoopback\n hardware address 00:00:5e:00:53:02\n"},
	} {
		res, err := ct.ParseWithValidation(Inputs{"_root_template_": c.input}, nil,
			&ParseOptions{YANGModules: &YANGModules{Files: res631Files(t, dir)}})
		if err != nil {
			t.Logf("%s: ParseWithValidation: %v", c.name, err)
			continue
		}
		b, _ := json.Marshal(res.Data)
		t.Logf("%s: results %s", c.name, b)
		for g, vr := range res.ValidationResults {
			res631Report(t, c.name+" ["+g+"]", vr)
		}
	}
}

// Load-only stress: every module of OpenConfig's release/models tree (plus
// the IETF modules it imports) on both paths, and the noeth document
// against the yangson model with everything implemented.
func TestRes631LoadAllOpenConfig(t *testing.T) {
	dir := res631Dir(t, "oc-all")
	files := res631Files(t, dir)
	t.Logf("%d files", len(files))
	ms := yang.NewModuleSet()
	added := 0
	for _, f := range files {
		content, err := yang.LoadModuleFromFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name, err := yang.ExtractModuleName(content)
		if err != nil {
			t.Logf("name %s: %v", f, err)
			continue
		}
		if err := ms.AddModule(name, content); err != nil {
			t.Logf("AddModule %s: %v", name, err)
			continue
		}
		added++
	}
	err := ms.ProcessAllModules()
	t.Logf("goyang: added %d, ProcessAllModules: %v", added, err)

	lib, err := yang.MakeYangsonLibrary(res631FS{}, dir)
	if err != nil {
		t.Fatalf("MakeYangsonLibrary: %v", err)
	}
	var v map[string]interface{}
	_ = json.Unmarshal([]byte(lib), &v)
	var names []string
	for _, m := range v["ietf-yang-library:modules-state"].(map[string]interface{})["module"].([]interface{}) {
		names = append(names, m.(map[string]interface{})["name"].(string))
	}
	for _, impl := range [][]string{nil, names} {
		l := lib
		if impl != nil {
			l = res631Implement(t, lib, impl)
		}
		_, err = yang.LoadYangsonModel(res631FS{}, l, dir)
		t.Logf("yangson port (force-implement all=%v): LoadYangsonModel: %v", impl != nil, err)
	}
}

// Config/state split on the yangson path: content type "config" rejects
// state members; "nonconfig" accepts them. G1 worked around, ethernet
// augment removed (G3).
func TestRes631YangsonContentTypes(t *testing.T) {
	dir := res631Dir(t, "oc-if")
	full := res631Mutate(t, res631OCDoc, func(r map[string]interface{}) { delete(res631OCIf0(r), "openconfig-if-ethernet:ethernet") })
	cfgOnly := res631Mutate(t, full, func(r map[string]interface{}) {
		for _, e := range r["openconfig-interfaces:interfaces"].(map[string]interface{})["interface"].([]interface{}) {
			i := e.(map[string]interface{})
			delete(i, "state")
			delete(i, "subinterfaces")
		}
	})
	impl := []string{"openconfig-interfaces"}
	for _, c := range []struct{ label, doc, ct string }{
		{"full/all", full, "all"},
		{"full/config", full, "config"},
		{"full/nonconfig", full, "nonconfig"},
		{"config-only/config", cfgOnly, "config"},
		{"config-only/all", cfgOnly, "all"},
	} {
		res631YangsonCT(t, dir, c.doc, "ct/"+c.label, c.ct, impl)
	}
}
