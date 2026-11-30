package tabulate

import (
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"
)

// This file ports tabulate 0.9.0's maxcolwidths and maxheadercolwidths
// (_wrap_text_to_colwidths) and the text wrapper it uses: _CustomTextWrap,
// a subclass of CPython 3.12's textwrap.TextWrapper with the default
// settings (break_long_words, break_on_hyphens, drop_whitespace,
// expand_tabs with a tabsize of 8, replace_whitespace) whose lengths
// ignore ANSI codes and count code points (tabulate without wcwidth).
// TextWrapper splits text with wordsep_re, whose lookbehinds RE2 can't
// express, so wordSplit matches it by hand.

// colWidths is a maxcolwidths or maxheadercolwidths value.
type colWidths struct {
	// scalar is set for an int (or bool): that width for every column.
	scalar interface{}
	// list holds a list's items, one per column: nil (None) doesn't wrap
	// the column; any other value is the wrapper's width.
	list    []interface{}
	isList  bool
	noWraps bool // a value that is neither: no column is wrapped
}

func readColWidths(key string, v interface{}) (*colWidths, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case int, bool, *big.Int:
		return &colWidths{scalar: x}, nil
	case []interface{}:
		return &colWidths{list: x, isList: true}, nil
	case map[string]interface{}:
		// dict + list
		return nil, fmt.Errorf("TypeError: unsupported operand type(s) for +: 'dict' and 'list'")
	}
	// A float or a string: _expand_iterable gives None for every column.
	return &colWidths{noWraps: true}, nil
}

// expand is _expand_iterable for ncols columns.
func (c *colWidths) expand(ncols int) []interface{} {
	out := make([]interface{}, ncols)
	switch {
	case c.scalar != nil:
		for i := range out {
			out[i] = c.scalar
		}
	case c.isList:
		// original + [None] * (ncols - len(original)); zip stops at the
		// shorter of the row and the widths.
		if len(c.list) > ncols {
			out = append(out[:0], c.list...)
		} else {
			copy(out, c.list)
		}
	}
	return out
}

// expandNumparse is tabulate's _expand_numparse.
func expandNumparse(o Options, ncols int) ([]bool, error) {
	numparses := make([]bool, ncols)
	if o.NoNumparse != nil {
		for i := range numparses {
			numparses[i] = true
		}
		for _, idx := range o.NoNumparse {
			if idx < 0 {
				idx += ncols
			}
			if idx < 0 || idx >= ncols {
				return nil, fmt.Errorf("IndexError: list assignment index out of range")
			}
			numparses[idx] = false
		}
		return numparses, nil
	}
	for i := range numparses {
		numparses[i] = !o.DisableNumparse
	}
	return numparses, nil
}

// wrapColumns applies maxcolwidths and maxheadercolwidths to the
// normalized rows and headers, as tabulate() does before anything else.
func wrapColumns(rows [][]interface{}, headers []string, o Options) ([][]interface{}, []string, error) {
	if o.MaxColWidths == nil && o.MaxHeaderColWidths == nil {
		return rows, headers, nil
	}
	if len(rows) == 0 {
		// num_cols = len(list_of_lists[0])
		return nil, nil, fmt.Errorf("IndexError: list index out of range")
	}
	ncols := len(rows[0])
	numparses, err := expandNumparse(o, ncols)
	if err != nil {
		return nil, nil, err
	}
	if c := o.MaxColWidths; c != nil {
		widths := c.expand(ncols)
		out := make([][]interface{}, len(rows))
		for i, row := range rows {
			if out[i], err = wrapRow(row, widths, numparses); err != nil {
				return nil, nil, err
			}
		}
		rows = out
	}
	if c := o.MaxHeaderColWidths; c != nil {
		row := make([]interface{}, len(headers))
		for i, h := range headers {
			row[i] = h
		}
		for len(numparses) < len(row) {
			numparses = append(numparses, true)
		}
		wrapped, err := wrapRow(row, c.expand(ncols), numparses)
		if err != nil {
			return nil, nil, err
		}
		headers = make([]string, len(wrapped))
		for i, v := range wrapped {
			headers[i] = str(v)
		}
	}
	return rows, headers, nil
}

// wrapRow is _wrap_text_to_colwidths for one row: zip(row, colwidths,
// numparses) drops the cells past the shortest. numparses is padded
// with True to the length of the first row of the list wrapped (the
// headers are a list of their own).
func wrapRow(row []interface{}, widths []interface{}, numparses []bool) ([]interface{}, error) {
	n := min(len(row), len(widths), len(numparses))
	out := make([]interface{}, n)
	for i := 0; i < n; i++ {
		cell, width, numparse := row[i], widths[i], numparses[i]
		number := isNumberCell(cell)
		if number && numparse || width == nil {
			out[i] = cell
			continue
		}
		var text string
		if number {
			text = str(cell)
		} else {
			var err error
			if text, err = castCell(cell, numparse); err != nil {
				return nil, err
			}
		}
		lines, err := wrapText(text, width)
		if err != nil {
			return nil, err
		}
		out[i] = strings.Join(lines, "\n")
	}
	return out, nil
}

