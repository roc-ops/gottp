package excel_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/xuri/excelize/v2"
)

// format="excel" writes what Python TTP writes (#254);
// test/returners_ttp_test.go compares the workbooks with TTP's.

func TestExcelFormatterWritesWorkbook(t *testing.T) {
	t.Chdir(t.TempDir())
	const tpl = `<group name="g">
i {{ n }} {{ v | to_int }}
</group>
<output format="excel" returner="file, self" url="out/" filename="r">
table = [{"path": "g", "tab_name": "vals", "headers": "n, v, x", "missing": "-"}, {"path": "g"}]
</output>
`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "i a 1\ni b 2\n"}, nil, nil)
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
		ct, err := gottp.CompileTemplate("<group name=\"g\">\ni {{ n }}\n</group>\n" + out)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil); err == nil {
			t.Errorf("%s: want an error, as Python TTP fails", name)
		}
	}
	if _, err := os.Stat("Output"); err == nil {
		t.Error("a failed excel output created ./Output")
	}
}

// parseExcel compiles and parses tpl with input, failing the test on an
// error.
func parseExcel(t *testing.T, tpl, input string) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": input}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func sheetRows(t *testing.T, path, sheet string) [][]string {
	t.Helper()
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := f.GetRows(sheet)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// An absolute filename is the workbook's path, as os.path.join(url,
// filename) makes it, for update too: the second run adds its rows to the
// workbook the first wrote instead of replacing it.
func TestExcelUpdateAbsoluteFilename(t *testing.T) {
	t.Chdir(t.TempDir())
	abs := filepath.Join(t.TempDir(), "abs.xlsx")
	tpl := `<group name="g">
i {{ n }}
</group>
<output format="excel" returner="file" url="out/" filename="` + abs + `" update="True">
table = [{"path": "g", "tab_name": "t"}]
</output>
`
	parseExcel(t, tpl, "i a\n")
	parseExcel(t, tpl, "i b\n")
	if got, want := sheetRows(t, abs, "t"), [][]string{{"n"}, {"a"}, {"b"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// A row whose cells are all "" (missing values) is a row, as openpyxl
// counts it: an update adds its rows after it, not over it.
func TestExcelUpdateKeepsEmptyRows(t *testing.T) {
	t.Chdir(t.TempDir())
	const tpl = `<group name="g">
i {{ n }} {{ v | default("") }}
</group>
<output format="excel" returner="file" url="out/" filename="e" update="True">
table = [{"path": "g", "tab_name": "t", "headers": "v"}]
</output>
`
	parseExcel(t, tpl, "i a\n")
	parseExcel(t, tpl, "i b 1\n")
	f, err := excelize.OpenFile("out/e.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if v, _ := f.GetCellValue("t", "A3"); v != "1" {
		t.Errorf("A3 = %q, want the second run's row after the first's empty one", v)
	}
}

func TestExcelTabNames(t *testing.T) {
	t.Chdir(t.TempDir())
	const group = "<group name=\"g\">\ni {{ n }}\n</group>\n"
	// A tab_name openpyxl takes as false is its default title, "Sheet".
	parseExcel(t, group+`<output format="excel" returner="file" url="out/" filename="f">
table = [{"path": "g", "tab_name": ""}, {"path": "g", "tab_name": None}]
</output>`, "i a\n")
	f, err := excelize.OpenFile("out/f.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.GetSheetList(), []string{"Sheet", "Sheet1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sheets = %v, want %v", got, want)
	}
	f.Close()
	// Any other tab_name that isn't a string is openpyxl's TypeError.
	ct, err := gottp.CompileTemplate(group + `<output format="excel" returner="file" url="out/" filename="n">
table = [{"path": "g", "tab_name": 5}]
</output>`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), "TypeError") {
		t.Errorf("tab_name=5: error = %v, want TypeError", err)
	}
	if _, err := os.Stat("out/n.xlsx"); err == nil {
		t.Error("a failed excel output wrote its workbook")
	}
}

// TestExcelSandbox: with gottp.CompileOptions.Sandbox, format="excel"
// with update, which reads the workbook it updates, fails the compile, as
// does returner="file"; without update the workbook is only a value.
func TestExcelSandbox(t *testing.T) {
	t.Chdir(t.TempDir())
	opts := &gottp.CompileOptions{Sandbox: true}
	for tpl, want := range map[string]string{
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" filename=\"w.xlsx\" update=\"True\">\ntable = [{\"path\": \"g\"}]\n</output>\n":                `format="excel" with update reads a workbook file`,
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" returner=\"file\" filename=\"w.xlsx\">\ntable = [{\"path\": \"g\"}]\n</output>\n":              `returner="file" writes a file`,
		"<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" filename=\"w.xlsx\" load=\"python\">\nupdate = True\ntable = [{\"path\": \"g\"}]\n</output>\n": `format="excel" with update reads a workbook file`,
	} {
		if _, err := gottp.CompileTemplate(tpl); err != nil {
			t.Errorf("without Sandbox: %v", err)
		}
		if _, err := gottp.CompileTemplateWithOptions(tpl, opts); !errors.Is(err, gottp.ErrSandbox) || !strings.Contains(err.Error(), want) {
			t.Errorf("CompileTemplateWithOptions(Sandbox) = %v, want ErrSandbox naming %q", err, want)
		}
	}
	ct, err := gottp.CompileTemplateWithOptions("<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"excel\" filename=\"w.xlsx\">\ntable = [{\"path\": \"g\"}]\n</output>\n", opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Errorf("the sandboxed parse wrote %v", entries)
	}
}
