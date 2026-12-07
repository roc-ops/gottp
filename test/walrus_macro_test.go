package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// A macro may use the walrus operator, :=, with Python's semantics: in a
// condition, in a comprehension (binding the function's name), and at
// the block's top level, where it defines a macro (#407). The expected
// result is Python TTP 0.10.1's.
func TestMacroWalrus(t *testing.T) {
	tpl := `<macro>
def split_kv(data):
    if (eq := data.find("=")) >= 0:
        return data[:eq], {"key": data[:eq], "val": data[eq + 1:]}
    return data, {"key": data, "val": None}

def tally(data):
    seen = [w for w in data.split(",") if (last := w.strip())]
    return data, {"count": len(seen), "last": last}

(upper := lambda data: data.upper())
</macro>

<group name="kv">
set {{ pair | macro("split_kv") }} {{ items | macro("tally") }} {{ name | macro("upper") }}
</group>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "set a=1 x,y,z host\nset b x host2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(res)
	want := `[{"kv":[{"count":3,"items":"x,y,z","key":"a","last":"z","name":"HOST","pair":"a","val":"1"},{"count":1,"items":"x","key":"b","last":"x","name":"HOST2","pair":"b","val":null}]}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A walrus in a generator expression fails the macro block's compile:
// gottp computes the generator as a list, which would leave the name bound
// to another item than Python's generator does (#407).
func TestMacroWalrusInGeneratorRefused(t *testing.T) {
	tpl := "<macro>\ndef m(data):\n    if any((w := c).isdigit() for c in data):\n        return w\n    return data\n</macro>\n<group name=\"g\">\nv {{ x | macro(\"m\") }}\n</group>"
	ct, err := gottp.CompileTemplate(tpl)
	if err == nil {
		_, err = ct.Parse(gottp.Inputs{"Default_Input": "v ab1c2\n"}, nil, nil)
	}
	warns := ""
	if ct != nil {
		warns = strings.Join(ct.GetWarnings(), "\n")
	}
	if !strings.Contains(warns+errString(err), "generator expression") {
		t.Errorf("err = %v, warnings %q: want the generator expression refusal", err, warns)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
