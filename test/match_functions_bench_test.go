package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// matchFunctionsInput is n interfaces of the lines the match-function
// benchmarks read.
func matchFunctionsInput(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "interface Gi0/%d\n description link %d to core\n ip address 10.%d.%d.1/24\n mtu %d\n vlan %d-%d\n!\n", i, i, (i/256)%256, i%256, 1500+i%100, i%10, i%10+5)
	}
	return b.String()
}

func benchmarkMatchFunctions(b *testing.B, tmpl string) {
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		b.Fatal(err)
	}
	data := matchFunctionsInput(20000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMatchFunctionsCommon runs the match functions production
// templates use most on string values (#326 kept their path).
func BenchmarkMatchFunctionsCommon(b *testing.B) {
	benchmarkMatchFunctions(b, `<vars>
skip = "Gi9"
</vars>
<group name="i">
interface {{ name | contains("Gi") | resub("Gi", "GigabitEthernet") | upper | exclude("skip") }}
 description {{ desc | ORPHRASE | append(" (x)") }}
 ip address {{ ip | to_cidr }}
 mtu {{ mtu | isdigit | greaterthan("1000") | to_int }}
 vlan {{ vl | unrange("-", ",") }}
</group>`)
}

// BenchmarkMatchFunctionsToIP runs to_ip and an ipaddress attribute
// (#324).
func BenchmarkMatchFunctionsToIP(b *testing.B) {
	benchmarkMatchFunctions(b, `<group name="i">
interface {{ name }}
 ip address {{ ip | to_ip | with_prefixlen }}
</group>`)
}
