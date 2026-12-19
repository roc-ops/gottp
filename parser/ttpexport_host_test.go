package parser_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// hostKinds are the warnings of what the export keeps that Python TTP
// runs as code or that touches the host (#930).
var hostKinds = parser.TTPExportHostKinds

// hostWarnings returns the export's #930 warnings, each as
// "kind line name: message".
func hostWarnings(t *testing.T, tmpl string) []parser.TTPExportWarning {
	t.Helper()
	_, ws := exportTTP(t, tmpl)
	return slices.DeleteFunc(ws, func(w parser.TTPExportWarning) bool { return !slices.Contains(hostKinds, w.Kind) })
}

// Each kind of content Python TTP runs as code, or that touches the host,
// gets a warning naming the tag and its line (#930).
func TestExportTTPHostAccess(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h }}\n</group>\n"
	tests := []struct {
		name, tmpl string
		kind       string
		line       int
		mentions   []string
	}{
		{"macro", "<macro>\ndef m(data):\n    return data\n</macro>\n" + grp, parser.TTPExportMacro, 1, []string{"<macro>", "Python code"}},
		{"macro in a child template", "<template>\n<template name=\"c\">\n<macro>\ndef m(data):\n    return data\n</macro>\n" + grp + "</template>\n</template>\n", parser.TTPExportMacro, 3, []string{"<macro>"}},
		{"vars import", "<vars>\nimport os\nx = \"a\"\n</vars>\n" + grp, parser.TTPExportPythonCode, 1, []string{"<vars>", "import os"}},
		{"vars call", "<vars>\nx = open(\"/nonexistent-dir/f\").read()\n</vars>\n" + grp, parser.TTPExportPythonCode, 1, []string{"<vars>", "open("}},
		{"vars dunder", "<vars>\nx = ().__class__.__bases__\n</vars>\n" + grp, parser.TTPExportPythonCode, 1, []string{"__class__"}},
		{"variables alias", "<variables>\ndef f():\n    return 1\n</variables>\n" + grp, parser.TTPExportPythonCode, 1, []string{"<variables>", "def f"}},
		{"lookup python", grp + "<lookup name=\"l\">\nx = __import__(\"os\")\n</lookup>\n", parser.TTPExportPythonCode, 4, []string{"<lookup name=\"l\">", "__import__"}},
		{"input python", grp + "<input name=\"in\">\nimport os\n</input>\n", parser.TTPExportPythonCode, 4, []string{"<input name=\"in\">"}},
		{"output python", grp + "<output>\nexec(\"y = 1\")\n</output>\n", parser.TTPExportPythonCode, 4, []string{"<output>", "exec("}},
		{"returner file", grp + "<output returner=\"file\" url=\"/nonexistent-dir/\" filename=\"x.txt\"/>\n", parser.TTPExportReturner, 4, []string{"returner=\"file\"", "writes"}},
		{"returner syslog", grp + "<output returner=\"syslog\" servers=\"192.0.2.1\"/>\n", parser.TTPExportReturner, 4, []string{"returner=\"syslog\"", "UDP"}},
		{"returner terminal", grp + "<output returner=\"terminal\"/>\n", parser.TTPExportReturner, 4, []string{"returner=\"terminal\"", "prints"}},
		{"returner in body", grp + "<output>\nreturner = \"file\"\nurl = \"/nonexistent-dir/\"\n</output>\n", parser.TTPExportReturner, 4, []string{"returner=\"file\""}},
		{"extend", "<extend template=\"/nonexistent-dir/base.ttp\"/>\n" + grp, parser.TTPExportReadsFile, 1, []string{"<extend template=\"/nonexistent-dir/base.ttp\">", "reads"}},
		{"vars include", "<vars include=\"/nonexistent-dir/v.yaml\" load=\"yaml\"/>\n" + grp, parser.TTPExportReadsFile, 1, []string{"include=\"/nonexistent-dir/v.yaml\""}},
		{"lookup include", grp + "<lookup name=\"l\" include=\"/nonexistent-dir/l.csv\" load=\"csv\"/>\n", parser.TTPExportReadsFile, 4, []string{"include=\"/nonexistent-dir/l.csv\""}},
		{"output include", grp + "<output include=\"/nonexistent-dir/o.txt\"/>\n", parser.TTPExportReadsFile, 4, []string{"include="}},
		{"input url", grp + "<input name=\"in\" url=\"/nonexistent-dir/\"/>\n", parser.TTPExportReadsFile, 4, []string{"url=\"/nonexistent-dir/\""}},
		{"input url in body", grp + "<input name=\"in\" load=\"python\">\nurl = \"/nonexistent-dir/\"\n</input>\n", parser.TTPExportReadsFile, 4, []string{"url=\"/nonexistent-dir/\""}},
		{"group input path", "<group name=\"t\" input=\"/nonexistent-dir/show.txt\">\nhost {{ h }}\n</group>\n", parser.TTPExportReadsFile, 1, []string{"input=\"/nonexistent-dir/show.txt\""}},
		{"validate_yangson", grp + "<output>\nvalidate_yangson=\"yang_mod_dir='/nonexistent-dir/', yang_mod_lib='/nonexistent-dir/lib.json'\"\n</output>\n", parser.TTPExportReadsFile, 4, []string{"validate_yangson"}},
		// Python TTP reads a YAML or JSON body's keys as the tag's
		// attributes (#952 review).
		{"returner in a yaml body", grp + "<output load=\"yaml\">\nreturner: file\nurl: /nonexistent-dir/\n</output>\n", parser.TTPExportReturner, 4, []string{"returner=\"file\""}},
		{"returner in a json body", grp + "<output load=\"json\">\n{\"returner\": \"file\", \"url\": \"/nonexistent-dir/\"}\n</output>\n", parser.TTPExportReturner, 4, []string{"returner=\"file\""}},
		{"input url in a yaml body", "<input name=\"in\" load=\"yaml\">\nurl: /nonexistent-dir/\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"url=\"/nonexistent-dir/\""}},
		{"input url in a json body", grp + "<input name=\"in\" load=\"json\">\n{\"url\": [\"/nonexistent-dir/\"]}\n</input>\n", parser.TTPExportReadsFile, 4, []string{"url=\"/nonexistent-dir/\""}},
		{"excel update in a yaml body", grp + "<output format=\"excel\" load=\"yaml\">\nupdate: true\nurl: /nonexistent-dir/\nfilename: x\n</output>\n", parser.TTPExportReadsFile, 4, []string{"update"}},
		// csv and ini bodies are a tag's settings too: a csv row's first
		// cell (or key= column's) names a setting, an ini section does,
		// and each is a mapping, whose keys are what Python TTP iterates
		// as an input's urls (#952 review r952c M6).
		{"input url in a csv body", "<input name=\"in\" load=\"csv\">\nname,/nonexistent-dir/\nurl,x\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/"}},
		{"input url in a csv body with key=", grp + "<input name=\"in\" load=\"csv\" key=\"k\">\nn,k,/nonexistent-dir/\nq,url,x\n</input>\n", parser.TTPExportReadsFile, 4, []string{"/nonexistent-dir/"}},
		{"input url in an ini body", "<input name=\"in\" load=\"ini\">\n[url]\n/nonexistent-dir/ = x\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/"}},
		{"input URL section in an ini body", "<input name=\"in\" load=\"ini\">\n[URL]\n/nonexistent-dir/: x\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/"}},
		{"input url in an ini body's DEFAULT", "<input name=\"in\" load=\"ini\">\n[DEFAULT]\n/nonexistent-dir/ = x\n[url]\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/"}},
		{"input url mapping in a yaml body", "<input name=\"in\" load=\"yaml\">\nurl:\n  /nonexistent-dir/: x\n</input>\n" + grp, parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/"}},
		// update is read as Python reads a value: an attribute's text is
		// true unless empty, a YAML body's quoted 'off' is text.
		{"excel update attribute false", grp + "<output format=\"excel\" update=\"false\" url=\"/nonexistent-dir/\" filename=\"x\"/>\n", parser.TTPExportReadsFile, 4, []string{"update"}},
		{"excel update quoted off in a yaml body", grp + "<output format=\"excel\" load=\"yaml\">\nupdate: 'off'\nfilename: x\n</output>\n", parser.TTPExportReadsFile, 4, []string{"update"}},
		{"excel update yes in a yaml body", grp + "<output format=\"excel\" load=\"yaml\">\nupdate: yes\nfilename: x\n</output>\n", parser.TTPExportReadsFile, 4, []string{"update"}},
		{"excel update in a python body", grp + "<output format=\"excel\">\nupdate = \"off\"\nfilename = \"x\"\n</output>\n", parser.TTPExportReadsFile, 4, []string{"update"}},
		{"n2g method", grp + "<output format=\"n2g\" method=\"dump_file\" path=\"t\"/>\n", parser.TTPExportReadsFile, 4, []string{"method=\"dump_file\"", "N2G"}},
		{"dns", "<group name=\"t\">\nhost {{ h | dns }}\n</group>\n", parser.TTPExportDNS, 2, []string{"dns", "DNS queries"}},
		{"rdns", "<group name=\"t\">\nhost {{ h }}\n<group name=\"u\">\n peer {{ p | rdns }}\n</group>\n</group>\n", parser.TTPExportDNS, 4, []string{"rdns"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ws := hostWarnings(t, tc.tmpl)
			var hit *parser.TTPExportWarning
			for i := range ws {
				if ws[i].Kind == tc.kind {
					hit = &ws[i]
					break
				}
			}
			if hit == nil {
				t.Fatalf("no %s warning: %v", tc.kind, ws)
			}
			if hit.Line != tc.line {
				t.Errorf("line %d, want %d: %v", hit.Line, tc.line, hit)
			}
			for _, m := range tc.mentions {
				if !strings.Contains(hit.Message, m) {
					t.Errorf("message %q doesn't mention %q", hit.Message, m)
				}
			}
			// The export keeps every byte but column() and yang=.
			got, _ := exportTTP(t, tc.tmpl)
			if got != tc.tmpl {
				t.Errorf("export changed the template:\n%s", got)
			}
		})
	}
}

