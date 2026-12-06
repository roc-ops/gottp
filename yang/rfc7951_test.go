package yang_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/yang"
)

// The document is RFC 7951 JSON exactly: what a parse's output may hold
// but RFC 7951 doesn't is an error here (#635).
func TestRFC7951Encoding(t *testing.T) {
	c := newContext(t, nil)
	doc := func(member string) string {
		return `{"example-if:interfaces": {"interface": [{"name": "Gi0/0", ` + member + `}]}}`
	}
	for _, tc := range []struct{ member, path, want string }{
		{`"in-octets": 5`, "/example-if:interfaces/interface/in-octets", "JSON number 5"},
		{`"offset": -1`, "/example-if:interfaces/interface/offset", "JSON number -1"},
		{`"counter": 5`, "/example-if:interfaces/interface/counter", "JSON number 5"},
		{`"shutdown": null`, "/example-if:interfaces/interface/shutdown", "[null]"},
		{`"mtu": [1500]`, "/example-if:interfaces/interface/mtu", "no JSON array"},
		{`"address": "192.0.2.1"`, "/example-if:interfaces/interface/address", "leaf-list"},
		{`"speed": 1000`, "/example-if:interfaces/interface/speed", "'example-ext:speed'"},
		{`"example-if:mtu": 1500`, "/example-if:interfaces/interface/example-if:mtu", "simple name 'mtu'"},
	} {
		res := validate(t, c, doc(tc.member))
		if res.Valid || len(res.Errors) != 1 || res.Errors[0].Path != tc.path || !strings.Contains(res.Errors[0].Message, tc.want) {
			t.Errorf("%s: want one error at %s containing %q, got %+v", tc.member, tc.path, tc.want, res.Errors)
		}
	}
	res := validate(t, c, `{"example-if:interfaces": {"interface": {"name": "Gi0/0"}}}`)
	if res.Valid || res.Errors[0].Path != "/example-if:interfaces/interface" {
		t.Errorf("a list as an object: %+v", res.Errors)
	}
	res = validate(t, c, `{"example-if:interfaces": []}`)
	if res.Valid || res.Errors[0].Path != "/example-if:interfaces" {
		t.Errorf("a container as an array: %+v", res.Errors)
	}
}

const cfgModule = `module example-cfg {
  yang-version 1.1;
  namespace "urn:example:cfg";
  prefix c;
  revision 2026-12-05;
  container interfaces {
    list interface {
      key name;
      leaf name { type leafref { path "../config/name"; } }
      container config { leaf name { type string; } leaf mtu { type uint16; } }
      container state { config false; leaf oper-status { type string; mandatory true; } }
    }
  }
}
`

const refModule = `module example-ref {
  yang-version 1.1;
  namespace "urn:example:ref";
  prefix r;
  import example-cfg { prefix c; }
  revision 2026-12-05;
  container uplinks { leaf-list uplink { type leafref { path "/c:interfaces/c:interface/c:name"; } } }
}
`

func cfgContext(t *testing.T) *yang.Context {
	t.Helper()
	c, err := yang.NewContext(fstest.MapFS{
		"example-cfg@2026-12-05.yang": {Data: []byte(cfgModule)},
		"example-ref@2026-12-05.yang": {Data: []byte(refModule)},
	}, []yang.Module{{Name: "example-cfg", Revision: "2026-12-05"}, {Name: "example-ref", Revision: "2026-12-05"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// G9: Options.Content picks operational data (the default) or
// configuration.
func TestValidateWithContent(t *testing.T) {
	c := cfgContext(t)
	cfgOnly := []byte(`{"example-cfg:interfaces": {"interface": [{"name": "Gi0/0", "config": {"name": "Gi0/0", "mtu": 1500}}]}}`)
	full := []byte(`{"example-cfg:interfaces": {"interface": [{"name": "Gi0/0", "config": {"name": "Gi0/0"}, "state": {"oper-status": "up"}}]}}`)
	run := func(doc []byte, o yang.Options) *yang.Result {
		t.Helper()
		res, err := c.ValidateWith(doc, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := run(cfgOnly, yang.Options{Content: yang.Config}); !res.Valid {
		t.Errorf("config-only data as config: %+v", res.Errors)
	}
	if res := run(cfgOnly, yang.Options{}); res.Valid || res.Errors[0].Path != "/example-cfg:interfaces/interface/state/oper-status" ||
		!strings.Contains(res.Errors[0].Message, "'interfaces/interface/state/oper-status'") {
		t.Errorf("config-only data as operational: %+v", res.Errors)
	}
	if res := run(full, yang.Options{}); !res.Valid {
		t.Errorf("full data as operational: %+v", res.Errors)
	}
	if res := run(full, yang.Options{Content: yang.Config}); res.Valid || len(res.Errors) != 1 || res.Errors[0].Path != "/example-cfg:interfaces/interface/state" {
		t.Errorf("full data as config: %+v", res.Errors)
	}
	if _, err := c.ValidateWith(cfgOnly, yang.Options{Content: 7}); err == nil {
		t.Error("an unknown content is an error")
	}
}

// G7: a leafref of one module may point into another's data: the whole
// document is the instance.
func TestLeafrefAcrossModules(t *testing.T) {
	c := cfgContext(t)
	ifs := `"example-cfg:interfaces": {"interface": [{"name": "Gi0/0", "config": {"name": "Gi0/0"}, "state": {"oper-status": "up"}}]}`
	res := validate(t, c, `{`+ifs+`, "example-ref:uplinks": {"uplink": ["Gi0/0"]}}`)
	if !res.Valid {
		t.Errorf("want valid, got %+v", res.Errors)
	}
	res = validate(t, c, `{`+ifs+`, "example-ref:uplinks": {"uplink": ["Gi0/0", "Gi0/9"]}}`)
	if res.Valid || len(res.Errors) != 1 || res.Errors[0].Path != "/example-ref:uplinks/uplink" || !strings.Contains(res.Errors[0].Message, `"Gi0/9"`) {
		t.Errorf("want one error at the dangling uplink, got %+v", res.Errors)
	}
	res = validate(t, c, `{"example-ref:uplinks": {"uplink": ["Gi0/0"]}}`)
	if res.Valid {
		t.Error("an uplink with no interfaces at all is dangling")
	}
}
