package test

// Differential tests for returner="file", returner="syslog" and
// format="excel" (#254): each template runs through gottp and through
// Python TTP 0.10.1 (GOTTP_PYTHON), each in its own temporary working
// directory, and the files written (or the syslog messages sent to a local
// UDP listener) must be the same. The excel workbooks are compared cell by
// cell, as openpyxl reads them, which needs openpyxl in GOTTP_PYTHON's
// environment.

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	_ "github.com/roc-ops/gottp/excel"
)

// ttpRunScript runs a template through Python TTP in a working directory
// and prints {"error": ...}: the exception parse raised, or null.
const ttpRunScript = `
import json, os, sys
from ttp import ttp
spec = json.loads(sys.argv[1])
os.chdir(spec["cwd"])
out = {"error": None}
try:
    p = ttp(data=spec["data"], template=spec["template"], vars=spec.get("vars") or {}, log_level="CRITICAL")
    p.parse()
except BaseException as e:
    out["error"] = type(e).__name__ + ": " + str(e)
sys.stdout.write(json.dumps(out))
`

func needPython(t *testing.T) string {
	t.Helper()
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python TTP 0.10.1")
	}
	return py
}

// runTTPIn runs template through Python TTP with cwd as its working
// directory. It returns the error parse raised, or "".
func runTTPIn(t *testing.T, py, cwd, template, data string, vars map[string]interface{}) string {
	t.Helper()
	spec, _ := json.Marshal(map[string]interface{}{"cwd": cwd, "template": template, "data": data, "vars": vars})
	cmd := exec.Command(py, "-I", "-c", ttpRunScript, string(spec))
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	var res struct {
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("python output %q: %v", out.String(), err)
	}
	if res.Error == nil {
		return ""
	}
	return *res.Error
}

// runGottpIn runs template through gottp's Python-style API with cwd as
// the working directory. It returns the error, or "".
func runGottpIn(t *testing.T, cwd, template, data string, vars map[string]interface{}) string {
	t.Helper()
	t.Chdir(cwd)
	p := gottp.NewParser()
	if err := p.AddTemplate(template); err != nil {
		return err.Error()
	}
	p.AddInput(data, "Default_Input")
	if vars != nil {
		p.AddVars(vars)
	}
	if err := p.Parse(); err != nil {
		return err.Error()
	}
	return ""
}

// dirFiles returns every file under dir, by slash path, with its bytes.
func dirFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// returnerData has two interface records whose keys TTP keeps in sorted
// order once the srt macro has rebuilt them (gottp sorts dict keys; TTP
// keeps insertion order), with text that exercises quoting and escapes.
const returnerData = `interface Gi1/1
 description it's "uplink" é中
 mtu 1500
interface Gi1/2
 mtu 9000
`

const returnerGroup = `<macro>
def srt(data):
    out = []
    for r in data:
        out.append({"g": [{k: i[k] for k in sorted(i)} for i in r["g"]]})
    return out
</macro>
<group name="g">
interface {{ name }}
 description {{ desc | ORPHRASE }}
 mtu {{ mtu | to_int }}
</group>
`

