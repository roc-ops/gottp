// Package tabulate is a port of python-tabulate 0.9.0's tabulate(), the
// function Python TTP's tabulate formatter calls
// (ttp/formatters/tabulate_formatter.py), for a list of rows and a list of
// headers:
//
//   - each column gets a type, the least generic one all its values convert
//     to (None, bool, int, float, str), with tabulate's number parsing of
//     strings ("1.50", "1e3", "-7", "1_000", "inf");
//   - values are formatted by that type: floats with floatfmt ("g" by
//     default, so "1.50" prints as 1.5), ints with intfmt, None as
//     missingval;
//   - number columns are aligned with numalign ("decimal" by default: on
//     the decimal point, so right for integers), others with stralign
//     ("left");
//   - every column is at least as wide as its header plus 2 (MIN_PADDING);
//   - the table is drawn in one of tabulate's table formats (tablefmt,
//     "simple" by default), with each line's trailing whitespace stripped
//     and no final newline.
//
// Widths are counted in code points, as tabulate does without the optional
// wcwidth module (so an East Asian wide character counts as one column),
// and ANSI color codes and terminal hyperlinks don't count. Cells with line
// breaks are drawn over several lines in the formats tabulate supports
// that for.
//
// maxcolwidths and maxheadercolwidths wrap cells and headers as tabulate
// does, with CPython's textwrap (wrap.go).
//
// Not ported: tabulate's SEPARATING_LINE rows (a row whose first or
// second cell is "\x01"), which tabulate draws as a rule and so drops the
// row's other cells; here such a row is printed as data.
package tabulate

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/pymethod"
)

// minPadding is tabulate's MIN_PADDING: the extra width a column gets
// over its header.
const minPadding = 2

const defaultAlign = "default"

// Options are tabulate()'s keyword arguments. Use NewOptions for the
// defaults, or FromCall to read them from Python values.
type Options struct {
	// TableFmt is the table format's name; an unknown name draws "simple".
	TableFmt string
	// FloatFmt and IntFmt are format specs for float and int columns:
	// one spec for every column, or one per column (a list), missing
	// columns taking the default ("g" and "").
	FloatFmt []string
	// FloatFmtList is true when FloatFmt is a list (one per column).
	FloatFmtList bool
	IntFmt       []string
	IntFmtList   bool
	// NumAlign and StrAlign are "right", "center", "decimal", "left" or
	// "" (None: no alignment); "default" picks tabulate's default.
	NumAlign, StrAlign string
	// MissingVal replaces None, for every column or one per column.
	MissingVal     []string
	MissingValList bool
	// ShowIndex: "default", "always" or "never"; or Index is a list of
	// index values.
	ShowIndex string
	Index     []interface{}
	// DisableNumparse turns number parsing off for every column, or
	// NoNumparse lists the columns to turn it off for.
	DisableNumparse bool
	NoNumparse      []int
	// ColAlign overrides the alignment of the first len(ColAlign)
	// columns ("" is None).
	ColAlign []string
	// RowAlign is the vertical alignment of multiline rows ("top",
	// "center", "bottom"), for every row or one per row.
	RowAlign     []string
	RowAlignList bool
	// MaxColWidths and MaxHeaderColWidths wrap the text of the cells
	// and of the headers to a column width (maxcolwidths and
	// maxheadercolwidths); nil doesn't wrap. FromCall sets them.
	MaxColWidths, MaxHeaderColWidths *colWidths
}

// NewOptions returns tabulate's defaults.
func NewOptions() Options {
	return Options{
		TableFmt:   "simple",
		FloatFmt:   []string{"g"},
		IntFmt:     []string{""},
		NumAlign:   defaultAlign,
		StrAlign:   defaultAlign,
		MissingVal: []string{""},
		ShowIndex:  "default",
	}
}

