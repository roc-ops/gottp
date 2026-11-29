package output

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/xuri/excelize/v2"
)

// Workbook is the excel formatter's value: an .xlsx workbook, as Python
// TTP's excel formatter returns an openpyxl Workbook. returner="file" saves
// it (SaveAs). Its JSON form is {"sheets": [{"name": ..., "rows": [...]}]},
// the rows this output added to each sheet.
type Workbook struct {
	file   *excelize.File
	Sheets []WorkbookSheet
}

// WorkbookSheet is one sheet of a Workbook and the rows the output added
// to it, headers first unless they were added to an existing sheet.
type WorkbookSheet struct {
	Name string          `json:"name"`
	Rows [][]interface{} `json:"rows"`
}

// SaveAs writes the workbook to path, as openpyxl's Workbook.save does.
func (w *Workbook) SaveAs(path string) error {
	return w.file.SaveAs(path)
}

// MarshalJSON writes the sheets and their rows.
func (w *Workbook) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Sheets []WorkbookSheet `json:"sheets"`
	}{w.Sheets})
}

// String names the sheets; Python's str of an openpyxl Workbook is
// "<openpyxl.workbook.workbook.Workbook object at 0x...>".
func (w *Workbook) String() string {
	names := make([]string, len(w.Sheets))
	for i, s := range w.Sheets {
		names[i] = s.Name
	}
	return fmt.Sprintf("<Workbook sheets=%s>", PythonStr(toInterfaces(names)))
}