// TestFileReturnerMatchesTTP compares the files returner="file" writes
// with Python TTP's, for each formatter, and its url and filename
// handling.
func TestFileReturnerMatchesTTP(t *testing.T) {
	py := needPython(t)
	stamp := regexp.MustCompile(`\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}`)
	cases := []struct {
		name   string
		output string
		vars   map[string]interface{}
		// timestamped: the file names hold the time (compared with the
		// time masked).
		timestamped bool
		// knownIssue: the formatter's text differs from TTP's (an open
		// issue), though the returner writes it as it is.
		knownIssue string
		// module: a Python module TTP's formatter needs.
		module string
	}{
		{name: "raw", output: `<output macro="srt" name="o" returner="file" url="out/" filename="r.txt"/>`},
		{name: "json", output: `<output macro="srt" name="o" format="json" returner="file" url="out/" filename="r.json"/>`},
		{name: "yaml", output: `<output macro="srt" name="o" format="yaml" returner="file" url="out/" filename="r.yaml"/>`, knownIssue: "#263"},
		{name: "csv", output: `<output macro="srt" name="o" format="csv" path="g" returner="file" url="out/" filename="r.csv"/>`},
		{name: "table", output: `<output macro="srt" name="o" format="table" path="g" returner="file" url="out/" filename="r.txt"/>`},
		{name: "pprint", output: `<output macro="srt" name="o" format="pprint" returner="file" url="out/" filename="r.txt"/>`, knownIssue: "#279"},
		{name: "tabulate", output: `<output macro="srt" name="o" format="tabulate" path="g" returner="file" url="out/" filename="r.txt"/>`, module: "tabulate"},
		{name: "url_without_slash", output: `<output macro="srt" format="json" returner="file" url="out" filename="r.json"/>`},
		{name: "default_url_and_filename", output: `<output macro="srt" name="dflt" format="json" returner="file"/>`, timestamped: true},
		{name: "empty_filename_gets_name_prefix", output: `<output macro="srt" name="e" format="json" returner="file" url="out/" filename=""/>`},
		{name: "filename_vars_and_strftime", output: `<output macro="srt" format="json" returner="file" url="out/" filename="{site}_{name}_%Y.json"/>`, vars: map[string]interface{}{"site": "S1", "name": "n"}},
		{name: "filename_unknown_var_kept", output: `<output macro="srt" format="json" returner="file" url="out/" filename="{nosuch}.json"/>`},
		{name: "two_files_and_self", output: `<output macro="srt" format="json" returner="file,self" url="out/" filename="a.json"/>
<output format="raw" returner="file" url="out/" filename="b.txt"/>`},
		{name: "no_name_no_filename_fails", output: `<output macro="srt" format="json" returner="file" url="out/"/>`},
		{name: "nested_url_fails", output: `<output macro="srt" format="json" returner="file" url="a/b/" filename="r.json"/>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.knownIssue != "" {
				t.Skipf("the %s formatter's text differs from TTP's (%s)", c.name, c.knownIssue)
			}
			if c.module != "" && exec.Command(py, "-I", "-c", "import "+c.module).Run() != nil {
				t.Skipf("Python module %s is not installed in GOTTP_PYTHON's environment", c.module)
			}
			template := returnerGroup + c.output
			goDir, pyDir := t.TempDir(), t.TempDir()
			goErr := runGottpIn(t, goDir, template, returnerData, c.vars)
			pyErr := runTTPIn(t, py, pyDir, template, returnerData, c.vars)
			if (goErr == "") != (pyErr == "") {
				t.Fatalf("gottp error %q, TTP error %q", goErr, pyErr)
			}
			goFiles, pyFiles := dirFiles(t, goDir), dirFiles(t, pyDir)
			if c.timestamped {
				mask := func(m map[string][]byte) map[string][]byte {
					out := map[string][]byte{}
					for k, v := range m {
						out[stamp.ReplaceAllString(k, "TIME")] = v
					}
					return out
				}
				goFiles, pyFiles = mask(goFiles), mask(pyFiles)
			}
			gk, pk := sortedKeys(goFiles), sortedKeys(pyFiles)
			if strings.Join(gk, ",") != strings.Join(pk, ",") {
				t.Fatalf("files differ:\ngottp %v\nTTP   %v", gk, pk)
			}
			for _, k := range gk {
				if !bytes.Equal(goFiles[k], pyFiles[k]) {
					t.Errorf("%s differs:\ngottp %q\nTTP   %q", k, goFiles[k], pyFiles[k])
				}
			}
		})
	}
}

// listenUDP returns a UDP listener on 127.0.0.1 and its port.
func listenUDP(t *testing.T) (*net.UDPConn, int) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, conn.LocalAddr().(*net.UDPAddr).Port
}

// drainUDP returns the messages conn has received, waiting until none
// arrives for a moment.
func drainUDP(t *testing.T, conn *net.UDPConn) []string {
	t.Helper()
	var msgs []string
	buf := make([]byte, 65536)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return msgs
		}
		msgs = append(msgs, string(buf[:n]))
	}
}

// TestSyslogReturnerMatchesTTP compares the messages returner="syslog"
// sends to a local listener with the ones Python TTP sends.
func TestSyslogReturnerMatchesTTP(t *testing.T) {
	py := needPython(t)
	conn, port := listenUDP(t)
	p := strconv.Itoa(port)
	cases := []struct {
		name, output string
		wantErr      bool
	}{
		{name: "defaults", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT"/>`},
		{name: "path_iterates", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" path="g"/>`},
		{name: "iterate_attribute_is_true", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" path="g" iterate="False"/>`},
		{name: "body_settings", output: "<output macro=\"srt\" returner=\"syslog\" port=\"PORT\" path=\"g\">\nservers = \"127.0.0.1\"\niterate = False\nfacility = 23\ninterval = 0\n</output>"},
		{name: "facility_name", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" facility="local7"/>`},
		{name: "facility_text_sends_nothing", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" facility="23"/>`},
		{name: "two_servers", output: "<output macro=\"srt\" returner=\"syslog\" port=\"PORT\" path=\"g\">\nservers = [\"127.0.0.1\", \"127.0.0.1\"]\n</output>"},
		{name: "after_formatter", output: `<output macro="srt" format="json" returner="syslog" servers="127.0.0.1" port="PORT"/>`},
		{name: "path_not_in_data_skipped", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" path="g.x"/>`},
		{name: "no_servers_sends_nothing", output: `<output macro="srt" returner="syslog" port="PORT"/>`},
		{name: "interval_attribute_fails", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="PORT" interval="5"/>`, wantErr: true},
		{name: "port_text_fails", output: `<output macro="srt" returner="syslog" servers="127.0.0.1" port="abc"/>`, wantErr: true},
		{name: "comma_is_not_a_separator", output: `<output macro="srt" returner="syslog" servers="127.0.0.1,127.0.0.1" port="PORT"/>`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			template := returnerGroup + strings.ReplaceAll(c.output, "PORT", p)
			drainUDP(t, conn)
			goErr := runGottpIn(t, t.TempDir(), template, returnerData, nil)
			goMsgs := drainUDP(t, conn)
			pyErr := runTTPIn(t, py, t.TempDir(), template, returnerData, nil)
			pyMsgs := drainUDP(t, conn)
			if (goErr != "") != c.wantErr || (pyErr != "") != c.wantErr {
				t.Fatalf("want error %v: gottp error %q, TTP error %q", c.wantErr, goErr, pyErr)
			}
			if strings.Join(goMsgs, "\n") != strings.Join(pyMsgs, "\n") {
				t.Errorf("messages differ:\ngottp %q\nTTP   %q", goMsgs, pyMsgs)
			}
		})
	}
}

// readWorkbooksScript prints each .xlsx file's sheets and cell values, as
// openpyxl reads them.
const readWorkbooksScript = `
import json, os, sys, openpyxl
out = {}
for root, _, files in os.walk(sys.argv[1]):
    for f in files:
        path = os.path.join(root, f)
        rel = os.path.relpath(path, sys.argv[1])
        try:
            wb = openpyxl.load_workbook(path)
        except Exception as e:
            out[rel] = "not a workbook: " + type(e).__name__
            continue
        out[rel] = [[ws.title, [[c.value for c in row] for row in ws.iter_rows()]] for ws in wb.worksheets]
sys.stdout.write(json.dumps(out, sort_keys=True, default=repr))
`

func readWorkbooks(t *testing.T, py, dir string) string {
	t.Helper()
	cmd := exec.Command(py, "-I", "-c", readWorkbooksScript, dir)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return out.String()
}

// TestExcelFormatterMatchesTTP compares the workbooks format="excel" with
// returner="file" writes with Python TTP's, cell by cell as openpyxl reads
// them. It needs openpyxl, which TTP's excel formatter needs too.
func TestExcelFormatterMatchesTTP(t *testing.T) {
	py := needPython(t)
	if err := exec.Command(py, "-I", "-c", "import openpyxl").Run(); err != nil {
		t.Skip("openpyxl is not installed in GOTTP_PYTHON's environment: python -m pip install openpyxl")
	}
	const types = `<macro>
def types(data):
    return [{"g": [{"a": 1, "b": 2.5, "c": True, "d": None, "e": "=SUM(1,2)", "f": "=", "h": 12345678901234567890, "i": "x\ty é", "j": 1e20, "k": 0.1, "l": False, "m": ""}]}]
</macro>
`
	// emptyRows makes rows of "" cells (g) and of None cells (h).
	const emptyRows = `<macro>
def empty(data):
    return [{"g": [{"a": "x", "b": "y"}, {"a": "", "b": ""}], "h": [{"a": None, "b": None}]}]
</macro>
` + returnerGroup
	cases := []struct {
		name, template string
		runs           int
		// seedTTP: Python TTP runs the template once in gottp's
		// directory too, before the runs, so gottp updates TTP's
		// workbook.
		seedTTP bool
	}{
		{name: "tabs", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="r">
table = [{"path": "g", "tab_name": "ifs", "headers": "name, mtu, desc"}, {"path": "g"}, {"path": "g", "tab_name": "ifs"}, {"path": "g", "tab_name": "IFS", "missing": "-"}]
</output>`},
		{name: "yaml_body_headers_list_strict_false", template: returnerGroup + `<output macro="srt" format="excel" returner="file" url="out/" filename="r.xlsx" load="yaml">
table:
  - path: g
    tab_name: one
    headers: [name, mtu]
  - path: g
    tab_name: two
    strict: false
</output>`},
		{name: "types", template: returnerGroup + types + `<output macro="types" format="excel" returner="file" url="out/" filename="t.xlsx">
table = [{"path": "g", "tab_name": "t"}]
</output>`},
		{name: "empty_table", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="e.xlsx">
table = []
</output>`},
		{name: "update_twice", runs: 2, template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="u.xlsx" update="True">
table = [{"path": "g", "tab_name": "ifs"}, {"path": "g", "tab_name": "ifs"}]
</output>`},
		{name: "filename_strftime_and_vars", template: `<vars>site = "S1"</vars>` + returnerGroup + `<output format="excel" returner="file" url="out/" filename="{site}_%Y">
table = [{"path": "g"}]
</output>`},
		{name: "no_path_fails", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="r">
table = [{"tab_name": "t"}]
</output>`},
		{name: "bad_tab_name_fails", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="r">
table = [{"path": "g", "tab_name": "a/b"}]
</output>`},
		{name: "int_tab_name_fails", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="r">
table = [{"path": "g", "tab_name": 5}]
</output>`},
		{name: "false_tab_names", template: returnerGroup + `<output format="excel" returner="file" url="out/" filename="r" update="True">
table = [{"path": "g", "tab_name": ""}, {"path": "g", "tab_name": None}, {"path": "g", "tab_name": "Sheet"}]
</output>`},
		// Rows of "" cells and of None cells, updated twice: openpyxl
		// counts a row with an empty cell, not one with no cells.
		{name: "empty_rows_update", runs: 3, template: emptyRows + `<output macro="empty" format="excel" returner="file" url="out/" filename="e" update="True">
table = [{"path": "g", "tab_name": "t"}, {"path": "h", "tab_name": "n"}, {"path": "g", "tab_name": "t"}]
</output>`},
		// A workbook TTP wrote, then updated by each.
		{name: "update_ttp_workbook", seedTTP: true, runs: 2, template: emptyRows + `<output macro="empty" format="excel" returner="file" url="out/" filename="e" update="True">
table = [{"path": "g", "tab_name": "t"}, {"path": "h", "tab_name": "n"}]
</output>`},
		{name: "update_empty_table", runs: 2, template: returnerGroup + `<macro>
def none(data):
    return [{"g": []}]
</macro>
<output macro="none" format="excel" returner="file" url="out/" filename="z" update="True">
table = [{"path": "g", "tab_name": "t"}]
</output>`},
		{name: "list_cell_fails", template: `<macro>
def lst(data):
    return [{"g": [{"a": [1, 2]}]}]
</macro>` + returnerGroup + `<output macro="lst" format="excel" returner="file" url="out/" filename="r">
table = [{"path": "g"}]
</output>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			goDir, pyDir := t.TempDir(), t.TempDir()
			runs := max(c.runs, 1)
			if c.seedTTP {
				for _, dir := range []string{goDir, pyDir} {
					if err := runTTPIn(t, py, dir, c.template, returnerData, nil); err != "" {
						t.Fatalf("TTP seed run: %s", err)
					}
				}
			}
			for i := 0; i < runs; i++ {
				goErr := runGottpIn(t, goDir, c.template, returnerData, nil)
				pyErr := runTTPIn(t, py, pyDir, c.template, returnerData, nil)
				if (goErr == "") != (pyErr == "") {
					t.Fatalf("run %d: gottp error %q, TTP error %q", i+1, goErr, pyErr)
				}
			}
			if got, want := readWorkbooks(t, py, goDir), readWorkbooks(t, py, pyDir); got != want {
				t.Errorf("workbooks differ:\ngottp %s\nTTP   %s", got, want)
			}
		})
	}
}
