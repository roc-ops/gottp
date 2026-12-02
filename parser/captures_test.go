package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// Captures maps each captured value to its line, column and variable path,
// through nested groups, and leaves out void groups and indicators.
func TestCaptures(t *testing.T) {
	p := &parser.Parser{Template: []byte(`<group void="">
Interface   Status {{ _start_ }}
</group>
<group name="interfaces*">
interface {{ name | re("Gi\\S+") }}
 description {{ description | ORPHRASE }}
 <group name="ipv4">
 ip address {{ ip | IP }} {{ mask | IP }}
 </group>
</group>
<group name="bgp.neighbors">
neighbor {{ peer | IP }} remote-as {{ peer_as | to_int }}
</group>
`)}
	text := "Interface   Status\ninterface Gi0/0\n description uplink to core\n ip address 192.0.2.1 255.255.255.0\nneighbor 198.51.100.7 remote-as 64500\n"
	caps, err := p.Captures([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range caps {
		got = append(got, fmt.Sprintf("%d:%d %s %s=%q", c.Line, c.Column, c.Variable, c.Name, c.Value))
	}
	want := []string{
		`2:11 interfaces.name name="Gi0/0"`,
		`3:14 interfaces.description description="uplink to core"`,
		`4:13 interfaces.ipv4.ip ip="192.0.2.1"`,
		`4:23 interfaces.ipv4.mask mask="255.255.255.0"`,
		`5:10 bgp.neighbors.peer peer="198.51.100.7"`,
		`5:33 bgp.neighbors.peer_as peer_as="64500"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("captures:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, err := (&parser.Parser{Template: []byte("<group>\n{{ a | re(\"(\") }}\n</group>\n")}).Captures([]byte("x\n")); err == nil {
		t.Fatal("a template that doesn't compile gives captures")
	}
}
