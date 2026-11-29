package formatters

import (
	"fmt"

	"github.com/roc-ops/gottp/internal/tabulate"
)

// TabulateFormatter formats results as a text table, as python-tabulate's
// default "simple" format draws it (package tabulate).
type TabulateFormatter struct{}

// NewTabulateFormatter creates a new tabulate formatter
func NewTabulateFormatter() *TabulateFormatter {
	return &TabulateFormatter{}
}

// Format formats data as a text table
func (f *TabulateFormatter) Format(data interface{}, options *TableOptions) ([]byte, error) {
	result, err := f.FormatString(data, options)
	if err != nil {
		return nil, err
	}
	return []byte(result), nil
}

// FormatString formats data as a text table string: the table formatter's
// first row is the headers.
func (f *TabulateFormatter) FormatString(data interface{}, options *TableOptions) (string, error) {
	if options == nil {
		options = &TableOptions{}
	}
	tableFormatter := &TableFormatter{}
	table, err := tableFormatter.Format(data, options)
	if err != nil {
		return "", fmt.Errorf("failed to create table structure: %w", err)
	}
	if len(table) == 0 {
		return "", nil
	}
	rows := make([][]interface{}, len(table)-1)
	for i, row := range table[1:] {
		rows[i] = make([]interface{}, len(row))
		for j, cell := range row {
			rows[i][j] = cell
		}
	}
	return tabulate.Tabulate(rows, table[0], tabulate.NewOptions())
}
