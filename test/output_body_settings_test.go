package test

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp"
)

// An <output>'s body settings (#101) survive saving and loading the
// compiled template: strict = False stays a bool, headers a list, and
// is_equal's tag_load the body's dict.
func TestOutputBodySettingsSaveLoad(t *testing.T) {
	for name, c := range map[string]struct {
		template string
		want     interface{}
	}{
		// strict = False: the missing path x gives an empty table, not an
		// error.
		"strict": {`<group name="g">
i {{ n }}
</group>
<output>
format = "table"
path = "x"
strict = False
headers = ["n"]
</output>
`, []interface{}{[]interface{}{"n"}}},
		// is_equal compares the group's records with the body's dict.
		"is_equal": {`<group name="g" output="chk">
i {{ n }}
</group>
<output name="chk" functions="is_equal">
g = [{"n": "a"}, {"n": "b"}]
</output>
`, []interface{}{[]interface{}{map[string]interface{}{"output_name": "chk", "output_description": "None", "is_equal": true}}}},
		// A yaml list body is tag_load too: is_equal compares with it.
		"is_equal_list": {`<group name="g">
i {{ n }}
</group>
<output load="yaml" functions="is_equal">
- g:
  - n: a
  - n: b
</output>
`, map[string]interface{}{"output_name": nil, "output_description": "None", "is_equal": true}},
		// missing = 0 fills the table's cells with the int.
		"missing_int": {`<group name="g">
i {{ n | _start_ }} {{ m }}
i {{ n | _start_ }}
</group>
<output>
format = "table"
path = "g"
headers = ["m", "n"]
missing = 0
</output>
`, []interface{}{[]interface{}{"m", "n"}, []interface{}{0, "a"}, []interface{}{0, "b"}}},
	} {
		t.Run(name, func(t *testing.T) {
			testOutputBodySaveLoad(t, c.template, c.want)
		})
	}
}

func testOutputBodySaveLoad(t *testing.T, template string, want interface{}) {
	inputs := gottp.Inputs{"Default_Input": "i a\ni b\n"}
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %#v, want %#v", got, want)
	}
	for _, format := range []string{"gob", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			data, err := gottp.SaveCompiledTemplate(ct, format)
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			loaded, err := gottp.LoadCompiledTemplate(data, format)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			got, err := loaded.Parse(inputs, nil, nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("after a %s round trip: %#v, want %#v", format, got, want)
			}
		})
	}
}
