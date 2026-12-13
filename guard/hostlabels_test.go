package guard_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

func TestHostLabels(t *testing.T) {
	for _, c := range []struct {
		kind, value string
		want        []string
	}{
		{guard.KindHostname, "core-rtr1.corp-example.net", []string{"core-rtr1"}},
		{guard.KindDomain, "core-rtr1.corp-example.net", []string{"core-rtr1"}},
		{guard.KindDescription, "core-rtr1.corp-example.net", []string{"core-rtr1"}},
		{guard.KindHostname, "CORE-RTR1.Corp-Example.NET.", []string{"CORE-RTR1"}},
		{guard.KindHostname, "core-rtr1.site2.corp-example.net", []string{"core-rtr1", "core-rtr1.site2"}},
		{guard.KindHostname, "nyccore.corp-example.net", []string{"nyccore"}},
		{guard.KindHostname, "core-rtr1.lab", []string{"core-rtr1"}},
		{guard.KindHostname, "edge_sw2.corp-example.net", []string{"edge_sw2"}},
		// Generic labels, short labels, interface names, numbers and
		// documentation names are not host names of their own.
		{guard.KindHostname, "www.corp-example.net", nil},
		{guard.KindHostname, "mail.corp-example.net", nil},
		{guard.KindHostname, "router.corp-example.net", nil},
		{guard.KindHostname, "localhost.localdomain", nil},
		{guard.KindHostname, "r1.corp-example.net", nil},
		{guard.KindHostname, "Gi0/1.100", nil},
		{guard.KindHostname, "ge-0/0/0.0", nil},
		{guard.KindHostname, "Ethernet1.corp-example.net", nil},
		{guard.KindHostname, "192.0.2.1", nil},
		{guard.KindHostname, "1234.corp-example.net", nil},
		{guard.KindHostname, "example.corp-example.net", nil},
		// A bare registered domain's first label is the organisation,
		// not a host.
		{guard.KindDomain, "corp-example.net", nil},
		{guard.KindHostname, "corp-example.net", []string{"corp-example"}},
		// Not a name of labels at all.
		{guard.KindHostname, "core-rtr1", nil},
		{guard.KindEmail, "noc@core-rtr1.corp-example.net", nil},
		{guard.KindSecret, "s3cret.word", nil},
		{guard.KindSerial, "FOC1234X0YZ.A", nil},
		// A description that isn't host-shaped as a whole.
		{guard.KindDescription, "uplink.to core", nil},
	} {
		if got := guard.HostLabels(c.kind, c.value); !slices.Equal(got, c.want) {
			t.Errorf("HostLabels(%s, %q) = %q, want %q", c.kind, c.value, got, c.want)
		}
	}
}

// hostFQDNLib is a parser whose sample holds a fully-qualified host name
// (captured by a hostname field), and whose version evidence holds its
// bare first label.
func hostFQDNLib(evidence string) fstest.MapFS {
	const dir = "example-os/1-2-3-a/show-hosts"
	return fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n")},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
		dir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n")},
		dir + "/template.ttp":        {Data: []byte("<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9.-]+\") }}\n</group>\n")},
		dir + "/samples/edge-1.txt":  {Data: []byte("interface Gi0/0 host core-rtr1.corp-example.net\n")},
		dir + "/evidence/edge-1.txt": {Data: []byte(evidence)},
	}
}

// The first label of a fully-qualified host name is a host name value of
// its own: ScanValues returns it, and the anonymizer replaces its bare
// copy in the version evidence.
func TestHostLabelsAreValues(t *testing.T) {
	fsys := hostFQDNLib("1.2(3)A core-rtr1 uptime\n")
	_, values, err := guard.ScanValues(fsys, &guard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(values, guard.FoundValue{Kind: guard.KindHostname, Value: "core-rtr1"}) {
		t.Fatalf("core-rtr1 isn't a host name value: %+v", values)
	}
	res, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: make([]byte, 32), By: "t", At: "2026-12-03T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	for _, f := range res.Files {
		if guard.HoldsCopy(string(f.Data), guard.KindHostname, "core-rtr1") {
			t.Errorf("%s holds core-rtr1:\n%s", f.Path, f.Data)
		}
	}
}

