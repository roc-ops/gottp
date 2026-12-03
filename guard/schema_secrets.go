package guard

import (
	"slices"
	"strings"
)

// A parser's YANG schema is statements: a keyword, an argument and a ";" or
// a "{ … }" block. A statement's keyword or a leaf's name (key name;, leaf
// secret {, leaf-list key-string) is syntax, not a secret line (#511). Text
// a person wrote in it can still hold a secret: its strings (description,
// reference, pattern) and comments, a leaf's default (its value when the
// device has none), and any line that isn't a YANG statement.

// yangKeywords are YANG 1.1's statement keywords (RFC 7950).
var yangKeywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`action anydata anyxml argument augment base
		belongs-to bit case choice config contact container default description
		deviate deviation enum error-app-tag error-message extension feature
		fraction-digits grouping identity if-feature import include input key
		leaf leaf-list length list mandatory max-elements min-elements modifier
		module must namespace notification ordered-by organization output path
		pattern position prefix presence range reference refine require-instance
		revision revision-date rpc status submodule type typedef unique units
		uses value when yang-version yin-element`) {
		yangKeywords[k] = true
	}
}

// yangPiece is a string's or word's text on one line: [start, end) in line
// line. sep is what joins it to the piece before it in the value: "" for
// the next string after a "+", " " for a string's next line.
type yangPiece struct {
	line, start, end int
	sep              string
}

// yangTok is a statement's keyword or argument: an unquoted word, or a
// quoted string's text, line by line.
type yangTok struct {
	text   string // the first piece's text
	pieces []yangPiece
	quoted bool
}

// yangBlock is an open block's statement: its keyword and argument, its
// type statement's argument and the type's enum or bit names, and its
// default statements' values.
type yangBlock struct {
	kw, arg, typ string
	names        []string
	defaults     [][]yangPiece
}

// yangDecls are the names a module declares: its prefixes (its own, its
// imports', a submodule's belongs-to) and its identities.
type yangDecls struct {
	prefixes, imports, identities map[string]bool
}

// typedValue are built-in YANG types whose values are numbers, booleans,
// names from a set or nothing: a default that parses as one is not a
// literal secret (typedOK).
var typedValue = map[string]bool{
	"boolean": true, "empty": true, "enumeration": true, "bits": true, "identityref": true,
	"int8": true, "int16": true, "int32": true, "int64": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "decimal64": true,
}

// typedOK says the default v is a value of block b's built-in type: an
// integer, a decimal, true or false, one of the type's enum names, a set
// of its bit names, or a declared identity (or one an import names).
func typedOK(b yangBlock, v string, d yangDecls) bool {
	v = strings.TrimSpace(v)
	switch b.typ {
	case "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64":
		v = strings.TrimPrefix(v, "-")
		if h, ok := strings.CutPrefix(v, "0x"); ok {
			return h != "" && strings.Trim(h, "0123456789abcdefABCDEF") == ""
		}
		return v != "" && strings.Trim(v, "0123456789") == ""
	case "decimal64":
		i, f, _ := strings.Cut(strings.TrimPrefix(v, "-"), ".")
		return i != "" && strings.Trim(i, "0123456789") == "" && strings.Trim(f, "0123456789") == "" &&
			(f != "" || !strings.Contains(v, "."))
	case "boolean":
		return v == "true" || v == "false"
	case "enumeration":
		return slices.Contains(b.names, v)
	case "bits":
		names := map[string]bool{}
		for _, n := range b.names {
			names[n] = true
		}
		for _, w := range strings.Fields(v) {
			if !names[w] {
				return false
			}
		}
		return true
	case "identityref":
		if pfx, name, ok := strings.Cut(v, ":"); ok {
			return yangIdent(name) && (d.imports[pfx] || (d.prefixes[pfx] && d.identities[name]))
		}
		return d.identities[v]
	}
	return false
}

