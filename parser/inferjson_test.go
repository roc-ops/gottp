package parser_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

var updateJSONGolden = flag.Bool("update-inferjson", false, "rewrite the JSON inferrer's golden schemas")

func readJSONSamples(t *testing.T, names ...string) []parser.JSONSample {
	t.Helper()
	var out []parser.JSONSample
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("testdata", "inferjson", n))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, parser.JSONSample{Name: n, Data: b})
	}
	return out
}

func jsonOpts(platform, stem string) parser.JSONInferOptions {
	return parser.JSONInferOptions{Platform: platform, CommandStem: stem, NamespaceBase: "urn:gottp:parser", Revision: "2026-12-06"}
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "inferjson", name)
	if *updateJSONGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("schema differs from %s:\n%s", path, got)
	}
}

func TestInferJSONSchemaNXOS(t *testing.T) {
	samples := readJSONSamples(t, "nxos-show-interface-brief-many.json", "nxos-show-interface-brief-one.json")
	res, err := parser.InferJSONSchema(samples, jsonOpts("Cisco NX-OS", "show interface brief"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Module != "cisco-nx-os-show-interface-brief" || res.Namespace != "urn:gottp:parser:cisco-nx-os:show-interface-brief" {
		t.Errorf("module %q, namespace %q", res.Module, res.Namespace)
	}
	checkGolden(t, "nxos-show-interface-brief.yang", res.Schema)
	want := []parser.KeyCandidate{{List: "/cisco-nx-os-show-interface-brief:show-interface-brief/TABLE_interface/ROW_interface", Leaves: []string{"interface", "speed"}}}
	if !reflect.DeepEqual(res.KeyCandidates, want) {
		t.Errorf("key candidates %+v, want %+v", res.KeyCandidates, want)
	}
}

func TestInferJSONSchemaSRLinux(t *testing.T) {
	samples := readJSONSamples(t, "srl-show-interface-1.json", "srl-show-interface-2.json")
	res, err := parser.InferJSONSchema(samples, jsonOpts("Nokia SR Linux", "show interface"))
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "srl-show-interface.yang", res.Schema)
	want := []parser.KeyCandidate{
		{List: "/nokia-sr-linux-show-interface:show-interface/interfaces", Leaves: []string{"last-change", "mtu", "name"}},
		{List: "/nokia-sr-linux-show-interface:show-interface/interfaces/subinterfaces", Leaves: []string{"index", "oper-state"}},
	}
	if !reflect.DeepEqual(res.KeyCandidates, want) {
		t.Errorf("key candidates %+v, want %+v", res.KeyCandidates, want)
	}
}

// Key candidates are reported, never written.
func TestInferJSONSchemaWritesNoKey(t *testing.T) {
	for _, set := range [][]string{
		{"nxos-show-interface-brief-many.json", "nxos-show-interface-brief-one.json"},
		{"srl-show-interface-1.json", "srl-show-interface-2.json"},
	} {
		res, err := parser.InferJSONSchema(readJSONSamples(t, set...), jsonOpts("p", "c"))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.KeyCandidates) == 0 {
			t.Errorf("%v: no key candidates", set)
		}
		if bytes.Contains(res.Schema, []byte(" key ")) || bytes.Contains(res.Schema, []byte("unique ")) {
			t.Errorf("%v: the schema writes a key:\n%s", set, res.Schema)
		}
	}
}

// Re-inferring from the same samples, in any order, gives the same result.
func TestInferJSONSchemaDeterministic(t *testing.T) {
	samples := readJSONSamples(t, "srl-show-interface-1.json", "srl-show-interface-2.json")
	a, err := parser.InferJSONSchema(samples, jsonOpts("srl", "show interface"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		rev := []parser.JSONSample{samples[1], samples[0]}
		b, err := parser.InferJSONSchema(rev, jsonOpts("srl", "show interface"))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("results differ:\n%s\n%s", a.Schema, b.Schema)
		}
	}
}

