package output

import "errors"

// The excel formatter (format="excel") isn't built in: it needs excelize
// and its dependencies, which every program using gottp would otherwise
// link. Package github.com/roc-ops/gottp/excel holds it and registers it
// with SetExcelFormatter when a program imports it:
//
//	import _ "github.com/roc-ops/gottp/excel"
//
// as Python TTP's excel formatter needs openpyxl installed.

// excelFormatter is the registered excel formatter; nil until package
// github.com/roc-ops/gottp/excel is imported. It is set in that package's
// init, before any template compiles, and only read afterwards.
var excelFormatter Function

// ErrExcelNotEnabled is the error a template with format="excel" fails to
// compile with when the excel formatter isn't registered.
var ErrExcelNotEnabled = errors.New(`format="excel" needs the excel formatter, which gottp doesn't build in: ` +
	`add import _ "github.com/roc-ops/gottp/excel" to the program ` +
	`(as Python TTP's excel formatter needs openpyxl installed)`)

// SetExcelFormatter registers the excel formatter. Only package
// github.com/roc-ops/gottp/excel calls it, from its init.
func SetExcelFormatter(fn Function) {
	excelFormatter = fn
}

// ExcelEnabled reports whether the excel formatter is registered.
func ExcelEnabled() bool {
	return excelFormatter != nil
}

// formatExcel runs the registered excel formatter. The compiler rejects
// format="excel" without one, so the error is a safeguard.
func formatExcel(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if excelFormatter == nil {
		return nil, ErrExcelNotEnabled
	}
	return excelFormatter(data, args, kwargs)
}

// Workbook is the excel formatter's value, an .xlsx workbook, as Python
// TTP's excel formatter returns an openpyxl Workbook: returner="file"
// saves it with SaveXLSX, and its String is Python's str of it.
type Workbook interface {
	SaveXLSX(path string) error
	String() string
}
