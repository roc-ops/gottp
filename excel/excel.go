// Package excel adds Python TTP's excel formatter, format="excel", to
// gottp. It isn't built in, because it needs excelize and its dependencies,
// which every program using gottp would otherwise link; a program enables
// it by importing this package for its side effect:
//
//	import _ "github.com/roc-ops/gottp/excel"
//
// as Python TTP's excel formatter needs openpyxl installed. Without the
// import, a template with format="excel" fails to compile, with an error
// that says so.
//
// The formatter returns the workbook, which returner="file" saves.
package excel

import (
	"archive/zip"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/returners"
	"github.com/xuri/excelize/v2"
)

func init() {
	output.SetExcelFormatter(format)
}

// workbook is the excel formatter's value (an output.Workbook): an .xlsx
// workbook, as Python TTP's excel formatter returns an openpyxl Workbook.
// returner="file" saves it. Its JSON form is
// {"sheets": [{"name": ..., "rows": [...]}]}, the rows this output added to
// each sheet.
type workbook struct {
	file   *excelize.File
	Sheets []workbookSheet
}

// workbookSheet is one sheet of a workbook and the rows the output added
// to it, headers first unless they were added to an existing sheet.
type workbookSheet struct {
	Name string          `json:"name"`
	Rows [][]interface{} `json:"rows"`
}

// SaveXLSX writes the workbook to path, as openpyxl's Workbook.save does.
func (w *workbook) SaveXLSX(path string) error {
	return w.file.SaveAs(path)
}

// MarshalJSON writes the sheets and their rows.
func (w *workbook) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Sheets []workbookSheet `json:"sheets"`
	}{w.Sheets})
}

// String names the sheets; Python's str of an openpyxl Workbook is
// "<openpyxl.workbook.workbook.Workbook object at 0x...>".
func (w *workbook) String() string {
	names := make([]interface{}, len(w.Sheets))
	for i, s := range w.Sheets {
		names[i] = s.Name
	}
	return fmt.Sprintf("<Workbook sheets=%s>", output.PythonStr(names))
}

