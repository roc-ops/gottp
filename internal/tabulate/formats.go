package tabulate

import (
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/pymethod"
)

// A table is drawn as tabulate's TableFormat describes it:
//
//	--- lineabove ---------
//	    headerrow
//	--- linebelowheader ---
//	    datarow
//	--- linebetweenrows ---
//	... (more datarows) ...
//	--- linebelow ---------
//
// A line is nil (not drawn), a lineFmt or a lineFunc; a row is a dataRow
// or a rowFunc.

type lineFmt struct{ begin, hline, sep, end string }

type lineFunc func(colwidths []int, colaligns []string) (string, error)

type dataRow struct{ begin, sep, end string }

type rowFunc func(cells []string, colwidths []int, colaligns []string) (string, error)

type tableFormat struct {
	lineabove, linebelowheader, linebetweenrows, linebelow interface{}
	headerrow, datarow                                     interface{}
	padding                                                int
	withHeaderHide                                         []string
}

func ln(begin, hline, sep, end string) *lineFmt { return &lineFmt{begin, hline, sep, end} }
func dr(begin, sep, end string) dataRow         { return dataRow{begin, sep, end} }

func gridFormat(above, belowHeader, between, below *lineFmt, row dataRow) tableFormat {
	tf := tableFormat{lineabove: above, linebelowheader: belowHeader, linebelow: below, headerrow: row, datarow: row, padding: 1}
	if between != nil {
		tf.linebetweenrows = between
	}
	return tf
}

