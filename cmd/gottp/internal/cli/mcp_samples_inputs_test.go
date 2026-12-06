package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// The tools an agent adds captures through say when a capture is another
// sample and when it is another input (#567): captures of the same command
// are samples of one input, never more inputs.
func TestMCPToolsSaySamplesVersusInputs(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tool := range res.Tools {
		if tool.Name != "save_parser" && tool.Name != "parse" {
			continue
		}
		seen[tool.Name] = true
		if !strings.Contains(tool.Description, mcpserver.SamplesVersusInputs) {
			t.Errorf("%s's description doesn't say when to add a sample and when an input: %q", tool.Name, tool.Description)
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(schema), "same command") {
			t.Errorf("%s's inputs argument doesn't say captures of the same command are samples: %s", tool.Name, schema)
		}
	}
	if !seen["save_parser"] || !seen["parse"] {
		t.Fatalf("tools seen: %v", seen)
	}
}
