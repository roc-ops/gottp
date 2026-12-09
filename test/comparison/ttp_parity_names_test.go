package comparison

import (
	"strings"
	"testing"
)

// runBothFail checks that Python TTP and gottp both fail on template and
// data, and that each error holds want (the Python exception's text).
func runBothFail(t *testing.T, template, data, want string) {
	t.Helper()
	requirePythonTTP(t)
	_, pyErr := runPythonTTP(template, data, nil, nil)
	if pyErr == nil {
		t.Fatalf("Python TTP doesn't fail")
	}
	if !strings.Contains(pyErr.Error(), want) {
		t.Fatalf("Python TTP fails with %v, want %q", pyErr, want)
	}
	res, goErr := runGoTTP(template, data, nil, nil)
	if goErr == nil {
		t.Fatalf("gottp doesn't fail, as Python TTP does (%v); it gives %v", pyErr, res)
	}
	if !strings.Contains(goErr.Error(), want) {
		t.Fatalf("gottp fails with %v, want %q", goErr, want)
	}
}

// TestFunctionNamedVariables compares match variables named like the
// functions in TTP's extract_functions table (#779). TTP 0.10.1 looks the
// variable's name up in that table, so {{ default }} runs default() with no
// arguments, {{ re }} re(), {{ default("x") }} default("x"), and so on.
func TestFunctionNamedVariables(t *testing.T) {
	requirePythonTTP(t)
	const vrfs = "vrf red rd 65000:1\nvrf blue rd re\nvrf green\n"
	tests := []struct {
		name, template, data string
	}{
		{"default_name_no_match", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ default }}\n</group>", "something else\n"},
		{"default_name_other_line", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ default }}\n</group>", "vrf red\nvrf blue\n rd 65000:2\n"},
		{"default_name_same_line", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ default }}\n</group>", vrfs},
		{"default_name_top_level", "vrf {{ name }} rd {{ default }}", "foo\n"},
		{"default_name_nested_group", "<group name=\"vrfs*\">\nvrf {{ name }}\n<group name=\"x\">\n rd {{ default }}\n</group>\n</group>", "vrf red\n"},
		{"default_name_group_default", "<group name=\"vrfs*\" default=\"Q\">\nvrf {{ name }}\n rd {{ default }}\n</group>", "vrf red\n"},
		{"default_name_to_int", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ default | to_int }}\n</group>", "vrf red\n"},
		{"default_name_with_default", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ default | default(\"z\") }}\n</group>", "vrf red\nvrf blue\n rd 1\n"},
		// The default() a name runs gives the group default only: the
		// variable keeps TTP's WORD regex, which a written default()
		// widens in gottp (#64).
		{"default_name_word_regex", "<group name=\"g*\">\nitem {{ id }} {{ default }}\nitem {{ id }}\n</group>", "item 1 alpha\nitem 2\n"},
		{"default_name_between_words", "<group name=\"l*\">\n{{ n }} {{ dev }} mtu {{ mtu }} group {{ default }} qlen {{ q }}\n{{ n }} {{ dev }} mtu {{ mtu }} {{ mode }} group {{ g }} qlen {{ q }}\n</group>", "1: lo: mtu 65536 group default qlen 1000\n2: eth0: mtu 1500 DEFAULT group default qlen 1000\n3: eth1: mtu 1500 group\n"},
		{"default_call", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ default(\"z\") }}\n</group>", "vrf red\nvrf blue\n rd 1\n"},
		{"default_name_upper_case", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ Default }}\n</group>", "vrf red\n"},
		{"set_name_text_line", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ set }}\n</group>", "vrf red rd\n"},
		// After a capturing variable, {{ set }} is {{ set | set }}, which
		// is the gottp extension of a set() TTP's binding rejects (#154,
		// #352, KNOWN_DIFFERENCES): gottp matches "vrf red rd 65000:1",
		// where TTP's regex ends at the variable.
		{"set_call", "<group name=\"vrfs*\">\nvrf {{ name }}\n shutdown {{ set(\"z\") }}\n</group>", "vrf red\n shutdown\nvrf blue\n"},
		{"re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ re }}\n</group>", vrfs},
		{"re_name_alone", "<group name=\"vrfs*\">\nvrf {{ name }}\n {{ re }}\n</group>", "vrf red\n foo\nvrf blue\n"},
		{"re_name_top_level", "vrf {{ name }} rd {{ re }}", vrfs},
		{"re_name_upper", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ re | upper }}\n</group>", vrfs},
		{"re_name_template_variable", "<vars>\nre = \"\\\\d+\"\n</vars>\n<group name=\"vrfs*\">\nvrf {{ name }} rd {{ re }}\n</group>", "vrf red rd ab\nvrf blue rd 12\n"},
		{"re_name_digit", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ re | DIGIT }}\n</group>", "vrf red rd 12\nvrf blue rd re\n"},
		{"re_call", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ re(\"DIGIT\") }}\n</group>", "vrf red rd 12\nvrf blue rd re\n"},
		{"contains_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ contains }}\n</group>", vrfs},
		{"contains_name_alone", "<group name=\"vrfs*\">\nvrf {{ name }}\n {{ contains }}\n</group>", "vrf red\n foo\nvrf blue\n"},
		{"contains_name_template_variable", "<vars>\ncontains = \"x\"\n</vars>\n<group name=\"vrfs*\">\nvrf {{ name }} rd {{ contains }}\n</group>", "vrf red rd ab\n"},
		{"equal_call", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ equal(\"12\") }}\n</group>", "vrf red rd 12\nvrf blue rd re\n"},
		{"equal_name_no_match", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ equal }}\n</group>", "vrf red\nvrf blue\n"},
		{"sformat_name_no_match", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ sformat }}\n</group>", "vrf red\nvrf blue\n"},
		{"joinmatches_name", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ joinmatches }}\n</group>", "vrf red\n rd 1\n rd 2\n"},
		{"joinmatches_name_same_line", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ joinmatches }}\n</group>", vrfs},
		{"columns_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ columns }}\n</group>", vrfs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, tt.data, nil, nil)
		})
	}
}

