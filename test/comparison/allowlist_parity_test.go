package comparison

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/parser"
)

// allowlistParityCase is one template allowlist feature in use, compared
// between gottp and Python TTP.
type allowlistParityCase struct {
	template, data string
	// inputs, when set, are named inputs given in place of data, in
	// order (a multi-input parser's captures).
	inputs [][2]string
}

// allowlistParity holds a case for every feature of every template
// allowlist version, keyed as allowlistFeatures names them. Every feature
// but the yang group attribute and the column function (gottp extensions)
// must give Python TTP's output.
var allowlistParity = map[string]allowlistParityCase{
	"tag:template": {
		template: `<template>
<group name="interfaces">
interface {{ name }}
</group>
</template>`,
		data: "interface Gi0/1\ninterface Gi0/2\n",
	},
	"tag:group": {
		template: `<group name="vlans">
vlan {{ vlan_id | DIGIT }}
 name {{ name }}
</group>`,
		data: "vlan 10\n name users\nvlan 20\n name voice\n",
	},
	"attr:name": {
		template: `<group name="system.hostname">
hostname {{ hostname }}
</group>`,
		data: "hostname edge-1.example.net\n",
	},
	"attr:void=": {
		template: `<group void="">
Port      Status {{ _start_ }}
</group>
<group name="ports*">
{{ port }} {{ status | re("[a-z]+") }}
</group>`,
		data: "Port      Status\nGi0/1     up\nGi0/2     down\n",
	},
	"attr:method=table": {
		template: `<group name="routes*" method="table">
S    {{ prefix | PREFIX }} via {{ next_hop | IP }}
C    {{ prefix | PREFIX }} is directly connected, {{ interface }}
</group>`,
		data: "S    198.51.100.0/24 via 192.0.2.254\nC    192.0.2.0/24 is directly connected, Gi0/0\n",
	},
	// The groups' order isn't the inputs' name order: the output follows
	// the groups.
	"attr:input": {
		template: `<group name="ver" input="version">
Example OS Software, Version {{ version }}
</group>
<group name="interfaces*" input="interfaces">
{{ name }} {{ ip | IP }} {{ status }}
</group>`,
		inputs: [][2]string{
			{"interfaces", "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 down\n"},
			{"version", "Example OS Software, Version 1.2(3)A\n"},
		},
	},
	"depth:3": {
		template: `<group name="vrfs">
vrf {{ vrf }}
 <group name="afs">
 address-family {{ afi }} {{ safi }}
  <group name="neighbors">
  neighbor {{ peer | IP }} activate
  </group>
 </group>
</group>`,
		data: "vrf blue\n address-family ipv4 unicast\n  neighbor 192.0.2.1 activate\n  neighbor 192.0.2.2 activate\nvrf red\n address-family ipv4 unicast\n  neighbor 198.51.100.1 activate\n",
	},
	"fn:_start_": {
		template: `<group name="peers">
------------------------- {{ _start_ }}
Device ID: {{ peer }}
  IP address: {{ ip | IP }}
</group>`,
		data: "-------------------------\nDevice ID: core-1.example.net\n  IP address: 192.0.2.10\n-------------------------\nDevice ID: core-2.example.net\n  IP address: 192.0.2.11\n",
	},
	"fn:_end_": {
		template: `<group name="interfaces">
interface {{ name }}
 mtu {{ mtu | to_int }}
!{{ _end_ }}
</group>`,
		data: "interface Gi0/1\n mtu 9000\n!\n mtu 1500\ninterface Gi0/2\n mtu 1500\n!\n",
	},
	"fn:_exact_": {
		template: `<group name="vrfs">
vrf {{ vrf }}
 <group name="ipv4">
 address-family ipv4 unicast {{ _start_ }}{{ _exact_ }}
  maximum prefix {{ limit | to_int }} {{ warning | to_int }}
 !{{ _end_ }}
 </group>
</group>`,
		data: "vrf blue\n address-family ipv4 unicast\n  maximum prefix 1000 80\n !\n address-family ipv6 unicast\n  maximum prefix 300 80\n !\n",
	},
	"fn:_line_": {
		template: `<group name="interfaces">
interface {{ name }}
 description {{ description | ORPHRASE }}
</group>
<group void="">
{{ any | _line_ }}
</group>`,
		data: "interface Gi0/1\n description uplink to core-1\nsome other line\n",
	},
	"fn:DIGIT": {
		template: `<group name="vlans">
vlan {{ vlan | DIGIT }} {{ name }}
</group>`,
		data: "vlan 10 users\nvlan x20 voice\nvlan 30 printers\n",
	},
	"fn:WORD": {
		template: `<group name="users">
username {{ user | WORD }} privilege {{ level | DIGIT }}
</group>`,
		data: "username alice privilege 15\nusername bob privilege 1\n",
	},
	"fn:PHRASE": {
		template: `<group name="interfaces">
{{ name }} is {{ state | PHRASE }}, line protocol is {{ protocol }}
</group>`,
		data: "Gi0/1 is administratively down, line protocol is down\nGi0/2 is up, line protocol is up\n",
	},
	"fn:ORPHRASE": {
		template: `<group name="interfaces">
interface {{ name }}
 description {{ description | ORPHRASE }}
</group>`,
		data: "interface Gi0/1\n description uplink\ninterface Gi0/2\n description link to edge-2 port 7\n",
	},
	"fn:ROW": {
		template: `<group name="vlans">
{{ vlan | DIGIT }} {{ rest | ROW }}
</group>`,
		data: "10   users   active   Gi0/1, Gi0/2\n20   voice   active   Gi0/3\n",
	},
	"fn:IP": {
		template: `<group name="arp">
Internet  {{ ip | IP }}  {{ age }}  {{ mac }}  ARPA  {{ interface }}
</group>`,
		data: "Internet  192.0.2.1  5  0000.5e00.5301  ARPA  Gi0/1\nInternet  999.0.2.2  5  0000.5e00.5302  ARPA  Gi0/2\n",
	},
	"fn:IPV6": {
		template: `<group name="neighbors">
{{ ip | IPV6 }} {{ age | DIGIT }} {{ interface }}
</group>`,
		data: "2001:db8::1 0 Gi0/1\n2001:db8:0:1::2 12 Gi0/2\n",
	},
	"fn:PREFIX": {
		template: `<group name="routes">
route {{ prefix | PREFIX }} {{ next_hop | IP }}
</group>`,
		data: "route 198.51.100.0/24 192.0.2.1\nroute 203.0.113.0/25 192.0.2.2\n",
	},
	"fn:PREFIXV6": {
		template: `<group name="routes">
route {{ prefix | PREFIXV6 }} {{ next_hop | IPV6 }}
</group>`,
		data: "route 2001:db8:1::/48 2001:db8::1\nroute 2001:db8:2::/64 2001:db8::2\n",
	},
	"fn:MAC": {
		template: `<group name="macs">
{{ vlan | DIGIT }} {{ mac | MAC }} {{ type }} {{ port }}
</group>`,
		data: "10 0000.5e00.5301 DYNAMIC Gi0/1\n20 00:00:5e:00:53:02 STATIC Gi0/2\n",
	},
	"fn:re": {
		template: `<group name="interfaces">
{{ name | re("Gi\\d+/\\d+") }} {{ status }}
</group>`,
		data: "Gi0/1 up\nTe0/1 down\nGi0/2 down\n",
	},
	"fn:ignore": {
		template: `<group void="">
Port   Status {{ _start_ }}
{{ ignore("-+") }} {{ ignore("-+") }}
</group>
<group name="ports*">
{{ port }} {{ status | re("[a-z]+") }}
</group>`,
		data: "Port   Status\n------ ------\nGi0/1  up\nGi0/2  down\n",
	},
	"fn:joinmatches": {
		template: `<group name="interfaces">
interface {{ name }}
 ip helper-address {{ helpers | IP | joinmatches(",") }}
</group>`,
		data: "interface Vlan10\n ip helper-address 192.0.2.5\n ip helper-address 192.0.2.6\ninterface Vlan20\n ip helper-address 198.51.100.5\n",
	},
	"fn:to_list": {
		template: `<group name="interfaces">
interface {{ name | to_list }}
 vrf {{ vrf }}
</group>`,
		data: "interface Gi0/1\n vrf blue\n",
	},
	"fn:to_int": {
		template: `<group name="interfaces">
interface {{ name }}
 mtu {{ mtu | to_int }}
</group>`,
		data: "interface Gi0/1\n mtu 9000\ninterface Gi0/2\n mtu jumbo\n",
	},
	"fn:to_float": {
		template: `<group name="cpu">
CPU utilization for five seconds: {{ five_sec | to_float }}%
</group>`,
		data: "CPU utilization for five seconds: 12.5%\n",
	},
	"fn:exclude": {
		template: `<group void="">
Interface              IP-Address      OK? Method Status    Protocol {{ _start_ }}
</group>
<group name="interfaces*">
{{ interface | exclude("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>`,
		data: "Interface              IP-Address      OK? Method Status    Protocol\nGigabitEthernet0/0     192.0.2.1       YES manual up        up\nInterfaceVlan10        203.0.113.1     YES NVRAM  up        up\n",
	},
	// Version 6 (#869, #807): mac_eui directly after MAC, in each MAC
	// form, and notequal dropping the header a void group ignores (a row
	// whose interface only starts with the header text stays).
	"fn:mac_eui": {
		template: `<group name="macs*">
mac {{ mac | MAC | mac_eui }} port {{ port }}
</group>`,
		data: "mac 0207.1122.7A73 port Gi0/1\nmac 02-07-11-22-7A-74 port Gi0/2\nmac 02:07:11:22:7a:75 port Gi0/3\n",
	},
	"fn:notequal": {
		template: `<group void="">
Interface              IP-Address      OK? Method Status    Protocol {{ _start_ }}
</group>
<group name="interfaces*">
{{ interface | notequal("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>`,
		data: "Interface              IP-Address      OK? Method Status    Protocol\nGigabitEthernet0/0     192.0.2.1       YES manual up        up\nInterfaceVlan10        203.0.113.1     YES NVRAM  up        up\n",
	},
	// Version 4 (#561): a lookup built from the sample's own legend, read
	// with add_field so the code stays and a code missing from the
	// legend (X) passes through.
	"tag:lookup": {
		template: `<lookup name="route_codes" load="python">
{"L": "local", "C": "connected", "S": "static", "IA": "OSPF inter area", "+": "replicated route"}
</lookup>
<group void="">
Codes: L - local, C - connected, S - static {{ _start_ }}
       IA - OSPF inter area, + - replicated route {{ _start_ }}
Gateway of last resort is not set {{ _start_ }}
</group>
<group name="routes*" method="table">
{{ code | re("[A-Z]+") | lookup("route_codes", add_field="protocol") }}  {{ prefix | PREFIX }} is directly connected, {{ interface }}
{{ code | re("[A-Z]+") | lookup("route_codes", add_field="protocol") }}  {{ prefix | PREFIX }} [{{ distance | DIGIT }}/{{ metric | DIGIT }}] via {{ next_hop | IP }}
</group>`,
		data: "Codes: L - local, C - connected, S - static\n       IA - OSPF inter area, + - replicated route\nGateway of last resort is not set\n\nC        192.0.2.0/24 is directly connected, Gi0/0\nL        192.0.2.1/32 is directly connected, Gi0/0\nS        198.51.100.0/24 [1/0] via 192.0.2.254\nX        203.0.113.0/24 [1/0] via 192.0.2.254\n",
	},
	"fn:lookup": {
		template: `<lookup name="port_flags" load="json">
{"D": "dynamic", "S": "static"}
</lookup>
<group void="">
Flags: D - dynamic, S - static {{ _start_ }}
</group>
<group name="ports*">
{{ port | re("Gi\\S+") }} {{ vlan | DIGIT }} {{ flag | re("[A-Z]") | lookup("port_flags", add_field="flag_name") }}
</group>`,
		data: "Flags: D - dynamic, S - static\nGi0/1 10 D\nGi0/2 20 S\nGi0/3 30 P\n",
	},
	// A named regex with "|", which can't be written inline.
	"tag:vars": {
		template: `<vars>
STATE = "up|down|administratively down"
</vars>
<group name="interfaces*">
{{ name | re("Gi\\S+") }} is {{ state | re("STATE") }}, line protocol is {{ protocol | re("STATE") }}
</group>`,
		data: "Gi0/0 is up, line protocol is up\nGi0/1 is administratively down, line protocol is down\nGi0/2 is down, line protocol is down\nGi0/3 is testing, line protocol is down\n",
	},
	// Version 4 (#562): one <doc> of notes at the top, which both
	// engines ignore (TestDocIgnoredAlike).
	"tag:doc": {
		template: docParityNote + docParityTemplate,
		data:     docParityData,
	},
}

