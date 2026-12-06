package comparison

import (
	"testing"
)

// TestLookupBasic tests basic lookup table functionality
func TestLookupBasic(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table">
'10.0.0.1': 'host1'
'10.0.0.2': 'host2'
'10.0.0.3': 'host3'
</lookup>

<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}
 hostname {{ ip | lookup("ip_table") }}
</group>`

	data := `interface Loopback0
 ip address 10.0.0.1/24
interface Vlan100
 ip address 10.0.0.2/24
interface Vlan200
 ip address 10.0.0.4/24
`

	RunComparison(t, "lookup_basic", template, data, nil, nil)
}

// TestLookupYAML tests YAML lookup table
func TestLookupYAML(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table" load="yaml">
'10.0.0.1': 'host1'
'10.0.0.2': 'host2'
</lookup>

<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}
 hostname {{ ip | lookup("ip_table") }}
</group>`

	data := `interface Loopback0
 ip address 10.0.0.1/24
`

	RunComparison(t, "lookup_yaml", template, data, nil, nil)
}

// TestLookupJSON tests JSON lookup table
func TestLookupJSON(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table" load="json">
{"10.0.0.1": "host1", "10.0.0.2": "host2"}
</lookup>

<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}
 hostname {{ ip | lookup("ip_table") }}
</group>`

	data := `interface Loopback0
 ip address 10.0.0.1/24
`

	RunComparison(t, "lookup_json", template, data, nil, nil)
}

// TestLookupReverse tests reverse lookup
func TestLookupReverse(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table">
'10.0.0.1': 'host1'
'10.0.0.2': 'host2'
</lookup>

<group name="interfaces">
interface {{ interface }}
 hostname {{ hostname }}
 ip {{ hostname | rlookup("ip_table") }}
</group>`

	data := `interface Loopback0
 hostname host1
interface Vlan100
 hostname host2
`

	RunComparison(t, "lookup_reverse", template, data, nil, nil)
}

// TestLookupGlobPattern tests glob pattern lookup
func TestLookupGlobPattern(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="domain_table">
'*.example.com': 'internal'
'*.external.com': 'external'
'host.example.com': 'special'
</lookup>

<group name="hosts">
hostname {{ hostname }}
domain_type {{ hostname | gpvlookup("domain_table") }}
</group>`

	data := `hostname host.example.com
hostname server.external.com
hostname test.example.com
`

	RunComparison(t, "lookup_glob_pattern", template, data, nil, nil)
}

// TestLookupGroupFunction tests lookup in group function
func TestLookupGroupFunction(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table">
'10.0.0.1': 'host1'
'10.0.0.2': 'host2'
</lookup>

<group name="interfaces" functions="lookup('ip', name='ip_table', add_field='hostname')">
interface {{ interface }}
 ip address {{ ip }}
</group>`

	data := `interface Loopback0
 ip address 10.0.0.1/24
interface Vlan100
 ip address 10.0.0.2/24
`

	RunComparison(t, "lookup_group_function", template, data, nil, nil)
}

// TestLookupWithUpdate tests lookup with update option
func TestLookupWithUpdate(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="ip_table">
'10.0.0.1': {'hostname': 'host1', 'site': 'dc1'}
'10.0.0.2': {'hostname': 'host2', 'site': 'dc2'}
</lookup>

<group name="interfaces" functions="lookup('ip', name='ip_table', update=True)">
interface {{ interface }}
 ip address {{ ip }}
</group>`

	data := `interface Loopback0
 ip address 10.0.0.1/24
`

	RunComparison(t, "lookup_with_update", template, data, nil, nil)
}

// TestLookupMultipleValues tests lookup with multiple values
func TestLookupMultipleValues(t *testing.T) {
	requirePythonTTP(t)

	template := `<lookup name="vlan_table">
'100': ['port1', 'port2']
'200': ['port3', 'port4']
</lookup>

<group name="vlans">
vlan {{ vlan }}
ports {{ vlan | lookup("vlan_table") }}
</group>`

	data := `vlan 100
vlan 200
`

	RunComparison(t, "lookup_multiple_values", template, data, nil, nil)
}

// TestLookupAddFieldNamesVariable: TTP adds lookup's add_field field after
// the variable's own value (new_field), so an add_field naming the variable
// itself, or one before it on the line, gets the table's value (#570
// review).
func TestLookupAddFieldNamesVariable(t *testing.T) {
	requirePythonTTP(t)
	const lookup = "<lookup name=\"route_codes\" load=\"python\">\n{\"L\": \"local\", \"C\": \"connected\"}\n</lookup>\n"
	const data = "C        192.0.2.0/24 is directly connected, Gi0/0\nL        192.0.2.1/32 is directly connected, Gi0/0\nX        192.0.2.2/32 is directly connected, Gi0/0\n"
	cases := map[string]string{
		"own_name":    `{{ code | re("[A-Z]+") | lookup("route_codes", add_field="code") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`,
		"earlier_var": `{{ code | re("[A-Z]+") }} {{ prefix | PREFIX }} is directly connected, {{ interface | lookup("route_codes", add_field="code") }}`,
		"later_var":   `{{ code | re("[A-Z]+") | lookup("route_codes", add_field="prefix") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`,
		"rlookup_own": `{{ code | re("[A-Z]+") | rlookup("route_codes", add_field="code") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`,
		"two_lookups": `{{ code | re("[A-Z]+") | lookup("route_codes", add_field="code") | lookup("route_codes", add_field="p") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`,
	}
	for name, row := range cases {
		t.Run(name, func(t *testing.T) {
			RunComparison(t, "lookup_add_field_"+name, lookup+"<group name=\"routes*\">\n"+row+"\n</group>", data, nil, nil)
		})
	}
	t.Run("gpvlookup_own", func(t *testing.T) {
		const globs = "<lookup name=\"kinds\" load=\"python\">\n{\"connected\": [\"C*\"], \"local\": [\"L*\"]}\n</lookup>\n"
		row := `{{ code | re("[A-Z]+") | gpvlookup("kinds", add_field="code") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`
		RunComparison(t, "lookup_add_field_gpvlookup_own", globs+"<group name=\"routes*\">\n"+row+"\n</group>", data, nil, nil)
	})
}

// TestLookupAddFieldUnderscoreChild: TTP merges a child group named "_"
// into its parent's record, so its variable replaces an add_field of the
// same name (gate 1 refuses the form; #570 review 2).
func TestLookupAddFieldUnderscoreChild(t *testing.T) {
	requirePythonTTP(t)
	const lookup = "<lookup name=\"route_codes\" load=\"python\">\n{\"L\": \"local\", \"C\": \"connected\"}\n</lookup>\n"
	const data = "C        192.0.2.0/24 is directly connected, Gi0/0\n via 198.51.100.1\nL        192.0.2.1/32 is directly connected, Gi0/0\n"
	const row = `{{ code | re("[A-Z]+") | lookup("route_codes", add_field="det") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}`
	cases := map[string]string{
		"child":        "<group name=\"_\">\n via {{ det | IP }}\n</group>\n",
		"nested_child": "<group name=\"_\">\n<group name=\"_\">\n via {{ det | IP }}\n</group>\n</group>\n",
	}
	for name, child := range cases {
		t.Run(name, func(t *testing.T) {
			RunComparison(t, "lookup_add_field_underscore_"+name, lookup+"<group name=\"routes*\">\n"+row+"\n"+child+"</group>", data, nil, nil)
		})
	}
}
