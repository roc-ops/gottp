package parser_test

import (
	"strings"
	"testing"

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
		{"list for container", "host r1 mtu 1500\nhost r2 mtu 1400\n", sysPath, "", "names container 'system', which holds one instance, but the group has 2 records"},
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
