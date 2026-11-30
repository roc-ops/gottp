package yang

import (
	"errors"
	"fmt"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// yangson reads a YANG module with its own parser (statement.py,
// ModuleParser), which differs from goyang's: a double-quoted string keeps
// its line breaks and indentation (goyang trims them as RFC 7950 6.1.3
// says), and an escape other than \n, \t, \" and \\ raises InvalidArgument
// (goyang keeps it). validate_yangson's port parses each module with a
// port of ModuleParser, so it raises what yangson raises, and gives goyang
// the module written back with yangson's arguments, each single-quoted, so
// goyang reads the values yangson does.

// ysStmt is a statement as ModuleParser reads it.
type ysStmt struct {
	pref, kw string
	arg      *string // nil: no argument (Python's None)
	subs     []*ysStmt
}

// find1 is Statement.find1(kw, arg): the first substatement kw (without a
// prefix) with the argument arg ("" for any).
func (s *ysStmt) find1(kw, arg string) *ysStmt {
	for _, sub := range s.subs {
		if sub.kw == kw && sub.pref == "" && (arg == "" || sub.arg != nil && *sub.arg == arg) {
			return sub
		}
	}
	return nil
}

// String is Statement.__str__: the keyword, the argument double-quoted
// and escaped, and " { ... }" or ";".
func (s *ysStmt) String() string {
	kw := s.kw
	if s.pref != "" {
		kw = s.pref + ":" + kw
	}
	arg := ""
	if s.arg != nil {
		arg = ` "` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(*s.arg) + `"`
	}
	if len(s.subs) > 0 {
		return kw + arg + " { ... }"
	}
	return kw + arg + ";"
}

// argument is the statement's argument, "" for none.
func (s *ysStmt) argument() string {
	if s.arg == nil {
		return ""
	}
	return *s.arg
}

// decodeModuleText is Python's open(path, encoding="utf-8").read() of
// data: the UTF-8 text with universal newlines, or the UnicodeDecodeError
// Python raises.
func decodeModuleText(data []byte) (string, *PythonError) {
	for i := 0; i < len(data); {
		c := data[i]
		if c < 0x80 {
			i++
			continue
		}
		var need int
		lo, hi := byte(0x80), byte(0xBF) // the second byte's bounds
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c >= 0xE0 && c <= 0xEF:
			need = 2
			if c == 0xE0 {
				lo = 0xA0
			} else if c == 0xED {
				hi = 0x9F
			}
		case c >= 0xF0 && c <= 0xF4:
			need = 3
			if c == 0xF0 {
				lo = 0x90
			} else if c == 0xF4 {
				hi = 0x8F
			}
		default:
			return "", utf8Error(data, i, i+1, "invalid start byte")
		}
		for k := 1; k <= need; k++ {
			if i+k >= len(data) {
				return "", utf8Error(data, i, len(data), "unexpected end of data")
			}
			b := data[i+k]
			l, h := byte(0x80), byte(0xBF)
			if k == 1 {
				l, h = lo, hi
			}
			if b < l || b > h {
				return "", utf8Error(data, i, i+k, "invalid continuation byte")
			}
		}
		i += need + 1
	}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n"), nil
}

func utf8Error(data []byte, start, end int, reason string) *PythonError {
	msg := fmt.Sprintf("'utf-8' codec can't decode byte 0x%02x in position %d: %s", data[start], start, reason)
	if end-start > 1 {
		msg = fmt.Sprintf("'utf-8' codec can't decode bytes in position %d-%d: %s", start, end-1, reason)
	}
	return &PythonError{Type: "UnicodeDecodeError", Message: msg}
}

// ysParser is ModuleParser.
type ysParser struct {
	in     []rune
	offset int
	arg    []rune // Python's self._arg
	// frames counts the Python frames yangson's recursive parser would
	// have open (one per statement, substatements, argument and escape
	// call), nest the statements' nesting.
	frames, nest int
}