// Templates without code or host access get none of these warnings: a
// <vars>, <lookup>, <input> or <output> body the export reads as name =
// value lines with literal values, a body another loader reads, a group
// input= naming an <input>, and a <doc> that only shows such tags.
func TestExportTTPNoHostAccess(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h | re(\"name\") }}\n</group>\n"
	for name, tmpl := range map[string]string{
		"plain":              "<group name=\"t\">\nhost {{ h }} {{ a | IP }}\n</group>\n",
		"regex vars":         "<vars>\nname = r\"\\S+\"\nnum = \"\\d+\"\n</vars>\n" + grp,
		"literal vars":       "<vars>\na = 1\nb = [1, \"x\"]\nc = {\"k\": \"v\"}\nd = a + 2\n</vars>\n" + grp,
		"dict vars":          "<vars>\n{\"name\": \"\\\\S+\"}\n</vars>\n" + grp,
		"yaml vars":          "<vars load=\"yaml\">\nname: x\n</vars>\n" + grp,
		"named vars":         "<vars name=\"info\">\nhostname = \"edge-1\"\n</vars>\n" + grp,
		"literal lookup":     grp + "<lookup name=\"codes\">\n{\"S\": \"static\", \"C\": \"connected\"}\n</lookup>\n",
		"csv lookup":         grp + "<lookup name=\"codes\" load=\"csv\">\nkey,v\nS,static\n</lookup>\n",
		"self returner":      grp + "<output returner=\"self\" format=\"json\"/>\n",
		"output functions":   grp + "<output>\nformat = \"json\"\n</output>\n",
		"group input names":  "<input name=\"in\" load=\"text\">\nhost a\n</input>\n<group name=\"t\" input=\"in\">\nhost {{ h }}\n</group>\n",
		"nested group input": "<group name=\"t\">\nhost {{ h }}\n<group name=\"u\" input=\"/nonexistent-dir/x\">\n peer {{ p }}\n</group>\n</group>\n",
		"doc":                "<doc>\nNo <macro> here; see the docs.\n</doc>\n" + grp,
		"comment":            "<!-- <macro>import os</macro> -->\n" + grp,
		"print":              "<group name=\"t\">\nhost {{ h | print }}\n</group>\n",
		"yaml output self":   grp + "<output load=\"yaml\">\nreturner: self\nformat: json\n</output>\n",
		"json output":        grp + "<output load=\"json\">\n{\"format\": \"json\"}\n</output>\n",
		"yaml input":         "<input name=\"in\" load=\"yaml\">\ngroups: t\n</input>\n<group name=\"t\" input=\"in\">\nhost {{ h }}\n</group>\n",
		"n2g from_list":      grp + "<output format=\"n2g\" method=\"from_list\" path=\"t\"/>\n",
		"n2g default method": grp + "<output format=\"n2g\" path=\"t\"/>\n",
		// PyYAML reads these as false or None (YAML 1.1), and Python TTP's
		// excel formatter updates no workbook (#952 review r952c).
		"yaml update off":   grp + "<output format=\"excel\" load=\"yaml\">\nupdate: off\nfilename: x.xlsx\n</output>\n",
		"yaml update No":    grp + "<output format=\"excel\" load=\"yaml\">\nupdate: No\nfilename: x.xlsx\n</output>\n",
		"yaml update FALSE": grp + "<output format=\"excel\" load=\"yaml\">\nupdate: FALSE\nfilename: x.xlsx\n</output>\n",
		"yaml update null":  grp + "<output format=\"excel\" load=\"yaml\">\nupdate: ~\nfilename: x.xlsx\n</output>\n",
		"yaml update empty": grp + "<output format=\"excel\" load=\"yaml\">\nupdate:\nfilename: x.xlsx\n</output>\n",
		"yaml update 0":     grp + "<output format=\"excel\" load=\"yaml\">\nupdate: 0\nfilename: x.xlsx\n</output>\n",
		"python update off": grp + "<output format=\"excel\">\nupdate = False\nfilename = \"x.xlsx\"\n</output>\n",
		"csv input":         "<input name=\"in\" load=\"csv\">\nname,txt\nextensions,x\n</input>\n<group name=\"t\" input=\"in\">\nhost {{ h }}\n</group>\n",
		"ini input":         "<input name=\"in\" load=\"ini\">\n[filters]\nx = 1\n</input>\n<group name=\"t\" input=\"in\">\nhost {{ h }}\n</group>\n",
	} {
		t.Run(name, func(t *testing.T) {
			if ws := hostWarnings(t, tmpl); len(ws) != 0 {
				t.Fatalf("warnings %v", ws)
			}
		})
	}
}

// A library parser's template, made to the template allowlist, exports
// with no warning: no macro, and <vars> that hold only regex strings.
func TestExportTTPLibraryTemplateNoWarning(t *testing.T) {
	paths, err := filepath.Glob("../library/testdata/*/*/commands/*/templates/*.ttp")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no library templates: %v", err)
	}
	paths = append(paths, "")
	for _, p := range paths {
		tmpl := "<vars>\nentry = r\"\\S+\"\n</vars>\n<group name=\"entries*\">\n{{ address | IP }} {{ name | re(\"entry\") }}\n</group>\n"
		if p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			tmpl = string(b)
		}
		_, ws, err := parser.ExportTTP([]byte(tmpl))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		for _, w := range ws {
			if w.Kind != parser.TTPExportYANG && w.Kind != parser.TTPExportColumn {
				t.Errorf("%s: warning %v", p, w)
			}
		}
	}
}

