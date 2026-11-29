package gottp

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// returner="file" and format="excel" write what Python TTP writes (#254);
// test/returners_ttp_test.go compares them with TTP itself.
func TestFileReturnerWritesFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const tpl = `<vars>site = "S1"</vars>
<group name="g">
i {{ n | record("last") }}
</group>
<output format="json" returner="file" url="out/" filename="{site}_{last}.json"/>
`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "returner") {
			t.Errorf("unexpected warning: %s", w)
		}
	}
	res, err := ct.Parse(Inputs{"Default_Input": "i a\ni b\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Without "self" the output returns its data unchanged.
	want := []interface{}{map[string]interface{}{"g": []interface{}{
		map[string]interface{}{"n": "a"}, map[string]interface{}{"n": "b"},
	}}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %#v", res)
	}
	got, err := os.ReadFile("out/S1_b.json")
	if err != nil {
		t.Fatal(err)
	}
	const wantFile = "[\n    {\n        \"g\": [\n            {\n                \"n\": \"a\"\n            },\n            {\n                \"n\": \"b\"\n            }\n        ]\n    }\n]"
	if string(got) != wantFile {
		t.Errorf("file = %q, want %q", got, wantFile)
	}
}

// TestExcelFormatterNeedsImport: format="excel" isn't built in. Without
// import _ "github.com/roc-ops/gottp/excel" (which this package's tests
// don't import; excel/excel_test.go tests the formatter) a template with
// it fails to compile, saying how to enable it, as Python TTP's excel
// formatter needs openpyxl.
func TestExcelFormatterNeedsImport(t *testing.T) {
	for _, tpl := range []string{
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" returner=\"file\" filename=\"r\">\ntable = [{\"path\": \"g\"}]\n</output>\n",
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output name=\"x\" format=\"excel\"/>\n",
	} {
		_, err := CompileTemplate(tpl)
		if err == nil || !strings.Contains(err.Error(), `import _ "github.com/roc-ops/gottp/excel"`) {
			t.Errorf("CompileTemplate error = %v, want one naming the import", err)
		}
	}
}
