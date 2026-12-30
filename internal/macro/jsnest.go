package macro

import (
	"fmt"
	"math"
	"unicode"
	"unicode/utf8"
)

// JSSourceNest is gottp's limit of how deeply JavaScript source may nest
// for goja to compile it: a macro's source, and a string a macro passes
// to eval, Function or another of goja's compile paths (#975). goja's
// parser and compiler recurse on Go's stack, a level of nesting at a
// time, and past about 480,000 nested brackets (or a few million
// operators in one expression) they overflowed it: a fatal error that
// ended the host process, whatever the macro limits and with or without
// the Sandbox.
//
// Each bracket ((, [, {, and a template's ${) still open counts 2, and
// each name, literal or operator in one unbroken expression or
// statement chain counts 1: a comma, a semicolon, a closing bracket or
// a line where a statement ends starts the count again at its
// bracket's. The limit is 200,000, a nesting of 100,000 brackets: at
// most about a quarter of Go's 1 GB stack, measured for the deepest
// shapes (arrows, functions, classes, objects, templates). A regular
// expression literal's groups open at once count 1 each (goja's regular
// expression parser recurses a group at a time, and overflowed the
// stack at a few million). A source that nests deeper fails with a loud
// error naming this limit.
//
// A source shorter than JSSourceNest/2 bytes can't reach it (no byte
// counts more than 2), so it isn't scanned: the check costs nothing for
// a source of usual size.
var JSSourceNest = 200_000

// sourceNestError is the error of a source that nests past
// JSSourceNest, at byte offset at.
func sourceNestError(at int) error {
	return &limitError{fmt.Sprintf("JavaScript source nested too deeply for gottp to compile, at byte %d (gottp's limit: %d nested brackets, JSSourceNest; each name or operator in one unbroken expression counts half a bracket)", at, JSSourceNest/2), ErrLimit}
}

// jsSourceNest reports the byte offset where src first nests past
// JSSourceNest, or -1 when it doesn't (see JSSourceNest). It is two
// passes over src. The first, jsSourceNestScan, is a lexer: it skips
// strings, comments, template text and regular expression literals, so
// a bracket inside one doesn't count, and it tells a regular expression
// from a division by what goja's parser reads next, as closely as it
// can (see ctxStmt). Where it reads a / or } other than goja does, it
// can read code as text and miss what nests there; so the second,
// jsShadowNest, which reads src every way at once and needs no such
// choice, counts everything goja's parser and compiler recurse on
// (brackets, regular expression literals, and the chains of names and
// operators between them) never below what goja nests, whatever it
// reads (PR #997 rounds 11 and 12). Nothing is counted by the lexer
// alone: it only refuses sooner.
func jsSourceNest(src string) int {
	at, _ := jsSourceNestDead(src)
	return at
}

// jsSourceNestDead is jsSourceNest, and whether its second pass ended
// at the byte it reports because no reading of src went on past it.
func jsSourceNestDead(src string) (int, bool) {
	if len(src) < JSSourceNest/2 {
		return -1, false
	}
	if at := jsSourceNestScan(src, nil); at >= 0 {
		return at, false
	}
	s := shadowNest(src, nil, int64(JSSourceNest))
	return s.at, s.dead
}

// jsSourceCheck is the error of a source gottp refuses before goja
// compiles it, or nil: one that nests past JSSourceNest, or one that
// jsShadowNest can't read past a byte in any way goja's lexer may (no
// reading goes on there, so goja can't parse it either, and the pass
// can't count what follows: it is refused rather than run uncounted).
func jsSourceCheck(src string) error {
	at, dead := jsSourceNestDead(src)
	switch {
	case dead:
		return sourceUnreadError(at)
	case at >= 0:
		return sourceNestError(at)
	}
	return nil
}

// sourceUnreadError is the error of a source that jsShadowNest can't
// read past byte offset at.
func sourceUnreadError(at int) error {
	return &limitError{fmt.Sprintf("JavaScript source gottp can't read past byte %d as goja's parser would, so can't check how deeply it nests (JSSourceNest); goja can't parse it either", at), ErrLimit}
}

