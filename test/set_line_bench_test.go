package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// BenchmarkSetLines parses interfaces whose lines are mostly lines of text
// and set() variables, which check the data line's text for every match
// (#291).
func BenchmarkSetLines(b *testing.B) {
	tmpl := `<group name="interfaces">
interface {{ name }}
 description {{ desc | ORPHRASE }}
 shutdown {{ disabled | set(True) }}
 mtu 9000 {{ jumbo | set(True) }}
 spanning-tree portfast {{ portfast | set(True) }}
 switchport mode access {{ access | set(True) }}
 switchport mode trunk {{ trunk | set(True) }}
 no ip address {{ noip | set(True) }}
</group>`
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&sb, "interface Gi0/%d\n description port %d\n shutdown\n mtu 9000\n spanning-tree portfast\n switchport mode access\n switchport mode trunk\n no ip address\n", i, i)
	}
	data := sb.String()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}
