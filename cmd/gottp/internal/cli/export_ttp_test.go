package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const ttpColumnTemplate = "<group name=\"ports*\" yang=\"example-ports:ports/port\">\n" +
	"{{ port | re(\"Gi\\\\S+\") | _start_ | column(\"Port\") }}  {{ status | column(\"Status\") | upper }}\n</group>\n"

const ttpColumnExported = "<group name=\"ports*\">\n" +
	"{{ port | re(\"Gi\\\\S+\") | _start_ }}  {{ status | upper }}\n</group>\n"

func TestExportTTPTemplateFileToStdout(t *testing.T) {
	dir := t.TempDir()
	writeFlat(t, dir, map[string]string{"ports.ttp": ttpColumnTemplate})
	r := run(t, dir, "export", "ttp", "ports.ttp")
	if r.code != 0 {
		t.Fatalf("export ttp: %+v", r)
	}
	if r.stdout != ttpColumnExported {
		t.Fatalf("stdout:\n%s\nwant\n%s", r.stdout, ttpColumnExported)
	}
	want := "warning: ports.ttp: template line 1: group \"ports*\": removed yang=\"example-ports:ports/port\"; Python TTP stops on a yang= attribute, and has no schema binding to check its output against\n" +
		"warning: ports.ttp: template line 2: variable port: removed column(\"Port\"); Python TTP won't check that its value sits under that column's header\n" +
		"warning: ports.ttp: template line 2: variable status: removed column(\"Status\"); Python TTP won't check that its value sits under that column's header\n"
	if r.stderr != want {
		t.Fatalf("stderr:\n%s\nwant\n%s", r.stderr, want)
	}
	if got := readFile(t, filepath.Join(dir, "ports.ttp")); got != ttpColumnTemplate {
		t.Fatalf("the template file changed:\n%s", got)
	}
}

func TestExportTTPOut(t *testing.T) {
	dir := t.TempDir()
	writeFlat(t, dir, map[string]string{"ports.ttp": ttpColumnTemplate})
	r := run(t, dir, "export", "ttp", "--out", "ports-ttp.ttp", "ports.ttp")
	if r.code != 0 {
		t.Fatalf("export ttp: %+v", r)
	}
	if got := readFile(t, filepath.Join(dir, "ports-ttp.ttp")); got != ttpColumnExported {
		t.Fatalf("--out file:\n%s", got)
	}
	if r.stdout != "wrote "+filepath.Join(dir, "ports-ttp.ttp")+" (3 warnings)\n" || strings.Count(r.stderr, "warning: ") != 3 {
		t.Fatalf("%+v", r)
	}

	// Never over an existing file: the template it exports, another
	// template, an earlier copy, or a file that is no template.
	writeFlat(t, dir, map[string]string{"other.ttp": "<group name=\"o\">\n{{ o }}\n</group>\n", "notes.txt": "keep me\n"})
	for _, name := range []string{"ports.ttp", "other.ttp", "ports-ttp.ttp", "notes.txt"} {
		before := readFile(t, filepath.Join(dir, name))
		r = run(t, dir, "export", "ttp", "--out", name, "ports.ttp")
		if r.code != 2 || !strings.Contains(r.stderr, "never overwrites a file") || r.stdout != "" {
			t.Fatalf("--out over %s: %+v", name, r)
		}
		if got := readFile(t, filepath.Join(dir, name)); got != before {
			t.Fatalf("%s changed:\n%s", name, got)
		}
	}
}