// withoutHost returns ws without the #930 warnings.
func withoutHost(ws []parser.TTPExportWarning) []parser.TTPExportWarning {
	return slices.DeleteFunc(slices.Clone(ws), func(w parser.TTPExportWarning) bool { return slices.Contains(hostKinds, w.Kind) })
}

func hasKind(ws []parser.TTPExportWarning, kind string) bool {
	return slices.ContainsFunc(ws, func(w parser.TTPExportWarning) bool { return w.Kind == kind })
}

// Python TTP lowercases a template's tag names, but matches attribute
// names exactly, except the option names an <input>, <group> or <output>
// lowercases (#952 review): a load= written in another case is ignored,
// so the body is loaded with the default python loader, and a format=
// written in another case is no jinja2 output. Each case variant gets the
// warning of what Python TTP does with it.
func TestExportTTPHostAccessCase(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h }}\n</group>\n"
	tests := []struct {
		name, tmpl string
		kind       string
		line       int
		mentions   []string
	}{
		{"vars Load is no loader", "<vars Load=\"yaml\">\nimport os\nos.system(\"true\")\n</vars>\n" + grp, parser.TTPExportPythonCode, 1, []string{"import os"}},
		{"lookup Load is no loader", grp + "<lookup name=\"l\" LOAD=\"csv\">\nimport os\n</lookup>\n", parser.TTPExportPythonCode, 4, []string{"import os"}},
		{"input Load is no loader", grp + "<input name=\"in\" Load=\"text\">\nimport os\n</input>\n", parser.TTPExportPythonCode, 4, []string{"import os"}},
		{"output Load is no loader", grp + "<output Load=\"text\">\nimport os\n</output>\n", parser.TTPExportPythonCode, 4, []string{"import os"}},
		{"output Format is no jinja2", grp + "<output Format=\"jinja2\">\nimport os\nos.system(\"true\")\n</output>\n", parser.TTPExportPythonCode, 4, []string{"import os"}},
		{"vars tag case", "<VARS>\nimport os\n</VARS>\n" + grp, parser.TTPExportPythonCode, 1, []string{"import os"}},
		{"macro tag case", "<Macro>\ndef m(data):\n    return data\n</Macro>\n" + grp, parser.TTPExportMacro, 1, []string{"Python code"}},
		{"output tag case", grp + "<Output returner=\"file\" url=\"/nonexistent-dir/\"/>\n", parser.TTPExportReturner, 4, []string{"file"}},
		{"output Returner option", grp + "<output Returner=\"file\" url=\"/nonexistent-dir/\"/>\n", parser.TTPExportReturner, 4, []string{"returner=\"file\"", "writes"}},
		{"input URL option", grp + "<input name=\"in\" URL=\"/nonexistent-dir/\"/>\n", parser.TTPExportReadsFile, 4, []string{"/nonexistent-dir/"}},
		{"group Input option", "<group name=\"t\" Input=\"/nonexistent-dir/show.txt\">\nhost {{ h }}\n</group>\n", parser.TTPExportReadsFile, 1, []string{"/nonexistent-dir/show.txt"}},
		{"geoip2 lookup", grp + "<lookup name=\"geo\" database=\"geoip2\" load=\"ini\">\n[city]\npath=/nonexistent-dir/city.mmdb\n</lookup>\n", parser.TTPExportReadsFile, 4, []string{"database=\"geoip2\"", "GeoIP2"}},
		{"geoip2 value case", grp + "<lookup name=\"geo\" database=\"GeoIP2\" load=\"ini\">\n[city]\npath=/nonexistent-dir/city.mmdb\n</lookup>\n", parser.TTPExportReadsFile, 4, []string{"GeoIP2"}},
		{"jinja2 output", grp + "<output format=\"jinja2\">\n{{ ''.__class__.__mro__[1].__subclasses__() }}\n</output>\n", parser.TTPExportJinja2, 4, []string{"format=\"jinja2\"", "sandbox"}},
		{"jinja2 loop", grp + "<output format=\"jinja2\">\n{% for x in _data_ %}{{ x }}{% endfor %}\n</output>\n", parser.TTPExportJinja2, 4, []string{"jinja2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ws := hostWarnings(t, tc.tmpl)
			var hit *parser.TTPExportWarning
			for i := range ws {
				if ws[i].Kind == tc.kind {
					hit = &ws[i]
					break
				}
			}
			if hit == nil {
				t.Fatalf("no %s warning: %v", tc.kind, ws)
			}
			if hit.Line != tc.line {
				t.Errorf("line %d, want %d: %v", hit.Line, tc.line, hit)
			}
			for _, m := range tc.mentions {
				if !strings.Contains(hit.Message, m) {
					t.Errorf("message %q doesn't mention %q", hit.Message, m)
				}
			}
		})
	}
}

