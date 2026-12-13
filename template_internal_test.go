package gottp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/smhook"
)

// parsePython parses data with tpl through the Python-style API. A copy
// of the helper in test/group_function_semantics_test.go.
func parsePython(t *testing.T, tpl, data string) ([]interface{}, error) {
	t.Helper()
	p := NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatalf("AddTemplate: %v", err)
	}
	p.AddInput(data, "Default_Input")
	if err := p.Parse(); err != nil {
		return nil, err
	}
	return p.Result(), nil
}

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

// rlookup and gpvlookup take a table's keys in its written order: gottp
// records it for a <lookup> tag's dicts, its top level and its ini
// sections (#328, #370). A table given in ParseOptions.Lookups has no known
// order: when more than one key matches and their order changes the
// result, the parse fails rather than guess.
func TestReverseLookupKeyOrder(t *testing.T) {
	ini := "<lookup name=\"loc\" load=\"ini\">\n[c]\nmel = Melbourne\nel = Elsewhere\n</lookup>\n"
	g := func(line string) string { return "<group name=\"g\">\n" + line + "\n</group>" }
	for _, tt := range []struct{ name, tpl, data, want string }{
		// Python TTP 0.10.1: the first written key wins.
		{"ini section", ini + g(`v {{ v | rlookup("loc.c") }}`), "v xmelx\n", `[[{"g":{"v":"Melbourne"}}]]`},
		{"one matching key", ini + g(`v {{ v | rlookup("loc.c") }}`), "v elk\n", `[[{"g":{"v":"Elsewhere"}}]]`},
		{"python dict", "<lookup name=\"d\" load=\"python\">\nn = {\"Z\": [\"a*\"], \"A\": [\"ab*\"]}\n</lookup>\n" + g(`v {{ v | gpvlookup("d.n") }}`), "v abc\n", `[[{"g":{"v":["Z"]}}]]`},
		{"python top level", "<lookup name=\"aux\" load=\"python\">\nzz = \"first\"\naa = \"second\"\n</lookup>\n" + g(`v {{ v | rlookup("aux") }}`), "v zzaa\n", `[[{"g":{"v":"first"}}]]`},
		{"yaml top level", "<lookup name=\"aux\" load=\"yaml\">\nzz: first\naa: second\n</lookup>\n" + g(`v {{ v | rlookup("aux") }}`), "v zzaa\n", `[[{"g":{"v":"first"}}]]`},
		{"json top level", "<lookup name=\"aux\" load=\"json\">\n{\"zz\": [\"a*\"], \"aa\": [\"*\"]}\n</lookup>\n" + g(`v {{ v | gpvlookup("aux") }}`), "v ab\n", `[[{"g":{"v":["zz"]}}]]`},
		{"csv top level", "<lookup name=\"aux\" load=\"csv\">\nk,v\nzz,first\naa,second\n</lookup>\n" + g(`v {{ v | rlookup("aux") }}`), "v zzaa\n", `[[{"g":{"v":{"v":"first"}}}]]`},
	} {
		res, err := parsePython(t, tt.tpl, tt.data)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if got := mustJSON(t, res); got != tt.want {
			t.Errorf("%s: result = %s, want %s", tt.name, got, tt.want)
		}
	}

	// A table given to the parse: its order isn't known.
	ct, err := CompileTemplate(g(`v {{ v | rlookup("loc") }}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = ct.Parse(Inputs{"Default_Input": "v xmelx\n"}, nil, &ParseOptions{Lookups: map[string]map[string]interface{}{"loc": {"mel": "Melbourne", "el": "Elsewhere"}}})
	if err == nil || !strings.Contains(err.Error(), "more than one key of the table matches") {
		t.Errorf("rlookup with two matching keys of a ParseOptions.Lookups table: error = %v", err)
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

// A match variable's chain() whose variable gottp can't read keeps the
// match and the functions written beside it, and warns (#843). Python TTP
// 0.10.1 gives these results for None and a missing variable (logging
// "chain var not found"), and fails to load the template for the others.
func TestMatchChainUnreadableVariable(t *testing.T) {
	for _, v := range []string{"", "v = None", "v = 5", "v = True", `v = {"x": 1}`, `v = ["lower", 5]`, `w = "chain('missing')"`} {
		t.Run(v, func(t *testing.T) {
			tpl := "<vars>\n" + v + "\n</vars>\n<group name=\"g\">\n{{ a | chain(\"v\") | upper }} {{ b | chain(\"w\") }}\n</group>"
			if v == "" {
				tpl = "<group name=\"g\">\n{{ a | chain(\"v\") | upper }} {{ b }}\n</group>"
			}
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(Inputs{"Default_Input": "foo bar\nbaz qux\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := mustJSON(t, res), `[{"g":[{"a":"FOO","b":"bar"},{"a":"BAZ","b":"qux"}]}]`; got != want {
				t.Errorf("result = %s, want %s", got, want)
			}
			if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, `chain("v")`) && !strings.Contains(w, `chain('missing')`) {
				t.Errorf("warnings %q, want one naming the chain()", ct.GetWarnings())
			}
		})
	}
}

// A tuple value of a chain() variable is applied as a list, with no
// warning (#843): its functions run, so no value is wrong. Python TTP
// 0.10.1 fails to load the template (UnboundLocalError in extract_chain).
func TestMatchChainTupleVariable(t *testing.T) {
	ct, err := CompileTemplate("<vars>\nv = (\"upper\", \"strip\")\n</vars>\n<group name=\"g\">\n{{ a | chain(\"v\") }} {{ b }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(Inputs{"Default_Input": "foo bar\nbaz qux\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustJSON(t, res), `[{"g":[{"a":"FOO","b":"bar"},{"a":"BAZ","b":"qux"}]}]`; got != want {
		t.Errorf("result = %s, want %s", got, want)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, `chain("v")`) {
			t.Errorf("warning %q, want none for a tuple", w)
		}
	}
}

// replaceall and resuball with a dict variable run its replacements in
// the order the dict is written, as TTP does: gottp records it for the
// template's own <vars> dicts (#336, #369). A dict passed to the parse has
// no known order: keys whose texts don't overlap give TTP's result, and a
// result the order changes fails the parse.
func TestReplaceallDictOrder(t *testing.T) {
	vars := "<vars>\nD = {\"Z\": [\"xy\"], \"A\": [\"x\"]}\nE = {\"Z\": [\"ab\"], \"A\": \"cd\"}\nR = {\"X\": \"a\", \"Y\": \"X\", \"W\": \"Y\", \"U\": \"W\"}\n</vars>\n"
	g := func(line string) string { return vars + "<group name=\"g\">\n" + line + "\n</group>" }
	// Python TTP 0.10.1 results.
	for _, tt := range []struct{ call, data, want string }{
		{`replaceall("D")`, "v xy\n", "Z"},
		{`replaceall("D")`, "v q\n", "q"},
		{`replaceall("E")`, "v abcd\n", "ZA"},
		{`resuball("R")`, "v a\n", "U"},
		{`chain("C")`, "v a\n", "U"},
	} {
		tpl := g(`v {{ v | ` + tt.call + ` }}`)
		if strings.Contains(tt.call, "chain") {
			tpl = strings.Replace(tpl, "</vars>", "C = 'resuball(\"R\")'\n</vars>", 1)
		}
		res, err := parsePython(t, tpl, tt.data)
		if err != nil {
			t.Errorf("%s on %q: %v", tt.call, tt.data, err)
			continue
		}
		if got, want := mustJSON(t, res), `[[{"g":{"v":"`+tt.want+`"}}]]`; got != want {
			t.Errorf("%s on %q = %s, want %s", tt.call, tt.data, got, want)
		}
	}

	// A dict passed to the parse: its order isn't known.
	for _, fn := range []string{"replaceall", "resuball"} {
		ct, err := CompileTemplate("<group name=\"g\">\nv {{ v | " + fn + "(\"P\") }}\n</group>")
		if err != nil {
			t.Fatal(err)
		}
		_, err = ct.Parse(Inputs{"Default_Input": "v xy\n"}, Vars{"P": map[string]interface{}{"Z": []interface{}{"xy"}, "A": []interface{}{"x"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "the result may depend on the order of the dict's keys") {
			t.Errorf("%s with a passed dict whose texts overlap: error = %v", fn, err)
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

// The written order of every <vars> dict and <lookup> table is kept in the
// compiled template: resuball, replaceall, rlookup and gpvlookup read it,
// and the results keep it in their copies of the dicts (#414). A template
// saved without them fails the parse when the order matters (#336, #369,
// #370).
func TestKeyOrderKeptInTemplate(t *testing.T) {
	ct, err := CompileTemplate(`<vars>
R = {"X": "a", "Y": "X"}
P = {"Gi": ["GigabitEthernet"], "Te": ["TenGigabitEthernet"]}
big = {"a": 1, "b": 2, "c": 3}
</vars>
<lookup name="used" load="python">
zz = "first"
aa = "second"
</lookup>
<lookup name="unused" load="python">
zz = {"p": 1, "q": 2}
aa = "second"
</lookup>
<group name="g">
v {{ v | resuball("R") | replaceall("P") }}
w {{ w | rlookup("used") | lookup("unused") }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	var vars []string
	for k := range ct.compiled.VarsKeyOrder {
		vars = append(vars, k)
	}
	sort.Strings(vars)
	if !reflect.DeepEqual(vars, []string{"P", "R", "big"}) {
		t.Errorf("VarsKeyOrder variables %v, want [P R big]", vars)
	}
	for _, lk := range ct.compiled.Lookups {
		if lk.KeyOrder == nil && lk.TopKeyOrder == nil {
			t.Errorf("lookup %q has no order", lk.Name)
		}
	}

	// Saved, each distinct order once (#414), and loaded, in every
	// format, the template has its orders back.
	for _, f := range []SerializationFormat{FormatJSON, FormatYAML, FormatGob} {
		data, err := SaveCompiledTemplateToBytes(ct, f)
		if err != nil {
			t.Fatal(err)
		}
		back, err := LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(back.compiled.VarsKeyOrder, ct.compiled.VarsKeyOrder) {
			t.Errorf("%s: VarsKeyOrder %v, want %v", f, back.compiled.VarsKeyOrder, ct.compiled.VarsKeyOrder)
		}
		for i, lk := range back.compiled.Lookups {
			want := ct.compiled.Lookups[i]
			if !reflect.DeepEqual(lk.KeyOrder, want.KeyOrder) || !reflect.DeepEqual(lk.TopKeyOrder, want.TopKeyOrder) || lk.KeyOrderShared != nil {
				t.Errorf("%s: lookup %q order %v %v, want %v %v", f, lk.Name, lk.KeyOrder, lk.TopKeyOrder, want.KeyOrder, want.TopKeyOrder)
			}
		}
		if ct.compiled.VarsKeyOrderShared != nil || ct.compiled.VarsKeyOrder == nil {
			t.Errorf("%s: saving changed the template", f)
		}
	}

	// Saved without the orders, as an older gottp saved it.
	data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "VarsKeyOrderShared")
	for _, lk := range m["Lookups"].([]interface{}) {
		delete(lk.(map[string]interface{}), "TopKeyOrder")
		delete(lk.(map[string]interface{}), "KeyOrderShared")
	}
	data, _ = json.Marshal(m)
	old, err := LoadCompiledTemplateFromBytes(data, FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"v a\n", "v q\nw zzaa\n"} {
		if _, err := old.Parse(Inputs{"Default_Input": in}, nil, nil); err == nil {
			t.Errorf("%q: an old saved template parses without the order", in)
		}
		if _, err := ct.Parse(Inputs{"Default_Input": in}, nil, nil); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// #262: a short tag name in a group's data line, where its long form
// would make no sense, is text, as before gottp read short names, and a
// warning names its line. Python TTP reads each as a tag, and crashes or
// gives garbage.
func TestShortTagNamesInDataAreText(t *testing.T) {
	for name, c := range map[string]struct {
		template, input, want, warn string
	}{
		// <i> in a group: TTP raises AttributeError.
		"nested_in_line": {
			"<group name=\"g\">\n<i><b>{{ name }}</b></i>\n</group>",
			"<i><b>bob</b></i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		// <i> on its own lines in a group: TTP gives garbage.
		"own_lines_in_group": {
			"<group name=\"g\">\n<i>\n<name>{{ name }}</name>\n</i>\n</group>",
			"<i>\n<name>bob</name>\n</i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		// <g id="{{ id }}">: TTP raises TypeError.
		"svg_g": {
			"<group name=\"shapes\">\n<svg>\n<g id=\"{{ id }}\">\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>\n</group>",
			"<svg>\n<g id=\"a\">\n<rect width=\"5\"/>\n</g>\n</svg>",
			`[{"shapes":{"id":"a","w":"5"}}]`,
			"short tag name <g> at line 3 is read as text"},
		"text_before": {
			"<group name=\"g\">\nname <i>{{ name }}</i>\n</group>",
			"name <i>bob</i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		"td": {
			"<group name=\"g\">\n<td><i>{{ name }}</i></td>\n</group>",
			"<td><i>bob</i></td>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ct.Parse(Inputs{"Default_Input": c.input}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(got)
			if string(data) != c.want {
				t.Errorf("Parse = %s, want %s", data, c.want)
			}
			n := 0
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, "short tag name") {
					n++
					if !strings.Contains(w, c.warn) {
						t.Errorf("warning %q lacks %q", w, c.warn)
					}
				}
			}
			if n != 1 {
				t.Errorf("want one short tag warning, got %q", ct.GetWarnings())
			}
		})
	}
}

// Short tag names that TTP reads as tags and gottp now reads the same way,
// or reads as text with one warning where TTP's reading drops data (#262,
// the third review of #269).
func TestShortTagReviewCases(t *testing.T) {
	for name, c := range map[string]struct {
		template, input, want, warn string
	}{
		// B1: {{ in a TTP attribute is TTP's dynamic path. TTP 0.10.1:
		// [[{"ifs": {"Gi1": {"desc": "up"}, "Gi2": {"desc": "down"}}}]].
		"dynamic_path": {
			"<g name=\"ifs.{{ ifname }}\">\ninterface {{ ifname }}\n description {{ desc }}\n</g>",
			"interface Gi1\n description up\ninterface Gi2\n description down",
			`[{"ifs":{"Gi1":{"desc":"up"},"Gi2":{"desc":"down"}}}]`, ""},
		"nested_dynamic_path": {
			"<group name=\"ifs\">\ninterface {{ ifname }}\n<g name=\"ips.{{ ip }}\">\n ip address {{ ip }} {{ mask }}\n</g>\n</group>",
			"interface Gi1\n ip address 1.1.1.1 255.0.0.0\n ip address 2.2.2.2 255.0.0.0\ninterface Gi2\n ip address 3.3.3.3 255.0.0.0",
			`[{"ifs":[{"ifname":"Gi1","ips":{"1.1.1.1":{"mask":"255.0.0.0"},"2.2.2.2":{"mask":"255.0.0.0"}}},{"ifname":"Gi2","ips":{"3.3.3.3":{"mask":"255.0.0.0"}}}]}]`, ""},
		// B2: a <g> in markup is text, as on main. TTP raises TypeError.
		"g_in_markup": {
			"<group name=\"shapes\">\n<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>\n</group>",
			"<svg id=\"s1\">\n<g>\n<rect width=\"5\"/>\n<rect width=\"6\"/>\n</g>\n</svg>\n<svg id=\"s2\">\n<g>\n<rect width=\"7\"/>\n</g>\n</svg>",
			`[{"shapes":[{"id":"s1","w":"5"},{"id":"s2","w":"7"}]}]`,
			"short tag name <g> at line 3 is read as text, not as a tag, because it is inside markup (<svg> at line 2)"},
		"g_in_markup_headless": {
			"<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>",
			"<svg id=\"s1\">\n<g>\n<rect width=\"5\"/>\n<rect width=\"6\"/>\n</g>\n</svg>\n<svg id=\"s2\">\n<g>\n<rect width=\"7\"/>\n</g>\n</svg>",
			`[[{"id":"s1","w":"5"},{"id":"s2","w":"7"}]]`,
			"short tag name <g> at line 2 is read as text, not as a tag, because it is inside markup (<svg> at line 1)"},
		// A <g> between plain lines is TTP's child group:
		// [[{"g": [{"x": "1"}, {"y": "2"}, {"y": "3"}]}]].
		"g_between_text": {
			"<group name=\"g\">\nA {{ x }}\n<g>\nB {{ y }}\n</g>\n</group>",
			"A 1\nB 2\nB 3",
			`[{"g":[{"x":"1"},{"y":"2"},{"y":"3"}]}]`, ""},
		// Nested <g> groups: [[{"g": {"x": "1", "h": [{"y": "2", "k":
		// {"z": "3"}}, {"y": "4"}]}}]].
		"nested_g": {
			"<group name=\"g\">\nA {{ x }}\n<g name=\"h\">\nB {{ y }}\n<g name=\"k\">\nC {{ z }}\n</g>\n</g>\n</group>",
			"A 1\nB 2\nC 3\nB 4",
			`[{"g":{"h":[{"k":{"z":"3"},"y":"2"},{"y":"4"}],"x":"1"}}]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ct.Parse(Inputs{"Default_Input": c.input}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(got)
			if string(data) != c.want {
				t.Errorf("Parse = %s, want %s", data, c.want)
			}
			var short []string
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, "short tag name") {
					short = append(short, w)
				}
			}
			switch {
			case c.warn == "" && len(short) != 0:
				t.Errorf("unexpected warnings %q", short)
			case c.warn != "" && (len(short) != 1 || !strings.Contains(short[0], c.warn)):
				t.Errorf("want one warning with %q, got %q", c.warn, short)
			}
		})
	}
}

// F1: a short name in an <input> body is the input's text, as on main,
// with a warning; TTP reads <i> as a tag and drops "Name joe".
func TestShortTagInInputBodyIsData(t *testing.T) {
	p := NewParser()
	if err := p.AddTemplate("<input name=\"i1\" load=\"text\">\nName ann\n<i>\nName joe\n</i>\n</input>\n<group name=\"g\" input=\"i1\">\nName {{ name }}\n</group>"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(p.Result())
	if want := `[[{"g":[{"name":"ann"},{"name":"joe"}]}]]`; string(data) != want {
		t.Errorf("Result = %s, want %s", data, want)
	}
	ct, err := CompileTemplate("<input name=\"i1\" load=\"text\">\nName ann\n<i>\nName joe\n</i>\n</input>")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "short tag name <i> at line 3 is read as text, not as a tag, because it is in the body of <input>") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("warnings = %q", ct.GetWarnings())
	}
}

// F2: an <output> python body value that isn't a Python literal is kept
// as text with a warning naming the line; one with quotes or ';' that
// don't make a literal is skipped with a warning.
func TestOutputBodyNotLiteralWarns(t *testing.T) {
	for name, c := range map[string]struct {
		line, want, warn string
	}{
		"bare_text": {"missing = not valid python", "not valid python",
			`<output> body line "missing = not valid python" has a value that is not a Python literal; gottp reads it as the text "not valid python"`},
		"semicolon": {`missing = "-"; sep = ";"`, "",
			`<output> body line "missing = \"-\"; sep = \";\"" has a value that is not a Python literal; gottp can't read it, so it skips the line`},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate("<group name=\"g\">\nName {{ name }}\n</group>\n<output>\nformat = \"csv\"\n" + c.line + "\n</output>")
			if err != nil {
				t.Fatal(err)
			}
			outs := ct.compiled.Outputs
			if len(outs) != 1 {
				t.Fatalf("outputs = %+v", outs)
			}
			got, _ := outs[0].Settings["missing"].(string)
			if got != c.want || outs[0].Format != "csv" {
				t.Errorf("missing = %q, format = %q; want %q, csv", got, outs[0].Format, c.want)
			}
			n := 0
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, c.warn) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("want one warning with %q, got %q", c.warn, ct.GetWarnings())
			}
		})
	}
}

