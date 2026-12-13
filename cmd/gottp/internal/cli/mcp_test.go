package cli_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

var mcpNow = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

// connect starts the MCP server gottp mcp runs, over the SDK's in-memory
// transport, and returns a real client session to it.
func connect(t *testing.T, cfg cli.MCPConfig) *mcp.ClientSession {
	t.Helper()
	if cfg.Now == nil {
		cfg.Now = mcpNow
	}
	srv, err := cli.NewMCPServer(cfg)
	if err != nil {
		t.Fatalf("NewMCPServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cs.Close()
		ss.Wait()
		cancel()
	})
	return cs
}

type toolResult struct {
	isError bool
	text    string // every text content, joined
	data    map[string]any
	meta    map[string]any
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) toolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out toolResult
	out.isError = res.IsError
	var texts []string
	for _, c := range res.Content {
		tc, ok := c.(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s: content %T", name, c)
		}
		texts = append(texts, tc.Text)
	}
	out.text = strings.Join(texts, "\n")
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(b, &out.data)
	}
	out.meta = res.Meta
	return out
}

// approvedLibrary is newLibrary with its sample approved: every value is in
// a documentation range, so the guard passes it.
func approvedLibrary(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := testParserFiles(mcpParser, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "edge-1")
	files["example-os/platform.yaml"] = "platform: Example OS\n"
	writeTree(t, root, files)
	return root
}

// Templates for mcpParser: good passes, unmatched leaves the "down" line
// unmatched (gate 1 fails), and renamed passes the gates but no longer
// matches the approved output.
const (
	goodTmpl      = "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	unmatchedTmpl = "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} up\n</group>\n"
	renamedTmpl   = "<group name=\"interface*\">\n{{ port | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	clockTmpl     = "<group name=\"clock\">\n{{ time | WORD }} {{ zone | WORD }}\n</group>\n"
)

const mcpParser = tInterfaces

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func TestMCPToolListIsExactAndHasNoPersonStep(t *testing.T) {
	root := approvedLibrary(t)
	read := []string{"check", "coverage", "infer_schema", "infer_schema_json", "list_parsers", "parse", "read_parser", "reduce", "run_tests"}
	if got := toolNames(t, connect(t, cli.MCPConfig{Library: root})); !reflect.DeepEqual(got, read) {
		t.Fatalf("tools without --allow-write: %v, want %v", got, read)
	}
	all := toolNames(t, connect(t, cli.MCPConfig{Library: root, AllowWrite: true}))
	if want := append(append([]string{}, read...), "save_parser"); !sortedEqual(all, want) {
		t.Fatalf("tools with --allow-write: %v, want %v", all, want)
	}
	// No tool is, or does, a person step: no word of a person step's name
	// is in a tool's name, but for the nouns naming what the read tools
	// read ("parser new", "sample add").
	nouns := map[string]bool{"parser": true, "sample": true}
	for _, step := range library.PersonSteps() {
		for _, word := range strings.Fields(step) {
			if nouns[word] {
				continue
			}
			for _, name := range all {
				for _, part := range strings.Split(name, "_") {
					if part == word {
						t.Errorf("tool %s matches person step %q", name, step)
					}
				}
			}
		}
	}
}

func sortedEqual(a, b []string) bool {
	a, b = sortedCopyOf(a), sortedCopyOf(b)
	return reflect.DeepEqual(a, b)
}

func sortedCopyOf(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}

// No tool approves, stamps, accepts a finding or writes anything: every
// read-only tool leaves the library byte for byte as it was.
func TestMCPReadToolsWriteNothing(t *testing.T) {
	root := approvedLibrary(t)
	before := treeSnapshot(t, root)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	tmpl := goodTmpl
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": mcpParser}},
		{"parse", map[string]any{"parser": mcpParser, "sample": "edge-1"}},
		{"parse", map[string]any{"parser": mcpParser, "text": "Gi0/9 192.0.2.9 up\n", "template": tmpl}},
		{"check", map[string]any{"parser": mcpParser}},
		{"check", map[string]any{"parser": mcpParser, "template": tmpl}},
		{"infer_schema", map[string]any{"parser": mcpParser}},
		{"infer_schema_json", map[string]any{"platform": "Example OS", "command_stem": "show-interfaces-brief", "samples": map[string]any{"a": nxosMany}}},
		{"run_tests", nil},
	} {
		if r := call(t, cs, c.name, c.args); r.isError {
			t.Errorf("%s %v: isError: %s", c.name, c.args, r.text)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("the library changed:\nbefore %v\nafter  %v", before, after)
	}
}

