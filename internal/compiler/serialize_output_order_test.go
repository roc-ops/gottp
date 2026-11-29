package compiler

import (
	"reflect"
	"testing"
)

// TestLoadFillsOutputSettingOrder: a template saved before SettingOrder
// existed (gottp v0.1.13 and earlier) gets one when it loads, so a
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
	// As v0.1.13 saved it.
	o.SettingOrder = nil
	o.FuncAttrs = []string{"macro", "functions"}
	for _, format := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
		data, err := SaveCompiledTemplateToBytes(ct, format)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadCompiledTemplateFromBytes(data, format)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"macro", "functions", "deepdiff", "name", "traverse"}
		if got := loaded.Outputs[0].SettingOrder; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: SettingOrder %q, want %q", format, got, want)
		}
	}
}
