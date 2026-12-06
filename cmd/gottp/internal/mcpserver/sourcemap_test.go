package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// #620: the parse tool's source map leaves through the sample guard like
// the rest of the result. Built from text the LLM supplied, it is the
// LLM's own, as the output is; anywhere else, a value the guard flags in
// it blocks the response.
func TestParseSourceMapIsGuarded(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-interfaces-brief"
	const value = "02:00:5e:10:20:30"
	root := t.TempDir()
	for p, data := range map[string]string{
		"library.yaml":             "format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n",
		"example-os/platform.yaml": "platform: Example OS\n",
		dir + "/manifest.yaml":     "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		// A dynamic path: the record's result path holds its MAC
		// address (which has no character a path escapes).
		dir + "/template.ttp":       "<group name=\"by_mac.{{ mac }}\">\n{{ name | re(\"Gi\\\\S+\") }} {{ mac | MAC }} {{ status | WORD }}\n</group>\n",
		dir + "/samples/edge-1.txt": "Gi0/0 02:00:5e:00:53:01 up\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newServer(Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	text := "Gi0/7 " + value + " up\n"
	r, err := s.parse(ctx, parseInput{Parser: dir, Text: &text, SourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.llm, "/source_map") || !slices.Contains(r.llm, "/output") {
		t.Fatalf("the source map of the LLM's text isn't the LLM's: %v", r.llm)
	}
	b, _ := json.Marshal(r.payload)
	if !strings.Contains(string(b), `"template_line":2`) || !strings.Contains(string(b), `"result_path":"by_mac.`+value+`"`) {
		t.Fatalf("payload has no source map: %s", b)
	}
	res := s.respond(r, nil, s.limits(ctx))
	if res.IsError {
		t.Fatalf("the LLM's own text was blocked: %v", textOf(res))
	}

	// The same source map, not the LLM's: the guard finds the address in
	// its result paths, and blocks the response without quoting it.
	r, _ = s.parse(ctx, parseInput{Parser: dir, Text: &text, SourceMap: true})
	r.llm = slices.DeleteFunc(r.llm, func(p string) bool { return p == "/source_map" })
	res = s.respond(r, nil, s.limits(ctx))
	if !res.IsError || !strings.HasPrefix(textOf(res), GuardBlockMessage) || strings.Contains(textOf(res), value) || res.StructuredContent != nil {
		t.Fatalf("a source map holding a flagged value wasn't blocked: %v", textOf(res))
	}

}

func textOf(r *mcp.CallToolResult) string {
	var out []string
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			out = append(out, tc.Text)
		}
	}
	return strings.Join(out, "\n")
}
