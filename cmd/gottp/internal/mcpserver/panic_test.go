package mcpserver

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A panic in a tool is recovered: the call returns a fixed internal error,
// and the panic value is neither returned nor written to stderr.
func TestPanicIsAFixedInternalError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "library.yaml"), []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	const secret = "host core-rtr1 at 10.0.3.77"
	type in struct{}
	addTool(s, "explode", "panics", func(context.Context, in) (*reply, error) { panic(secret) })

	// Capture stderr while the call runs.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = stderr }()
	captured := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		captured <- string(b)
	}()

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.mcp.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "explode", Arguments: map[string]any{}})
	cs.Close()
	ss.Wait()
	os.Stderr = stderr
	w.Close()
	logged := <-captured
	if err != nil {
		t.Fatalf("the call failed at the protocol level: %v", err)
	}
	if !res.IsError || len(res.Content) != 1 || res.Content[0].(*mcp.TextContent).Text != InternalErrorMessage || res.StructuredContent != nil {
		t.Fatalf("result: %+v", res)
	}
	if strings.Contains(logged, "core-rtr1") || strings.Contains(logged, "10.0.3.77") {
		t.Fatalf("stderr holds the panic value: %q", logged)
	}
}