// yangson's parser and schema builder recurse: a module that nests too
// deep makes Python raise RecursionError at its recursion limit (1,000
// frames, less the frames of the code that calls TTP), which gottp can't
// tell exactly. Well below it, gottp refuses to decide: statements,
// schema nodes and anydata values nested more than ysMaxNesting deep
// (yangson's schema builder takes three frames for each level, its parser
// two), and more than ysMaxParseFrames parser frames (nesting, '+'-joined
// strings of an argument and the escapes of a double-quoted string, each
// a frame). TestYangsonDepthOracle checks that Python succeeds at the
// limits.
const (
	ysMaxNesting     = 100
	ysMaxParseFrames = 600
)

// errTooDeep is what the parser panics with past the limits.
var errTooDeep = &PythonError{Type: "gottp", Message: "too deep"}

func (p *ysParser) enter(frames int) {
	p.frames += frames
	if p.frames > ysMaxParseFrames {
		panic(ysParseError{errTooDeep})
	}
}

// ysParseError is a ParserException (EndOfInput, UnexpectedInput) or
// InvalidArgument the parser raises.
type ysParseError struct{ err *PythonError }

// errContentMismatch is ModuleContentMismatch (a module name or revision
// that isn't the library's), which yangson's _load_module catches.
var errContentMismatch = errors.New("module content mismatch")

// parseYangsonModule is ModuleParser(text, name, rev).parse(), checking
// the module's name and revision when name isn't "" (statementOnly:
// ModuleParser(text).statement(), as Python TTP's _make_library reads a
// module).
func parseYangsonModule(text string, statementOnly bool, name, rev string) (st *ysStmt, err error) {
	p := &ysParser{in: []rune(text)}
	defer func() {
		if r := recover(); r != nil {
			pe, ok := r.(ysParseError)
			if !ok {
				panic(r)
			}
			st, err = nil, pe.err
		}
	}()
	if statementOnly {
		return p.statement(), nil
	}
	p.optSeparator()
	start := p.offset
	res := p.statement()
	if res.kw != "module" && res.kw != "submodule" {
		p.offset = start
		p.unexpected("'module' or 'submodule'")
	}
	if name != "" && (res.arg == nil || *res.arg != name) {
		return nil, errContentMismatch
	}
	if rev != "" {
		r := res.find1("revision", "")
		if r == nil {
			// revst.argument of None.
			return nil, &PythonError{Type: "AttributeError", Message: "'NoneType' object has no attribute 'argument'"}
		}
		if r.arg == nil || *r.arg != rev {
			return nil, errContentMismatch
		}
	}
	if p.optSeparatorAtEnd() {
		return res, nil
	}
	p.unexpected("end of input")
	return nil, nil
}

// state is ParserException.__str__: the line and column, or the input
// with § at the offset when it has no line break.
func (p *ysParser) state() string {
	if !strings.ContainsRune(string(p.in), '\n') {
		return string(p.in[:p.offset]) + "§" + string(p.in[p.offset:])
	}
	ln, last := 0, -1
	for i := 0; i < p.offset && i < len(p.in); i++ {
		if p.in[i] == '\n' {
			ln++
			last = i
		}
	}
	col := p.offset
	if ln > 0 {
		col = p.offset - last - 1
	}
	return fmt.Sprintf("line %d, column %d", ln+1, col)
}

func (p *ysParser) fail(class, msg string) {
	panic(ysParseError{&PythonError{Type: "yangson.exceptions." + class, Message: msg}})
}

func (p *ysParser) endOfInput() { p.fail("EndOfInput", p.state()) }
func (p *ysParser) unexpected(expected string) {
	p.fail("UnexpectedInput", p.state()+": expected "+expected)
}

func (p *ysParser) peek() rune {
	if p.offset >= len(p.in) {
		p.endOfInput()
	}
	return p.in[p.offset]
}