// A template file's copy is never written inside a library either: the
// library is found by walking up from --out's folder for library.yaml.
func TestExportTTPOutInsideALibrary(t *testing.T) {
	root := testLibrary(t)
	dir := t.TempDir()
	writeFlat(t, dir, map[string]string{"ports.ttp": ttpColumnTemplate})
	before := treeSnapshot(t, root)
	for _, out := range []string{
		filepath.Join(root, "ports-ttp.ttp"),
		filepath.Join(root, "example-os", "commands", "show-arp", "templates", "2.ttp"),
		filepath.Join(root, "example-os", "new-folder", "ports-ttp.ttp"),
	} {
		r := run(t, dir, "export", "ttp", "--out", out, "ports.ttp")
		if r.code != 2 || !strings.Contains(r.stderr, "is inside the library at "+root) || r.stdout != "" {
			t.Fatalf("--out %s: %+v", out, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("export ttp changed the library:\nbefore %v\nafter  %v", before, after)
	}
}

// approve's template address, <platform>/commands/<stem>/templates/<n>,
// names a library template.
func TestExportTTPLibraryTemplate(t *testing.T) {
	root := testLibrary(t)
	const ref = "example-os/commands/show-arp/templates/1"
	want := readFile(t, filepath.Join(root, ref+".ttp"))
	r := run(t, root, "export", "ttp", ref)
	if r.code != 0 || r.stdout != want || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	r = run(t, root, "export", "ttp", "./"+ref+"/")
	if r.code != 0 || r.stdout != want {
		t.Fatalf("%+v", r)
	}
	r = run(t, root, "export", "ttp", "example-os/commands/show-arp/templates/9")
	if r.code != 2 || !strings.Contains(r.stderr, "no template example-os/commands/show-arp/templates/9 in library") {
		t.Fatalf("%+v", r)
	}
}

// A template with nothing gottp-only comes out byte-identical, with no
// warning.
func TestExportTTPNothingToStrip(t *testing.T) {
	dir := t.TempDir()
	const tmpl = "<group name=\"ports*\">\r\n{{ port | _start_ }}  {{ column }}\r\n</group>"
	writeFlat(t, dir, map[string]string{"plain.ttp": tmpl})
	r := run(t, dir, "export", "ttp", "plain.ttp")
	if r.code != 0 || r.stdout != tmpl || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
}

func TestExportTTPJSON(t *testing.T) {
	dir := t.TempDir()
	writeFlat(t, dir, map[string]string{"ports.ttp": ttpColumnTemplate})
	r := run(t, dir, "export", "ttp", "--format", "json", "ports.ttp")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	var got struct {
		Template string `json:"template"`
		Warnings []struct {
			Line   int      `json:"line"`
			Kind   string   `json:"kind"`
			Name   string   `json:"name"`
			Values []string `json:"values"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if got.Template != ttpColumnExported || len(got.Warnings) != 3 {
		t.Fatalf("%+v", got)
	}
	if w := got.Warnings[2]; w.Line != 2 || w.Kind != "column" || w.Name != "status" || !reflect.DeepEqual(w.Values, []string{"Status"}) {
		t.Fatalf("warning %+v", w)
	}
}

func TestExportTTPLibraryParser(t *testing.T) {
	root := testLibrary(t)
	view := viewRead(t, root, tArp, "template.ttp")

	// Nothing to strip: the parser's template as it is.
	r := run(t, root, "export", "ttp", tArp)
	if r.code != 0 || r.stdout != view || r.stderr != "" {
		t.Fatalf("%+v", r)
	}

	replaceInView(t, root, tArp+"/template.ttp", `{{ status | WORD }}`, `{{ status | WORD | column("Status") }}`)
	before := treeSnapshot(t, root)
	r = run(t, root, "export", "ttp", "./"+tArp+"/")
	if r.code != 0 || r.stdout != view {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.stderr, "warning: "+tArp+": template line 2: variable status: removed column(\"Status\")") {
		t.Fatalf("stderr:\n%s", r.stderr)
	}

	// --out never in the library.
	r = run(t, root, "export", "ttp", "--out", filepath.Join(root, "arp.ttp"), tArp)
	if r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
		t.Fatalf("--out in the library: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("export ttp changed the library:\nbefore %v\nafter  %v", before, after)
	}
}

func TestExportTTPErrors(t *testing.T) {
	root := testLibrary(t)
	writeFlat(t, root, map[string]string{"../broken.ttp": "<group name=\"r\">\n{{ x | column(\"A\") }}\n<group>"})
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no argument":     {nil, "name a template file, a library template or a library parser"},
		"two arguments":   {[]string{"a", "b"}, ""},
		"unknown parser":  {[]string{"example-os/1-2-3-a/show-nothing"}, "no parser example-os/1-2-3-a/show-nothing"},
		"not a parser":    {[]string{"nothing-here"}, "is not a template file, nor a parser"},
		"a sample":        {[]string{tArp + "/samples/edge-1"}, "names a sample"},
		"doesn't compile": {[]string{"../broken.ttp"}, "gottp can't compile the template"},
		"unknown sub":     {[]string{"--x"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := run(t, root, append([]string{"export", "ttp"}, tc.args...)...)
			if r.code != 2 || !strings.Contains(r.stderr, tc.want) || r.stdout != "" {
				t.Fatalf("%+v", r)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(root, "arp.ttp")); err == nil {
		t.Fatal("wrote in the library")
	}
}

func TestExportUsageListsTTP(t *testing.T) {
	r := run(t, t.TempDir(), "export", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "gottp export ttp [--library <dir>] [--out <file>] <template-file> | <template> | <parser>\n") {
		t.Fatalf("%+v", r)
	}
}

// A template with side effects (a returner, an include, an extend) is
// exported, and nothing is printed, read or written at export time.
func TestExportTTPSideEffects(t *testing.T) {
	dir := t.TempDir()
	const tmpl = "<group name=\"t\">\n{{ a | column(\"A\") }} {{ b }}\n</group>\n<output returner=\"terminal\"/>\n"
	writeFlat(t, dir, map[string]string{"s1.ttp": tmpl})
	r := run(t, dir, "export", "ttp", "s1.ttp")
	want := "<group name=\"t\">\n{{ a }} {{ b }}\n</group>\n<output returner=\"terminal\"/>\n"
	// The column() removed, and the returner Python TTP runs (#930).
	if r.code != 0 || r.stdout != want || strings.Count(r.stderr, "warning: ") != 2 ||
		!strings.Contains(r.stderr, "warning: s1.ttp: template line 4: <output> returner=\"terminal\" kept: Python TTP prints the results to stdout") {
		t.Fatalf("%+v", r)
	}

	const ext = "<extend template=\"base.ttp\"/>\n<group name=\"t\">\n{{ a }} {{ b | column(\"B\") }}\n</group>\n"
	writeFlat(t, dir, map[string]string{"ext.ttp": ext})
	r = run(t, dir, "export", "ttp", "ext.ttp")
	if r.code != 0 || r.stdout != strings.Replace(ext, ` | column("B")`, "", 1) ||
		!strings.Contains(r.stderr, "warning: ext.ttp: template line 1: <extend template=\"base.ttp\"> kept as written") {
		t.Fatalf("%+v", r)
	}
}

// What Python TTP runs as code, or that touches the host, is kept, with a
// warning naming the tag and its line, on stderr and in the JSON output
// (#930); the exit code stays 0.
func TestExportTTPHostAccessWarnings(t *testing.T) {
	dir := t.TempDir()
	const tmpl = "<macro>\ndef m(data):\n    return data\n</macro>\n" +
		"<vars>\nimport os\n</vars>\n" +
		"<group name=\"t\">\nhost {{ h | dns }}\n</group>\n" +
		"<output returner=\"syslog\" servers=\"192.0.2.1\"/>\n"
	writeFlat(t, dir, map[string]string{"h.ttp": tmpl})
	r := run(t, dir, "export", "ttp", "h.ttp")
	if r.code != 0 || r.stdout != tmpl {
		t.Fatalf("%+v", r)
	}
	for _, want := range []string{
		"warning: h.ttp: template line 1: <macro> kept: Python TTP runs its body as Python code",
		"warning: h.ttp: template line 5: <vars> body kept: Python TTP loads it with exec as Python code",
		"warning: h.ttp: template line 9: match variable \"h\"'s dns kept: Python TTP makes DNS queries",
		"warning: h.ttp: template line 11: <output> returner=\"syslog\" kept: Python TTP sends the results in UDP packets",
	} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	r = run(t, dir, "export", "ttp", "--format", "json", "h.ttp")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	var got struct {
		Warnings []struct {
			Line int    `json:"line"`
			Kind string `json:"kind"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	var kinds []string
	for _, w := range got.Warnings {
		kinds = append(kinds, fmt.Sprintf("%d %s", w.Line, w.Kind))
	}
	if want := []string{"1 macro", "5 python-code", "9 dns", "11 returner"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("warnings %q, want %q", kinds, want)
	}
}
