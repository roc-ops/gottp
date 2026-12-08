package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// End-to-end tests of #343 (record counts), #344 (repeated keys and
// unique values) and #345 (when and if-feature).

const v03Module = `module t-v03 {
  yang-version 1.1;
  namespace "urn:t:v03";
  prefix v;
  feature lldp;
  identity if-type;
  identity ethernet { base if-type; }
  identity loopback { base if-type; }
  container interfaces {
    list interface {
      key name;
      max-elements 2;
      unique "ip";
      leaf name { type string; }
      leaf type { type identityref { base if-type; } }
      leaf ip { type string; }
      container ethernet {
        when "derived-from-or-self(../type, 'v:ethernet')";
        leaf speed { type string; mandatory true; }
      }
      container lldp { if-feature lldp; leaf enabled { type string; mandatory true; } }
      list unit { key id; leaf id { type string; } }
      list sub { key idx; max-elements 1; leaf idx { type uint8; } }
    }
  }
}`

const v03Template = `<group name="interfaces.interface*" yang="t-v03:interfaces/interface">
interface {{ name }}
 type {{ type }}
 ip {{ ip }}
 <group name="ethernet">
 speed {{ speed }}
 </group>
 <group name="lldp">
 lldp {{ enabled }}
 </group>
 <group name="unit*">
 unit {{ id }}
 </group>
</group>`

func parseV03(t *testing.T, input string, opts *gottp.ParseOptions) *yang.ValidationResult {
	t.Helper()
	ct, err := gottp.CompileTemplate(v03Template)
	if err != nil {
		t.Fatal(err)
	}
	if opts == nil {
		opts = &gottp.ParseOptions{}
	}
	features := []string(nil)
	if opts.YANGModules != nil {
		features = opts.YANGModules.Features
	}
	opts.YANGModules = &gottp.YANGModules{Modules: map[string]string{"t-v03": v03Module}, Features: features}
	res, err := ct.ParseWithValidation(gottp.Inputs{"in": input}, nil, opts)
	if err != nil {
		t.Fatalf("ParseWithValidation: %v", err)
	}
	vr := res.ValidationResults["interfaces.interface*"]
	if vr == nil {
		for k := range res.ValidationResults {
			t.Logf("result key %q", k)
		}
		t.Fatal("no validation result")
	}
	return vr
}

func warningLines(vr *yang.ValidationResult) []string {
	var out []string
	for _, e := range vr.Warnings {
		out = append(out, e.Field+": "+e.Message)
	}
	return out
}

// #345: the ethernet container exists only for an ethernet interface.
func TestYANGWhenEvaluated(t *testing.T) {
	vr := parseV03(t, "interface lo0\n type t-v03:loopback\ninterface eth0\n type t-v03:ethernet\n", nil)
	wantErrors(t, vr, "speed: Required field 'ethernet/speed' is missing in item 1")

	vr = parseV03(t, "interface eth0\n type t-v03:ethernet\n speed 10G\n", nil)
	wantErrors(t, vr)

	vr = parseV03(t, "interface lo0\n type t-v03:loopback\n speed 10G\n", nil)
	wantErrors(t, vr, `ethernet: Field 'ethernet' is present, but its condition (when "derived-from-or-self(../type, 'v:ethernet')") is false in item 0`)

	// Without a type the condition is unknown (another group may give the
	// type): ethernet is neither required nor an error, and a warning
	// says what isn't checked (#652): whether it is missing, or whether
	// it may be present.
	vr = parseV03(t, "interface x\n ip 1.1.1.1\n", nil)
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 1 || got[0] != ethernetUndecided {
		t.Errorf("absent ethernet: warnings %q", got)
	}
	vr = parseV03(t, "interface x\n speed 10G\n", nil)
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 1 || !strings.Contains(got[0], `ethernet: Field 'ethernet' is present under when "derived-from-or-self(../type, 'v:ethernet')", which gottp can't decide here`) {
		t.Errorf("present ethernet: warnings %q", got)
	}
}

// ethernetUndecided is the warning about a record that holds no type
// (#652): it decides whether ethernet is required.
const ethernetUndecided = `ethernet: Field 'ethernet' is required if when "derived-from-or-self(../type, 'v:ethernet')" holds, which gottp can't decide here (it reads a node the record doesn't hold, which another group or input may provide, or the data outside the record, or XPath gottp doesn't evaluate over a record), so whether the field is missing isn't checked`

