package test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// resub looks only its old argument up among the template variables, as
// TTP's resub does (_ttp_["vars"].get(old, old)); new is literal, by
// position or keyword.
func TestResubLooksUpOnlyOld(t *testing.T) {
	for _, c := range []struct{ call, data, want string }{
		{"resub(old='1', new='A')", "ip 10.0.0.1\n", `[{"g":{"v":"A0.0.0.1"}}]`},
		{"resub(old='A', new='x')", "ip Z0\n", `[{"g":{"v":"x0"}}]`},
	} {
		ct, err := gottp.CompileTemplate("<vars>\nA = \"Z\"\n</vars>\n<group name=\"g\">\nip {{ v | " + c.call + " }}\n</group>\n")
		if err != nil {
			t.Fatal(err)
		}
		r, err := ct.Parse(gottp.Inputs{"Default_Input": c.data}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(r); string(b) != c.want {
			t.Errorf("%s: %s, want %s", c.call, b, c.want)
		}
	}
}
