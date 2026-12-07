package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// A JSON var beyond int64 is a *big.Int (PR D, #208); a uint64 leaf takes
// it when it fits and rejects it when it doesn't, as TTP does.
func TestYANGUint64FromWideJSONVar(t *testing.T) {
	mods := &gottp.YANGModules{Modules: map[string]string{"t": `module t {
  namespace "urn:t"; prefix t;
  container c { leaf x { type string; } leaf n { type uint64; } }
}`}}
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"18446744073709551615", true},
		{"18446744073709551616", false},
		{"-1", false},
	} {
		tpl := `<vars load="json">{"big": ` + tc.value + `}</vars>
<group name="g" yang="t:c">
x {{ x }}
{{ n | set("big") }}
</group>`
		ct, err := gottp.CompileTemplate(tpl)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "x 1\n"}, nil, &gottp.ParseOptions{YANGModules: mods})
		if err != nil {
			t.Fatal(err)
		}
		vr := res.ValidationResults["g"]
		if vr == nil || vr.Valid != tc.valid {
			t.Errorf("n=%s: want valid=%v, got %+v", tc.value, tc.valid, describeVR(vr))
		}
	}
}
