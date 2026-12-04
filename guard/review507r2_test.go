package guard

import (
	"strings"
	"testing"
	"time"
)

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
		if whole > 6*quarter+100*time.Millisecond*timeScale {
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

// #507 round 2: a token holding ":" is an extension keyword only as
// prefix:name with a declared prefix; otherwise its line is plain text.
func TestYANGExtensionNeedsDeclaredPrefix(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"module m {\n  prefix m;\n  password: hunter2Secret\n}", []string{"hunter2Secret"}},
		{"module m {\n  prefix m;\n  password: hunter2Secret;\n}", []string{"hunter2Secret"}},
		{"module m {\n  prefix m;\n  password: hunter2Secret", []string{"hunter2Secret"}},
		{"module m {\n  prefix m;\n  password:hunter2Secret\n}", []string{"hunter2Secret"}},
		{"module m {\n  prefix m;\n  password:hunter2Secret;\n}", []string{"hunter2Secret"}},
		{"password: hunter2Secret", []string{"hunter2Secret"}},
		{"module m {\n  prefix m;\n  x:secret hunter2Secret;\n}", []string{"hunter2Secret"}},
	} {
		got := yangValues(t, c.text)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("schema %q: secrets %q, want %q", c.text, got, c.want)
		}
	}
	// Declared prefixes, the module's own or an import's.
	ok := "module m {\n  prefix m;\n  import ext { prefix x; }\n  import other { prefix \"o\"; revision-date 2020-01-01; }\n" +
		"  m:secret-ext password;\n  x:password-hint key;\n  o:secret \"name\";\n  x:enable-secret;\n}"
	if got := yangValues(t, ok); len(got) > 0 {
		t.Errorf("declared extensions read as secrets: %q", got)
	}
	sub := "submodule s {\n  belongs-to m { prefix m; }\n  m:secret-ext password;\n}"
	if got := yangValues(t, sub); len(got) > 0 {
		t.Errorf("a submodule's belongs-to prefix: secrets %q", got)
	}
}

// #507 round 2, low findings in YANG mode.
func TestYANGRound2Low(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		// "+" pieces on one line are one string.
		{`leaf x { description "enable secret " + "hunter2Secret"; }`, []string{"hunter2Secret"}},
		{`leaf password { type string; default "hunter2" + "Secret"; }`, []string{"Secret", "hunter2"}},
		// A default over several lines.
		{"leaf password {\n  type string;\n  default\n    \"hunter2Secret\n    \";\n}", []string{"hunter2Secret"}},
		{"leaf password {\n  type string;\n  default \"\n    hunter2Secret\";\n}", []string{"hunter2Secret"}},
		// The type exemption holds only when the value is of the type.
		{`leaf password { type uint32; default "hunter2Secret"; }`, []string{"hunter2Secret"}},
		{`leaf password { type boolean; default hunter2Secret; }`, []string{"hunter2Secret"}},
		{`leaf password { type decimal64 { fraction-digits 2; } default hunter2Secret; }`, []string{"hunter2Secret"}},
		{`leaf password { type enumeration { enum md5; } default hunter2Secret; }`, []string{"hunter2Secret"}},
		{`leaf password { type bits { bit a; } default "hunter2Secret a"; }`, []string{"hunter2Secret"}},
		{`leaf password { type identityref { base x; } default hunter2Secret; }`, []string{"hunter2Secret"}},
		{`leaf password { type empty; default hunter2Secret; }`, []string{"hunter2Secret"}},
		// deviate … { default … }
		{"deviation /m:a/m:password {\n  deviate replace { default hunter2Secret; }\n}", []string{"hunter2Secret"}},
		{"deviation /a/secret { deviate add { default \"hunter2Secret\"; } }", []string{"hunter2Secret"}},
	} {
		got := yangValues(t, c.text)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("schema %q: secrets %q, want %q", c.text, got, c.want)
		}
	}
	for _, text := range []string{
		`leaf password-length { type uint32; default "12"; }`,
		`leaf password-length { type int8; default -0x1f; }`,
		`leaf password-required { type boolean; default "false"; }`,
		`leaf secret-ratio { type decimal64 { fraction-digits 2; } default -1.25; }`,
		`leaf password-hash { type enumeration { enum md5; enum sha256 { value 2; } } default sha256; }`,
		`leaf password-flags { type bits { bit a; bit b; } default "a b"; }`,
		"identity sha256;\nleaf password-hash { type identityref { base h; } default sha256; }",
		"module m { prefix m; import h { prefix h; }\nleaf password-hash { type identityref { base h:x; } default h:sha256; } }",
		"deviation /a/password {\n  deviate replace { type uint8; default 5; }\n}",
		`leaf x { description "a " + "b"; }`,
	} {
		if got := yangValues(t, text); len(got) > 0 {
			t.Errorf("schema %q: secrets %q, want none", text, got)
		}
	}
}

// #507 round 2 review: a long schema line holding many statements that
// aren't YANG is read as plain text once, not once per statement.
func TestSchemaPlainStatementsNearLinear(t *testing.T) {
	yangTime := func(text string) time.Duration {
		best := time.Duration(1<<63 - 1)
		for i := 0; i < 3; i++ {
			start := time.Now()
			modeLineHits(text, modeYANG)
			best = min(best, time.Since(start))
		}
		return best
	}
	for _, unit := range []string{"x a b; ", "zz:x a; "} {
		schema := func(n int) string {
			return "module m { prefix m; " + strings.Repeat(unit, n/len(unit)) + "}\n"
		}
		yangTime(schema(1 << 10)) // warm up
		t8 := yangTime(schema(8 << 10))
		t32 := yangTime(schema(32 << 10))
		if t32 > 8*t8+50*time.Millisecond*timeScale {
			t.Errorf("%q: 32 KiB took %s, 8 KiB %s: not near-linear", unit, t32, t8)
		}
		if t32 > 4*time.Second*timeScale {
			t.Errorf("%q: 32 KiB took %s", unit, t32)
		}
	}
	// Still found: a secret in such a line.
	hs := modeLineHits("module m { prefix m; x a b; password hunter2Secret; y c d; }\n", modeYANG)
	found := false
	for _, line := range hs {
		for _, h := range line {
			found = found || h.value == "hunter2Secret"
		}
	}
	if !found {
		t.Errorf("hunter2Secret not found: %+v", hs)
	}
}