// NX-OS gives a one-row table as an object and a many-row one as an array:
// both are the one list, whichever sample comes first, and the one-row
// sample passes gate 2 against it as it is.
func TestInferJSONSchemaOneRowTable(t *testing.T) {
	many := readJSONSamples(t, "nxos-show-interface-brief-many.json")
	both := readJSONSamples(t, "nxos-show-interface-brief-one.json", "nxos-show-interface-brief-many.json")
	ra, err := parser.InferJSONSchema(many, jsonOpts("nxos", "show interface brief"))
	if err != nil {
		t.Fatal(err)
	}
	rb, err := parser.InferJSONSchema(both, jsonOpts("nxos", "show interface brief"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*parser.JSONInferResult{ra, rb} {
		if !bytes.Contains(r.Schema, []byte("list ROW_interface {")) || bytes.Contains(r.Schema, []byte("container ROW_interface")) {
			t.Errorf("ROW_interface is not a list:\n%s", r.Schema)
		}
	}
	// The one-row sample adds no member and no value the many-row one
	// lacks, so the schema is the same but for the mandatory rule and
	// types the extra sample doesn't change.
	if !bytes.Equal(ra.Schema, rb.Schema) {
		t.Errorf("one-row sample changed the schema:\n%s\n%s", ra.Schema, rb.Schema)
	}
}

// Integers are typed by their sampled range: uint32 with no negative,
// int32 with one.
func TestInferJSONSchemaIntegers(t *testing.T) {
	res, err := parser.InferJSONSchema([]parser.JSONSample{
		{Name: "a", Data: []byte(`{"up": 4294967295, "delta": -2147483648, "list": [1, 2, -3], "zero": 0}`)},
		{Name: "b", Data: []byte(`{"up": 0, "delta": 2147483647, "list": [7], "zero": 0}`)},
	}, jsonOpts("p", "c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"leaf delta {\n      type int32;",
		"leaf-list list {\n      type int32;",
		"leaf up {\n      type uint32;",
		"leaf zero {\n      type uint32;",
	} {
		if !strings.Contains(string(res.Schema), want) {
			t.Errorf("schema lacks %q:\n%s", want, res.Schema)
		}
	}
}

// A string leaf gets a typedef only when every sampled value is one, and
// the value itself checks out: a time is no IPv6 address, a MAC no IPv6.
func TestInferJSONSchemaTypedefs(t *testing.T) {
	res, err := parser.InferJSONSchema([]parser.JSONSample{
		{Name: "a", Data: []byte(`{"v4": "192.0.2.1", "v6": "2001:db8::1", "p4": "198.51.100.0/24", "p6": "2001:db8::/32", "mac": "02:00:5e:00:00:01", "time": "12:30", "hms": "12:30:45", "mixed": "192.0.2.1", "bad4": "999.0.2.1", "zone": "fe80::1%eth0"}`)},
		{Name: "b", Data: []byte(`{"v4": "203.0.113.9", "v6": "2001:db8:1::", "p4": "192.0.2.0/30", "p6": "2001:db8:2::/48", "mac": "0200.5e00.0002", "time": "01:05", "hms": "00:00:01", "mixed": "leaf-a1", "bad4": "192.0.2.1", "zone": "2001:db8::2"}`)},
	}, jsonOpts("p", "c"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"v4": "ipv4-address", "v6": "ipv6-address", "p4": "ipv4-prefix", "p6": "ipv6-prefix", "mac": "mac-address",
		"time": "string", "hms": "string", "mixed": "string", "bad4": "string", "zone": "string",
	}
	for leaf, typ := range want {
		if s := "leaf " + leaf + " {\n      type " + typ + ";"; !strings.Contains(string(res.Schema), s) {
			t.Errorf("schema lacks %q:\n%s", s, res.Schema)
		}
	}
}

// A container not in every record of its parent is a presence container
// and keeps its mandatory leaves: they bind only where it is. Both samples
// pass gate 2 (the inferrer's proof).
func TestInferJSONSchemaPresenceContainer(t *testing.T) {
	res, err := parser.InferJSONSchema([]parser.JSONSample{
		{Name: "a", Data: []byte(`{"c":{"x":1,"y":2}}`)},
		{Name: "b", Data: []byte(`{}`)},
	}, jsonOpts("p", "t"))
	if err != nil {
		t.Fatal(err)
	}
	want := `  container t {
    config false;
    container c {
      presence "not in every record of its parent in the samples";
      leaf x {
        type uint32;
        mandatory true;
      }
      leaf y {
        type uint32;
        mandatory true;
      }
    }
  }
`
	if !strings.Contains(string(res.Schema), want) {
		t.Errorf("schema lacks\n%s\ngot:\n%s", want, res.Schema)
	}

	// Nested and in a list: a container in every record of its parent is
	// no presence container, even inside one that is.
	res, err = parser.InferJSONSchema([]parser.JSONSample{
		{Name: "a", Data: []byte(`{"rows": [{"name": "x", "stats": {"in": 1, "deep": {"n": 2}}}, {"name": "y"}], "sys": {"id": "a"}}`)},
	}, jsonOpts("p", "c"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(res.Schema)
	for _, want := range []string{
		"container stats {\n        presence ",
		"container deep {\n          leaf n {\n            type uint32;\n            mandatory true;",
		"leaf in {\n          type uint32;\n          mandatory true;",
		"container sys {\n      leaf id {\n        type string;\n        mandatory true;",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("schema lacks %q:\n%s", want, s)
		}
	}
}

// Every container is reported: a path only ever an object, as a one-row
// table is, written as a container.
func TestInferJSONSchemaSingleObjectPaths(t *testing.T) {
	res, err := parser.InferJSONSchema(readJSONSamples(t, "nxos-show-interface-brief-one.json"), jsonOpts("nxos", "show interface brief"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Schema), "container ROW_interface {") {
		t.Errorf("one-row table is not a container:\n%s", res.Schema)
	}
	want := []string{"/nxos-show-interface-brief:show-interface-brief/TABLE_interface", "/nxos-show-interface-brief:show-interface-brief/TABLE_interface/ROW_interface"}
	if !reflect.DeepEqual(res.SingleObjectPaths, want) {
		t.Errorf("single object paths %v, want %v", res.SingleObjectPaths, want)
	}
	// With a many-row sample the table is a list, and not reported.
	res, err = parser.InferJSONSchema(readJSONSamples(t, "nxos-show-interface-brief-one.json", "nxos-show-interface-brief-many.json"), jsonOpts("nxos", "show interface brief"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/nxos-show-interface-brief:show-interface-brief/TABLE_interface"}; !reflect.DeepEqual(res.SingleObjectPaths, want) {
		t.Errorf("single object paths %v, want %v", res.SingleObjectPaths, want)
	}
}

// MaxNodes and Limits bound a run.
func TestInferJSONSchemaBounds(t *testing.T) {
	s := []parser.JSONSample{{Name: "a", Data: []byte(`{"a": 1, "b": 2, "c": {"d": 3}}`)}}
	o := jsonOpts("p", "c")
	o.MaxNodes = 3
	if _, err := parser.InferJSONSchema(s, o); err == nil || !strings.Contains(err.Error(), "more than 3 schema nodes") {
		t.Errorf("MaxNodes 3: %v", err)
	}
	o.MaxNodes = 4
	if _, err := parser.InferJSONSchema(s, o); err != nil {
		t.Errorf("MaxNodes 4: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o.Limits = &parser.Limits{Context: ctx}
	if _, err := parser.InferJSONSchema(s, o); err == nil || !o.Limits.Exceeded() {
		t.Errorf("cancelled: %v, exceeded %v", err, o.Limits.Exceeded())
	}
}

// Revisions follow InferSchema: a schema that changes only in its
// revision is kept as it was.
func TestInferJSONSchemaKeepsRevision(t *testing.T) {
	samples := readJSONSamples(t, "srl-show-interface-1.json")
	opts := jsonOpts("srl", "show interface")
	opts.Revision = "2026-01-01"
	old, err := parser.InferJSONSchema(samples, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Revision = "2026-12-06"
	opts.Existing = old.Schema
	res, err := parser.InferJSONSchema(samples, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(res.Schema, old.Schema) {
		t.Errorf("revision changed:\n%s", res.Schema)
	}
	// A real change takes the new revision.
	more := append(samples, parser.JSONSample{Name: "extra", Data: []byte(`{"interfaces": [{"name": "ethernet-1/9", "admin-state": "enable", "oper-state": "up", "mtu": 9232, "last-change": "2026-12-01T00:00:00.000Z", "description": "to spine-x3"}], "system-name": "spine-x3", "router-id": "203.0.113.254"}`)})
	res, err = parser.InferJSONSchema(more, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(res.Schema, []byte("revision 2026-12-06;")) {
		t.Errorf("changed schema lacks the new revision:\n%s", res.Schema)
	}
}

// Every case the JSON inferrer refuses, each with a message naming where.
func TestInferJSONSchemaRefuses(t *testing.T) {
	type sample = parser.JSONSample
	cases := []struct {
		name    string
		samples []sample
		want    []string
	}{
		{"attr name", []sample{{"a", []byte(`{"@attr": "x"}`)}}, []string{"/@attr", "not a YANG identifier"}},
		{"digit name", []sample{{"a", []byte(`{"rows": [{"1st": "x"}]}`)}}, []string{"/rows/1st", "not a YANG identifier"}},
		{"space name", []sample{{"a", []byte(`{"basic info": "x"}`)}}, []string{"/basic info", "not a YANG identifier"}},
		{"qualified name", []sample{{"a", []byte(`{"srl_nokia-if:interface": "x"}`)}}, []string{"not a YANG identifier"}},
		{"empty array only", []sample{{"a", []byte(`{"x": "y", "peers": []}`)}, {"b", []byte(`{"x": "z", "peers": []}`)}}, []string{"/peers", "empty array in every sample"}},
		{"empty object only", []sample{{"a", []byte(`{"x": "y", "vrf": {}}`)}}, []string{"/vrf", "empty"}},
		{"null", []sample{{"a", []byte(`{"x": "y"}`)}, {"b", []byte(`{"x": null}`)}}, []string{"sample b", "/x", "null"}},
		{"null element", []sample{{"a", []byte(`{"x": ["y", null]}`)}}, []string{"/x", "null"}},
		{"string and number", []sample{{"a", []byte(`{"mtu": 1500}`)}, {"b", []byte(`{"mtu": "1500"}`)}}, []string{"sample b", "/mtu", "a string here but a number in sample a"}},
		{"bool and string", []sample{{"a", []byte(`{"rows": [{"up": true}, {"up": "yes"}]}`)}}, []string{"/rows/up", "a string here but a boolean"}},
		{"object and scalar", []sample{{"a", []byte(`{"t": {"r": 1}}`)}, {"b", []byte(`{"t": 1}`)}}, []string{"sample b", "/t", "single value here but an object"}},
		{"scalar and array", []sample{{"a", []byte(`{"t": "x"}`)}, {"b", []byte(`{"t": ["x"]}`)}}, []string{"/t", "array of single values here but a single value", "NX-OS gives a one-element list"}},
		{"empty array and scalar", []sample{{"a", []byte(`{"t": []}`)}, {"b", []byte(`{"t": "x"}`)}}, []string{"/t", "empty array in sample a"}},
		{"scalar and empty array", []sample{{"a", []byte(`{"t": "x"}`)}, {"b", []byte(`{"t": []}`)}}, []string{"/t", "empty array here"}},
		{"non-integer", []sample{{"a", []byte(`{"rows": [{"load": 1}, {"load": 0.25}]}`)}}, []string{"/rows/load", "0.25 is not an integer"}},
		{"exponent", []sample{{"a", []byte(`{"n": 1e3}`)}}, []string{"/n", "not an integer"}},
		{"past uint32", []sample{{"a", []byte(`{"octets": 4294967296}`)}}, []string{"/octets", "past 32 bits"}},
		{"past int32", []sample{{"a", []byte(`{"d": -1}`)}, {"b", []byte(`{"d": 3000000000}`)}}, []string{"/d", "past int32"}},
		{"nested array", []sample{{"a", []byte(`{"m": [[1, 2]]}`)}}, []string{"/m", "is an array"}},
		{"mixed array", []sample{{"a", []byte(`{"m": [{"a": 1}, 2]}`)}}, []string{"/m", "both objects and single values"}},
		{"duplicate member", []sample{{"a", []byte(`{"m": 1, "m": 2}`)}}, []string{"/m", "appears twice"}},
		{"not an object", []sample{{"a", []byte(`[{"m": 1}]`)}}, []string{"sample a", "not a JSON object"}},
		{"not JSON", []sample{{"a", []byte(`{"m": `)}}, []string{"sample a", "isn't JSON"}},
		{"trailing", []sample{{"a", []byte(`{"m": 1} {}`)}}, []string{"sample a", "more after it"}},
		{"no samples", nil, []string{"no samples"}},
		{"same name", []sample{{"a", []byte(`{"m": 1}`)}, {"a", []byte(`{"m": 2}`)}}, []string{"two samples are named"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parser.InferJSONSchema(c.samples, jsonOpts("p", "c"))
			var ie *parser.InferError
			if !errors.As(err, &ie) {
				t.Fatalf("got %v, want an *InferError", err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func TestInferJSONSchemaOptions(t *testing.T) {
	s := []parser.JSONSample{{Name: "a", Data: []byte(`{"m": 1}`)}}
	for _, o := range []parser.JSONInferOptions{
		{Platform: "p", CommandStem: "c", NamespaceBase: ""},
		{Platform: "p", CommandStem: "c", NamespaceBase: "urn x"},
		{Platform: "p", CommandStem: "c", NamespaceBase: "urn:x", Revision: "2026-13-01"},
		{Platform: "", CommandStem: "c", NamespaceBase: "urn:x"},
		{Platform: "p", CommandStem: "--", NamespaceBase: "urn:x"},
		{Platform: "p", CommandStem: "1 show", NamespaceBase: "urn:x"},
	} {
		if _, err := parser.InferJSONSchema(s, o); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
}