// jsSourceNestScan is jsSourceNest's pass over src, whatever its
// length; onRegexp, when it isn't nil, gets the offset of each regular
// expression literal the pass reads (a test checks them against goja's
// parser).
func jsSourceNestScan(src string, onRegexp func(at int)) int {
	const (
		bracket = 2
		token   = 1
	)
	var (
		stack []jsFrame
		cost  int64
		limit = int64(JSSourceNest)
		// last is the kind of the previous token, for the count: whether
		// a line break after it can end a statement.
		last    = lastNone
		lastCtl bool // the previous token was if, while, for or with
		newline bool // a line break since the previous token
		// ctx is what goja's parser reads next (jsCtx): whether a / is a
		// regular expression or a division, and a { a block or an object.
		ctx = ctxStmt
		// prev is what the previous token leaves for the next one.
		prev jsPrev
		// fn is a function keyword whose ( hasn't come yet, at depth
		// fnDepth; classes are class keywords whose { hasn't.
		fn      jsFn
		fnOn    bool
		fnDepth int
		classes []jsClass
		// restricted: the previous token was return, yield, break,
		// continue or throw, after which a line break ends the statement.
		restricted bool
		// noASI: the previous token was function, function's * or class,
		// which a line break after doesn't end.
		noASI bool
		// caseOpen: a case or default whose : hasn't come yet.
		caseOpen bool
		// named, postfix: the previous token was jsPrev.name or
		// jsPrev.postfix.
		named, postfix bool
		// decls are the depths of var, let and const statements still
		// being read (not in a for's head), innermost last: a , at that
		// depth names the next variable.
		decls []int
		// dos are the depths of do statements whose while hasn't come.
		dos []int
		// concise are the arrow functions whose body is an expression,
		// still being read, innermost last.
		concise []jsConcise
		// rootTernary counts the ? of conditionals not yet at their :,
		// outside any bracket.
		rootTernary int
	)
	top := func() *jsFrame {
		if n := len(stack); n > 0 {
			return &stack[n-1]
		}
		return nil
	}
	ternary := func() *int {
		if f := top(); f != nil {
			return &f.ternary
		}
		return &rootTernary
	}
	// stmtList reports whether the innermost bracket holds statements.
	stmtList := func() bool {
		f := top()
		return f == nil || f.kind.statements()
	}
	// keyPart reports whether the innermost bracket is an object literal
	// or a class body, at a property's name rather than its value.
	keyPart := func() *jsFrame {
		if f := top(); f != nil && (f.kind == frameObject || f.kind.class()) && !f.value {
			return f
		}
		return nil
	}
	// flags are whether yield and await are keywords here.
	flags := func() (gen, async bool) {
		d := len(stack)
		if k := len(concise); k > 0 && concise[k-1].depth == d {
			return concise[k-1].gen, concise[k-1].async
		}
		if f := top(); f != nil {
			return f.gen, f.async
		}
		return false, false
	}
	// endConcise ends the arrow functions whose expression body ends at
	// the current depth.
	endConcise := func() {
		d := len(stack)
		for k := len(concise); k > 0 && concise[k-1].depth >= d; k-- {
			concise = concise[:k-1]
		}
	}
	// endDecl ends the declarations at depth d and deeper.
	endDecl := func(d int) {
		for len(decls) > 0 && decls[len(decls)-1] >= d {
			decls = decls[:len(decls)-1]
		}
	}
	// declare starts a var, let or const declaration (not in a for's
	// head, where no line break ends it).
	declare := func() bool {
		if f := top(); f == nil || f.kind != frameCtl {
			decls = append(decls, len(stack))
			return true
		}
		return false
	}
	reset := func() {
		if n := len(stack); n > 0 {
			cost = stack[n-1].base
		} else {
			cost = 0
		}
	}
	add := func(w int64) bool {
		cost += w
		return cost > limit
	}
	n := len(src)
	i := 0
	if n >= 2 && src[0] == '#' && src[1] == '!' {
		i = jsLineEnd(src, i)
	}
	// startTok begins a token of kind k at i: a line break before it
	// ends the statement where the previous token can end one and this
	// one can't go on from it (automatic semicolon insertion, roughly).
	// For ctx, it does what goja does: after a line break, a token that
	// can't go on from an expression's end starts a statement, and so
	// does any token after return, yield, break, continue or throw.
	startTok := func(k int, word string) {
		if newline && last == lastEnd && startsStatement(k, word) {
			reset()
		}
		if newline && !noASI {
			switch {
			case restricted || named && word != "=" ||
				ctx == ctxEnd && stmtList() && startsStatement(k, word) && (word != "`" || postfix):
				ctx = ctxStmt
				endConcise()
				endDecl(len(stack))
			case ctx == ctxEnd && (k == kindWord && word != "in" && word != "instanceof" ||
				k == kindLiteral && word != "`" || word == "#"):
				// A class field's value ends at a line break before the
				// next member (a name, a string or number or #, not in,
				// instanceof or a template that tags it; * multiplies).
				if f := top(); f != nil && f.kind.class() && f.value {
					f.value, f.keyGen, f.keyAsync = false, false, 0
					ctx = ctxExpr
				}
			}
		}
		newline = false
	}
	for i < n {
		c := src[i]
		switch {
		case c == '\n' || c == '\r':
			newline = true
			i++
			continue
		case c == ' ' || c == '\t' || c == '\v' || c == '\f':
			i++
			continue
		case c >= 0x80:
			// U+2028 and U+2029 end a line; other spaces (U+00A0,
			// U+FEFF, Zs) separate tokens as a space does.
			if r, size := utf8.DecodeRuneInString(src[i:]); jsSpace(r) {
				newline = newline || r == 0x2028 || r == 0x2029
				i += size
				continue
			}
		case c == '/' && i+1 < n && src[i+1] == '/':
			i = jsLineEnd(src, i)
			continue
		case c == '/' && i+1 < n && src[i+1] == '*':
			i += 2
			for i < n && !(src[i] == '*' && i+1 < n && src[i+1] == '/') {
				if jsLineTerminatorAt(src, i) > 0 {
					newline = true
				}
				i++
			}
			i += 2
			continue
		}
		at := i
		nl := newline
		p := prev
		prev = jsPrev{}
		if p.arrow && c != '{' {
			// An arrow function's body is an expression: goja reads it
			// with yield and await as the arrow sets them.
			gen, async := flags()
			if p.arrowAsync != async {
				gen, async = false, p.arrowAsync
			}
			concise = append(concise, jsConcise{depth: len(stack), ternary: *ternary(), gen: gen, async: async})
		}
		restricted, noASI, named, postfix = p.restricted, p.function || p.class, p.name, p.postfix
		if ctx == ctxStmt && c != ',' {
			// A statement starts: the declaration before it is over (a ,
			// after an arrow function's {} body goes on with it).
			endDecl(len(stack))
		}
		if fnOn && !(c == '(' || c == '*' || jsIdentStart(c)) {
			fnOn = false
		}
		switch {
		case c == '"' || c == '\'':
			startTok(kindLiteral, "")
			i = skipQuoted(src, i)
			last, lastCtl = lastEnd, false
			ctx = ctxEnd
			if add(token) {
				return at
			}
		case c == '`':
			startTok(kindLiteral, "`")
			var open bool
			i, open = skipTemplate(src, i+1)
			if open {
				gen, async := flags()
				stack = append(stack, jsFrame{open: '`', restore: cost, base: cost + bracket, kind: frameTemplate, gen: gen, async: async})
				if add(bracket) {
					return at
				}
				last, lastCtl = lastNone, false
				ctx = ctxExpr
				continue
			}
			last, lastCtl = lastEnd, false
			ctx = ctxEnd
			if add(token) {
				return at
			}
		case c == '(' || c == '[' || c == '{':
			startTok(kindOpen, "")
			gen, async := flags()
			fr := jsFrame{open: c, restore: cost, base: cost + bracket, ctrlHead: c == '(' && lastCtl, gen: gen, async: async}
			inner := ctxExpr
			switch c {
			case '(':
				switch kp := keyPart(); {
				case fnOn && fnDepth == len(stack):
					fr.kind, fr.fn = frameParams, fn
					fr.gen, fr.async = fn.gen, fn.async
				case kp != nil:
					// A method's parameters: async and * before its name
					// make it async or a generator.
					asyncs := kp.keyAsync
					if p.asyncWord {
						asyncs-- // async( names the method
					}
					fr.kind, fr.fn = frameParams, jsFn{body: frameMethod, gen: kp.keyGen, async: asyncs > 0}
					fr.gen, fr.async = fr.fn.gen, fr.fn.async
				case p.ctl:
					fr.kind, fr.forHead, fr.doWhile = frameCtl, p.forWord, p.doWhile
				default:
					fr.kind, fr.asyncParen = frameParen, p.asyncWord && !nl
				}
				fnOn = false
			case '[':
				fr.kind = frameIndex
				if p.let {
					declare() // let [a] = ...
				}
			case '{':
				d := len(stack)
				if p.let {
					declare() // let {a} = ...
				}
				kp := keyPart()
				switch {
				case p.hasBody:
					fr.kind, fr.gen, fr.async = p.body.body, p.body.gen, p.body.async
				case p.arrow:
					fr.kind, fr.gen, fr.async = frameArrow, false, p.arrowAsync
				case len(classes) > 0 && classes[len(classes)-1].depth == d && ctx == ctxEnd:
					fr.kind = classes[len(classes)-1].kind
					classes = classes[:len(classes)-1]
				case kp != nil && kp.kind.class() && p.static:
					fr.kind, fr.gen, fr.async = frameMethod, false, false // a static block
				case ctx == ctxStmt:
					fr.kind = frameBlock
				case ctx == ctxExpr || p.let:
					fr.kind = frameObject
				case nl && stmtList():
					// A line break ended the statement: this is a block,
					// and an arrow's expression body before it is over.
					endConcise()
					fr.kind = frameBlock
					fr.gen, fr.async = flags()
				default:
					fr.kind = frameObject
				}
				if fr.kind == frameObject {
					inner = ctxExpr
				} else if fr.kind.class() {
					inner = ctxExpr
				} else {
					inner = ctxStmt
				}
			}
			stack = append(stack, fr)
			i++
			last, lastCtl = lastNone, false
			ctx = inner
			if add(bracket) {
				return at
			}
		case c == ')' || c == ']' || c == '}':
			newline = false
			i++
			k := len(stack)
			if k == 0 {
				// Unbalanced: goja rejects it; count it as a token.
				last, lastCtl = lastEnd, false
				ctx = ctxEnd
				if add(token) {
					return at
				}
				continue
			}
			f := stack[k-1]
			stack = stack[:k-1]
			cost = f.restore
			for len(classes) > 0 && classes[len(classes)-1].depth > len(stack) {
				classes = classes[:len(classes)-1]
			}
			endDecl(len(stack) + 1)
			for len(dos) > 0 && dos[len(dos)-1] > len(stack) {
				dos = dos[:len(dos)-1]
			}
			if fnOn && fnDepth > len(stack) {
				fnOn = false
			}
			for k := len(concise); k > 0 && concise[k-1].depth > len(stack); k-- {
				concise = concise[:k-1]
			}
			if f.open == '`' && c == '}' {
				// The end of a template's ${...}: the template goes on.
				var open bool
				i, open = skipTemplate(src, i)
				if open {
					stack = append(stack, jsFrame{open: '`', restore: cost, base: cost + bracket, kind: frameTemplate, gen: f.gen, async: f.async})
					if add(bracket) {
						return at
					}
					last, lastCtl = lastNone, false
					ctx = ctxExpr
					continue
				}
			}
			last, lastCtl = lastEnd, false
			if f.ctrlHead {
				// if (...), while (...), for (...), with (...): the
				// statement after it is inside it, whatever line it is on.
				last = lastNone
			}
			ctx = ctxEnd
			switch f.kind {
			case frameCtl:
				ctx, prev.stmtBody = ctxStmt, !f.doWhile
			case frameParams:
				prev.body, prev.hasBody = f.fn, true
			case frameParen:
				prev.closeAsync = f.asyncParen
			case frameBlock, frameFuncDecl, frameClassDecl, frameArrow:
				// A statement ends: a / after it starts a regular
				// expression. (An arrow function's body ends its
				// expression too: only a line break can follow it, and
				// then a statement.)
				ctx = ctxStmt
			case frameMethod:
				if kp := top(); kp != nil {
					kp.keyGen, kp.keyAsync = false, 0
				}
			}
			if add(token) {
				return at
			}
		case c == ',' || c == ';':
			newline = false
			i++
			reset()
			if d := len(decls); d > 0 && decls[d-1] == len(stack) {
				if c == ',' && *ternary() == 0 {
					prev.binding = true // var a = 1, b
				} else if c == ';' {
					decls = decls[:d-1]
				}
			}
			last, lastCtl = lastNone, false
			ctx = ctxExpr
			if f := top(); f != nil && (f.kind == frameObject || f.kind.class() && c == ';') {
				// The next property's name. (goja reads a class field's
				// value as an expression: a comma goes on with it.)
				f.value, f.keyGen, f.keyAsync = false, false, 0
			}
			if c == ';' {
				if stmtList() {
					ctx = ctxStmt
				}
				*ternary() = 0
			}
			endConcise()
		case jsIdentStart(c):
			j := identEnd(src, i)
			word := src[i:j]
			startTok(kindWord, word)
			i = j
			ctl, ends := jsKeyword(word)
			if ends {
				last = lastEnd
			} else {
				last = lastNone
			}
			lastCtl = ctl
			at0 := ctx
			ctx = ctxEnd
			gen, async := flags()
			if p.binding || p.let && declare() || p.breakWord && !nl {
				prev.name = true // goja's let declares before any word
			}
			switch kp := keyPart(); {
			case p.dot:
				// A property's name, whatever the word.
			case kp != nil:
				// A property's or a member's name, or a word before one.
				switch word {
				case "async":
					kp.keyAsync++
					prev.asyncWord = true
				case "static":
					prev.static = true
				}
			default:
				switch word {
				case "if", "while", "with", "switch":
					prev.ctl = true
					if d := len(dos); word == "while" && d > 0 && dos[d-1] == len(stack) && at0 == ctxStmt && !p.stmtBody {
						// The while that ends do's body, not a loop's head.
						dos, prev.doWhile = dos[:d-1], true
					}
				case "for":
					prev.ctl, prev.forWord = true, true
				case "catch":
					prev.ctl = true
					ctx = ctxStmt // catch { (no binding) is a block
				case "await":
					if p.forWord {
						prev.ctl, prev.forWord = true, true // for await (
					}
					if async {
						ctx = ctxExpr
					}
				case "yield":
					if gen {
						ctx, prev.restricted = ctxExpr, true
					}
				case "return", "throw", "break", "continue":
					ctx, prev.restricted = ctxExpr, true
					prev.breakWord = word == "break" || word == "continue"
				case "do", "else":
					ctx, prev.stmtBody = ctxStmt, true
					if word == "do" {
						dos = append(dos, len(stack))
					}
				case "try", "finally", "debugger":
					ctx = ctxStmt
				case "default":
					caseOpen = caseOpen || at0 == ctxStmt
				case "typeof", "void", "delete", "new", "in", "instanceof", "case", "extends", "var", "const", "import", "export":
					ctx = ctxExpr
					caseOpen = caseOpen || word == "case" && at0 == ctxStmt
					if word == "var" || word == "const" {
						prev.binding = declare()
					}
				case "of":
					if f := top(); f != nil && f.kind == frameCtl && f.forHead && at0 == ctxEnd {
						ctx = ctxExpr // for (x of ...)
					}
				case "let":
					// let where a statement starts in a list declares: {
					// after it, on whatever line, is a pattern. As the
					// body of if, a label and so on, it is a name.
					prev.let = at0 == ctxStmt && !p.stmtBody
				case "function":
					body := frameFuncExpr
					stmt := at0 == ctxStmt
					fasync := p.asyncWord && !nl
					if fasync {
						stmt = p.asyncStmt
					}
					if stmt {
						body = frameFuncDecl
					}
					fn, fnOn, fnDepth = jsFn{body: body, async: fasync}, true, len(stack)
					prev.function = true
				case "class":
					kind := frameClassExpr
					if at0 == ctxStmt {
						kind = frameClassDecl
					}
					classes = append(classes, jsClass{depth: len(stack), kind: kind})
					prev.class = true
				case "async":
					prev.asyncWord, prev.asyncStmt = true, at0 == ctxStmt
				default:
					prev.identAsync = p.asyncWord && !nl
				}
			}
			if add(token) {
				return at
			}
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			startTok(kindLiteral, "")
			// goja's number takes ASCII only, and ends just past a
			// BigInt's n (1nin is 1n in).
			j := i + 1
			for j < n && src[j-1] != 'n' && (jsIdentPart(src[j]) && src[j] < 0x80 && src[j] != '\\' || src[j] == '.' ||
				(src[j] == '+' || src[j] == '-') && (src[j-1] == 'e' || src[j-1] == 'E')) {
				j++
			}
			i = j
			last, lastCtl = lastEnd, false
			ctx = ctxEnd
			if add(token) {
				return at
			}
		case c == '/' && (ctx != ctxEnd || p.name && newline):
			// A regular expression literal, where goja's parser reads
			// an expression (jsCtx). goja's regular expression parser
			// recurses a group at a time too, and regexp2 a group or a
			// class subtracted from a class: each open at once, by the
			// reading that nests it more (regexpDepth), counts 1 while
			// the literal is read.
			startTok(kindLiteral, "")
			if onRegexp != nil {
				onRegexp(at)
			}
			var groups int64
			i, groups = skipRegexp(src, i+1)
			last, lastCtl = lastEnd, false
			ctx = ctxEnd
			if add(token + groups) {
				return at
			}
			cost -= groups
		default:
			op := jsPunctuator(src[i:])
			if op == "?." && i+2 < n && src[i+2] >= '0' && src[i+2] <= '9' {
				op = "?" // a ? b?.5:1 is a conditional
			}
			startTok(kindOp, op)
			i += len(op)
			last, lastCtl = lastNone, false
			if op == "++" || op == "--" {
				last = lastEnd
			}
			at0 := ctx
			ctx = ctxExpr
			kp := keyPart()
			switch op {
			case "=>":
				prev.arrow, prev.arrowAsync = true, p.closeAsync || p.identAsync
			case ".", "?.", "#":
				prev.dot = true
			case "?":
				*ternary()++
			case ":":
				t := ternary()
				switch {
				case kp != nil && kp.kind == frameObject:
					kp.value = true
				case *t > 0:
					*t--
					for k := len(concise); k > 0 && concise[k-1].depth == len(stack) && concise[k-1].ternary > *t; k-- {
						concise = concise[:k-1]
					}
				case stmtList():
					ctx = ctxStmt // a label, or a case's or default's :
					prev.stmtBody, caseOpen = !caseOpen, false
				}
			case "++", "--":
				if at0 == ctxEnd && !nl {
					ctx = ctxEnd // postfix
					prev.postfix = true
				}
			case "*":
				if p.function && fnOn {
					fn.gen = true
					prev.function = true
				}
				if kp != nil {
					kp.keyGen = true
				}
			case "=", "...":
				if kp != nil {
					kp.value = true
				}
			}
			if add(token) {
				return at
			}
		}
	}
	return -1
}

