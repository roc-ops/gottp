package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// An attribute that is no group option and no group function (#298):
// Python TTP calls it as a group function of that exact name and its parse
// fails with KeyError when the group saves a record. gottp warns when the
// template compiles and fails the parse the same way.
func TestUnknownGroupAttributeKeyError(t *testing.T) {
	for _, c := range []struct {
		tmpl, data, key, hint string
	}{
		{"<group name=\"g\" Contains=\"m\">\ni {{ n }}\n</group>", "i a\n", "Contains", "write contains="},
		{"<group name=\"g\" Void=\"\">\ni {{ n }}\n</group>", "i a\n", "Void", "write void="},
		{"<group name=\"g\" Lookup=\"n, name='t'\">\ni {{ n }}\n</group>", "i a\n", "Lookup", "write lookup="},
		{"<group name=\"g\" foo=\"x\">\ni {{ n }}\n</group>", "i a\n", "foo", ""},
		{"<group name=\"g\" contians=\"n\">\ni {{ n }}\n</group>", "i a\n", "contians", "the most similar: contains"},
		// A child group's attribute, and an <input> inside a group, which
		// is a child group whose load= is such an attribute (#305).
		{"<group name=\"g\">\ni {{ n }}\n<group name=\"c\" Yang=\"x\">\n j {{ m }}\n</group>\n</group>", "i a\n j b\n", "Yang", ""},
		{"<group name=\"g\">\ni {{ n }}\n<input load=\"text\">\n j {{ m }}\n</input>\n</group>", "i a\n j b\n", "load", ""},
	} {
		ct, err := gottp.CompileTemplate(c.tmpl)
		if err != nil {
			t.Fatalf("%q: compile: %v", c.tmpl, err)
		}
		warned := false
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, "attribute "+c.key+"= is not a group option or a group function") && strings.Contains(w, "KeyError: '"+c.key+"'") && strings.Contains(w, c.hint) {
				warned = true
			}
		}
		if !warned {
			t.Errorf("%q: warnings %q lack one for %s=", c.tmpl, ct.GetWarnings(), c.key)
		}
		_, err = ct.Parse(gottp.Inputs{"Default_Input": c.data}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "KeyError: '"+c.key+"'") {
			t.Errorf("%q: parse error = %v, want KeyError: '%s'", c.tmpl, err, c.key)
		}
	}
}

// Group options in any case, TTP's group functions and gottp's own
// attributes (yang=, keys=, delete=) are known: no warning, no error.
func TestKnownGroupAttributesNoKeyError(t *testing.T) {
	tmpl := "<group NAME=\"g\" Method=\"group\" DEFAULT=\"d\" keys=\"n\" delete=\"x\" contains=\"n\" void=\"false\">\ni {{ n }}\n</group>"
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "is not a group option") {
			t.Errorf("unexpected warning %q", w)
		}
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil); err != nil {
		t.Errorf("parse: %v", err)
	}
}

// A custom group function of the attribute's name runs instead: from
// CompileOptions (which drops the warning) or from ParseOptions.
func TestUnknownGroupAttributeCustomFunction(t *testing.T) {
	mark := func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
		data["marked"] = true
		return data, true, nil
	}
	fns := &gottp.Functions{Group: map[string]gottp.GroupFunc{"Mark": mark}}
	tmpl := "<group name=\"g\" Mark=\"\">\ni {{ n }}\n</group>"

	ct, err := gottp.CompileTemplateWithOptions(tmpl, &gottp.CompileOptions{Functions: fns})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "Mark=") {
			t.Errorf("compile-time function: unexpected warning %q", w)
		}
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil)
	if err != nil || !strings.Contains(toJSON(res), `"marked":true`) {
		t.Errorf("compile-time function: result %s, error %v", toJSON(res), err)
	}

	ct, err = gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err = ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, &gottp.ParseOptions{Functions: fns})
	if err != nil || !strings.Contains(toJSON(res), `"marked":true`) {
		t.Errorf("per-parse function: result %s, error %v", toJSON(res), err)
	}
}