// lookup(template=...) raises where Python TTP 0.10.1 does (#306): a
// template not parsed yet, or the template being parsed before any of its
// inputs is done, has no results (template.results[0]: IndexError), and a
// template whose first results are a list (an anonymous group's) can't be
// looked up by a string (TypeError). The repros can't hold an exception.
func TestLookupTemplateRaises(t *testing.T) {
	for _, tt := range []struct{ name, tpl, want string }{
		{"later template", `<template>
<template name="a">
<group name="g">
interface {{ n | lookup(template="b", add_field="f") }}
</group>
</template>
<template name="b">
<group name="{{ k }}">
map {{ k }} {{ v }}
</group>
</template>
</template>`, `IndexError: list index out of range (lookup template "b" has no results yet: parsed later or not yet parsed)`},
		{"itself, first input", `<template>
<template name="a">
<group name="{{ k }}">
map {{ k }} {{ v }}
</group>
<group name="g">
interface {{ n | lookup(template="a", add_field="f") }}
</group>
</template>
</template>`, `IndexError: list index out of range (lookup template "a" has no results yet: parsed later or not yet parsed)`},
		{"anonymous results", `<template>
<template name="b">
<group>
map {{ k }} {{ v }}
</group>
</template>
<template name="a">
<group name="g">
interface {{ n | lookup(template="b", add_field="f") }}
</group>
</template>
</template>`, "TypeError: list indices must be integers or slices, not str"},
		{"group function, path into a list", `<template>
<template name="b">
<group>
map {{ k }} {{ v }}
</group>
</template>
<template name="a">
<group name="g" lookup="n, template='b.x', add_field='f'">
interface {{ n }}
</group>
</template>
</template>`, "AttributeError: 'list' object has no attribute 'get'"},
	} {
		ct, err := CompileTemplate(tt.tpl)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		_, err = ct.Parse(Inputs{"Default_Input": "map Gi1 one\ninterface Gi1\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want one containing %q", tt.name, err, tt.want)
		}
	}
}