func TestMCPListAndReadParser(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "list_parsers", nil)
	if r.isError || r.data["kind"] != "parsers" || r.data["library_id"] != libraryID(t, root) || !strings.HasPrefix(r.data["library_digest"].(string), mcpserver.KeyedDigestPrefix) {
		t.Fatalf("list_parsers: %+v", r)
	}
	if !strings.Contains(r.text, `"path": "`+mcpParser+`"`) || !strings.Contains(r.text, `"status": "pass"`) {
		t.Fatalf("list_parsers tree:\n%s", r.text)
	}
	r = call(t, cs, "read_parser", map[string]any{"parser": mcpParser})
	if r.isError || r.data["kind"] != "parser" || !strings.Contains(r.text, "Gi0/0 192.0.2.1 up") || !strings.Contains(r.text, "approved_output") {
		t.Fatalf("read_parser:\n%s", r.text)
	}
	if r := call(t, cs, "read_parser", map[string]any{"parser": "example-os/1-2-3-a/nope"}); !r.isError {
		t.Fatalf("an unknown parser is a call failure: %+v", r)
	}
}

// A failing parser is a successful call holding the failure report; isError
// is for call failures.
func TestMCPFailingParserIsASuccessfulResult(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	// A draft that leaves a line unmatched fails gate 1.
	r := call(t, cs, "check", map[string]any{"parser": mcpParser, "template": unmatchedTmpl})
	if r.isError {
		t.Fatalf("a failing check is isError: %s", r.text)
	}
	if r.data["kind"] != "check" || r.data["passed"] != false || r.data["library_id"] != libraryID(t, root) {
		t.Fatalf("check result: %s", r.text)
	}
	if reps, _ := r.data["reports"].([]any); len(reps) == 0 {
		t.Fatalf("no failure report: %s", r.text)
	}
	// run_tests on a library with an unapproved sample: a failing run is a
	// result too.
	writeTree(t, root, map[string]string{mcpParser + "/samples/edge-2.txt": "Gi0/2 192.0.2.7 up\n"})
	addSample(t, root, mcpParser, "edge-2")
	r = call(t, cs, "run_tests", nil)
	if r.isError || r.data["kind"] != "test" || r.data["passed"] != false {
		t.Fatalf("run_tests: %+v", r)
	}
	// A bad path is a call failure.
	if r := call(t, cs, "run_tests", map[string]any{"paths": []string{"../x"}}); !r.isError {
		t.Fatalf("bad path: %+v", r)
	}
	if r := call(t, cs, "parse", map[string]any{"parser": mcpParser}); !r.isError {
		t.Fatalf("parse with neither sample nor text: %+v", r)
	}
}

// addSample adds a sample entry to the parser's manifest.
func addSample(t *testing.T, root, dir, name string) {
	t.Helper()
	appendView(t, root, dir+"/manifest.yaml", "  "+name+":\n    software_version: 1.2(3)A\n    version_source: asserted\n")
}

// The guard blocks responses carrying library data with unaccepted
// findings: isError, a fixed message and the files involved only, with no
// masked preview. A draft or a sample name on such a parser is refused up
// front.
func TestMCPGuardBlocksWithoutPreviews(t *testing.T) {
	root := anonLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	for _, c := range []struct {
		name  string
		args  map[string]any
		start string
	}{
		{"read_parser", map[string]any{"parser": aDir}, mcpserver.GuardBlockMessage},
		{"read_parser", map[string]any{"parser": aDir + "/samples/edge-2"}, mcpserver.GuardBlockMessage},
		{"check", map[string]any{"parser": aDir}, mcpserver.GuardBlockMessage},
		{"infer_schema", map[string]any{"parser": aDir}, mcpserver.GuardBlockMessage},
		{"parse", map[string]any{"parser": aDir, "sample": "edge-1"}, mcpserver.WithheldMessage},
		{"check", map[string]any{"parser": aDir, "template": "interface {{ name }} host {{ hostname }} ip {{ ip }} mac 02:00:00:00:00:01\n"}, mcpserver.WithheldMessage},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError {
			t.Errorf("%s %v: not blocked:\n%s", c.name, c.args, r.text)
			continue
		}
		if !strings.HasPrefix(r.text, c.start) || strings.Contains(r.text, "preview") || strings.Contains(r.text, "finding") || strings.Contains(r.text, "{") {
			t.Errorf("%s: not a fixed block:\n%s", c.name, r.text)
		}
		for _, v := range realValues {
			if strings.Contains(r.text, v) {
				t.Errorf("%s: the response holds %s:\n%s", c.name, v, r.text)
			}
		}
		if r.data != nil {
			t.Errorf("%s: a block carries structured content", c.name)
		}
	}
	// A passing run carries no sample, so it isn't blocked.
	if r := call(t, cs, "run_tests", nil); r.isError || r.data["passed"] != true {
		t.Fatalf("run_tests: %+v", r)
	}
}

