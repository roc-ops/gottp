package cli_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// realConfigDir is the user config folder before TestMain moved it: no test
// may ever touch it.
var realConfigDir string

// TestMain points the user config folder of every test at a temporary
// folder, so no CLI test can read or write the real one (on macOS
// os.UserConfigDir is $HOME/Library/Application Support, elsewhere
// $XDG_CONFIG_HOME or $HOME/.config). Each anonymize test also isolates its
// own (isolateConfig).
func TestMain(m *testing.M) {
	realConfigDir, _ = os.UserConfigDir()
	tmp, err := os.MkdirTemp("", "gottp-cli-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Setenv("HOME", tmp)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))
	os.Setenv("AppData", filepath.Join(tmp, "AppData"))
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// isolateConfig gives the test its own HOME and XDG_CONFIG_HOME, checks the
// user config folder is inside it, and returns <config>/gottp.
func isolateConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(home, dir); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("the user config folder %s is not inside the test's home %s", dir, home)
	}
	if realConfigDir != "" && dir == realConfigDir {
		t.Fatalf("the test would use the real user config folder %s", dir)
	}
	return filepath.Join(dir, "gottp")
}

// A test that fails if the real user config folder would be used.
func TestAnonymizeNeverUsesTheRealConfigDir(t *testing.T) {
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if realConfigDir != "" && (dir == realConfigDir || strings.HasPrefix(dir, realConfigDir+string(filepath.Separator))) {
		t.Fatalf("CLI tests would use the real user config folder %s", realConfigDir)
	}
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(cfg, "keys", libraryID(t, root))); err != nil {
		t.Fatalf("the key isn't in the test's config folder: %v", err)
	}
}

const (
	aDir  = "example-os/1-2-3-a/show-interfaces"
	aTmpl = "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }} ip {{ ip | IP }} mac {{ mac | MAC }}\n</group>\n"
	aText = "interface Gi0/0 host core-rtr1 ip 10.0.3.77 mac 02:1a:2b:3c:4d:5e\ninterface Gi0/1 host edge-sw2 ip 10.0.4.8 mac 02:1a:2b:3c:4d:6f\n"
)

// aSampleReal is the file of aDir's sample edge-1 in the library.
const aSampleReal = "example-os/commands/show-interfaces/samples/1-2-3-a/edge-1.txt"

// anonLibrary is a library with one parser whose two samples hold private
// addresses, locally administered MACs and invented host names, approved.
func anonLibrary(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		aDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\n  gottp_version: v0.4.0\nsamples:\n" +
			"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  edge-2:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		aDir + "/template.ttp":       aTmpl,
		aDir + "/samples/edge-1.txt": aText,
		aDir + "/samples/edge-2.txt": "interface Gi0/5 host core-rtr1 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e\n",
	}
	writeTree(t, root, files)
	p, err := viewParser(root, aDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Samples {
		r, err := p.Parse(s.Name, s.Text, nil)
		if err != nil || !r.Passed {
			t.Fatalf("fixture: %v %+v", err, r)
		}
		data, _ := parser.ApprovedOutput(r.Output)
		writeTree(t, root, map[string]string{aDir + "/expected/" + s.Name + ".json": string(data)})
	}
	return root
}

// realValues are the fixture's values the anonymizer replaces.
var realValues = []string{"10.0.3.77", "10.0.4.8", "172.20.1.9", "02:1a:2b:3c:4d:5e", "core-rtr1", "edge-sw2"}

// holdsReal lists the real values found in the library's files.
func holdsReal(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := os.ReadFile(p)
		for _, v := range realValues {
			if strings.Contains(string(data), v) {
				rel, _ := filepath.Rel(root, p)
				found = append(found, rel+": "+v)
			}
		}
		return nil
	})
	return found
}