// A guard.yaml acceptance of the label, for every file the full name is
// in, keeps it from being a value.
func TestHostLabelsAcceptedExempt(t *testing.T) {
	fsys := hostFQDNLib("1.2(3)A uptime\n")
	fsys["guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: core-rtr1\n    kind: hostname\n    scope: library\n    reason: lab name\n    accepted_by: Example Person\n    accepted_at: \"2026-12-03T00:00:00Z\"\n")}
	_, values, err := guard.ScanValues(fsys, &guard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range values {
		if v.Value == "core-rtr1" {
			t.Fatalf("an accepted label is a value: %+v", values)
		}
	}
}

// An AS number of four digits or more counts in the final check, as a
// number of its own; a shorter one, and the same digits inside another
// number, an address or a time, don't.
func TestASNCopies(t *testing.T) {
	for _, c := range []struct {
		text, value string
		want        bool
	}{
		{"router bgp 65001", "65001", true},
		{"peer AS65001 up", "65001", true},
		{"remote-as 65001.", "65001", true},
		{"<doc>router bgp 4200000001</doc>", "4200000001", true},
		{"<doc>BGP 4200000001</doc>", "4200000001", false},
		{"counter 165001", "65001", false},
		{"counter 650012", "65001", false},
		{"version 10.65001.1", "65001", false},
		{"at 1:65001", "65001", false},
		{"mtu 7", "7", false},
		{"mtu 100", "100", false},
		{"asdot 1.10", "1.10", true},
	} {
		if got := guard.HoldsCopy(c.text, guard.KindASN, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, asn, %q) = %v, want %v", c.text, c.value, got, c.want)
		}
	}
	for v, want := range map[string]bool{"65001": true, "4200000001": true, "100": false, "7": false, "1.10": false} {
		if got := guard.FinalValue(guard.FoundValue{Kind: guard.KindASN, Value: v}); got != want {
			t.Errorf("FinalValue(asn %s) = %v, want %v", v, got, want)
		}
	}
	const dir = "example-os/1-2-3-a/show-desc"
	fsys := descLibrary("x", map[string]string{"template.ttp": "<doc>\nfrom the peer at AS65001\n</doc>\n"})
	hits, err := guard.FinalCheck(fsys, []guard.FoundValue{{Kind: guard.KindASN, Value: "65001"}}, []string{dir + "/template.ttp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Kind != guard.KindASN || strings.Contains(hits[0].Preview, "65001") {
		t.Fatalf("hits %+v, want one masked asn hit", hits)
	}
}

func TestPromptHosts(t *testing.T) {
	for text, want := range map[string][]string{
		"core-rtr1#show version\nCisco IOS\n":               {"core-rtr1"},
		"core-rtr1(config-if)#exit\n":                       {"core-rtr1"},
		"core-rtr1#\n":                                      {"core-rtr1"},
		"RP/0/RSP0/CPU0:core-rtr1#show running-config\n":    {"core-rtr1"},
		"admin@core-rtr1> show version\n":                   {"core-rtr1"},
		"netops@edge-sw2.corp-example.net> show chassis\n":  {"edge-sw2.corp-example.net", "edge-sw2"},
		"A:core-rtr1# show router interface\n":              {"core-rtr1"},
		"*A:admin@core-rtr1>config# info\n":                 {"core-rtr1"},
		"<core-rtr1>display version\n":                      {"core-rtr1"},
		"[~core-rtr1]display current-configuration\n":       {"core-rtr1"},
		"nyccore#show version\r\n":                          {"nyccore"},
		"line one\nedge-sw2#sh ip int br\nGi0/1 up\n":       {"edge-sw2"},
		"Router#show version\n":                             nil,
		"Switch(config)#end\n":                              nil,
		"<HUAWEI>display version\n":                         nil,
		"R1#show version\n":                                 nil,
		"Note> see below\n":                                 nil,
		"Total> 3 entries\n":                                nil,
		"<interfaces>\n<rpc-reply>\n":                       nil,
		"<ipv4>\n<item1>\n":                                 nil,
		"[sw-1.conf]\n[core-rtr1]\n":                        nil,
		"[~core-rtr1]\n":                                    {"core-rtr1"},
		"*> 192.0.2.0/24 198.51.100.1\n":                    nil,
		"  core-rtr1#show version\n":                        nil,
		"Gi0/1#show\n":                                      nil,
		"interface Gi0/0 description core-rtr1\nnyccore#\n": nil,
	} {
		if got := guard.PromptHosts(text); !slices.Equal(got, want) {
			t.Errorf("PromptHosts(%q) = %q, want %q", text, got, want)
		}
	}
}

