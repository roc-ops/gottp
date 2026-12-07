package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/parser"
)

// #682: values under a group bound to a YANG container are checked like
// values under a list entry, and a list where the schema has a container
// fails gate 2, naming the path. Never a silent pass.

// sysSchema has a container (no list) at the top, with a nested container.
const sysSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    leaf mtu { type int16; }
    container limits { leaf mtu { type int16; } }
  }
}
`

const sysPath = "example-os-1-2-3-a-show-interfaces-brief:system"

// sysTemplate binds a group to the container system, with a child group
// for the nested container limits.
const sysTemplate = `<group name="system" yang="example-os-1-2-3-a-show-interfaces-brief:system">
host {{ name }} mtu {{ mtu | to_int }}
<group name="limits">
  limit {{ mtu | to_int }}
</group>
</group>
`

// wantYANGError wants a yang-error failure at path about field whose
// message holds msg.
func wantYANGError(t *testing.T, res *parser.Gate2Result, path, field, msg string) {
	t.Helper()
	for _, f := range wantGate2Fail(t, res, parser.RuleYANGError) {
		if v := f.Validation; v != nil && v.Path == path && v.Field == field && strings.Contains(v.Message, msg) {
			return
		}
	}
	t.Fatalf("want a yang-error at %s field %q mentioning %q, got:\n%s", path, field, msg, describe(res.Failures))
}

func TestGate2ContainerBound(t *testing.T) {
	ok := "host r1 mtu 1500\n  limit 9000\n"
	if res := gate2(t, fixture{template: sysTemplate, schema: sysSchema, samples: map[string]string{"a": ok}}); !res.Passed {
		t.Fatalf("want pass, got:\n%s", describe(res.Failures))
	}
	for _, tc := range []struct {
		name, sample, path, field, msg string
	}{
		{"range", "host r1 mtu 99999\n", sysPath, "mtu", "out of range"},
		{"type", "host r1 mtu abc\n", sysPath, "mtu", "expected int16"},
		{"nested range", "host r1 mtu 1500\n  limit 99999\n", sysPath + "/limits", "mtu", "out of range"},
		{"nested type", "host r1 mtu 1500\n  limit abc\n", sysPath + "/limits", "mtu", "expected int16"},
		// Two matches of the child group make limits a list, where the
		// schema has a container; each entry's values are still checked.
		{"nested list for container", "host r1 mtu 1500\n  limit 7\n  limit 8\n", sysPath, "limits", "is a container, which holds one instance, but its value is a list of 2 entries"},
		{"nested list entry range", "host r1 mtu 1500\n  limit 7\n  limit 99999\n", sysPath + "/limits", "mtu", "out of range in item 1"},
		{"nested list entry type", "host r1 mtu 1500\n  limit 7\n  limit abc\n", sysPath + "/limits", "mtu", "expected int16"},
		// Two records of the group bound to the container: the output
		// has a list where the schema has a container.
		{"list for container", "host r1 mtu 1500\nhost r2 mtu 1400\n", sysPath, "", "Container 'system' is a list of 2 entries in the results at 'system'"},
		{"list for container entry range", "host r1 mtu 1500\nhost r2 mtu 99999\n", sysPath, "mtu", "out of range in item 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: sysTemplate, schema: sysSchema, samples: map[string]string{"a": tc.sample}})
			wantYANGError(t, res, tc.path, tc.field, tc.msg)
		})
	}
}

// The same holds for a parser bound to a standard model (#633): there the
// containers config and state sit under the list interface.
func TestGate2ContainerBoundStandard(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	const statePath = "ex-interfaces:interfaces/interface/state"
	for _, tc := range []struct {
		name, from, to, path, field, msg string
	}{
		{"range", "state name eth1 DOWN mtu 9000", "state name eth1 DOWN mtu 99999", statePath, "mtu", "out of range"},
		{"type", "state name eth1 DOWN mtu 9000", "state name eth1 DOWN mtu abc", statePath, "mtu", "expected uint16"},
		{"list for container", "  counters in 1 out 2 errors 3\n", "  counters in 1 out 2 errors 3\n  state name eth1 DOWN mtu 9000 address 198.51.100.7\n", "ex-interfaces:interfaces/interface", "state", "is a container, which holds one instance, but its value is a list of 2 entries"},
		{"list for container entry range", "  counters in 1 out 2 errors 3\n", "  counters in 1 out 2 errors 3\n  state name eth1 DOWN mtu 99999 address 198.51.100.7\n", statePath, "mtu", "out of range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := strings.Replace(stdSample, tc.from, tc.to, 1)
			if bad == stdSample {
				t.Fatal("the sample didn't change")
			}
			res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, bad, "", b), mods))
			wantYANGError(t, res, tc.path, tc.field, tc.msg)
		})
	}
}

// shapeSchema has a container at the top and one in each entry of a list,
// for the shape of the results gate 2 checks a container's instances in.
const shapeSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    leaf domain { type string; }
    leaf mtu { type int16; }
  }
  container cpus {
    config false;
    list cpu {
      key id;
      leaf id { type uint8; }
      container load { leaf pct { type uint8 { range "0..100"; } } }
    }
  }
}
`

