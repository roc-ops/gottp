package cli_test

import (
	"encoding/json"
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

	// Never over the template it exports.
	r = run(t, dir, "export", "ttp", "--out", "ports.ttp", "ports.ttp")
	if r.code != 2 || !strings.Contains(r.stderr, "is the template being exported") {
		t.Fatalf("--out over the template: %+v", r)
	}
	if got := readFile(t, filepath.Join(dir, "ports.ttp")); got != ttpColumnTemplate {
		t.Fatalf("the template file changed:\n%s", got)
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
		"no argument":     {nil, "name a template file or a library parser"},
		"two arguments":   {[]string{"a", "b"}, ""},
		"unknown parser":  {[]string{"example-os/1-2-3-a/show-nothing"}, "no parser example-os/1-2-3-a/show-nothing"},
		"not a parser":    {[]string{"nothing-here"}, "is not a template file, nor a parser"},
		"a sample":        {[]string{tArp + "/samples/edge-1"}, "names a sample"},
		"doesn't compile": {[]string{"../broken.ttp"}, "the template doesn't compile"},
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
	if r.code != 0 || !strings.Contains(r.stdout, "gottp export ttp [--library <dir>] [--out <file>] <template-file> | <parser>\n") {
		t.Fatalf("%+v", r)
	}
}
