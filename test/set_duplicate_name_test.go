package test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/smhook"
)

// duplicateSetTemplates are lines with text where a name's last use has
// set() and an earlier use captures (#588): Python TTP rejects every match
// of the line (test/comparison TestDuplicateNameSetOnTextLine).
var duplicateSetTemplates = map[string]string{
	"start line":  "<group name=\"routes*\">\n{{ proto }} {{ prefix | PREFIX }} via {{ nh }}, {{ age }}, {{ nh | set(\"z\") }}\n  tag {{ tag }}\n</group>",
	"second line": "<group name=\"routes*\">\n{{ proto }} {{ prefix | PREFIX }}\n  via {{ nh }}, {{ age }}, {{ nh | set(\"z\") }}\n  tag {{ tag }}\n</group>",
	"chain":       "<vars>\nc = \"set('z')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"routes*\">\n{{ proto }} {{ prefix | PREFIX }}\n  via {{ nh }}, {{ age }}, {{ nh | chain(\"d\") }}\n  tag {{ tag }}\n</group>",
}

const duplicateSetInput = "O 203.0.113.0/24 via 198.51.100.1, 00:01:02,\n  tag 7\n" +
	"O 198.51.100.0/24\n  via 192.0.2.2, 00:01:03,\n  tag 8\n"

// The line's matches are rejected in the source map and in ParseStream too,
// and the compile warns that it never matches.
func TestDuplicateSetLineSourceMapAndStream(t *testing.T) {
	for name, tmpl := range duplicateSetTemplates {
		t.Run(name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			var rejects []int
			for i, p := range smhook.Compiled(ct).Groups[0].Patterns {
				if p.SetRejects {
					rejects = append(rejects, i)
				}
			}
			if len(rejects) != 1 {
				t.Fatalf("SetRejects lines %v, want one", rejects)
			}
			warned := false
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, `line never matches: "nh" is used twice`) {
					warned = true
				}
				if strings.Contains(w, "not portable") {
					t.Errorf("warning %q", w)
				}
			}
			if !warned {
				t.Errorf("no never-matches warning in %q", ct.GetWarnings())
			}
			sm, err := smhook.Parse(ct, map[string]string{"Default_Input": duplicateSetInput}, nil)
			if err != nil {
				t.Fatal(err)
			}
			for i, lm := range sm.Inputs["Default_Input"].Lines {
				if lm == nil {
					continue
				}
				for _, m := range lm.Matches {
					if d := sm.Detail[m]; d != nil && m.PatternIndex == rejects[0] && d.Group == smhook.Compiled(ct).Groups[0] {
						t.Errorf("line %d matched %q", i, d.Group.Patterns[m.PatternIndex].Original)
					}
				}
			}
			want, err := ct.Parse(gottp.Inputs{"Default_Input": duplicateSetInput}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []interface{}
			err = ct.ParseStream(gottp.Inputs{"Default_Input": duplicateSetInput}, nil, nil, func(r map[string]interface{}, _ [2]int, _ string) error {
				got = append(got, r)
				return nil
			})
			if errors.Is(err, gottp.ErrTemplateNotStreamable) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			records, _ := want.([]interface{})[0].(map[string]interface{})["routes"].([]interface{})
			if len(records) != len(got) || (len(got) > 0 && !reflect.DeepEqual(records, got)) {
				t.Errorf("ParseStream records %v, Parse %v", got, records)
			}
		})
	}
}

// A chain() that brings itself in again fails the compile, as Python TTP
// fails to load the template with RecursionError (#588).
func TestNestedChainCycle(t *testing.T) {
	for name, vars := range map[string]string{
		"self":     "c = \"chain('c')\"",
		"two":      "c = \"chain('d')\"\nd = \"chain('c')\"",
		"via list": "c = [\"upper\", \"chain('d')\"]\nd = \"chain('c')\"",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := gottp.CompileTemplate("<vars>\n" + vars + "\n</vars>\n<group name=\"g\">\nx {{ x | chain(\"c\") }}\n</group>\n")
			if err == nil || !strings.Contains(err.Error(), "RecursionError") || !strings.Contains(err.Error(), `brings in variable "c" again`) {
				t.Fatalf("CompileTemplate error %v, want a chain cycle", err)
			}
		})
	}
	// Two chain()s naming one variable are no cycle.
	ct, err := gottp.CompileTemplate("<vars>\nc = \"upper\"\nd = [\"chain('c')\", \"chain('c')\"]\n</vars>\n<group name=\"g\">\nx {{ x | chain(\"d\") }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ct.Parse(gottp.Inputs{"Default_Input": "x a\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r, []interface{}{map[string]interface{}{"g": map[string]interface{}{"x": "A"}}}) {
		t.Errorf("Parse = %v", r)
	}
}