const shapeMod = "example-os-1-2-3-a-show-interfaces-brief"

// A container's instances are judged in the results after merges, not by
// the records as parsed: a "**" path merges its records into one dict,
// which is the container's one instance (#682 review).
func TestGate2ContainerMergedRecordsPass(t *testing.T) {
	for _, tc := range []struct{ name, template, sample string }{
		{"top", `<group name="system**" yang="` + shapeMod + `:system">
hostname {{ name | _start_ }}
domain {{ domain | _start_ }}
</group>
`, "hostname r1\nfoo\ndomain x.com\n"},
		{"child", `<group name="cpus*" yang="` + shapeMod + `:cpus/cpu">
cpu {{ id | to_int }}
<group name="load**" yang="` + shapeMod + `:cpus/cpu/load">
 load {{ pct | to_int | _start_ }}
</group>
</group>
`, "cpu 1\n load 5\n load 30\ncpu 2\n load 6\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture{template: tc.template, schema: shapeSchema, samples: map[string]string{"a": tc.sample}}
			if res := gate2(t, f); !res.Passed {
				t.Fatalf("want pass, got:\n%s", describe(res.Failures))
			}
		})
	}
}

// A child group bound to a container in a list entry, under a parent group
// that isn't bound: its records saved in one parent record are of one
// instance, so two of them there are a list where the container is.
func TestGate2ContainerChildOfUnboundParent(t *testing.T) {
	tmpl := `<group name="cpus*">
cpu {{ id | to_int }}
<group name="load" yang="` + shapeMod + `:cpus/cpu/load">
 load {{ pct | to_int }}
</group>
</group>
`
	f := fixture{template: tmpl, schema: shapeSchema, samples: map[string]string{"a": "cpu 1\n load 5\ncpu 2\n load 6\n"}}
	// The parent isn't bound, so gate 2 wants it covered: bind it to the
	// list, and the child to the container in its entries.
	f.template = strings.Replace(tmpl, `<group name="cpus*">`, `<group name="cpus*" yang="`+shapeMod+`:cpus/cpu">`, 1)
	if res := gate2(t, f); !res.Passed {
		t.Fatalf("want pass, got:\n%s", describe(res.Failures))
	}

	// ParseWithValidation, where an unbound parent is allowed.
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "cpu 1\n load 5\n load 30\ncpu 2\n load 6\n"}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{shapeMod: shapeSchema}}})
	if err != nil {
		t.Fatal(err)
	}
	vr := pr.ValidationResults["load[0]"]
	if vr == nil || vr.Valid || len(vr.Errors) != 1 || !strings.Contains(vr.Errors[0].Message, "Container 'load' is a list of 2 entries in the results at 'cpus.load'") {
		t.Fatalf("want load[0] to fail as a list where container load is, got %+v", pr.ValidationResults)
	}
	if vr := pr.ValidationResults["load[1]"]; vr == nil || !vr.Valid {
		t.Fatalf("want load[1] (one record) valid, got %+v", vr)
	}

	// With "load**" the two records merge into one dict: valid.
	ct, err = gottp.CompileTemplate(strings.Replace(tmpl, `name="load"`, `name="load**"`, 1))
	if err != nil {
		t.Fatal(err)
	}
	pr, err = ct.ParseWithValidation(gottp.Inputs{"Default_Input": "cpu 1\n load 5\n load 30\ncpu 2\n load 6\n"}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{shapeMod: shapeSchema}}})
	if err != nil {
		t.Fatal(err)
	}
	for k, vr := range pr.ValidationResults {
		if !vr.Valid {
			t.Errorf("merged: want %s valid, got %v", k, vr.Errors)
		}
	}
}

