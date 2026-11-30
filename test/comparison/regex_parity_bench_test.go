package comparison

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// regexParityData is about 10 MB of interface blocks; with mixed, one
// description in 20 has non-ASCII text.
func regexParityData(mixed bool) string {
	var b strings.Builder
	for i := 0; b.Len() < 10<<20; i++ {
		fmt.Fprintf(&b, "interface GigabitEthernet0/%d\n", i)
		if mixed && i%20 == 3 {
			fmt.Fprintf(&b, " description Liaison été vers cœur-%d\n", i)
		} else {
			fmt.Fprintf(&b, " description Uplink to core-%d\n", i)
		}
		fmt.Fprintf(&b, " ip address 10.%d.%d.1 255.255.255.0\n", i%256, (i/256)%256)
		b.WriteString(" Shutdown\n")
	}
	return b.String()
}

const regexParityTemplate = `<group name="interfaces">
interface {{ interface | re("\\b\\S+\\b") }}
 description {{ description | re(".+") | resub("\\s+", "_", 0) | resuball("-", "x*") }}
 ip address {{ ip | re("\\d+\\.\\d+\\.\\d+\\.\\d+") }} {{ mask }}
 {{ state | re("(?i)shutdown") }}
</group>`

// BenchmarkRegexParityParse10MB parses 10 MB with a template using \b, (?i)
// and resub/resuball.
func BenchmarkRegexParityParse10MB(b *testing.B) {
	compiled, err := gottp.CompileTemplate(regexParityTemplate)
	if err != nil {
		b.Fatal(err)
	}
	for _, mixed := range []bool{false, true} {
		data := regexParityData(mixed)
		b.Run(fmt.Sprintf("mixed=%v", mixed), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for i := 0; i < b.N; i++ {
				if _, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
