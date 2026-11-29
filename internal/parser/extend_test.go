package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles writes name -> content files into a new temporary directory,
// which becomes the working directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func TestExtendErrors(t *testing.T) {
	writeFiles(t, map[string]string{
		"g.txt":    "<group name=\"g\">\nvlan {{ v }}\n</group>\n",
		"loop.txt": "<extend template=\"loop.txt\"/>\n",
	})
	cases := []struct {
		name, template, want string
	}{
		{"missing file", `<extend template="nope.txt"/>`, `no file at path "nope.txt"`},
		{"missing file in a group", "<group name=\"x\">\na {{ a }}\n<extend template=\"nope.txt\"/>\n</group>", `no file at path "nope.txt"`},
		{"no template attribute", `<extend/>`, `no file at path ""`},
		{"self extend", `<extend template="loop.txt"/>`, "nest more than"},
		{"macro fails", "<macro>\ndef m(text):\n    return 1 // 0\n</macro>\n<extend template=\"g.txt\" macro=\"m\"/>", "<extend> macro m failed"},
		{"macro returns no text", "<macro>\ndef m(text):\n    return None\n</macro>\n<extend template=\"g.txt\" macro=\"m\"/>", "<extend> macro m returned <nil>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseTemplate(c.template)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got error %v, want one containing %q", err, c.want)
			}
		})
	}
}

func TestExtendPathResolution(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"here.txt":            "<group name=\"cwd\">\na {{ a }}\n</group>\n",
		"tdir/here.txt":       "<group name=\"env\">\na {{ a }}\n</group>\n",
		"tdir/only_there.txt": "<group name=\"env_only\">\na {{ a }}\n</group>\n",
	})
	t.Setenv("TTP_TEMPLATES_DIR", filepath.Join(dir, "tdir"))
	cases := map[string]string{
		`<extend template="here.txt"/>`:                                       "cwd", // the working directory comes first
		`<extend template="only_there.txt"/>`:                                 "env_only",
		`<extend template="ttp://only_there.txt"/>`:                           "env_only",
		`<extend template="` + filepath.Join(dir, "tdir", "here.txt") + `"/>`: "env",
	}
	for template, want := range cases {
		tmpl, err := ParseTemplate(template)
		if err != nil {
			t.Fatalf("%s: %v", template, err)
		}
		if len(tmpl.Groups) != 1 || tmpl.Groups[0].Name != want {
			t.Errorf("%s: got groups %v, want one named %q", template, tmpl.Groups, want)
		}
	}
}

func TestExtendInGroupWarnsAboutIgnoredTags(t *testing.T) {
	writeFiles(t, map[string]string{
		"peers.txt": "<vars>\nx = 1\n</vars>\n<lookup name=\"l\">\na = 1\n</lookup>\n<group name=\"peers\">\n neighbor {{ peer }}\n</group>\n",
	})
	tmpl, err := ParseTemplate("<group name=\"bgp\">\nrouter bgp {{ asn }}\n<extend template=\"peers.txt\"/>\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Vars) != 0 || len(tmpl.Lookups) != 0 {
		t.Errorf("vars %v and lookups %v should not be loaded from an extend in a group", tmpl.Vars, tmpl.Lookups)
	}
	if g := tmpl.Groups[0]; len(g.Groups) != 1 || g.Groups[0].Name != "peers" {
		t.Fatalf("want the peers group in bgp, got %+v", g.Groups)
	}
	want := `<extend template="peers.txt"> inside group "bgp" loads only the extended template's <group> and <extend> tags, as in Python TTP: its <lookup>, <vars> are ignored`
	if !hasWarning(tmpl.Warnings, want) {
		t.Errorf("warnings %q lack %q", tmpl.Warnings, want)
	}
}

