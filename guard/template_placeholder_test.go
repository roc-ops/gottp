package guard_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// #501: a template line that reads a password into a variable through a
// filter isn't a secret; a literal default in the template is; the same
// line in a sample is device text, scanned as before.
func TestTemplatePlaceholderWithFilterNotASecret(t *testing.T) {
	tmpl := "<group name=\"auth\">\npassword {{ password | WORD }}\nenable secret 5 {{ secret | re(\"\\\\S+\") }}\nsnmp-server community {{ community | WORD }} {{ access | WORD }}\n</group>\n"
	if res := scan(t, lib("", tmpl, "nothing\n", "", nil)); !res.Passed {
		t.Fatalf("a template's placeholders flagged: %v", summary(res))
	}

	lit := "<group name=\"auth\">\npassword {{ password | WORD | default(\"hunter2Secret\") }}\n</group>\n"
	res := scan(t, lib("", lit, "nothing\n", "", nil))
	var got []string
	for _, f := range res.Findings {
		if f.Kind == guard.KindSecret {
			got = append(got, f.File)
		}
	}
	if len(got) != 1 || !strings.HasSuffix(got[0], "/template.ttp") {
		t.Fatalf("a template's literal default: secret findings in %v, want one in the template (%v)", got, summary(res))
	}
	exactly(t, lib("", lit, "nothing\n", "", nil), guard.KindSecret, "hunter2Secret")

	exactly(t, textLib("password {{ password | WORD }}\n"), guard.KindSecret, "|")
}

// A printed document that names a parser (a read_parser reply) reads its
// "template" in template mode; any other string beside it is plain text.
func TestCheckOutputParserTemplateMode(t *testing.T) {
	fs := lib("", "<group name=\"auth\">\npassword {{ password | WORD }}\n</group>\n", "nothing\n", "", nil)
	doc := func(key, text string) []byte {
		b, err := json.Marshal(map[string]any{"parser": map[string]any{"path": pdir}, key: text})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	const line = "password {{ password | WORD }}\n"
	res, err := guard.CheckOutputWithOptions(fs, "response", doc("template", line), nil)
	if err != nil || !res.Passed {
		t.Fatalf("a reply's template placeholder flagged: %v %v", err, summary(res))
	}
	res, err = guard.CheckOutputWithOptions(fs, "response", doc("template", "password {{ p | default(\"hunter2Secret\") }}\n"), nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Passed {
		t.Fatalf("a reply's template literal default passed: %v", err)
	}
	res, err = guard.CheckOutputWithOptions(fs, "response", doc("template", "{{ x | password hunter2Secret }}\n"), nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Passed {
		t.Fatalf("a reply's template text outside a function's parentheses passed: %v", err)
	}
	res, err = guard.CheckOutputWithOptions(fs, "response", doc("notes", line), nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Passed {
		t.Fatalf("plain text beside a parser read as a template: %v", err)
	}
}

// #511: a printed document that names a parser (a read_parser reply) reads
// its "schema" as YANG: a list's key and a secret-named leaf are syntax, a
// literal default is still a secret.
func TestCheckOutputParserSchemaMode(t *testing.T) {
	fs := lib("", "<group name=\"auth\">\npassword {{ password | WORD }}\n</group>\n", "nothing\n", "", nil)
	doc := func(schema string) []byte {
		b, err := json.Marshal(map[string]any{"parser": map[string]any{"path": pdir}, "schema": schema})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	const yang = "module m {\n  list user {\n    key name;\n    leaf name { type string; }\n    leaf secret { type string; }\n  }\n}\n"
	res, err := guard.CheckOutputWithOptions(fs, "response", doc(yang), nil)
	if err != nil || !res.Passed {
		t.Fatalf("a reply's schema flagged: %v %v", err, summary(res))
	}
	res, err = guard.CheckOutputWithOptions(fs, "response", doc("leaf secret { type string; default \"hunter2Secret\"; }\n"), nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Passed {
		t.Fatalf("a reply's schema literal default passed: %v", err)
	}
	// The same text is a schema only beside a parser.
	b, _ := json.Marshal(map[string]any{"schema": yang})
	if _, err := guard.CheckOutputWithOptions(fs, "response", b, nil); err == nil {
		t.Fatal("a schema beside no parser read as YANG")
	}
}

// "{{" marks a template variable only in the template: in a sample it is a
// secret like any other.
func TestTemplateSkipOnlyInTemplates(t *testing.T) {
	exactly(t, textLib("enable secret hunter2{{x\n"), guard.KindSecret, "hunter2{{x")
	fs := lib("", "<group name=\"x\">\nenable secret {{ pw }}\nusername {{ u }} password {{ p }}\n</group>\n", "nothing\n", "", nil)
	if res := scan(t, fs); !res.Passed {
		t.Fatalf("a template's variables flagged: %v", summary(res))
	}
}