// The group function lookup (#75) fails as TTP's does on a call Python
// can't bind, reads the template= and group= sources without a warning
// (#306; a name no template or group has keeps the record), and reads
// ParseOptions.Lookups.
func TestGroupLookupErrorsAndSources(t *testing.T) {
	for attr, want := range map[string]string{
		`lookup=""`:                         "TypeError: lookup() missing 1 required positional argument: 'key'",
		`lookup="'n', name='t', foo=1"`:     "TypeError: lookup() got an unexpected keyword argument 'foo'",
		`lookup="'n', 't', name='t'"`:       "TypeError: lookup() got multiple values for argument 'name'",
		`functions="lookup(name='t')"`:      "TypeError: lookup() missing 1 required positional argument: 'key'",
		`lookup="'n', 1, 2, 3, 4, 5, 6, 7"`: "TypeError: lookup() takes from 2 to 8 positional arguments but 9 were given",
		// Python checks the keywords before the count of positional
		// arguments, and data is lookup()'s first parameter.
		`lookup="'n', 1, 2, 3, 4, 5, 6, 7, foo=1"`: "TypeError: lookup() got an unexpected keyword argument 'foo'",
		`lookup="'n', data=1"`:                     "TypeError: lookup() got multiple values for argument 'data'",
		// A built-in group function beside lookup= binds its arguments
		// the same way; the first attribute that fails is the error.
		`equal="n, a, b" lookup="'n', name='t'"`:               "TypeError: equal() takes 3 positional arguments but 4 were given",
		`lookup="'n', name='t', foo=1" equal="n, a, b"`:        "TypeError: lookup() got an unexpected keyword argument 'foo'",
		`lookup="'n', name='t'" set="zz, foo=1"`:               "TypeError: set_func() got an unexpected keyword argument 'foo'",
		`contains="n" lookup="'n', name='t'" to_ip="ip, m, x"`: "TypeError: to_ip() takes 3 positional arguments but 4 were given",
	} {
		tmpl := "<group name=\"g\" " + attr + ">\ni {{ n }}\n</group>"
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatalf("%s: compile: %v", attr, err)
		}
		if _, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: parse error = %v, want %s", attr, err, want)
		}
	}

	for _, source := range []string{"template", "group"} {
		tmpl := "<group name=\"g\" lookup=\"'n', " + source + "='x'\">\ni {{ n }}\n</group>"
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, "lookup") {
				t.Errorf("%s=: unexpected warning %q", source, w)
			}
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil)
		if err != nil || toJSON(res) != `[{"g":{"n":"a"}}]` {
			t.Errorf("%s=: result %s, error %v", source, toJSON(res), err)
		}
	}

	ct, err := gottp.CompileTemplate("<group name=\"g\" lookup=\"'n', name='t.x', add_field='f'\">\ni {{ n }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "lookup") {
			t.Errorf("unexpected warning %q", w)
		}
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, &gottp.ParseOptions{
		Lookups: map[string]map[string]interface{}{"t": {"x": map[string]interface{}{"a": "found"}}},
	})
	if err != nil || toJSON(res) != `[{"g":{"f":"found","n":"a"}}]` {
		t.Errorf("ParseOptions.Lookups: result %s, error %v", toJSON(res), err)
	}
}

// A looked-up dict is the parse's copy of the table's: a group macro that
// edits it edits it for every record of the parse that holds it, as in
// Python TTP 0.10.1, where the records hold the same dict (#383), but not
// the table, so the next parse sees the table unchanged.
func TestGroupLookupResultIsCopy(t *testing.T) {
	tmpl := `<lookup name="t" load="yaml">
a:
  role: core
</lookup>
<macro>
def m(data):
    data["info"]["role"] = data["info"]["role"] + "!"
    return data
</macro>
<group name="g*" lookup="'n', name='t', add_field='info'" macro="m">
i {{ n }}
</group>`
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\ni a\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := toJSON(res); got != `[{"g":[{"info":{"role":"core!!"},"n":"a"},{"info":{"role":"core!!"},"n":"a"}]}]` {
			t.Errorf("parse %d: %s", i, got)
		}
	}
}

// A custom group function named lookup replaces TTP's.
func TestGroupLookupCustomOverride(t *testing.T) {
	fns := &gottp.Functions{Group: map[string]gottp.GroupFunc{"lookup": func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
		data["custom"] = strings.Join(args, ",")
		return data, true, nil
	}}}
	for _, attr := range []string{`lookup="'n'"`, `functions="lookup('n')"`} {
		ct, err := gottp.CompileTemplateWithOptions("<group name=\"g\" "+attr+">\ni {{ n }}\n</group>", &gottp.CompileOptions{Functions: fns})
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil)
		if err != nil || toJSON(res) != `[{"g":{"custom":"n","n":"a"}}]` {
			t.Errorf("%s: result %s, error %v", attr, toJSON(res), err)
		}
	}
}