// yangIdent says s is a YANG identifier.
func yangIdent(s string) bool {
	if s == "" || isDigit(s[0]) || s[0] == '-' || s[0] == '.' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isAlnum(c) && c != '_' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// yangKeyword says a statement's first word is a YANG keyword: one of
// YANG's, or an extension's prefix:name with a prefix the module declares.
func yangKeyword(kw string, d yangDecls) bool {
	if yangKeywords[kw] {
		return true
	}
	pfx, name, ok := strings.Cut(kw, ":")
	return ok && yangIdent(pfx) && yangIdent(name) && d.prefixes[pfx]
}

// yangHits finds the pattern layer's values in a YANG schema, line by line.
// It reads the schema twice: first for the names it declares, then for its
// values.
func yangHits(text string) [][]hit {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	d := yangDecls{prefixes: map[string]bool{}, imports: map[string]bool{}, identities: map[string]bool{}}
	yangWalk(lines, &d, nil)
	out := make([][]hit, len(lines))
	for i, l := range lines {
		out[i] = patternHits(l)
	}
	yangWalk(lines, &d, out)
	return out
}

// yangWalk reads a YANG schema's statements. With out nil it records the
// names the schema declares in d; else it adds the secrets it finds to out.
func yangWalk(lines []string, d *yangDecls, out [][]hit) {
	collect := out == nil
	type key struct {
		col         int
		value, rule string
	}
	seen := make([]map[key]bool, len(lines))
	add := func(i int, hs []hit, shift int) {
		if collect {
			return
		}
		if seen[i] == nil {
			seen[i] = map[key]bool{}
		}
		for _, h := range hs {
			h.col += shift
			k := key{h.col, h.value, h.rule}
			if !seen[i][k] {
				seen[i][k] = true
				out[i] = append(out[i], h)
			}
		}
	}
	// text: a string's or comment's piece of line i, [s, e).
	prose := func(i, s, e int) {
		if s < e && !collect {
			add(i, scanSecrets(lines[i][s:e], false), s)
		}
	}
	// joined scans prefix + the pieces joined, and adds each hit past the
	// prefix to the lines it came from: a hit over several pieces is one
	// hit per piece, each its part of the value.
	joined := func(prefix string, ps []yangPiece) {
		if collect || len(ps) == 0 {
			return
		}
		var b strings.Builder
		b.WriteString(prefix)
		type at struct{ piece, col int }
		origin := make([]at, len(prefix))
		for n := range origin {
			origin[n] = at{-1, 0}
		}
		for k, p := range ps {
			for range len(p.sep) {
				origin = append(origin, at{-1, 0})
			}
			b.WriteString(p.sep)
			b.WriteString(lines[p.line][p.start:p.end])
			for c := p.start; c < p.end; c++ {
				origin = append(origin, at{k, c})
			}
		}
		for _, h := range scanSecrets(b.String(), false) {
			if h.col < len(prefix) {
				continue
			}
			for n := h.col; n < h.col+len(h.value); {
				o := origin[n]
				if o.piece < 0 {
					n++
					continue
				}
				m := n
				for m < h.col+len(h.value) && origin[m].piece == o.piece {
					m++
				}
				p := ps[o.piece]
				add(p.line, []hit{{col: o.col, value: lines[p.line][o.col : o.col+m-n], kind: h.kind, rule: h.rule}}, 0)
				n = m
			}
		}
	}

	var stack []yangBlock
	var stmt []yangTok
	stmtLines := map[int]bool{}
	plainLines := map[int]bool{}
	// end evaluates the statement read so far, ended by ";", "{" (open)
	// or the text's end.
	end := func(open bool) {
		var kw, arg string
		syntax := false
		if len(stmt) > 0 {
			kw = stmt[0].text
			syntax = !stmt[0].quoted && yangKeyword(kw, *d)
			// One argument: only quoted strings joined by "+" may follow.
			for _, t := range stmt[min(2, len(stmt)):] {
				syntax = syntax && t.quoted
			}
		}
		// The argument's pieces, strings joined by "+" with no space.
		var argPieces []yangPiece
		for n, t := range stmt[min(1, len(stmt)):] {
			for k, p := range t.pieces {
				if k == 0 && n > 0 {
					p.sep = ""
				}
				argPieces = append(argPieces, p)
			}
		}
		if len(stmt) > 1 {
			arg = stmt[1].text
		}
		if !syntax {
			// Not a YANG statement: its lines are read as plain text,
			// each once, after the walk (a line can hold many such
			// statements).
			for i := range stmtLines {
				plainLines[i] = true
			}
		} else {
			// Strings joined by "+" on one line are read as one.
			for a := 0; a < len(argPieces); {
				b := a + 1
				for b < len(argPieces) && argPieces[b].line == argPieces[a].line {
					b++
				}
				if b-a > 1 {
					joined("", argPieces[a:b])
				}
				a = b
			}
			var top *yangBlock
			if len(stack) > 0 {
				top = &stack[len(stack)-1]
			}
			switch {
			case collect && kw == "prefix" && (top == nil || top.kw == "module" || top.kw == "submodule" || top.kw == "import" || top.kw == "belongs-to"):
				d.prefixes[arg] = true
				if top != nil && top.kw == "import" {
					d.imports[arg] = true
				}
			case collect && kw == "identity":
				d.identities[arg] = true
			case top == nil || len(stmt) < 2:
			case kw == "default":
				top.defaults = append(top.defaults, argPieces)
			case kw == "type":
				top.typ = arg
			case (kw == "enum" || kw == "bit") && top.kw == "type":
				top.names = append(top.names, arg)
			}
		}
		if open {
			stack = append(stack, yangBlock{kw: kw, arg: arg})
		}
		stmt = stmt[:0]
		clear(stmtLines)
	}

	// closeBlock reads the top block's defaults as it closes: a default is
	// the leaf's value, read as "<leaf>: <value>", so a secret-named leaf's
	// default is a secret, unless it is a value of the leaf's built-in
	// number, boolean or name-set type.
	closeBlock := func() {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var parent *yangBlock
		if len(stack) > 0 {
			parent = &stack[len(stack)-1]
		}
		if b.kw == "type" && parent != nil {
			parent.names = b.names
		}
		name := defaultOwner(b, parent)
		if name == "" {
			return
		}
		for _, v := range b.defaults {
			if typedValue[b.typ] {
				var t strings.Builder
				for _, p := range v {
					t.WriteString(p.sep + lines[p.line][p.start:p.end])
				}
				if typedOK(b, t.String(), *d) {
					continue
				}
			}
			joined(name+": ", v)
		}
	}

	const (
		code = iota
		dquote
		squote
		comment
	)
	state := code
	var strTok yangTok
	// strPiece adds line i's [s, e) to the open string, its leading
	// whitespace dropped on a later line.
	strPiece := func(i, s, e int) {
		sep := ""
		if len(strTok.pieces) > 0 {
			sep = " "
			for s < e && (lines[i][s] == ' ' || lines[i][s] == '\t') {
				s++
			}
		}
		if s < e || len(strTok.pieces) == 0 {
			strTok.pieces = append(strTok.pieces, yangPiece{line: i, start: s, end: e, sep: sep})
		}
	}
	for i, line := range lines {
		pieceStart := 0 // where this line's string or comment piece starts
		for j := 0; j < len(line); j++ {
			c := line[j]
			switch state {
			case code:
				switch {
				case c == ' ' || c == '\t' || c == '+':
				case c == ';':
					stmtLines[i] = true
					end(false)
				case c == '{':
					stmtLines[i] = true
					end(true)
				case c == '}':
					if len(stmt) > 0 {
						end(false)
					}
					if len(stack) > 0 {
						closeBlock()
					}
				case c == '/' && j+1 < len(line) && line[j+1] == '/':
					prose(i, j+2, len(line))
					j = len(line)
				case c == '/' && j+1 < len(line) && line[j+1] == '*':
					state, pieceStart = comment, j+2
					j++
				case c == '"' || c == '\'':
					stmtLines[i] = true
					state, pieceStart = dquote, j+1
					if c == '\'' {
						state = squote
					}
					strTok = yangTok{quoted: true}
				default:
					stmtLines[i] = true
					k := j
					for k < len(line) && !strings.ContainsRune(" \t;{}\"'", rune(line[k])) &&
						!(line[k] == '/' && k+1 < len(line) && (line[k+1] == '/' || line[k+1] == '*')) {
						k++
					}
					stmt = append(stmt, yangTok{text: line[j:k], pieces: []yangPiece{{line: i, start: j, end: k}}})
					j = k - 1
				}
			case dquote, squote:
				if state == dquote && c == '\\' {
					j++
					continue
				}
				if (state == dquote && c == '"') || (state == squote && c == '\'') {
					prose(i, pieceStart, j)
					strPiece(i, pieceStart, j)
					p := strTok.pieces[0]
					strTok.text = lines[p.line][p.start:p.end]
					stmt = append(stmt, strTok)
					state = code
				}
			case comment:
				if c == '*' && j+1 < len(line) && line[j+1] == '/' {
					prose(i, pieceStart, j)
					state = code
					j++
				}
			}
		}
		if state != code {
			prose(i, pieceStart, len(line))
			if state != comment {
				strPiece(i, pieceStart, len(line))
				stmtLines[i] = true
			}
		}
	}
	if (state == dquote || state == squote) && len(strTok.pieces) > 0 {
		p := strTok.pieces[0]
		strTok.text = lines[p.line][p.start:p.end]
		stmt = append(stmt, strTok)
	}
	if len(stmt) > 0 {
		end(false)
	}
	for len(stack) > 0 {
		closeBlock()
	}
	for i := range plainLines {
		add(i, scanSecrets(lines[i], false), 0)
	}
}

// defaultOwner is the name whose value a default statement in block b
// gives: a leaf's, a leaf-list's or a typedef's, or the last node of a
// refine's path or, in a deviate, of its deviation's; else "". A node's
// prefix is dropped.
func defaultOwner(b yangBlock, parent *yangBlock) string {
	node := func(path string) string {
		n := path[strings.LastIndexByte(path, '/')+1:]
		return n[strings.LastIndexByte(n, ':')+1:]
	}
	switch b.kw {
	case "leaf", "leaf-list", "typedef":
		return b.arg
	case "refine":
		return node(b.arg)
	case "deviate":
		if parent != nil && parent.kw == "deviation" {
			return node(parent.arg)
		}
	}
	return ""
}
