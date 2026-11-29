package gottp

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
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

func TestExcelFormatterWritesWorkbook(t *testing.T) {
	t.Chdir(t.TempDir())
	const tpl = `<group name="g">
i {{ n }} {{ v | to_int }}
</group>
<output format="excel" returner="file, self" url="out/" filename="r">
table = [{"path": "g", "tab_name": "vals", "headers": "n, v, x", "missing": "-"}, {"path": "g"}]
</output>
`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(Inputs{"Default_Input": "i a 1\ni b 2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// With "self", the workbook is the result; its JSON form lists the
	// sheets and their rows.
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	const wantJSON = `{"sheets":[{"name":"vals","rows":[["n","v","x"],["a",1,"-"],["b",2,"-"]]},{"name":"Sheet1","rows":[["n","v"],["a",1],["b",2]]}]}`
	if string(b) != wantJSON {
		t.Errorf("result JSON = %s, want %s", b, wantJSON)
	}
	f, err := excelize.OpenFile("out/r.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, want := f.GetSheetList(), []string{"vals", "Sheet1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sheets = %v, want %v", got, want)
	}
	rows, err := f.GetRows("vals")
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"n", "v", "x"}, {"a", "1", "-"}, {"b", "2", "-"}}; !reflect.DeepEqual(rows, want) {
		t.Errorf("vals rows = %v, want %v", rows, want)
	}
}

func TestExcelFormatterErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, out := range map[string]string{
		"no_table":    `<output format="excel" returner="file" filename="r"/>`,
		"no_filename": "<output format=\"excel\" returner=\"file\">\ntable = [{\"path\": \"g\"}]\n</output>",
		"no_path":     "<output format=\"excel\" returner=\"file\" filename=\"r\">\ntable = [{\"tab_name\": \"t\"}]\n</output>",
	} {
		ct, err := CompileTemplate("<group name=\"g\">\ni {{ n }}\n</group>\n" + out)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ct.Parse(Inputs{"Default_Input": "i a\n"}, nil, nil); err == nil {
			t.Errorf("%s: want an error, as Python TTP fails", name)
		}
	}
	if _, err := os.Stat("Output"); err == nil {
		t.Error("a failed excel output created ./Output")
	}
}