// What goja's parser reads after a token, for jsSourceNest: it decides
// whether a / starts a regular expression literal or divides, and
// whether a { opens a block or an object literal. goja's lexer reads /
// as division, and its parser reads it again as a regular expression
// only where an expression starts (parsePrimaryExpression); so it is the
// parser's place that decides, as it is here. The places follow goja's
// rules: a block's } ends a statement, and an expression's } an operand;
// a name after ., ?. or # is an operand, never a keyword; let declares
// only at a statement list's start before a name, [ or {; of, yield,
// await and async are names where goja reads them as names; ++ and --
// are postfix after an operand on the same line; a line break after a
// declared name, a break or continue label, a restricted production's
// word (return, throw, yield, ...) or a postfix ++ ends the statement;
// the ) of if, while, for, with, switch, catch and a do's while starts a
// statement; a class field ends at a line break before a name, # or a
// literal; and a concise arrow body ends at the token that ends its
// expression.
const (
	ctxStmt = iota // a statement: / starts a regular expression, { a block
	ctxExpr        // an expression: / starts a regular expression, { an object
	ctxEnd         // after an operand: / divides
)

// jsFrameKind is what a bracket jsSourceNest has open is.
type jsFrameKind uint8

const (
	frameParen     jsFrameKind = iota // ( of an expression
	frameCtl                          // ( of if, while, for, with, switch or catch
	frameParams                       // ( of a function's or a method's parameters
	frameIndex                        // [
	frameTemplate                     // a template's ${
	frameObject                       // { of an object literal (or pattern)
	frameBlock                        // { of a block or a switch's body
	frameFuncDecl                     // { of a function declaration's body
	frameFuncExpr                     // { of a function expression's body
	frameArrow                        // { of an arrow function's body
	frameMethod                       // { of a method's body or a class's static block
	frameClassDecl                    // { of a class declaration's body
	frameClassExpr                    // { of a class expression's body
)

