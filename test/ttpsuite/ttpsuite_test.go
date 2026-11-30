// Package ttpsuite replays Python TTP 0.10.1's own test suite through gottp.
//
// testdata/cases/*.json holds the 200 auto-portable cases from TTP's
// test/pytest, each with the result TTP 0.10.1 produced (see README.md and
// record.py). Every case must either match that result exactly or be listed in
// known_failures.json with the issue that tracks it.
package ttpsuite

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	_ "github.com/roc-ops/gottp/excel"
)

type input struct {
	Name string `json:"name"`
	Data string `json:"data"`
	// Constructor marks data passed as ttp(data=...) rather than add_input():
	// TTP adds it to every template (template_name="_all_").
	Constructor bool `json:"constructor,omitempty"`
	// TemplateName is add_input's template_name for a repro input
	// (NAME.inputs.json); empty is TTP's default, "_root_template_". A
	// template with child <template>s needs "_all_" for its children to
	// get the data, in TTP and in gottp.
	TemplateName string `json:"template_name,omitempty"`
}

type ttpCase struct {
	Name     string            `json:"name"`
	Source   string            `json:"source"`
	Env      map[string]string `json:"env,omitempty"`
	Template string            `json:"template"`
	Inputs   []input           `json:"inputs"`
	// Structure is the structure argument of TTP's result() for a repro
	// (NAME.options.json): "" or "list" for Result, "dictionary" for
	// ResultDictionary, "flat_list" for ResultWithOptions.
	Structure string `json:"structure,omitempty"`
	// Method is the parser method the case calls instead of Parse and
	// Result: "get_template" (GetTemplate) or "get_input_load"
	// (GetInputLoad). Expected is what TTP's method returned.
	Method string `json:"method,omitempty"`
	// Vars are ttp(vars=...) for a repro (NAME.options.json): the
	// parser's variables before the template is added
	// (ParserOptions.Vars). VarsAfter are add_vars after it (AddVars).
	Vars      map[string]interface{} `json:"vars,omitempty"`
	VarsAfter map[string]interface{} `json:"vars_after,omitempty"`
	// DynamicPathKeyToInt is ttp(dynamic_path_key_to_int=True)
	// (ParserOptions.DynamicPathKeyToInt).
	DynamicPathKeyToInt bool        `json:"dynamic_path_key_to_int,omitempty"`
	Expected            interface{} `json:"expected"`
	// ExpectedRaw is Expected's JSON text, whose objects have their keys
	// in the order TTP's dicts had them (key_order_test.go).
	ExpectedRaw json.RawMessage `json:"-"`
}

// knownFailure is one entry in known_failures.json: either a tracking issue
// (the one the first strict difference belongs to, plus any issues the case
// hits after it), or a reason starting with "design:" for a deliberate
// difference.
type knownFailure struct {
	Issue  int    `json:"issue,omitempty"`
	Also   []int  `json:"also,omitempty"`
	Reason string `json:"reason"`
}

func (k knownFailure) design() bool { return strings.HasPrefix(k.Reason, "design:") }

const caseTimeout = 20 * time.Second

func loadCases(t *testing.T) []ttpCase {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "cases", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no case files in testdata/cases (err=%v)", err)
	}
	var all []ttpCase
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var cs []ttpCase
		if err := json.Unmarshal(b, &cs); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		var raws []struct {
			Expected json.RawMessage `json:"expected"`
		}
		if err := json.Unmarshal(b, &raws); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for i := range cs {
			cs[i].ExpectedRaw = raws[i].Expected
		}
		all = append(all, cs...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}

// reprosDir holds gottp bug repros: NAME.ttp (template), NAME.txt (the
// Default_Input data) or NAME.inputs.json, NAME.expected.json (Python TTP
// 0.10.1's result, written by record.py expect) and, optionally,
// NAME.options.json ({"structure": "dictionary"}, result()'s structure).
// Their cases are named "gottp-repros/NAME".
var reprosDir = filepath.Join("testdata", "gottp-repros")

const reprosPrefix = "gottp-repros/"

