package gottp

import (
	"strings"
	"testing"
)

// A match function given a value or an argument that isn't a string (an
// int after to_int, a list after to_list, an ipaddress object after to_ip,
// a None or int argument) fails the parse where Python TTP 0.10.1 raises
// (#326, #324, #325, #327). Each message is TTP's, checked against TTP
// 0.10.1; the repros can't hold an exception.
func TestMatchFunctionPythonValueRaises(t *testing.T) {
	g := func(line string) string { return "<group name=\"g\">\n" + line + "\n</group>" }
	for _, tt := range []struct {
		name, tpl, data, want string
	}{
		// #326: values that aren't strings.
		{"exclude of an int", g(`v {{ v | to_int | exclude("x") }}`), "v 3\n", "TypeError: argument of type 'int' is not iterable"},
		{"contains of a float", g(`v {{ v | to_float | contains("x") }}`), "v 3\n", "TypeError: argument of type 'float' is not iterable"},
		{"contains_re of a list", g(`v {{ v | to_list | contains_re("x") }}`), "v 3\n", "TypeError: expected string or bytes-like object, got 'list'"},
		{"startswith_re of an int", g(`v {{ v | to_int | startswith_re("x") }}`), "v 3\n", "TypeError: expected string or bytes-like object, got 'int'"},
		{"isdigit of an int", g("v {{ v | to_int | isdigit }}"), "v 3\n", "AttributeError: 'int' object has no attribute 'strip'"},
		{"uptimeparse of an int", g("v {{ v | to_int | uptimeparse }}"), "v 3\n", "TypeError: expected string or bytes-like object, got 'int'"},
		{"replaceall of a list", g(`v {{ v | to_list | replaceall("y", "3") }}`), "v 3\n", "AttributeError: 'list' object has no attribute 'replace'"},
		{"unrange of an int", g(`v {{ v | to_int | unrange("-", ",") }}`), "v 3\n", "TypeError: argument of type 'int' is not iterable"},
		{"item of an int", g("v {{ v | to_int | item(0) }}"), "v 3\n", "TypeError: object of type 'int' has no len()"},
		{"resub of a float", g(`v {{ v | to_float | resub("3", "X") }}`), "v 3\n", "TypeError: expected string or bytes-like object, got 'float'"},
		{"truncate of an int", g("v {{ v | to_int | truncate(1) }}"), "v 3\n", "AttributeError: 'int' object has no attribute 'split'"},
		// #326: arguments that aren't strings.
		{"exclude of an int argument", g("v {{ v | exclude(1) }}"), "v abc\n", "TypeError: 'in <string>' requires string as left operand, not int"},
		{"contains of None", g("v {{ v | contains(None) }}"), "v abc\n", "TypeError: 'in <string>' requires string as left operand, not NoneType"},
		{"contains_re of an int", g("v {{ v | contains_re(1) }}"), "v abc\n", "TypeError: first argument must be string or compiled pattern"},
		{"sformat of an int", g("v {{ v | sformat(1) }}"), "v abc\n", "AttributeError: 'int' object has no attribute 'format'"},
		{"equal of a list", g("v {{ v | equal([1]) }}"), "v abc\n", "TypeError: unhashable type: 'list'"},
		{"record of a list", g("v {{ v | record([1]) }}"), "v abc\n", "TypeError: unhashable type: 'list'"},
		{"item of text", g(`v {{ v | item("x") }}`), "v abc\n", "ValueError: invalid literal for int() with base 10: 'x'"},
		{"item of None", g("v {{ v | item(None) }}"), "v abc\n", "TypeError: int() argument must be a string, a bytes-like object or a real number, not 'NoneType'"},
		{"resub of an int pattern", g(`v {{ v | resub(1, "X") }}`), "v abc\n", "TypeError: first argument must be string or compiled pattern"},
		{"resub of an int replacement", g(`v {{ v | resub("a", 1) }}`), "v abc\n", "TypeError: decoding to str: need a bytes-like object, int found"},
		{"replaceall of an int", g("v {{ v | replaceall(1) }}"), "v abc\n", "TypeError: replace() argument 1 must be str, not int"},
		{"unrange of an int joinchar", g(`v {{ v | unrange("-", 1) }}`), "v 1-3\n", "TypeError: must be str or None, not int"},
		{"join of an int", g("v {{ v | to_list | join(1) }}"), "v abc\n", "AttributeError: 'int' object has no attribute 'join'"},
		// #324: ipaddress objects.
		{"contains of an address", g(`v {{ v | to_ip | contains("1") }}`), "v 10.0.0.1\n", "TypeError: argument of type 'IPv4Address' is not iterable"},
		{"isdigit of an interface", g("v {{ v | PHRASE | to_ip | isdigit }}"), "v 10.0.0.1 255.0.0.0\n", "AttributeError: 'IPv4Interface' object has no attribute 'strip'"},
		{"greaterthan of an address", g(`v {{ v | to_ip | greaterthan("5") }}`), "v 10.0.0.1\n", "AttributeError: 'IPv4Address' object has no attribute 'strip'"},
		{"lessthan of an IPv6 address", g(`v {{ v | to_ip | lessthan("5") }}`), "v fe80::1\n", "AttributeError: 'IPv6Address' object has no attribute 'strip'"},
		{"greaterthan of a network", g(`v {{ v | to_net | greaterthan("5") }}`), "v 10.0.0.0/8\n", "AttributeError: 'IPv4Network' object has no attribute 'strip'"},
		{"greaterthan after an address's missing prefixlen", g(`v {{ v | to_ip | prefixlen | greaterthan("5") }}`), "v 10.0.0.1\n", "AttributeError: 'IPv4Address' object has no attribute 'strip'"},
		{"to_int of a network", g("v {{ v | to_net | to_int }}"), "v 10.0.0.0/8\n", "TypeError: int() argument must be a string, a bytes-like object or a real number, not 'IPv4Network'"},
		{"to_net with host bits", g("v {{ v | to_net }}"), "v 10.0.0.1/8\n", "ValueError: 10.0.0.1/8 has host bits set"},
		{"to_net of text", g("v {{ v | to_net }}"), "v abc\n", "ValueError: 'abc' does not appear to be an IPv4 or IPv6 network"},
		{"to_ip ipv4 of text", g(`v {{ v | to_ip("ipv4") }}`), "v abc\n", "AddressValueError: Expected 4 octets in 'abc'"},
		{"to_ip ipv4 octet", g(`v {{ v | to_ip("ipv4") }}`), "v 10.0.0.300\n", "AddressValueError: Octet 300 (> 255) not permitted in '10.0.0.300'"},
		{"to_net ipv6 of IPv4", g(`v {{ v | to_net("ipv6") }}`), "v 10.0.0.0/8\n", "AddressValueError: At least 3 parts expected in '10.0.0.0'"},
		{"supernet of a big diff", g("v {{ v | to_net | supernet(prefixlen_diff=9) }}"), "v 10.0.0.0/8\n", "ValueError: current prefixlen is 8, cannot have a prefixlen_diff of 9"},
		// #325: cidr_match.
		{"cidr_match of text", g(`v {{ v | cidr_match("abc") }}`), "v 10.0.0.1\n", "ValueError: 'abc' does not appear to be an IPv4 or IPv6 network"},
		{"cidr_match with host bits", g(`v {{ v | cidr_match("10.0.0.1/8") }}`), "v 10.0.0.1\n", "ValueError: 10.0.0.1/8 has host bits set"},
		{"cidr_match of a list", g("v {{ v | cidr_match([1]) }}"), "v 10.0.0.1\n", "TypeError: unhashable type: 'list'"},
		{"ip_info of a scoped IPv6 address", g("v {{ v | to_ip | ip_info }}"), "v fe80::1%eth0\n", "AddressValueError: Only hex digits permitted in '1%eth0' in 'fe80::1%eth0'"},
		// The lookups' table name and value.
		{"lookup of a list", "<lookup name=\"t\" load=\"python\">\na = \"x\"\n</lookup>\n" + g(`v {{ v | to_list | lookup("t") }}`), "v a\n", "TypeError: unhashable type: 'list'"},
		{"lookup of an int name", "<lookup name=\"t\" load=\"python\">\na = \"x\"\n</lookup>\n" + g("v {{ v | lookup(1) }}"), "v a\n", "AttributeError: 'int' object has no attribute 'split'"},
		{"rlookup of None", "<lookup name=\"t\" load=\"python\">\na = \"x\"\n</lookup>\n" + g("v {{ v | rlookup(None) }}"), "v a\n", "AttributeError: 'NoneType' object has no attribute 'split'"},
		{"gpvlookup of a template= int", "<lookup name=\"t\" load=\"python\">\na = \"x\"\n</lookup>\n" + g("v {{ v | lookup(template=2) }}"), "v a\n", "AttributeError: 'int' object has no attribute 'split'"},
		// count's and prepend's variables.
		{"count of a list", g("v {{ v | count([1]) }}"), "v a\n", "TypeError: unhashable type: 'list'"},
		{"count of a list variable", "<vars>\nL = [1]\n</vars>\n" + g(`v {{ v | count("L") }}`), "v a\n", "TypeError: 'int' object is not iterable"},
		{"prepend of a list variable", "<vars>\nL = [1]\n</vars>\n" + g(`v {{ v | prepend("L") }}`), "v a\n", "TypeError: can only concatenate list (not \"str\") to list"},
		// #327: arguments TTP reads as text.
		{"item of a variable name", "<vars>\nN = \"1\"\n</vars>\n" + g("v {{ v | item(N) }}"), "v abc\n", "ValueError: invalid literal for int() with base 10: 'N'"},
		{"append of a list variable", "<vars>\nL = [\"a\"]\n</vars>\n" + g("v {{ v | append(L) }}"), "v abc\n", "TypeError: can only concatenate str (not \"list\") to str"},
		{"unrange of a literal joinchar", "<vars>\nV = \"-\"\n</vars>\n" + g(`v {{ v | unrange("-", V) }}`), "v abc-def\n", "ValueError: invalid literal for int() with base 10: 'abc'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePython(t, tt.tpl, tt.data)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// An ipaddress attribute or method gottp doesn't port fails the parse
// without claiming TTP's parse fails; a class without it keeps the value,
// as TTP's AttributeError does.
func TestMatchIPAddressNotPorted(t *testing.T) {
	g := func(line string) string { return "<group name=\"g\">\n" + line + "\n</group>" }
	_, err := parsePython(t, g("v {{ v | to_net | hosts }}"), "v 10.0.0.0/30\n")
	if err == nil || !strings.Contains(err.Error(), "gottp doesn't port") || strings.Contains(err.Error(), "Python TTP's parse fails") {
		t.Errorf("hosts: error = %v", err)
	}
	res, err := parsePython(t, g("v {{ v | to_ip | hosts }}"), "v 10.0.0.1\n")
	if err != nil {
		t.Fatalf("hosts of an address: %v", err)
	}
	if got, want := mustJSON(t, res), `[[{"g":{"v":"10.0.0.1"}}]]`; got != want {
		t.Errorf("hosts of an address = %s, want %s", got, want)
	}
}

// A string argument naming a template variable that TTP reads as text
// warns at compile time: gottp read the variable's value before v0.3
// (#327).
func TestMatchArgumentVariableWarning(t *testing.T) {
	for _, tt := range []struct {
		name, call string
		warn       bool
	}{
		{"unrange", `unrange(V, ",")`, true},
		{"join", "join(V)", true},
		{"item", "item(N)", true},
		{"replaceall string variable", `replaceall("X", V)`, true},
		{"replaceall replacement", `replaceall(V, L)`, true},
		{"replaceall list variable", `replaceall("X", L)`, false},
		{"contains", "contains(V)", false},
		{"append", "append(V)", false},
		{"greaterthan", "greaterthan(N)", false},
		{"macro", "macro(V)", false},
		{"literal", `unrange("-", ",")`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser()
			tpl := "<vars>\nV = \"-\"\nN = \"1\"\nL = [\"a\"]\n</vars>\n<group name=\"g\">\nv {{ v | ORPHRASE | " + tt.call + " }}\n</group>"
			if err := p.AddTemplate(tpl); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, w := range p.GetWarnings() {
				if strings.Contains(w, "since v0.3") {
					found = true
				}
			}
			if found != tt.warn {
				t.Errorf("warning = %v, want %v (warnings: %q)", found, tt.warn, p.GetWarnings())
			}
		})
	}
}

// rlookup and gpvlookup take a table's keys in its written order, which
// gottp knows for a dict written inside a python, yaml or json lookup but
// not for a lookup's top level or an ini section. When more than one key
// matches and their order changes the result, the parse fails rather
// than guess (#328).
func TestReverseLookupKeyOrder(t *testing.T) {
	ini := "<lookup name=\"loc\" load=\"ini\">\n[c]\nmel = Melbourne\nel = Elsewhere\n</lookup>\n"
	g := func(line string) string { return "<group name=\"g\">\n" + line + "\n</group>" }
	_, err := parsePython(t, ini+g(`v {{ v | rlookup("loc.c") }}`), "v xmelx\n")
	if err == nil || !strings.Contains(err.Error(), "more than one key of the table matches") {
		t.Errorf("rlookup with two matching ini keys: error = %v", err)
	}
	res, err := parsePython(t, ini+g(`v {{ v | rlookup("loc.c") }}`), "v elk\n")
	if err != nil {
		t.Fatalf("rlookup with one matching key: %v", err)
	}
	if got, want := mustJSON(t, res), `[[{"g":{"v":"Elsewhere"}}]]`; got != want {
		t.Errorf("rlookup = %s, want %s", got, want)
	}
	// A python dict keeps its order: the first written key wins, as in TTP.
	py := "<lookup name=\"d\" load=\"python\">\nn = {\"Z\": [\"a*\"], \"A\": [\"ab*\"]}\n</lookup>\n"
	res, err = parsePython(t, py+g(`v {{ v | gpvlookup("d.n") }}`), "v abc\n")
	if err != nil {
		t.Fatalf("gpvlookup: %v", err)
	}
	if got, want := mustJSON(t, res), `[[{"g":{"v":["Z"]}}]]`; got != want {
		t.Errorf("gpvlookup = %s, want %s", got, want)
	}
}

// A set() on a line without text is a group default whose value TTP's
// extract_set reads as the first positional argument: a call without one
// fails TTP's template load with IndexError, and gottp's compile (#329).
func TestTextlessSetWithoutValue(t *testing.T) {
	for _, tt := range []struct{ call, want string }{
		{`set(value="x")`, "IndexError: tuple index out of range"},
		{`set(match_line="z")`, "IndexError: tuple index out of range"},
		{"set(foo=1)", "IndexError: tuple index out of range"},
		{"set", "IndexError: list index out of range"},
		{"set()", "IndexError: list index out of range"},
		{"set( )", "IndexError: tuple index out of range"},
	} {
		p := NewParser()
		err := p.AddTemplate("<group name=\"g\">\ni {{ n }}\n{{ f | " + tt.call + " }}\n</group>")
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want one containing %q", tt.call, err, tt.want)
		}
	}
	res, err := parsePython(t, "<group name=\"g\">\ni {{ n }}\n{{ f | set(\"x\") }}\n</group>", "i 1\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustJSON(t, res), `[[{"g":{"f":"x","n":"1"}}]]`; got != want {
		t.Errorf("result = %s, want %s", got, want)
	}
}

// A match variable's chain() is read when the template is built, as TTP
// builds it: it sees the parser's variables given before the template
// (TTP's vars= and add_vars before add_template), and not the ones added
// after it, which TTP's chain doesn't see either (#357).
func TestMatchChainParserVars(t *testing.T) {
	tpl := "<group name=\"g\">\na {{ x | chain(\"ch\") }}\n {{ z | set(\"v\") }}\n</group>"
	vars := Vars{"ch": `record("v")`}
	run := func(p *PythonParser, addAfter bool) string {
		t.Helper()
		if err := p.AddTemplate(tpl); err != nil {
			t.Fatal(err)
		}
		if addAfter {
			p.AddVars(vars)
		}
		if err := p.AddInput("a 1", "Default_Input"); err != nil {
			t.Fatal(err)
		}
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		return mustJSON(t, p.Result())
	}
	// Python TTP 0.10.1: [[{'g': {'x': '1', 'z': '1'}}]] for vars= and
	// add_vars before add_template, [[{'g': {'x': '1', 'z': 'v'}}]] for
	// add_vars after it.
	if got, want := run(NewParserWithOptions(&ParserOptions{Vars: vars}), false), `[[{"g":{"x":"1","z":"1"}}]]`; got != want {
		t.Errorf("ParserOptions.Vars: %s, want %s", got, want)
	}
	before := NewParser()
	before.AddVars(vars)
	if got, want := run(before, false), `[[{"g":{"x":"1","z":"1"}}]]`; got != want {
		t.Errorf("AddVars before AddTemplate: %s, want %s", got, want)
	}
	if got, want := run(NewParser(), true), `[[{"g":{"x":"1","z":"v"}}]]`; got != want {
		t.Errorf("AddVars after AddTemplate: %s, want %s", got, want)
	}
}

// replaceall with a dict variable runs its replacements in the order the
// dict is written in TTP, which gottp doesn't keep (#369): keys whose texts
// don't overlap give TTP's result, and a result the order changes fails
// the parse.
func TestReplaceallDictOrder(t *testing.T) {
	vars := "<vars>\nD = {\"Z\": [\"xy\"], \"A\": [\"x\"]}\nE = {\"Z\": [\"ab\"], \"A\": \"cd\"}\n</vars>\n"
	g := func(line string) string { return vars + "<group name=\"g\">\n" + line + "\n</group>" }
	_, err := parsePython(t, g(`v {{ v | replaceall("D") }}`), "v xy\n")
	if err == nil || !strings.Contains(err.Error(), "the result may depend on the order of the dict's keys") {
		t.Errorf("replaceall with overlapping texts: error = %v", err)
	}
	for data, want := range map[string]string{"v q\n": "q", "v abcd\n": "ZA"} {
		name := "D"
		if data == "v abcd\n" {
			name = "E"
		}
		res, err := parsePython(t, g(`v {{ v | replaceall("`+name+`") }}`), data)
		if err != nil {
			t.Fatalf("replaceall(%q) on %q: %v", name, data, err)
		}
		if got, want := mustJSON(t, res), `[[{"g":{"v":"`+want+`"}}]]`; got != want {
			t.Errorf("replaceall(%q) on %q = %s, want %s", name, data, got, want)
		}
	}
}

// cidr_match(True) reads True as the int 1, as Python's ip_network does:
// the network 0.0.0.1/32.
func TestCidrMatchBool(t *testing.T) {
	tpl := "<group name=\"g\">\nv {{ v | cidr_match(True) }}\n</group>"
	for data, want := range map[string]string{"v 0.0.0.1\n": `[[{"g":{"v":"0.0.0.1"}}]]`, "v 10.0.0.1\n": `[[{}]]`} {
		res, err := parsePython(t, tpl, data)
		if err != nil {
			t.Fatalf("%q: %v", data, err)
		}
		if got := mustJSON(t, res); got != want {
			t.Errorf("%q: result = %s, want %s", data, got, want)
		}
	}
}