// optSeparator is ModuleParser.opt_separator: whitespace and comments.
func (p *ysParser) optSeparator() bool {
	start := p.offset
	state := 0
	for {
		c := p.peek()
		switch state {
		case 0:
			switch c {
			case ' ', '\t', '\n':
			case '\r':
				state = 1
			case '/':
				state = 2
			default:
				return start < p.offset
			}
		case 1:
			if c != '\n' {
				p.offset--
				return start < p.offset
			}
			state = 0
		case 2:
			switch c {
			case '/':
				state = 3
			case '*':
				state = 4
			default:
				p.offset--
				return start < p.offset
			}
		case 3:
			if c == '\n' {
				state = 0
			}
		case 4:
			if c == '*' {
				state = 5
			}
		case 5:
			switch c {
			case '/':
				state = 0
			case '*':
			default:
				state = 4
			}
		}
		p.offset++
	}
}

// optSeparatorAtEnd is parse()'s final opt_separator: true when it
// reaches the end of the input (EndOfInput).
func (p *ysParser) optSeparatorAtEnd() (atEnd bool) {
	defer func() {
		if r := recover(); r != nil {
			pe, ok := r.(ysParseError)
			if !ok || pe.err.Type != "yangson.exceptions.EndOfInput" {
				panic(r)
			}
			atEnd = true
		}
	}()
	p.optSeparator()
	return false
}