// Output from sample text the LLM supplied itself is not scanned.
func TestMCPLLMSuppliedTextIsNotScanned(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "parse", map[string]any{"parser": mcpParser, "text": "Gi0/7 10.9.8.7 up\n"})
	if r.isError || r.data["passed"] != true || !strings.Contains(r.text, "10.9.8.7") {
		t.Fatalf("parse of LLM text: %+v", r)
	}
	// Failing on its own text, with its own text in the report.
	r = call(t, cs, "parse", map[string]any{"parser": mcpParser, "text": "Gi0/7 10.9.8.7 up\nhost core-rtr9 at 10.9.8.8\n"})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, "10.9.8.8") {
		t.Fatalf("failing parse of LLM text: %+v", r)
	}
	// A draft with no parser: nothing from the library.
	r = call(t, cs, "parse", map[string]any{"template": "{{ a }} {{ b }}\n", "text": "x 10.9.8.7\n"})
	if r.isError || !strings.Contains(r.text, "10.9.8.7") {
		t.Fatalf("draft parse: %+v", r)
	}
	// LLM text on a parser whose samples hold findings is still the LLM's.
	root = anonLibrary(t)
	cs = connect(t, cli.MCPConfig{Library: root})
	r = call(t, cs, "parse", map[string]any{"parser": aDir, "text": "interface Gi0/3 host lab-rtr ip 10.9.8.7 mac 02:00:00:00:00:09\n"})
	if r.isError || !strings.Contains(r.text, "10.9.8.7") {
		t.Fatalf("LLM text on a parser with findings: %+v", r)
	}
	for _, v := range realValues {
		if strings.Contains(r.text, v) {
			t.Fatalf("the response holds the library's %s", v)
		}
	}
}

func TestMCPAnonymize(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	// A missing key fails at startup.
	if _, err := cli.NewMCPServer(cli.MCPConfig{Library: root, Anonymize: true}); err == nil || !strings.Contains(err.Error(), "no anonymizer key") {
		t.Fatalf("missing key: %v", err)
	}
	if r := run(t, root, "mcp", "--anonymize"); r.code != 2 || !strings.Contains(r.stderr, "no anonymizer key") || r.stdout != "" {
		t.Fatalf("gottp mcp --anonymize without a key: %+v", r)
	}
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	before := treeSnapshot(t, root)
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": aDir}},
		{"parse", map[string]any{"parser": aDir, "sample": "edge-1"}},
		{"check", map[string]any{"parser": aDir}},
		// A draft with no digits in its literals: TTP turns a literal's
		// digits into \d+, so a literal MAC would match a fake one made of
		// decimal digits only (see TestMCPDraftTemplateTextIsTheLLMs).
		{"check", map[string]any{"parser": aDir, "template": "interface {{ name }} host {{ hostname }} ip {{ ip }} mac {{ mac }}\n"}},
		{"infer_schema", map[string]any{"parser": aDir}},
		{"run_tests", nil},
	} {
		r := call(t, cs, c.name, c.args)
		if r.isError {
			t.Errorf("%s: isError:\n%s", c.name, r.text)
		}
		if !strings.HasPrefix(r.text, "ANONYMIZED:") || r.meta["gottp/anonymized"] != true {
			t.Errorf("%s: not labelled: meta %v\n%s", c.name, r.meta, r.text)
		}
		for _, v := range realValues {
			if strings.Contains(r.text, v) {
				t.Errorf("%s: holds the original %s", c.name, v)
			}
		}
	}
	r := call(t, cs, "read_parser", map[string]any{"parser": aDir})
	if r.data["anonymized"] != true || !strings.Contains(r.text, "interface Gi0/0 host ") {
		t.Fatalf("read_parser:\n%s", r.text)
	}
	// The LLM can't turn it off: no tool takes such an argument.
	if r := call(t, cs, "read_parser", map[string]any{"parser": aDir, "anonymize": false}); !r.isError {
		t.Fatalf("an anonymize argument is accepted: %s", r.text)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("--anonymize wrote to the library")
	}
}

func TestMCPSaveParserNeedsAllowWrite(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "save_parser", Arguments: map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": clockTmpl}})
	if err == nil && !res.IsError {
		t.Fatal("save_parser ran without --allow-write")
	}
	if _, err := os.Stat(filepath.Join(root, "example-os", "2-0")); err == nil {
		t.Fatal("it wrote")
	}
}

