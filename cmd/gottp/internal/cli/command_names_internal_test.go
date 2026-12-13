package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// gottpProse are the words that follow "gottp" in cmd/gottp's messages as
// prose, not as a command ("gottp can't", "the gottp command that holds
// it", "gottp was built"). A new message that says "gottp <word>" names a
// command unless its word is here.
var gottpProse = map[string]bool{
	"can": true, "command": true, "holds": true, "kept": true, "never": true,
	"then": true, "was": true, "with": true, "wrote": true,
}

// gottpWord is "gottp <word>" in a message: "gottp" not part of a longer
// name (gottp-agent, ./gottp).
var gottpWord = regexp.MustCompile(`(?:^|[^\w./-])gottp ([a-z][a-z-]*)`)

// #890: every gottp command a user-facing message of cmd/gottp names (the
// string literals of its non-test Go files: the CLI's and the MCP server's
// messages, tool descriptions and usage) is a real command. The MCP server
// once sent users to gottp check, which doesn't exist.
func TestMessagesNameRealCommands(t *testing.T) {
	real := map[string]bool{"help": true}
	for _, c := range commands {
		real[c.name] = true
	}
	root := filepath.Join("..", "..")
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Errorf("%s: %v", fset.Position(lit.Pos()), err)
				return true
			}
			for _, m := range gottpWord.FindAllStringSubmatch(s, -1) {
				seen++
				if !real[m[1]] && !gottpProse[m[1]] {
					t.Errorf("%s: names gottp %s, which is no gottp command (add the word to gottpProse if it is prose): %q", fset.Position(lit.Pos()), m[1], s)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The scan found the messages: a broken walk would pass vacuously.
	if seen < 50 {
		t.Fatalf("found only %d gottp commands in cmd/gottp's messages", seen)
	}
}

// The prose words are no command: a command named so would be skipped.
func TestGottpProseIsNoCommand(t *testing.T) {
	for _, c := range commands {
		if gottpProse[c.name] {
			t.Errorf("%s is a command and in gottpProse", c.name)
		}
	}
}
