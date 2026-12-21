package test

import (
	"errors"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// jsEnginePanics are scripts that make goja panic with a Go value, not
// throw: it compiles [!-[a] for Go's regexp, then again for regexp2,
// which reads the class differently and rejects it, when a match starts
// past 0 (a global or sticky lastIndex, matchAll) or the string isn't
// ASCII (PR #997 round 8 M1). The panic ended the host process, with or
// without the Sandbox, even inside try.
var jsEnginePanics = []string{
	`var r = /[!-[a]/y; r.lastIndex = 1; r.exec("xa");`,
	`var r = /[!-[a]/g; r.lastIndex = 1; r.exec("xa");`,
	`var r = /[!-[a]/gu; r.lastIndex = 1; r.test("xa");`,
	`var r = /[!-[a]/ig; r.lastIndex = 1; r.exec("xa");`,
	`var r = new RegExp("[!-[a]", "y"); r.lastIndex = 1; r.exec("xa");`,
	`var r = /a/; r.compile("[!-[a]", "y"); r.lastIndex = 1; r.exec("xa");`,
	`try { var r = /[!-[a]/y; r.lastIndex = 1; r.exec("xa"); } catch (e) {}`,
	`"x\u00e9aa".match(/[!-[a]/g);`,
	`"x\u00e9aa".replace(/[!-[a]/g, "b");`,
	`"x\u00e9aa".replaceAll(/[!-[a]/g, "b");`,
	`"x\u00e9aa".split(/[!-[a]/);`,
	`Array.from("xaa".matchAll(/[!-[a]/g));`,
	`/[!-[a]/g[Symbol.replace]("x\u00e9aa", "b");`,
}

// TestMacroEnginePanicNoCrash: a macro whose call makes goja panic
// fails, naming the macro and the panic, with every limit combination,
// even if the script catches it; it doesn't end the process.
func TestMacroEnginePanicNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	for _, body := range jsEnginePanics {
		for _, l := range stackLimits {
			t.Run(l.name+" "+body, func(t *testing.T) {
				ct := compileT(t, jsMacro(body+` data.j = "ran";`)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				msg := err.Error()
				if !strings.Contains(msg, "macro function m") || !strings.Contains(msg, "the JavaScript engine, panicked") || !strings.Contains(msg, "Invalid regular expression (regexp2)") {
					t.Errorf("error %q, want it to name the macro and the panic", msg)
				}
				if !errors.Is(err, gottp.ErrMacroPanic) {
					t.Errorf("error %q isn't ErrMacroPanic", msg)
				}
			})
		}
	}
}

// TestMacroBlockEnginePanicNoCrash: a block whose top-level code makes
// goja panic fails each parse, naming the block and the panic, with
// the Sandbox and without.
func TestMacroBlockEnginePanicNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	for _, top := range jsEnginePanics {
		for _, sandbox := range []bool{false, true} {
			name := top
			if sandbox {
				name = "sandbox " + top
			}
			t.Run(name, func(t *testing.T) {
				ct := compileT(t, "<macro language=\"js\">\n"+top+"\nfunction m(data) { data.j = \"ran\"; return data; }\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				msg := err.Error()
				if !strings.Contains(msg, `<macro language="js"> block 1`) || !strings.Contains(msg, "the JavaScript engine, panicked") || !strings.Contains(msg, "Invalid regular expression (regexp2)") {
					t.Errorf("error %q, want it to name the block and the panic", msg)
				}
				if !errors.Is(err, gottp.ErrMacroPanic) {
					t.Errorf("error %q isn't ErrMacroPanic", msg)
				}
			})
		}
	}
}