// #345: if-feature is evaluated only when YANGModules.Features is set.
func TestYANGFeatures(t *testing.T) {
	input := "interface lo0\n type t-v03:loopback\n"
	wantErrors(t, parseV03(t, input, nil))
	wantErrors(t, parseV03(t, input, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Features: []string{"t-v03:lldp"}}}),
		"enabled: Required field 'lldp/enabled' is missing in item 0")

	withLLDP := input + " lldp true\n"
	wantErrors(t, parseV03(t, withLLDP, nil))
	wantErrors(t, parseV03(t, withLLDP, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Features: []string{}}}),
		`lldp: Field 'lldp' is present, but its condition (if-feature "lldp") is false in item 0`)

	ct, err := gottp.CompileTemplate(v03Template)
	if err != nil {
		t.Fatal(err)
	}
	// A name no module defines is a warning, so one list can serve
	// several module sets; the names it does define still apply.
	res, err := ct.ParseWithValidation(gottp.Inputs{"in": input}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{
		Modules: map[string]string{"t-v03": v03Module}, Features: []string{"nope", "lldp"}}})
	if err != nil {
		t.Fatal(err)
	}
	vr := res.ValidationResults["interfaces.interface*"]
	wantErrors(t, vr, "enabled: Required field 'lldp/enabled' is missing in item 0")
	if got := warningLines(vr); len(got) != 1 || got[0] != ": YANGModules.Features names nope, which no loaded YANG module defines; ignored" {
		t.Errorf("unknown feature warnings %q", got)
	}
}

// #343, #344: the records of a group for a list under another list, or
// with a dynamic path, are normally entries of several list instances:
// their count and repeated keys are not checked.
func TestYANGRecordChecksSkippedForSpreadRecords(t *testing.T) {
	parse := func(tmpl, input, key string) *yang.ValidationResult {
		t.Helper()
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.ParseWithValidation(gottp.Inputs{"in": input}, nil, &gottp.ParseOptions{
			YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-v03": v03Module}}})
		if err != nil {
			t.Fatal(err)
		}
		vr := res.ValidationResults[key]
		if vr == nil {
			t.Fatalf("no result for %q", key)
		}
		return vr
	}
	// One sub 0 per interface: the list sub (max-elements 1) is under
	// the list interface.
	vr := parse(`<group name="subs*" yang="t-v03:interfaces/interface/sub">
sub {{ idx | to_int }}
</group>`, "sub 0\nsub 0\nsub 1\n", "subs*")
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 0 {
		t.Errorf("nested list: warnings %q", got)
	}
	// A dynamic path spreads the records over several instances: a
	// segment above the list, one instance per value.
	vr = parse(`<group name="{{ name }}.ifs" yang="t-v03:interfaces/interface">
interface {{ name }}
 ip {{ ip }}
</group>`, "interface a\n ip 1\ninterface b\n ip 1\ninterface c\n ip 1\n", "{{ name }}.ifs")
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 1 || got[0] != ethernetUndecided {
		t.Errorf("dynamic path: warnings %q", got)
	}
	// A dynamic segment that is the list's key keeps the records in one
	// instance (ifs: {a: ..., b: ..., c: ...}): the repeated unique value
	// is in the output, and reported (#713), as is the instance's count
	// beyond max-elements 2 (#732).
	vr = parse(`<group name="ifs.{{ name }}" yang="t-v03:interfaces/interface">
interface {{ name }}
 ip {{ ip }}
</group>`, "interface a\n ip 1\ninterface b\n ip 1\ninterface c\n ip 1\n", "ifs.{{ name }}")
	wantErrors(t, vr, "interface: Field 'interface' has 3 entries, more than max-elements 2")
	if got := warningLines(vr); len(got) != 2 || got[0] != ethernetUndecided || !strings.Contains(got[1], "has 2 entries that repeat the unique (ip)") {
		t.Errorf("dynamic key: warnings %q", got)
	}
}

// #343, #344: a group's records with a repeated key or unique value are a
// warning, also with YANGStrictListKeys, and more entries than
// max-elements in the results an error; a repeat inside a record's list
// is a warning, or an error with YANGStrictListKeys.
func TestYANGListInstanceChecks(t *testing.T) {
	input := "interface a\n ip 1\ninterface a\n ip 2\ninterface b\n ip 1\n"
	for _, strict := range []bool{false, true} {
		vr := parseV03(t, input, &gottp.ParseOptions{YANGStrictListKeys: strict})
		wantErrors(t, vr, ": List 'interface' has 3 entries in the results at 'interfaces.interface' of input 'in', more than its max-elements 2")
		got := warningLines(vr)
		want := []string{
			ethernetUndecided,
			`: 1 of 3 records repeat the key (name) of an earlier record (first: item 1 repeats item 0, name="a"); if the records are entries of one list instance, YANG requires them to differ`,
			`: 1 of 3 records repeat the unique (ip) of an earlier record (first: item 2 repeats item 0, ip="1"); if the records are entries of one list instance, YANG requires them to differ`,
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("strict=%v warnings:\n  %s\nwant:\n  %s", strict, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}

	nested := "interface a\n unit 0\n unit 1\n unit 0\n"
	vr := parseV03(t, nested, nil)
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 2 || got[0] != ethernetUndecided || !strings.Contains(got[1], `List 'unit' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 2 repeats entry 0, id="0" in item 0)`) {
		t.Errorf("nested warnings %q", got)
	}
	vr = parseV03(t, nested, &gottp.ParseOptions{YANGStrictListKeys: true})
	wantErrors(t, vr, `unit: List 'unit' entry 2 repeats the key (id) of entry 0: id="0" in item 0`)
}