// A match variable lookup() with template= or group= reads the results of
// the inputs parsed before, which ParseStream doesn't keep: its group is
// not streamable (#306).
func TestLookupResultsNotStreamable(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"m\">\nmap {{ k }} {{ v }}\n</group>\n<group name=\"g\">\ninterface {{ n | lookup(group=\"m\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if ct.compiled.Streamable {
		t.Error("a template with lookup(group=...) is streamable")
	}
	// No warning about template= or group= any more.
	ct, err = CompileTemplate("<group name=\"g\" lookup=\"n, group='m', add_field='f'\">\ninterface {{ n }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "#306") {
			t.Errorf("warning: %s", w)
		}
	}
}

// include= on <output> adds a file's settings after the body's, as TTP's
// load_struct does; a path that names no file fails the compile, as for
// <vars> and <lookup> (#308).
func TestOutputInclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.ini"), []byte("[s]\nk = file\nj = file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out.txt"), []byte("format = \"json\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const group = "<group name=\"g\">\ni {{ n }}\n</group>\n"

	// ini: the file first, then the body's keys over it (configparser).
	ct, err := CompileTemplate("<output load=\"ini\" include=\"" + filepath.Join(dir, "out.ini") + "\" functions=\"is_equal\">\n[s]\nk = body\n</output>\n" + group)
	if err != nil {
		t.Fatal(err)
	}
	if got := ct.compiled.Outputs[0].TagLoad; mustJSONString(t, got) != `{"s":{"j":"file","k":"body"}}` {
		t.Errorf("ini tag_load = %s", mustJSONString(t, got))
	}

	// load="text" ignores include=, as TTP's load_text does.
	ct, err = CompileTemplate("<output load=\"text\" include=\"" + filepath.Join(dir, "out.txt") + "\"/>\n" + group)
	if err != nil {
		t.Fatal(err)
	}
	if f := ct.compiled.Outputs[0].Format; f != "" {
		t.Errorf("load=text: format = %q, want none", f)
	}

	_, err = CompileTemplate("<output include=\"" + filepath.Join(dir, "nosuch.txt") + "\"/>\n" + group)
	if err == nil || !strings.Contains(err.Error(), "<output include=") {
		t.Errorf("missing include: error = %v, want a compile error", err)
	}
}