func loadRepros(t *testing.T) []ttpCase {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(reprosDir, "*.ttp"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no repros in %s (err=%v)", reprosDir, err)
	}
	var all []ttpCase
	for _, f := range files {
		stem := strings.TrimSuffix(f, ".ttp")
		tmpl, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		inputs, err := reproInputs(stem)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		exp, err := os.ReadFile(stem + ".expected.json")
		if err != nil {
			t.Fatalf("%s: %v (run record.py expect)", f, err)
		}
		c := ttpCase{
			Name:     reprosPrefix + filepath.Base(stem),
			Source:   filepath.ToSlash(f),
			Template: string(tmpl),
			Inputs:   inputs,
		}
		if b, err := os.ReadFile(stem + ".options.json"); err == nil {
			var opts struct {
				Structure string                 `json:"structure"`
				Method    string                 `json:"method"`
				Vars      map[string]interface{} `json:"vars"`
				VarsAfter map[string]interface{} `json:"vars_after"`
				KeyToInt  bool                   `json:"dynamic_path_key_to_int"`
			}
			if err := json.Unmarshal(b, &opts); err != nil {
				t.Fatalf("%s.options.json: %v", stem, err)
			}
			c.Structure = opts.Structure
			c.Method = opts.Method
			c.Vars, c.VarsAfter = opts.Vars, opts.VarsAfter
			c.DynamicPathKeyToInt = opts.KeyToInt
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := json.Unmarshal(exp, &c.Expected); err != nil {
			t.Fatalf("%s.expected.json: %v", stem, err)
		}
		c.ExpectedRaw = exp
		// STEM.env.json sets environment variables, as a case's "env":
		// paths relative to testdata/pytest. record.py's repro_case reads
		// it the same way.
		if b, err := os.ReadFile(stem + ".env.json"); err == nil {
			if err := json.Unmarshal(b, &c.Env); err != nil {
				t.Fatalf("%s.env.json: %v", stem, err)
			}
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		all = append(all, c)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}

// reproInputs reads a repro's inputs: STEM.inputs.json, a list of
// {"name", "data"} added in order, when there is one, or else STEM.txt as
// "Default_Input". record.py's repro_case reads them the same way.
func reproInputs(stem string) ([]input, error) {
	if b, err := os.ReadFile(stem + ".inputs.json"); err == nil {
		var inputs []input
		if err := json.Unmarshal(b, &inputs); err != nil {
			return nil, fmt.Errorf("%s.inputs.json: %w", stem, err)
		}
		return inputs, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	data, err := os.ReadFile(stem + ".txt")
	if err != nil {
		return nil, err
	}
	return []input{{Name: "Default_Input", Data: string(data)}}, nil
}

// loadKnownFailures reads a known-failures table (known_failures.json or
// sourcemap_divergences.json): {"cases": {name: knownFailure}}.
func loadKnownFailures(t *testing.T, file string) map[string]knownFailure {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var kf struct {
		Cases map[string]knownFailure `json:"cases"`
	}
	if err := json.Unmarshal(b, &kf); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	for name, k := range kf.Cases {
		if k.Reason == "" || (k.Issue <= 0 && !k.design()) {
			t.Errorf("%s: %s needs an issue number and a reason, or a reason starting with \"design:\"", file, name)
		}
	}
	return kf.Cases
}

// checkNoStaleEntries fails for every entry in known (from file) that names
// no case in cases and is selected by owns, so a table can't outlive its cases.
func checkNoStaleEntries(t *testing.T, file string, known map[string]knownFailure, cases []ttpCase, owns func(string) bool) {
	t.Helper()
	seen := map[string]bool{}
	for _, c := range cases {
		seen[c.Name] = true
	}
	for name := range known {
		if owns(name) && !seen[name] {
			t.Errorf("%s lists %q, which is not a case", file, name)
		}
	}
}

// runWithTimeout runs parse in a goroutine, turning a panic into an error and
// giving up after caseTimeout.
func runWithTimeout(parse func() (interface{}, error)) (interface{}, error) {
	type outcome struct {
		result interface{}
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		var o outcome
		defer func() {
			if r := recover(); r != nil {
				o = outcome{err: fmt.Errorf("panic: %v", r)}
			}
			done <- o
		}()
		o.result, o.err = parse()
	}()
	select {
	case o := <-done:
		return o.result, o.err
	case <-time.After(caseTimeout):
		return nil, fmt.Errorf("timed out after %s", caseTimeout)
	}
}

// rawResult is a case's result before the JSON round trip, with its key
// order.
type rawResult struct {
	data  interface{}
	order *gottp.KeyOrder
}

// runCaseRaw parses one case through gottp's Python-style API and returns
// the result, which the caller compares after a JSON round trip, like the
// recorded one, and its key order.
func runCaseRaw(c ttpCase) (rawResult, error) {
	v, err := runWithTimeout(func() (interface{}, error) { return parseCaseRaw(c) })
	if err != nil {
		return rawResult{}, err
	}
	return v.(rawResult), nil
}

func parseCaseRaw(c ttpCase) (rawResult, error) {
	var res rawResult
	data, err := parseCaseData(c, &res.order)
	res.data = data
	return res, err
}

func parseCaseData(c ttpCase, order **gottp.KeyOrder) (interface{}, error) {
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: c.Vars, DynamicPathKeyToInt: c.DynamicPathKeyToInt})
	if err := p.AddTemplate(c.Template); err != nil {
		return nil, fmt.Errorf("AddTemplate: %w", err)
	}
	if c.VarsAfter != nil {
		p.AddVars(c.VarsAfter)
	}
	for _, in := range c.Inputs {
		templateName := in.TemplateName
		if in.Constructor {
			templateName = gottp.AllTemplates
		}
		if err := p.AddInputWithOptions(in.Data, &gottp.InputOptions{InputName: in.Name, TemplateName: templateName}); err != nil {
			return nil, fmt.Errorf("AddInput: %w", err)
		}
	}
	switch c.Method {
	case "":
	case "get_template":
		return p.GetTemplate(), nil
	case "get_input_load":
		return p.GetInputLoad(), nil
	default:
		return nil, fmt.Errorf("unsupported method %q", c.Method)
	}
	if err := p.Parse(); err != nil {
		return nil, fmt.Errorf("Parse: %w", err)
	}
	defer func() { *order = p.KeyOrder() }()
	switch c.Structure {
	case "", "list":
		return p.Result(), nil
	case "dictionary":
		return p.ResultDictionary(), nil
	case "flat_list":
		return p.ResultWithOptions(&gottp.ResultOptions{Structure: "flat_list"})
	}
	return nil, fmt.Errorf("unsupported structure %q", c.Structure)
}

func jsonRoundTrip(v interface{}) (interface{}, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal result: %w", err)
	}
	var result interface{}
	if err := json.Unmarshal(b, &result); err != nil {
		return nil, fmt.Errorf("unmarshal result: %w", err)
	}
	return result, nil
}

// enterPytestDir makes a copy of testdata/pytest the working directory for
// the rest of the test, because templates reference assets as ./assets/...,
// relative to TTP's test/pytest. A copy, in a temporary directory, so an
// output with returner="file" writes there and not into the repository
// (record.py does the same). The files that gottp repros <extend> or read
// (testdata/gottp-repros/*.extended, files and directories) are copied
// beside it, to ../gottp-repros. It returns the copy's absolute path.
func enterPytestDir(t *testing.T) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("testdata", "pytest"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extended, err := filepath.Glob(filepath.Join(reprosDir, "*.extended"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "gottp-repros"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range extended {
		dst := filepath.Join(dir, "gottp-repros", filepath.Base(f))
		if info, err := os.Stat(f); err == nil && info.IsDir() {
			// A directory of files a repro's <input url=...>, group
			// input= or template names.
			if err := os.CopyFS(dst, os.DirFS(f)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir = filepath.Join(dir, "pytest")
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

// TestTTPSuite replays TTP 0.10.1's own test suite (testdata/cases).
func TestTTPSuite(t *testing.T) {
	cases := loadCases(t)
	known := loadKnownFailures(t, "known_failures.json")
	checkNoStaleEntries(t, "known_failures.json", known, cases, func(n string) bool { return !strings.HasPrefix(n, reprosPrefix) })
	runSuite(t, "TTP 0.10.1 suite", "TTPSUITE_REPORT", cases, known)
}

// TestGottpRepros replays gottp bug repros (testdata/gottp-repros) against
// what Python TTP 0.10.1 returns for them. They share known_failures.json, so
// each one starts failing (and must be removed from the table) once its
// issue is fixed.
func TestGottpRepros(t *testing.T) {
	cases := loadRepros(t)
	known := loadKnownFailures(t, "known_failures.json")
	checkNoStaleEntries(t, "known_failures.json", known, cases, func(n string) bool { return strings.HasPrefix(n, reprosPrefix) })
	runSuite(t, "gottp repros", "TTPSUITE_REPROS_REPORT", cases, known)
}

func runSuite(t *testing.T, label, reportEnv string, cases []ttpCase, known map[string]knownFailure) {
	abs := enterPytestDir(t)

	// $reportEnv=file writes every case's outcome and first difference
	// as JSON, for triaging failures into known_failures.json.
	type reportRow struct {
		Name    string      `json:"name"`
		Source  string      `json:"source"`
		Problem string      `json:"problem,omitempty"`
		Known   string      `json:"known,omitempty"`
		Got     interface{} `json:"got,omitempty"`
	}
	var report []reportRow

	var pass, byIssue, design, ran int
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			ran++
			for k, v := range c.Env {
				t.Setenv(k, filepath.Join(abs, v))
			}
			raw, err := runCaseRaw(c)
			var got interface{}
			if err == nil {
				got, err = jsonRoundTrip(raw.data)
			}
			var problem string
			if err != nil {
				problem = "gottp error: " + err.Error()
			} else if d := firstDiff(c.Expected, got, "$"); d != "" {
				problem = d
			} else if d := orderDiff(c.ExpectedRaw, raw.data, raw.order); d != "" {
				problem = "key order (#414): " + d
			}
			k, isKnown := known[c.Name]
			report = append(report, reportRow{Name: c.Name, Source: c.Source, Problem: problem, Known: k.describe(), Got: got})
			switch {
			case problem == "" && isKnown:
				t.Errorf("%s now passes: remove it from known_failures.json (was: %s)", c.Name, k.describe())
			case problem == "":
				pass++
			case isKnown:
				if k.design() {
					design++
				} else {
					byIssue++
				}
				t.Skipf("%s; first difference: %s", k.describe(), truncate(problem, 300))
			default:
				t.Errorf("%s (%s) differs from TTP 0.10.1 and is not in known_failures.json\nfirst difference: %s\nexpected: %s\ngot:      %s",
					c.Name, c.Source, problem, truncate(jsonString(c.Expected), 1500), truncate(jsonString(got), 1500))
			}
		})
	}
	if path := os.Getenv(reportEnv); path != "" {
		b, _ := json.MarshalIndent(report, "", " ")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Errorf("%s: %v", reportEnv, err)
		}
	}
	summary := fmt.Sprintf("%s: pass %d / skipped-by-issue %d / design %d of %d", label, pass, byIssue, design, len(cases))
	if ran != len(cases) {
		summary += fmt.Sprintf(" (%d run)", ran)
	}
	t.Log(summary)
}

func (k knownFailure) describe() string {
	if k.Issue > 0 {
		s := fmt.Sprintf("#%d", k.Issue)
		for _, n := range k.Also {
			s += fmt.Sprintf(" (also #%d)", n)
		}
		return s + ": " + k.Reason
	}
	return k.Reason
}

// firstDiff walks expected and got together and describes the first place
// they differ, or returns "" if they are equal. No normalization: a missing
// list level is a difference.
func firstDiff(want, got interface{}, path string) string {
	switch w := want.(type) {
	case map[string]interface{}:
		g, ok := got.(map[string]interface{})
		if !ok {
			return fmt.Sprintf("%s: want object, got %s", path, truncate(jsonString(got), 200))
		}
		keys := make([]string, 0, len(w)+len(g))
		for k := range w {
			keys = append(keys, k)
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			wv, wok := w[k]
			gv, gok := g[k]
			p := path + "." + k
			switch {
			case !wok:
				return fmt.Sprintf("%s: unexpected key, got %s", p, truncate(jsonString(gv), 200))
			case !gok:
				return fmt.Sprintf("%s: missing, want %s", p, truncate(jsonString(wv), 200))
			}
			if d := firstDiff(wv, gv, p); d != "" {
				return d
			}
		}
		return ""
	case []interface{}:
		g, ok := got.([]interface{})
		if !ok {
			return fmt.Sprintf("%s: want list, got %s", path, truncate(jsonString(got), 200))
		}
		for i := 0; i < len(w) && i < len(g); i++ {
			if d := firstDiff(w[i], g[i], fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
		if len(w) != len(g) {
			return fmt.Sprintf("%s: want %d items, got %d", path, len(w), len(g))
		}
		return ""
	default:
		if !reflect.DeepEqual(want, got) {
			return fmt.Sprintf("%s: want %s, got %s", path, truncate(jsonString(want), 200), truncate(jsonString(got), 200))
		}
		return ""
	}
}

func jsonString(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%#v", v)
	}
	return string(b)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