// A python lookup table's int key past 64 bits is found by the big int
// to_int gives, in the group lookup= and the match lookup alike, and not
// by a string key of the same digits, as in TTP.
func TestGroupLookupBigIntKey(t *testing.T) {
	tmpl := `<lookup name="t" load="python">
big = {1180591620717411303424: "found", "1180591620717411303425": "str"}
</lookup>
<group name="g*" to_int="n" lookup="'n', name='t.big', add_field='f'">
i {{ n }}
</group>
<group name="m*">
i {{ n | to_int | lookup("t.big", add_field="f") }}
</group>`
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "i 1180591620717411303424\ni 1180591620717411303425\n"}, nil, nil)
	want := `[{"g":[{"f":"found","n":1180591620717411303424},{"n":1180591620717411303425}],"m":[{"f":"found","n":1180591620717411303424},{"n":1180591620717411303425}]}]`
	if err != nil || toJSON(res) != want {
		t.Errorf("result %s, error %v; want %s", toJSON(res), err, want)
	}
}

func toJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// A warning on a group without a name names its parent too, so it says
// which group it is about.
func TestAnonymousChildGroupWarningsNameParent(t *testing.T) {
	for _, c := range []struct{ tmpl, want string }{
		{"<group name=\"p\">\ni {{ n }}\n<group Contains=\"m\">\n j {{ m }}\n</group>\n</group>", `anonymous group in group "p": attribute Contains=`},
		{"<group name=\"p\">\ni {{ n }}\n<group name=\"\" Contains=\"m\">\n j {{ m }}\n</group>\n</group>", `group "" in group "p": attribute Contains=`},
		{"<group name=\"p\">\ni {{ n }}\n<group>\n<td>{{ v }}</td>\n</group>\n</group>", `anonymous group in group "p": tag <td> is read as text`},
		{"<group Contains=\"m\">\ni {{ n }}\n</group>", `anonymous group: attribute Contains=`},
	} {
		ct, err := gottp.CompileTemplate(c.tmpl)
		if err != nil {
			t.Fatalf("%q: compile: %v", c.tmpl, err)
		}
		if !strings.Contains(strings.Join(ct.GetWarnings(), "\n"), c.want) {
			t.Errorf("%q: warnings %q lack %q", c.tmpl, ct.GetWarnings(), c.want)
		}
	}
}

// A tag inside a group that its own end tag doesn't close fails the
// compile, as Python TTP fails to load the template ("mismatched tag").
func TestUnclosedChildTagFailsCompile(t *testing.T) {
	_, err := gottp.CompileTemplate("<group name=\"i\">\ninterface {{ n }}\n<input>\n desc {{ d }}\n</group>\n")
	if err == nil || !strings.Contains(err.Error(), "<input> at line 3 is not closed before </group> at line 5") {
		t.Fatalf("error %v, want <input> not closed", err)
	}
}

// A <group> or <input> word in a <doc>, <macro>, <vars> or <lookup> body is
// text: the doc template parses as on main, and the macro, vars and lookup
// keep the word in their text. Python TTP fails to load these templates
// ("mismatched tag"), so they can't be gottp repros (#305).
func TestTagWordsInTextBodies(t *testing.T) {
	for _, c := range []struct{ name, tmpl, data, want string }{
		{"doc", `<template name="t">
<doc>
Notes: lines look like
  "subcarrier-group-minislot <group> <start-hz> <end-hz>"
</doc>
<group name="g*">
ofdma minislot-cfg {{ id | DIGIT }}
</group>
</template>`, "ofdma minislot-cfg 1\nofdma minislot-cfg 2\n",
			// main's result
			`[{"g":[{"id":"1"},{"id":"2"}]}]`},
		{"macro, vars and lookup", `<macro>
def tag(data):
    return data + " <input>"
</macro>
<vars>
note = "<group> and <input>"
</vars>
<lookup name="l" load="ini">
[t]
a = <group> x
</lookup>
<group name="g">
port {{ p | macro("tag") }} {{ k | lookup("l.t", add_field="v") }}
{{ n | set("note") }}
</group>`, "port a a\n", `[{"g":{"k":"a","n":"<group> and <input>","p":"a <input>","v":"<group> x"}}]`},
	} {
		ct, err := gottp.CompileTemplate(c.tmpl)
		if err != nil {
			t.Fatalf("%s: compile: %v", c.name, err)
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": c.data}, nil, nil)
		if err != nil {
			t.Fatalf("%s: parse: %v", c.name, err)
		}
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(res)
		if got := strings.TrimSpace(buf.String()); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