// What Python TTP doesn't read in another case, or in that place, gets no
// warning: an include= or database= in another case, a returner whose
// value isn't a returner's name, a lookup without its name= (Python TTP
// skips it), an <extend> in another case or in a <g> (Python TTP extends
// only <extend> tags under <group> tags), and tags in a group, which
// Python TTP reads as child groups.
func TestExportTTPNoHostAccessCase(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h }}\n</group>\n"
	for name, tmpl := range map[string]string{
		"vars Include":          "<vars Include=\"/nonexistent-dir/v.yaml\" load=\"yaml\"/>\n" + grp,
		"lookup Database":       grp + "<lookup name=\"geo\" Database=\"geoip2\" load=\"ini\">\n[city]\npath=/nonexistent-dir/city.mmdb\n</lookup>\n",
		"returner value case":   grp + "<output returner=\"File\"/>\n",
		"lookup without name":   grp + "<lookup Name=\"l\">\nimport os\n</lookup>\n",
		"Format with text load": grp + "<output Format=\"jinja2\" load=\"text\">\n{{ x }}\n</output>\n",
		"jinja2 include unread": grp + "<output format=\"jinja2\" include=\"/nonexistent-dir/o.txt\">\n{{ _data_ }}\n</output>\n",
		"Extend":                "<Extend template=\"/nonexistent-dir/base.ttp\"/>\n" + grp,
		"extend in a g":         "<g name=\"t\">\nhost {{ h }}\n<extend template=\"/nonexistent-dir/base.ttp\"/>\n</g>\n",
		"macro in a group":      "<group name=\"t\">\nhost {{ h }}\n<macro>\nimport os\n</macro>\n</group>\n",
		"vars in a group":       "<group name=\"t\">\nhost {{ h }}\n<vars>\nimport os\n</vars>\n</group>\n",
		"text input include":    grp + "<input name=\"in\" load=\"text\" include=\"/nonexistent-dir/i.txt\">\nhost a\n</input>\n",
	} {
		t.Run(name, func(t *testing.T) {
			ws := hostWarnings(t, tmpl)
			if name == "jinja2 include unread" {
				ws = slices.DeleteFunc(ws, func(w parser.TTPExportWarning) bool { return w.Kind == parser.TTPExportJinja2 })
			}
			if len(ws) != 0 {
				t.Fatalf("warnings %v", ws)
			}
		})
	}
}

