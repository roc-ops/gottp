package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// contains_re and the other functions that only test for a match accept a
// repeated group that tries an empty match first (#337): which match the
// engine picks changes spans, not whether there is one.
func TestMatchOnlyFunctionsAcceptEmptyFirstLoops(t *testing.T) {
	for _, fn := range []string{"contains_re", "exclude_re", "startswith_re", "endswith_re", "notstartswith_re", "notendswith_re"} {
		if _, err := gottp.CompileTemplate("<group name=\"b\">\nv {{ d | " + fn + "(\"(?:\\S*?\\s*)*\") }}\n</group>\n"); err != nil {
			t.Errorf("%s: %v", fn, err)
		}
	}
	if _, err := gottp.CompileTemplate("<group name=\"b\">\nv {{ d | resub(\"(?:|a)+\", \"x\") }}\n</group>\n"); err == nil {
		t.Error("resub with (?:|a)+ compiled, want the #337 error")
	}
}
