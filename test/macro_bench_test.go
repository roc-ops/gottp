package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// BenchmarkParseNamedEscapeMacro is a Parse of a compiled template whose
// macro block has a \N{name} escape at the end of Unicode's name table.
func BenchmarkParseNamedEscapeMacro(b *testing.B) {
	ct, err := gottp.CompileTemplate(`<macro>
SEP = "\N{TAG LATIN SMALL LETTER Z}"
def f(data):
    return data + SEP
</macro>
<group name="g">
v {{ v | macro("f") }}
</group>`)
	if err != nil {
		b.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": "v 1\n"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(inputs, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}