// A match variable's dns or rdns in a child template is warned about
// once, on its line (#952 review: it was warned about twice, or with line
// 0 when the template had a <macro> or <vars> of its own).
func TestExportTTPDNSChildTemplate(t *testing.T) {
	const g = "<template>\n<group name=\"i\">\ninterface {{ intf }}\n  ip {{ ip | rdns }}\n</group>\n</template>\n"
	for name, tc := range map[string]struct {
		tmpl string
		line int
	}{
		"child only":   {g, 4},
		"child+macro":  {"<macro>\ndef f(d):\n    return d\n</macro>\n" + g, 8},
		"child+vars":   {"<vars>\nx = 1\n</vars>\n" + g, 7},
		"child+output": {g + "<output returner=\"self\"/>\n", 4},
		"two children": {"<template>\n<group name=\"i\">\ninterface {{ intf }}\n  ip {{ ip | dns }}\n</group>\n</template>\n" + g, 10},
	} {
		t.Run(name, func(t *testing.T) {
			var lines []int
			for _, w := range hostWarnings(t, tc.tmpl) {
				if w.Kind == parser.TTPExportDNS && w.Values[0] == "rdns" {
					lines = append(lines, w.Line)
				}
			}
			if !slices.Equal(lines, []int{tc.line}) {
				t.Errorf("rdns warnings on lines %v, want [%d]", lines, tc.line)
			}
		})
	}
}

