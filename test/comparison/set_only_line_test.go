package comparison

import "testing"

// TestSetOnlyLine compares lines that hold only set() variables, with no
// text: TTP has no regex for them, and their values are group defaults
// on every record (#565).
func TestSetOnlyLine(t *testing.T) {
	requirePythonTTP(t)

	const routes = "C        192.0.2.0/25 is directly connected, Gi0/0\n" +
		"L        192.0.2.1/32 is directly connected, Gi0/0\n" +
		"O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n"
	tests := []struct {
		name, template, data string
	}{
		{
			name: "set_only_literal",
			template: `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ mask | set("subnet_mask") }}
</group>`,
			data: routes,
		},
		{
			name: "set_only_first_line",
			template: `<group name="routes*">
{{ mask | set("subnet_mask") }}
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
</group>`,
			data: routes,
		},
		{
			name: "set_only_record_pair",
			template: `<group name="routes*">
{{ proto | record("p") }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
  {{ kind | set("p") }}  {{ mask | set("subnet_mask") }}
</group>`,
			data: routes,
		},
		{
			name: "set_beside_capture_no_text",
			template: `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ note | ROW }} {{ origin | set("connected") }}
</group>`,
			data: routes,
		},
		{
			name: "set_only_in_child_group",
			template: `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ mask | set("subnet_mask") }}
<group name="via">
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
{{ kind | set("x") }}
</group>
</group>`,
			data: routes,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, tt.data, nil, nil)
		})
	}
}
