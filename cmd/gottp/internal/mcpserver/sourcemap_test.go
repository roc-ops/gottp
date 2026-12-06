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
// it blocks the response, even one a group's own output kept out of the
// output (#630 review).
func TestParseSourceMapIsGuarded(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-interfaces-brief"
	for name, c := range map[string]struct {
		template, text, value string
		inOutput              bool
		// variable: the value is a variables key, not a result key.
		variable bool
	}{
		"MAC key": {
			template: "<group name=\"by_mac.{{ mac }}\">\n{{ name | re(\"Gi\\\\S+\") }} {{ mac | MAC }} {{ status | WORD }}\n</group>\n",
			text:     "Gi0/7 02:00:5e:10:20:30 up\n", value: "02:00:5e:10:20:30", inOutput: true,
		},
		"IPv4 key past a csv output": {
			template: "<output name=\"o1\" format=\"csv\" path=\"by_ip\" headers=\"name,status\"/>\n<group name=\"by_ip.{{ ip }}\" output=\"o1\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n",
			text:     "Gi0/0 10.0.3.77 up\n", value: "10.0.3.77",
		},
		// A macro can make a value a field's name, which the source map's
		// variables then name (the #25 rename aliasing).
		"variable named by a macro, past a csv output": {
			template: "<macro>\ndef m(data):\n    data[data[\"ip\"]] = data.pop(\"name\")\n    return data\n</macro>\n<output name=\"o1\" format=\"csv\" path=\"intf\" headers=\"status\"/>\n<group name=\"intf\" macro=\"m\" output=\"o1\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n",
			text:     "Gi0/0 10.0.3.77 up\n", value: "10.0.3.77", variable: true,
		},
		"dotted MAC key past a csv output": {
			template: "<output name=\"o1\" format=\"csv\" path=\"by_mac\" headers=\"name,status\"/>\n<group name=\"by_mac.{{ mac }}\" output=\"o1\">\n{{ name | re(\"Gi\\\\S+\") }} {{ mac | MAC }} {{ status | WORD }}\n</group>\n",
			text:     "Gi0/0 0200.5e10.2030 up\n", value: "0200.5e10.2030",
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for p, data := range map[string]string{
				"library.yaml":             "format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n",
				"example-os/platform.yaml": "platform: Example OS\n",
				dir + "/manifest.yaml":     "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n  generator: human\n",
				dir + "/template.ttp":      c.template,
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
			text := c.text
			r, err := s.parse(ctx, parseInput{Parser: dir, Text: &text, SourceMap: true})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(r.llm, "/source_map") || !slices.Contains(r.llm, "/output") {
				t.Fatalf("the source map of the LLM's text isn't the LLM's: %v", r.llm)
			}
			b, _ := json.Marshal(r.payload)
			var res struct {
				Output    json.RawMessage `json:"output"`
				SourceMap json.RawMessage `json:"source_map"`
			}
			json.Unmarshal(b, &res)
			where := `"result_keys":["by_`
			if c.variable {
				where = `"` + c.value + `":{"start_col":`
			}
			if !strings.Contains(string(res.SourceMap), `"template_line":`) || !strings.Contains(string(res.SourceMap), where) || !strings.Contains(string(res.SourceMap), `"`+c.value+`"`) {
				t.Fatalf("source map: %s", res.SourceMap)
			}
			if got := strings.Contains(string(res.Output), c.value); got != c.inOutput {
				t.Fatalf("output holds the value: %v, want %v: %s", got, c.inOutput, res.Output)
			}
			if res := s.respond(r, nil, s.limits(ctx)); res.IsError {
				t.Fatalf("the LLM's own text was blocked: %v", textOf(res))
			}

			// The same source map, not the LLM's: the guard finds the
			// value in its result keys, and blocks the response without
			// quoting it.
			r, _ = s.parse(ctx, parseInput{Parser: dir, Text: &text, SourceMap: true})
			r.llm = slices.DeleteFunc(r.llm, func(p string) bool { return p == "/source_map" })
			got := s.respond(r, nil, s.limits(ctx))
			if !got.IsError || !strings.HasPrefix(textOf(got), GuardBlockMessage) || strings.Contains(textOf(got), c.value) || got.StructuredContent != nil {
				t.Fatalf("a source map holding a flagged value wasn't blocked: %v", textOf(got))
			}
		})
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
