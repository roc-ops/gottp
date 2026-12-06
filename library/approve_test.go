package library_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

var stampAt = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)

// fitsResultSchema validates a result document's JSON against the
// published result schema.
func fitsResultSchema(t *testing.T, v any) {
	t.Helper()
	testSchemaOnce.Do(func() { testSchemaOnce.s, testSchemaOnce.err = jsonschema.Compile(parser.ResultSchema()) })
	if testSchemaOnce.err != nil {
		t.Fatal(testSchemaOnce.err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := testSchemaOnce.s.Validate(doc); err != nil {
		t.Fatalf("%T doesn't fit the published result schema: %v\n%s", v, err, b)
	}
}

func filePaths(files []parser.File) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func applyFiles(f fstest.MapFS, files []parser.File) {
	for _, file := range files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
}

func mustID(t *testing.T, s string) library.ID {
	t.Helper()
	id, err := library.ParseID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestApproveInALibrary(t *testing.T) {
	f := runnerLibrary()
	addRunnerParser(f, runnerParser{"example-os/1-2-3-a/show-mac", "Example OS", "1.2(3)A", "show mac", "show-mac", "", map[string]string{"edge-1": "", "edge-2": runnerStale}})
	res, err := library.Approve(f, mustID(t, "example-os/1-2-3-a/show-mac"), library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	fitsResultSchema(t, res)
	if !res.Passed || res.LibraryID == "" || !strings.HasPrefix(res.LibraryDigest, "sha256:") {
		t.Fatalf("want a pass naming the library: %+v", res)
	}
	const mac = "example-os/commands/show-mac"
	want := []string{mac + "/expected/1-2-3-a/edge-1.json", mac + "/expected/1-2-3-a/edge-2.json", mac + "/command.yaml", mac + "/templates.yaml"}
	if got := filePaths(res.Files); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if res.Changes[0].Status != parser.ChangeNew || res.Changes[1].Status != parser.ChangeChanged || len(res.Changes[1].Differences) != 1 {
		t.Errorf("changes: %+v", res.Changes)
	}

	// Approving, then testing, passes; the parser is stamped with the
	// approving version, so the run has no stamp information about it.
	applyFiles(f, res.Files)
	tr := runTests(t, f, &library.TestOptions{Paths: []string{"example-os/1-2-3-a/show-mac"}, GottpVersion: "v0.5.0"})
	if !tr.Passed || len(tr.Information) != 0 {
		t.Fatalf("approve then test must pass with no stamp information: %+v", tr)
	}

	// One sample alone.
	f[mac+"/expected/1-2-3-a/edge-2.json"] = &fstest.MapFile{Data: []byte(runnerStale + "\n")}
	res, err = library.Approve(f, mustID(t, "example-os/1-2-3-a/show-mac/samples/edge-2"), library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sample != "edge-2" || len(res.Changes) == 0 || res.Changes[0].Sample != "edge-2" {
		t.Fatalf("one sample: %+v", res.Changes)
	}
}

func TestApproveErrors(t *testing.T) {
	opts := library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: stampAt}
	f := runnerLibrary()
	if _, err := library.Approve(f, mustID(t, "example-os/1-2-3-a/show-nothing"), opts); !errors.Is(err, library.ErrNoSuchParser) {
		t.Errorf("no parser: %v", err)
	}
	if _, err := library.Approve(f, mustID(t, pArp+"/samples/edge-9"), opts); !errors.Is(err, parser.ErrNoSuchSample) {
		t.Errorf("no sample: %v", err)
	}
	f["stray.txt"] = &fstest.MapFile{Data: []byte("x\n")}
	var le *parser.LoadError
	if _, err := library.Approve(f, mustID(t, pArp), opts); !errors.As(err, &le) {
		t.Errorf("broken library: want a *parser.LoadError, got %v", err)
	}
}

func stamp(t *testing.T, f fstest.MapFS, paths ...string) *library.StampResult {
	t.Helper()
	res, err := library.Stamp(f, &library.StampOptions{Paths: paths, GottpVersion: "v0.5.0"})
	if err != nil {
		t.Fatalf("Stamp: %v", err)
	}
	fitsResultSchema(t, res)
	return res
}

func TestStampRestampsPassingParsers(t *testing.T) {
	f := runnerLibrary()
	replaceInView(f, pArp+"/manifest.yaml", "gottp_version: v0.4.0", "gottp_version: v0.5.0")
	ifTemplates := "example-os/commands/show-interfaces-brief/templates.yaml"
	before := string(f[ifTemplates].Data)
	res := stamp(t, f)
	if res.Refused {
		t.Fatalf("a passing library must be stamped: %+v", res.Test)
	}
	// pInterfaces and pOther share their template: its provenance is
	// stamped once.
	if want := []string{ifTemplates, "example-os/commands/show-ip-interface/templates.yaml"}; !reflect.DeepEqual(filePaths(res.Files), want) {
		t.Errorf("files = %v, want %v", filePaths(res.Files), want)
	}
	if !reflect.DeepEqual(res.Current, []string{pArp}) {
		t.Errorf("current = %v", res.Current)
	}
	if got := string(res.Files[0].Data); got != strings.Replace(before, "gottp_version: v0.4.0", "gottp_version: v0.5.0", 1) {
		t.Errorf("only the stamp may change:\n%s\nwas:\n%s", got, before)
	}

	applyFiles(f, res.Files)
	if again := stamp(t, f); len(again.Files) != 0 || len(again.Current) != 4 {
		t.Errorf("stamping twice writes nothing: %v %v", filePaths(again.Files), again.Current)
	}

	// A selection stamps only what it selects.
	f = runnerLibrary()
	if res := stamp(t, f, "other-os"); !reflect.DeepEqual(filePaths(res.Files), []string{"other-os/commands/show-arp/templates.yaml"}) {
		t.Errorf("selection: %v", filePaths(res.Files))
	}
}

// Stamp refuses, and returns no file, when any test fails.
func TestStampRefusesWhenAnyTestFails(t *testing.T) {
	cases := map[string]struct {
		edit  func(fstest.MapFS)
		paths []string
	}{
		"compare fails": {func(f fstest.MapFS) {
			f[realPath(f, pArp+"/expected/edge-1.json")] = &fstest.MapFile{Data: []byte(runnerStale + "\n")}
		}, nil},
		"unapproved sample": {func(f fstest.MapFS) { delete(f, realPath(f, pIPInt+"/expected/core-1.json")) }, nil},
		"broken library":    {func(f fstest.MapFS) { f["stray.txt"] = &fstest.MapFile{Data: []byte("x\n")} }, nil},
		"empty selection": {func(f fstest.MapFS) {
			f["example-os/versions/3-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"3.0\"\n")}
		}, []string{"example-os/3-0"}},
		"one failing parser in the selection": {func(f fstest.MapFS) {
			f[realPath(f, pOther+"/expected/edge-1.json")] = &fstest.MapFile{Data: []byte(runnerStale + "\n")}
		}, []string{"example-os"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := runnerLibrary()
			c.edit(f)
			res := stamp(t, f, c.paths...)
			if !res.Refused || len(res.Files) != 0 || len(res.Changes) != 0 || res.Test.Passed {
				t.Fatalf("want a refusal with no files: refused=%v files=%v", res.Refused, filePaths(res.Files))
			}
		})
	}
	// A failure outside the selection doesn't stop it.
	f := runnerLibrary()
	f[realPath(f, pOther+"/expected/edge-1.json")] = &fstest.MapFile{Data: []byte(runnerStale + "\n")}
	if res := stamp(t, f, "other-os"); res.Refused || len(res.Files) != 1 {
		t.Errorf("a failure outside the selection must not refuse it: %+v", res)
	}
}

func TestStampErrors(t *testing.T) {
	f := runnerLibrary()
	if _, err := library.Stamp(f, &library.StampOptions{}); err == nil {
		t.Error("want an error without a version")
	}
	var pe *library.PathError
	if _, err := library.Stamp(f, &library.StampOptions{Paths: []string{"no-such"}, GottpVersion: "v0.5.0"}); !errors.As(err, &pe) {
		t.Errorf("want a *PathError, got %v", err)
	}
}

func TestPersonSteps(t *testing.T) {
	steps := library.PersonSteps()
	for _, op := range steps {
		if !library.IsPersonStep(op) {
			t.Errorf("%s is listed but isn't a person step", op)
		}
	}
	// PersonSteps returns a copy: changing it changes nothing.
	steps[0] = "test"
	if library.IsPersonStep("test") || library.PersonSteps()[0] == "test" {
		t.Errorf("PersonSteps must return a copy")
	}
	for _, op := range []string{"approve", "stamp", "init", "guard accept", "anonymize", "export bundle", "zip export", "zip import", "sample add", "parser new"} {
		if !library.IsPersonStep(op) {
			t.Errorf("%s is a person step", op)
		}
	}
	for _, op := range []string{"test", "parse", "info", "schema infer"} {
		if library.IsPersonStep(op) {
			t.Errorf("%s is not a person step", op)
		}
	}
}
