package bridge_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// fixtureDir is the invented library the editor's manual check uses too.
const fixtureDir = "../../testdata/example-library"

const (
	pInterfaces = "example-os/1-2-3-a/show-interfaces-brief"
	pArpStale   = "example-os/1-2-3-a/show-arp"
	pArpPass    = "other-os/9-0/show-arp"
)

// engineFS is the fixture read straight from disk: what the gottp command
// gives the engine.
func engineFS() fs.FS { return os.DirFS(fixtureDir) }

// engineView is the fixture's view (library.View): each parser as a
// parser folder.
func engineView() fs.FS {
	lib, _ := library.Load(engineFS())
	return lib.View()
}

// files reads the fixture as JavaScript passes it: every file, keyed by
// library-relative path, and each parser's folder of the library's view
// (bridge.View), which the editor holds beside them.
func files(t *testing.T) bridge.Files {
	t.Helper()
	out := bridge.Files{}
	err := fs.WalkDir(engineFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(engineFS(), p)
		out[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	view, resp := bridge.View(out)
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	for _, f := range view {
		out[f.Path] = f.Data
	}
	return out
}

// only keeps the files under dir/.
func only(f bridge.Files, dir string) bridge.Files {
	out := bridge.Files{}
	for p, b := range f {
		if strings.HasPrefix(p, dir+"/") {
			out[p] = b
		}
	}
	return out
}

// engineJSON is the engine's own JSON for v, as the gottp command writes it
// with --format json (compact here; the command indents).
func engineJSON(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// decode reads a response as JavaScript does, from its JSON.
func decode(t *testing.T, r *bridge.Response) bridge.Response {
	t.Helper()
	var out bridge.Response
	if err := json.Unmarshal([]byte(r.JSON()), &out); err != nil {
		t.Fatalf("response isn't JSON: %v\n%s", err, r.JSON())
	}
	return out
}

func wantResult(t *testing.T, r *bridge.Response, want string) {
	t.Helper()
	got := decode(t, r)
	if got.Error != "" {
		t.Fatalf("error: %s (problems %v)", got.Error, got.Problems)
	}
	if string(got.Result) != want {
		t.Errorf("bridge JSON differs from the engine's:\n got %s\nwant %s", got.Result, want)
	}
}

func TestTestEqualsEngine(t *testing.T) {
	for _, paths := range [][]string{nil, {pArpStale}, {"other-os"}} {
		res, err := library.Test(engineFS(), &library.TestOptions{Paths: paths, GottpVersion: "v9.9.9"})
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, bridge.Test(files(t), bridge.TestOptions{Paths: paths, GottpVersion: "v9.9.9"}), engineJSON(t, res))
	}
}

func TestTestBadPath(t *testing.T) {
	_, err := library.Test(engineFS(), &library.TestOptions{Paths: []string{"nowhere"}})
	got := decode(t, bridge.Test(files(t), bridge.TestOptions{Paths: []string{"nowhere"}}))
	if err == nil || got.Error != err.Error() || got.Result != nil {
		t.Errorf("got %+v, want the engine's error %v", got, err)
	}
}

func TestCheckEqualsEngine(t *testing.T) {
	for _, dir := range []string{pInterfaces, pArpStale, pArpPass} {
		p, err := parser.Load(engineView(), dir)
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Check()
		if err != nil {
			t.Fatal(err)
		}
		// Single-parser calls pass only that parser's files.
		wantResult(t, bridge.Check(only(files(t), dir), dir), engineJSON(t, res))
	}
}

func TestParseEqualsEngine(t *testing.T) {
	text := []byte("Gi0/0 192.0.2.1 up\nGi0/3 198.51.100.7 down\n")
	p, err := parser.Load(engineView(), pInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	for _, expectEmpty := range []bool{false, true} {
		res, err := p.Parse("draft", text, &parser.ParseOptions{ExpectEmpty: expectEmpty})
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, bridge.Parse(only(files(t), pInterfaces), pInterfaces, "draft", text, expectEmpty), engineJSON(t, res))
	}
}

// The editor runs the engine on a template the person hasn't saved yet: the
// files it passes hold the edited template, and the verdict is the engine's.
func TestParseEditedTemplate(t *testing.T) {
	f := only(files(t), pInterfaces)
	f[pInterfaces+"/template.ttp"] = []byte(strings.Replace(string(f[pInterfaces+"/template.ttp"]), "{{ status | WORD }}", "{{ state | WORD }}", 1))
	got := decode(t, bridge.Parse(f, pInterfaces, "edge-1", f[pInterfaces+"/samples/edge-1.txt"], false))
	var res parser.ParseResult
	if err := json.Unmarshal(got.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Sample.Gate2 == nil || res.Sample.Gate2.Passed {
		t.Errorf("a capture the schema doesn't know must fail gate 2: %s", got.Result)
	}
}

func TestParserLoadProblems(t *testing.T) {
	f := only(files(t), pArpPass)
	f[pArpPass+"/notes.txt"] = []byte("stray\n")
	_, err := parser.Load(f.FS(), pArpPass)
	got := decode(t, bridge.Check(f, pArpPass))
	if err == nil || got.Error != err.Error() || len(got.Problems) != 1 || got.Problems[0].Path != pArpPass+"/notes.txt" {
		t.Errorf("got %+v, want the engine's load error %v", got, err)
	}
}

func TestLoad(t *testing.T) {
	got := decode(t, bridge.Load(files(t)))
	if got.Error != "" || len(got.Problems) != 0 {
		t.Fatalf("got %+v", got)
	}
	var res bridge.LoadResult
	if err := json.Unmarshal(got.Result, &res); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Load(engineFS())
	if err != nil {
		t.Fatal(err)
	}
	d, _ := library.Digest(engineFS())
	if res.Kind != bridge.KindLoad || res.ID != lib.Config.ID || res.Name != lib.Config.Name || res.Digest != d || res.FormatVersion != 1 {
		t.Errorf("identity: %+v", res)
	}
	var paths []string
	for _, p := range res.Parsers {
		paths = append(paths, p.Parser.Path)
	}
	var want []string
	for _, p := range lib.Parsers {
		want = append(want, p.Dir)
	}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("parsers %v, want %v", paths, want)
	}
	if len(res.Platforms) != 2 || res.Platforms[0].Path != "example-os" || res.Platforms[0].DisplayName != "Example OS (invented)" ||
		!reflect.DeepEqual(res.Platforms[1].SoftwareVersions, []string{"other-os/9-0", "other-os/unknown"}) {
		t.Errorf("platforms: %+v", res.Platforms)
	}
	var ifp bridge.ParserEntry
	for _, p := range res.Parsers {
		if p.Parser.Path == pInterfaces {
			ifp = p
		}
	}
	wantIf := bridge.ParserEntry{
		Generator: "human",
		Manifest:  pInterfaces + "/manifest.yaml",
		Parser:    parser.ParserRef{Path: pInterfaces, Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show interfaces brief", CommandStem: "show-interfaces-brief"},
		Samples: []bridge.SampleEntry{
			{Expected: pInterfaces + "/expected/edge-1.json", Name: "edge-1", Path: pInterfaces + "/samples/edge-1.txt", SoftwareVersion: "1.2(3)A", VersionSource: "asserted"},
			{Name: "edge-2", Path: pInterfaces + "/samples/edge-2.txt", SoftwareVersion: "1.2(3)A", VersionSource: "asserted"},
		},
		Schema:       pInterfaces + "/schema.yang",
		SchemaModule: "example-os-show-interfaces-brief",
		Template:     pInterfaces + "/template.ttp",
	}
	if !reflect.DeepEqual(ifp, wantIf) {
		t.Errorf("parser entry:\n got %+v\nwant %+v", ifp, wantIf)
	}
	// Every path the result names is one of the files passed in.
	f := files(t)
	for _, p := range res.Parsers {
		for _, fp := range []string{p.Manifest, p.Template, p.Schema} {
			if _, ok := f[fp]; fp != "" && !ok {
				t.Errorf("%s isn't a file", fp)
			}
		}
	}
}

// A broken library still shows the parsers that loaded, with every problem
// the engine's loader lists.
func TestLoadBroken(t *testing.T) {
	f := files(t)
	f["other-os/commands/show-arp/stray.txt"] = []byte("x\n")
	f["example-os/platform.yaml"] = []byte("platform: Example OS\ncolour: blue\n")
	_, err := library.Load(f.FS())
	le, ok := err.(*parser.LoadError)
	if !ok {
		t.Fatalf("the engine should fail to load: %v", err)
	}
	got := decode(t, bridge.Load(f))
	if got.Error != "" || len(got.Problems) != len(le.Problems) {
		t.Fatalf("got %+v, want the engine's %d problems", got, len(le.Problems))
	}
	for i, p := range le.Problems {
		if got.Problems[i] != *p {
			t.Errorf("problem %d: %+v, want %+v", i, got.Problems[i], *p)
		}
	}
	var res bridge.LoadResult
	if err := json.Unmarshal(got.Result, &res); err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Parsers {
		if p.Parser.Path == pArpPass {
			t.Errorf("%s doesn't load and mustn't be listed", pArpPass)
		}
	}
	if len(res.Parsers) == 0 || res.Digest == "" {
		t.Errorf("the parsers that load and the digest are still given: %+v", res)
	}
}

func zipOf(t *testing.T, entries map[string]string, extra func(*zip.Writer)) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(entries[n]))
	}
	if extra != nil {
		extra(zw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func fixtureEntries(t *testing.T) map[string]string {
	m := map[string]string{}
	for p, b := range realOnly(files(t)) {
		m[p] = string(b)
	}
	return m
}

func TestImportZip(t *testing.T) {
	entries := fixtureEntries(t)
	entries[".git/HEAD"] = "ref: refs/heads/main\n"
	entries["example-os/.DS_Store"] = "x"
	got, resp := bridge.ImportZip(zipOf(t, entries, func(zw *zip.Writer) {
		zw.Create("example-os/") // a folder entry
	}))
	r := decode(t, resp)
	if r.Error != "" {
		t.Fatalf("import: %+v", r)
	}
	if !reflect.DeepEqual(got, realOnly(files(t))) {
		t.Errorf("imported files differ from the fixture (dot entries must be left out)")
	}
	var res bridge.ZipImportResult
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	d, _ := library.Digest(engineFS())
	if res.Digest != d || res.Name != "example-parsers" || res.Kind != bridge.KindZipImport || len(res.Files) != len(got) {
		t.Errorf("result %+v; want the folder's digest %s", res, d)
	}
}

// Import goes through the library loader and imports nothing on any error.
func TestImportZipRefuses(t *testing.T) {
	broken := fixtureEntries(t)
	broken["other-os/commands/show-arp/stray.txt"] = "x\n"
	noLib := fixtureEntries(t)
	delete(noLib, "library.yaml")
	nested := map[string]string{}
	for p, s := range fixtureEntries(t) {
		nested["example-parsers/"+p] = s
	}
	cases := map[string][]byte{
		"not a zip":       []byte("PK? no"),
		"broken library":  zipOf(t, broken, nil),
		"no library.yaml": zipOf(t, noLib, nil),
		"wrapped folder":  zipOf(t, nested, nil),
		"parent path":     zipOf(t, map[string]string{"library.yaml": "x", "../evil.txt": "x"}, nil),
		"absolute path":   zipOf(t, map[string]string{"/library.yaml": "x"}, nil),
		"backslash":       zipOf(t, map[string]string{"library.yaml": "x", `a\b.txt`: "x"}, nil),
		"duplicate entry": zipOf(t, map[string]string{"library.yaml": "x"}, func(zw *zip.Writer) { w, _ := zw.Create("library.yaml"); w.Write([]byte("y")) }),
		"file and folder": zipOf(t, map[string]string{"library.yaml": "x", "a": "x", "a/b.txt": "y"}, nil),
		"symlink": zipOf(t, map[string]string{"library.yaml": "x"}, func(zw *zip.Writer) {
			h := &zip.FileHeader{Name: "link"}
			h.SetMode(fs.ModeSymlink | 0o777)
			w, _ := zw.CreateHeader(h)
			w.Write([]byte("/etc/passwd"))
		}),
	}
	for name, data := range cases {
		got, resp := bridge.ImportZip(data)
		r := decode(t, resp)
		if got != nil || r.Error == "" || r.Result != nil {
			t.Errorf("%s: want a refusal and no files, got %d files, %+v", name, len(got), r)
		}
	}
	_, resp := bridge.ImportZip(zipOf(t, broken, nil))
	if r := decode(t, resp); len(r.Problems) != 1 || r.Problems[0].Path != "other-os/commands/show-arp/stray.txt" {
		t.Errorf("a broken library lists the loader's problems: %+v", r)
	}
}

// xssPayload is a comment that a regex reading of schema.yang took for the
// module statement: its "module name" is an HTML attribute injection.
const xssPayload = "/*\nmodule a\"onmouseover=\"document.title='XSS-FIRED'\"\n*/\n"

// The module name the editor shows comes from the engine's YANG parser,
// which reads comments as comments.
func TestLoadSchemaModuleIgnoresComments(t *testing.T) {
	f := files(t)
	setView(t, f, pInterfaces+"/schema.yang", append([]byte(xssPayload), f[pInterfaces+"/schema.yang"]...))
	got := decode(t, bridge.Load(f))
	var res bridge.LoadResult
	if err := json.Unmarshal(got.Result, &res); err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Parsers {
		if p.Parser.Path == pInterfaces && p.SchemaModule != "example-os-show-interfaces-brief" {
			t.Errorf("schema module %q, want the module the YANG parser reads", p.SchemaModule)
		}
	}
	// A schema that holds no module gives no name (gate 2 says why).
	setView(t, f, pInterfaces+"/schema.yang", []byte(xssPayload))
	var res2 bridge.LoadResult
	if err := json.Unmarshal(decode(t, bridge.Load(f)).Result, &res2); err != nil {
		t.Fatal(err)
	}
	for _, p := range res2.Parsers {
		if p.Parser.Path == pInterfaces && p.SchemaModule != "" {
			t.Errorf("schema module %q for a schema with no module", p.SchemaModule)
		}
	}
}

// Every call refuses file keys that aren't library-relative paths, with an
// error and no crash.
func TestBadFileKeys(t *testing.T) {
	for _, key := range []string{"/abs.txt", "./x.txt", "example-os/../y.txt", "../evil.txt", "a//b.txt", `a\b.txt`, "a\x00b.txt", "\xff.txt", ".", ""} {
		f := files(t)
		f[key] = []byte("x\n")
		pf := only(files(t), pInterfaces)
		pf[key] = []byte("x\n")
		calls := map[string]*bridge.Response{
			"Load":  bridge.Load(f),
			"Test":  bridge.Test(f, bridge.TestOptions{}),
			"Check": bridge.Check(pf, pInterfaces),
			"Parse": bridge.Parse(pf, pInterfaces, "draft", []byte("x\n"), false),
		}
		for name, resp := range calls {
			if r := decode(t, resp); r.Error == "" || r.Result != nil {
				t.Errorf("%s with key %q: want an error and no result, got %+v", name, key, r)
			}
		}
	}
}

func TestImportZipLimits(t *testing.T) {
	many := map[string]string{"library.yaml": "x"}
	for i := 0; i < bridge.MaxZipEntries; i++ {
		many[fmt.Sprintf("d/%05d.txt", i)] = ""
	}
	big := zipOf(t, map[string]string{"library.yaml": "x"}, func(zw *zip.Writer) {
		zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
		w, _ := zw.Create("big.txt")
		chunk := make([]byte, 1<<20)
		for i := 0; i <= bridge.MaxZipSize>>20; i++ {
			w.Write(chunk)
		}
	})
	cases := map[string][]byte{
		"too many entries": zipOf(t, many, nil),
		"too large":        big,
		"not UTF-8":        zipOf(t, map[string]string{"library.yaml": "x", "a\xff.txt": "x"}, nil),
		"NUL":              zipOf(t, map[string]string{"library.yaml": "x", "a\x00.txt": "x"}, nil),
	}
	for name, data := range cases {
		got, resp := bridge.ImportZip(data)
		r := decode(t, resp)
		if got != nil || r.Error == "" || r.Result != nil {
			t.Errorf("%s: want a refusal and no files, got %d files, %+v", name, len(got), r)
		}
		// The editor's own limits, smaller than the command line's.
		if want := map[string]string{"too many entries": "more than 10000 entries", "too large": "more than 64 MiB"}[name]; want != "" && !strings.Contains(r.Error, want) {
			t.Errorf("%s: want %q in %q", name, want, r.Error)
		}
	}
	// Exactly MaxZipEntries entries is within the limit: the zip is
	// refused only because it isn't a library.
	delete(many, "d/00000.txt")
	_, resp := bridge.ImportZip(zipOf(t, many, nil))
	if r := decode(t, resp); strings.Contains(r.Error, "entries") {
		t.Errorf("%d entries must be allowed: %s", bridge.MaxZipEntries, r.Error)
	}
}

func TestInferSchemaEqualsEngine(t *testing.T) {
	lib, err := library.Load(engineFS())
	if err != nil {
		t.Fatal(err)
	}
	p, err := parser.Load(engineView(), pArpPass)
	if err != nil {
		t.Fatal(err)
	}
	want, err := p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(p), Revision: "2026-12-03"})
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, bridge.InferSchema(files(t), pArpPass, bridge.InferOptions{Revision: "2026-12-03"}))
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	var got bridge.InferResult
	if err := json.Unmarshal(r.Result, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Passed || got.Module != want.Module || got.Namespace != want.Namespace || got.Schema != string(want.Schema) || got.Template != string(want.Template) {
		t.Fatalf("got %+v\nwant module %s namespace %s", got, want.Module, want.Namespace)
	}
	if !strings.Contains(got.Template, "yang=") {
		t.Fatalf("no yang= binding:\n%s", got.Template)
	}
	// ADR 0004 (#666): the module is <platform>-<command_stem>, with no
	// software version.
	if want := parser.ModuleName(p.Manifest.Platform, p.Manifest.CommandStem); got.Module != want || !strings.HasSuffix(got.Namespace, ":"+parser.CleanName(p.Manifest.Platform)+":"+p.Manifest.CommandStem) {
		t.Errorf("module %s, namespace %s; want %s", got.Module, got.Namespace, want)
	}
	// What the inferrer can't describe comes back as passed false, with its message.
	f := files(t)
	f[pArpPass+"/template.ttp"] = []byte("<group>\n{{ ip | IP }} {{ mac | MAC }} {{ interface }}\n</group>\n")
	r = decode(t, bridge.InferSchema(f, pArpPass, bridge.InferOptions{}))
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	got = bridge.InferResult{}
	if err := json.Unmarshal(r.Result, &got); err != nil {
		t.Fatal(err)
	}
	if got.Passed || got.Message == "" || got.Schema != "" {
		t.Fatalf("got %+v", got)
	}
	// A parser that doesn't load is the load error.
	if r := decode(t, bridge.InferSchema(f, "nowhere/x/y", bridge.InferOptions{})); r.Error == "" {
		t.Fatal("no error for a missing parser")
	}
}

// A multi-input parser is marked multi_input and gives no sample path: the
// editor can't open one yet (#477), and must never write a sample folder
// as if it were a file. A single-command parser is unchanged.
func TestLoadMarksMultiInputParsers(t *testing.T) {
	src := os.DirFS("../../../testdata/multi-input-library")
	f := bridge.Files{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, p)
		f[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got := decode(t, bridge.Load(f))
	if len(got.Problems) != 0 {
		t.Fatalf("problems: %v", got.Problems)
	}
	if !strings.Contains(string(got.Result), `"multi_input":true`) {
		t.Errorf("no multi_input in %s", got.Result)
	}
	var res bridge.LoadResult
	if err := json.Unmarshal(got.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Parsers) != 2 {
		t.Fatalf("parsers = %+v", res.Parsers)
	}
	for _, p := range res.Parsers {
		multi := p.Parser.Path == "example-os/1-2-3-a/interfaces-with-version"
		if p.MultiInput != multi {
			t.Errorf("%s: multi_input %v", p.Parser.Path, p.MultiInput)
		}
		if len(p.Samples) == 0 {
			t.Fatalf("%s: no samples", p.Parser.Path)
		}
		for _, s := range p.Samples {
			if multi && s.Path != "" {
				t.Errorf("%s sample %s: path %q, want none", p.Parser.Path, s.Name, s.Path)
			}
			if !multi && s.Path != p.Parser.Path+"/samples/"+s.Name+".txt" {
				t.Errorf("%s sample %s: path %q", p.Parser.Path, s.Name, s.Path)
			}
		}
	}
}

// The engine checks and parses a multi-input parser: Check runs over its
// sample sets, and ParseInputs over a set of captures; Parse, which takes
// one text, refuses it.
func TestCheckAndParseInputsMultiInput(t *testing.T) {
	src := os.DirFS("../../../testdata/multi-input-library")
	f := bridge.Files{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, p)
		f[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	const dir = "example-os/1-2-3-a/interfaces-with-version"
	var check parser.CheckResult
	if err := json.Unmarshal(decode(t, bridge.Check(f, dir)).Result, &check); err != nil {
		t.Fatal(err)
	}
	if len(check.Failures) != 0 || len(check.Samples) != 2 || check.Samples[0].Status != parser.StatusPass || check.Samples[1].Status != parser.StatusUnapproved {
		t.Errorf("check = %+v", check)
	}

	set := map[string][]byte{"interfaces": nil, "version": []byte("Example OS Software, Version 1.2(3)A\n")}
	var pr parser.ParseResult
	if err := json.Unmarshal(decode(t, bridge.ParseInputs(f, dir, "lab", set, []string{"interfaces"})).Result, &pr); err != nil {
		t.Fatal(err)
	}
	if !pr.Passed || string(pr.Output) != `[{},{"ver":{"version":"1.2(3)A"}}]` {
		t.Errorf("parse = %+v, output %s", pr, pr.Output)
	}
	if r := bridge.ParseInputs(f, dir, "lab", map[string][]byte{"interfaces": nil}, nil); r.Error == "" || !strings.Contains(r.Error, `no capture of input "version"`) {
		t.Errorf("missing input: %+v", r)
	}
	if r := bridge.Parse(f, dir, "lab", []byte("x\n"), false); r.Error == "" || !strings.Contains(r.Error, "ParseInputs") {
		t.Errorf("Parse on a multi-input parser: %+v", r)
	}
}
