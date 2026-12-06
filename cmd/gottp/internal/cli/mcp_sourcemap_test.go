package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/parser"
)

// #620: the MCP parse tool's source_map flag adds the output's source map
// to the parse result.
func TestMCPParseSourceMap(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	sourceMapOf := func(r toolResult) *parser.SourceMap {
		t.Helper()
		if r.isError {
			t.Fatalf("parse: %s", r.text)
		}
		var res parser.ParseResult
		if err := json.Unmarshal([]byte(r.text), &res); err != nil {
			t.Fatal(err)
		}
		var doc any
		json.Unmarshal([]byte(r.text), &doc)
		if err := testResultSchema(t).Validate(doc); err != nil {
			t.Fatalf("result doesn't fit the published schema: %v\n%s", err, r.text)
		}
		return res.SourceMap
	}
	// A library sample.
	sm := sourceMapOf(call(t, cs, "parse", map[string]any{"parser": mcpParser, "sample": "edge-1", "source_map": true}))
	if sm == nil || len(sm.Inputs) != 1 || len(sm.Inputs[0].Lines) == 0 {
		t.Fatalf("library sample: %+v", sm)
	}
	if m := sm.Inputs[0].Lines[0].Matches; len(m) != 1 || m[0].TemplateLine != 2 || len(m[0].ResultKeys) != 2 {
		t.Errorf("library sample line 1: %+v", sm.Inputs[0].Lines[0])
	}
	// Text the LLM supplies.
	sm = sourceMapOf(call(t, cs, "parse", map[string]any{"parser": mcpParser, "text": "Gi0/7 203.0.113.7 up\nstray\n", "source_map": true}))
	if l := sm.Inputs[0].Lines; len(l) != 3 || l[0].Matches[0].TemplateLine != 2 || l[1].Matched {
		t.Errorf("LLM text: %+v", sm)
	}
	// Without the flag there is none.
	if r := call(t, cs, "parse", map[string]any{"parser": mcpParser, "sample": "edge-1"}); r.isError || strings.Contains(r.text, "source_map") {
		t.Errorf("without source_map: %s", r.text)
	}
}

func TestMCPParseSourceMapMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "parse", map[string]any{"parser": miParser, "source_map": true, "inputs": map[string]any{
		"interfaces": "Gi0/3 203.0.113.9 up\n",
		"version":    "Example OS Software, Version 1.2(3)A\n",
	}})
	if r.isError {
		t.Fatalf("parse: %s", r.text)
	}
	var res parser.ParseResult
	if err := json.Unmarshal([]byte(r.text), &res); err != nil {
		t.Fatal(err)
	}
	sm := res.SourceMap
	if sm == nil || len(sm.Inputs) != 2 || sm.Inputs[0].Input != "interfaces" || sm.Inputs[1].Input != "version" {
		t.Fatalf("source map: %s", r.text)
	}
	if m := sm.Inputs[1].Lines[0].Matches; len(m) != 1 || m[0].TemplateLine != 5 {
		t.Errorf("version line 1: %+v", sm.Inputs[1].Lines[0])
	}
}

// A parser whose samples hold unaccepted findings: a parse of one of them
// with source_map is refused, as without it, before anything parses, and
// the refusal quotes nothing.
func TestMCPParseSourceMapWithheld(t *testing.T) {
	root := anonLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "parse", map[string]any{"parser": aDir, "sample": "edge-1", "source_map": true})
	if !r.isError || !strings.HasPrefix(r.text, mcpserver.WithheldMessage) || strings.Contains(r.text, "source_map") || r.data != nil {
		t.Fatalf("not refused: %+v", r)
	}
	for _, v := range realValues {
		if strings.Contains(r.text, v) {
			t.Fatalf("the refusal holds %s", v)
		}
	}
}

// A dotted host name in a dynamic path key, past a group's csv output: the
// pattern layer reads no host name in text, but the field layer does, by
// the hostname variable, in the library sample it came from. A parse of
// that sample with source_map is refused before anything parses, and the
// refusal quotes nothing (#630 review).
func TestMCPParseSourceMapHostNameKey(t *testing.T) {
	const host = "core-rtr1.corp-lab.zz"
	root := approvedLibrary(t)
	dir := filepath.Join(root, filepath.FromSlash(mcpParser))
	writeTree(t, dir, map[string]string{
		"template.ttp":       "<output name=\"o1\" format=\"csv\" path=\"by_host\" headers=\"name,status\"/>\n<group name=\"by_host.{{ hostname }}\" output=\"o1\">\n{{ name | re(\"Gi\\\\S+\") }} {{ hostname | re(\"[a-z0-9.-]+\") }} {{ status | WORD }}\n</group>\n",
		"samples/edge-1.txt": "Gi0/0 " + host + " up\n",
	})
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "parse", map[string]any{"parser": mcpParser, "sample": "edge-1", "source_map": true})
	if !r.isError || !strings.HasPrefix(r.text, mcpserver.WithheldMessage) || strings.Contains(r.text, host) || r.data != nil {
		t.Fatalf("not refused: %+v", r)
	}
}
