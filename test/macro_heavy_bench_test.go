package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// macroHeavyTemplate is a template whose group and match macros do what
// macros commonly do on every record: dict reads by literal and variable
// keys, list indexing and slicing, string formatting with %, format and
// str(), len, a type check and a loop.
const macroHeavyTemplate = `<macro>
KEYS = ["intf", "desc", "vlan"]
def norm(data):
    return data.upper()
def m(data):
    parts = data["intf"].split("/")
    data["slot"] = parts[0][-1]
    data["port"] = int(parts[-1])
    data["short"] = data["intf"][:2] + parts[-1]
    data["label"] = "%s-%s:%d" % (data["intf"], data.get("desc", ""), data["port"])
    data["key"] = "{}|{}".format(data["intf"], data["vlan"])
    data["dump"] = str([data["port"], data["slot"]])
    n = 0
    for k in KEYS:
        if k in data and type(data[k]) == str:
            n += len(data[k])
    data["n"] = n
    if data["port"] % 2 == 0:
        data["even"] = True
    return data
</macro>
<group name="intf" macro="m">
interface {{ intf | macro("norm") }}
 description {{ desc | ORPHRASE }}
 switchport access vlan {{ vlan }}
</group>`

func macroHeavyInput(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "interface Gi1/0/%d\n description port %d uplink\n switchport access vlan %d\n", i, i, 100+i%50)
	}
	return b.String()
}

// BenchmarkParseMacroHeavy parses 2,000 records through macroHeavyTemplate.
func BenchmarkParseMacroHeavy(b *testing.B) {
	ct, err := gottp.CompileTemplate(macroHeavyTemplate)
	if err != nil {
		b.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": macroHeavyInput(2000)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(inputs, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseMacroHeavySandbox is BenchmarkParseMacroHeavy with the
// Sandbox option, which adds step and time limits to every macro call.
func BenchmarkParseMacroHeavySandbox(b *testing.B) {
	ct, err := gottp.CompileTemplateWithOptions(macroHeavyTemplate, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		b.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": macroHeavyInput(2000)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(inputs, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// macroJSTemplate is a JavaScript group macro of what macros commonly do
// on every record.
const macroJSTemplate = `<macro name="m" language="javascript">
function m(data) {
    var parts = data["intf"].split("/");
    data["port"] = parseInt(parts[parts.length-1]);
    data["label"] = [data["intf"], data["desc"], data["vlan"]].join("-");
    return data;
}
</macro>
<group name="intf" macro="m">
interface {{ intf }}
 description {{ desc | ORPHRASE }}
 switchport access vlan {{ vlan }}
</group>`

// BenchmarkParseMacroJS parses 500 records through macroJSTemplate
// without the Sandbox: a JavaScript macro call costs nothing for the
// Sandbox's stops and memory checks (#952 review r952p M3).
func BenchmarkParseMacroJS(b *testing.B) {
	ct, err := gottp.CompileTemplate(macroJSTemplate)
	if err != nil {
		b.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": macroHeavyInput(500)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(inputs, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}