func modeOf(t *testing.T, p string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestAnonymizeMissingKeyExits2(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	r := runNoWrite(t, root, "anonymize", "--in-place", "--by", "Test Person")
	if r.code != 2 || !strings.Contains(r.stderr, "no anonymizer key") || !strings.Contains(r.stderr, "gottp anonymize key new") {
		t.Fatalf("missing key: %+v", r)
	}
	if _, err := os.Stat(cfg); err == nil {
		t.Fatalf("a missing key made %s", cfg)
	}
}

func TestAnonymizeKeyNewWarnsAndNeverReplaces(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	r := runNoWrite(t, root, "anonymize", "key", "new")
	if r.code != 0 || !strings.Contains(r.stderr, "warning") || !strings.Contains(r.stderr, "won't match") {
		t.Fatalf("key new: %+v", r)
	}
	kp := filepath.Join(cfg, "keys", libraryID(t, root))
	data, err := os.ReadFile(kp)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(data))
	if strings.Contains(r.stdout+r.stderr, key) {
		t.Fatal("the key was printed")
	}
	if runtime.GOOS != "windows" {
		if m := modeOf(t, kp); m != 0o600 {
			t.Fatalf("key mode %04o", m)
		}
		for _, d := range []string{filepath.Join(cfg, "keys"), cfg} {
			if m := modeOf(t, d); m != 0o700 {
				t.Fatalf("%s mode %04o", d, m)
			}
		}
	}
	if r := run(t, root, "anonymize", "key", "new"); r.code != 2 {
		t.Fatalf("a second key new: %+v", r)
	}
	after, _ := os.ReadFile(kp)
	if string(after) != string(data) {
		t.Fatal("the key was replaced")
	}
}

func TestAnonymizeInPlace(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	before := treeSnapshot(t, root)
	r := run(t, root, "anonymize", "--in-place", "--by", "Test Person")
	if r.code != 0 {
		t.Fatalf("anonymize: %+v", r)
	}
	if reflect.DeepEqual(before, treeSnapshot(t, root)) {
		t.Fatal("nothing was written")
	}
	if found := holdsReal(t, root); len(found) > 0 {
		t.Fatalf("real values left in the library: %v", found)
	}
	if r := runTest(t, root); r.code != 0 {
		t.Fatalf("gottp test after anonymizing: %+v", r)
	}
	if r := runNoWrite(t, root, "guard"); r.code != 0 {
		t.Fatalf("gottp guard after anonymizing: %+v", r)
	}
	// The originals and the mapping are outside the library, private.
	runs, _ := filepath.Glob(filepath.Join(cfg, "originals", libraryID(t, root), "*"))
	if len(runs) != 1 {
		t.Fatalf("runs %v", runs)
	}
	orig, err := os.ReadFile(filepath.Join(runs[0], "files", filepath.FromSlash(aSampleReal)))
	if err != nil || string(orig) != aText {
		t.Fatalf("original sample: %v %q", err, orig)
	}
	var m struct {
		Replacements []guard.Replacement `json:"replacements"`
	}
	data, err := os.ReadFile(filepath.Join(runs[0], "mapping.json"))
	if err != nil || json.Unmarshal(data, &m) != nil || len(m.Replacements) == 0 {
		t.Fatalf("mapping: %v %s", err, data)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{runs[0], filepath.Join(runs[0], "mapping.json"), filepath.Join(runs[0], "files", filepath.FromSlash(aSampleReal))} {
			want := fs.FileMode(0o600)
			if fi, _ := os.Stat(p); fi.IsDir() {
				want = 0o700
			}
			if got := modeOf(t, p); got != want {
				t.Fatalf("%s mode %04o, want %04o", p, got, want)
			}
		}
	}
	// Nothing in the library points at them.
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := os.ReadFile(p)
		for _, s := range []string{cfg, filepath.Base(runs[0]), "originals"} {
			if strings.Contains(string(data), s) {
				t.Errorf("%s points at the originals (%q)", p, s)
			}
		}
		return nil
	})
	if !strings.Contains(r.stdout, runs[0]) {
		t.Fatalf("stdout doesn't say where the originals are:\n%s", r.stdout)
	}
	// Never twice: with no paths every sample is skipped, so there is
	// nothing to do; naming one is a refusal.
	again := runNoWrite(t, root, "anonymize", "--in-place", "--by", "Test Person")
	if again.code != 1 || !strings.Contains(again.stdout, "skipped "+aDir+"/samples/edge-1: already anonymized") || !strings.Contains(again.stdout, "(selection)") {
		t.Fatalf("anonymized twice: %+v", again)
	}
	named := runNoWrite(t, root, "anonymize", "--in-place", "--by", "Test Person", aDir+"/samples/edge-1.txt")
	if named.code != 1 || !strings.Contains(named.stdout, "already-anonymized") {
		t.Fatalf("a named anonymized sample: %+v", named)
	}
}

