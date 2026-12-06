package comparison

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestEmptyInput compares an empty (0-byte) input, and inputs with no
// text but a line break, with Python TTP's ttp(data=...) (#470). TTP's
// constructor adds no input for "", so the result is []; "\n" is an input
// with one empty line, and gives {}. gottp's Default_Input is ttp(data=...).
// RunComparison can't run these: python_runner.py and runGoTTP both leave
// out empty data.
func TestEmptyInput(t *testing.T) {
	requirePythonTTP(t)
	templates := map[string]string{
		"group": "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n",
		// A default() on the start line gives a record of defaults for an
		// input the group doesn't match: an empty input has none.
		"defaults":  "<group name=\"e*\">\n{{ ip }} {{ kind }} {{ tag | default(\"\") }}\n</group>\n",
		"top level": "hostname {{ host }}\n",
	}
	for tname, tmpl := range templates {
		for _, data := range []string{"", "\n", "\n\n", " "} {
			t.Run(tname+"/"+jsonString(data), func(t *testing.T) {
				arg, _ := json.Marshal([]string{tmpl, data})
				cmd := pythonScriptCmd(t, "import json, sys\nfrom ttp import ttp\nt, d = json.loads(sys.argv[1])\np = ttp(data=d, template=t)\np.parse()\nprint(json.dumps(p.result()))\n")
				cmd.Args = append(cmd.Args, string(arg))
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("python ttp: %v", err)
				}
				var py any
				if err := json.Unmarshal(out, &py); err != nil {
					t.Fatalf("python ttp output: %v\n%s", err, out)
				}
				ct, err := gottp.CompileTemplate(tmpl)
				if err != nil {
					t.Fatal(err)
				}
				got, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				if equal, diff := compareResults(py, []any{got}, false); !equal {
					t.Errorf("Python TTP %s, gottp:\n%s", out, diff)
				}
			})
		}
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