func isIdentStart(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func isIdentChar(c rune) bool {
	return isIdentStart(c) || c >= '0' && c <= '9' || c == '.' || c == '-'
}

// identifier is Parser.yang_identifier: [a-zA-Z_][a-zA-Z0-9_.-]*.
func (p *ysParser) identifier() string {
	if p.offset >= len(p.in) || !isIdentStart(p.in[p.offset]) {
		p.unexpected("YANG identifier")
	}
	start := p.offset
	for p.offset < len(p.in) && isIdentChar(p.in[p.offset]) {
		p.offset++
	}
	return string(p.in[start:p.offset])
}

func (p *ysParser) statement() *ysStmt {
	p.enter(1)
	p.nest++
	if p.nest > ysMaxNesting {
		panic(ysParseError{errTooDeep})
	}
	defer func() { p.frames--; p.nest-- }()
	st := &ysStmt{}
	st.kw = p.identifier()
	if p.peek() == ':' {
		p.offset++
		st.pref, st.kw = st.kw, p.identifier()
	}
	pres := p.optSeparator()
	next := p.peek()
	sub := false
	switch {
	case next == ';':
	case next == '{':
		sub = true
	case !pres:
		p.unexpected("separator")
	default:
		p.arg = p.arg[:0]
		sub = p.argument()
		a := string(p.arg)
		st.arg = &a
	}
	p.offset++
	if sub {
		st.subs = p.substatements()
	}
	return st
}

// argument is ModuleParser.argument: true when a block of substatements
// follows.
func (p *ysParser) argument() bool {
	p.enter(1)
	defer func() { p.frames-- }()
	quoted := false
	switch next := p.peek(); {
	case next == '\'':
		quoted = true
		p.offset++
		end := -1
		for i := p.offset; i < len(p.in); i++ {
			if p.in[i] == '\'' {
				end = i
				break
			}
		}
		if end < 0 {
			p.endOfInput()
		}
		p.arg = append(p.arg, p.in[p.offset:end]...)
		p.offset = end + 1
	case next == '"':
		quoted = true
		p.dqArgument()
	case len(p.arg) == 0:
		p.unqArgument()
	default:
		p.unexpected("single or double quote")
	}
	p.optSeparator()
	switch next := p.peek(); {
	case next == ';':
		return false
	case next == '{':
		return true
	case quoted && next == '+':
		p.offset++
		p.optSeparator()
		return p.argument()
	}
	if quoted {
		p.unexpected("';', '{' or '+'")
	} else {
		p.unexpected("';', '{'")
	}
	return false
}

func (p *ysParser) dqArgument() {
	escaped := false
	p.offset++
	start := p.offset
	for {
		c := p.peek()
		if c == '"' {
			break
		}
		if c == '\\' {
			escaped = true
			p.offset++
			p.peek()
		}
		p.offset++
	}
	raw := p.in[start:p.offset]
	if escaped {
		p.arg = append(p.arg, p.unescape(raw)...)
	} else {
		p.arg = append(p.arg, raw...)
	}
	p.offset++
}

// unescape is ModuleParser.unescape, which recurses for each escape and
// raises InvalidArgument with the text from the last valid escape on.
func (p *ysParser) unescape(text []rune) []rune {
	var out []rune
	escapes := 0
	defer func() { p.frames -= escapes }()
	for {
		i := -1
		for k, c := range text {
			if c == '\\' {
				i = k
				break
			}
		}
		if i < 0 {
			return append(out, text...)
		}
		escapes++
		p.enter(1)
		var r rune
		switch text[i+1] {
		case 'n':
			r = '\n'
		case 't':
			r = '\t'
		case '"':
			r = '"'
		case '\\':
			r = '\\'
		default:
			p.fail("InvalidArgument", string(text))
		}
		out = append(append(out, text[:i]...), r)
		text = text[i+2:]
	}
}

func (p *ysParser) unqArgument() {
	start := p.offset
	state := 0
loop:
	for {
		c := p.peek()
		switch state {
		case 0:
			switch c {
			case ';', ' ', '\t', '\r', '\n', '{':
				break loop
			case '/':
				state = 1
			}
		case 1:
			if c == '/' || c == '*' {
				p.offset--
				break loop
			}
			state = 0
		}
		p.offset++
	}
	p.arg = append(p.arg[:0], p.in[start:p.offset]...)
}

func (p *ysParser) substatements() []*ysStmt {
	p.enter(1)
	defer func() { p.frames-- }()
	var res []*ysStmt
	p.optSeparator()
	for p.peek() != '}' {
		res = append(res, p.statement())
		p.optSeparator()
	}
	p.offset++
	return res
}

// yangText writes s back as YANG text goyang reads with the same
// keywords and arguments: each argument single-quoted, verbatim (a ' is
// a double-quoted "'" joined with +).
func (s *ysStmt) yangText() string {
	var b strings.Builder
	s.write(&b, 0)
	return b.String()
}

func (s *ysStmt) write(b *strings.Builder, depth int) {
	b.WriteString(strings.Repeat("  ", depth))
	if s.pref != "" {
		b.WriteString(s.pref + ":")
	}
	b.WriteString(s.kw)
	if s.arg != nil {
		b.WriteByte(' ')
		parts := strings.Split(*s.arg, "'")
		for i, part := range parts {
			if i > 0 {
				b.WriteString(` + "'" + `)
			}
			b.WriteString("'" + part + "'")
		}
	}
	if len(s.subs) == 0 {
		b.WriteString(";\n")
		return
	}
	b.WriteString(" {\n")
	for _, sub := range s.subs {
		sub.write(b, depth+1)
	}
	b.WriteString(strings.Repeat("  ", depth) + "}\n")
}

// sameStatements reports whether goyang's statement g is s: the same
// keywords and arguments throughout.
func sameStatements(s *ysStmt, g *yang.Statement) bool {
	kw := s.kw
	if s.pref != "" {
		kw = s.pref + ":" + kw
	}
	if g.Keyword != kw || g.HasArgument != (s.arg != nil) || g.Argument != s.argument() {
		return false
	}
	gs := g.SubStatements()
	if len(gs) != len(s.subs) {
		return false
	}
	for i := range gs {
		if !sameStatements(s.subs[i], gs[i]) {
			return false
		}
	}
	return true
}

// loadModuleText reads a module file's data as yangson does: the
// statement yangson parses (or the exception it raises), and the text
// goyang is given. statementOnly is Python TTP's _make_library's read.
func loadModuleText(data []byte, path string, statementOnly bool, name, rev string) (*ysStmt, string, error) {
	text, derr := decodeModuleText(data)
	if derr != nil {
		return nil, "", derr
	}
	st, err := parseYangsonModule(text, statementOnly, name, rev)
	if err != nil {
		if err == errTooDeep {
			return nil, "", unsupported("validate_yangson: %s nests statements more than %d deep, or its nesting, '+'-joined strings and escapes take yangson's recursive parser more than %d calls deep; near Python's recursion limit yangson raises RecursionError", path, ysMaxNesting, ysMaxParseFrames)
		}
		return nil, "", err
	}
	if statementOnly {
		return st, "", nil
	}
	// goyang reads one base of an identityref type: the others are left
	// out of what it reads, and kept (multiBases).
	gst := st
	if stripped, changed := stripMultiBases(st); changed {
		gst = stripped
	} else if gs, gerr := yang.Parse(text, path); gerr == nil && len(gs) == 1 && sameStatements(st, gs[0]) {
		// goyang reads the file itself when it reads yangson's
		// statements, so its errors name the file's lines; else yangson's
		// statements written back.
		return st, text, nil
	}
	out := gst.yangText()
	gs, gerr := yang.Parse(out, path)
	if gerr != nil || len(gs) != 1 || !sameStatements(gst, gs[0]) {
		return nil, "", unsupported("validate_yangson: goyang, which gottp loads the YANG modules with, can't read %s as yangson does: %v", path, gerr)
	}
	return st, out, nil
}

// stripMultiBases returns a copy of s with only the first base statement
// of each identityref type that has several (goyang reads one), and
// whether it changed anything. multiBases finds them all again.
func stripMultiBases(s *ysStmt) (*ysStmt, bool) {
	changed := false
	var copyStmt func(s *ysStmt) *ysStmt
	copyStmt = func(s *ysStmt) *ysStmt {
		c := &ysStmt{pref: s.pref, kw: s.kw, arg: s.arg}
		isIdref := s.pref == "" && s.kw == "type" && s.arg != nil && *s.arg == "identityref"
		bases := 0
		for _, sub := range s.subs {
			if isIdref && sub.pref == "" && sub.kw == "base" {
				bases++
				if bases > 1 {
					changed = true
					continue
				}
			}
			c.subs = append(c.subs, copyStmt(sub))
		}
		return c
	}
	c := copyStmt(s)
	return c, changed
}

// multiBases are the identityref types of s with several bases: each
// type statement's path (stmtPath) and its bases' arguments.
func multiBases(s *ysStmt) map[string][]string {
	out := map[string][]string{}
	var walk func(s *ysStmt, path string)
	walk = func(s *ysStmt, path string) {
		if s.pref != "" {
			return
		}
		if s.kw == "type" && s.arg != nil && *s.arg == "identityref" {
			var bases []string
			for _, sub := range s.subs {
				if sub.pref == "" && sub.kw == "base" && sub.arg != nil {
					bases = append(bases, *sub.arg)
				}
			}
			if len(bases) > 1 {
				out[path] = bases
			}
		}
		for _, sub := range s.subs {
			arg := ""
			if sub.arg != nil {
				arg = *sub.arg
			}
			walk(sub, path+"/"+sub.kw+" "+arg)
		}
	}
	walk(s, "")
	return out
}

// stmtPath is the path multiBases keys a goyang type statement by: the
// keywords and arguments of the statements from the module's down to it.
func stmtPath(n yang.Node) (path, module string) {
	var parts []string
	for ; n != nil; n = n.ParentNode() {
		if n.ParentNode() == nil {
			module = n.NName()
			break
		}
		st := n.Statement()
		if st == nil {
			return "", ""
		}
		parts = append(parts, st.Keyword+" "+st.Argument)
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	if len(parts) == 0 {
		return "", module
	}
	return "/" + strings.Join(parts, "/"), module
}

// hasAnnotation reports whether s has an extension statement named
// annotation (RFC 7952's md:annotation).
func hasAnnotation(s *ysStmt) bool {
	if s.pref != "" && s.kw == "annotation" {
		return true
	}
	for _, sub := range s.subs {
		if hasAnnotation(sub) {
			return true
		}
	}
	return false
}