func TestMCPSaveParserCreatesAParser(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := listTree(t, root)
	r := call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "2.0(1)", "command": "show clock",
		"template": clockTmpl, "model_id": "example-model", "sensitive": map[string]any{"zone": "hostname"},
	})
	if r.isError || r.data["saved"] != true || r.data["created"] != true {
		t.Fatalf("save_parser: %+v", r)
	}
	dir := "example-os/2-0-1/show-clock"
	want := []any{dir + "/manifest.yaml", dir + "/template.ttp"}
	if !reflect.DeepEqual(r.data["changed"], want) {
		t.Fatalf("changed %v, want %v", r.data["changed"], want)
	}
	after := listTree(t, root)
	var added []string
	for _, p := range after {
		if !contains(before, p) {
			added = append(added, p)
		}
	}
	const cmd = "example-os/commands/show-clock"
	if want := []string{cmd, cmd + "/command.yaml", cmd + "/templates", cmd + "/templates.yaml", cmd + "/templates/1.ttp", "example-os/versions/2-0-1.yaml"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added %v, want %v", added, want)
	}
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		t.Fatalf("the library doesn't load: %v", err)
	}
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == dir {
			p = q
		}
	}
	pv := p.Manifest.Provenance
	if pv.Generator != "model" || pv.ModelID != "example-model" || pv.Created != "2026-12-02T10:00:00Z" || pv.GottpVersion != "" || pv.Accepted != "" || pv.AllowlistVersion == nil || p.Manifest.Sensitive["zone"] != "hostname" {
		t.Fatalf("manifest: %+v", p.Manifest)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestMCPSaveParserReplacesOnlyAllowedFiles(t *testing.T) {
	root := approvedLibrary(t)
	writeTree(t, root, map[string]string{
		mcpParser + "/guard.yaml": "format_version: 1\naccepted: []\n",
	})
	before := treeSnapshot(t, root)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	// A template whose output differs from the approved output: the
	// compare mismatch doesn't block the save.
	r := call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief",
		"template": renamedTmpl,
	})
	if r.isError || r.data["saved"] != true || r.data["created"] != false || r.data["previous_recorded"] != true {
		t.Fatalf("save_parser: %+v", r)
	}
	after := treeSnapshot(t, root)
	var changed []string
	for _, e := range after {
		if !contains(before, e) {
			p, _, _ := strings.Cut(e, " sha256:")
			changed = append(changed, p)
		}
	}
	want := []string{"example-os/commands/show-interfaces-brief/templates.yaml", "example-os/commands/show-interfaces-brief/templates/1.ttp"}
	if !reflect.DeepEqual(changed, want) || len(after) != len(before) {
		t.Fatalf("changed %v, want %v", changed, want)
	}
	p, err := viewParser(root, mcpParser)
	if err != nil {
		t.Fatal(err)
	}
	if prev := p.Manifest.Provenance.Previous; prev == nil || prev.Generator != "human" {
		t.Fatalf("the earlier provenance isn't recorded: %+v", p.Manifest.Provenance)
	}
	if len(p.Manifest.Samples) != 1 || p.Manifest.Samples["edge-1"].VersionSource != "asserted" {
		t.Fatalf("the sample entries changed: %+v", p.Manifest.Samples)
	}
	// The mismatch's report is for a person to see: the template is
	// model-made and unapproved now, so the run says only that.
	if r := call(t, cs, "run_tests", nil); r.isError || strings.Contains(r.text, `"status": "fail"`) || strings.Contains(r.text, "192.0.2.1") {
		t.Fatalf("run_tests after save: %+v", r)
	}
}