func TestAnonymizeOut(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	out := filepath.Join(t.TempDir(), "copy")
	r := runNoWrite(t, root, "anonymize", "--out", out, "--by", "Test Person", "--format", "json")
	if r.code != 0 {
		t.Fatalf("anonymize --out: %+v", r)
	}
	var doc any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Fatalf("result doesn't fit the schema: %v\n%s", err, r.stdout)
	}
	for _, v := range realValues {
		if strings.Contains(r.stdout, v) {
			t.Fatalf("the JSON holds %s", v)
		}
	}
	if found := holdsReal(t, out); len(found) > 0 {
		t.Fatalf("real values in the copy: %v", found)
	}
	if r := runTest(t, out); r.code != 0 {
		t.Fatalf("gottp test of the copy: %+v", r)
	}
	if libraryID(t, out) != libraryID(t, root) {
		t.Fatal("the copy has another id")
	}
	// The mapping is kept; the originals stay in the library.
	runs, _ := filepath.Glob(filepath.Join(cfg, "originals", libraryID(t, root), "*"))
	if len(runs) != 1 {
		t.Fatalf("runs %v", runs)
	}
	if _, err := os.Stat(filepath.Join(runs[0], "files")); err == nil {
		t.Fatal("--out stored original files")
	}
	// Never into a folder that isn't empty, nor inside the library.
	if r := runNoWrite(t, root, "anonymize", "--out", out, "--by", "Test Person"); r.code != 2 {
		t.Fatalf("non-empty --out: %+v", r)
	}
	if r := runNoWrite(t, root, "anonymize", "--out", filepath.Join(root, "copy"), "--by", "Test Person"); r.code != 2 {
		t.Fatalf("--out inside the library: %+v", r)
	}
}

