package compiler_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

func TestMatchChainTemplateVariableWarning(t *testing.T) {
	for _, tc := range []struct {
		name, vars string
		want       bool
	}{
		{"missing", "", true},
		{"defined", "<vars>pipeline = ['to_int']</vars>\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.vars + `<group name="sample">
value {{ number | chain("pipeline") }}
</group>`)
			if err != nil {
				t.Fatal(err)
			}
			var n int
			for _, warning := range ct.GetWarnings() {
				if strings.Contains(warning, `group "sample", match variable "number"`) &&
					strings.Contains(warning, `chain("pipeline")`) && strings.Contains(warning, "parse time") {
					n++
				}
			}
			if (tc.want && n != 1) || (!tc.want && n != 0) {
				t.Fatalf("wanted warning: %v; got: %q", tc.want, ct.GetWarnings())
			}
		})
	}
}
