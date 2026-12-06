package yang

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The models of testdata/yangson-review, each with cases.tsv: an instance,
// a validation scope, a content type and yangson 1.6.7's outcome (a JSON
// string), which yangson_review_record.py records and
// TestYangsonReviewOracle checks.
var ysReviewDirs = []string{"m1", "m2", "m3", "m6", "m8", "s2", "x1", "f1", "r1", "a1", "g1", "u1", "p1", "d1"}

type ysReviewCase struct {
	data, scope, ctype, want string
}

func readReviewCases(t *testing.T, dir string) []ysReviewCase {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, "cases.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var cases []ysReviewCase
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if sc.Text() == "" {
			continue
		}
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 4 {
			t.Fatalf("%s: a case without yangson's outcome (run yangson_review_record.py): %s", dir, sc.Text())
		}
		c := ysReviewCase{data: parts[0], scope: parts[1], ctype: parts[2]}
		if err := json.Unmarshal([]byte(parts[3]), &c.want); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		cases = append(cases, c)
	}
	return cases
}

func reviewModel(t *testing.T, dir string) *YangsonModel {
	t.Helper()
	lib, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if errors.Is(err, os.ErrNotExist) {
		var s string
		if s, err = MakeYangsonLibrary(osFS{}, dir); err != nil {
			t.Fatal(err)
		}
		lib = []byte(s)
	} else if err != nil {
		t.Fatal(err)
	}
	m, err := LoadYangsonModel(osFS{}, string(lib), dir)
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	return m
}

// TestYangsonReviewCases: gottp's port gives yangson's outcome for each
// case, or fails with an UnsupportedError, never another outcome.
func TestYangsonReviewCases(t *testing.T) {
	for _, d := range ysReviewDirs {
		dir := filepath.Join("testdata", "yangson-review", d)
		m := reviewModel(t, dir)
		unsup := 0
		for _, c := range readReviewCases(t, dir) {
			start := time.Now()
			got, _ := ysRun(t, m, ysTestCase{data: c.data, scope: c.scope, ctype: c.ctype})
			if el := time.Since(start); el > time.Second {
				t.Errorf("%s %s: %v", d, c.data, el)
			}
			if got == c.want {
				continue
			}
			if strings.HasPrefix(got, "gottp can't decide what yangson does here: ") {
				unsup++
				t.Logf("%s %s %s %s: unsupported (%s); yangson says %s", d, c.data, c.scope, c.ctype, got, c.want)
				continue
			}
			t.Errorf("%s %s %s %s:\n got  %s\n want %s", d, c.data, c.scope, c.ctype, got, c.want)
		}
		t.Logf("%s: %d unsupported", d, unsup)
	}
}

// TestYangsonReviewOracle checks the recorded outcomes against yangson
// (GOTTP_YANGSON_PYTHON).
func TestYangsonReviewOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	tmp := t.TempDir()
	var dirs []string
	for _, d := range ysReviewDirs {
		src := filepath.Join("testdata", "yangson-review", d)
		dst := filepath.Join(tmp, d)
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dst)
	}
	script, _ := filepath.Abs(filepath.Join("testdata", "yangson_review_record.py"))
	cmd := exec.Command(py, append([]string{"-I", script}, dirs...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, d := range ysReviewDirs {
		want := readReviewCases(t, dirs[i])
		got := readReviewCases(t, filepath.Join("testdata", "yangson-review", d))
		if len(want) != len(got) {
			t.Fatalf("%s: %d cases, yangson %d", d, len(got), len(want))
		}
		for j := range want {
			if want[j] != got[j] {
				t.Errorf("%s: recorded %+v, yangson %+v", d, got[j], want[j])
			}
		}
	}
}

// TestYangsonUncheckableTypeAbsent: a node whose type gottp can't check
// (an instance-identifier, a pattern RE2 can't express, an enumeration
// with an if-feature) fails the validation only when the instance has a
// value of it.
func TestYangsonUncheckableTypeAbsent(t *testing.T) {
	dir := filepath.Join("testdata", "yangson-review", "s2")
	m := reviewModel(t, dir)
	for _, c := range []struct{ data, want string }{
		{`{"s:top": {"other": "x"}}`, "valid"},
		{`{"s:top": {}}`, "valid"},
		{`{"s:top": {"ii": "/s:top/s:other", "other": "x"}}`, "instance-identifier"},
		{`{"s:top": {"big": "a"}}`, "validate_yangson can't check pattern 'a{1001}' of node big"},
	} {
		got, _ := ysRun(t, m, ysTestCase{data: c.data})
		if c.want == "valid" && got != "valid" || c.want != "valid" && !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s, want %s", c.data, got, c.want)
		}
	}
}
