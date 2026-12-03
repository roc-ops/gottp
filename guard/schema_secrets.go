package guard

import "strings"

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

// yangTok is a statement's keyword or argument: an unquoted word, or a
// quoted string's text, on one line ([start, end) in line line).
type yangTok struct {
	text           string
	line, start    int
	end            int
	quoted, broken bool // broken: a quoted string over several lines
}

// yangBlock is an open block's statement: its keyword and argument, its
// type statement's argument, and its default statements' values.
type yangBlock struct {
	kw, arg, typ string
	defaults     []yangTok
}

// typedValue are built-in YANG types whose values are numbers, booleans,
// names from a set or nothing: a default of one is not a literal secret.
var typedValue = map[string]bool{
	"boolean": true, "empty": true, "enumeration": true, "bits": true, "identityref": true,
	"int8": true, "int16": true, "int32": true, "int64": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "decimal64": true,
}

// yangHits finds the pattern layer's values in a YANG schema, line by line.
func yangHits(text string) [][]hit {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	out := make([][]hit, len(lines))
	for i, l := range lines {
		out[i] = patternHits(l)
	}
	type key struct {
		col         int
		value, rule string
	}
	seen := make([]map[key]bool, len(lines))
	add := func(i int, hs []hit, shift int) {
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
		if s < e {
			add(i, scanSecrets(lines[i][s:e], false), s)
		}
	}

	var stack []yangBlock
	var stmt []yangTok
	stmtLines := map[int]bool{}
	// end evaluates the statement read so far, ended by ";", "{" (open)
	// or the text's end.
	end := func(open bool) {
		var kw, arg string
		syntax := false
		if len(stmt) > 0 {
			kw = stmt[0].text
			syntax = !stmt[0].quoted && (yangKeywords[kw] || strings.Contains(kw, ":"))
			// One argument: only quoted strings joined by "+" may follow.
			for _, t := range stmt[min(2, len(stmt)):] {
				syntax = syntax && t.quoted
			}
		}
		if len(stmt) > 1 {
			arg = stmt[1].text
		}
		if !syntax {
			// Not a YANG statement: read its lines as plain text.
			for i := range stmtLines {
				add(i, scanSecrets(lines[i], false), 0)
			}
		} else if len(stack) > 0 && len(stmt) > 1 {
			top := &stack[len(stack)-1]
			switch kw {
			case "default":
				top.defaults = append(top.defaults, stmt[1])
			case "type":
				top.typ = arg
			}
		}
		if open {
			stack = append(stack, yangBlock{kw: kw, arg: arg})
		}
		stmt = stmt[:0]
		clear(stmtLines)
	}

	// closeBlock reads a closed block's defaults: a default is the leaf's
	// value, read as "<leaf>: <value>", so a secret-named leaf's default is
	// a secret, unless the leaf's type is a number, boolean or set of names.
	closeBlock := func(b yangBlock) {
		name := defaultOwner(b)
		if name == "" || typedValue[b.typ] {
			return
		}
		for _, v := range b.defaults {
			if v.broken {
				continue
			}
			prefix := name + ": "
			for _, h := range scanSecrets(prefix+v.text, false) {
				if h.col >= len(prefix) {
					h.col += v.start - len(prefix)
					add(v.line, []hit{h}, 0)
				}
			}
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
						closeBlock(stack[len(stack)-1])
						stack = stack[:len(stack)-1]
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
					strTok = yangTok{quoted: true, line: i, start: j + 1}
				default:
					stmtLines[i] = true
					k := j
					for k < len(line) && !strings.ContainsRune(" \t;{}\"'", rune(line[k])) &&
						!(line[k] == '/' && k+1 < len(line) && (line[k+1] == '/' || line[k+1] == '*')) {
						k++
					}
					stmt = append(stmt, yangTok{text: line[j:k], line: i, start: j, end: k})
					j = k - 1
				}
			case dquote, squote:
				if state == dquote && c == '\\' {
					j++
					continue
				}
				if (state == dquote && c == '"') || (state == squote && c == '\'') {
					prose(i, pieceStart, j)
					if strTok.line == i {
						strTok.text, strTok.end = line[strTok.start:j], j
					} else {
						strTok.broken = true
					}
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
				stmtLines[i] = true
			}
		}
	}
	if state == dquote || state == squote {
		strTok.broken = true
		stmt = append(stmt, strTok)
	}
	if len(stmt) > 0 {
		end(false)
	}
	for k := len(stack) - 1; k >= 0; k-- {
		closeBlock(stack[k])
	}
	return out
}

// defaultOwner is the name whose value a default statement in block b
// gives: a leaf's, a leaf-list's or a typedef's, or the last node of a
// refine's path; else "".
func defaultOwner(b yangBlock) string {
	switch b.kw {
	case "leaf", "leaf-list", "typedef":
		return b.arg
	case "refine":
		return b.arg[strings.LastIndexByte(b.arg, '/')+1:]
	}
	return ""
}