// TestFunctionNamedVariablesFail compares the function-named variables on
// which Python TTP 0.10.1 fails (#779): chain() without a variable fails
// to load the template, a set() without a value on a line without text
// too, and a function that needs an argument fails the parse when a line
// matches.
func TestFunctionNamedVariablesFail(t *testing.T) {
	const vrfs = "vrf red rd 65000:1\n"
	tests := []struct {
		name, template, data, want string
	}{
		{"chain_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ chain }}\n</group>", vrfs, "IndexError: list index out of range"},
		{"chain_name_no_match", "<group name=\"vrfs*\">\nvrf {{ name }}\n rd {{ chain }}\n</group>", "vrf red\n", "IndexError: list index out of range"},
		{"chain_name_template_variable", "<vars>\nchain = \"upper\"\n</vars>\n<group name=\"vrfs*\">\nvrf {{ name }} rd {{ chain }}\n</group>", vrfs, "IndexError: list index out of range"},
		{"chain_function_no_argument", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ x | chain }}\n</group>", vrfs, "IndexError: list index out of range"},
		{"set_name_alone", "<group name=\"vrfs*\">\nvrf {{ name }}\n {{ set }}\n</group>", "vrf red\n foo\n", "IndexError: list index out of range"},
		{"set_name_text_only_line", "<group name=\"vrfs*\">\nvrf {{ name }}\n shutdown {{ set }}\n</group>", "vrf red\n shutdown\n", "set_func() missing 1 required positional argument: 'value'"},
		{"equal_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ equal }}\n</group>", vrfs, "equal() missing 1 required positional argument: 'value'"},
		{"notequal_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ notequal }}\n</group>", vrfs, "notequal() missing 1 required positional argument: 'value'"},
		{"exclude_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ exclude }}\n</group>", vrfs, "exclude() missing 1 required positional argument: 'pattern'"},
		{"sformat_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ sformat }}\n</group>", vrfs, "sformat() missing 1 required positional argument: 'string'"},
		{"contains_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ contains_re }}\n</group>", vrfs, "contains_re() missing 1 required positional argument: 'pattern'"},
		{"startswith_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ startswith_re }}\n</group>", vrfs, "startswith_re() missing 1 required positional argument: 'pattern'"},
		{"endswith_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ endswith_re }}\n</group>", vrfs, "endswith_re() missing 1 required positional argument: 'pattern'"},
		{"notstartswith_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ notstartswith_re }}\n</group>", vrfs, "notstartswith_re() missing 1 required positional argument: 'pattern'"},
		{"notendswith_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ notendswith_re }}\n</group>", vrfs, "notendswith_re() missing 1 required positional argument: 'pattern'"},
		{"exclude_re_name", "<group name=\"vrfs*\">\nvrf {{ name }} rd {{ exclude_re }}\n</group>", vrfs, "exclude_re() missing 1 required positional argument: 'pattern'"},
		{"equal_name_top_level", "vrf {{ name }} rd {{ equal }}", vrfs, "equal() missing 1 required positional argument: 'value'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runBothFail(t, tt.template, tt.data, tt.want)
		})
	}
}

