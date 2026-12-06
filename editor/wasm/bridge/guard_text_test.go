package bridge_test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/guard"
)

// TestGuardScansLooseText pins what the editor's WebMCP tools (#609) rely
// on: Guard scans text that is no library file yet (a scratch pad input),
// given as an in-memory file with no library.yaml around it, with the same
// pattern layer an export runs. A documentation-range address passes; a
// real-looking one blocks, and its finding names the file and line.
func TestGuardScansLooseText(t *testing.T) {
	files := bridge.Files{
		"inputs/1.txt": []byte("interface Gi0/1\n ip address 10.20.30.40 255.255.255.0\n"),
		"inputs/2.txt": []byte("interface Gi0/2\n ip address 192.0.2.1 255.255.255.0\n"),
	}
	var got struct {
		Result struct {
			Passed   bool `json:"passed"`
			Findings []struct {
				File    string `json:"file"`
				Line    int    `json:"line"`
				Kind    string `json:"kind"`
				Preview string `json:"preview"`
			} `json:"findings"`
		} `json:"result"`
		Error string `json:"error"`
	}
	resp := bridge.Guard(files, bridge.GuardOptions{Paths: []string{"inputs/1.txt", "inputs/2.txt"}})
	if err := json.Unmarshal([]byte(resp.JSON()), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != "" {
		t.Fatalf("Guard over loose text: %s", got.Error)
	}
	if got.Result.Passed {
		t.Fatal("a real-looking address passed")
	}
	if len(got.Result.Findings) != 1 {
		t.Fatalf("findings = %+v, want one (the documentation address is never flagged)", got.Result.Findings)
	}
	f := got.Result.Findings[0]
	if f.File != "inputs/1.txt" || f.Line != 2 || f.Kind != "ipv4" {
		t.Errorf("finding = %+v, want inputs/1.txt line 2, ipv4", f)
	}
	if f.Preview == "10.20.30.40" {
		t.Error("the preview shows the value unmasked")
	}

	clean := bridge.Files{"inputs/1.txt": []byte("interface Gi0/2\n ip address 192.0.2.1 255.255.255.0\n")}
	if err := json.Unmarshal([]byte(bridge.Guard(clean, bridge.GuardOptions{}).JSON()), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != "" || !got.Result.Passed {
		t.Errorf("clean loose text: error %q, passed %v", got.Error, got.Result.Passed)
	}
}

// TestGuardFlagsLabelValues: the value after a label naming a sensitive
// variable in a sample's text is a finding of the engine's guard (#616),
// whatever the template captures, so the editor's WebMCP tools and its
// Sample guard list get it from the bridge. Loose text outside a samples
// folder isn't read this way.
func TestGuardFlagsLabelValues(t *testing.T) {
	files := bridge.Files{
		"p/samples/s1.txt": []byte("System Name: rtr-north-2\n"),
		"inputs/1.txt":     []byte("System Name: rtr-north-2\n"),
	}
	var got struct {
		Result guard.Result `json:"result"`
		Error  string       `json:"error"`
	}
	if err := json.Unmarshal([]byte(bridge.Guard(files, bridge.GuardOptions{}).JSON()), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != "" || len(got.Result.Findings) != 1 {
		t.Fatalf("Guard = %+v (error %q), want one finding", got.Result.Findings, got.Error)
	}
	if f := got.Result.Findings[0]; f.File != "p/samples/s1.txt" || f.Line != 1 || f.Column != 14 || f.Kind != guard.KindHostname || f.Preview == "rtr-north-2" {
		t.Errorf("finding = %+v", f)
	}
}