// Formats returns the names of the table formats, sorted, as
// tabulate.tabulate_formats lists them.
func Formats() []string {
	names := make([]string, 0, len(tableFormats))
	for n := range tableFormats {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Column types, in tabulate's order of genericity (_more_generic).
const (
	typeNone = iota
	typeBool
	typeInt
	typeFloat
	typeStr = 5
)

// Tabulate draws rows under headers, as tabulate(rows, headers=headers,
// **options) does. A cell is a string, a bool, an int, a float or nil
// (None); any other value is printed as Python's str() of it (pymethod.Str),
// so a caller with its own str() form for lists and dicts converts them to
// strings first. An error is the exception tabulate raises (an int format
// for a string, a float format tabulate can't apply, an option of the
// wrong kind).
func Tabulate(rows [][]interface{}, headers []string, o Options) (string, error) {
	// _normalize_tabular_data
	rows, headers, err := normalize(rows, headers, o)
	if err != nil {
		return "", err
	}
	if rows, headers, err = wrapColumns(rows, headers, o); err != nil {
		return "", err
	}
	if o.TableFmt == "rst" {
		rows, headers = rstEscapeFirstColumn(rows, headers)
	}
	minPad := minPadding
	numalign, stralign := o.NumAlign, o.StrAlign
	disableNumparse := o.DisableNumparse
	noNumparse := o.NoNumparse
	if o.TableFmt == "pretty" {
		minPad = 0
		disableNumparse, noNumparse = true, nil
		if numalign == defaultAlign {
			numalign = "center"
		}
		if stralign == defaultAlign {
			stralign = "center"
		}
	} else {
		if numalign == defaultAlign {
			numalign = "decimal"
		}
		if stralign == defaultAlign {
			stralign = "left"
		}
	}

	// Look for ANSI codes and line breaks once, in every cell's str().
	var plain strings.Builder
	for i, h := range headers {
		if i > 0 {
			plain.WriteByte('\t')
		}
		plain.WriteString(h)
	}
	first := len(headers) == 0
	for _, row := range rows {
		for _, v := range row {
			if !first {
				plain.WriteByte('\t')
			}
			first = false
			plain.WriteString(str(v))
		}
	}
	plainText := plain.String()
	inv := ansiCodes.MatchString(plainText)
	_, multilineFmt := multilineFormats[o.TableFmt]
	multiline := multilineFmt && strings.ContainsAny(plainText, "\r\n")
	w := widths{invisible: inv, multiline: multiline}

	// Columns, filled with None where a row is short (izip_longest).
	ncols := 0
	for _, row := range rows {
		ncols = max(ncols, len(row))
	}
	cols := make([][]interface{}, ncols)
	for c := range cols {
		cols[c] = make([]interface{}, len(rows))
		for r, row := range rows {
			if c < len(row) {
				cols[c][r] = row[c]
			}
		}
	}
	numparses := make([]bool, ncols)
	for i := range numparses {
		numparses[i] = !disableNumparse
	}
	if noNumparse != nil {
		for i := range numparses {
			numparses[i] = true
		}
		for _, idx := range noNumparse {
			if idx < 0 {
				idx += ncols
			}
			if idx < 0 || idx >= ncols {
				return "", fmt.Errorf("IndexError: disable_numparse: list assignment index out of range")
			}
			numparses[idx] = false
		}
	}
	coltypes := make([]int, ncols)
	for c, col := range cols {
		coltypes[c] = columnType(col, numparses[c])
	}
	floatFmts := perColumn(o.FloatFmt, o.FloatFmtList, ncols, "g")
	intFmts := perColumn(o.IntFmt, o.IntFmtList, ncols, "")
	missingVals := perColumn(o.MissingVal, o.MissingValList, ncols, "")
	n := min(ncols, len(floatFmts), len(intFmts), len(missingVals))
	strCols := make([][]string, n)
	for c := 0; c < n; c++ {
		strCols[c] = make([]string, len(cols[c]))
		for r, v := range cols[c] {
			s, err := formatValue(v, coltypes[c], floatFmts[c], intFmts[c], missingVals[c], inv)
			if err != nil {
				return "", err
			}
			strCols[c][r] = s
		}
	}

	aligns := make([]string, n)
	for c := range aligns {
		if coltypes[c] == typeInt || coltypes[c] == typeFloat {
			aligns[c] = numalign
		} else {
			aligns[c] = stralign
		}
	}
	for i, a := range o.ColAlign {
		if i >= len(aligns) {
			return "", fmt.Errorf("IndexError: colalign: list assignment index out of range")
		}
		aligns[i] = a
	}
	var minwidths []int
	if len(headers) > 0 {
		minwidths = make([]int, len(headers))
		for i, h := range headers {
			minwidths[i] = w.width(h) + minPad
		}
	} else {
		minwidths = make([]int, n)
	}
	m := min(n, len(minwidths))
	strCols = strCols[:m]
	for c := range strCols {
		strCols[c] = alignColumn(strCols[c], aligns[c], minwidths[c], w)
	}

	nrows := 0
	if len(strCols) > 0 {
		nrows = len(strCols[0])
	}
	if len(headers) > 0 {
		tCols := strCols
		tAligns := aligns
		if len(tCols) == 0 {
			tCols = make([][]string, len(headers))
			for i := range tCols {
				tCols[i] = []string{""}
			}
		}
		if len(tAligns) == 0 {
			tAligns = make([]string, len(headers))
			for i := range tAligns {
				tAligns[i] = stralign
			}
		}
		k := min(len(minwidths), len(tCols))
		mw := make([]int, k)
		for i := 0; i < k; i++ {
			mw[i] = minwidths[i]
			for _, cl := range tCols[i] {
				mw[i] = max(mw[i], w.width(cl))
			}
		}
		minwidths = mw
		k = min(len(headers), len(tAligns), len(minwidths))
		hs := make([]string, k)
		for i := 0; i < k; i++ {
			hs[i] = alignHeader(headers[i], tAligns[i], minwidths[i], w)
		}
		headers = hs
	} else {
		minwidths = make([]int, len(strCols))
		for i, c := range strCols {
			for _, cl := range c {
				minwidths[i] = max(minwidths[i], w.width(cl))
			}
		}
	}
	table := make([][]string, nrows)
	for r := range table {
		table[r] = make([]string, len(strCols))
		for c := range strCols {
			table[r][c] = strCols[c][r]
		}
	}

	tf, ok := tableFormats[o.TableFmt]
	if !ok {
		tf = tableFormats["simple"]
	}
	var raDefault string
	if !o.RowAlignList && len(o.RowAlign) == 1 {
		raDefault = o.RowAlign[0]
	}
	rowaligns := make([]string, 0, nrows)
	if o.RowAlignList {
		rowaligns = append(rowaligns, o.RowAlign...)
	}
	for len(rowaligns) < nrows {
		rowaligns = append(rowaligns, raDefault)
	}
	return formatTable(tf, headers, table, minwidths, aligns, multiline, rowaligns)
}

// perColumn is tabulate's expansion of floatfmt, intfmt and missingval: a
// single value for every column, or a list padded with def.
func perColumn(vals []string, isList bool, ncols int, def string) []string {
	if !isList {
		v := def
		if len(vals) > 0 {
			v = vals[0]
		}
		out := make([]string, ncols)
		for i := range out {
			out[i] = v
		}
		return out
	}
	out := append([]string(nil), vals...)
	for len(out) < ncols {
		out = append(out, def)
	}
	return out
}

func normalize(rows [][]interface{}, headers []string, o Options) ([][]interface{}, []string, error) {
	var index []interface{}
	switch {
	case o.Index != nil:
		if len(o.Index) != len(rows) {
			return nil, nil, fmt.Errorf("ValueError: index must be as long as the number of data rows: len(index)=%d len(rows)=%d", len(o.Index), len(rows))
		}
		index = o.Index
	case o.ShowIndex == "always":
		index = make([]interface{}, len(rows))
		for i := range index {
			index[i] = i
		}
	}
	if index != nil {
		out := make([][]interface{}, len(rows))
		for i, row := range rows {
			out[i] = append([]interface{}{index[i]}, row...)
		}
		rows = out
	}
	if len(headers) > 0 && len(rows) > 0 && len(headers) < len(rows[0]) {
		pad := make([]string, len(rows[0])-len(headers))
		headers = append(pad, headers...)
	}
	return rows, headers, nil
}

func rstEscapeFirstColumn(rows [][]interface{}, headers []string) ([][]interface{}, []string) {
	escape := func(v interface{}) interface{} {
		if s, ok := v.(string); ok && strings.TrimFunc(s, pymethod.IsSpace) == "" {
			return ".."
		}
		return v
	}
	if len(headers) > 0 {
		headers = append([]string(nil), headers...)
		headers[0] = escape(headers[0]).(string)
	}
	out := make([][]interface{}, len(rows))
	for i, row := range rows {
		row = append([]interface{}(nil), row...)
		if len(row) > 0 {
			row[0] = escape(row[0])
		}
		out[i] = row
	}
	return out, headers
}

// str is Python's str() of a cell.
func str(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return pymethod.Str(v)
}

// ANSI escape sequences: CSI codes, and OSC 8 terminal hyperlinks, whose
// visible text is submatch 4 (tabulate's _ansi_codes).
var ansiCodes = regexp.MustCompile(`(\x1b\[[\x30-\x3f]*[\x20-\x2f]*[\x40-\x7e]|\x1b\]8;([\p{L}\p{N}\p{Mn}\p{Pc}]+=[\p{L}\p{N}\p{Mn}\p{Pc}]+:?)*;([^\x1b]+)\x1b\\([^\x1b]+)\x1b\]8;;\x1b\\)`)

func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiCodes.ReplaceAllString(s, "${4}")
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// widths holds the width functions tabulate picks for a table.
type widths struct {
	invisible, multiline bool
}

// line is the visible width of one line.
func (w widths) line(s string) int {
	if w.invisible {
		return runeLen(stripANSI(s))
	}
	return runeLen(s)
}

// width is a cell's visible width: its widest line when multiline.
func (w widths) width(s string) int {
	if !w.multiline {
		return w.line(s)
	}
	m := 0
	for i, l := range splitAny(s) {
		if i == 0 {
			m = w.line(l)
		} else {
			m = max(m, w.line(l))
		}
	}
	return m
}

// splitAny is re.split("[\r\n]", s): s split at every \r and every \n,
// empty pieces kept.
func splitAny(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// splitlines is Python's str.splitlines().
func splitlines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', ' ', ' ':
			out = append(out, s[start:i])
			i += size
			start = i
		case '\r':
			out = append(out, s[start:i])
			i += size
			if i < len(s) && s[i] == '\n' {
				i++
			}
			start = i
		default:
			i += size
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func padLeft(width int, s string) string {
	if n := runeLen(s); n < width {
		return strings.Repeat(" ", width-n) + s
	}
	return s
}

func padRight(width int, s string) string {
	if n := runeLen(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

func padBoth(width int, s string) string {
	n := runeLen(s)
	if n >= width {
		return s
	}
	left := (width - n) / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", width-n-left)
}

func padNone(_ int, s string) string { return s }

func pyStrip(s string) string { return strings.TrimFunc(s, pymethod.IsSpace) }

func alignColumn(strs []string, alignment string, minwidth int, w widths) []string {
	strs = append([]string(nil), strs...)
	var padfn func(int, string) string
	switch alignment {
	case "right":
		for i := range strs {
			strs[i] = pyStrip(strs[i])
		}
		padfn = padLeft
	case "center":
		for i := range strs {
			strs[i] = pyStrip(strs[i])
		}
		padfn = padBoth
	case "decimal":
		decimals := make([]int, len(strs))
		maxdec := math.MinInt
		for i, s := range strs {
			if w.invisible {
				s = stripANSI(s)
			}
			decimals[i] = afterpoint(s)
			maxdec = max(maxdec, decimals[i])
		}
		for i := range strs {
			if d := maxdec - decimals[i]; d > 0 {
				strs[i] += strings.Repeat(" ", d)
			}
		}
		padfn = padLeft
	case "":
		padfn = padNone
	default:
		for i := range strs {
			strs[i] = pyStrip(strs[i])
		}
		padfn = padRight
	}

	maxwidth := minwidth
	lineWidths := make([][]int, len(strs))
	for i, s := range strs {
		if w.multiline {
			for _, l := range splitAny(s) {
				lineWidths[i] = append(lineWidths[i], w.line(l))
			}
		} else {
			lineWidths[i] = []int{w.line(s)}
		}
		for _, lw := range lineWidths[i] {
			maxwidth = max(maxwidth, lw)
		}
	}
	out := make([]string, len(strs))
	for i, s := range strs {
		if w.multiline {
			lines := splitlines(s)
			parts := make([]string, 0, len(lines))
			if !w.invisible {
				for _, l := range lines {
					parts = append(parts, padfn(maxwidth, l))
				}
			} else {
				// widths per re.split line, padded per splitlines line
				pieces := splitAny(s)
				// (ms.splitlines() or ms): an empty cell has no lines.
				for j, l := range lines {
					if j >= len(pieces) {
						break
					}
					vw := maxwidth - (lineWidths[i][j] - runeLen(pieces[j]))
					parts = append(parts, padfn(vw, l))
				}
			}
			out[i] = strings.Join(parts, "\n")
		} else if !w.invisible {
			out[i] = padfn(maxwidth, s)
		} else {
			out[i] = padfn(maxwidth-(lineWidths[i][0]-runeLen(s)), s)
		}
	}
	return out
}

func alignHeader(header, alignment string, width int, w widths) string {
	if w.multiline {
		lines := splitAny(header)
		single := widths{invisible: w.invisible}
		for i, h := range lines {
			lines[i] = alignHeader(h, alignment, width, single)
		}
		return strings.Join(lines, "\n")
	}
	width += runeLen(header) - w.line(header)
	switch alignment {
	case "left":
		return padRight(width, header)
	case "center":
		return padBoth(width, header)
	case "":
		return header
	}
	return padLeft(width, header)
}

// Python's int() and float() syntax for a string, after strip() and with
// Unicode decimal digits read as ASCII ones.
var (
	pyIntSyntax   = regexp.MustCompile(`^[+-]?[0-9](?:_?[0-9])*$`)
	pyFloatSyntax = regexp.MustCompile(`^[+-]?(?:[0-9](?:_?[0-9])*(?:\.(?:[0-9](?:_?[0-9])*)?)?|\.[0-9](?:_?[0-9])*)(?:[eE][+-]?[0-9](?:_?[0-9])*)?$`)
	pyInfNaN      = regexp.MustCompile(`^[+-]?(?i:inf|infinity|nan)$`)
	// _float_with_thousands_separators; Python's $ also matches before a
	// final newline.
	thousandsSyntax = regexp.MustCompile(`^(?:[+-]?[0-9]{1,3}(?:,[0-9]{3})*(?:\.[0-9]*)?|(?:\.[0-9]+)?)\n?$`)
)

// intMaxDigits is Python's default int_max_str_digits: int() of a longer
// string raises ValueError.
const intMaxDigits = 4300

// isIntString reports whether Python's int(s) succeeds.
func isIntString(s string) bool {
	s = pymethod.ASCIIDecimals(pyStrip(s))
	if !pyIntSyntax.MatchString(s) {
		return false
	}
	digits := strings.TrimLeft(strings.ReplaceAll(s, "_", ""), "+-")
	return len(digits) <= intMaxDigits
}

// parseFloat is Python's float(s).
func parseFloat(s string) (float64, bool) {
	s = pymethod.ASCIIDecimals(pyStrip(s))
	if pyInfNaN.MatchString(s) {
		// Go's ParseFloat rejects a sign on NaN; Python's float accepts it.
		if strings.Contains(strings.ToLower(s), "nan") {
			return math.NaN(), true
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f, true
	}
	if !pyFloatSyntax.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	if err != nil && !math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// isNumberString is tabulate's _isnumber for a string.
func isNumberString(s string) bool {
	f, ok := parseFloat(s)
	if !ok {
		return false
	}
	if math.IsInf(f, 0) || math.IsNaN(f) {
		switch strings.ToLower(s) {
		case "inf", "-inf", "nan":
			return true
		}
		return false
	}
	return true
}

func isInt(v interface{}) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, *big.Int:
		return true
	}
	return false
}

func isFloat(v interface{}) bool {
	switch v.(type) {
	case float64, float32:
		return true
	}
	return false
}

// valueType is tabulate's _type.
func valueType(v interface{}, invisible, numparse bool) int {
	s, isStr := v.(string)
	if isStr && invisible {
		s = stripANSI(s)
	}
	switch {
	case v == nil:
		return typeNone
	case isStr && (s == "True" || s == "False"):
		return typeBool
	case isStr:
		if numparse && isIntString(s) {
			return typeInt
		}
		if numparse && isNumberString(s) {
			return typeFloat
		}
		return typeStr
	}
	if _, ok := v.(bool); ok {
		return typeBool
	}
	if numparse && isInt(v) {
		return typeInt
	}
	if numparse && (isInt(v) || isFloat(v)) {
		return typeFloat
	}
	return typeStr
}

// columnType is tabulate's _column_type. The ANSI codes tabulate strips
// here are found in every column (has_invisible defaults to True).
func columnType(col []interface{}, numparse bool) int {
	t := typeBool
	for _, v := range col {
		t = max(t, valueType(v, true, numparse))
	}
	return t
}

// afterpoint is tabulate's _afterpoint: the number of characters after the
// decimal point (or the exponent), -1 for an integer or not a number.
func afterpoint(s string) int {
	if !isNumberString(s) && !thousandsSyntax.MatchString(s) {
		return -1
	}
	if isIntString(s) {
		return -1
	}
	pos := strings.LastIndex(s, ".")
	if pos < 0 {
		pos = strings.LastIndex(strings.ToLower(s), "e")
	}
	if pos < 0 {
		return -1
	}
	return runeLen(s[pos:]) - 1
}

// toFloat is Python's float(v).
func toFloat(v interface{}) (float64, error) {
	switch x := v.(type) {
	case string:
		if f, ok := parseFloat(x); ok {
			return f, nil
		}
		return 0, fmt.Errorf("ValueError: could not convert string to float: %s", pyRepr(x))
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		if math.IsInf(f, 0) {
			return 0, fmt.Errorf("OverflowError: int too large to convert to float")
		}
		return f, nil
	case uint64:
		return float64(x), nil
	case uint:
		return float64(x), nil
	}
	if i, ok := v.(int); ok {
		return float64(i), nil
	}
	f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	if err != nil {
		return 0, fmt.Errorf("TypeError: float() argument must be a string or a real number")
	}
	return f, nil
}

func pyRepr(s string) string {
	r := pymethod.Str([]interface{}{s})
	return r[1 : len(r)-1]
}

// formatValue is tabulate's _format.
func formatValue(v interface{}, t int, floatfmt, intfmt, missingval string, invisible bool) (string, error) {
	if v == nil {
		return missingval, nil
	}
	switch t {
	case typeInt:
		return pymethod.Format(v, intfmt)
	case typeFloat:
		if s, ok := v.(string); ok && invisible {
			raw := stripANSI(s)
			f, err := toFloat(raw)
			if err != nil {
				return "", err
			}
			formatted, err := pymethod.Format(f, floatfmt)
			if err != nil {
				return "", err
			}
			return strings.ReplaceAll(s, raw, formatted), nil
		}
		f, err := toFloat(v)
		if err != nil {
			return "", err
		}
		return pymethod.Format(f, floatfmt)
	}
	return str(v), nil
}
