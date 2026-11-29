package gottp

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// hostAccessGuards are the files outside internal/sandbox that may touch
// the host directly, and how each is guarded against a template the
// Sandbox option (CompileOptions.Sandbox) refuses, or why no template
// reaches it. Every other read of a file or the environment, write,
// network use or print must go through a sandbox.Policy.
var hostAccessGuards = map[string]string{
	"internal/yang/loader.go":               "YANGModules.Files and URLs are paths the caller passes in ParseOptions, never a template",
	"internal/input/loader.go":              "input.Loader (LoadFile, LoadDirectory, LoadURL) is called only by tests; no template reaches it",
	"internal/variable/loader.go":           "variable.Loader.LoadFromFile is called by nothing a template reaches",
	"internal/returners/terminal.go":        "TerminalReturner is called by nothing a template reaches; returner=\"terminal\" is compiled.printTerminal",
	"internal/compiled/runtime.go":          "printTerminal (returner=\"terminal\") runs only after Runtime.runOutput's policy check, and compiler.CheckSandbox refuses the returner",
	"internal/functions/match/more.go":      "the print match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/match/dns.go":       "the dns match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/match/rdns.go":      "the rdns match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/input/functions.go": "the test input function: compiler.CheckSandbox and Runtime.getInputFunc refuse it (compiler.SideEffectFunction)",
	"excel/excel.go":                        "format=\"excel\" with update reads the workbook only after Runtime.runOutput's policy check (compiler.CheckSandbox refuses it), and SaveXLSX runs only from returners.File, which checks its policy first",
}

// hostAccess reports whether the selector pkg.name, in a file that imports
// pkg from path, touches the host: reads a file or the environment,
// writes, uses the network, starts a process or prints.
func hostAccess(path, name string) bool {
	switch path {
	case "os":
		switch name {
		case "ReadFile", "Open", "OpenFile", "OpenInRoot", "OpenRoot", "Create", "CreateTemp", "Stat", "Lstat",
			"ReadDir", "Readlink", "Getenv", "LookupEnv", "Environ", "ExpandEnv", "WriteFile",
			"Mkdir", "MkdirAll", "MkdirTemp", "Remove", "RemoveAll", "Rename", "Chdir", "Chmod",
			"Chown", "Chtimes", "Truncate", "Link", "Symlink", "DirFS", "CopyFS", "Hostname", "Getwd",
			"UserHomeDir", "UserCacheDir", "UserConfigDir", "Executable", "StartProcess",
			"Stdout", "Stderr", "Stdin":
			return true
		}
	case "io/ioutil", "os/exec", "syscall", "plugin", "log", "net/rpc", "net/smtp":
		return true
	case "path/filepath":
		switch name {
		case "Glob", "Walk", "WalkDir", "Abs", "EvalSymlinks":
			return true
		}
	case "net":
		return name == "DefaultResolver" || strings.HasPrefix(name, "Dial") || strings.HasPrefix(name, "Listen") ||
			strings.HasPrefix(name, "Lookup") || strings.HasPrefix(name, "Resolve") || strings.HasPrefix(name, "File")
	case "net/http":
		switch name {
		case "Get", "Post", "Head", "PostForm", "NewRequest", "NewRequestWithContext", "DefaultClient",
			"Client", "Transport", "DefaultTransport", "Serve", "ListenAndServe", "ListenAndServeTLS":
			return true
		}
	case "fmt":
		return name == "Print" || name == "Printf" || name == "Println"
	case "github.com/xuri/excelize/v2":
		return name == "OpenFile"
	}
	return false
}

// hostAccessIn returns the places in the Go file at path that touch the
// host (hostAccess, a .SaveAs method call, and the print and println
// built-ins).
func hostAccessIn(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	imports := map[string]string{} // local name -> import path
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if p == "github.com/xuri/excelize/v2" {
			name = "excelize"
		}
		if imp.Name != nil {
			name = imp.Name.Name
		}
		imports[name] = p
	}
	var found []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok {
				if p, ok := imports[id.Name]; ok && hostAccess(p, n.Sel.Name) {
					found = append(found, fmt.Sprintf("%s: %s.%s", fset.Position(n.Pos()), id.Name, n.Sel.Name))
					return true
				}
			}
			if n.Sel.Name == "SaveAs" {
				found = append(found, fmt.Sprintf("%s: .SaveAs", fset.Position(n.Pos())))
			}
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
				found = append(found, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), id.Name))
			}
		}
		return true
	})
	return found
}

// TestHostAccessGoesThroughSandbox fails when Go code outside
// internal/sandbox reads a file or the environment, writes, uses the
// network or prints, unless hostAccessGuards says how that file is guarded:
// a new way for a template to read a file must take a sandbox.Policy, so
// the Sandbox option covers it. Tests, examples (programs of their own)
// and the Python TTP sources are not scanned.
func TestHostAccessGoesThroughSandbox(t *testing.T) {
	seen := map[string]bool{}
	var unguarded []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch path {
			case "ttp-original", "examples", "test", "do-work", "internal/sandbox", ".git":
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") && path != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		path = filepath.ToSlash(path)
		found := hostAccessIn(t, path)
		if len(found) == 0 {
			return nil
		}
		seen[path] = true
		if _, ok := hostAccessGuards[path]; !ok {
			unguarded = append(unguarded, found...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(unguarded)
	for _, u := range unguarded {
		t.Errorf("%s touches the host outside internal/sandbox: go through a sandbox.Policy, or say in hostAccessGuards how the file is guarded", u)
	}
	for path := range hostAccessGuards {
		if !seen[path] {
			t.Errorf("hostAccessGuards lists %s, which no longer touches the host: remove it", path)
		}
	}
	// The scan finds what it looks for.
	if !seen["internal/compiled/runtime.go"] {
		t.Error("the scan found nothing in internal/compiled/runtime.go")
	}
}
