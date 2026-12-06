package cli_test

import (
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// #507 round 2: a schema line "password: <value>" or "password:<value>"
// isn't a YANG extension statement (its prefix isn't declared), so gottp
// guard and a read_parser reply find the value; a declared extension is
// still syntax.
func TestGuardSchemaColonWordIsPlainText(t *testing.T) {
	const head = "module example-os-1-2-3-a-show-interfaces-brief {\n  yang-version 1.1;\n  namespace \"urn:example:sib\";\n  prefix sib;\n  import example-ext { prefix ext; }\n"
	for _, line := range []string{"  password: hunter2Secret\n", "  password:hunter2Secret\n", "  password: hunter2Secret;\n"} {
		root := testLibrary(t)
		writeTree(t, root, map[string]string{tInterfaces + "/schema.yang": head + line + "}\n"})
		r := runNoWrite(t, root, "guard")
		if r.code != 3 || !strings.Contains(r.stdout, "BLOCK example-os/commands/show-interfaces-brief/schema/1.yang:6:") || !strings.Contains(r.stdout, "secret") {
			t.Errorf("%q: guard exit %d:\n%s", line, r.code, r.stdout)
		}
		if strings.Contains(r.stdout+r.stderr, "hunter2Secret") {
			t.Errorf("%q: the value is echoed:\n%s", line, r.stdout)
		}
		cs := connect(t, cli.MCPConfig{Library: root})
		rp := call(t, cs, "read_parser", map[string]any{"parser": tInterfaces})
		if !rp.isError || !strings.HasPrefix(rp.text, mcpserver.GuardBlockMessage) || strings.Contains(rp.text, "hunter2Secret") {
			t.Errorf("%q: read_parser not blocked:\n%s", line, rp.text)
		}
	}
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tInterfaces + "/schema.yang": head + "  ext:secret-hint password;\n  sib:key-name key;\n}\n"})
	if r := runNoWrite(t, root, "guard"); r.code != 0 {
		t.Errorf("declared extensions blocked: %+v", r)
	}
	rp := call(t, connect(t, cli.MCPConfig{Library: root}), "read_parser", map[string]any{"parser": tInterfaces})
	if rp.isError {
		t.Errorf("read_parser of declared extensions blocked:\n%s", rp.text)
	}
}

// #507 round 2: a 1 MiB draft of default(...) placeholders in <doc> is
// checked in near-linear time.
func TestMCPInferSchemaManyDefaultsQuick(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	unit := `{{ x | default("a") }} `
	line := strings.Repeat(unit, 2000) + "\n"
	draft := func(size int) string {
		return goodTmpl + "<doc>\n" + strings.Repeat(line, (size-len(goodTmpl)-20)/len(line)) + "</doc>\n"
	}
	infer := func(tmpl string) time.Duration {
		if len(tmpl) > 1<<20 {
			t.Fatalf("draft is %d bytes", len(tmpl))
		}
		start := time.Now()
		r := call(t, cs, "infer_schema", map[string]any{"parser": mcpParser, "template": tmpl})
		if strings.Contains(r.text, "1 MiB") {
			t.Errorf("the draft was refused for size:\n%s", r.text[:min(300, len(r.text))])
		}
		return time.Since(start)
	}
	quarter := infer(draft(1 << 18))
	whole := infer(draft(1 << 20))
	// A quadratic scan takes 16x a quarter of the draft.
	if whole > 9*quarter+time.Second*timeScale {
		t.Errorf("infer_schema of a 1 MiB draft of defaults took %s, of 256 KiB %s: not near-linear", whole, quarter)
	}
	if whole > 40*time.Second*timeScale {
		t.Errorf("infer_schema of a 1 MiB draft of defaults took %s", whole)
	}
}
