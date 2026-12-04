package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
)

const (
	miParser = "example-os/1-2-3-a/interfaces-with-version"
	miSingle = "example-os/1-2-3-a/show-version"
)

// miCaptureText are texts only the multi-input parser's captures and
// approved output hold: no reply may carry them.
var miCaptureText = []string{"lab-rtr-alpha", "198.51.100.7", "Gi0/1"}

// multiInputLibrary copies the multi-input fixture library to a temporary
// folder.
func multiInputLibrary(t *testing.T) string {
	t.Helper()
	src := filepath.FromSlash("../../../../testdata/multi-input-library")
	root := filepath.Join(t.TempDir(), "lib")
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(src), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(p)))
		files[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, files)
	return root
}

func noCaptureText(t *testing.T, what string, r toolResult) {
	t.Helper()
	for _, v := range miCaptureText {
		if strings.Contains(r.text, v) {
			t.Errorf("%s: the reply holds %q from a multi-input capture:\n%s", what, v, r.text)
		}
	}
}

// MCP serves a multi-input parser whose sets pass the guard: list_parsers
// lists its inputs; read_parser returns each set's captures by input, its
// version evidence and approved output, and a set by its id (a single
// capture has none); check, infer_schema, run_tests and parse work on it,
// parse taking inputs (a set of captures) in place of text.
func TestMCPServesMultiInputParser(t *testing.T) {
	root := multiInputLibrary(t)
	if res, err := guard.Scan(os.DirFS(root), nil); err != nil || !res.Passed {
		t.Fatalf("the fixture doesn't pass the guard, so this test proves nothing: %v %+v", err, res)
	}
	cs := connect(t, cli.MCPConfig{Library: root})

	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"name": "interfaces with version"`) || !strings.Contains(r.text, `"path": "`+miParser+`"`) || r.data["passed"] != false {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	lp := findParser(t, r.data, miParser)
	if want := map[string]any{"interfaces": "show interfaces brief", "version": "show version"}; !reflect.DeepEqual(lp["inputs"], want) {
		t.Errorf("list_parsers inputs %v, want %v", lp["inputs"], want)
	}
	if single := findParser(t, r.data, miSingle); single["inputs"] != nil || single["command"] != "show version" {
		t.Errorf("list_parsers single-command parser: %v", single)
	}

	r = call(t, cs, "read_parser", map[string]any{"parser": miParser})
	if r.isError {
		t.Fatalf("read_parser:\n%s", r.text)
	}
	samples := r.data["samples"].([]any)
	if len(samples) != 2 {
		t.Fatalf("read_parser samples: %v", samples)
	}
	edge1, edge2 := samples[0].(map[string]any), samples[1].(map[string]any)
	if edge1["name"] != "edge-1" || edge1["path"] != miParser+"/samples/edge-1" || edge1["text"] != nil || edge1["version_source"] != "input" || edge1["version_input"] != "version" || edge1["version_evidence"] != nil {
		t.Errorf("read_parser edge-1: %v", edge1)
	}
	if want := map[string]any{"interfaces": "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 down\n", "version": "Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n"}; !reflect.DeepEqual(edge1["inputs"], want) {
		t.Errorf("read_parser edge-1 inputs %v, want %v", edge1["inputs"], want)
	}
	if ao, _ := edge1["approved_output"].(map[string]any); ao == nil || ao["path"] != miParser+"/expected/edge-1.json" || !strings.Contains(ao["text"].(string), "lab-rtr-alpha") {
		t.Errorf("read_parser edge-1 approved output: %v", edge1["approved_output"])
	}
	if !reflect.DeepEqual(edge2["inputs"], map[string]any{"interfaces": "", "version": "Example OS Software, Version 1.2(3)A\n"}) || !reflect.DeepEqual(edge2["expect_empty_inputs"], []any{"interfaces"}) || edge2["approved_output"] != nil {
		t.Errorf("read_parser edge-2: %v", edge2)
	}

	r = call(t, cs, "read_parser", map[string]any{"parser": miParser + "/samples/edge-2"})
	if r.isError || len(r.data["samples"].([]any)) != 1 || strings.Contains(r.text, "lab-rtr-alpha") {
		t.Fatalf("read_parser of a set:\n%s", r.text)
	}
	// A single capture has no id.
	for _, id := range []string{miParser + "/samples/edge-1/version", miParser + "/samples/edge-1/version.txt"} {
		if r := call(t, cs, "read_parser", map[string]any{"parser": id}); !r.isError || !strings.Contains(r.text, "is not a library path") {
			t.Errorf("read_parser %s:\n%s", id, r.text)
		}
	}

	// check and run_tests: edge-1 passes, edge-2 is unapproved.
	r = call(t, cs, "check", map[string]any{"parser": miParser})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"sample": "edge-1",
      "status": "pass"`) {
		t.Fatalf("check:\n%s", r.text)
	}
	r = call(t, cs, "run_tests", nil)
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"samples_unapproved": 1`) {
		t.Fatalf("run_tests:\n%s", r.text)
	}
	r = call(t, cs, "infer_schema", map[string]any{"parser": miParser})
	if r.isError || r.data["passed"] != true {
		t.Fatalf("infer_schema:\n%s", r.text)
	}

	// parse: a library set by name, and a set the LLM supplies.
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "sample": "edge-1"})
	if r.isError || r.data["passed"] != true || !strings.Contains(r.text, `"dev": "lab-rtr-alpha"`) {
		t.Fatalf("parse edge-1:\n%s", r.text)
	}
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "sample": "edge-2"})
	if r.isError || r.data["passed"] != true {
		t.Fatalf("parse edge-2 (its interfaces capture is expected empty):\n%s", r.text)
	}
	mine := map[string]any{"interfaces": "Gi0/5 203.0.113.5 up\n", "version": "Example OS Software, Version 1.2(3)A\nlab-sw-gamma uptime is 1 day\n"}
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "inputs": mine})
	if r.isError || r.data["passed"] != true || !strings.Contains(r.text, `"dev": "lab-sw-gamma"`) || !strings.Contains(r.text, `"ip": "203.0.113.5"`) {
		t.Fatalf("parse inputs:\n%s", r.text)
	}
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "inputs": map[string]any{"interfaces": "", "version": "Example OS Software, Version 1.2(3)A\n"}, "expect_empty_inputs": []string{"interfaces"}})
	if r.isError || r.data["passed"] != true {
		t.Fatalf("parse inputs with expect_empty_inputs:\n%s", r.text)
	}
	// A failing set the LLM supplies is a successful result whose report
	// carries the set as inputs.
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "inputs": map[string]any{"interfaces": "Gi0/5 203.0.113.5 up\nunmatched line\n", "version": "Example OS Software, Version 1.2(3)A\n"}})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"inputs": {`) || !strings.Contains(r.text, "unmatched line") {
		t.Fatalf("parse failing inputs:\n%s", r.text)
	}
	// A draft over the stored parser runs over its sets.
	tmpl, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(miParser), "template.ttp"))
	if err != nil {
		t.Fatal(err)
	}
	r = call(t, cs, "check", map[string]any{"parser": miParser, "template": string(tmpl)})
	if r.isError || !strings.Contains(r.text, `"status": "pass"`) {
		t.Fatalf("check of a draft:\n%s", r.text)
	}
	r = call(t, cs, "parse", map[string]any{"parser": miParser, "sample": "edge-1", "template": string(tmpl)})
	if r.isError || r.data["passed"] != true {
		t.Fatalf("parse edge-1 with a draft:\n%s", r.text)
	}
	// A draft with no parser reads the inputs it is given.
	r = call(t, cs, "parse", map[string]any{"template": string(tmpl), "inputs": mine})
	if r.isError || r.data["passed"] != true || !strings.Contains(r.text, `"dev": "lab-sw-gamma"`) {
		t.Fatalf("parse of a standalone multi-input draft:\n%s", r.text)
	}

	// The wrong kind of sample, and a set that isn't one capture per
	// declared input, are refused.
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"parser": miParser, "text": "Gi0/0 192.0.2.1 up\n"}, "is a multi-input parser: give inputs"},
		{map[string]any{"parser": miSingle, "inputs": mine}, "is a single-command parser: give text, not inputs"},
		{map[string]any{"parser": miParser, "inputs": map[string]any{"version": "x\n"}}, "has no capture of input"},
		{map[string]any{"parser": miParser, "inputs": map[string]any{"interfaces": "", "version": "", "extra": ""}}, "isn't declared"},
		{map[string]any{"parser": miParser, "sample": "edge-1", "inputs": mine}, "give exactly one of sample"},
		{map[string]any{"parser": miParser, "text": "x", "inputs": mine}, "give exactly one of sample"},
	} {
		if r := call(t, cs, "parse", c.args); !r.isError || !strings.Contains(r.text, c.want) {
			t.Errorf("parse %v: want an error with %q:\n%s", c.args, c.want, r.text)
		}
	}

	// The single-command parser beside it is served as before.
	if r := call(t, cs, "read_parser", map[string]any{"parser": miSingle}); r.isError || !strings.Contains(r.text, `"text": "Example OS Software, Version 1.2(3)A`) || strings.Contains(r.text, `"inputs"`) {
		t.Fatalf("read_parser on the single-command parser:\n%s", r.text)
	}
}

