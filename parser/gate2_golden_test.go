package parser_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// The gate 2 golden file pins every gate 2 result the parser tests make
// (gate2_golden.json, keyed by test name and call), byte for byte, so a
// change to how gate 2 builds its YANG schema context or validates
// (including the public yang package, which shares that code) can't
// change a gate 2 result unnoticed (roc-ops/gottp#632).
//
// To regenerate it after an intended change to gate 2's results, run the
// whole package with GOTTP_UPDATE_GATE2_GOLDEN=1 and review the diff.
const gate2GoldenFile = "testdata/gate2_golden.json"

var gate2Golden = struct {
	sync.Mutex
	update bool
	want   map[string]json.RawMessage
	got    map[string]json.RawMessage
	calls  map[string]int
	loaded bool
	err    error
}{update: os.Getenv("GOTTP_UPDATE_GATE2_GOLDEN") == "1", got: map[string]json.RawMessage{}, calls: map[string]int{}}

func TestMain(m *testing.M) {
	code := m.Run()
	if gate2Golden.update && code == 0 {
		if err := writeGate2Golden(); err != nil {
			fmt.Fprintln(os.Stderr, "write gate 2 golden:", err)
			code = 1
		}
	}
	os.Exit(code)
}

func writeGate2Golden() error {
	keys := make([]string, 0, len(gate2Golden.got))
	for k := range gate2Golden.got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	b.WriteString("{\n")
	for i, k := range keys {
		kb, _ := json.Marshal(k)
		fmt.Fprintf(&b, "  %s: %s", kb, gate2Golden.got[k])
		if i < len(keys)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	if err := os.MkdirAll("testdata", 0o755); err != nil {
		return err
	}
	return os.WriteFile(gate2GoldenFile, b.Bytes(), 0o644)
}

// gate2Part is the gate 2 part of a result, or nil for a result with
// none: a Gate2Result whole; of a check or parse result, the parser-level
// failures and each sample's gate 2 step.
func gate2Part(v any) any {
	type sample struct {
		Sample string             `json:"sample"`
		Gate2  *parser.StepResult `json:"gate2"`
	}
	type part struct {
		Failures []parser.Failure `json:"failures"`
		Samples  []sample         `json:"samples"`
	}
	switch r := v.(type) {
	case *parser.Gate2Result:
		return r
	case *parser.CheckResult:
		p := part{Failures: r.Failures}
		for _, s := range r.Samples {
			p.Samples = append(p.Samples, sample{s.Sample, s.Gate2})
		}
		return p
	case *parser.ParseResult:
		return part{Failures: r.Failures, Samples: []sample{{r.Sample.Sample, r.Sample.Gate2}}}
	}
	return nil
}

// recordGate2 checks the gate 2 part of v (see gate2Part) against the
// golden file, or records it with GOTTP_UPDATE_GATE2_GOLDEN=1.
func recordGate2(t *testing.T, v any) {
	t.Helper()
	part := gate2Part(v)
	if part == nil {
		return
	}
	b, err := json.Marshal(part)
	if err != nil {
		t.Fatalf("marshal gate 2 part: %v", err)
	}
	g := &gate2Golden
	g.Lock()
	defer g.Unlock()
	g.calls[t.Name()]++
	key := fmt.Sprintf("%s#%d", t.Name(), g.calls[t.Name()])
	if g.update {
		g.got[key] = b
		return
	}
	if !g.loaded {
		g.loaded = true
		raw, err := os.ReadFile(gate2GoldenFile)
		if err == nil {
			err = json.Unmarshal(raw, &g.want)
		}
		g.err = err
	}
	if g.err != nil {
		t.Fatalf("read %s: %v", gate2GoldenFile, g.err)
	}
	want, ok := g.want[key]
	if !ok {
		t.Errorf("gate 2 result %s is not in %s: regenerate it with GOTTP_UPDATE_GATE2_GOLDEN=1", key, gate2GoldenFile)
		return
	}
	if !bytes.Equal(want, b) {
		t.Errorf("gate 2 result %s differs from %s:\nwant %s\ngot  %s", key, gate2GoldenFile, want, b)
	}
}

// runGate2 runs p's gate 2, recording its result for the golden file.
func runGate2(t *testing.T, p *parser.Parser) (*parser.Gate2Result, error) {
	t.Helper()
	res, err := p.Gate2()
	if err == nil {
		recordGate2(t, res)
	}
	return res, err
}

// The example library's parser, which the editor's tests load, is in the
// golden file too.
func TestGate2GoldenExampleLibrary(t *testing.T) {
	p, err := parser.Load(os.DirFS("testdata/parser-folders/example-library"), "example-os/1-2-3-a/show-interfaces-brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runGate2(t, p); err != nil {
		t.Fatal(err)
	}
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	recordGate2(t, res)
}