// isNumberCell is tabulate's _isnumber for a cell.
func isNumberCell(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return isNumberString(x)
	case bool, float64, float32:
		return true
	}
	return isInt(v)
}

// castCell is _type(cell, numparse)(cell), for a cell that isn't a number:
// numparse is passed as has_invisible, so ANSI codes are stripped only
// with it. Only str gives text TextWrapper can wrap: bool and int give a
// value without expandtabs (AttributeError), float of text with ANSI codes
// a ValueError, and NoneType a TypeError.
func castCell(v interface{}, numparse bool) (string, error) {
	s, isStr := v.(string)
	if !isStr {
		if v == nil {
			return "", fmt.Errorf("TypeError: NoneType takes no arguments")
		}
		return str(v), nil
	}
	typed := s
	if numparse {
		typed = stripANSI(s)
	}
	switch {
	case typed == "True" || typed == "False":
		return "", fmt.Errorf("AttributeError: 'bool' object has no attribute 'expandtabs'")
	case isIntString(typed):
		// _isint(string) and numparse, where numparse is the default True.
		return "", fmt.Errorf("ValueError: invalid literal for int() with base 10: %s", pyRepr(s))
	case isNumberString(typed):
		return "", fmt.Errorf("ValueError: could not convert string to float: %s", pyRepr(s))
	}
	return s, nil
}

// wrapperWidth reads a width as TextWrapper uses it: a number, compared
// with the lengths of the chunks.
func wrapperWidth(width interface{}) (float64, error) {
	switch x := width.(type) {
	case int:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case float64:
		return x, nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, nil
	}
	return 0, fmt.Errorf("TypeError: '<=' not supported between instances of '%s' and 'int'", pyTypeName(width))
}

func pyTypeName(v interface{}) string {
	switch v.(type) {
	case string:
		return "str"
	case []interface{}:
		return "list"
	case map[string]interface{}:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// wrapText is _CustomTextWrap(width=width).wrap(text).
func wrapText(text string, width interface{}) ([]string, error) {
	w, err := wrapperWidth(width)
	if err != nil {
		return nil, err
	}
	chunks := wordSplit(mungeWhitespace(text))
	if w <= 0 {
		// _wrap_chunks checks the width before it looks at the chunks.
		return nil, fmt.Errorf("ValueError: invalid width %s (must be > 0)", pyNum(width))
	}
	return wrapChunks(chunks, w), nil
}

func pyNum(v interface{}) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		return str(x)
	}
	return fmt.Sprint(v)
}

// textwrap's _whitespace: the only characters TextWrapper treats as
// whitespace.
const wrapWhitespace = "\t\n\x0b\x0c\r "

func isWrapSpace(r rune) bool { return r < 0x80 && strings.ContainsRune(wrapWhitespace, r) }

// mungeWhitespace is TextWrapper._munge_whitespace: str.expandtabs(8),
// then every _whitespace character becomes a space.
func mungeWhitespace(s string) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		case '\n', '\r':
			col = 0
		default:
			col++
		}
		if isWrapSpace(r) {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	wordRe, letterRe *pyre.Regexp
	wordReOnce       sync.Once
	classCache       sync.Map // rune -> uint8: bit 1 \w, bit 2 letter
)

// charClass reports whether r is Python's Unicode \w and textwrap's letter
// ([^\d\W]).
func charClass(r rune) (word, letter bool) {
	if r < 0x80 {
		word = r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		return word, word && !(r >= '0' && r <= '9')
	}
	if c, ok := classCache.Load(r); ok {
		bits := c.(uint8)
		return bits&1 != 0, bits&2 != 0
	}
	wordReOnce.Do(func() {
		wordRe = pyre.MustCompile(`\w`)
		letterRe = pyre.MustCompile(`[^\d\W]`)
	})
	s := string(r)
	word, letter = wordRe.MatchString(s), letterRe.MatchString(s)
	var bits uint8
	if word {
		bits |= 1
	}
	if letter {
		bits |= 2
	}
	classCache.Store(r, bits)
	return word, letter
}

func isWordRune(r rune) bool {
	w, _ := charClass(r)
	return w
}

func isLetterRune(r rune) bool {
	_, l := charClass(r)
	return l
}

// isWordPunct is textwrap's word_punct, [\w!"\'&.,?].
func isWordPunct(r rune) bool {
	return strings.ContainsRune(`!"'&.,?`, r) || isWordRune(r)
}

