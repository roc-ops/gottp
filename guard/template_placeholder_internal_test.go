package guard

import (
	"slices"
	"strings"
	"testing"
)

// secretValues is the distinct values secretHits finds in a line (several
// rules may find one value), sorted, with each value's column checked
// against the line.
func secretValues(t *testing.T, line string, templateVars bool) []string {
	t.Helper()
	var out []string
	for _, h := range secretHits(line, templateVars) {
		if h.col < 0 || h.col+len(h.value) > len(line) || line[h.col:h.col+len(h.value)] != h.value {
			t.Errorf("%q: hit %q at column %d isn't there", line, h.value, h.col)
		}
		out = append(out, h.value)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// #501: in a template, a placeholder of any form is template syntax, never
// a secret value.
func TestTemplatePlaceholderNeverASecret(t *testing.T) {
	for _, line := range []string{
		"password {{ password }}",
		"password {{ password | WORD }}",
		"password {{password|WORD}}",
		"password {{ password | ORPHRASE }}",
		"password {{ password | WORD | upper | lower }}",
		`password {{ password | re("\\S+") }}`,
		`password {{ password | re('[^ ]+') }}`,
		"password {{ password | _start_ }}",
		"password {{ password | set(password) }}",
		`password {{ password | default("") }}`,
		`password {{ password | re("password \\S+") }}`,
		`password {{ password | re('password [^ ]+') }}`,
		`password {{ password | re("password .+") }}`,
		`password {{ password | re("password \\d{1,5}") }}`,
		`password {{ password | re("password \\w+?$") }}`,
		`password {{ password | re("password ^\\S*") }}`,
		"{{ password }}",
		"{{password}}",
		"{{ secret_key | WORD }}",
		"enable secret {{ secret | WORD }}",
		"enable secret 5 {{ secret | WORD }}",
		"username {{ user | WORD }} password {{ pw | WORD }}",
		"username {{ user | WORD }} secret 5 {{ pw | WORD }}",
		"snmp-server community {{ community | WORD }} RO",
		"snmp-server community {{ community | WORD }} {{ access | WORD }}",
		"key {{ key | WORD }}",
		"key-string {{ key | WORD }}",
		"tacacs-server host {{ host | IP }} key {{ key | WORD }}",
		"{{ password | WORD }}",
		"{{ password | WORD }} {{ secret | WORD }}",
		"{{ x | contains(\"password\") }}",
		"set password {{ pw | WORD }}",
		"ip ospf authentication-key {{ k | WORD }}",
		"neighbor {{ ip | IP }} password {{ pw | WORD }}",
	} {
		if got := secretValues(t, line, true); len(got) > 0 {
			t.Errorf("template %q: secrets %q", line, got)
		}
	}
}

// A literal secret in a template is still found, beside a placeholder or
// in a placeholder's arguments: they are person-written text.
func TestTemplateLiteralSecretStillFound(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"password s3cr3tP4ss {{ x }}", []string{"s3cr3tP4ss"}},
		{"password s3cr3tP4ss {{ x | WORD }}", []string{"s3cr3tP4ss"}},
		{"{{ x | WORD }} password s3cr3tP4ss", []string{"s3cr3tP4ss"}},
		{"enable secret 5 s3cr3tP4ss {{ x | WORD }}", []string{"s3cr3tP4ss"}},
		// A default is the value when the variable is absent.
		{`password {{ x | default("hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`password {{ x | default('hunter2Secret') }}`, []string{"hunter2Secret"}},
		{`password {{x|default("hunter2Secret")}}`, []string{"hunter2Secret"}},
		{`password {{ x | WORD | default("hunter2Secret") }}`, []string{"hunter2Secret"}},
		// Secret lines written in an argument.
		{`{{ x | default("password hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`{{ x | set("enable secret hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`{{ x | re("password hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`{{ x | set("password hunter2Secret") | WORD }}`, []string{"hunter2Secret"}},
		// The guard's own rules too.
		{"password {{ x }} {{ y | default(\"$1$abcdefgh$ijklmnopqrstuv\") }}", []string{"$1$abcdefgh$ijklmnopqrstuv"}},
		// Text in a placeholder outside any function's parentheses is
		// person-written text too (review of #507).
		{`{{ x | password hunter2Secret }}`, []string{"hunter2Secret"}},
		{`{{x|password hunter2Secret}}`, []string{"hunter2Secret"}},
		{`{{ x | enable secret 7 0822455D0A16 }}`, []string{"0822455D0A16"}},
		{`{{ x | ORPHRASE | enable secret hunter2Secret }}`, []string{"hunter2Secret"}},
		{`{{ x | "enable secret hunter2Secret" }}`, []string{"hunter2Secret"}},
		// In a <macro>, "{{" can be a Python string's text.
		{`s = "{{ enable secret hunter2Secret }}"`, []string{"hunter2Secret"}},
		{`{{ x | re("password hunter2Secret") | password s3cr3tP4ss }}`, []string{"hunter2Secret", "s3cr3tP4ss"}},
		// A re(...) value that only looks like regex syntax is still a
		// secret when it holds anything else.
		{`{{ x | re("password !@#%^&*") }}`, []string{"!@#%^&*"}},
		{`{{ x | re("password \\S+!") }}`, []string{`\\S+!`}},
	} {
		got := secretValues(t, c.line, true)
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("template %q: secrets %q, want %q", c.line, got, c.want)
		}
	}
}

// A sample's "{{" is text: sample scanning is unchanged (these are the
// values it found before #501's fix).
func TestSampleBracesStillText(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"password {{ password | WORD }}", []string{"|"}},
		{"password {{ password }}", nil},
		{"password s3cr3t {{ x | default(\"hunter2Secret\") }}", []string{"s3cr3t"}},
		{"enable secret hunter2{{x", []string{"hunter2{{x"}},
	} {
		got := secretValues(t, c.line, false)
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("sample %q: secrets %q, want %q", c.line, got, c.want)
		}
	}
}

// Odd placeholders: "}}" in a quoted argument, an unclosed "{{", an empty
// one. None panics, and the columns are the line's.
func TestTemplatePlaceholderOddForms(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{`password {{ x | re("}}") }}`, nil},
		{`password {{ x | default("a}}b") }}`, []string{"a}}b"}},
		// set(...) is a value the variable takes, like default(...).
		{`password {{ x | default("it's") | set('a"b') }}`, []string{`a"b`, "it's"}},
		{"password {{}}", nil},
		{"password {{", nil},
		{"password {{ x | default(\"unclosed", nil},
		{"password hunter2Secret {{ x | default(", []string{"hunter2Secret"}},
		{`password {{ x | lookup("aux", add_field="password hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`password {{ x | default(key="hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`password {{ x | re("\\d+") | default("") }}`, nil},
	} {
		got := secretValues(t, c.line, true)
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("template %q: secrets %q, want %q", c.line, got, c.want)
		}
	}
}