// findParser returns the list_parsers entry of the parser at dir.
func findParser(t *testing.T, data map[string]any, dir string) map[string]any {
	t.Helper()
	for _, p := range data["platforms"].([]any) {
		for _, v := range p.(map[string]any)["versions"].([]any) {
			for _, lp := range v.(map[string]any)["parsers"].([]any) {
				if lp := lp.(map[string]any); lp["path"] == dir {
					return lp
				}
			}
		}
	}
	t.Fatalf("list_parsers has no %s", dir)
	return nil
}

// A multi-input parser's failure reports are served through the guard as
// a single-command parser's: run_tests no longer withholds the whole run.
func TestMCPServesMultiInputFailureReports(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := filepath.Join(root, filepath.FromSlash(miParser), "template.ttp")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	// A routing failure fails every sample, with a report on each.
	if err := os.WriteFile(tmpl, []byte(strings.Replace(string(b), ` input="version"`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "run_tests", nil)
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"inputs": {`) || !strings.Contains(r.text, "input-routing") {
		t.Fatalf("run_tests:\n%s", r.text)
	}
	if r := call(t, cs, "run_tests", map[string]any{"paths": []string{miSingle}}); r.isError || r.data["passed"] != true {
		t.Fatalf("run_tests of the single-command parser:\n%s", r.text)
	}
	// A report quoting a value the guard blocks is blocked, as for any
	// parser.
	appendFile(t, filepath.Join(root, filepath.FromSlash(miParser), "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
	r = call(t, cs, "run_tests", nil)
	if !r.isError || !strings.HasPrefix(r.text, mcpserver.GuardBlockMessage) {
		t.Fatalf("run_tests with a blocked capture:\n%s", r.text)
	}
	noCaptureText(t, "run_tests", r)
}

// The 1 MiB cap applies to each capture of a set and to their sum.
func TestMCPMultiInputSizeCaps(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	big := strings.Repeat("x", mcpserver.MaxInputBytes+1)
	half := strings.Repeat("Gi0/0 192.0.2.1 up\n", mcpserver.MaxInputBytes/19/2+1)
	for _, c := range []struct {
		inputs map[string]any
		want   string
	}{
		{map[string]any{"interfaces": big, "version": ""}, `input "interfaces" is 1048577 bytes, over the 1 MiB`},
		{map[string]any{"interfaces": half, "version": half}, "over the 1 MiB (1048576 bytes) limit on the sum of a set's captures"},
	} {
		for _, args := range []map[string]any{{"parser": miParser, "inputs": c.inputs}, {"template": "<group name=\"a\" input=\"interfaces\">\n{{ x }}\n</group>\n", "inputs": c.inputs}} {
			r := call(t, cs, "parse", args)
			if !r.isError || !strings.Contains(r.text, c.want) {
				t.Errorf("parse: want %q, got:\n%.300s", c.want, r.text)
			}
		}
	}
	// Each capture under the cap, and their sum at it, is parsed.
	exact := strings.Repeat("y", mcpserver.MaxInputBytes-len("Example OS Software, Version 1.2(3)A\n"))
	if r := call(t, cs, "parse", map[string]any{"parser": miParser, "inputs": map[string]any{"interfaces": exact, "version": "Example OS Software, Version 1.2(3)A\n"}}); r.isError && strings.Contains(r.text, "limit") {
		t.Errorf("parse at the cap:\n%.300s", r.text)
	}
}

// save_parser makes a multi-input parser from name and inputs, may save a
// template over one with its inputs as they are, and refuses to change its
// inputs (a person's step), a call giving both a command and a name, a
// name with no inputs, and a save over one whose sets MCP withholds.
func TestMCPSaveParserMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	base := func(extra map[string]any) map[string]any {
		args := map[string]any{"platform": "Example OS", "software_version": "1.2(3)A"}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	newTmpl := "<group name=\"arp*\" input=\"arp\">\n{{ ip | IP }} {{ mac | MAC }}\n</group>\n<group name=\"macs*\" input=\"macs\">\n{{ mac | MAC }} {{ port | WORD }}\n</group>\n"
	r := call(t, cs, "save_parser", base(map[string]any{"name": "arp with macs", "inputs": map[string]any{"arp": "show ip arp", "macs": "show mac address-table"}, "template": newTmpl, "model_id": "example-model"}))
	if r.isError || r.data["saved"] != true || r.data["created"] != true || r.data["path"] != "example-os/1-2-3-a/arp-with-macs" {
		t.Fatalf("save_parser new multi-input parser:\n%s", r.text)
	}
	m, err := os.ReadFile(filepath.Join(root, "example-os", "1-2-3-a", "arp-with-macs", "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"format_version: 2\n", "name: arp with macs\n", "command_stem: arp-with-macs\n", "  arp: show ip arp\n", "  macs: show mac address-table\n", "generator: model\n"} {
		if !strings.Contains(string(m), want) {
			t.Errorf("manifest.yaml has no %q:\n%s", want, m)
		}
	}
	if strings.Contains(string(m), "command:") {
		t.Errorf("manifest.yaml has a command:\n%s", m)
	}

	// The fixture's own template saved over it, with its inputs as they
	// are: the gates pass on its sets.
	tmpl, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(miParser), "template.ttp"))
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{"interfaces": "show interfaces brief", "version": "show version"}
	before := treeSnapshot(t, root)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{base(map[string]any{"name": "interfaces with version", "inputs": map[string]any{"interfaces": "show interfaces brief", "version": "show version", "clock": "show clock"}, "template": string(tmpl)}), mcpserver.SaveInputsMessage + " " + miParser + "."},
		{base(map[string]any{"name": "interfaces with version", "inputs": map[string]any{"interfaces": "show interfaces", "version": "show version"}, "template": string(tmpl)}), mcpserver.SaveInputsMessage + " " + miParser + "."},
		{base(map[string]any{"name": "interfaces with version", "inputs": map[string]any{"intf": "show interfaces brief", "version": "show version"}, "template": string(tmpl)}), mcpserver.SaveInputsMessage + " " + miParser + "."},
		{base(map[string]any{"name": "interfaces with version", "template": string(tmpl)}), "a multi-input parser needs its inputs"},
		{base(map[string]any{"name": "interfaces with version", "command": "show interfaces brief", "inputs": inputs, "template": string(tmpl)}), "not both"},
		{base(map[string]any{"template": string(tmpl)}), "give command (a single-command parser), or name and inputs"},
		{base(map[string]any{"command": "interfaces with version", "template": string(tmpl)}), "is for \"Example OS\" \"1.2(3)A\" \"interfaces with version\", not this one"},
	} {
		r := call(t, cs, "save_parser", c.args)
		if !r.isError || !strings.Contains(r.text, c.want) {
			t.Errorf("save_parser %v: want %q:\n%s", c.args["inputs"], c.want, r.text)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save wrote")
	}
	r = call(t, cs, "save_parser", base(map[string]any{"name": "interfaces with version", "inputs": inputs, "template": string(tmpl)}))
	if r.isError || r.data["saved"] != true || r.data["created"] != false || r.data["previous_recorded"] != true {
		t.Fatalf("save_parser over the multi-input parser:\n%s", r.text)
	}
	m, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(miParser), "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(m), "version_input: version") || !strings.Contains(string(m), "expect_empty: [interfaces]") || !strings.Contains(string(m), "generator: model") {
		t.Errorf("manifest.yaml after the save:\n%s", m)
	}
	// Now model-made and unapproved: a second save over it is refused up
	// front, as over any parser whose samples MCP withholds.
	r = call(t, cs, "save_parser", base(map[string]any{"name": "interfaces with version", "inputs": inputs, "template": string(tmpl)}))
	if !r.isError || r.text != mcpserver.SaveWithheldMessage {
		t.Fatalf("save_parser over an unapproved multi-input parser:\n%s", r.text)
	}
}

// capturePlant is a library whose multi-input parser has one capture
// holding a value the guard blocks (secret), for the per-capture tests.
type capturePlant struct {
	input, secret string
	// probe returns the stored template with the variable capturing the
	// secret matched by a regular expression starting with first.
	probe func(first string) string
}

// plantCapture blocks a value in one capture of edge-1 of the
// multi-input fixture: its host name in the version capture, or a host
// name put in the interfaces capture, tagged sensitive.
func plantCapture(t *testing.T, root, input string) capturePlant {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(miParser))
	tmpl, err := os.ReadFile(filepath.Join(dir, "template.ttp"))
	if err != nil {
		t.Fatal(err)
	}
	switch input {
	case "version":
		appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
		return capturePlant{input, "lab-rtr-alpha", func(first string) string {
			return strings.Replace(string(tmpl), "{{ dev }}", `{{ dev | re("`+first+`[a-z0-9-]+") }}`, 1)
		}}
	default:
		replaceIn(t, filepath.Join(dir, "samples", "edge-1", "interfaces.txt"), "198.51.100.7 down", "198.51.100.7 lab-sw-beta9")
		replaceIn(t, filepath.Join(dir, "expected", "edge-1.json"), `"status": "down"`, `"status": "lab-sw-beta9"`)
		appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  interfaces.status: hostname\n")
		return capturePlant{input, "lab-sw-beta9", func(first string) string {
			return strings.Replace(string(tmpl), "{{ status }}", `{{ status | re("`+first+`[a-z0-9-]+") }}`, 1)
		}}
	}
}

// No capture's value can be recovered through any tool: with one capture
// of a set holding a value the guard blocks, every tool's reply is free of
// it, the parser and every sample id get one fixed reply, and a draft, a
// sample name or a save probing it (a regular expression matching the
// value's first letter, or not) gets byte-identical refusals, for each
// capture in turn.
func TestMCPMultiInputCaptureOracle(t *testing.T) {
	for _, input := range []string{"interfaces", "version"} {
		t.Run(input, func(t *testing.T) {
			root := multiInputLibrary(t)
			pl := plantCapture(t, root, input)
			if res, err := guard.Scan(os.DirFS(root), &guard.Options{Paths: []string{miParser + "/samples/edge-1/" + input + ".txt"}}); err != nil || res.Passed {
				t.Fatalf("the guard doesn't block the %s capture, so this test proves nothing: %v %+v", input, err, res)
			}
			cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
			before := treeSnapshot(t, root)
			hit, miss := pl.probe(pl.secret[:1]), pl.probe("q")
			free := func(what string, r toolResult) {
				t.Helper()
				if strings.Contains(r.text, pl.secret) {
					t.Errorf("%s: the reply holds the %s capture's value %q:\n%s", what, input, pl.secret, r.text)
				}
			}

			whole := call(t, cs, "read_parser", map[string]any{"parser": miParser})
			if !whole.isError || !strings.HasPrefix(whole.text, mcpserver.GuardBlockMessage) {
				t.Fatalf("read_parser: not blocked:\n%s", whole.text)
			}
			free("read_parser", whole)
			// Any set id, whether or not the set exists or holds the
			// capture, gets the parser's own reply.
			for _, set := range []string{"edge-1", "edge-2", "nope"} {
				if r := call(t, cs, "read_parser", map[string]any{"parser": miParser + "/samples/" + set}); !reflect.DeepEqual(r, whole) {
					t.Errorf("read_parser of set %s differs from the parser's reply:\n%s", set, r.text)
				}
			}
			for _, c := range []struct {
				tool string
				args func(tmpl string) map[string]any
				want string
			}{
				{"check", func(tmpl string) map[string]any { return map[string]any{"parser": miParser, "template": tmpl} }, mcpserver.WithheldMessage},
				{"parse", func(tmpl string) map[string]any {
					return map[string]any{"parser": miParser, "sample": "edge-1", "template": tmpl}
				}, mcpserver.WithheldMessage},
				{"infer_schema", func(tmpl string) map[string]any { return map[string]any{"parser": miParser, "template": tmpl} }, mcpserver.WithheldMessage},
				{"save_parser", func(tmpl string) map[string]any {
					return map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "name": "interfaces with version", "inputs": map[string]any{"interfaces": "show interfaces brief", "version": "show version"}, "template": tmpl}
				}, mcpserver.SaveWithheldMessage},
			} {
				h, m := call(t, cs, c.tool, c.args(hit)), call(t, cs, c.tool, c.args(miss))
				if !h.isError || !strings.HasPrefix(h.text, c.want) || h.data != nil {
					t.Errorf("%s with a probe: not refused up front:\n%s", c.tool, h.text)
				}
				if !reflect.DeepEqual(h, m) {
					t.Errorf("%s: the replies tell the probes apart:\nhit  %+v\nmiss %+v", c.tool, h, m)
				}
				free(c.tool, h)
			}
			for _, set := range []string{"edge-1", "edge-2", "nope"} {
				r := call(t, cs, "parse", map[string]any{"parser": miParser, "sample": set})
				if !r.isError || r.text != mcpserver.WithheldMessage+" (parser "+miParser+")" {
					t.Errorf("parse of set %s: not the fixed refusal:\n%s", set, r.text)
				}
			}
			// Every other call, of the stored parser, is guarded.
			for _, c := range []toolCall{
				{"list_parsers", nil},
				{"run_tests", nil},
				{"check", map[string]any{"parser": miParser}},
				{"infer_schema", map[string]any{"parser": miParser}},
				{"parse", map[string]any{"parser": miParser, "inputs": map[string]any{"interfaces": "Gi0/5 203.0.113.5 up\n", "version": "Example OS Software, Version 1.2(3)A\n"}}},
			} {
				free(c.tool, call(t, cs, c.tool, c.args))
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Fatal("a refused save wrote")
			}
		})
	}
}

// An --anonymize server serves a multi-input parser's sets anonymized,
// one mapping across the set's captures and approved output. A set one
// capture of which can't be anonymized (a glued copy of a value: a
// leftover) is withheld whole: its id gets no capture of it, and the
// parser's other sets are still served.
func TestMCPAnonymizeMultiInputParser(t *testing.T) {
	isolateConfig(t)
	root := multiInputLibrary(t)
	dir := filepath.Join(root, filepath.FromSlash(miParser))
	// The device's host name is in both captures of edge-1 (and in its
	// approved output), tagged sensitive under both variables.
	appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n  interfaces.status: hostname\n")
	replaceIn(t, filepath.Join(dir, "samples", "edge-1", "interfaces.txt"), "198.51.100.7 down", "198.51.100.7 lab-rtr-alpha")
	replaceIn(t, filepath.Join(dir, "expected", "edge-1.json"), `"status": "down"`, `"status": "lab-rtr-alpha"`)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	r := call(t, cs, "read_parser", map[string]any{"parser": miParser})
	if r.isError || r.data["anonymized"] != true || strings.Contains(r.text, `"withheld"`) || strings.Contains(r.text, "lab-rtr-alpha") {
		t.Fatalf("read_parser:\n%s", r.text)
	}
	edge1 := r.data["samples"].([]any)[0].(map[string]any)
	inputs := edge1["inputs"].(map[string]any)
	ver := strings.Split(inputs["version"].(string), "\n")[1]
	fake, _, _ := strings.Cut(ver, " uptime is ")
	if fake == "" || fake == "lab-rtr-alpha" || !strings.Contains(inputs["interfaces"].(string), " "+fake+"\n") || !strings.Contains(edge1["approved_output"].(map[string]any)["text"].(string), `"dev": "`+fake+`"`) {
		t.Fatalf("the host name doesn't have one fake (%q) across the set's captures and approved output:\n%s", fake, r.text)
	}
	for _, c := range []toolCall{
		{"check", map[string]any{"parser": miParser}},
		{"parse", map[string]any{"parser": miParser, "sample": "edge-1"}},
		{"read_parser", map[string]any{"parser": miParser + "/samples/edge-1"}},
		{"run_tests", nil},
	} {
		r := call(t, cs, c.tool, c.args)
		if r.isError || strings.Contains(r.text, "lab-rtr-alpha") {
			t.Errorf("%s %v:\n%s", c.tool, c.args, r.text)
		}
	}
	r = call(t, cs, "list_parsers", nil)
	if r.isError || strings.Contains(r.text, `"left_out"`) || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, miParser) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	if strings.Contains(mcpserver.LeftOutMessage, "multi-input") {
		t.Errorf("LeftOutMessage gives multi-input as a reason: %s", mcpserver.LeftOutMessage)
	}

	// The host name, tagged in the version capture only, glued to a letter
	// in the interfaces capture: that capture can't be anonymized, so the
	// set (both captures, its approved output) is withheld.
	isolateConfig(t)
	root = multiInputLibrary(t)
	dir = filepath.Join(root, filepath.FromSlash(miParser))
	appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
	replaceIn(t, filepath.Join(dir, "samples", "edge-1", "interfaces.txt"), "198.51.100.7 down", "198.51.100.7 lab-rtr-alphax")
	replaceIn(t, filepath.Join(dir, "expected", "edge-1.json"), `"status": "down"`, `"status": "lab-rtr-alphax"`)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs = connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	r = call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"withheld": [`) || !strings.Contains(r.text, `"`+miParser+`/samples/edge-1"`) || strings.Contains(r.text, `"left_out"`) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	noCaptureText(t, "list_parsers", r)
	r = call(t, cs, "read_parser", map[string]any{"parser": miParser})
	if r.isError || len(r.data["samples"].([]any)) != 1 || r.data["samples"].([]any)[0].(map[string]any)["name"] != "edge-2" || !strings.Contains(r.text, `"`+miParser+`/samples/edge-1"`) {
		t.Fatalf("read_parser with edge-1 withheld:\n%s", r.text)
	}
	noCaptureText(t, "read_parser", r)
	r = call(t, cs, "read_parser", map[string]any{"parser": miParser + "/samples/edge-1"})
	if !r.isError || !strings.Contains(r.text, "withheld samples are never served") {
		t.Fatalf("read_parser of the withheld set:\n%s", r.text)
	}
	noCaptureText(t, "read_parser edge-1", r)
	for _, c := range []toolCall{
		{"check", map[string]any{"parser": miParser}},
		{"run_tests", nil},
		{"parse", map[string]any{"parser": miParser, "sample": "edge-1"}},
	} {
		noCaptureText(t, c.tool, call(t, cs, c.tool, c.args))
	}
	// #533: a run whose selection holds the withheld set didn't test it,
	// so it doesn't pass, though every sample it ran does; a run of the
	// rest of the library still does.
	for _, paths := range [][]string{nil, {"example-os"}, {"example-os/1-2-3-a"}, {miParser}, {miSingle, miParser}} {
		args := map[string]any{}
		if paths != nil {
			args["paths"] = paths
		}
		r = call(t, cs, "run_tests", args)
		if r.isError || r.data["passed"] != false || !strings.Contains(r.text, mcpserver.WithheldSampleMessage) || !strings.Contains(r.text, `"path": "`+miParser+`/samples/edge-1"`) {
			t.Errorf("run_tests %v with a withheld set:\n%s", paths, r.text)
		}
		noCaptureText(t, "run_tests", r)
	}
	if r := call(t, cs, "run_tests", map[string]any{"paths": []string{miSingle}}); r.isError || r.data["passed"] != true || strings.Contains(r.text, mcpserver.WithheldSampleMessage) {
		t.Errorf("run_tests of the single-command parser:\n%s", r.text)
	}
}

func appendFile(t *testing.T, name, text string) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(b, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func replaceIn(t *testing.T, name, old, new string) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s doesn't hold %q", name, old)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// #533: a set the LLM supplies is its own, in the failure report too
// (/report/inputs): a failing parse of it on a stored parser is served,
// though it holds a private address the guard would block anywhere else.
// And a standalone multi-input draft (template and inputs, no parser)
// carries nothing from the library: its reply isn't scanned at all.
func TestMCPLLMInputsAreTheLLMs(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	const private = "10.20.30.40"
	failing := map[string]any{"interfaces": "Gi0/5 " + private + " up\nunmatched line\n", "version": "Example OS Software, Version 1.2(3)A\nlab-sw-gamma uptime is 1 day\n"}
	r := call(t, cs, "parse", map[string]any{"parser": miParser, "inputs": failing})
	if r.isError || r.data["passed"] != false || r.data["report"] == nil {
		t.Fatalf("parse of a failing set holding a private address:\n%s", r.text)
	}
	if inputs, _ := r.data["report"].(map[string]any)["inputs"].(map[string]any); inputs == nil || !strings.Contains(inputs["interfaces"].(string), private) {
		t.Fatalf("the report doesn't carry the set:\n%s", r.text)
	}

	// A standalone draft: every part of its reply is the LLM's, its input
	// names too (an input name may be digits and dots, so it can look
	// like an address), here in the report's expect_empty_inputs, which
	// no pointer of a stored parser's parse covers.
	draft := "<group name=\"interfaces*\" input=\"interfaces\">\n{{ name }} {{ ip | IP }} {{ status }}\n</group>\n<group name=\"other\" input=\"" + private + "\">\n{{ x }}\n</group>\n"
	r = call(t, cs, "parse", map[string]any{"template": draft, "inputs": map[string]any{"interfaces": failing["interfaces"], private: ""}, "expect_empty_inputs": []string{private}})
	if r.isError || r.data["passed"] != false {
		t.Fatalf("parse of a standalone multi-input draft:\n%s", r.text)
	}
	if ee, _ := r.data["report"].(map[string]any)["expect_empty_inputs"].([]any); len(ee) != 1 || ee[0] != private {
		t.Fatalf("the report doesn't carry expect_empty_inputs:\n%s", r.text)
	}
}