// wordSplit is TextWrapper._split with break_on_hyphens:
// wordsep_re.split(text) without the empty strings. wordsep_re is
//
//	( [ws]+                                    # any whitespace
//	| (?<=wp) -{2,} (?=\w)                     # em-dash between words
//	| [^ws]+? (?: -(?: (?<=lt{2}-) | (?<=lt-lt-)) (?= lt -? lt)  # hyphenated word
//	            | (?=[ws]|\Z)                  # end of word
//	            | (?<=wp) (?=-{2,}\w) ) )      # em-dash
//
// with ws textwrap's whitespace, wp word_punct and lt [^\d\W].
func wordSplit(text string) []string {
	r := []rune(text)
	var chunks []string
	add := func(s []rune) {
		if len(s) > 0 {
			chunks = append(chunks, string(s))
		}
	}
	pos := 0
	for pos < len(r) {
		start, end := -1, -1
		for s := pos; s < len(r); s++ {
			if e := wordsepMatch(r, s); e > s {
				start, end = s, e
				break
			}
		}
		if start < 0 {
			break
		}
		add(r[pos:start])
		add(r[start:end])
		pos = end
	}
	add(r[pos:])
	return chunks
}

// hyphensThenWord reports whether r[i:] is -{2,} followed by \w.
func hyphensThenWord(r []rune, i int) bool {
	n := 0
	for i+n < len(r) && r[i+n] == '-' {
		n++
	}
	return n >= 2 && i+n < len(r) && isWordRune(r[i+n])
}

// wordsepMatch returns the end of wordsep_re's match at s, or -1.
func wordsepMatch(r []rune, s int) int {
	if isWrapSpace(r[s]) {
		e := s
		for e < len(r) && isWrapSpace(r[e]) {
			e++
		}
		return e
	}
	if s > 0 && isWordPunct(r[s-1]) && r[s] == '-' && hyphensThenWord(r, s) {
		e := s
		for r[e] == '-' {
			e++
		}
		return e
	}
	lt := func(i int) bool { return i >= 0 && i < len(r) && isLetterRune(r[i]) }
	for e := s + 1; e <= len(r) && !isWrapSpace(r[e-1]); e++ {
		// A hyphenated word: the hyphen at e is part of the match.
		if e < len(r) && r[e] == '-' &&
			(lt(e-2) && lt(e-1) || lt(e-3) && r[e-2] == '-' && lt(e-1)) &&
			lt(e+1) && (lt(e+2) || e+2 < len(r) && r[e+2] == '-' && lt(e+3)) {
			return e + 1
		}
		// The end of a word.
		if e == len(r) || isWrapSpace(r[e]) {
			return e
		}
		// Before an em-dash.
		if isWordPunct(r[e-1]) && hyphensThenWord(r, e) {
			return e
		}
	}
	return -1
}

// wrapLen is _CustomTextWrap._len: code points without ANSI codes.
func wrapLen(s string) float64 { return float64(runeLen(stripANSI(s))) }

const ansiReset = "\x1b[0m"

// wrapChunks is _CustomTextWrap._wrap_chunks without indents or max_lines,
// with _handle_long_word and _update_lines (which carries ANSI codes over
// to the lines after them).
func wrapChunks(chunks []string, width float64) []string {
	var lines []string
	var active []string
	updateLines := func(line string) {
		codes := ansiCodes.FindAllString(line, -1)
		line = strings.Join(active, "") + line
		for _, code := range codes {
			if code != ansiReset {
				active = append(active, code)
			} else {
				active = nil
			}
		}
		if len(active) > 0 {
			line += ansiReset
		}
		lines = append(lines, line)
	}
	// Reversed, so the next chunk is the last one.
	rev := make([]string, len(chunks))
	for i, c := range chunks {
		rev[len(chunks)-1-i] = c
	}
	isBlank := func(s string) bool { return strings.TrimFunc(s, pymethod.IsSpace) == "" }
	for len(rev) > 0 {
		var curLine []string
		curLen := 0.0
		if isBlank(rev[len(rev)-1]) && len(lines) > 0 {
			rev = rev[:len(rev)-1]
		}
		for len(rev) > 0 {
			l := wrapLen(rev[len(rev)-1])
			if curLen+l <= width {
				curLine = append(curLine, rev[len(rev)-1])
				rev = rev[:len(rev)-1]
				curLen += l
			} else {
				break
			}
		}
		if len(rev) > 0 && wrapLen(rev[len(rev)-1]) > width {
			// _handle_long_word, breaking the word.
			spaceLeft := width - curLen
			if width < 1 {
				spaceLeft = 1
			}
			chunk := []rune(rev[len(rev)-1])
			i := 1
			for i <= len(chunk) && wrapLen(string(chunk[:i])) <= spaceLeft {
				i++
			}
			// chunk[:i] past the end is the whole chunk, as in Python.
			if i > len(chunk)+1 {
				i = len(chunk) + 1
			}
			curLine = append(curLine, string(chunk[:min(i-1, len(chunk))]))
			rev[len(rev)-1] = string(chunk[min(i-1, len(chunk)):])
			curLen = 0
			for _, c := range curLine {
				curLen += wrapLen(c)
			}
		}
		if len(curLine) > 0 && isBlank(curLine[len(curLine)-1]) {
			curLen -= wrapLen(curLine[len(curLine)-1])
			curLine = curLine[:len(curLine)-1]
		}
		if len(curLine) > 0 {
			updateLines(strings.Join(curLine, ""))
		}
	}
	return lines
}