func toInterfaces(s []string) []interface{} {
	out := make([]interface{}, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// formatExcel is Python TTP's excel formatter
// (ttp/formatters/excel_formatter.py). The table setting (from the tag's
// body) lists the workbook's sheets; each is a dict whose path, headers,
// missing, key and strict settings make its rows as the table formatter
// does, and whose tab_name names the sheet (default "Sheet<index>",
// counting from 0). filename is required; ".xlsx" is added when it doesn't
// end with it. With a true update and an existing url/filename workbook,
// that workbook is loaded: rows for a sheet it has are added after its
// rows, without the headers, and other sheets are added to it.
//
// The workbook isn't written here: returner="file" saves it.
//
// As in TTP, a missing table or filename, a tab_name openpyxl rejects and
// a cell value that isn't a string, a number, a bool or None are errors
// (TTP exits on a missing table). A string is cut to 32767 characters, a
// string starting with "=" (other than "=" itself) is a formula, and a
// number is written as Python's "%.16g" writes it, as openpyxl does. A cell
// whose value is None or "" is left empty. Unlike openpyxl, which warns
// and writes a sheet Excel may refuse, a tab_name over 31 characters, or
// starting or ending with an apostrophe, is an error.
func formatExcel(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	table, ok := kwargs["table"]
	if !ok {
		return nil, fmt.Errorf("excel formatter: the output has no table setting")
	}
	tabs, ok := table.([]interface{})
	if !ok {
		return nil, fmt.Errorf("excel formatter: table must be a list of dicts, not %s", pyTypeName(table))
	}
	fn, ok := kwargs["filename"].(string)
	if !ok {
		return nil, fmt.Errorf("excel formatter: the output has no filename")
	}
	if !strings.HasSuffix(fn, ".xlsx") {
		fn += ".xlsx"
	}
	url := "./Output/"
	if u, ok := kwargs["url"].(string); ok {
		url = u
	}
	update := !pythonFalsy(kwargs["update"])

	type tab struct {
		name string
		rows [][]interface{}
	}
	var made []tab
	for i, t := range tabs {
		det, ok := t.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("excel formatter: table item %d must be a dict, not %s", i, pyTypeName(t))
		}
		name := fmt.Sprintf("Sheet%d", i)
		if n, ok := det["tab_name"]; ok {
			name = pythonLikeString(n, false)
		}
		pathStr := ""
		if p, ok := det["path"]; ok {
			s, isStr := p.(string)
			if !isStr {
				return nil, fmt.Errorf("excel formatter: tab %q: path must be a string, not %s", name, pyTypeName(p))
			}
			pathStr = s
		}
		// TTP splits the path even when it's empty, so a tab without a
		// path looks up the key "" (a KeyError with strict).
		path := strings.Split(pathStr, ".")
		for j := range path {
			path[j] = strings.TrimSpace(path[j])
		}
		var headers []string
		switch h := det["headers"].(type) {
		case nil:
		case string:
			for _, s := range strings.Split(h, ",") {
				headers = append(headers, strings.TrimSpace(s))
			}
		case []interface{}:
			for _, v := range h {
				headers = append(headers, pythonLikeString(v, false))
			}
		default:
			if !pythonFalsy(h) {
				return nil, fmt.Errorf("excel formatter: tab %q: headers must be a string or a list, not %s", name, pyTypeName(h))
			}
		}
		var missing interface{} = ""
		if m, ok := det["missing"]; ok {
			missing = m
		}
		key := ""
		if k, ok := det["key"]; ok && !pythonFalsy(k) {
			key = pythonLikeString(k, false)
		}
		strict := true
		if s, ok := det["strict"]; ok {
			strict = !pythonFalsy(s)
		}
		rows, err := buildTable(data, path, headers, missing, key, strict)
		if err != nil {
			return nil, fmt.Errorf("excel formatter: tab %q: %w", name, err)
		}
		made = append(made, tab{name, rows})
	}

	wb := &Workbook{}
	fresh := true
	existing := filepath.Join(url, fn)
	if update {
		if _, err := os.Stat(existing); err == nil {
			f, err := excelize.OpenFile(existing)
			if err != nil {
				return nil, fmt.Errorf("excel formatter: %w", err)
			}
			wb.file, fresh = f, false
		}
	}
	if wb.file == nil {
		wb.file = excelize.NewFile()
	}
	f := wb.file
	const defaultSheet = "Sheet1" // excelize's new file has it; openpyxl's write-only one has none
	for _, t := range made {
		start := 1
		rows := t.rows
		name := t.name
		// The placeholder sheet of a new excelize file isn't a sheet
		// openpyxl's workbook has.
		placeholder := fresh && len(wb.Sheets) == 0
		if update && !placeholder && hasSheet(f, name, false) {
			n, err := f.GetRows(name)
			if err != nil {
				return nil, fmt.Errorf("excel formatter: %w", err)
			}
			start = len(n) + 1
			rows = rows[1:]
		} else {
			if err := checkTitle(name); err != nil {
				return nil, fmt.Errorf("excel formatter: %w", err)
			}
			if placeholder {
				if err := f.SetSheetName(defaultSheet, name); err != nil {
					return nil, fmt.Errorf("excel formatter: %w", err)
				}
			} else {
				name = avoidDuplicateName(f.GetSheetList(), name)
				if _, err := f.NewSheet(name); err != nil {
					return nil, fmt.Errorf("excel formatter: %w", err)
				}
			}
		}
		for r, row := range rows {
			for c, v := range row {
				if err := setCell(f, name, c+1, start+r, v); err != nil {
					return nil, fmt.Errorf("excel formatter: sheet %q: %w", name, err)
				}
			}
		}
		wb.Sheets = append(wb.Sheets, WorkbookSheet{Name: name, Rows: rows})
	}
	if fresh && len(wb.Sheets) == 0 {
		// openpyxl adds a sheet named "Sheet" to a workbook with none.
		if err := f.SetSheetName(defaultSheet, "Sheet"); err != nil {
			return nil, fmt.Errorf("excel formatter: %w", err)
		}
	}
	return wb, nil
}

// hasSheet reports whether f has a sheet named name, as openpyxl's
// "name in wb" (exact) or its duplicate check (fold) tests it.
func hasSheet(f *excelize.File, name string, fold bool) bool {
	for _, s := range f.GetSheetList() {
		if s == name || fold && strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

// checkTitle rejects the sheet titles openpyxl rejects.
func checkTitle(name string) error {
	if i := strings.IndexAny(name, `\*?:/[]`); i >= 0 {
		return fmt.Errorf("invalid character %c found in sheet title %q", name[i], name)
	}
	return nil
}

// avoidDuplicateName is openpyxl's avoid_duplicate_name: a title already
// in names (compared without case) gets the next number after the highest
// one names give it.
func avoidDuplicateName(names []string, value string) string {
	match := false
	for _, n := range names {
		if strings.EqualFold(n, value) {
			match = true
			break
		}
	}
	if !match {
		return value
	}
	re := regexp.MustCompile(`(?i)(` + regexp.QuoteMeta(value) + `)(\d*),?`)
	highest := 0
	for _, m := range re.FindAllStringSubmatch(strings.Join(names, ","), -1) {
		if n, err := strconv.Atoi(m[2]); err == nil && n > highest {
			highest = n
		}
	}
	return value + strconv.Itoa(highest+1)
}

// illegalChars is openpyxl's ILLEGAL_CHARACTERS_RE.
var illegalChars = regexp.MustCompile("[\x00-\x08\x0b-\x0c\x0e-\x1f]")

// setCell writes v to the cell at column col, row row, as openpyxl's
// ws.append writes a value.
func setCell(f *excelize.File, sheet string, col, row int, v interface{}) error {
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return err
	}
	num := func(x float64) error {
		return f.SetCellDefault(sheet, cell, strconv.FormatFloat(x, 'g', 16, 64))
	}
	switch v := v.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		if utf8.RuneCountInString(v) > 32767 {
			v = string([]rune(v)[:32767])
		}
		if illegalChars.MatchString(v) {
			return fmt.Errorf("illegal character in %q (openpyxl IllegalCharacterError)", v)
		}
		if len(v) > 1 && v[0] == '=' {
			return f.SetCellFormula(sheet, cell, v[1:])
		}
		return f.SetCellStr(sheet, cell, v)
	case bool:
		return f.SetCellBool(sheet, cell, v)
	case int:
		return num(float64(v))
	case int64:
		return num(float64(v))
	case int32:
		return num(float64(v))
	case uint64:
		return num(float64(v))
	case float64:
		return num(v)
	case float32:
		return num(float64(v))
	case *big.Int:
		x, _ := new(big.Float).SetInt(v).Float64()
		return num(x)
	case json.Number:
		x, err := v.Float64()
		if err != nil {
			return fmt.Errorf("cannot convert %s to Excel", v)
		}
		return num(x)
	}
	return fmt.Errorf("cannot convert %s to Excel", pymethod.Str(v))
}