func TestAnonymizeDiscardAndDryRun(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	r := runNoWrite(t, root, "anonymize", "--in-place", "--dry-run", "--by", "Test Person")
	if r.code != 0 || !strings.Contains(r.stdout, "would write") {
		t.Fatalf("dry run: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(cfg, "originals")); err == nil {
		t.Fatal("a dry run stored originals")
	}
	r = run(t, root, "anonymize", "--in-place", "--discard-originals", "--by", "Test Person")
	if r.code != 0 {
		t.Fatalf("discard: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(cfg, "originals")); err == nil {
		t.Fatal("--discard-originals stored originals")
	}
	if found := holdsReal(t, root); len(found) > 0 {
		t.Fatalf("real values left: %v", found)
	}
}

func TestAnonymizeRefusalWritesALocalReport(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	// The template only reads host names of one shape: anonymizing them
	// changes the parse.
	writeTree(t, root, map[string]string{aDir + "/template.ttp": strings.Replace(aTmpl, `re("[a-z0-9-]+")`, `re("(?:core-rtr1|edge-sw2)")`, 1)})
	if !strings.Contains(string([]byte(viewRead(t, root, aDir, "template.ttp"))), "core-rtr1|edge-sw2") {
		t.Fatal("fixture edit didn't apply")
	}
	r := runNoWrite(t, root, "anonymize", "--in-place", "--by", "Test Person")
	if r.code != 1 || !strings.Contains(r.stdout, "REFUSED") || !strings.Contains(r.stderr, "local failure report") {
		t.Fatalf("refusal: %+v", r)
	}
	for _, v := range realValues {
		if strings.Contains(r.stdout+r.stderr, v) {
			t.Fatalf("the output shows %s:\n%s\n%s", v, r.stdout, r.stderr)
		}
	}
	reports, _ := filepath.Glob(filepath.Join(cfg, "reports", libraryID(t, root), "*.json"))
	if len(reports) != 1 {
		t.Fatalf("reports %v", reports)
	}
	if runtime.GOOS != "windows" && modeOf(t, reports[0]) != 0o600 {
		t.Fatalf("report mode %04o", modeOf(t, reports[0]))
	}
	if !strings.Contains(string(mustRead(t, reports[0])), "core-rtr1") {
		t.Fatal("the local report doesn't hold the real values")
	}
	if _, err := os.Stat(filepath.Join(cfg, "originals")); err == nil {
		t.Fatal("a refusal stored originals")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An exported key, imported on another machine (another config folder),
// gives the same fakes.
func TestAnonymizeKeyExportImport(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	export := filepath.Join(t.TempDir(), "lib.key")
	r := runNoWrite(t, root, "anonymize", "key", "export", export)
	if r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	if runtime.GOOS != "windows" && modeOf(t, export) != 0o600 {
		t.Fatalf("export mode %04o", modeOf(t, export))
	}
	key := strings.TrimSpace(string(mustRead(t, export)))
	if strings.Contains(r.stdout+r.stderr, key) {
		t.Fatal("export printed the key")
	}
	if r := runNoWrite(t, root, "anonymize", "key", "export", export); r.code != 2 {
		t.Fatalf("export over a file: %+v", r)
	}
	if r := runNoWrite(t, root, "anonymize", "key", "export", filepath.Join(root, "lib.key")); r.code != 2 {
		t.Fatalf("export into the library: %+v", r)
	}
	out1 := filepath.Join(t.TempDir(), "a")
	run(t, root, "anonymize", "--out", out1, "--by", "Test Person", "--discard-originals")

	// Another machine.
	cfg2 := isolateConfig(t)
	if r := run(t, root, "anonymize", "key", "import", export); r.code != 0 || strings.Contains(r.stdout+r.stderr, key) {
		t.Fatalf("import: %+v", r)
	}
	if runtime.GOOS != "windows" && modeOf(t, filepath.Join(cfg2, "keys", libraryID(t, root))) != 0o600 {
		t.Fatal("imported key mode")
	}
	if r := run(t, root, "anonymize", "key", "import", export); r.code != 0 || !strings.Contains(r.stdout, "already has this") {
		t.Fatalf("import again: %+v", r)
	}
	out2 := filepath.Join(t.TempDir(), "b")
	run(t, root, "anonymize", "--out", out2, "--by", "Test Person", "--discard-originals")
	a := mustRead(t, filepath.Join(out1, filepath.FromSlash(aSampleReal)))
	b := mustRead(t, filepath.Join(out2, filepath.FromSlash(aSampleReal)))
	if string(a) != string(b) || string(a) == aText {
		t.Fatalf("other fakes with the imported key:\n%s\n%s", a, b)
	}
	// A different key is never imported over this one.
	other := filepath.Join(t.TempDir(), "other.key")
	os.WriteFile(other, []byte(strings.Repeat("ab", 32)+"\n"), 0o600)
	if r := run(t, root, "anonymize", "key", "import", other); r.code != 2 {
		t.Fatalf("import of another key: %+v", r)
	}
}

func TestAnonymizeInvocationErrors(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	for _, args := range [][]string{
		{"anonymize", "--by", "x"},
		{"anonymize", "--in-place", "--out", "/tmp/x", "--by", "x"},
		{"anonymize", "key"},
		{"anonymize", "key", "rotate"},
		{"anonymize", "--in-place", "--by", "x", "no/such/path"},
	} {
		if r := runNoWrite(t, root, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2: %+v", args, r.code, r)
		}
	}
	// A selection with no sample is refused.
	if r := runNoWrite(t, root, "anonymize", "--in-place", "--by", "x", "library.yaml"); r.code != 1 {
		t.Errorf("empty selection: %+v", r)
	}
}

// A key file other users can read is refused.
func TestAnonymizeRefusesAPublicKeyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	os.Chmod(filepath.Join(cfg, "keys", libraryID(t, root)), 0o644)
	if r := runNoWrite(t, root, "anonymize", "--in-place", "--by", "x"); r.code != 2 || !strings.Contains(r.stderr, "chmod 600") {
		t.Fatalf("%+v", r)
	}
}

// A library holding anonymized and raw samples: with no paths, the
// anonymized ones are skipped and listed, in text and in JSON.
func TestAnonymizeSkipsAnonymizedSamples(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person", aDir+"/samples/edge-1.txt"); r.code != 0 {
		t.Fatalf("first: %+v", r)
	}
	dry := runNoWrite(t, root, "anonymize", "--in-place", "--dry-run", "--by", "Test Person", "--format", "json")
	if dry.code != 0 {
		t.Fatalf("dry run: %+v", dry)
	}
	var res guard.AnonymizeResult
	if err := json.Unmarshal([]byte(dry.stdout), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Sample != "edge-1" || len(res.Samples) != 1 || res.Samples[0].Sample != "edge-2" {
		t.Fatalf("json: %s", dry.stdout)
	}
	r := run(t, root, "anonymize", "--in-place", "--by", "Test Person")
	if r.code != 0 || !strings.Contains(r.stdout, "skipped "+aDir+"/samples/edge-1: already anonymized") || !strings.Contains(r.stdout, "anonymized "+aDir+"/samples/edge-2") {
		t.Fatalf("second: %+v", r)
	}
	if found := holdsReal(t, root); len(found) > 0 {
		t.Fatalf("real values left: %v", found)
	}
	if r := runTest(t, root); r.code != 0 {
		t.Fatalf("gottp test: %+v", r)
	}
}

// Everything written to --out is guarded: an unselected raw sample holding
// a real address blocks the copy (exit 3), and nothing is written.
func TestAnonymizeOutIsGuarded(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	writeTree(t, root, map[string]string{
		aDir + "/samples/edge-3.txt": "interface Gi0/9 host spare-sw9 ip 10.1.2.3 mac 02:1a:2b:3c:4d:7a\n",
	})
	manifest := string([]byte(viewRead(t, root, aDir, "manifest.yaml"))) + "  edge-3:\n    software_version: 1.2(3)A\n    version_source: asserted\n"
	writeTree(t, root, map[string]string{aDir + "/manifest.yaml": manifest})
	out := filepath.Join(t.TempDir(), "copy")
	r := runNoWrite(t, root, "anonymize", "--out", out, "--by", "Test Person", aDir+"/samples/edge-1.txt", aDir+"/samples/edge-2.txt")
	if r.code != 3 || !strings.Contains(r.stderr, "blocks the copy") || !strings.Contains(r.stderr, "edge-3.txt") {
		t.Fatalf("--out with a raw sample: %+v", r)
	}
	if strings.Contains(r.stdout+r.stderr, "10.1.2.3") {
		t.Fatalf("the output shows the value:\n%s", r.stderr)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("--out was written")
	}
	if _, err := os.Stat(filepath.Join(cfg, "originals")); err == nil {
		t.Fatal("the mapping was stored")
	}
	// A dry run is blocked the same way.
	if r := runNoWrite(t, root, "anonymize", "--out", out, "--dry-run", "--by", "Test Person", aDir+"/samples/edge-1.txt", aDir+"/samples/edge-2.txt"); r.code != 3 {
		t.Fatalf("dry run: %+v", r)
	}
	// Anonymizing every sample, the copy passes.
	if r := run(t, root, "anonymize", "--out", out, "--by", "Test Person"); r.code != 0 {
		t.Fatalf("--out of everything: %+v", r)
	}
	if found := holdsReal(t, out); len(found) > 0 {
		t.Fatalf("real values in the copy: %v", found)
	}
}

// guard.yaml is renamed into place first, so the fakes are accepted before
// they appear; a rename that fails part way says where the originals are.
func TestAnonymizeRenameFailureSaysWhereTheOriginalsAre(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	var renamed []string
	restore := cli.SetRenameFile(func(oldpath, newpath string) error {
		if len(renamed) == 1 {
			return errors.New("injected rename failure")
		}
		renamed = append(renamed, newpath)
		return os.Rename(oldpath, newpath)
	})
	defer restore()
	r := run(t, root, "anonymize", "--in-place", "--by", "Test Person")
	restore()
	if r.code == 0 || !strings.Contains(r.stderr, "injected rename failure") || !strings.Contains(r.stderr, "partly anonymized") {
		t.Fatalf("anonymize: %+v", r)
	}
	if len(renamed) != 1 || filepath.Base(renamed[0]) != "guard.yaml" {
		t.Fatalf("first renamed %v, want guard.yaml", renamed)
	}
	runs, _ := filepath.Glob(filepath.Join(cfg, "originals", libraryID(t, root), "*"))
	if len(runs) != 1 || !strings.Contains(r.stderr, runs[0]) {
		t.Fatalf("the error doesn't name the originals folder %v:\n%s", runs, r.stderr)
	}
	// Nothing but guard.yaml changed, and it only accepts fakes: the
	// samples still hold the real values, which the guard still blocks.
	if r := runNoWrite(t, root, "guard"); r.code != 3 {
		t.Fatalf("guard after the failure: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(runs[0], "files", filepath.FromSlash(aSampleReal))); err != nil {
		t.Fatalf("the original sample isn't stored: %v", err)
	}
}

// gottp anonymize --dry-run runs the same final check and names the file
// and kind, with a masked preview, never the value; it writes nothing.
func TestAnonymizeDryRunFinalCheck(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := runNoWrite(t, root, "anonymize", "--dry-run", "--in-place", "--by", "t")
	out := r.stdout + r.stderr
	if strings.Contains(strings.ToLower(out), "core-rtr1") {
		t.Fatalf("prints the value:\n%s", out)
	}
	if !strings.Contains(out, hostsDir+"/template.ttp") || !strings.Contains(out, "hostname") || !strings.Contains(out, "gottp mcp --anonymize") {
		t.Fatalf("doesn't name the file and kind:\n%s", out)
	}
}

// gottp anonymize --dry-run runs the final check when the anonymizer
// refuses a sample too: over the copy MCP would serve, with the refused
// sample withheld. The exit code stays the refusal's.
func TestAnonymizeDryRunFinalCheckWhenRefused(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	withOther(t, root)
	// A template with no group: the anonymizer refuses other-1 as its
	// baseline, and MCP withholds it.
	writeTree(t, root, map[string]string{otherDir + "/template.ttp": "interface {{ name }} host {{ hostname }}\n"})
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := runNoWrite(t, root, "anonymize", "--dry-run", "--in-place", "--by", "t")
	out := r.stdout + r.stderr
	if r.code != cli.ExitCheckFailed || !strings.Contains(out, "refused") {
		t.Fatalf("not refused (code %d):\n%s", r.code, out)
	}
	if strings.Contains(strings.ToLower(out), "core-rtr1") {
		t.Fatalf("prints the value:\n%s", out)
	}
	if !strings.Contains(out, "FINAL CHECK "+hostsDir+"/template.ttp") || !strings.Contains(out, "gottp mcp --anonymize leaves its parser out") {
		t.Fatalf("doesn't show the final check:\n%s", out)
	}
}
