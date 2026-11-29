package comparison

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// regexHeavyTemplate is a group of 200 lines, each with an inline re(), a
// built-in pattern and a match function taking a regex (#151 review).
func regexHeavyTemplate() string {
	var b strings.Builder
	b.WriteString("<group name=\"g\">\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "k%d {{ a%d | re(\"\\d+\\s\\w+[\\w.-]*\") }} {{ b%d | PHRASE }} {{ c%d | contains_re(\"\\S+\") }}\n", i, i, i, i)
	}
	b.WriteString("</group>")
	return b.String()
}

// BenchmarkCompileRegexHeavy measures compiling a template whose lines are
// all regex-heavy.
func BenchmarkCompileRegexHeavy(b *testing.B) {
	tmpl := regexHeavyTemplate()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := gottp.CompileTemplate(tmpl); err != nil {
			b.Fatal(err)
		}
	}
}