// format is Python TTP's excel formatter
// (ttp/formatters/excel_formatter.py). The table setting (from the tag's
// body) lists the workbook's sheets; each is a dict whose path, headers,
// missing, key and strict settings make its rows as the table formatter
// does, and whose tab_name names the sheet (default "Sheet<index>",
// counting from 0; a tab_name openpyxl takes as false, such as "", names
// it "Sheet", openpyxl's default). filename is required; ".xlsx" is added
// when it doesn't end with it. With a true update and an existing
// workbook at url joined with filename (os.path.join: an absolute filename
// is used as it is), that workbook is loaded: rows for a sheet it has are
// added after its rows, without the headers, and other sheets are added to
// it. A sheet's rows are counted as openpyxl counts them: up to the last
// row with a cell, even an empty one.
//
// The workbook isn't written here: returner="file" saves it.
//
// As in TTP, a missing table or filename, a tab_name that isn't a string
// (openpyxl's TypeError) or that openpyxl rejects, and a cell value that
// isn't a string, a number, a bool or None are errors (TTP exits on a
// missing table). A string is cut to 32767 characters, a string starting
// with "=" (other than "=" itself) is a formula, and a number is written as
// Python's "%.16g" writes it, as openpyxl does. A None cell is left out and
// a "" cell is an empty cell, as openpyxl writes them; a row of None cells
// is an empty row. Unlike openpyxl, which warns and writes a sheet Excel
// may refuse, a tab_name over 31 characters, or starting or ending with an
// apostrophe, is an error.
//
// One difference remains: openpyxl, saving a workbook it loaded, drops the
// empty cells it read, so a loaded sheet whose last rows have only empty
// cells, and that this output adds no rows to, counts fewer rows the next
// time it's updated. gottp keeps those cells.
func format(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	table, ok := kwargs["table"]
	if !ok {
		return nil, fmt.Errorf("excel formatter: the output has no table setting")
	}
	tabs, ok := table.([]interface{})
	if !ok {
		return nil, fmt.Errorf("excel formatter: table must be a list of dicts, not %s", output.PyTypeName(table))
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
	update := !output.PythonFalsy(kwargs["update"])

	type tab struct {
		name string
		rows [][]interface{}
	}
	var made []tab
	for i, t := range tabs {
		det, ok := t.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("excel formatter: table item %d must be a dict, not %s", i, output.PyTypeName(t))
		}
		name := fmt.Sprintf("Sheet%d", i)
		if n, ok := det["tab_name"]; ok {
			s, isStr := n.(string)
			switch {
			case output.PythonFalsy(n):
				// openpyxl's title or "Sheet"; TTP's tab_name in wb
				// is false for it.
				name = ""
			case !isStr:
				return nil, fmt.Errorf("excel formatter: table item %d: tab_name must be a string (openpyxl raises TypeError: expected string or bytes-like object, got '%s')", i, output.PyTypeName(n))
			default:
				name = s
			}
		}
		pathStr := ""
		if p, ok := det["path"]; ok {
			s, isStr := p.(string)
			if !isStr {
				return nil, fmt.Errorf("excel formatter: tab %q: path must be a string, not %s", name, output.PyTypeName(p))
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
				headers = append(headers, output.PythonStr(v))
			}
		default:
			if !output.PythonFalsy(h) {
				return nil, fmt.Errorf("excel formatter: tab %q: headers must be a string or a list, not %s", name, output.PyTypeName(h))
			}
		}
		var missing interface{} = ""
		if m, ok := det["missing"]; ok {
			missing = m
		}
		key := ""
		if k, ok := det["key"]; ok && !output.PythonFalsy(k) {
			key = output.PythonStr(k)
		}
		strict := true
		if s, ok := det["strict"]; ok {
			strict = !output.PythonFalsy(s)
		}
		rows, err := output.BuildTable(data, path, headers, missing, key, strict, output.KeyOrderOf(kwargs))
		if err != nil {
			return nil, fmt.Errorf("excel formatter: tab %q: %w", name, err)
		}
		made = append(made, tab{name, rows})
	}

	wb := &workbook{}
	fresh := true
	// next is each sheet's next row, as openpyxl's ws.append counts: for a
	// loaded sheet, after its last row with a cell, then one per row
	// appended.
	next := map[string]int{}
	existing := returners.PathJoin(url, fn)
	if update {
		if _, err := os.Stat(existing); err == nil {
			f, err := excelize.OpenFile(existing)
			if err != nil {
				return nil, fmt.Errorf("excel formatter: %w", err)
			}
			// A workbook whose parts lastCellRows can't find (an unusual
			// layout openpyxl and excelize still open) falls back to
			// excelize's row count for each sheet, below.
			counts, _ := lastCellRows(existing)
			for name, n := range counts {
				next[name] = n + 1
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
		rows := t.rows
		name := t.name
		// The placeholder sheet of a new excelize file isn't a sheet
		// openpyxl's workbook has.
		placeholder := fresh && len(wb.Sheets) == 0
		if update && name != "" && !placeholder && hasSheet(f, name, false) {
			if len(rows) > 0 {
				rows = rows[1:]
			}
			if _, ok := next[name]; !ok {
				// A sheet lastCellRows didn't find.
				n, err := f.GetRows(name)
				if err != nil {
					return nil, fmt.Errorf("excel formatter: %w", err)
				}
				next[name] = len(n) + 1
			}
		} else {
			if name == "" {
				name = "Sheet" // openpyxl's default title
			}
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
			next[name] = 1
		}
		start := max(next[name], 1)
		for r, row := range rows {
			written := false
			for c, v := range row {
				ok, err := setCell(f, name, c+1, start+r, v)
				if err != nil {
					return nil, fmt.Errorf("excel formatter: sheet %q: %w", name, err)
				}
				written = written || ok
			}
			if !written {
				// openpyxl writes the row element of a row with no
				// cells too.
				if err := f.SetRowVisible(name, start+r, true); err != nil {
					return nil, fmt.Errorf("excel formatter: sheet %q: %w", name, err)
				}
			}
		}
		next[name] = start + len(rows)
		wb.Sheets = append(wb.Sheets, workbookSheet{Name: name, Rows: rows})
	}
	if fresh && len(wb.Sheets) == 0 {
		// openpyxl adds a sheet named "Sheet" to a workbook with none.
		if err := f.SetSheetName(defaultSheet, "Sheet"); err != nil {
			return nil, fmt.Errorf("excel formatter: %w", err)
		}
	}
	return wb, nil
}

// lastCellRows reads the .xlsx file at name and returns, for each sheet,
// the number of its last row that has a cell (a <c> element, even an empty
// one), or 0 when it has none: openpyxl's ws.max_row of a loaded sheet,
// where its ws.append continues. excelize's GetRows leaves out trailing
// rows whose cells are all empty, so it can't count them.
func lastCellRows(name string) (map[string]int, error) {
	z, err := zip.OpenReader(name)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	parts := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		parts[f.Name] = f
	}
	var wbXML struct {
		Sheets []struct {
			Name string     `xml:"name,attr"`
			Attr []xml.Attr `xml:",any,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := decodePart(parts, "xl/workbook.xml", &wbXML); err != nil {
		return nil, err
	}
	if err := decodePart(parts, "xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, err
	}
	targets := make(map[string]string, len(rels.Rels))
	for _, r := range rels.Rels {
		t := r.Target
		if strings.HasPrefix(t, "/") {
			t = strings.TrimPrefix(t, "/")
		} else {
			t = path.Join("xl", t)
		}
		targets[r.ID] = t
	}
	out := make(map[string]int, len(wbXML.Sheets))
	for _, s := range wbXML.Sheets {
		var id string
		for _, a := range s.Attr {
			if a.Name.Local == "id" && a.Name.Space != "" {
				id = a.Value
			}
		}
		part, ok := parts[targets[id]]
		if !ok {
			continue
		}
		n, err := lastCellRow(part)
		if err != nil {
			return nil, fmt.Errorf("sheet %q: %w", s.Name, err)
		}
		out[s.Name] = n
	}
	return out, nil
}

func decodePart(parts map[string]*zip.File, name string, v interface{}) error {
	f, ok := parts[name]
	if !ok {
		return fmt.Errorf("no %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	return xml.NewDecoder(r).Decode(v)
}

// lastCellRow is lastCellRows for one sheet's XML, numbering rows as
// openpyxl's reader does: a row's r attribute, or the row after the one
// before; a cell's own r attribute names its row.
func lastCellRow(part *zip.File) (int, error) {
	r, err := part.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	d := xml.NewDecoder(r)
	row, last := 0, 0
	inRow := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return last, nil
		}
		if err != nil {
			return 0, err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			switch {
			case e.Name.Local == "row":
				inRow = true
				row++
				if v := attr(e, "r"); v != "" {
					n, err := strconv.ParseFloat(v, 64)
					if err != nil {
						return 0, fmt.Errorf("row number %q", v)
					}
					row = int(n)
				}
			case inRow && e.Name.Local == "c":
				n := row
				if ref := attr(e, "r"); ref != "" {
					if _, rn, err := excelize.CellNameToCoordinates(ref); err == nil {
						n = rn
					}
				}
				last = max(last, n)
				if err := d.Skip(); err != nil {
					return 0, err
				}
			}
		case xml.EndElement:
			if e.Name.Local == "row" {
				inRow = false
			}
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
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
// ws.append writes a value, and reports whether it wrote a cell: None is
// left out, and "" is an empty cell.
func setCell(f *excelize.File, sheet string, col, row int, v interface{}) (bool, error) {
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return false, err
	}
	num := func(x float64) (bool, error) {
		return true, f.SetCellDefault(sheet, cell, strconv.FormatFloat(x, 'g', 16, 64))
	}
	switch v := v.(type) {
	case nil:
		return false, nil
	case string:
		if v == "" {
			return true, f.SetCellDefault(sheet, cell, "")
		}
		if utf8.RuneCountInString(v) > 32767 {
			v = string([]rune(v)[:32767])
		}
		if illegalChars.MatchString(v) {
			return false, fmt.Errorf("illegal character in %q (openpyxl IllegalCharacterError)", v)
		}
		if len(v) > 1 && v[0] == '=' {
			return true, f.SetCellFormula(sheet, cell, v[1:])
		}
		return true, f.SetCellStr(sheet, cell, v)
	case bool:
		return true, f.SetCellBool(sheet, cell, v)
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
			return false, fmt.Errorf("cannot convert %s to Excel", v)
		}
		return num(x)
	}
	return false, fmt.Errorf("cannot convert %s to Excel", pymethod.Str(v))
}
