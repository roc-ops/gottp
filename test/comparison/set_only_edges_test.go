package comparison

import "testing"

// TestSetOnlyLineEdges compares edge cases of lines with no text that hold a
// set() variable (#580): a duplicate variable name, a set() a chain() brings
// in from <vars>, and a default() after set().
func TestSetOnlyLineEdges(t *testing.T) {
	requirePythonTTP(t)

	const routes = "C        192.0.2.0/25 is directly connected, Gi0/0\n" +
		"L        192.0.2.1/32 is directly connected, Gi0/0\n" +
		"O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n"
	const connected = "{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}\n"
	tests := []struct {
		name, template, data string
	}{
		{
			name:     "set_only_duplicate_name",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") }} {{ x }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_duplicate_name_capture_first",
			template: "<group name=\"routes*\">\n" + connected + "{{ x }} {{ x | set(\"a\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_chain",
			template: "<vars>\nc = \"set('a')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ x | chain(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_chain_beside_capture",
			template: "<vars>\nc = \"set('a')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ y | ROW }} {{ x | chain(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_then_default",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") | default(\"b\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_default_then_set",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | default(\"b\") | set(\"a\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_set_twice",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") | set(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_chain_duplicate_name",
			template: "<vars>\nc = \"set('a')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ x | chain(\"c\") }} {{ x }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_chain_then_default",
			template: "<vars>\nc = \"set('a') | default('b')\"\n</vars>\n<group name=\"routes*\">\n" + connected + "{{ x | chain(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_then_default_on_later_line",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") }}\nvia {{ x | default(\"b\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "default_then_set_only_on_later_line",
			template: "<group name=\"routes*\">\n" + connected + "via {{ x | default(\"b\") }}\n{{ x | set(\"a\") }}\n</group>",
			data:     routes,
		},
		{
			// Review round 1: the set-only line's last use of x has no
			// default(), so the default() must come from the use that has it.
			name:     "set_only_then_default_duplicate_name",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") | default(\"b\") }} {{ x }}\n</group>",
			data:     routes,
		},
		{
			name:     "default_set_default_last_wins",
			template: "<group name=\"routes*\">\n" + connected + "via {{ x | default(\"b\") }}\n{{ x | set(\"a\") }}\n{{ y | set(\"q\") }} {{ x | default(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_default_default_last_wins",
			template: "<group name=\"routes*\">\n" + connected + "{{ x | set(\"a\") }}\nvia {{ x | default(\"b\") }}\n{{ y | set(\"q\") }} {{ x | default(\"c\") }}\n</group>",
			data:     routes,
		},
		{
			name:     "set_only_default_not_last_use",
			template: "<group name=\"routes*\">\n" + connected + "{{ y | set(\"q\") }} {{ x | default(\"b\") }} {{ x }}\n</group>",
			data:     routes,
		},
		{
			// No set-only line: the last of two default()s still wins.
			name:     "two_defaults_last_wins",
			template: "<group name=\"routes*\">\n" + connected + "via {{ x | default(\"b\") }}\nfoo {{ x | default(\"c\") }}\n</group>",
			data:     routes,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, tt.data, nil, nil)
		})
	}
}