func mustJSONString(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// An ordinary source map records no detail; one parsed for gottp's parser
// package (internal/smhook) records each match's group, its dropped
// variables and the matches no record took.
func TestSourceMapDetailOnlyWhenAsked(t *testing.T) {
	const tmpl = `<group name="p">
Section {{ s | DIGIT }}
<group name="x*">
{{ a | WORD }} {{ b | DIGIT }}
</group>
</group>
<group name="intf">
interface {{ name }}
 ip address {{ ip | IP }}
</group>`
	const input = "Section 1\nfoo 1\ninterface Gi0/0\n ip address 192.0.2.1\n ip address 192.0.2.9\n"
	ct, err := CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	targets, _ := ct.targets()
	_, plain, err := targets[0].rt.ParseWithSourceMap(map[string]string{"Default_Input": input}, nil, &compiled.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Detail != nil || plain.Unused != nil {
		t.Fatalf("ordinary source map has detail: %v %v", plain.Detail, plain.Unused)
	}

	sm, err := smhook.Parse(ct, map[string]string{"Default_Input": input}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := sm.Inputs["Default_Input"].Lines
	for i, lm := range lines {
		for _, m := range lm.Matches {
			d := sm.Detail[m]
			if d == nil || d.Group == nil || d.Group.Name != m.GroupName {
				t.Errorf("line %d: match of %q has detail %+v", i, m.GroupName, d)
			}
		}
	}
	if d := sm.Detail[lines[4].Matches[0]]; !reflect.DeepEqual(d.Dropped, []string{"ip"}) {
		t.Errorf("repeated address line: Dropped = %v, want [ip]", d.Dropped)
	}
	// The parent's start line is taken by the child's row; TTP drops
	// the parent's match, which Unused keeps.
	var unused []string
	for _, u := range sm.Unused["Default_Input"] {
		unused = append(unused, u.Group.Name)
		if u.Line != 0 {
			t.Errorf("unused match on line %d, want 0", u.Line)
		}
	}
	if !reflect.DeepEqual(unused, []string{"p"}) {
		t.Errorf("unused matches of groups %v, want [p]", unused)
	}
}

// An unconditional set() line (only set() variables, no text) has no regex
// in TTP: its value is a group default. It matches no sample line, so the
// source map has no match of it, used or unused, in a flat group or a group
// with children (#565). Streaming refuses such templates, so it isn't covered.
func TestSourceMapDetailSetOnlyLineMatchesNothing(t *testing.T) {
	const input = "C        192.0.2.0/25 is directly connected, Gi0/0\nO        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n"
	for name, tmpl := range map[string]string{
		"flat": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
{{ mask | set("subnet_mask") }}
</group>`,
		"first line": `<group name="routes*">
{{ mask | set("subnet_mask") }}
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
</group>`,
		"record and set": `<group name="routes*">
{{ proto | record("p") }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
  {{ kind | set("p") }}  {{ mask | set("subnet_mask") }}
</group>`,
		"children": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ mask | set("subnet_mask") }}
<group name="via">
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
{{ kind | set("x") }}
</group>
</group>`,
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			sm, err := smhook.Parse(ct, map[string]string{"Default_Input": input}, nil)
			if err != nil {
				t.Fatal(err)
			}
			setOnly := func(g *compiler.CompiledGroup, i int) bool {
				return g != nil && i >= 0 && i < len(g.Patterns) && g.Patterns[i].UnconditionalSet
			}
			for _, u := range sm.Unused["Default_Input"] {
				if setOnly(u.Group, u.PatternIndex) {
					t.Errorf("unused match of set-only line %q on line %d", u.Group.Patterns[u.PatternIndex].Original, u.Line)
				}
			}
			for i, lm := range sm.Inputs["Default_Input"].Lines {
				for _, m := range lm.Matches {
					if d := sm.Detail[m]; d != nil && setOnly(d.Group, m.PatternIndex) {
						t.Errorf("line %d matched set-only line %q", i, d.Group.Patterns[m.PatternIndex].Original)
					}
				}
			}
		})
	}
}

// TestExcelFormatterNeedsImport: format="excel" isn't built in. Without
// import _ "github.com/roc-ops/gottp/excel" (which this package's tests
// don't import; excel/excel_test.go tests the formatter) a template with
// it fails to compile, saying how to enable it, as Python TTP's excel
// formatter needs openpyxl.
func TestExcelFormatterNeedsImport(t *testing.T) {
	for _, tpl := range []string{
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" returner=\"file\" filename=\"r\">\ntable = [{\"path\": \"g\"}]\n</output>\n",
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output name=\"x\" format=\"excel\"/>\n",
	} {
		_, err := CompileTemplate(tpl)
		if err == nil || !strings.Contains(err.Error(), `import _ "github.com/roc-ops/gottp/excel"`) {
			t.Errorf("CompileTemplate error = %v, want one naming the import", err)
		}
	}
}
