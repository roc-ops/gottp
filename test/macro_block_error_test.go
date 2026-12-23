package test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestMacroBlockTopLevelFailure: a <macro language="js"> block whose
// top-level code fails (a limit, a thrown error, or its 2 s) fails every
// parse, naming the block and the cause, with or without Sandbox. The
// group that names the block's macro doesn't parse without it
// (PR #997 round 7 M2).
func TestMacroBlockTopLevelFailure(t *testing.T) {
	const fn = "\nfunction m(data) { data.j = \"ran\"; return data; }\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	for _, tc := range []struct {
		name  string
		top   string
		want  string
		limit bool // matches ErrMacroLimit, as at a macro call
	}{
		{"regexp nest", `var r = new RegExp("(".repeat(300000) + "a" + ")".repeat(300000));`, "JSRegexpNest", true},
		{"flat cycle", `var a = []; a.push(a); var f = a.flat(Infinity);`, "arrays flattened 1000 deep", false},
		{"throw", `throw new SyntaxError("bad block");`, "SyntaxError: bad block", false},
		{"bad regexp", `var r = new RegExp("(");`, "SyntaxError", false},
		{"timeout", `while (true) {}`, "did not finish: it ran for 2s", false},
	} {
		for _, sandbox := range []bool{false, true} {
			name := tc.name
			if sandbox {
				name += " sandbox"
			}
			t.Run(name, func(t *testing.T) {
				ct := compileT(t, "<macro language=\"js\">\n"+tc.top+fn, &gottp.CompileOptions{Sandbox: sandbox})
				for _, run := range []struct {
					how string
					do  func() error
				}{
					{"Parse", func() error {
						_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
						return err
					}},
					{"ParseStream", func() error {
						return ct.ParseStream(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil, func(map[string]interface{}, [2]int, string) error { return nil })
					}},
				} {
					err := run.do()
					if err == nil {
						t.Fatalf("%s: parse succeeded", run.how)
					}
					msg := err.Error()
					if !strings.Contains(msg, `<macro language="js"> block 1`) || !strings.Contains(msg, tc.want) {
						t.Errorf("%s: error %q, want it to name the block and %q", run.how, msg, tc.want)
					}
					if tc.limit && !errors.Is(err, gottp.ErrMacroLimit) {
						t.Errorf("%s: error %v doesn't match ErrMacroLimit", run.how, err)
					}
				}
			})
		}
	}
}

// TestMacroBlockTopLevelOK: a block whose top-level code runs parses as
// before, its macro run.
func TestMacroBlockTopLevelOK(t *testing.T) {
	ct := compileT(t, "<macro language=\"js\">\nvar k = 1;\nfunction m(data) { data.j = \"ran\" + k; return data; }\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", nil)
	out, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(out); !strings.Contains(string(b), `"j":"ran1"`) {
		s := string(b)
		t.Errorf("got %s", s)
	}
}

// TestMacroFlatBoundary: flat of arrays nested 1,000 deep (inside the
// outer one) runs, with or without Sandbox; 1,001 fails the macro on
// the limit, never silently (PR #997 round 7).
func TestMacroFlatBoundary(t *testing.T) {
	for _, sandbox := range []bool{false, true} {
		for _, depth := range []string{"Infinity", "2000"} {
			for _, n := range []int{1000, 1001} {
				t.Run(fmt.Sprintf("sandbox %v depth %s %d", sandbox, depth, n), func(t *testing.T) {
					ct := compileT(t, jsMacro(fmt.Sprintf("var a = [7]; for (var i = 0; i < %d; i++) a = [a]; data.j = a.flat(%s).join();", n, depth))+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
					out, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
					if n == 1000 {
						if b, _ := json.Marshal(out); err != nil || !strings.Contains(string(b), `"j":"7"`) {
							t.Fatalf("got %s, %v", b, err)
						}
						return
					}
					if err == nil || !strings.Contains(err.Error(), "arrays flattened 1000 deep") {
						t.Fatalf("got %v, want the flat limit", err)
					}
				})
			}
		}
	}
}
