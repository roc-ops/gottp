package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #704: a "**" path merges its records into one dict, the first value of
// a field winning. Gate 2 judges the merged result as saved, so a value
// the merge dropped can't fail it, and every value the output holds is
// still checked.

// mergeTop binds a "**" group to the container system; each line starts
// a record, which merges into the one dict at 'system'.
const mergeTop = `<group name="system**" yang="` + shapeMod + `:system">
hostname {{ name | _start_ }}
mtu {{ mtu | to_int | _start_ }}
</group>
`

// mergeNested binds a "**" child group to the container load in each
// entry of the list cpu.
const mergeNested = `<group name="cpus*" yang="` + shapeMod + `:cpus/cpu">
cpu {{ id | to_int }}
<group name="load**" yang="` + shapeMod + `:cpus/cpu/load">
 load {{ pct | to_int | _start_ }}
</group>
</group>
`

// mergeTree is mergeTop with a child group, so the group parses as a
// tree: the child's records save into the merged dict.
const mergeTree = `<group name="system**" yang="example-os-1-2-3-a-show-interfaces-brief:system">
host {{ name | _start_ }}
mtu {{ mtu | to_int | _start_ }}
<group name="limits">
  limit {{ mtu | to_int }}
</group>
</group>
`

// mergeUnboundParent has the "**" child under a parent that isn't bound.
var mergeUnboundParent = strings.Replace(mergeNested, `<group name="cpus*" yang="`+shapeMod+`:cpus/cpu">`, `<group name="cpus*">`, 1)

func TestGate2MergeDroppedValuePasses(t *testing.T) {
	for _, tc := range []struct{ name, template, schema, sample string }{
		{"top", mergeTop, shapeSchema, "hostname r1\nmtu 5\nmtu 99999\n"},
		{"top type", mergeTop, shapeSchema, "hostname r1\nmtu 5\nmtu abc\n"},
		{"nested", mergeNested, shapeSchema, "cpu 1\n load 5\n load 500\ncpu 2\n load 6\n"},
		{"tree", mergeTree, sysSchema, "host r1\nmtu 5\nmtu 99999\n  limit 7\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: tc.schema, samples: map[string]string{"a": tc.sample}})
			if !res.Passed {
				t.Fatalf("want pass, got:\n%s", describe(res.Failures))
			}
		})
	}
}

func TestGate2MergeBadValueInOutputFails(t *testing.T) {
	for _, tc := range []struct {
		name, template, schema, sample, path, field, msg string
	}{
		{"top first record bad", mergeTop, shapeSchema, "hostname r1\nmtu 99999\nmtu 5\n", shapeMod + ":system", "mtu", "out of range"},
		{"top first record wrong type", mergeTop, shapeSchema, "hostname r1\nmtu abc\nmtu 5\n", shapeMod + ":system", "mtu", "expected int16"},
		{"top later record bad, not dropped", mergeTop, shapeSchema, "hostname r1\nmtu 99999\n", shapeMod + ":system", "mtu", "out of range"},
		{"nested first record bad", mergeNested, shapeSchema, "cpu 1\n load 5\ncpu 2\n load 500\n load 6\n", shapeMod + ":cpus/cpu/load", "pct", "out of range"},
		{"tree child value bad", mergeTree, sysSchema, "host r1\nmtu 5\n  limit 99999\nmtu 6\n", sysPath + "/limits", "mtu", "out of range"},
		{"tree later record bad, not dropped", mergeTree, sysSchema, "host r1\nmtu 99999\n", sysPath, "mtu", "out of range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: tc.schema, samples: map[string]string{"a": tc.sample}})
			wantYANGError(t, res, tc.path, tc.field, tc.msg)
		})
	}
}

// ParseWithValidation judges the merged result too, for a top group and
// for a nested one under a parent that isn't bound.
func TestParseWithValidationMergeJudgesOutput(t *testing.T) {
	opts := &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{shapeMod: shapeSchema}}}
	for _, tc := range []struct {
		name, template, good, bad, key string
	}{
		{"top", mergeTop, "hostname r1\nmtu 5\nmtu 99999\n", "hostname r1\nmtu 99999\nmtu 5\n", "system**"},
		{"nested", mergeUnboundParent, "cpu 1\n load 5\n load 500\n", "cpu 1\n load 500\n load 5\n", "load**[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.template)
			if err != nil {
				t.Fatal(err)
			}
			pr, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": tc.good}, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if vr := pr.ValidationResults[tc.key]; vr == nil || !vr.Valid {
				t.Fatalf("dropped value: want %s valid, got %+v", tc.key, pr.ValidationResults)
			}
			pr, err = ct.ParseWithValidation(gottp.Inputs{"Default_Input": tc.bad}, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			vr := pr.ValidationResults[tc.key]
			if vr == nil || vr.Valid || len(vr.Errors) != 1 || !strings.Contains(vr.Errors[0].Message, "out of range") {
				t.Fatalf("value in the output: want one out-of-range error for %s, got %+v", tc.key, pr.ValidationResults)
			}
		})
	}
}