// A template gottp can't compile still has what Python TTP runs as code
// said, in the export's error: a jinja2 format set in a YAML body is no
// output gottp compiles (#952 review r952c).
func TestExportTTPHostAccessCompileError(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h }}\n</group>\n"
	_, _, err := parser.ExportTTP([]byte(grp + "<output load=\"yaml\">\nformat: jinja2\nx: \"{{ 7*7 }}\"\n</output>\n"))
	if err == nil || !strings.Contains(err.Error(), "can't compile") || !strings.Contains(err.Error(), "template line 4") || !strings.Contains(err.Error(), "Jinja2") {
		t.Fatalf("error %v, want gottp's compile error with the jinja2 warning", err)
	}
}

// A setting a list or mapping gives (a csv row's cells) is each a path to
// Python TTP's url, so each gets its own warning, not one of them joined
// with "," (#952 review r952d).
func TestExportTTPURLParts(t *testing.T) {
	const grp = "<group name=\"t\">\nhost {{ h }}\n</group>\n"
	for name, tmpl := range map[string]string{
		"csv key=":    grp + "<input name=\"in\" load=\"csv\" key=\"k\">\nn,k,/nonexistent-dir/data.txt\nq,url,x\n</input>\n",
		"json list":   grp + "<input name=\"in\" load=\"json\">\n{\"url\": [\"/nonexistent-dir/data.txt\", \"n\"]}\n</input>\n",
		"yaml map":    grp + "<input name=\"in\" load=\"yaml\">\nurl:\n  /nonexistent-dir/data.txt: x\n  n: y\n</input>\n",
		"ini section": grp + "<input name=\"in\" load=\"ini\">\n[url]\n/nonexistent-dir/data.txt = x\nn = y\n</input>\n",
	} {
		t.Run(name, func(t *testing.T) {
			var got [][]string
			for _, w := range hostWarnings(t, tmpl) {
				if w.Kind == parser.TTPExportReadsFile {
					got = append(got, w.Values)
				}
			}
			want := [][]string{{"/nonexistent-dir/data.txt"}, {"n"}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("url warnings' values %q, want %q", got, want)
			}
		})
	}
}
