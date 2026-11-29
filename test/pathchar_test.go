package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// <template pathchar=...> sets the string a group's name= path is split
// on, as in Python TTP (#239). The gottp-repros/issue239_* cases check the
// Python-style API against TTP 0.10.1; these check the map API, ParseStream
// and a serialized template.
func TestPathChar(t *testing.T) {
	const tpl = "<template pathchar=\"/\">\n<group name=\"intf/{{ name }}\">\ninterface {{ name }}\n description {{ desc }}\n</group>\n</template>\n"
	const data = "interface Gi1\n description up\n"
	const want = `[{"intf":{"Gi1":{"desc":"up"}}}]`

	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, ct *gottp.CompiledTemplate) {
		t.Helper()
		got, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		b, _ := json.Marshal(got)
		if string(b) != want {
			t.Errorf("%s: Parse = %s, want %s", label, b, want)
		}
	}
	check("CompileTemplate", ct)
	for _, format := range []string{"gob", "json", "yaml"} {
		b, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := gottp.LoadCompiledTemplate(b, format)
		if err != nil {
			t.Fatal(err)
		}
		check("LoadCompiledTemplate "+format, loaded)
	}

	// ParseStream's group path is TTP's group name: the path joined with ".".
	flat, err := gottp.CompileTemplate("<template pathchar=\"/\">\n<group name=\"a/b\">\ninterface {{ name }}\n</group>\n</template>\n")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	if err := flat.ParseStream(gottp.Inputs{"Default_Input": data}, nil, nil, func(_ map[string]interface{}, _ [2]int, path string) error {
		paths = append(paths, path)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "a.b" {
		t.Errorf("ParseStream group paths = %q, want [a.b]", paths)
	}

	// TTP's str.split("") raises "ValueError: empty separator".
	if _, err := gottp.CompileTemplate("<template pathchar=\"\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>\n"); err == nil || !strings.Contains(err.Error(), "empty separator") {
		t.Errorf("CompileTemplate with pathchar=\"\" = %v, want an empty separator error", err)
	}
}
