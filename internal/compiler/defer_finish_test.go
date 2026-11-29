package compiler

import (
	"testing"

	"github.com/roc-ops/gottp/internal/parser"
)

// FinishAfterAllMatched holds every group's matches until the last group of
// an input matched only when finishing a group earlier could change the
// output (#221 review).
func TestFinishAfterAllMatched(t *testing.T) {
	for _, tc := range []struct {
		name, tpl string
		custom    bool
		want      bool
	}{
		{"no writer", "<group name=\"a\">\ni {{ n }}\n {{ x | set(\"n\") }}\n</group>\n<group name=\"b.{{ n }}\">\nj {{ j }}\n</group>", false, false},
		{"unread count", "<group name=\"a\">\ni {{ n | count(var=\"c\") }}\n</group>\n<group name=\"b\">\nj {{ j }}\n</group>", false, false},
		{"unread match record", "<group name=\"a\">\ni {{ n | record(\"r\") }}\n</group>\n<group name=\"b\">\nj {{ j }}\n</group>", false, false},
		{"count read by a default", "<group name=\"a\">\ni {{ n }}\n {{ x | set(\"c\") }}\n</group>\n<group name=\"b\">\nj {{ j | count(globvar=\"c\") }}\n</group>", false, true},
		{"match record read by a path", "<group name=\"b.{{ r }}\">\nj {{ j }}\n</group>\n<group name=\"a\">\ni {{ n | record(\"r\") }}\n</group>", false, true},
		{"group record read by a path", "<group name=\"b.{{ n }}\">\nj {{ j }}\n</group>\n<group name=\"a\" record=\"n\">\ni {{ n }}\n</group>", false, true},
		{"count read by equal=", "<group name=\"a\">\ni {{ n | count(globvar=\"c\") }}\n</group>\n<group name=\"b\" equal=\"j, c\">\nj {{ j }}\n</group>", false, true},
		{"count read by a chain variable", "<vars>ch=\"equal('j', 'c')\"</vars>\n<group name=\"b\" chain=\"ch\">\nj {{ j }}\n</group>\n<group name=\"a\">\ni {{ n | count(var=\"c\") }}\n</group>", false, true},
		{"record in functions= read by a default", "<group name=\"a\" functions=\"record('n', 'm')\">\ni {{ n }}\n</group>\n<group name=\"b\">\nj {{ j }}\n {{ x | set(\"m\") }}\n</group>", false, true},
		{"group record read by a match function", "<group name=\"a\" record=\"n\">\ni {{ n }}\n</group>\n<group name=\"b\">\nj {{ j | equal(\"n\") }}\n</group>", false, true},
		{"vars name with a writer", "<vars name=\"info\">x=1</vars>\n<group name=\"a\">\ni {{ n | count(var=\"c\") }}\n</group>", false, true},
		{"vars name without a writer", "<vars name=\"info\">x=1</vars>\n<group name=\"a\">\ni {{ n }}\n</group>", false, false},
		{"custom group functions with a writer", "<group name=\"a\">\ni {{ n | count(var=\"c\") }}\n</group>", true, true},
		{"custom group functions without a writer", "<group name=\"a\">\ni {{ n }}\n</group>", true, false},
		{"match record read by a default()", "<group name=\"a\">\na {{ x }}\nq {{ w | default(\"v\") }}\n</group>\n<group name=\"b\">\nb {{ y | record(\"v\") }}\n</group>", false, true},
		{"count read by a default()", "<group name=\"a\">\na {{ x }}\nq {{ w | default(\"v\") }}\n</group>\n<group name=\"b\">\nb {{ y | count(var=\"v\") }}\n</group>", false, true},
		{"nested reader", "<group name=\"a\">\ni {{ n | count(var=\"c\") }}\n<group name=\"k\">\n k {{ k }}\n {{ x | set(\"c\") }}\n</group>\n</group>", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := parser.ParseTemplate(tc.tpl)
			if err != nil {
				t.Fatal(err)
			}
			ct, err := NewCompiler().CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			if got := FinishAfterAllMatched(ct, tc.custom); got != tc.want {
				t.Fatalf("FinishAfterAllMatched = %v, want %v", got, tc.want)
			}
		})
	}
}