// statements reports whether the bracket holds statements.
func (k jsFrameKind) statements() bool {
	switch k {
	case frameBlock, frameFuncDecl, frameFuncExpr, frameArrow, frameMethod:
		return true
	}
	return false
}

// class reports whether the bracket is a class's body.
func (k jsFrameKind) class() bool {
	return k == frameClassDecl || k == frameClassExpr
}

// jsFn is a function whose body hasn't opened yet: its body's kind,
// and whether it is a generator (yield is a keyword in it) and async
// (await is).
type jsFn struct {
	body       jsFrameKind
	gen, async bool
}

// jsFrame is a bracket jsSourceNest has open.
type jsFrame struct {
	open     byte  // '(', '[', '{' or '`' (a template's ${)
	restore  int64 // the cost before the bracket opened
	base     int64 // the cost just inside it, where a comma resets it
	ctrlHead bool  // the ( of if, while, for or with: its statement nests
	kind     jsFrameKind
	// gen and async: yield and await are keywords inside it.
	gen, async bool
	// ternary counts the ? of conditionals inside it not yet at their :.
	ternary int
	// value: an object literal or class body is at a property's value
	// (after its : or =), not at its name; keyGen and keyAsync are the *
	// and async before a method's name.
	value    bool
	keyGen   bool
	keyAsync int
	forHead  bool // a for's (: of in it can be a keyword
	doWhile  bool // the ( of do ... while (: no body after it
	// asyncParen: the ( follows async, and so can be an async arrow
	// function's parameters.
	asyncParen bool
	fn         jsFn // frameParams: the function whose parameters these are
}