func TestMCPSaveParserRefusals(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	for _, c := range []struct {
		why  string
		args map[string]any
		msg  string
	}{
		{"gate 1 fails on a sample", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": unmatchedTmpl}, mcpserver.SaveGateMessage},
		{"a new parser that doesn't compile", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": "<group name=\"a\">\n{{ x }\n"}, "refused"},
		{"a schema that doesn't validate", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": clockTmpl, "schema": "module broken {"}, "refused"},
		{"no such platform", map[string]any{"platform": "Other OS", "software_version": "1", "command": "show clock", "template": clockTmpl}, "no platform folder"},
		{"a platform that doesn't match platform.yaml", map[string]any{"platform": "EXAMPLE os", "software_version": "1", "command": "show clock", "template": clockTmpl}, "doesn't match"},
		{"a path out of the library", map[string]any{"platform": "..", "software_version": "..", "command": "x", "template": clockTmpl}, "names no folder"},
	} {
		r := call(t, cs, "save_parser", c.args)
		if !r.isError || !strings.Contains(r.text, c.msg) {
			t.Errorf("%s: %+v", c.why, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("a refused save wrote:\nbefore %v\nafter  %v", before, after)
	}
}

func TestMCPSaveParserRefusesSymlinks(t *testing.T) {
	root := approvedLibrary(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "example-os", "3-0")); err != nil {
		t.Skip("no symlinks:", err)
	}
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "3.0", "command": "show clock", "template": clockTmpl})
	if !r.isError {
		t.Fatalf("saved through a symlink: %+v", r)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the library: %v", entries)
	}
}

// gottp mcp speaks MCP on stdout and nothing else.
func TestMCPCommandStdoutIsTheProtocol(t *testing.T) {
	root := approvedLibrary(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr strings.Builder
	done := make(chan int)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lines []string
	recR, recW := io.Pipe()
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			lines = append(lines, sc.Text())
			recW.Write(append(sc.Bytes(), '\n'))
		}
		recW.Close()
	}()
	go func() {
		done <- cli.Run(ctx, cli.Invocation{Args: []string{"mcp", "--library", root}, Stdin: inR, Stdout: outW, Stderr: &stderr, Dir: root})
		outW.Close()
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil).Connect(ctx, &mcp.IOTransport{Reader: recR, Writer: inW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := call(t, cs, "list_parsers", nil); r.isError {
		t.Fatalf("list_parsers: %+v", r)
	}
	cs.Close()
	inW.Close()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(lines) == 0 {
		t.Fatal("nothing on stdout")
	}
	for _, l := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(l), &msg); err != nil || msg["jsonrpc"] != "2.0" {
			t.Fatalf("stdout holds a line that isn't an MCP message: %q", l)
		}
	}
	if !strings.Contains(stderr.String(), "gottp mcp: serving library") {
		t.Fatalf("stderr: %q", stderr.String())
	}
}

// Every result leaves through one guarded function: the server registers
// tools in one place (addTool), and only server.go builds an MCP result.
func TestMCPOneResponsePath(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "mcpserver", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatal("no mcpserver sources", err)
	}
	var addTool, results int
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		addTool += strings.Count(src, "mcp.AddTool(") + strings.Count(src, ".AddTool(")
		n := strings.Count(src, "mcp.CallToolResult{")
		if n > 0 && filepath.Base(f) != "server.go" {
			t.Errorf("%s builds an MCP result outside respond", f)
		}
		results += n
		if strings.Contains(src, "StructuredContent") && filepath.Base(f) != "server.go" {
			t.Errorf("%s sets structured content outside respond", f)
		}
	}
	// mcp.AddTool( also counts as .AddTool(, so one call counts twice.
	if addTool != 2 {
		t.Fatalf("tools are registered in %d places, want one (addTool)", addTool/2)
	}
	if results != 3 {
		t.Fatalf("server.go builds an MCP result in %d places; review that each is respond's", results)
	}
}

// Inputs and parses are bounded: an input over 1 MiB, or a parse past the
// time limit, is a call failure.
func TestMCPLimits(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true, ParseTimeout: 100 * time.Millisecond})
	big := strings.Repeat("x", 1<<20+1)
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"parse", map[string]any{"parser": mcpParser, "text": big}},
		{"parse", map[string]any{"parser": mcpParser, "text": "x\n", "template": big}},
		{"parse", map[string]any{"parser": mcpParser, "text": "x\n", "template": goodTmpl, "schema": big}},
		{"check", map[string]any{"parser": mcpParser, "template": big}},
		{"infer_schema", map[string]any{"parser": mcpParser, "template": big}},
		{"save_parser", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": big}},
		{"save_parser", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": clockTmpl, "schema": big}},
	} {
		if r := call(t, cs, c.name, c.args); !r.isError || !strings.Contains(r.text, "1 MiB") {
			t.Errorf("%s: an input over 1 MiB: %+v", c.name, r.text[:min(len(r.text), 300)])
		}
	}
	loop := "<macro>\ndef m(d):\n    while True:\n        pass\n</macro>\n<group name=\"interface*\" macro=\"m\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"parse", map[string]any{"text": "Gi0/0 192.0.2.1 up\n", "template": loop}},
		{"check", map[string]any{"parser": mcpParser, "template": loop}},
	} {
		start := time.Now()
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.Contains(r.text, "time limit") {
			t.Errorf("%s: a parse past the time limit: %+v", c.name, r)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s took %s", c.name, d)
		}
	}
}