// An XML element holding a command is not a Huawei prompt: the element
// closes on the same line.
func TestPromptHostsXMLElements(t *testing.T) {
	for _, el := range []string{"command", "request", "entry", "description", "state", "action", "filter", "operation", "name"} {
		for _, text := range []string{
			"<" + el + ">show version</" + el + ">\n",
			"  <rpc>\n<" + el + ">display current-configuration</" + el + ">\n",
			"<" + el + ">show</" + el + ">\n",
		} {
			if got := guard.PromptHosts(text); got != nil {
				t.Errorf("PromptHosts(%q) = %q, want none", text, got)
			}
		}
	}
	// A Huawei prompt still is one, with or without a digit.
	for text, want := range map[string][]string{
		"<core-rtr1>display version\n": {"core-rtr1"},
		"<NYCCORE>display version\n":   {"NYCCORE"},
	} {
		if got := guard.PromptHosts(text); !slices.Equal(got, want) {
			t.Errorf("PromptHosts(%q) = %q, want %q", text, got, want)
		}
	}
}

// Interface-shaped words and configuration-mode words are no device's
// name.
func TestPromptHostsConfigWords(t *testing.T) {
	for _, text := range []string{
		"interface1#show running-config\n",
		"interface1#\n",
		"config1#\n",
		"config1#show\n",
		"configure2#exit\n",
		"Interface12(config)#end\n",
		"line1#show\n",
		"Router#show version\n",
	} {
		if got := guard.PromptHosts(text); got != nil {
			t.Errorf("PromptHosts(%q) = %q, want none", text, got)
		}
	}
	for text, want := range map[string]string{"core-rtr1#show version\n": "core-rtr1", "router1#show version\n": "router1", "switch-2#\n": "switch-2", "device-1#show\n": "device-1"} {
		if got := guard.PromptHosts(text); !slices.Equal(got, []string{want}) {
			t.Errorf("PromptHosts(%q) = %q, want %q", text, got, want)
		}
	}
}

// Public service names and documentation names give no label of their
// own.
func TestHostLabelsServiceNames(t *testing.T) {
	for _, v := range []string{
		"time.google.com", "time1.google.com", "pool.ntp.org", "clock.corp-example.net", "tick.corp-example.net",
		"tock.corp-example.net", "time.example.net", "nyc-rtr1.example.net", "core-rtr1.lab.example.com",
		"timeserver.corp-example.net", "ntp-pool.corp-example.net",
	} {
		for _, kind := range []string{guard.KindHostname, guard.KindDomain} {
			if got := guard.HostLabels(kind, v); got != nil {
				t.Errorf("HostLabels(%s, %q) = %q, want none", kind, v, got)
			}
		}
	}
	// A device's name still gives its label.
	if got := guard.HostLabels(guard.KindHostname, "core-rtr1.corp-example.net"); !slices.Equal(got, []string{"core-rtr1"}) {
		t.Errorf("a device's label is lost: %q", got)
	}
}

// An AS number counts only after "AS" or a BGP keyword: not a counter,
// an MTU or a year that happens to be the same number.
func TestASNCopiesNeedContext(t *testing.T) {
	for _, c := range []struct {
		text, value string
		want        bool
	}{
		{"router bgp 65001", "65001", true},
		{"router  bgp 65001", "65001", true},
		{"peer AS65001 up", "65001", true},
		{"peer AS 65001 up", "65001", true},
		{"origin as65001", "65001", true},
		{"remote-as 65001", "65001", true},
		{"local-as 65001 no-prepend", "65001", true},
		{"peer-as 65001;", "65001", true},
		{"autonomous-system 65001;", "65001", true},
		{"asn: 65001", "65001", true},
		{`"remote_as": 65001`, "65001", true},
		{`"peer_asn": "65001"`, "65001", true},
		{"neighbor 192.0.2.1 remote-as 4200000001", "4200000001", true},
		// Ordinary numbers.
		{"mtu 9000", "9000", false},
		{"  ip mtu 9000\n", "9000", false},
		{"Updates: 65001 sent", "65001", false},
		{"Date: 2026-12-03", "2026", false},
		{"Copyright (c) 2026 Example", "2026", false},
		{"has 65001 routes", "65001", false},
		{"bgp 65001", "65001", true},
		{"display bgp 65001", "65001", false},
	} {
		if got := guard.HoldsCopy(c.text, guard.KindASN, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, asn, %q) = %v, want %v", c.text, c.value, got, c.want)
		}
	}
	// A BGP summary: a message counter equal to the local AS number isn't
	// a copy of it; the "local AS number" line is.
	summary := "BGP router identifier 192.0.2.1, local AS number 65010\n" +
		"Neighbor        V    AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd\n" +
		"198.51.100.2    4 64999   65001   65002     4200    0    0 1w2d           12\n"
	if guard.HoldsCopy(summary, guard.KindASN, "65001") {
		t.Errorf("a message counter equal to an AS number is a copy of it")
	}
	if !guard.HoldsCopy(summary, guard.KindASN, "65010") {
		t.Errorf("the local AS number isn't found")
	}
	// A date equal to an AS number.
	if guard.HoldsCopy("Last reset 2026 Dec 03, uptime 2026 days\n", guard.KindASN, "2026") {
		t.Errorf("a year equal to an AS number is a copy of it")
	}
}

