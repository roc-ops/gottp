package yang

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestOpenConfigInterfaces validates RFC 7951 documents against the real
// openconfig-interfaces and openconfig-if-ethernet models, with their
// imports, on validate_yangson's port with YangsonOptions.RFC7950 (#634).
// The modules aren't checked in: point GOTTP_OPENCONFIG_DIR at a checkout
// of github.com/openconfig/public at commit
// 53327083bc4248f6c1ce0b93865ce7a233179788 (its release/models and
// third_party/ietf folders are read). Without it the test skips.
//
//	git -C /tmp/oc init -q && git -C /tmp/oc fetch -q --depth 1 \
//	  https://github.com/openconfig/public 53327083bc4248f6c1ce0b93865ce7a233179788 && \
//	  git -C /tmp/oc checkout -q FETCH_HEAD
//	GOTTP_OPENCONFIG_DIR=/tmp/oc go test -run OpenConfig ./internal/yang
func TestOpenConfigInterfaces(t *testing.T) {
	root := os.Getenv("GOTTP_OPENCONFIG_DIR")
	if root == "" {
		t.Skip("GOTTP_OPENCONFIG_DIR not set")
	}
	dir := openConfigDir(t, root, "openconfig-interfaces", "openconfig-if-ethernet")
	lib, err := MakeYangsonLibraryWith(osFS{}, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadYangsonModelWith(osFS{}, lib, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(f func(eth, lo map[string]interface{})) string {
		var v map[string]interface{}
		if err := json.Unmarshal([]byte(ocDoc), &v); err != nil {
			t.Fatal(err)
		}
		ifs := v["openconfig-interfaces:interfaces"].(map[string]interface{})["interface"].([]interface{})
		f(ifs[0].(map[string]interface{}), ifs[1].(map[string]interface{}))
		b, _ := json.Marshal(v)
		return string(b)
	}
	obj := func(m map[string]interface{}, path ...string) map[string]interface{} {
		for _, p := range path {
			m = m[p].(map[string]interface{})
		}
		return m
	}
	cases := []struct{ name, doc, want string }{
		{"valid", ocDoc, "valid"},
		{"mtu out of range", edit(func(eth, _ map[string]interface{}) { obj(eth, "config")["mtu"] = 70000 }),
			`yangson.exceptions.YangTypeError: {/openconfig-interfaces:interfaces/interface[name="Ethernet1"]/config/mtu} invalid-type: expected uint16`},
		{"bad mac-address", edit(func(eth, _ map[string]interface{}) {
			obj(eth, "openconfig-if-ethernet:ethernet", "config")["mac-address"] = "00-00-5e-00-53-01"
		}), `invalid-type: pattern '[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}': 00-00-5e-00-53-01`},
		{"unknown identity", edit(func(_, lo map[string]interface{}) { obj(lo, "config")["type"] = "iana-if-type:noSuchType" }),
			`invalid-type: 'iana-if-type:noSuchType' not derived from 'ietf-interfaces:interface-type'`},
		{"ethernet on a loopback", edit(func(_, lo map[string]interface{}) {
			lo["openconfig-if-ethernet:ethernet"] = map[string]interface{}{"config": map[string]interface{}{"mac-address": "00:00:5e:00:53:02"}}
		}), `yangson.exceptions.SchemaError: {/openconfig-interfaces:interfaces/interface[name="Ethernet2"]} member-not-allowed: openconfig-if-ethernet:ethernet`},
		{"counter64 as a number", edit(func(eth, _ map[string]interface{}) { obj(eth, "state", "counters")["in-octets"] = 5 }),
			`yangson.exceptions.RawTypeError: {/openconfig-interfaces:interfaces/interface=Ethernet1/state/counters/in-octets} expected uint64 value`},
		{"key mismatch", edit(func(eth, _ map[string]interface{}) { obj(eth, "config")["name"] = "Ethernet9" }),
			`yangson.exceptions.SemanticError: {/openconfig-interfaces:interfaces/interface[name="Ethernet1"]/name} instance-required`},
	}
	// Without RFC7950 the port gives yangson's verdict (G3): the augment's
	// when "oc-if:config/oc-if:type = 'ianaift:ethernetCsmacd'" is never
	// true.
	ym, err := LoadYangsonModel(osFS{}, lib, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := ysRun(t, ym, ysTestCase{data: ocDoc}); got != `yangson.exceptions.SchemaError: {/openconfig-interfaces:interfaces/interface[name="Ethernet1"]} member-not-allowed: openconfig-if-ethernet:ethernet` {
		t.Errorf("yangson's verdict: %s", got)
	}
	ocDump(t, "plain", dir, lib, cases)
	for _, c := range cases {
		if got, _ := ysRun(t, m, ysTestCase{data: c.doc}); got != c.want && !(c.want != "valid" && strings.Contains(got, c.want)) {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}

	// A vendor's deviation module (invented) on the same models.
	if err := os.WriteFile(filepath.Join(dir, "example-oc-deviations.yang"), []byte(`module example-oc-deviations {
  yang-version 1;
  namespace "urn:example:oc-deviations";
  prefix ex-dev;
  import openconfig-interfaces { prefix oc-if; }
  deviation "/oc-if:interfaces/oc-if:interface/oc-if:config/oc-if:mtu" {
    deviate replace { type uint16 { range "68..9216"; } }
  }
  deviation "/oc-if:interfaces/oc-if:interface/oc-if:config/oc-if:description" {
    deviate not-supported;
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err = MakeYangsonLibraryWith(osFS{}, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	m, err = LoadYangsonModelWith(osFS{}, lib, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	devCases := []struct{ name, doc, want string }{
		{"deviated: valid", edit(func(eth, _ map[string]interface{}) { delete(obj(eth, "config"), "description") }), "valid"},
		{"deviated: mtu over the new range", edit(func(eth, _ map[string]interface{}) {
			delete(obj(eth, "config"), "description")
			obj(eth, "config")["mtu"] = 9500
		}), `yangson.exceptions.YangTypeError: {/openconfig-interfaces:interfaces/interface[name="Ethernet1"]/config/mtu} invalid-type: not in range`},
		{"deviated: description not supported", ocDoc, `yangson.exceptions.RawMemberError: /openconfig-interfaces:interfaces/interface=Ethernet1/config/description`},
	}
	ocDump(t, "deviated", dir, lib, devCases)
	for _, c := range devCases {
		if got, _ := ysRun(t, m, ysTestCase{data: c.doc}); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

// ocDump writes the cases, the library and a copy of the modules to
// $GOTTP_OPENCONFIG_OUT/<name>, when it is set, for checking against
// yangson itself.
func ocDump(t *testing.T, name, dir, lib string, cases []struct{ name, doc, want string }) {
	out := os.Getenv("GOTTP_OPENCONFIG_OUT")
	if out == "" {
		return
	}
	dst := filepath.Join(out, name)
	if err := os.CopyFS(dst, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	var list []map[string]string
	for _, c := range cases {
		list = append(list, map[string]string{"name": c.name, "doc": c.doc, "want": c.want})
	}
	b, _ := json.Marshal(map[string]interface{}{"library": lib, "cases": list})
	if err := os.WriteFile(filepath.Join(dst, "cases.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

var ocImportRe = regexp.MustCompile(`(?m)^\s*import\s+([A-Za-z0-9_.-]+)`)

// openConfigDir copies the named modules of the openconfig/public checkout
// root, and the modules they import, into a new directory.
func openConfigDir(t *testing.T, root string, names ...string) string {
	t.Helper()
	files := map[string]string{}
	for _, sub := range []string{"release/models", "third_party/ietf"} {
		err := filepath.WalkDir(filepath.Join(root, sub), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".yang") {
				name := strings.TrimSuffix(filepath.Base(p), ".yang")
				if _, dup := files[name]; !dup {
					files[name] = p
				}
			}
			return err
		})
		if err != nil {
			t.Fatalf("GOTTP_OPENCONFIG_DIR: %v", err)
		}
	}
	dir := t.TempDir()
	todo := append([]string(nil), names...)
	done := map[string]bool{}
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		if done[name] {
			continue
		}
		done[name] = true
		p, ok := files[name]
		if !ok {
			t.Fatalf("GOTTP_OPENCONFIG_DIR has no module %s", name)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".yang"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, m := range ocImportRe.FindAllStringSubmatch(string(b), -1) {
			todo = append(todo, m[1])
		}
	}
	return dir
}

// ocDoc is an invented openconfig-interfaces document: documentation MAC
// addresses (00:00:5e:00:53:xx), an Ethernet interface with the
// openconfig-if-ethernet augment, and a loopback.
const ocDoc = `{
  "openconfig-interfaces:interfaces": {
    "interface": [
      {
        "name": "Ethernet1",
        "config": {"name": "Ethernet1", "type": "iana-if-type:ethernetCsmacd", "mtu": 1500, "description": "uplink", "enabled": true},
        "state": {
          "name": "Ethernet1", "type": "iana-if-type:ethernetCsmacd", "mtu": 1500, "enabled": true, "ifindex": 1,
          "admin-status": "UP", "oper-status": "UP", "last-change": "1764547200000000000",
          "counters": {"in-octets": "123456789012", "in-pkts": "1000", "in-errors": "0", "out-octets": "987654321"}
        },
        "openconfig-if-ethernet:ethernet": {
          "config": {"mac-address": "00:00:5e:00:53:01", "auto-negotiate": false, "port-speed": "openconfig-if-ethernet:SPEED_10GB"},
          "state": {"mac-address": "00:00:5e:00:53:01", "port-speed": "openconfig-if-ethernet:SPEED_10GB", "counters": {"in-crc-errors": "0"}}
        },
        "subinterfaces": {"subinterface": [
          {"index": 0, "config": {"index": 0}, "state": {"index": 0, "admin-status": "UP", "oper-status": "UP"}}
        ]}
      },
      {
        "name": "Ethernet2",
        "config": {"name": "Ethernet2", "type": "iana-if-type:softwareLoopback"},
        "state": {"name": "Ethernet2", "type": "iana-if-type:softwareLoopback", "admin-status": "DOWN", "oper-status": "DOWN"}
      }
    ]
  }
}`
