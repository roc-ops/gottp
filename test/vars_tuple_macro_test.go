package test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestMacroVarsTuple: a <vars> tuple is a tuple in a macro's
// _ttp_["vars"], as in Python TTP, also in a saved template; a Parse vars
// value of the name is a Go value, whose slices are lists (#355).
func TestMacroVarsTuple(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<vars>
tv = ('a', 'b')
d = {'t': ('x',), 'l': ['y']}
</vars>
<macro>
def m(data):
    data["tv"] = str(_ttp_["vars"]["tv"])
    data["d"] = str(_ttp_["vars"]["d"])
    data["isT"] = isinstance(_ttp_["vars"]["tv"], tuple)
    return data
</macro>
<group name="g" macro="m">
i {{ a }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"g":{"a":"x","d":"{'l': ['y'], 't': ('x',)}","isT":true,"tv":"('a', 'b')"}}]`
	check := func(name string, ct *gottp.CompiledTemplate, vars gottp.Vars, want string) {
		t.Helper()
		got, err := ct.Parse(gottp.Inputs{"Default_Input": "i x\n"}, vars, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b, _ := json.Marshal(got); string(b) != want {
			t.Errorf("%s: result %s, want %s", name, b, want)
		}
	}
	check("compiled", ct, nil, want)
	check("Parse vars", ct, gottp.Vars{"tv": []interface{}{"a", "b"}}, `[{"g":{"a":"x","d":"{'l': ['y'], 't': ('x',)}","isT":false,"tv":"['a', 'b']"}}]`)
	for _, f := range []gottp.SerializationFormat{gottp.FormatJSON, gottp.FormatYAML, gottp.FormatGob} {
		data, err := gottp.SaveCompiledTemplateToBytes(ct, f)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := gottp.LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		check(fmt.Sprintf("saved as %v", f), loaded, nil, want)
	}
}