// The AS keyword rule finds the shapes vendors and parsers write an AS
// number in, not only "keyword 65001".
func TestASNContextShapes(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"<peer-as>65001</peer-as>", true},
		{"<local-as>65001</local-as>", true},
		{"<as-number>65001</as-number>", true},
		{`"peer-as" : [{"data" : "65001"}]`, true},
		{"\"peer-as\" : [\n    {\n        \"data\" : \"65001\"\n    }\n]", true},
		{`"asn" : "65001"`, true},
		{"bgp 65001\n peer 192.0.2.1 as-number 65002\n", true},
		{"#\n bgp 65001\n", true},
		{"localas 65001", true},
		{"neighboras 65001", true},
		{"remoteas 65001", true},
		{"peeras 65001", true},
		{`"peerAs": 65001`, true},
		{"remoteAs=65001", true},
		{"localAs: 65001", true},
		{"remote-as      65001", true},
		{"neighbor 192.0.2.1     remote-as\t\t65001", true},
		{"AS-65001", true},
		{"origin AS-65001 path", true},
		// Still not copies.
		{"show bgp 65001", false},
		{"has 65001 routes", false},
		{"mtu 65001", false},
		{"Updates: 65001 sent", false},
		{`"data" : "65001"`, false},
		{"known as\n\n\n   65001 things", false},
	} {
		if got := guard.HoldsCopy(c.text, guard.KindASN, "65001"); got != c.want {
			t.Errorf("HoldsCopy(%q, asn, 65001) = %v, want %v", c.text, got, c.want)
		}
	}
}

// A URL's or public service's first label that is a common word is not a
// host name of its own; a device name of letters only still is.
func TestHostLabelsCommonWords(t *testing.T) {
	for _, w := range []string{"software", "tools", "license", "downloads", "updates", "logs", "ocsp",
		"registry", "registries", "dhcp", "netflow", "webmail", "exchange", "github", "Software"} {
		if got := guard.HostLabels(guard.KindHostname, w+".vendor-example.com"); len(got) != 0 {
			t.Errorf("HostLabels(%s.vendor-example.com) = %q, want none", w, got)
		}
	}
	for _, c := range []struct{ value, want string }{
		{"nyccore.corp-example.net", "nyccore"},
		{"chirtr.corp-example.net", "chirtr"},
		{"core-rtr1.corp-example.net", "core-rtr1"},
		{"software1.corp-example.net", "software1"},
		{"tools-sw2.corp-example.net", "tools-sw2"},
	} {
		got := guard.HostLabels(guard.KindHostname, c.value)
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("HostLabels(%s) = %q, want %q first", c.value, got, c.want)
		}
	}
}

// A configuration-mode prompt is a prompt whatever command follows it.
func TestPromptHostsConfigMode(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"core-rtr1(config)#interface Gi0/1\n", "core-rtr1"},
		{"core-rtr1(config-if)#description uplink\n", "core-rtr1"},
		{"RP/0/RSP0/CPU0:core-rtr2(config)#router bgp 65001\n", "core-rtr2"},
		{"edge-sw3(config-router)# neighbor 192.0.2.1\n", "edge-sw3"},
	} {
		if got := guard.PromptHosts(c.text); len(got) != 1 || got[0] != c.want {
			t.Errorf("PromptHosts(%q) = %q, want [%s]", c.text, got, c.want)
		}
	}
	// Not a prompt: "(config)" text not right before "#".
	for _, text := range []string{"Total(config) entries# 4\n", "set(configured)#x\n"} {
		if got := guard.PromptHosts(text); len(got) != 0 {
			t.Errorf("PromptHosts(%q) = %q, want none", text, got)
		}
	}
}
