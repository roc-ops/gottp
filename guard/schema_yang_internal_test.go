package guard

import (
	"slices"
	"strings"
	"testing"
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
