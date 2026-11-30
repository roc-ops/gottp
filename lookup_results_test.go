package gottp

import (
	"strings"
	"testing"
)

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