// jsClass is a class keyword whose body hasn't opened yet, at depth.
type jsClass struct {
	depth int
	kind  jsFrameKind
}

// jsConcise is an arrow function whose body is an expression, opened at
// depth with ternary ? open: yield and await are keywords in it as gen
// and async say.
type jsConcise struct {
	depth, ternary int
	gen, async     bool
}

// jsPrev is what a token leaves for the next one to read.
type jsPrev struct {
	arrow, arrowAsync bool // => (of an async arrow function)
	dot               bool // . ?. or #: a name follows
	asyncWord         bool // the word async
	asyncStmt         bool // ... where a statement starts
	identAsync        bool // a name after async: async x => ...
	closeAsync        bool // the ) of a ( after async
	static            bool // static, in a class's body
	ctl, forWord      bool // if, while, for, with, switch, catch (for, for await)
	restricted        bool // return, yield, break, continue, throw
	let               bool // let that declares
	binding           bool // var, let, const or a declaration's ,
	breakWord         bool // break or continue
	postfix           bool // a postfix ++ or --, which a template can't tag
	doWhile           bool // the while that ends a do statement
	// name: a variable's name in a declaration, or break's or
	// continue's label. Nothing on the next line goes on from it but =
	// or ,: a / there starts a statement, so a regular expression.
	name bool
	// stmtBody: a statement starts that is the body of if, for, while,
	// with, do, else or a label, where let can't declare.
	stmtBody bool
	function bool // function or function*
	class    bool // class
	body     jsFn // the ) of a function's parameters ...
	hasBody  bool // ... when this is set
}

