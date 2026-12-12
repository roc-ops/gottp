package comparison

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/parser"
)

// ttpExportCases are templates using gottp-only features (column(), ADR
// 0007, and yang=) with input whose values sit under their headers, so
// gottp's column check passes every row.
var ttpExportCases = []struct {
	name, template, data string
}{
	{
		name: "flat table",
		template: `<group name="neighbors*">
{{ ip | IP | _start_ | column("Address") }}  {{ age | DIGIT | column("Age (sec)") }}  {{ mac | column('Hardware Addr') }}  {{ state | upper | column("State") }}
</group>`,
		data: `Address          Age (sec)  Hardware Addr   State
192.0.2.10       120        aaaa.bbbb.0001  reach
192.0.2.11       5          aaaa.bbbb.0002  stale
198.51.100.7     -          aaaa.bbbb.0003  reach
`,
	},
	{
		name: "nested groups with yang= bindings",
		template: `<group name="devices*" yang="example-ports:devices/device">
device {{ host | _start_ }}
<group name="ports*" yang="example-ports:devices/device/port">
{{ port | re("Gi\\S+") | _start_ | column("Port") }}    {{ status | column("Status") }}  {{ desc | ORPHRASE | column("Description") }}
</group>
</group>`,
		data: `device edge-1.example.net
Port   Status  Description
Gi1    up      uplink to core
Gi2    down    spare
device edge-2.example.net
Port   Status  Description
Gi1    up      uplink
`,
	},
	{
		name: "joinmatches and other functions kept",
		template: `<group name="routes*">
{{ prefix | PREFIX | _start_ }} via {{ hop | IP | column( 'Next hop' ) | joinmatches(",") }}
    via {{ hop | IP | joinmatches(",") }}
</group>`,
		data: `Prefix            Next hop
203.0.113.0/24    via 192.0.2.1
    via 192.0.2.2
198.51.100.0/24   via 192.0.2.3
`,
	},
}

// The Python TTP export of a template with gottp-only features runs in
// Python TTP with no function error and no exit, and Python TTP gives the
// same output as gottp does on the export; on input whose values sit under
// their headers, gottp gives that output on the original template too.
func TestTTPExportRunsInPythonTTP(t *testing.T) {
	requirePythonTTP(t)
	for _, tc := range ttpExportCases {
		t.Run(tc.name, func(t *testing.T) {
			exported, warnings, err := parser.ExportTTP([]byte(tc.template))
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) == 0 {
				t.Fatal("no warning")
			}

			// The original fails in Python TTP, so this test would see it.
			if out, stderr := runPythonTTPLogged(t, tc.template, tc.data); !strings.Contains(stderr, "match variable function 'column' failed") && len(bytes.TrimSpace(out)) != 0 {
				t.Fatalf("Python TTP ran the original with no column error or exit:\n%s\n%s", out, stderr)
			}

			out, stderr := runPythonTTPLogged(t, string(exported), tc.data)
			for _, bad := range []string{"failed", "Failed", "Traceback", "unknown", "Exiting"} {
				if strings.Contains(stderr, bad) {
					t.Fatalf("Python TTP logged %q running the export:\n%s\nexport:\n%s", bad, stderr, exported)
				}
			}
			var pyResult any
			if err := json.Unmarshal(out, &pyResult); err != nil {
				t.Fatalf("Python TTP output: %v\n%q\nstderr:\n%s", err, out, stderr)
			}

			exportResult := parseGottp(t, string(exported), tc.data)
			if equal, diff := compareResults(pyResult, []any{exportResult}, false); !equal {
				t.Errorf("Python TTP and gottp differ on the export:\n%s", diff)
			}
			if equal, diff := compareResults([]any{parseGottp(t, tc.template, tc.data)}, []any{exportResult}, false); !equal {
				t.Errorf("gottp's output on the original and on the export differ (the column check should pass every row):\n%s", diff)
			}
		})
	}
}

// runPythonTTPLogged runs Python TTP on template and data as
// python_runner.py does, and returns its stdout and its log (stderr). A
// SystemExit inside TTP ends it with no output.
func runPythonTTPLogged(t *testing.T, template, data string) ([]byte, string) {
	t.Helper()
	root, err := getProjectRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pythonBin(), filepath.Join(root, "test", "comparison", "python_runner.py"), "--template", template, "--data", data)
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), stderr.String() + "\nfailed: " + err.Error()
	}
	return stdout.Bytes(), stderr.String()
}

// parseGottp parses data with template as the parser library does: the
// template text as it is, data as Default_Input.
func parseGottp(t *testing.T, template, data string) any {
	t.Helper()
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
