package comparison

import "testing"

// TestNestedChainSet compares a chain() that names a variable holding
// another chain() (#588): Python TTP's extract_chain expands it again, so
// the functions it brings in (set(), default(), re(), match functions) are
// the variable's, at any depth.
func TestNestedChainSet(t *testing.T) {
	requirePythonTTP(t)
	const routes = "C        192.0.2.0/25 is directly connected, Gi0/0\n" +
		"L        192.0.2.1/32 is directly connected, Gi0/1\n" +
		"Gateway of last resort is not set\n"
	const connected = "{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}\n"
	tests := []struct {
		name, template string
	}{
		{"nested_chain_set_only_line", "<vars>\nc = \"set('a')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ x | chain(\"d\") }}\n</group>"},
		{"nested_chain_three_levels", "<vars>\nc = \"set('a')\"\nd = \"chain('c')\"\ne = \"chain('d')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ x | chain(\"e\") }}\n</group>"},
		{"nested_chain_beside_capture", "<vars>\nc = \"set('a')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ y | ROW }} {{ x | chain(\"d\") }}\n</group>"},
		{"nested_chain_match_functions", "<vars>\nc = \"upper\"\nd = \"chain('c') | append('!')\"\n</vars>\n<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface | chain(\"d\") }}\n</group>"},
		{"nested_chain_list", "<vars>\nc = \"upper\"\nd = [\"chain('c')\", \"append('!')\"]\n</vars>\n<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface | chain(\"d\") }}\n</group>"},
		{"nested_chain_missing_variable", "<vars>\nd = \"chain('missing') | upper\"\n</vars>\n<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface | chain(\"d\") }}\n</group>"},
		{"nested_chain_default", "<vars>\nc = \"default('none')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "  metric {{ m | chain(\"d\") }}\n</group>"},
		{"nested_chain_re", "<vars>\nc = \"re('Gi\\\\S+0')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface | chain(\"d\") }}\n</group>"},
		{"nested_chain_set_on_text_line", "<vars>\nc = \"set('none')\"\nd = \"chain('c')\"\n</vars>\n<group name=\"gw\">\nGateway of last resort is {{ x | chain(\"d\") }}\nGateway of last resort is not set {{ gw | chain(\"d\") }}\n</group>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, routes, nil, nil)
		})
	}
}

// TestDuplicateNameSetOnTextLine compares a line with text where a name's
// last use has set() and an earlier use captures (#588). Python TTP keeps a
// name's last use, so the captured value goes through set(), whose check of
// the line's text never passes: the line never matches, and a start line
// that TTP's regex (cut at the set() variable) matches ends the group.
func TestDuplicateNameSetOnTextLine(t *testing.T) {
	requirePythonTTP(t)
	const start = "{{ proto }}        {{ prefix | PREFIX }} [{{ ad }}] via {{ nh }}, {{ age }}, {{ nh | set(\"z\") }}\n"
	// Lines that end where TTP's regex is cut, and lines that go on.
	const routes = "O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n" +
		"O        198.51.100.0/24 [110/3] via 192.0.2.2, 00:01:03,\n" +
		"  tag 7\n" +
		"O        192.0.2.0/24 [110/4] via 192.0.2.3, 00:01:04, \n" +
		"O        192.0.2.128/25 [110/5] via 192.0.2.4, 00:01:05\n"
	const nested = "O        203.0.113.0/24\n" +
		"  via 198.51.100.1, 00:01:02, Gi0/1\n" +
		"  tag 7\n" +
		"O        198.51.100.0/24\n" +
		"  via 192.0.2.2, 00:01:03,\n" +
		"  tag 8\n" +
		"O        192.0.2.0/24\n" +
		"  tag 9\n"
	tests := []struct {
		name, template, data string
	}{
		{"duplicate_set_start_line", "<group name=\"routes*\">\n" + start + "</group>", routes},
		{"duplicate_set_start_line_then_tag", "<group name=\"routes*\">\n" + start + "  tag {{ tag }}\n</group>", routes},
		{"duplicate_set_start_line_with_other_start", "<group name=\"routes*\">\n" + start + "{{ proto }}        {{ prefix | PREFIX }} [{{ ad }}] via {{ nh }}, {{ age }}\n  tag {{ tag }}\n</group>", routes},
		{"duplicate_set_second_line", "<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }}\n  via {{ nh }}, {{ age }}, {{ nh | set(\"z\") }}\n  tag {{ tag }}\n</group>", nested},
		{"duplicate_set_second_line_nested_group", "<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }}\n<group name=\"hop\">\n  via {{ nh }}, {{ age }}, {{ nh | set(\"z\") }}\n</group>\n  tag {{ tag }}\n</group>", nested},
		{"duplicate_set_chain", "<vars>\nc = \"set('z')\"\n</vars>\n<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }}\n  via {{ nh }}, {{ age }}, {{ nh | chain(\"c\") }}\n  tag {{ tag }}\n</group>", nested},
		{"duplicate_set_two_names", "<group name=\"routes*\">\n{{ proto }}        {{ prefix | PREFIX }}\n  via {{ nh }}, {{ age }}, {{ age | set(\"z\") }}\n  tag {{ tag }}\n</group>", nested},
		{"duplicate_set_only_name", "<group name=\"r*\">\nroute {{ nh }} {{ nh | set(\"z\") }}\n</group>", "route 192.0.2.1\nroute 192.0.2.2 x\nroute\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, tt.data, nil, nil)
		})
	}
}