// What the previous token was, for jsSourceNest: one that can end an
// expression (a name, a literal, a closing bracket) or not.
const (
	lastNone = iota
	lastEnd
)

// Token kinds for startsStatement.
const (
	kindWord = iota
	kindLiteral
	kindOpen
	kindOp
)

// startsStatement reports whether a token of kind k (word, its text)
// after a line break, after a token that can end an expression, begins
// a new statement rather than going on with the expression: a name or a
// literal does, but not a keyword that only goes on (in, instanceof,
// else, catch, finally), an operator, ( or [ (a call, an index).
func startsStatement(k int, word string) bool {
	switch k {
	case kindLiteral:
		return true
	case kindWord:
		switch word {
		case "in", "instanceof", "else", "catch", "finally", "of":
			return false
		}
		return true
	case kindOp:
		return word == "!" || word == "~"
	}
	// ( [ {: a call, an index or a block; { starts a statement, but a
	// bracket counts on its own anyway.
	return false
}

// jsKeyword reports whether word is one whose ( heads a nested
// statement (ctl: if, while, for, with), and whether it can end an
// expression (ends: a name, this, null, true, false, super; not another
// reserved word).
func jsKeyword(word string) (ctl, ends bool) {
	switch word {
	case "if", "while", "for", "with":
		return true, false
	case "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do",
		"else", "export", "extends", "finally", "function", "import", "in", "instanceof", "new", "return",
		"switch", "throw", "try", "typeof", "var", "void", "yield", "let", "await", "of":
		return false, false
	}
	return false, true
}