var tableFormats = map[string]tableFormat{
	"simple": {
		lineabove: ln("", "-", "  ", ""), linebelowheader: ln("", "-", "  ", ""), linebelow: ln("", "-", "  ", ""),
		headerrow: dr("", "  ", ""), datarow: dr("", "  ", ""), padding: 0, withHeaderHide: []string{"lineabove", "linebelow"},
	},
	"plain":           {headerrow: dr("", "  ", ""), datarow: dr("", "  ", "")},
	"grid":            gridFormat(ln("+", "-", "+", "+"), ln("+", "=", "+", "+"), ln("+", "-", "+", "+"), ln("+", "-", "+", "+"), dr("|", "|", "|")),
	"simple_grid":     gridFormat(ln("┌", "─", "┬", "┐"), ln("├", "─", "┼", "┤"), ln("├", "─", "┼", "┤"), ln("└", "─", "┴", "┘"), dr("│", "│", "│")),
	"rounded_grid":    gridFormat(ln("╭", "─", "┬", "╮"), ln("├", "─", "┼", "┤"), ln("├", "─", "┼", "┤"), ln("╰", "─", "┴", "╯"), dr("│", "│", "│")),
	"heavy_grid":      gridFormat(ln("┏", "━", "┳", "┓"), ln("┣", "━", "╋", "┫"), ln("┣", "━", "╋", "┫"), ln("┗", "━", "┻", "┛"), dr("┃", "┃", "┃")),
	"mixed_grid":      gridFormat(ln("┍", "━", "┯", "┑"), ln("┝", "━", "┿", "┥"), ln("├", "─", "┼", "┤"), ln("┕", "━", "┷", "┙"), dr("│", "│", "│")),
	"double_grid":     gridFormat(ln("╔", "═", "╦", "╗"), ln("╠", "═", "╬", "╣"), ln("╠", "═", "╬", "╣"), ln("╚", "═", "╩", "╝"), dr("║", "║", "║")),
	"fancy_grid":      gridFormat(ln("╒", "═", "╤", "╕"), ln("╞", "═", "╪", "╡"), ln("├", "─", "┼", "┤"), ln("╘", "═", "╧", "╛"), dr("│", "│", "│")),
	"outline":         gridFormat(ln("+", "-", "+", "+"), ln("+", "=", "+", "+"), nil, ln("+", "-", "+", "+"), dr("|", "|", "|")),
	"simple_outline":  gridFormat(ln("┌", "─", "┬", "┐"), ln("├", "─", "┼", "┤"), nil, ln("└", "─", "┴", "┘"), dr("│", "│", "│")),
	"rounded_outline": gridFormat(ln("╭", "─", "┬", "╮"), ln("├", "─", "┼", "┤"), nil, ln("╰", "─", "┴", "╯"), dr("│", "│", "│")),
	"heavy_outline":   gridFormat(ln("┏", "━", "┳", "┓"), ln("┣", "━", "╋", "┫"), nil, ln("┗", "━", "┻", "┛"), dr("┃", "┃", "┃")),
	"mixed_outline":   gridFormat(ln("┍", "━", "┯", "┑"), ln("┝", "━", "┿", "┥"), nil, ln("┕", "━", "┷", "┙"), dr("│", "│", "│")),
	"double_outline":  gridFormat(ln("╔", "═", "╦", "╗"), ln("╠", "═", "╬", "╣"), nil, ln("╚", "═", "╩", "╝"), dr("║", "║", "║")),
	"fancy_outline":   gridFormat(ln("╒", "═", "╤", "╕"), ln("╞", "═", "╪", "╡"), nil, ln("╘", "═", "╧", "╛"), dr("│", "│", "│")),
	"github": {
		lineabove: ln("|", "-", "|", "|"), linebelowheader: ln("|", "-", "|", "|"),
		headerrow: dr("|", "|", "|"), datarow: dr("|", "|", "|"), padding: 1, withHeaderHide: []string{"lineabove"},
	},
	"pipe": {
		lineabove: lineFunc(pipeLineWithColons), linebelowheader: lineFunc(pipeLineWithColons),
		headerrow: dr("|", "|", "|"), datarow: dr("|", "|", "|"), padding: 1, withHeaderHide: []string{"lineabove"},
	},
	"orgtbl": {linebelowheader: ln("|", "-", "+", "|"), headerrow: dr("|", "|", "|"), datarow: dr("|", "|", "|"), padding: 1},
	"jira":   {headerrow: dr("||", "||", "||"), datarow: dr("|", "|", "|"), padding: 1},
	"presto": {linebelowheader: ln("", "-", "+", ""), headerrow: dr("", "|", ""), datarow: dr("", "|", ""), padding: 1},
	"pretty": gridFormat(ln("+", "-", "+", "+"), ln("+", "-", "+", "+"), nil, ln("+", "-", "+", "+"), dr("|", "|", "|")),
	"psql":   gridFormat(ln("+", "-", "+", "+"), ln("|", "-", "+", "|"), nil, ln("+", "-", "+", "+"), dr("|", "|", "|")),
	"rst": {
		lineabove: ln("", "=", "  ", ""), linebelowheader: ln("", "=", "  ", ""), linebelow: ln("", "=", "  ", ""),
		headerrow: dr("", "  ", ""), datarow: dr("", "  ", ""),
	},
	"mediawiki": {
		lineabove:       ln(`{| class="wikitable" style="text-align: left;"`, "", "", "\n|+ <!-- caption -->\n|-"),
		linebelowheader: ln("|-", "", "", ""), linebetweenrows: ln("|-", "", "", ""), linebelow: ln("|}", "", "", ""),
		headerrow: rowFunc(mediawikiRow("!")), datarow: rowFunc(mediawikiRow("|")),
	},
	"moinmoin": {headerrow: rowFunc(moinRow("||", "'''")), datarow: rowFunc(moinRow("||", "")), padding: 1},
	"youtrack": {headerrow: dr("|| ", " || ", " || "), datarow: dr("| ", " | ", " |"), padding: 1},
	"html": {
		lineabove: lineFunc(htmlBeginTableWithoutHeader), linebelow: ln("</tbody>\n</table>", "", "", ""),
		headerrow: rowFunc(htmlRow("th", false)), datarow: rowFunc(htmlRow("td", false)), withHeaderHide: []string{"lineabove"},
	},
	"unsafehtml": {
		lineabove: lineFunc(htmlBeginTableWithoutHeader), linebelow: ln("</tbody>\n</table>", "", "", ""),
		headerrow: rowFunc(htmlRow("th", true)), datarow: rowFunc(htmlRow("td", true)), withHeaderHide: []string{"lineabove"},
	},
	"latex": {
		lineabove: lineFunc(latexBeginTabular(false, false)), linebelowheader: ln("\\hline", "", "", ""),
		linebelow: ln("\\hline\n\\end{tabular}", "", "", ""),
		headerrow: rowFunc(latexRow(true)), datarow: rowFunc(latexRow(true)), padding: 1,
	},
	"latex_raw": {
		lineabove: lineFunc(latexBeginTabular(false, false)), linebelowheader: ln("\\hline", "", "", ""),
		linebelow: ln("\\hline\n\\end{tabular}", "", "", ""),
		headerrow: rowFunc(latexRow(false)), datarow: rowFunc(latexRow(false)), padding: 1,
	},
	"latex_booktabs": {
		lineabove: lineFunc(latexBeginTabular(true, false)), linebelowheader: ln("\\midrule", "", "", ""),
		linebelow: ln("\\bottomrule\n\\end{tabular}", "", "", ""),
		headerrow: rowFunc(latexRow(true)), datarow: rowFunc(latexRow(true)), padding: 1,
	},
	"latex_longtable": {
		lineabove: lineFunc(latexBeginTabular(false, true)), linebelowheader: ln("\\hline\n\\endhead", "", "", ""),
		linebelow: ln("\\hline\n\\end{longtable}", "", "", ""),
		headerrow: rowFunc(latexRow(true)), datarow: rowFunc(latexRow(true)), padding: 1,
	},
	"tsv":     {headerrow: dr("", "\t", ""), datarow: dr("", "\t", "")},
	"textile": {headerrow: dr("|_. ", "|_.", "|"), datarow: rowFunc(textileRow), padding: 1},
	"asciidoc": {
		lineabove: lineFunc(asciidocAbove), linebelow: ln("|====", "", "", ""),
		headerrow: rowFunc(asciidocRow(true)), datarow: rowFunc(asciidocRow(false)), padding: 1,
		withHeaderHide: []string{"lineabove"},
	},
}

