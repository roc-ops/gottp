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
	"internal/macro/python.go":              "CPython through cgo, built only with -tags python: compiler.CheckSandbox and the macro registry (SetSandbox) refuse <macro language=\"python\">",
	"editor/wasm/main.go":                   "the browser editor's syscall/js bridge only sets the global gottp object the page calls; it calls no JavaScript a template names",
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
			"Setenv", "Unsetenv", "Clearenv", "NewFile", "Pipe", "Lchown",
			"Stdout", "Stderr", "Stdin":
			return true
		}
	case "io/ioutil", "os/exec", "os/user", "syscall", "syscall/js", "plugin", "log", "log/slog", "log/syslog",
		"net/rpc", "net/smtp", "golang.org/x/sys/unix", "golang.org/x/sys/windows", "golang.org/x/sys/plan9", "C":
		return true
	case "crypto/tls":
		return strings.HasPrefix(name, "Dial") || strings.HasPrefix(name, "Listen") || name == "LoadX509KeyPair"
	case "archive/zip":
		return name == "OpenReader"
	case "text/template", "html/template":
		return name == "ParseFiles" || name == "ParseGlob" || name == "ParseFS"
	case "debug/elf", "debug/macho", "debug/pe", "debug/plan9obj", "debug/buildinfo":
		return name == "Open" || name == "ReadFile" || name == "OpenFat"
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
// host (hostAccessInSource).
func hostAccessIn(t *testing.T, path string) []string {
	t.Helper()
	found, err := hostAccessInSource(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// hostAccessInSource returns the places in the Go source src (read from
// filename when src is nil) that touch the host: hostAccess, a .SaveAs
// method call, the print and println built-ins, a dot-import (which hides
// the package of every name it brings in), cgo (import "C") and a
// //go:linkname directive (which reaches any function, unexported ones
// included).
func hostAccessInSource(filename string, src interface{}) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var found []string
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
		switch {
		case name == ".":
			found = append(found, fmt.Sprintf("%s: import . %q", fset.Position(imp.Pos()), p))
		case p == "C":
			found = append(found, fmt.Sprintf("%s: import \"C\" (cgo)", fset.Position(imp.Pos())))
		}
		imports[name] = p
	}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//go:linkname") {
				found = append(found, fmt.Sprintf("%s: %s", fset.Position(c.Pos()), c.Text))
			}
		}
	}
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
	return found, nil
}

// TestHostAccessScanFindsEachWay: each way TestHostAccessGoesThroughSandbox
// looks for is found in a snippet, and code without host access isn't.
func TestHostAccessScanFindsEachWay(t *testing.T) {
	cases := []struct {
		name, src string
		want      bool
	}{
		{"os.ReadFile", `import "os"; var _, _ = os.ReadFile("x")`, true},
		{"renamed os", `import o "os"; var _ = o.Getenv("x")`, true},
		{"os.Setenv", `import "os"; var _ = os.Setenv("x", "y")`, true},
		{"os.NewFile", `import "os"; var _ = os.NewFile(1, "stdout")`, true},
		{"filepath.Glob", `import "path/filepath"; var _, _ = filepath.Glob("*")`, true},
		{"net.Dial", `import "net"; var _, _ = net.Dial("udp", "h:1")`, true},
		{"http.Get", `import "net/http"; var _, _ = http.Get("http://h")`, true},
		{"exec", `import "os/exec"; var _ = exec.Command("sh")`, true},
		{"syscall", `import "syscall"; var _, _ = syscall.Open("x", 0, 0)`, true},
		{"log", `import "log"; func f() { log.Println("x") }`, true},
		{"log/slog", `import "log/slog"; func f() { slog.Info("x") }`, true},
		{"log/syslog", `import "log/syslog"; var _, _ = syslog.New(0, "x")`, true},
		{"crypto/tls.Dial", `import "crypto/tls"; var _, _ = tls.Dial("tcp", "h:1", nil)`, true},
		{"os/user.Current", `import "os/user"; var _, _ = user.Current()`, true},
		{"unix.Open", `import "golang.org/x/sys/unix"; var _, _ = unix.Open("x", 0, 0)`, true},
		{"windows", `import "golang.org/x/sys/windows"; var _, _ = windows.Getenv("x")`, true},
		{"syscall/js", `import "syscall/js"; var _ = js.Global()`, true},
		{"zip.OpenReader", `import "archive/zip"; var _, _ = zip.OpenReader("x")`, true},
		{"template.ParseFiles", `import "text/template"; var _, _ = template.ParseFiles("x")`, true},
		{"elf.Open", `import "debug/elf"; var _, _ = elf.Open("x")`, true},
		{"excelize.OpenFile", `import "github.com/xuri/excelize/v2"; var _, _ = excelize.OpenFile("x")`, true},
		{"fmt.Println", `import "fmt"; func f() { fmt.Println("x") }`, true},
		{"println", `func f() { println("x") }`, true},
		{".SaveAs", `func f(w interface{ SaveAs(string) error }) { _ = w.SaveAs("x") }`, true},
		{"dot-import", `import . "os"; var _, _ = ReadFile("x")`, true},
		{"dot-import of a harmless package", `import . "strings"; var _ = ToUpper("x")`, true},
		{"cgo", "// #include <stdio.h>\nimport \"C\"\nfunc f() { C.puts(nil) }", true},
		{"go:linkname", "import _ \"unsafe\"\n//go:linkname readFile os.ReadFile\nfunc readFile(string) ([]byte, error)", true},

		{"fmt.Sprintf", `import "fmt"; var _ = fmt.Sprintf("x")`, false},
		{"filepath.Join", `import "path/filepath"; var _ = filepath.Join("a", "b")`, false},
		{"os.IsNotExist", `import "os"; var _ = os.IsNotExist(nil)`, false},
		{"net.ParseIP", `import "net"; var _ = net.ParseIP("1.1.1.1")`, false},
		{"tls.Config", `import "crypto/tls"; var _ tls.Config`, false},
		{"template.New", `import "text/template"; var _ = template.New("x")`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, err := hostAccessInSource("snippet.go", "package p\n"+c.src+"\n")
			if err != nil {
				t.Fatal(err)
			}
			if got := len(found) > 0; got != c.want {
				t.Errorf("found %v, want host access %v", found, c.want)
			}
		})
	}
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
