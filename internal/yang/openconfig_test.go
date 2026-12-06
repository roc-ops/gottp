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

// TestOpenConfigInterfacesGoyang validates the same documents with the
// goyang validator, the one behind gate 2, ParseWithValidation and the
// yang package (#635): as a whole RFC 7951 instance (the yang package's
// mode), and as a parse's records at openconfig-interfaces:interfaces/
// interface. It needs GOTTP_OPENCONFIG_DIR, as TestOpenConfigInterfaces
// does.
func TestOpenConfigInterfacesGoyang(t *testing.T) {
	root := os.Getenv("GOTTP_OPENCONFIG_DIR")
	if root == "" {
		t.Skip("GOTTP_OPENCONFIG_DIR not set")
	}
	dir := openConfigDir(t, root, "openconfig-interfaces", "openconfig-if-ethernet")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var srcs []Source
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, Source{Name: strings.TrimSuffix(e.Name(), ".yang"), Content: string(b)})
	}
	ms, _, err := BuildModuleSetFeatures(srcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := NewValidator(ms)
	v.StrictListKeys = true
	const mod = "openconfig-interfaces"
	decode := func(doc string) map[string]interface{} {
		var top map[string]interface{}
		if err := json.Unmarshal([]byte(doc), &top); err != nil {
			t.Fatal(err)
		}
		data := map[string]interface{}{}
		for k, val := range top {
			data[strings.TrimPrefix(k, mod+":")] = wholeNumbers(val)
		}
		return data
	}
	edit := func(f func(eth, lo map[string]interface{})) string {
		var doc map[string]interface{}
		if err := json.Unmarshal([]byte(ocDoc), &doc); err != nil {
			t.Fatal(err)
		}
		ifs := doc[mod+":interfaces"].(map[string]interface{})["interface"].([]interface{})
		f(ifs[0].(map[string]interface{}), ifs[1].(map[string]interface{}))
		b, _ := json.Marshal(doc)
		return string(b)
	}
	obj := func(m map[string]interface{}, path ...string) map[string]interface{} {
		for _, p := range path {
			m = m[p].(map[string]interface{})
		}
		return m
	}
	configOnly := edit(func(eth, lo map[string]interface{}) {
		for _, i := range []map[string]interface{}{eth, lo} {
			delete(i, "state")
		}
		delete(obj(eth, "openconfig-if-ethernet:ethernet"), "state")
		sub := obj(eth, "subinterfaces")["subinterface"].([]interface{})[0].(map[string]interface{})
		delete(sub, "state")
	})
	cases := []struct {
		name, doc string
		config    bool
		want      string // "" for valid, else a substring of the only error, "<path> <field>: <message>"
	}{
		{"valid", ocDoc, false, ""},
		{"mtu out of range", edit(func(eth, _ map[string]interface{}) { obj(eth, "config")["mtu"] = 70000 }), false,
			"interfaces/interface/config mtu: Field 'mtu' value is out of range in item 0"},
		{"bad mac-address", edit(func(eth, _ map[string]interface{}) {
			obj(eth, "openconfig-if-ethernet:ethernet", "config")["mac-address"] = "00-00-5e-00-53-01"
		}), false, "mac-address: Field 'mac-address' value \"00-00-5e-00-53-01\" does not match pattern"},
		{"unknown identity", edit(func(_, lo map[string]interface{}) { obj(lo, "config")["type"] = "iana-if-type:noSuchType" }), false,
			"type: Field 'type' has invalid value \"iana-if-type:noSuchType\" in item 1"},
		{"ethernet on a loopback", edit(func(_, lo map[string]interface{}) {
			lo["openconfig-if-ethernet:ethernet"] = map[string]interface{}{"config": map[string]interface{}{"mac-address": "00:00:5e:00:53:02"}}
		}), false, "ethernet: Field 'ethernet' is present, but its condition"},
		{"counter64 as a number", edit(func(eth, _ map[string]interface{}) { obj(eth, "state", "counters")["in-octets"] = 5 }), false,
			"in-octets: Field 'in-octets' has the JSON number 5, but RFC 7951 writes a 64-bit or decimal64 value as a string"},
		{"counter64 out of range", edit(func(eth, _ map[string]interface{}) {
			obj(eth, "state", "counters")["in-octets"] = "18446744073709551616"
		}), false, "in-octets: Field 'in-octets' value is out of range"},
		{"key mismatch", edit(func(eth, _ map[string]interface{}) { obj(eth, "config")["name"] = "Ethernet9" }), false,
			"interfaces/interface name: Field 'name' value \"Ethernet1\" has no leafref target: no node at ../config/name has this value (require-instance) in item 0"},
		{"subinterface key mismatch", edit(func(eth, _ map[string]interface{}) {
			sub := obj(eth, "subinterfaces")["subinterface"].([]interface{})[0].(map[string]interface{})
			sub["config"] = map[string]interface{}{"index": 3}
		}), false, "index: Field 'index' value 0 has no leafref target"},
		{"config only, as configuration", configOnly, true, ""},
		{"config only, as operational data", configOnly, false, "Required field 'interfaces/interface/state/admin-status' is missing"},
		{"state in configuration", ocDoc, true, "state: Field 'state' is config false (state data), which configuration data can't hold"},
	}
	for _, c := range cases {
		data := decode(c.doc)
		r := v.ValidateRecordsWith(data, mod+":", "g", RecordOptions{Instance: map[string]map[string]interface{}{mod: data}, Config: c.config, RFC7951: true})
		all := append(append([]*ValidationError(nil), r.Errors...), r.Warnings...)
		var got []string
		for _, e := range all {
			got = append(got, e.Path+" "+e.Field+": "+e.Message)
		}
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%s: want valid, got\n  %s", c.name, strings.Join(got, "\n  "))
		case c.want != "" && !(len(r.Warnings) == 0 && len(got) > 0 && strings.Contains(strings.Join(got, "\n"), c.want)):
			t.Errorf("%s: want an error containing %q, got\n  %s", c.name, c.want, strings.Join(got, "\n  "))
		}
		if c.name == "config only, as operational data" || c.name == "state in configuration" {
			continue // one error per state leaf or container
		}
		if c.want != "" && len(got) != 1 {
			t.Errorf("%s: want one error, got\n  %s", c.name, strings.Join(got, "\n  "))
		}
	}

	// As a parse's records (TTP's shape: bare member names, numbers): the
	// key's leafref stays inside the record, so it is decided.
	recs := func(cfgName string) []map[string]interface{} {
		return []map[string]interface{}{{"name": "Ethernet1", "config": map[string]interface{}{"name": cfgName, "mtu": int64(1500), "type": "iana-if-type:ethernetCsmacd"}}}
	}
	r := v.ValidateRecordsWith(recs("Ethernet1"), mod+":interfaces/interface", "g", RecordOptions{Config: true})
	if !r.Valid || len(r.Warnings) > 0 {
		t.Errorf("records: want valid, got %s; %s", formatErrors(r), formatWarnings(r))
	}
	r = v.ValidateRecordsWith(recs("Ethernet9"), mod+":interfaces/interface", "g", RecordOptions{Config: true})
	assertInvalid(t, r, "name", "has no leafref target")
}

// wholeNumbers makes a decoded JSON document's whole numbers int64, as the
// yang package's decoding does.
func wholeNumbers(v interface{}) interface{} {
	switch x := v.(type) {
	case float64:
		if isWhole(x) && x >= -1<<53 && x <= 1<<53 {
			return int64(x)
		}
	case map[string]interface{}:
		for k, val := range x {
			x[k] = wholeNumbers(val)
		}
	case []interface{}:
		for i, val := range x {
			x[i] = wholeNumbers(val)
		}
	}
	return v
}
