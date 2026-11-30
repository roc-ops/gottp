package gottp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// captureOutput runs fn and returns what it wrote to stdout and stderr.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	if runtime.GOOS == "js" {
		// No pipes in js/wasm: nothing is captured.
		fn()
		return "", ""
	}
	capture := func(f **os.File) (func() string, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		old := *f
		*f = w
		done := make(chan string)
		go func() {
			var b bytes.Buffer
			_, _ = io.Copy(&b, r)
			done <- b.String()
		}()
		return func() string {
			*f = old
			w.Close()
			return <-done
		}, nil
	}
	stopOut, err := capture(&os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	stopErr, err := capture(&os.Stderr)
	if err != nil {
		stopOut()
		t.Fatal(err)
	}
	defer func() {
		stdout, stderr = stopOut(), stopErr()
	}()
	fn()
	return
}

// udpListener listens on a local UDP port and returns the port and a
// function that reports whether a packet came within wait.
func udpListener(t *testing.T) (int, func(wait time.Duration) bool) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skipf("can't listen on UDP: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn.LocalAddr().(*net.UDPAddr).Port, func(wait time.Duration) bool {
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		buf := make([]byte, 2048)
		n, _, err := conn.ReadFrom(buf)
		return err == nil && n > 0
	}
}

// sandboxCase is a template with one side effect: what Sandbox must
// refuse.
type sandboxCase struct {
	name string
	// files are written under the working directory (a new temporary
	// directory) before the template compiles.
	files map[string]string
	// env is set before the template compiles; "$DIR" is the working
	// directory.
	env map[string]string
	// template is the template text; "$PORT" is a local UDP port that
	// listens.
	template string
	// want is in the refusal.
	want string
	// effect reports, after a parse, whether the side effect happened:
	// the parse's result (as JSON), what it printed, and whether a UDP
	// packet came.
	effect func(t *testing.T, result, stdout, stderr string, packet func(time.Duration) bool) bool
}

// resultHas is an effect that shows as text in the parse's result.
func resultHas(text string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(_ *testing.T, result, _, _ string, _ func(time.Duration) bool) bool {
		return strings.Contains(result, text)
	}
}

// printed is an effect that shows as text on stdout.
func printed(text string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(_ *testing.T, _, stdout, _ string, _ func(time.Duration) bool) bool {
		return strings.Contains(stdout, text)
	}
}

// fileExists is an effect that writes the file path.
func fileExists(path string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(*testing.T, string, string, string, func(time.Duration) bool) bool {
		_, err := os.Stat(path)
		return err == nil
	}
}