// jsSpace reports whether r, past ASCII, is white space or a line
// terminator to goja's lexer: its skipWhiteSpace takes U+FEFF and any
// rune unicode.IsSpace takes (U+0085, U+00A0, the Zs spaces, U+2028
// and U+2029), whatever the spec says.
func jsSpace(r rune) bool {
	return r == 0xFEFF || unicode.IsSpace(r)
}

// identEnd returns the offset just past the name (or keyword) at i: a
// \u{...} escape in it is part of it.
func identEnd(src string, i int) int {
	for i < len(src) {
		c := src[i]
		if c == '\\' && i+2 < len(src) && src[i+1] == 'u' && src[i+2] == '{' {
			i += 3
			for i < len(src) && src[i] != '}' && jsIdentPart(src[i]) && src[i] < 0x80 {
				i++
			}
			if i < len(src) && src[i] == '}' {
				i++
			}
			continue
		}
		if c < 0x80 {
			if !jsIdentPart(c) {
				return i
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		if jsSpace(r) {
			return i
		}
		i += size
	}
	return i
}

func jsIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c == '\\' || c >= 0x80
}

func jsIdentPart(c byte) bool {
	return jsIdentStart(c) || c >= '0' && c <= '9'
}

// jsPunctuators are JavaScript's punctuators longer than one character,
// longest first.
var jsPunctuators = []string{
	">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=",
	"&=", "|=", "^=", "**", "<<", ">>",
}

// jsPunctuator is the punctuator s starts with (one character, if none
// longer matches).
func jsPunctuator(s string) string {
	for _, p := range jsPunctuators {
		if len(s) >= len(p) && s[:len(p)] == p {
			return p
		}
	}
	return s[:1]
}

// jsLineTerminatorAt is the size of the line terminator at src[i] (LF,
// CR, U+2028 or U+2029, as goja's lexer ends a line), or 0.
func jsLineTerminatorAt(src string, i int) int {
	switch src[i] {
	case '\n', '\r':
		return 1
	case 0xE2:
		if i+2 < len(src) && src[i+1] == 0x80 && (src[i+2] == 0xA8 || src[i+2] == 0xA9) {
			return 3
		}
	}
	return 0
}

// jsLineEnd is the offset of the first line terminator at or after i
// (jsLineTerminatorAt), or len(src): where a // comment ends.
func jsLineEnd(src string, i int) int {
	for i < len(src) && jsLineTerminatorAt(src, i) == 0 {
		i++
	}
	return i
}

// skipQuoted returns the offset just past the string literal at i.
func skipQuoted(src string, i int) int {
	q := src[i]
	i++
	for i < len(src) {
		switch src[i] {
		case q:
			return i + 1
		case '\\':
			i += 2
			continue
		case '\n', '\r':
			return i // unterminated: goja rejects it
		}
		i++
	}
	return i
}

// skipTemplate scans template text from i (just past ` or a ${...}'s
// }): it returns the offset past the closing `, or, open true, past a
// ${ that starts a substitution.
func skipTemplate(src string, i int) (int, bool) {
	for i < len(src) {
		switch src[i] {
		case '`':
			return i + 1, false
		case '\\':
			i += 2
			continue
		case '$':
			if i+1 < len(src) && src[i+1] == '{' {
				return i + 2, true
			}
		}
		i++
	}
	return i, false
}

// skipRegexp returns the offset just past the regular expression
// literal whose body starts at i, and the most groups or subtracted classes open
// at once in it (regexpDepth).
func skipRegexp(src string, i int) (int, int64) {
	start := i
	class := false
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
			continue
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				most, _ := regexpDepth(src[start:i], math.MaxInt)
				i++
				// goja takes flags only from a name right after the /
				// that isn't a keyword: /b/in x is /b/ in x.
				if i < len(src) && jsIdentStart(src[i]) && src[i] != '\\' {
					if r, _ := utf8.DecodeRuneInString(src[i:]); !jsSpace(r) {
						if j := identEnd(src, i); src[i:j] != "in" && src[i:j] != "instanceof" {
							i = j
						}
					}
				}
				return i, int64(most)
			}
		case '\n', '\r', 0xE2:
			if jsLineTerminatorAt(src, i) > 0 {
				return i, 0 // unterminated: goja rejects it
			}
		}
		i++
	}
	return i, 0
}