// multilineFormats are the formats that draw a cell with line breaks over
// several lines.
var multilineFormats = map[string]bool{
	"plain": true, "simple": true, "grid": true, "simple_grid": true, "rounded_grid": true,
	"heavy_grid": true, "mixed_grid": true, "double_grid": true, "fancy_grid": true,
	"pipe": true, "orgtbl": true, "jira": true, "presto": true, "pretty": true, "psql": true, "rst": true,
}

func dashes(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("-", n)
}

func pipeLineWithColons(colwidths []int, colaligns []string) (string, error) {
	if len(colaligns) == 0 {
		colaligns = make([]string, len(colwidths))
	}
	n := min(len(colwidths), len(colaligns))
	segs := make([]string, n)
	for i := 0; i < n; i++ {
		w := colwidths[i]
		switch colaligns[i] {
		case "right", "decimal":
			segs[i] = dashes(w-1) + ":"
		case "center":
			segs[i] = ":" + dashes(w-2) + ":"
		case "left":
			segs[i] = ":" + dashes(w-1)
		default:
			segs[i] = dashes(w)
		}
	}
	return "|" + strings.Join(segs, "|") + "|", nil
}

func mediawikiRow(separator string) rowFunc {
	alignment := map[string]string{"left": "", "right": `align="right"| `, "center": `align="center"| `, "decimal": `align="right"| `}
	return func(cells []string, _ []int, colaligns []string) (string, error) {
		n := min(len(cells), len(colaligns))
		vals := make([]string, n)
		for i := 0; i < n; i++ {
			vals[i] = " " + alignment[colaligns[i]] + cells[i] + " "
		}
		return rstrip(separator + strings.Join(vals, separator+separator)), nil
	}
}

func moinRow(celltag, header string) rowFunc {
	alignment := map[string]string{"left": "", "right": `<style="text-align: right;">`, "center": `<style="text-align: center;">`, "decimal": `<style="text-align: right;">`}
	return func(cells []string, _ []int, colaligns []string) (string, error) {
		var b strings.Builder
		for i := 0; i < min(len(cells), len(colaligns)); i++ {
			fmt.Fprintf(&b, "%s%s %s ", celltag, alignment[colaligns[i]], header+cells[i]+header)
		}
		return b.String() + "||", nil
	}
}

func textileRow(cells []string, _ []int, colaligns []string) (string, error) {
	if len(cells) == 0 {
		return "", fmt.Errorf("IndexError: list index out of range")
	}
	cells = append([]string(nil), cells...)
	cells[0] += " "
	alignment := map[string]string{"left": "<.", "right": ">.", "center": "=.", "decimal": ">."}
	n := min(len(cells), len(colaligns))
	vals := make([]string, n)
	for i := 0; i < n; i++ {
		vals[i] = alignment[colaligns[i]] + cells[i]
	}
	return "|" + strings.Join(vals, "|") + "|", nil
}

func htmlBeginTableWithoutHeader([]int, []string) (string, error) {
	return "<table>\n<tbody>", nil
}

// htmlEscape is Python's html.escape(s) (quote=True).
var htmlEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

func htmlRow(celltag string, unsafe bool) rowFunc {
	alignment := map[string]string{"left": "", "right": ` style="text-align: right;"`, "center": ` style="text-align: center;"`, "decimal": ` style="text-align: right;"`}
	return func(cells []string, _ []int, colaligns []string) (string, error) {
		var b strings.Builder
		for i := 0; i < min(len(cells), len(colaligns)); i++ {
			c := cells[i]
			if !unsafe {
				c = htmlEscape.Replace(c)
			}
			fmt.Fprintf(&b, "<%s%s>%s</%s>", celltag, alignment[colaligns[i]], c, celltag)
		}
		row := "<tr>" + rstrip(b.String()) + "</tr>"
		if celltag == "th" {
			row = "<table>\n<thead>\n" + row + "\n</thead>\n<tbody>"
		}
		return row, nil
	}
}