var sandboxCases = []sandboxCase{
	{
		name:     "extend",
		files:    map[string]string{"base.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		template: `<extend template="base.ttp"/>`,
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend from TTP_TEMPLATES_DIR",
		files:    map[string]string{"tpl/inner.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		env:      map[string]string{"TTP_TEMPLATES_DIR": "$DIR/tpl"},
		template: `<extend template="inner.ttp"/>`,
		want:     `<extend template="inner.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend inside a group",
		files:    map[string]string{"base.ttp": "<group name=\"in\">\nkey {{ k }}\n</group>"},
		template: "<group name=\"g\">\n<extend template=\"base.ttp\"/>\n</group>",
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend in a child template",
		files:    map[string]string{"base.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		template: "<template>\n<template name=\"c\">\n<extend template=\"base.ttp\"/>\n</template>\n</template>",
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "vars include",
		files:    map[string]string{"v.txt": "leak = \"from-file\""},
		template: "<vars include=\"v.txt\"/>\n<group name=\"g\">\nkey {{ s }}\n {{ k | set(leak) }}\n</group>",
		want:     `<vars include="v.txt"> reads files`,
		effect:   resultHas("from-file"),
	},
	{
		name:     "vars include directory",
		files:    map[string]string{"vdir/a.txt": "leak = \"from-dir\""},
		template: "<vars include=\"vdir\"/>\n<group name=\"g\">\nkey {{ s }}\n {{ k | set(leak) }}\n</group>",
		want:     `<vars include="vdir"> reads files`,
		effect:   resultHas("from-dir"),
	},
	{
		name:     "lookup include",
		files:    map[string]string{"l.ini": "[secret]\nv = from-lookup\n"},
		template: "<lookup name=\"l\" load=\"ini\" include=\"l.ini\"/>\n<group name=\"g\">\nkey {{ k | lookup(\"l\", add_field=\"x\") }}\n</group>",
		want:     `<lookup include="l.ini"> reads files`,
		effect:   resultHas("from-lookup"),
	},
	{
		name:     "output include",
		files:    map[string]string{"o.yaml": "format: yaml\n"},
		template: "<output load=\"yaml\" include=\"o.yaml\"/>\n<group name=\"g\">\nkey {{ k }}\n</group>",
		want:     `<output include="o.yaml"> reads files`,
		effect:   resultHas("k: secret"),
	},
	{
		name:     "input url file",
		files:    map[string]string{"data.txt": "key from-input\n"},
		template: "<input name=\"in\" load=\"python\">\nurl = \"data.txt\"\n</input>\n<group name=\"g\" input=\"in\">\nkey {{ k }}\n</group>",
		want:     `<input name="in" url="data.txt"> reads files`,
		effect:   resultHas("from-input"),
	},
	{
		name:     "input url directory",
		files:    map[string]string{"d/data.txt": "key from-dir-input\n"},
		template: "<input name=\"in\" load=\"python\">\nurl = \"d\"\n</input>\n<group name=\"g\" input=\"in\">\nkey {{ k }}\n</group>",
		want:     `<input name="in" url="d"> reads files`,
		effect:   resultHas("from-dir-input"),
	},
	{
		name:     "validate_yangson output function",
		files:    map[string]string{"y/m.yang": "module m { namespace \"urn:m\"; prefix m; container g { leaf k { type string; } } }"},
		template: "<group name=\"m:g\">\nkey {{ k }}\n</group>\n<output validate_yangson=\"'y'\"/>",
		want:     `output function validate_yangson reads YANG module files`,
		effect:   resultHas(`"valid":{"0":true}`),
	},
	{
		name:     "returner file",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"file\" url=\"out/\" filename=\"x.txt\"/>",
		want:     `returner="file" writes a file`,
		effect:   fileExists("out/x.txt"),
	},
	{
		name:     "returner syslog",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"syslog\" load=\"python\">\nservers = \"127.0.0.1\"\nport = $PORT\ninterval = 0\n</output>",
		want:     `returner="syslog" sends UDP packets`,
		effect: func(_ *testing.T, _, _, _ string, packet func(time.Duration) bool) bool {
			return packet(2 * time.Second)
		},
	},
	{
		name:     "returner terminal",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"terminal\"/>",
		want:     `returner="terminal" prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "returner terminal among others",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"self, terminal\"/>",
		want:     `returner="terminal" prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function",
		template: "<group name=\"g\">\nkey {{ k | print }}\n</group>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function through chain",
		template: "<vars>\nc = \"print\"\n</vars>\n<group name=\"g\">\nkey {{ k | chain(\"c\") }}\n</group>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function in a child template",
		template: "<template>\n<template name=\"c\">\n<group name=\"g\">\nkey {{ k | print }}\n</group>\n</template>\n</template>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "test input function",
		template: "<input name=\"Default_Input\" functions=\"test\"/>\n<group name=\"g\">\nkey {{ k }}\n</group>",
		want:     `input function test prints to stdout`,
		effect:   printed("Running input test function"),
	},
	{
		name:     "dns match function",
		template: "<group name=\"g\">\nkey {{ k | dns }}\n</group>",
		want:     `match function dns makes DNS queries`,
	},
	{
		name:     "rdns match function",
		template: "<group name=\"g\">\nkey {{ k | rdns }}\n</group>",
		want:     `match function rdns makes DNS queries`,
	},
}

// setUpSandboxCase makes a new working directory with the case's files
// and environment, and returns the template text and the UDP check.
func setUpSandboxCase(t *testing.T, c sandboxCase) (string, func(time.Duration) bool) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for name, text := range c.files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range c.env {
		t.Setenv(k, strings.ReplaceAll(v, "$DIR", dir))
	}
	tpl := c.template
	packet := func(time.Duration) bool { return false }
	if strings.Contains(tpl, "$PORT") {
		var port int
		port, packet = udpListener(t)
		tpl = strings.ReplaceAll(tpl, "$PORT", fmt.Sprint(port))
	}
	return tpl, packet
}

// TestSandboxRefusesSideEffects: with CompileOptions.Sandbox every side
// effect a template can cause fails the compile, with an error that
// matches ErrSandbox and names the tag, and doesn't happen; without it
// the template does what Python TTP does.
func TestSandboxRefusesSideEffects(t *testing.T) {
	for _, c := range sandboxCases {
		t.Run(c.name+"/off", func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if c.name == "python macro" {
				// gottp doesn't run Python macros (#104); what matters
				// is that nothing refused the template.
				if errors.Is(err, ErrSandbox) {
					t.Fatalf("CompileTemplate() = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.effect == nil {
				return
			}
			var res interface{}
			stdout, stderr := captureOutput(t, func() {
				res, err = ct.Parse(Inputs{"Default_Input": "key secret\n"}, nil, nil)
			})
			if err != nil {
				t.Fatal(err)
			}
			result := fmt.Sprint(mustJSON(t, res))
			if !c.effect(t, result, stdout, stderr, packet) {
				t.Errorf("side effect didn't happen: result %s, stdout %q", result, stdout)
			}
		})
		t.Run(c.name+"/on", func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			var err error
			stdout, stderr := captureOutput(t, func() {
				_, err = CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: true})
			})
			if !errors.Is(err, ErrSandbox) {
				t.Fatalf("CompileTemplateWithOptions(Sandbox) = %v, want ErrSandbox", err)
			}
			if !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "Sandbox option") {
				t.Errorf("error = %q, want it to contain %q and name the option", err, c.want)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "from-") {
				t.Errorf("error = %q shows a file's text", err)
			}
			if c.effect != nil && c.effect(t, "", stdout, stderr, packet) {
				t.Errorf("side effect happened")
			}
		})
	}
}

// mustJSON is the JSON text of v, for searching.
func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := jsonMarshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSandboxGroupInputReadsNoFile: a group's input= names a file Python
// TTP reads; with Sandbox it names only an input the caller passes, as in
// the browser build.
func TestSandboxGroupInputReadsNoFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data.txt", []byte("key from-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const tpl = "<group name=\"g\" input=\"data.txt\">\nkey {{ k }}\n</group>"
	off, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := off.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, "from-file") {
		t.Fatalf("without Sandbox the file isn't read: %s", got)
	}

	on, err := CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err = on.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); strings.Contains(got, "from-file") {
		t.Fatalf("with Sandbox the file is read: %s", got)
	}
	res, err = on.Parse(Inputs{"data.txt": "key passed\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, "passed") || strings.Contains(got, "from-file") {
		t.Fatalf("with Sandbox, input passed under the name = %s", got)
	}
}

// TestSandboxStarlarkPrintIsQuiet: a Starlark macro's print writes to
// stderr; with Sandbox it prints nothing, at compile and at parse.
func TestSandboxStarlarkPrintIsQuiet(t *testing.T) {
	const tpl = "<macro>\nprint(\"loaded-macro\")\ndef m(data):\n    print(\"ran-macro\")\n    return data\n</macro>\n<group name=\"g\" macro=\"m\">\nkey {{ k }}\n</group>"
	for _, sandboxed := range []bool{false, true} {
		var err error
		_, stderr := captureOutput(t, func() {
			var ct *CompiledTemplate
			if ct, err = CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: sandboxed}); err == nil {
				_, err = ct.Parse(Inputs{"Default_Input": "key a\n"}, nil, nil)
			}
		})
		if err != nil {
			t.Fatalf("Sandbox %v: %v", sandboxed, err)
		}
		printedAny := strings.Contains(stderr, "loaded-macro") || strings.Contains(stderr, "ran-macro")
		if sandboxed == printedAny {
			t.Errorf("Sandbox %v: stderr = %q", sandboxed, stderr)
		}
	}
}

// TestSandboxAllowsCustomFunctions: a custom function is the caller's, so
// Sandbox allows it even under a refused built-in's name.
func TestSandboxAllowsCustomFunctions(t *testing.T) {
	fns := &Functions{Match: map[string]MatchFunc{
		"print": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) {
			return fmt.Sprint(v, "!"), nil
		},
	}}
	ct, err := CompileTemplateWithOptions("<group name=\"g\">\nkey {{ k | print }}\n</group>", &CompileOptions{Sandbox: true, Functions: fns})
	if err != nil {
		t.Fatal(err)
	}
	var res interface{}
	stdout, _ := captureOutput(t, func() {
		res, err = ct.Parse(Inputs{"Default_Input": "key a\n"}, nil, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, `"a!"`) || stdout != "" {
		t.Errorf("result = %s, stdout = %q", got, stdout)
	}
}

// TestSandboxDefaultIsTTP: nil options, and options without Sandbox,
// compile as CompileTemplate does.
func TestSandboxDefaultIsTTP(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("base.ttp", []byte("<group name=\"g\">\nkey {{ k }}\n</group>"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []*CompileOptions{nil, {}, {Functions: &Functions{}}} {
		if _, err := CompileTemplateWithOptions(`<extend template="base.ttp"/>`, opts); err != nil {
			t.Errorf("CompileTemplateWithOptions(%+v) = %v", opts, err)
		}
	}
}

// TestSandboxSaveLoad: the option is saved with the template;
// LoadCompiledTemplateWithOptions with Sandbox checks loaded bytes as the
// compile checks text; and a parse of a template marked sandboxed refuses
// the side effects it meets, however it was made.
func TestSandboxSaveLoad(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data.txt", []byte("key from-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const groupInput = "<group name=\"g\" input=\"data.txt\">\nkey {{ k }}\n</group>"
	sandboxed, err := CompileTemplateWithOptions(groupInput, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
		data, err := SaveCompiledTemplateToBytes(sandboxed, f)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		res, err := loaded.Parse(nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); strings.Contains(got, "from-file") {
			t.Errorf("%s: the loaded template lost Sandbox and read the file: %s", f, got)
		}
	}

	// A template without the option, saved, doesn't say Sandbox.
	plain, err := CompileTemplate(groupInput)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(plain, "json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Sandbox") {
		t.Errorf("a template compiled without Sandbox saves it: %s", data)
	}
	// Loaded with Sandbox, it is sandboxed whatever the bytes say.
	loaded, err := LoadCompiledTemplateWithOptions(data, FormatJSON, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := loaded.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); strings.Contains(got, "from-file") {
		t.Errorf("loaded with Sandbox, the template read the file: %s", got)
	}

	// Each case whose side effect shows in the compiled template fails to
	// load with Sandbox, and loads without.
	for _, c := range sandboxCases {
		if c.name == "python macro" || strings.Contains(c.template, "extend") || strings.Contains(c.template, "include") {
			// <extend> and include= files are read in at compile; a
			// python macro is no side effect, as gottp doesn't run it
			// (#104).
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, _ := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := LoadCompiledTemplateWithOptions(data, FormatJSON, nil); err != nil {
				t.Errorf("LoadCompiledTemplateWithOptions(nil) = %v", err)
			}
			_, err = LoadCompiledTemplateWithOptions(data, FormatJSON, &CompileOptions{Sandbox: true})
			if !errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("LoadCompiledTemplateWithOptions(Sandbox) = %v, want ErrSandbox naming %q", err, c.want)
			}
		})
	}
}

// TestSandboxParseRefusesMarkedTemplate: bytes that say Sandbox but hold
// a side effect (made by hand) fail at the parse, which prints, writes and
// reads nothing.
func TestSandboxParseRefusesMarkedTemplate(t *testing.T) {
	for _, c := range sandboxCases {
		switch c.name {
		case "python macro", "dns match function", "rdns match function":
			continue
		}
		if strings.Contains(c.template, "extend") || strings.Contains(c.template, "include") {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			marked := markSandboxed(t, data)
			loaded, err := LoadCompiledTemplateFromBytes(marked, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			var res interface{}
			stdout, stderr := captureOutput(t, func() {
				res, err = loaded.Parse(Inputs{"Default_Input": "key secret\n"}, nil, nil)
			})
			if !errors.Is(err, ErrSandbox) {
				t.Errorf("Parse = %v, %v; want ErrSandbox", res, err)
			}
			if c.effect(t, mustJSON(t, res), stdout, stderr, packet) {
				t.Errorf("side effect happened")
			}
		})
	}
}

// markSandboxed sets Sandbox in a template saved as JSON, and in its child
// templates.
func markSandboxed(t *testing.T, data []byte) []byte {
	t.Helper()
	var m map[string]interface{}
	if err := jsonUnmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	var mark func(m map[string]interface{})
	mark = func(m map[string]interface{}) {
		m["Sandbox"] = true
		if children, ok := m["Templates"].([]interface{}); ok {
			for _, c := range children {
				if cm, ok := c.(map[string]interface{}); ok {
					mark(cm)
				}
			}
		}
		if own, ok := m["Own"].(map[string]interface{}); ok {
			mark(own)
		}
	}
	mark(m)
	out, err := jsonMarshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSandboxPythonParser: ParserOptions.Sandbox makes AddTemplate read
// its argument only as template text, never as a file or directory, and
// refuses a template's side effects as CompileOptions.Sandbox does.
func TestSandboxPythonParser(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("dir", 0o755); err != nil {
		t.Fatal(err)
	}
	const fileTpl = "<group name=\"g\">\nkey {{ k }}\n</group>"
	for _, f := range []string{"t.ttp", "dir/a.ttp"} {
		if err := os.WriteFile(f, []byte(fileTpl), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	parse := func(p *PythonParser) string {
		t.Helper()
		p.AddInput("key secret\n", "")
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		return mustJSON(t, p.Result())
	}
	for _, path := range []string{"t.ttp", "dir"} {
		off := NewParser()
		if err := off.AddTemplate(path); err != nil {
			t.Fatal(err)
		}
		if got := parse(off); !strings.Contains(got, "secret") {
			t.Errorf("AddTemplate(%q) without Sandbox didn't read it: %s", path, got)
		}
		on := NewParserWithOptions(&ParserOptions{Sandbox: true})
		// As template text, the path is a template without groups.
		_ = on.AddTemplate(path)
		if got := parse(on); strings.Contains(got, "secret") {
			t.Errorf("AddTemplate(%q) with Sandbox read it: %s", path, got)
		}
	}
	// What looks like a path fails, whether a file is there or not, so
	// the error says nothing about which files exist; other text is a
	// template.
	for _, c := range []struct {
		arg      string
		wantFail bool
	}{
		{"t.ttp", true}, {"missing.ttp", true}, {"dir/a.ttp", true}, {"dir/missing", true},
		{`C:\t\x`, true}, {"notes.TXT", true}, {"ttp://misc/x.txt", true}, {"  t.ttp\n", true},
		{"dir", false}, {"key {{ k }}", false}, {"<group>a/b {{ x }}</group>", false}, {"a/b\nkey {{ k }}", false},
	} {
		err := NewParserWithOptions(&ParserOptions{Sandbox: true}).AddTemplate(c.arg)
		if c.wantFail && (!errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), "template's text")) {
			t.Errorf("AddTemplate(%q) with Sandbox = %v, want ErrSandbox asking for the text", c.arg, err)
		}
		if !c.wantFail && err != nil {
			t.Errorf("AddTemplate(%q) with Sandbox = %v, want nil", c.arg, err)
		}
	}
	for _, c := range sandboxCases {
		if c.name == "python macro" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, _ := setUpSandboxCase(t, c)
			err := NewParserWithOptions(&ParserOptions{Sandbox: true}).AddTemplate(tpl)
			if !errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("AddTemplate = %v, want ErrSandbox naming %q", err, c.want)
			}
			if err := NewParserWithOptions(nil).AddTemplate(tpl); err != nil {
				t.Errorf("AddTemplate without Sandbox = %v", err)
			}
		})
	}
}

func jsonMarshal(v interface{}) ([]byte, error)   { return json.Marshal(v) }
func jsonUnmarshal(b []byte, v interface{}) error { return json.Unmarshal(b, v) }

// TestSandboxRootFlagCoversChildTemplates: bytes that mark only the root
// template Sandbox (made by hand) sandbox its child templates too, in each
// format: a child's print and <input url> fail the parse, and nothing is
// printed or read.
func TestSandboxRootFlagCoversChildTemplates(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "s.txt")
	if err := os.WriteFile(secret, []byte("from-file line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tpl := `<template><group name="g">interface {{ x | print }}</group></template>` +
		`<template><input name="i" url="` + filepath.ToSlash(secret) + `"/><group name="h">{{ y }} line</group></template>`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if len(ct.compiled.Templates) != 2 {
		t.Fatalf("want 2 child templates, got %d", len(ct.compiled.Templates))
	}
	// Mark the root only, as tampered bytes may.
	ct.compiled.Sandbox = true
	defer func() { ct.compiled.Sandbox = false }()

	check := func(t *testing.T, loaded *CompiledTemplate) {
		t.Helper()
		var res interface{}
		stdout, stderr := captureOutput(t, func() {
			res, err = loaded.Parse(Inputs{"Default_Input": "interface secret\n"}, nil, nil)
		})
		if !errors.Is(err, ErrSandbox) {
			t.Errorf("Parse = %s, %v; want ErrSandbox", mustJSON(t, res), err)
		}
		if strings.Contains(stdout+stderr, "secret") {
			t.Errorf("a child template printed: stdout %q stderr %q", stdout, stderr)
		}
		if got := mustJSON(t, res); strings.Contains(got, "from-file") {
			t.Errorf("a child template read the file: %s", got)
		}
	}
	for _, f := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
		t.Run(string(f), func(t *testing.T) {
			data, err := SaveCompiledTemplateToBytes(ct, f)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadCompiledTemplateFromBytes(data, f)
			if err != nil {
				t.Fatal(err)
			}
			for i, c := range loaded.compiled.Templates {
				if !c.Sandbox {
					t.Errorf("child template %d isn't marked Sandbox after load", i)
				}
			}
			check(t, loaded)
		})
	}

	// The reviewer's PoC: JSON saved without the option, "Sandbox":true
	// added to the root only, loaded with LoadCompiledTemplate.
	ct.compiled.Sandbox = false
	data, err := SaveCompiledTemplate(ct, "json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := jsonUnmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m["Sandbox"] = true
	marked, err := jsonMarshal(m)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadCompiledTemplate(marked, "json")
	if err != nil {
		t.Fatal(err)
	}
	check(t, loaded)

	// Defence in depth: a root marked after load (not through SetSandbox)
	// still sandboxes its children's runtimes.
	plain, err := LoadCompiledTemplate(data, "json")
	if err != nil {
		t.Fatal(err)
	}
	plain.compiled.Sandbox = true
	check(t, plain)
}
