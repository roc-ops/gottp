package guard_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

const (
	multiInputLibrary = "../testdata/multi-input-library"
	multiInputParser  = "example-os/1-2-3-a/interfaces-with-version"
)

// The field layer can't check a multi-input parser's samples by variable
// yet: each selected capture and approved output is a problem, which
// blocks. The pattern layer still scans each file.
func TestScanBlocksMultiInputSamples(t *testing.T) {
	fsys := os.DirFS(multiInputLibrary)
	res, err := guard.Scan(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed {
		t.Fatal("the guard passed a multi-input parser's samples")
	}
	want := map[string]bool{
		multiInputParser + "/samples/edge-1/interfaces.txt": true,
		multiInputParser + "/samples/edge-1/version.txt":    true,
		multiInputParser + "/samples/edge-2/interfaces.txt": true,
		multiInputParser + "/samples/edge-2/version.txt":    true,
		multiInputParser + "/expected/edge-1.json":          true,
	}
	for _, p := range res.Problems {
		if p.Message != guard.MultiInputMessage {
			t.Errorf("other problem: %+v", p)
			continue
		}
		if !want[p.Path] {
			t.Errorf("unexpected problem path %s", p.Path)
		}
		delete(want, p.Path)
	}
	if len(want) != 0 {
		t.Errorf("no problem for %v", want)
	}
	if len(res.Findings) != 0 {
		t.Errorf("findings in the fixture: %+v", res.Findings)
	}

	// The pattern layer scans each capture (a private address, which a
	// documentation-range one isn't).
	f := fstest.MapFS{}
	if err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		f[p] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	capture := multiInputParser + "/samples/edge-1/interfaces.txt"
	f[capture].Data = []byte(strings.Replace(string(f[capture].Data), "192.0.2.1", "10.20.30.40", 1))
	res, err = guard.Scan(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	pattern := false
	for _, fd := range res.Findings {
		if fd.File == capture && fd.Layer == guard.LayerPattern && fd.Kind == guard.KindIPv4 {
			pattern = true
		}
		if fd.Layer == guard.LayerField && strings.HasPrefix(fd.File, multiInputParser+"/") {
			t.Errorf("field finding on a multi-input file: %+v", fd)
		}
	}
	if !pattern {
		t.Errorf("the pattern layer didn't scan the capture: %+v", res.Findings)
	}

	// Selecting one capture blocks on it alone.
	one := multiInputParser + "/samples/edge-2/version.txt"
	res, err = guard.Scan(fsys, &guard.Options{Paths: []string{one}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || len(res.Problems) != 1 || res.Problems[0].Path != one {
		t.Errorf("one capture: %+v", res.Problems)
	}
}

// The anonymizer refuses a multi-input parser's samples.
func TestAnonymizeRefusesMultiInput(t *testing.T) {
	res, err := guard.Anonymize(os.DirFS(multiInputLibrary), &guard.AnonymizeOptions{Key: make([]byte, 32), By: "tester", At: "2026-12-03T10:00:00Z", Paths: []string{multiInputParser}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Refused || len(res.Files) != 0 {
		t.Fatalf("refused %v, files %d", res.Refused, len(res.Files))
	}
	found := false
	for _, f := range res.Failures {
		if f.Path == multiInputParser && f.Check == guard.CheckLoad && f.Message == guard.MultiInputMessage {
			found = true
		}
	}
	if !found {
		t.Errorf("failures = %+v", res.Failures)
	}
}