const docParityNote = `<doc>
Generated by generate-core/13 (heuristic). Notes for people: gate 1 never reads them.
- header: sample 1 line 1, ignored by the void group
- interfaces: a list, one record per line; fields name, status
R&amp;D a &lt; b; {{ not_a_variable }}
</doc>
`

const docParityTemplate = `<group void="">
Interface Status {{ _start_ }}
</group>
<group name="interfaces*">
{{ name | re("Gi\\S+") }} {{ status | WORD }}
</group>
`

const docParityData = "Interface Status\nGi0/0 up\nGi0/1 down\n"

// TestDocIgnoredAlike: gottp and Python TTP ignore a <doc> alike (#562):
// each gives the same output with it as without it, and the two agree.
func TestDocIgnoredAlike(t *testing.T) {
	without, err := runGoTTP(docParityTemplate, docParityData, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	with, err := runGoTTP(docParityNote+docParityTemplate, docParityData, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(without); !strings.Contains(string(b), `"Gi0/1"`) {
		t.Fatalf("gottp output holds no interfaces: %s", b)
	}
	if equal, diff := compareResults(without, with, false); !equal {
		t.Errorf("gottp: the <doc> changed the output:\n%s", diff)
	}
	wrapped := "<template>\n" + docParityNote + docParityTemplate + "</template>\n"
	requirePythonTTP(t)
	pyWithout, err := runPythonTTP(docParityTemplate, docParityData, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, tmpl := range map[string]string{"top": docParityNote + docParityTemplate, "in the wrapper": wrapped} {
		t.Run(name, func(t *testing.T) {
			py, err := runPythonTTP(tmpl, docParityData, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if equal, diff := compareResults(pyWithout, py, false); !equal {
				t.Errorf("Python TTP: the <doc> changed the output:\n%s", diff)
			}
			RunComparison(t, "doc_"+name, tmpl, docParityData, nil, nil)
		})
	}
}

// allowlistFeatures returns every feature of every template allowlist
// version, keyed tag:<name>, attr:<name>[=<value>], depth:<max> and
// fn:<name>, leaving out the yang group attribute and the column function
// (gottp extensions that Python TTP doesn't have, #836).
func allowlistFeatures(t *testing.T) []string {
	set := map[string]bool{}
	for _, v := range parser.AllowlistVersions() {
		a, err := parser.TemplateAllowlist(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range a.Tags {
			set["tag:"+tag] = true
		}
		for _, attr := range a.TemplateAttributes {
			set["template-attr:"+attr] = true
		}
		for name, values := range a.GroupAttributes {
			if name == "yang" {
				continue
			}
			if len(values) == 0 {
				set["attr:"+name] = true
			}
			for _, value := range values {
				set["attr:"+name+"="+value] = true
			}
		}
		set["depth:"+strconv.Itoa(a.MaxGroupDepth)] = true
		for _, fn := range a.Functions {
			if fn == "column" {
				continue
			}
			set["fn:"+fn] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Every allowlist feature has a parity case, and every case is a feature:
// adding a feature to the allowlist without a case here fails. Runs without
// Python.
func TestAllowlistParityCoversEveryFeature(t *testing.T) {
	features := allowlistFeatures(t)
	want := map[string]bool{}
	for _, f := range features {
		want[f] = true
		if _, ok := allowlistParity[f]; !ok {
			t.Errorf("allowlist feature %s has no Python TTP parity case", f)
		}
	}
	for k := range allowlistParity {
		if !want[k] {
			t.Errorf("parity case %s is not a feature of any template allowlist version", k)
		}
	}
}

// Every allowed feature but yang and column gives Python TTP's output.
func TestAllowlistParity(t *testing.T) {
	requirePythonTTP(t)
	for _, f := range allowlistFeatures(t) {
		c, ok := allowlistParity[f]
		if !ok {
			continue // TestAllowlistParityCoversEveryFeature reports it
		}
		t.Run(f, func(t *testing.T) {
			if c.inputs != nil {
				runInputsComparison(t, c.template, c.inputs)
				return
			}
			RunComparison(t, "allowlist_"+f, c.template, c.data, nil, nil)
		})
	}
}

// Gate 1's dropped-match rule fails a template whose matched line never
// reaches the output: TTP keeps a record's first value of each name, so the
// second ip address line under one interface is dropped. Python TTP must
// drop it too, or the rule would flag a gottp-only loss.
func TestGate1DroppedMatchParity(t *testing.T) {
	requirePythonTTP(t)
	RunComparison(t, "gate1_dropped_match", `<group name="intf">
interface {{ name }}
 ip address {{ ip | IP }} {{ mask | IP }}
</group>`, "interface Gi0/0\n ip address 192.0.2.1 255.255.255.0\n ip address 192.0.2.9 255.255.255.0\ninterface Gi0/1\n ip address 198.51.100.1 255.255.255.0\n", nil, nil)
}

// A nested data row that also matches its parent's start line takes the
// line, and the parent's own value is lost in gottp and Python TTP alike;
// gate 1 fails it as a double match (parser.RuleDoubleMatch).
func TestGate1DoubleMatchParity(t *testing.T) {
	requirePythonTTP(t)
	RunComparison(t, "gate1_double_match", `<group name="p">
Section {{ s | DIGIT }}
<group void="">
Header {{ _start_ }}
</group>
<group name="x*">
{{ a | WORD }} {{ b | DIGIT }}
</group>
</group>`, "Section 1\nHeader\nfoo 1\nbar 2\n", nil, nil)
}

// runInputsComparison compares gottp and Python TTP on named inputs: the
// inputs are added in the given order and in reverse, which must not
// change either's output. Both compile the same template text.
func runInputsComparison(t *testing.T, template string, inputs [][2]string) {
	t.Helper()
	root, err := getProjectRoot()
	if err != nil {
		t.Fatal(err)
	}
	in := gottp.Inputs{}
	for _, i := range inputs {
		in[i[0]] = i[1]
	}
	// Both engines get the template text as it is, as the parser library
	// compiles it: no per_input wrapper (RunComparison adds one, but
	// per_input is both engines' default, and a parser's template.ttp
	// carries none).
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatal(err)
	}
	goResult, err := ct.Parse(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	reversed := make([][2]string, len(inputs))
	for i, x := range inputs {
		reversed[len(inputs)-1-i] = x
	}
	for _, order := range [][][2]string{inputs, reversed} {
		arg, _ := json.Marshal(order)
		cmd := exec.Command(pythonBin(), filepath.Join(root, "test", "comparison", "python_runner.py"), "--template", template, "--inputs", string(arg))
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("python ttp: %v", err)
		}
		var pyResult any
		if err := json.Unmarshal(out, &pyResult); err != nil {
			t.Fatalf("python ttp output: %v\n%s", err, out)
		}
		if equal, diff := compareResults(pyResult, []any{goResult}, false); !equal {
			t.Errorf("inputs added in order %v:\n%s", order, diff)
		}
	}
}

// TestDocLiteralEndTag: a <doc> ends at its first "</doc>" outside
// comments and CDATA sections, as Python TTP's XML parser ends it, so a
// <doc> hides the same group from both engines (#582). Gate 1 still
// refuses comments, CDATA sections and a literal "</doc" in a <doc> under
// version 4 (parser.TestGate1V4Doc, #581).
func TestDocLiteralEndTag(t *testing.T) {
	const group = "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE }}\n</group>\n"
	const data = "Gi0/0 is up\nGi0/1 is administratively down\n"
	forms := map[string]string{
		"comment": "<doc>notes <!-- </doc>\n" + group + "<doc> --> x</doc>\n",
		"CDATA":   "<doc><![CDATA[ notes </doc>\n" + group + "<doc><!-- ]]> --></doc>\n",
	}
	for name, tmpl := range forms {
		t.Run(name, func(t *testing.T) {
			RunComparison(t, "doc_literal_end_tag_"+name, tmpl, data, nil, nil)
		})
	}
}
