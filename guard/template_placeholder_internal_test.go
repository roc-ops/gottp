package guard

import (
	"slices"
	"strings"
	"testing"
	"time"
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

// templateTime is how long the template mode takes to scan text.
// It takes the best of three runs, so a busy CI runner's pauses don't
// make a near-linear scan look super-linear.
func templateTime(text string) time.Duration {
	best := time.Duration(1<<63 - 1)
	for i := 0; i < 3; i++ {
		start := time.Now()
		modeLineHits(text, modeTemplate)
		best = min(best, time.Since(start))
	}
	return best
}

// #507 round 2: placeholders with default(...) or set(...) on a long line
// are scanned in near-linear time: one view per default's index, not one
// per default, and each placeholder's body blanked once.
func TestTemplateDefaultsNearLinear(t *testing.T) {
	for _, unit := range []string{
		`{{ x | default("a") }} `,
		`{{ x | set(a) }} `,
		`{{ x | WORD | re("a") | default("a") | lower | upper | contains("a") }} `,
	} {
		line := func(n int) string { return strings.Repeat(unit, n) + "\n" }
		templateTime(line(100)) // warm up
		t2 := templateTime(line(2000))
		// Four times the size: linear is 4x, quadratic 16x.
		t4 := templateTime(line(8000))
		if t2 > 8*time.Second*timeScale {
			t.Errorf("%q x2000 took %s", unit, t2)
		}
		if t4 > 8*t2+50*time.Millisecond*timeScale {
			t.Errorf("%q: x8000 took %s, x2000 %s: not near-linear", unit, t4, t2)
		}
	}
	// 1 MiB drafts of them: one line, many lines, one placeholder holding
	// them all. Each takes no more than about 4x a quarter of it (a
	// quadratic scan takes 16x), and a few seconds at most.
	for name, draft := range map[string]func(n int) string{
		"one line": func(n int) string {
			unit := `{{ x | default("a") }} `
			return strings.Repeat(unit, n/len(unit))
		},
		"many lines": func(n int) string {
			unit := `password {{ x | default("a") | default("b") }}` + "\n"
			return strings.Repeat(unit, n/len(unit))
		},
		"one placeholder": func(n int) string {
			return "password {{ x" + strings.Repeat(` | default("a")`, n/16) + " }}"
		},
	} {
		// Under the race detector, a quarter of the sizes (same ratio).
		size := 1 << 20
		if timeScale > 1 {
			size = 1 << 18
		}
		quarter := templateTime(draft(size / 4))
		whole := templateTime(draft(size))
		if whole > 9*quarter+100*time.Millisecond*timeScale {
			t.Errorf("%s: 1 MiB took %s, 256 KiB %s: not near-linear", name, whole, quarter)
		}
		if whole > 20*time.Second*timeScale {
			t.Errorf("%s: 1 MiB took %s", name, whole)
		}
	}
}

// Sharing a view between placeholders still finds each default; a second
// default on a placeholder is read too.
func TestTemplateSharedDefaultViews(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{`username {{ u | default("admin") }} password {{ p | default("hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`password {{ p | default("hunter2Secret") }} secret {{ s | default("s3cr3tValue") }}`, []string{"hunter2Secret", "s3cr3tValue"}},
		{`password {{ p | default("x") | default("hunter2Secret") }}`, []string{"hunter2Secret", "x"}},
		{`password {{ p | default("hunter2Secret") }} {{ q | default("other") }} enable secret {{ s | default("") | default("s3cr3tValue") }}`, []string{"hunter2Secret", "s3cr3tValue"}},
		{strings.Repeat("x ", 300) + `password {{ p | default("") | default("hunter2Secret") }}` + strings.Repeat(" y", 300), []string{"hunter2Secret"}},
		// set(...) is the variable's value, like default(...).
		{`password {{ x | set(hunter2Secret) }}`, []string{"hunter2Secret"}},
		{`password {{ x | set("hunter2Secret") }}`, []string{"hunter2Secret"}},
		{`enable secret {{ x | set(hunter2Secret) }}`, []string{"hunter2Secret"}},
	} {
		if got := secretValues(t, c.line, true); strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%q: secrets %q, want %q", c.line, got, c.want)
		}
	}
	for _, line := range []string{
		"interface {{ name | set(Loopback0) }}",
		"description {{ d | set(uplink) }}",
		"{{ vrf | set(global) }}",
		"{{ x | set(hunter2Secret) }}",
		"password {{ password | set(password) }}",
	} {
		if got := secretValues(t, line, true); len(got) > 0 {
			t.Errorf("%q: secrets %q, want none", line, got)
		}
	}
}