func latexBeginTabular(booktabs, longtable bool) lineFunc {
	alignment := map[string]string{"left": "l", "right": "r", "center": "c", "decimal": "r"}
	return func(_ []int, colaligns []string) (string, error) {
		var cols strings.Builder
		for _, a := range colaligns {
			if s, ok := alignment[a]; ok {
				cols.WriteString(s)
			} else {
				cols.WriteString("l")
			}
		}
		begin := "\\begin{tabular}{"
		if longtable {
			begin = "\\begin{longtable}{"
		}
		rule := "\\hline"
		if booktabs {
			rule = "\\toprule"
		}
		return begin + cols.String() + "}\n" + rule, nil
	}
}

var latexEscape = strings.NewReplacer(
	"&", `\&`, "%", `\%`, "$", `\$`, "#", `\#`, "_", `\_`, "^", `\^{}`, "{", `\{`, "}", `\}`,
	"~", `\textasciitilde{}`, `\`, `\textbackslash{}`, "<", `\ensuremath{<}`, ">", `\ensuremath{>}`,
)

func latexRow(escape bool) rowFunc {
	return func(cells []string, _ []int, _ []string) (string, error) {
		vals := cells
		if escape {
			vals = make([]string, len(cells))
			for i, c := range cells {
				vals[i] = latexEscape.Replace(c)
			}
		}
		return buildSimpleRow(vals, dr("", "&", `\\`)), nil
	}
}

func asciidocHeaderLine(isHeader bool, colwidths []int, colaligns []string) (string, error) {
	alignment := map[string]string{"left": "<", "right": ">", "center": "^", "decimal": ">"}
	specs := make([]string, 0, len(colaligns))
	aligns := make([]string, len(colaligns))
	for i, a := range colaligns {
		s, ok := alignment[a]
		if !ok {
			return "", fmt.Errorf("KeyError: %s", pyRepr(a))
		}
		aligns[i] = s
	}
	for i := 0; i < min(len(colwidths), len(aligns)); i++ {
		specs = append(specs, fmt.Sprintf("%d%s", colwidths[i], aligns[i]))
	}
	header := []string{`cols="` + strings.Join(specs, ",") + `"`}
	if isHeader {
		header = append(header, `options="header"`)
	}
	return "[" + strings.Join(header, ",") + "]\n|====", nil
}

func asciidocAbove(colwidths []int, colaligns []string) (string, error) {
	return asciidocHeaderLine(false, colwidths, colaligns)
}

func asciidocRow(isHeader bool) rowFunc {
	return func(cells []string, colwidths []int, colaligns []string) (string, error) {
		line := "|" + strings.Join(cells, "|")
		if isHeader {
			h, err := asciidocHeaderLine(true, colwidths, colaligns)
			if err != nil {
				return "", err
			}
			return h + "\n" + line, nil
		}
		return line, nil
	}
}

func rstrip(s string) string { return strings.TrimRightFunc(s, pymethod.IsSpace) }

func buildSimpleRow(cells []string, f dataRow) string {
	return rstrip(f.begin + strings.Join(cells, f.sep) + f.end)
}

func buildRow(cells []string, colwidths []int, colaligns []string, f interface{}) (string, error) {
	switch r := f.(type) {
	case rowFunc:
		return r(cells, colwidths, colaligns)
	case dataRow:
		return buildSimpleRow(cells, r), nil
	}
	return "", nil
}

func buildLine(colwidths []int, colaligns []string, f interface{}) (string, error) {
	switch l := f.(type) {
	case lineFunc:
		return l(colwidths, colaligns)
	case *lineFmt:
		cells := make([]string, len(colwidths))
		for i, w := range colwidths {
			cells[i] = strings.Repeat(l.hline, max(w, 0))
		}
		return buildSimpleRow(cells, dataRow{l.begin, l.sep, l.end}), nil
	}
	return "", nil
}

func padRow(cells []string, pad int) []string {
	if len(cells) == 0 {
		return cells
	}
	p := strings.Repeat(" ", pad)
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = p + c + p
	}
	return out
}

// tableWriter collects a table's lines.
type tableWriter struct {
	lines     []string
	multiline bool
	pad       int
}

func (t *tableWriter) line(colwidths []int, colaligns []string, f interface{}) error {
	s, err := buildLine(colwidths, colaligns, f)
	if err != nil {
		return err
	}
	t.lines = append(t.lines, s)
	return nil
}

// row appends a row: its cells are padded already, unless the table is
// multiline (_append_multiline_row pads each line).
func (t *tableWriter) row(cells []string, paddedWidths []int, colaligns []string, f interface{}, rowalign string) error {
	if !t.multiline {
		s, err := buildRow(cells, paddedWidths, colaligns, f)
		if err != nil {
			return err
		}
		t.lines = append(t.lines, s)
		return nil
	}
	colwidths := make([]int, len(paddedWidths))
	for i, w := range paddedWidths {
		colwidths[i] = w - 2*t.pad
	}
	cellsLines := make([][]string, len(cells))
	nlines := 0
	for i, c := range cells {
		cellsLines[i] = splitlines(c)
		nlines = max(nlines, len(cellsLines[i]))
	}
	n := min(len(cellsLines), len(colwidths))
	cellsLines = cellsLines[:n]
	for i := range cellsLines {
		blank := strings.Repeat(" ", max(colwidths[i], 0))
		delta := nlines - len(cellsLines[i])
		var top, bottom int
		switch rowalign {
		case "bottom":
			top = delta
		case "center":
			top = delta / 2
			bottom = delta - top
		default:
			bottom = delta
		}
		col := make([]string, 0, nlines)
		for j := 0; j < top; j++ {
			col = append(col, blank)
		}
		col = append(col, cellsLines[i]...)
		for j := 0; j < bottom; j++ {
			col = append(col, blank)
		}
		cellsLines[i] = col
	}
	for l := 0; l < nlines; l++ {
		lineCells := make([]string, len(cellsLines))
		for i, cl := range cellsLines {
			lineCells[i] = cl[l]
		}
		s, err := buildRow(padRow(lineCells, t.pad), colwidths, colaligns, f)
		if err != nil {
			return err
		}
		t.lines = append(t.lines, s)
	}
	return nil
}

// formatTable is tabulate's _format_table.
func formatTable(f tableFormat, headers []string, rows [][]string, colwidths []int, colaligns []string, multiline bool, rowaligns []string) (string, error) {
	hidden := map[string]bool{}
	if len(headers) > 0 {
		for _, h := range f.withHeaderHide {
			hidden[h] = true
		}
	}
	pad := f.padding
	paddedWidths := make([]int, len(colwidths))
	for i, w := range colwidths {
		paddedWidths[i] = w + 2*pad
	}
	t := &tableWriter{multiline: multiline, pad: pad}
	padded := func(cells []string) []string {
		if multiline {
			return cells
		}
		return padRow(cells, pad)
	}
	paddedHeaders := padded(headers)
	paddedRows := make([][]string, len(rows))
	for i, r := range rows {
		paddedRows[i] = padded(r)
	}

	if f.lineabove != nil && !hidden["lineabove"] {
		if err := t.line(paddedWidths, colaligns, f.lineabove); err != nil {
			return "", err
		}
	}
	if len(paddedHeaders) > 0 {
		if err := t.row(paddedHeaders, paddedWidths, colaligns, f.headerrow, ""); err != nil {
			return "", err
		}
		if f.linebelowheader != nil && !hidden["linebelowheader"] {
			if err := t.line(paddedWidths, colaligns, f.linebelowheader); err != nil {
				return "", err
			}
		}
	}
	if len(paddedRows) > 0 && f.linebetweenrows != nil && !hidden["linebetweenrows"] {
		for i := 0; i < min(len(paddedRows)-1, len(rowaligns)); i++ {
			if err := t.row(paddedRows[i], paddedWidths, colaligns, f.datarow, rowaligns[i]); err != nil {
				return "", err
			}
			if err := t.line(paddedWidths, colaligns, f.linebetweenrows); err != nil {
				return "", err
			}
		}
		last := ""
		if len(rowaligns) > 0 {
			last = rowaligns[len(rowaligns)-1]
		}
		if err := t.row(paddedRows[len(paddedRows)-1], paddedWidths, colaligns, f.datarow, last); err != nil {
			return "", err
		}
	} else {
		for _, r := range paddedRows {
			if err := t.row(r, paddedWidths, colaligns, f.datarow, ""); err != nil {
				return "", err
			}
		}
	}
	if f.linebelow != nil && !hidden["linebelow"] {
		if err := t.line(paddedWidths, colaligns, f.linebelow); err != nil {
			return "", err
		}
	}
	if len(headers) > 0 || len(rows) > 0 {
		return strings.Join(t.lines, "\n"), nil
	}
	return "", nil
}
