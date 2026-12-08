package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// PR #179 review: YANG validation sees a record's path variables, which
// forming its path removes from the record.
const pathVarCPUModule = `module t-cpu {
  namespace "urn:t:cpu"; prefix cpu;
  container show { list cpu { key id; leaf id { type uint8; } leaf load { type uint8; } } }
}`

func TestYANGSeesPathVariablesFlatGroup(t *testing.T) {
	tmpl := `<group name="cpu.{{ id }}" yang="t-cpu:show/cpu">
CPU {{ id | to_int }} load {{ load | to_int }}
</group>`
	valid, errs, warns := parseWithYANG(t, tmpl, "CPU 300 load 5\n", pathVarCPUModule, "cpu.{{ id }}")
	requireYANGError(t, valid, errs, warns, "Field 'id' value is out of range")
	valid, errs, warns = parseWithYANG(t, tmpl, "CPU 3 load 5\n", pathVarCPUModule, "cpu.{{ id }}")
	requireYANGValid(t, valid, errs, warns)
}

func TestYANGSeesPathVariablesGroupWithChildren(t *testing.T) {
	tmpl := `<group name="cpu.{{ id }}" yang="t-cpu:show/cpu">
CPU {{ id | to_int }} load {{ load | to_int }}
<group name="info">
 info {{ text }}
</group>
</group>`
	valid, errs, warns := parseWithYANG(t, tmpl, "CPU 300 load 5\n info x\n", pathVarCPUModule, "cpu.{{ id }}")
	requireYANGError(t, valid, errs, warns, "Field 'id' value is out of range")
}

func TestYANGSeesPathVariablesChildGroup(t *testing.T) {
	tmpl := `<group name="dev">
Device {{ name }}
<group name="cpu.{{ id }}" yang="t-cpu:show/cpu">
 CPU {{ id | to_int }} load {{ load | to_int }}
</group>
</group>`
	valid, errs, warns := parseWithYANG(t, tmpl, "Device r1\n CPU 300 load 5\n", pathVarCPUModule, "cpu.{{ id }}[0]")
	requireYANGError(t, valid, errs, warns, "Field 'id' value is out of range")
}

// #713 round 3: keys that differ only in form ("03", "3") are one list
// key. Without DynamicPathKeyToInt they are two entries of the results
// with one key, which a finding says. With it they are one key of the
// results, and the second record there fails the parse, as TTP drops the
// records (so nothing passes silently).
func TestYANGPathVarKeysOneKey(t *testing.T) {
	tmpl := `<group name="cpu.{{ id }}" yang="t-cpu:show/cpu">
CPU {{ id }} load {{ load | to_int }}
</group>`
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	parse := func(in string, toInt bool) (*yang.ValidationResult, error) {
		res, err := ct.ParseWithValidation(gottp.Inputs{"_root_template_": in}, nil,
			&gottp.ParseOptions{DynamicPathKeyToInt: toInt, YANGModules: &gottp.YANGModules{Modules: map[string]string{"m": pathVarCPUModule}}})
		if err != nil {
			return nil, err
		}
		return res.ValidationResults["cpu.{{ id }}"], nil
	}
	vr, err := parse("CPU 03 load 5\nCPU 3 load 6\n", false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range append(append([]*yang.ValidationError(nil), vr.Errors...), vr.Warnings...) {
		found = found || strings.Contains(e.Message, "repeats the key")
	}
	if !found {
		t.Errorf("want a repeated-key finding, got errors %v warnings %v", vr.Errors, vr.Warnings)
	}
	if vr, err := parse("CPU 4 load 5\nCPU 3 load 6\n", false); err != nil || !vr.Valid || len(vr.Warnings) > 0 {
		t.Errorf("distinct keys: want valid, got %v %+v", err, vr)
	}
	if _, err := parse("CPU 03 load 5\nCPU 3 load 6\n", true); err == nil || !strings.Contains(err.Error(), "dynamic_path_key_to_int") {
		t.Errorf("DynamicPathKeyToInt: want the parse to fail on the second record at one key, got %v", err)
	}
	if vr, err := parse("CPU 4 load 5\nCPU 3 load 6\n", true); err != nil || !vr.Valid || len(vr.Warnings) > 0 {
		t.Errorf("DynamicPathKeyToInt, distinct keys: want valid, got %v %+v", err, vr)
	}
}