func TestExtendTextInGroup(t *testing.T) {
	writeFiles(t, map[string]string{"rid.txt": " router-id {{ rid }}"})
	tmpl, err := ParseTemplate("<group name=\"bgp\">\nrouter bgp {{ asn }}\n<group name=\"peers\">\n neighbor {{ peer }}\n</group>\n<extend template=\"rid.txt\"/>\n bgp log-neighbor-changes {{ log | set(True) }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	g := tmpl.Groups[0]
	// TTP appends the text to the group's own text, before its first child
	// tag; gottp also keeps the line after the <extend>, which TTP loses.
	// The text-only template's text is "\n" + file + "\n", as TTP wraps it.
	wantPattern := "\nrouter bgp {{ asn }}\n\n router-id {{ rid }}\n\n\n bgp log-neighbor-changes {{ log | set(True) }}\n"
	if g.Pattern != wantPattern {
		t.Errorf("pattern %q, want %q", g.Pattern, wantPattern)
	}
	if want := len("\nrouter bgp {{ asn }}\n\n router-id {{ rid }}\n"); g.TailStart != want {
		t.Errorf("TailStart %d, want %d", g.TailStart, want)
	}
}

func TestExtendTextOfNestedExtendIsIgnored(t *testing.T) {
	writeFiles(t, map[string]string{
		"rid.txt":  " router-id {{ rid }}",
		"base.txt": "<group name=\"g\">\na {{ a }}\n</group>\n<extend template=\"rid.txt\"/>\n",
	})
	tmpl, err := ParseTemplate(`<extend template="base.txt"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 {
		t.Fatalf("got %d groups, want 1", len(tmpl.Groups))
	}
	want := `<extend template="base.txt">: the text of a template it extends is ignored, as in Python TTP, because "base.txt" has tags: "router-id {{ rid }}"`
	if !hasWarning(tmpl.Warnings, want) {
		t.Errorf("warnings %q lack %q", tmpl.Warnings, want)
	}
}

func TestExtendNamedTemplateBecomesNestedTemplate(t *testing.T) {
	writeFiles(t, map[string]string{
		"named.txt": "<template name=\"vlans\">\n<group name=\"vlan\">\nvlan {{ v }}\n</group>\n</template>\n",
	})
	tmpl, err := ParseTemplate(`<extend template="named.txt"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Templates) != 1 || tmpl.Templates[0].Name != "vlans" || len(tmpl.Templates[0].Groups) != 1 {
		t.Fatalf("want a nested template vlans with one group, got %+v", tmpl.Templates)
	}
}

func hasWarning(warnings []string, want string) bool {
	for _, w := range warnings {
		if w == want {
			return true
		}
	}
	return false
}

// An absolute path isn't looked for in TTP_TEMPLATES_DIR: Python's
// os.path.join keeps it as it is.
func TestExtendAbsolutePathNotInTemplatesDir(t *testing.T) {
	dir := writeFiles(t, map[string]string{"tdir/abs_only.txt": "<group name=\"env\">\na {{ a }}\n</group>\n"})
	t.Setenv("TTP_TEMPLATES_DIR", filepath.Join(dir, "tdir"))
	_, err := ParseTemplate(`<extend template="/abs_only.txt"/>`)
	if err == nil || !strings.Contains(err.Error(), `no file at path "/abs_only.txt"`) {
		t.Fatalf("got error %v, want no file at /abs_only.txt", err)
	}
}

// macro= uses the template's macro language as the runtime does: the first
// macro block that names one, not only the first block.
func TestExtendMacroLanguageFromFirstNamingBlock(t *testing.T) {
	writeFiles(t, map[string]string{"ext.txt": "<group name=\"a\">\na {{ x }}\n</group>\n"})
	tmpl, err := ParseTemplate("<macro>\ndef other(t):\n    return t\n</macro>\n<macro language=\"javascript\">\nfunction ren(t) { return t.replace('name=\"a\"', 'name=\"js\"'); }\n</macro>\n<extend template=\"ext.txt\" macro=\"ren\"/>\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 || tmpl.Groups[0].Name != "js" {
		t.Fatalf("got groups %v, want one named js", tmpl.Groups)
	}
}

// A group option written twice in different case fails: TTP combines
// name, functions and chain (Name="x" name="y" is the path x.y).
func TestGroupOptionTwiceInDifferentCase(t *testing.T) {
	for _, tpl := range []string{
		"<group Name=\"x\" name=\"y\">\ni {{ n }}\n</group>",
		"<group name=\"g\" Functions=\"del('n')\" functions=\"contains('n')\">\ni {{ n }}\n</group>",
		"<group name=\"g\" chain=\"a\" CHAIN=\"b\">\ni {{ n }}\n</group>",
	} {
		if _, err := ParseTemplate(tpl); err == nil || !strings.Contains(err.Error(), "write the option once") {
			t.Errorf("%q: err = %v, want the option-twice error", tpl, err)
		}
	}
	if _, err := ParseTemplate("<group Name=\"x\">\ni {{ n }}\n</group>"); err != nil {
		t.Errorf("one Name=: %v", err)
	}
}