// TestRepeatedVariableOnLine compares a line that captures the same
// variable twice (#781): Python's re fails TTP's parse with "redefinition
// of group name".
func TestRepeatedVariableOnLine(t *testing.T) {
	const routes = "route 192.0.2.0/24 via 198.51.100.1 or 198.51.100.2\n"
	tests := []struct {
		name, template, data string
	}{
		{"repeated_group", "<group name=\"routes*\">\nroute {{ prefix }} via {{ hop }} or {{ hop }}\n</group>", routes},
		{"repeated_top_level", "route {{ prefix }} via {{ hop }} or {{ hop }}", routes},
		{"repeated_with_functions", "<group name=\"routes*\">\nroute {{ prefix }} via {{ hop | IP }} or {{ hop | upper }}\n</group>", routes},
		{"repeated_no_match", "<group name=\"routes*\">\nroute {{ prefix }} via {{ hop }} or {{ hop }}\n</group>", "nothing here\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runBothFail(t, tt.template, tt.data, "redefinition of group name 'hop'")
		})
	}
}

// TestDuplicateAttribute compares a tag with an attribute written twice
// (#782): it isn't well-formed XML, and TTP fails to load the template.
func TestDuplicateAttribute(t *testing.T) {
	const body = "interface {{ interface }}\n mtu {{ mtu }}\n speed {{ speed }}\n"
	const group = "<group name=\"i*\">\n" + body + "</group>"
	const data = "interface Gi1\n mtu 1500\n speed 100\n"
	tests := []struct {
		name, template string
	}{
		{"group_del", "<group name=\"i*\" del=\"mtu\" del=\"speed\">\n" + body + "</group>"},
		{"group_name", "<group name=\"a*\" name=\"b*\">\n" + body + "</group>"},
		{"nested_group", "<group name=\"i*\">\ninterface {{ interface }}\n<group name=\"m\" method=\"table\" method=\"group\">\n mtu {{ mtu }}\n</group>\n</group>"},
		{"template", "<template results=\"per_template\" results=\"per_input\">\n" + group + "\n</template>"},
		{"vars", "<vars name=\"v\" name=\"w\">\nx = 1\n</vars>\n" + group},
		{"input", "<input name=\"a\" load=\"text\" load=\"python\">\nfoo\n</input>\n" + group},
		{"output", "<output format=\"json\" format=\"yaml\"/>\n" + group},
		{"macro", "<macro name=\"x\" name=\"y\">\ndef f(data):\n    return data\n</macro>\n" + group},
		{"lookup", "<lookup name=\"a\" name=\"b\" load=\"csv\">\nk,v\n1,2\n</lookup>\n" + group},
		{"doc", "<doc name=\"a\" name=\"b\">\nhi\n</doc>\n" + group},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runBothFail(t, tt.template, data, "duplicate attribute")
		})
	}
}

// TestChainNamedVariable compares {{ chain("v") }}, a variable named chain
// written as a call (#779): TTP runs chain("v"), which brings in the
// functions of template variable v, as {{ x | chain("v") }} does.
func TestChainNamedVariable(t *testing.T) {
	requirePythonTTP(t)
	const data = "vrf red\n rd abc\nvrf blue\n rd 123\nvrf green\n rd xyz\n"
	tmpl := func(cv, line string) string {
		return "<vars>\ncv = \"" + cv + "\"\n</vars>\n<group name=\"g*\">\nvrf {{ name }}\n" + line + "\n</group>"
	}
	const rd = " rd {{ chain(\"cv\") }}"
	tests := []struct {
		name, template, data string
	}{
		{"chain_call_upper", tmpl("upper", rd), data},
		{"chain_call_re", tmpl("re('DIGIT')", rd), data},
		{"chain_call_pattern", tmpl("DIGIT", rd), data},
		{"chain_call_contains", tmpl("contains('b')", rd), data},
		{"chain_call_default", tmpl("default('zz')", rd), "vrf red\n rd abc\nvrf blue\n"},
		{"chain_call_then_function", tmpl("upper", " rd {{ chain(\"cv\") | append(\"!\") }}"), data},
		{"chain_call_missing_variable", tmpl("upper", " rd {{ chain(\"nope\") }}"), data},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RunComparison(t, tt.name, tt.template, tt.data, nil, nil)
		})
	}
	t.Run("chain_call_cycle", func(t *testing.T) {
		runBothFail(t, "<vars>\ncv = \"chain('cw')\"\ncw = \"chain('cv')\"\n</vars>\n<group name=\"g*\">\nvrf {{ name }}\n"+rd+"\n</group>", data, "RecursionError")
	})
}

// TestRepeatedVariableSetOnlyLine compares a line without text that
// captures a variable twice and has an unconditional set() anywhere on it
// (#781): TTP's get_regexes makes no regex for such a line, so nothing
// fails.
func TestRepeatedVariableSetOnlyLine(t *testing.T) {
	for _, line := range []string{
		"{{ a }} {{ a }} {{ b | set(\"x\") }}",
		"{{ b | set(\"x\") }} {{ a }} {{ a }}",
	} {
		t.Run(line, func(t *testing.T) {
			RunComparison(t, "repeated_set_only_line", "<group name=\"g*\">\n"+line+"\n x {{ q }}\n</group>", "r 1 2 3\n x 9\n", nil, nil)
		})
	}
}
