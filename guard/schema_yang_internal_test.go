package guard

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// yangValues is the distinct secret values the pattern layer finds in a
// schema read in YANG mode, with each value's column checked.
func yangValues(t *testing.T, text string) []string {
	t.Helper()
	lines := strings.Split(text, "\n")
	var out []string
	for i, hs := range modeLineHits(text, modeYANG) {
		for _, h := range hs {
			if h.kind != KindSecret {
				continue
			}
			if l := lines[i]; h.col < 0 || h.col+len(h.value) > len(l) || l[h.col:h.col+len(h.value)] != h.value {
				t.Errorf("line %d %q: hit %q at column %d isn't there", i+1, lines[i], h.value, h.col)
			}
			out = append(out, h.value)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// #511: YANG statements in a parser's schema are syntax: a statement's
// keyword or a leaf's name is not a secret keyword on its own.
func TestYANGStatementsNotSecrets(t *testing.T) {
	text := `module m {
  yang-version 1.1;
  namespace "urn:example:m";
  prefix m;
  container auth {
    list user {
      key name;
      key "name vrf";
      key name; // the list's key
      unique "name secret";
      description "Users, " + "with a name " + 'each';
      leaf name { type string; }
      leaf password { type string; }
      leaf secret {
        type string;
        description "The enable secret, hashed.";
      }
      leaf key { type string; mandatory true; }
      leaf-list key-string { type string; }
      leaf auth-key { type string; }
      leaf password-encryption { type enumeration { enum md5; enum sha256; } default md5; }
      leaf password-required { default true; type boolean; }
      leaf secret-length { type uint8; default 12; }
      leaf community { type string; }
      leaf p { type string { pattern '\S+'; pattern "[^ ]+"; } }
      container tacacs-server { leaf key { type secret; } }
      leaf psk {
        type string;
        default "";
      }
      m:secret-ext password;
    }
  }
  typedef secret { type string; }
  grouping key-chain { leaf key-id { type uint32; default 1; } }
}`
	if got := yangValues(t, text); len(got) > 0 {
		t.Errorf("YANG syntax read as secrets: %q", got)
	}
}

// A literal secret written into a schema is still found: a leaf's default,
// a description, reference or pattern string, a comment, or a line that
// isn't a YANG statement.
func TestYANGLiteralSecretStillFound(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"leaf secret {\n  type string;\n  default \"hunter2Secret\";\n}", []string{"hunter2Secret"}},
		{"leaf password { type string; default 'hunter2Secret'; }", []string{"hunter2Secret"}},
		{"leaf enable-password { type string; default hunter2Secret; }", []string{"hunter2Secret"}},
		{"leaf-list snmp-community { type string; default \"s3cr3tComm\"; }", []string{"s3cr3tComm"}},
		{"typedef auth-key { type string; default hunter2Secret; }", []string{"hunter2Secret"}},
		{"leaf password { default hunter2Secret; type string; }", []string{"hunter2Secret"}},
		{"leaf password { default hunter2Secret; }", []string{"hunter2Secret"}},
		{"leaf password { type my:secret-type; default hunter2Secret; }", []string{"hunter2Secret"}},
		{"leaf password { type string; default hunter2Secret;", []string{"hunter2Secret"}},
		{"augment /a { refine b/password { default hunter2Secret; } }", []string{"hunter2Secret"}},
		{"leaf x { description \"password hunter2Secret\"; }", []string{"hunter2Secret"}},
		{"leaf x {\n  description\n    \"Set it with\n     enable secret hunter2Secret\n     on the device.\";\n}", []string{"hunter2Secret"}},
		{"leaf x { reference \"enable secret hunter2Secret\"; }", []string{"hunter2Secret"}},
		{"leaf x { type string { pattern \"password hunter2Secret\"; } }", []string{"hunter2Secret"}},
		{"module m {\n  description \"Notes:\n    key hunter2;\n  \";\n}", []string{"hunter2"}},
		{"leaf x { type string; } // password hunter2Secret", []string{"hunter2Secret"}},
		{"/* enable secret hunter2Secret */\nleaf x { type string; }", []string{"hunter2Secret"}},
		{"module m {\n  enable secret hunter2Secret\n}", []string{"hunter2Secret"}},
		{"password hunter2Secret", []string{"hunter2Secret"}},
		// A statement has one argument (strings joined by "+" aside): more
		// words aren't YANG.
		{"leaf x {\n  description\n  enable secret hunter2Secret;\n}", []string{"hunter2Secret"}},
		{"key name\nenable secret hunter2Secret", []string{"hunter2Secret", "name"}},
	} {
		got := yangValues(t, c.text)
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("schema %q: secrets %q, want %q", c.text, got, c.want)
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
func TestYANGSecretDefaultEdgeCases(t *testing.T) {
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
