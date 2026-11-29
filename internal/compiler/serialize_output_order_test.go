package compiler

import (
	"reflect"
	"testing"
)

// TestLoadFillsOutputSettingOrder: a template saved before SettingOrder
// existed (gottp v0.1.14 and earlier, without FuncAttrs; unreleased builds
// with FuncAttrs of tag attributes only) gets one when it loads, so a
// traverse= attribute and a deepdiff in the tag's body, which its FuncAttrs
// (tag attributes only) didn't list, still run: after the FuncAttrs, in
// sorted order.
func TestLoadFillsOutputSettingOrder(t *testing.T) {
	ct, err := CompileText(`<group name="x">
interface {{ intf }}
</group>
<output name="o" traverse="x" macro="m" functions="traverse('x')">
deepdiff = "before, add_field='diff'"
</output>
<macro>
def m(data):
    return data
</macro>
`)
	if err != nil {
		t.Fatal(err)
	}
	o := ct.Outputs[0]
	if want := []string{"name", "traverse", "macro", "functions", "deepdiff"}; !reflect.DeepEqual(o.SettingOrder, want) {
		t.Fatalf("SettingOrder %q, want %q", o.SettingOrder, want)
	}
	for _, c := range []struct {
		name      string
		funcAttrs []string
		want      []string
	}{
		// As an unreleased build with FuncAttrs saved it.
		{"funcattrs", []string{"macro", "functions"}, []string{"macro", "functions", "deepdiff", "name", "traverse"}},
		// As v0.1.14 and earlier saved it: no FuncAttrs, so functions
		// and macro in MacroBeforeFunctions order, then the rest sorted.
		{"release", nil, []string{"functions", "macro", "deepdiff", "name", "traverse"}},
	} {
		o.SettingOrder = nil
		o.FuncAttrs = c.funcAttrs
		o.MacroBeforeFunctions = false
		for _, format := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
			data, err := SaveCompiledTemplateToBytes(ct, format)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadCompiledTemplateFromBytes(data, format)
			if err != nil {
				t.Fatal(err)
			}
			if got := loaded.Outputs[0].SettingOrder; !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s %s: SettingOrder %q, want %q", c.name, format, got, c.want)
			}
		}
	}
}