// A leaf has one value: a list of values (joinmatches) where the schema
// has a leaf, not a leaf-list, fails, naming the path.
func TestGate2LeafGivenAList(t *testing.T) {
	tmpl := `<group name="system" yang="` + shapeMod + `:system">
hostname {{ name }}
 mtu {{ mtu | to_int | joinmatches }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\n mtu 1500\n mtu 99\n"}})
	wantYANGError(t, res, shapeMod+":system", "mtu", "is a leaf, which holds one value, but its value is a list of 2 values")
	if res := gate2(t, fixture{template: tmpl, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\n mtu 1500\n"}}); !res.Passed {
		t.Fatalf("one value: want pass, got:\n%s", describe(res.Failures))
	}
}

// Nothing gate 2 can't judge passes silently (#682 re-review): records of
// a group bound to a container saved where its instances can't be told
// apart are a warning, which fails gate 2; a path ending in a dynamic
// segment has its instances checked at each key.
func TestGate2ContainerUnjudgeableOrDynamic(t *testing.T) {
	anon := `<group yang="` + shapeMod + `:system">
hostname {{ name }}
</group>
`
	res := gate2(t, fixture{template: anon, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\nhostname r2\n"}})
	fs := wantGate2Fail(t, res, parser.RuleYANGWarning)
	if !strings.Contains(fs[0].Message, "Container 'system' at '_anonymous_'") || !strings.Contains(fs[0].Message, "can't be checked for one instance") {
		t.Errorf("want the can't-be-checked warning, got %s", fs[0].Message)
	}
	if res := gate2(t, fixture{template: anon, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\n"}}); !res.Passed {
		t.Fatalf("anonymous, one record: want pass, got:\n%s", describe(res.Failures))
	}

	dyn := `<group name="sys.{{ name }}" yang="` + shapeMod + `:system">
hostname {{ name }} mtu {{ mtu | to_int }}
</group>
`
	res = gate2(t, fixture{template: dyn, schema: shapeSchema, samples: map[string]string{"a": "hostname r1 mtu 5\nhostname r1 mtu 6\n"}})
	wantYANGError(t, res, shapeMod+":system", "", "Container 'system' is a list of 2 entries in the results at 'sys.r1'")
	if res := gate2(t, fixture{template: dyn, schema: shapeSchema, samples: map[string]string{"a": "hostname r1 mtu 5\nhostname r2 mtu 6\n"}}); !res.Passed {
		t.Fatalf("dynamic, a record per key: want pass, got:\n%s", describe(res.Failures))
	}
}

// A path with a null segment ('_') merges each record into the one dict
// at the path before it (the results for "_"), so its records are one
// instance of the container, judged there (#682 round 3, B-1). "a._" and
// "a*._" also leave a "_" key in that dict, which is reported (#709): it
// is the only finding.
func TestGate2ContainerNullPathMerges(t *testing.T) {
	for _, name := range []string{"_", "a._", "a*._"} {
		t.Run(name, func(t *testing.T) {
			tmpl := `<group name="` + name + `" yang="` + shapeMod + `:system">
hostname {{ name | _start_ }}
domain {{ domain | _start_ }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\ndomain x\n"}})
			if name == "_" {
				if !res.Passed {
					t.Fatalf("want pass, got:\n%s", describe(res.Failures))
				}
				return
			}
			wantNullKey(t, res, shapeMod+":system", name, 1)
		})
	}
}

// The can't-be-checked warning names the groups that saved the records
// (#682 round 3, N-1).
func TestGate2ContainerUnjudgeableNamesTheGroups(t *testing.T) {
	tmpl := `<group yang="` + shapeMod + `:system">
hostname {{ name }}
</group>
<group yang="` + shapeMod + `:system">
domain {{ domain }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: shapeSchema, samples: map[string]string{"a": "hostname r1\ndomain x\n"}})
	fs := wantGate2Fail(t, res, parser.RuleYANGWarning)
	if !strings.Contains(fs[0].Message, "; 2 unnamed groups saved 2 records there") {
		t.Errorf("want the warning to name the groups, got %s", fs[0].Message)
	}
}
