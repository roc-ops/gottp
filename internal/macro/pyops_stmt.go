package macro

import (
	"fmt"
	"strings"

	"go.starlark.net/starlark"
)

// More Python syntax Starlark's parser rejects (#377), rewritten by
// pythonOperators with the edits of pythonSyntax:
//
//   - a chained comparison, a < b < c, becomes (a < b and b < c), which
//     evaluates b twice: exact when each middle operand is a name, a
//     literal, or a name with attributes and subscripts of names and
//     literals (d["k"], o.x), which have no side effects; any other is
//     refused (*UnsupportedSyntaxError);
//   - a chained assignment, a = b = v, becomes a = v; b = a, which is
//     Python's order (v once, then the targets left to right) when the
//     first target is a name; one whose first target isn't is refused;
//   - dict unpacking, {**a, "k": v, **b}, becomes pyDictName(a, {"k": v},
//     b), which merges in order; iterable unpacking in a list, tuple or
//     set display, [*a, 1], becomes pyListName(a, [1]) (wrapped in tuple()
//     or set()), which iterates as Python does (a str's characters);
//   - a starred assignment, a, *b, c = x, becomes a, b, c =
//     pyUnpackName((x), 1, 1), which raises Python's ValueError for too
//     few values;
//   - del x[k] becomes pyDelName(x, k), which raises KeyError or
//     IndexError as del does;
//   - assert c, m becomes (c) or pyAssertName(m), which evaluates m only
//     when c is false, and raises AssertionError.
//
// A for or while loop's else, the walrus operator (:=) and del of a name
// or a slice are not rewritten, so Starlark's parser rejects them.

// Helpers pythonSyntax's rewrites call.
const (
	pyDictName   = "__gottp_dict__"
	pyListName   = "__gottp_list__"
	pyUnpackName = "__gottp_unpack__"
	pyAssertName = "__gottp_assert__"
	pyDelName    = "__gottp_del__"
)

// syntaxHelpers are pythonSyntax's helpers, for pyHelpers.
func syntaxHelpers() starlark.StringDict {
	return starlark.StringDict{
		pyDictName:   starlark.NewBuiltin(pyDictName, pyDictMerge),
		pyListName:   starlark.NewBuiltin(pyListName, pyListConcat),
		pyUnpackName: starlark.NewBuiltin(pyUnpackName, pyStarUnpack),
		pyAssertName: starlark.NewBuiltin(pyAssertName, pyAssertFail),
		pyDelName:    starlark.NewBuiltin(pyDelName, pyDelItem),
	}
}

// pyDictMerge is {**a, **b}: a new dict of each mapping's items, in order.
func pyDictMerge(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	d := starlark.NewDict(0)
	for _, a := range args {
		m, ok := a.(starlark.IterableMapping)
		if !ok {
			return nil, fmt.Errorf("TypeError: '%s' object is not a mapping", PyTypeName(a))
		}
		for _, kv := range m.Items() {
			if err := d.SetKey(kv[0], kv[1]); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

// pyListConcat is [*a, *b]: a new list of each iterable's items, in order.
func pyListConcat(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	var out []starlark.Value
	for _, a := range args {
		items, err := pyItems(a)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return starlark.NewList(out), nil
}

// pyItems returns what iterating v gives in Python: a str's characters,
// a dict's keys, a sequence's items.
func pyItems(v starlark.Value) ([]starlark.Value, error) {
	if s, ok := v.(starlark.String); ok {
		it, _ := pyIterable(s)
		v = it.(starlark.Value)
	}
	iterable, ok := v.(starlark.Iterable)
	if !ok {
		return nil, fmt.Errorf("TypeError: '%s' object is not iterable", PyTypeName(v))
	}
	iter := iterable.Iterate()
	defer iter.Done()
	var out []starlark.Value
	var x starlark.Value
	for iter.Next(&x) {
		out = append(out, x)
	}
	return out, nil
}

// pyStarUnpack is the value of a, *b, c = x: a tuple of x's first before
// items, a list of the middle ones, and its last after items.
func pyStarUnpack(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("%s: want 3 arguments", pyUnpackName)
	}
	before, err1 := starlark.AsInt32(args[1])
	after, err2 := starlark.AsInt32(args[2])
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("%s: bad counts", pyUnpackName)
	}
	if _, ok := args[0].(starlark.Iterable); !ok {
		if _, ok := args[0].(starlark.String); !ok {
			return nil, fmt.Errorf("TypeError: cannot unpack non-iterable %s object", PyTypeName(args[0]))
		}
	}
	items, err := pyItems(args[0])
	if err != nil {
		return nil, err
	}
	if len(items) < before+after {
		return nil, fmt.Errorf("ValueError: not enough values to unpack (expected at least %d, got %d)", before+after, len(items))
	}
	out := make(starlark.Tuple, 0, before+after+1)
	out = append(out, items[:before]...)
	mid := append([]starlark.Value(nil), items[before:len(items)-after]...)
	out = append(out, starlark.NewList(mid))
	out = append(out, items[len(items)-after:]...)
	return out, nil
}

// pyDelItem is del x[k]: a dict's key or a list's item.
func pyDelItem(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyDelName)
	}
	switch x := args[0].(type) {
	case *starlark.Dict:
		_, found, err := x.Delete(args[1])
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, pyKeyError(args[1])
		}
		return starlark.None, nil
	case *starlark.List:
		i, err := starlark.AsInt32(args[1])
		if err != nil {
			return nil, fmt.Errorf("TypeError: list indices must be integers or slices, not %s", PyTypeName(args[1]))
		}
		n := x.Len()
		if i < 0 {
			i += n
		}
		if i < 0 || i >= n {
			return nil, fmt.Errorf("IndexError: list assignment index out of range")
		}
		items := make([]starlark.Value, 0, n-1)
		for k := 0; k < n; k++ {
			if k != i {
				items = append(items, x.Index(k))
			}
		}
		if err := x.Clear(); err != nil {
			return nil, err
		}
		for _, v := range items {
			if err := x.Append(v); err != nil {
				return nil, err
			}
		}
		return starlark.None, nil
	}
	return nil, fmt.Errorf("TypeError: '%s' object doesn't support item deletion", PyTypeName(args[0]))
}

// pyAssertFail raises Python's AssertionError, with the message, if any.
func pyAssertFail(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("AssertionError")
	}
	msg := args[0]
	if s, ok := msg.(starlark.String); ok {
		return nil, fmt.Errorf("AssertionError: %s", string(s))
	}
	return nil, fmt.Errorf("AssertionError: %s", msg.String())
}

// syntaxEdits are pythonSyntax's edits: pre go before pythonOperators'
// own (their insertions open), post after them (they close).
type syntaxEdits struct {
	pre, post []opEdit
	// sets holds the "{" tokens of set displays pythonSyntax rewrote,
	// which pythonOperators leaves alone.
	sets map[int]bool
	// moved holds the source spans a rewrite copies or deletes, which no
	// other edit may touch.
	moved [][2]int
}

// pythonSyntax returns the edits of the rewrites above for src's tokens.
func pythonSyntax(src string, toks []pyToken, match []int) (*syntaxEdits, error) {
	se := &syntaxEdits{sets: map[int]bool{}}
	if err := se.displays(src, toks, match); err != nil {
		return nil, err
	}
	if err := se.chains(src, toks, match); err != nil {
		return nil, err
	}
	for _, st := range statements(toks, match) {
		if err := se.statement(src, toks, match, st[0], st[1]); err != nil {
			return nil, err
		}
	}
	return se, nil
}

// isOpTok reports whether t is the operator op.
func isOpTok(t pyToken, op string) bool { return t.kind == tokOp && t.text == op }

// isKw reports whether t is the name (keyword) kw.
func isKw(t pyToken, kw string) bool { return t.kind == tokName && t.text == kw }

// items returns the items of the brackets at tokens i and j: the token
// ranges [start, end] between their top-level commas.
func items(toks []pyToken, match []int, i, j int) [][2]int {
	var out [][2]int
	start := i + 1
	for k := i + 1; k < j; k++ {
		if toks[k].kind == tokOpen && match[k] > 0 {
			k = match[k]
			continue
		}
		if isOpTok(toks[k], ",") {
			if k > start {
				out = append(out, [2]int{start, k - 1})
			}
			start = k + 1
		}
	}
	if start < j {
		out = append(out, [2]int{start, j - 1})
	}
	return out
}

// hasTopLevel reports whether tokens [a, b] have op at their own level.
func hasTopLevel(toks []pyToken, match []int, a, b int, op string) bool {
	for k := a; k <= b; k++ {
		if toks[k].kind == tokOpen && match[k] > 0 {
			k = match[k]
			continue
		}
		if isOpTok(toks[k], op) || (op == "lambda" && isKw(toks[k], op)) {
			return true
		}
	}
	return false
}

// displays rewrites the list, tuple, set and dict displays with unpacked
// items (*a, **a).
func (se *syntaxEdits) displays(src string, toks []pyToken, match []int) error {
next:
	for i, t := range toks {
		if t.kind != tokOpen || match[i] < 0 {
			continue
		}
		// A call's or subscript's brackets: f(*a), x[i]. Starlark has
		// f(*a, **kw).
		if t.text != "{" && i > 0 && toks[i-1].endsOperand() {
			continue
		}
		j := match[i]
		its := items(toks, match, i, j)
		starred := false
		for _, it := range its {
			if isOpTok(toks[it[0]], "*") || isOpTok(toks[it[0]], "**") {
				starred = true
			}
		}
		if !starred {
			continue
		}
		// A for in the display is a comprehension, which can't unpack;
		// lambda's parameters (lambda *a: a) are left alone.
		if hasTopLevel(toks, match, i+1, j-1, "lambda") {
			continue
		}
		for k := i + 1; k < j; k++ {
			if isKw(toks[k], "for") {
				continue next
			}
		}
		isDict := false
		if t.text == "{" {
			for _, it := range its {
				if isOpTok(toks[it[0]], "**") || hasTopLevel(toks, match, it[0], it[1], ":") {
					isDict = true
				}
			}
		}
		open, close, star := pyListName+"(", ")", "*"
		runOpen, runClose := "[", "]"
		switch {
		case isDict:
			open, star, runOpen, runClose = pyDictName+"(", "**", "{", "}"
		case t.text == "{":
			open, close = pySetName+"("+pyListName+"(", "))"
			se.sets[i] = true
		case t.text == "(":
			open, close = "tuple("+pyListName+"(", "))"
		}
		se.pre = append(se.pre, opEdit{at: t.start, del: 1, s: open})
		inRun := false
		for n, it := range its {
			first := toks[it[0]]
			if isOpTok(first, "**") || isOpTok(first, "*") {
				if first.text != star {
					return unsupported(src, first.start, fmt.Sprintf("%s in a %s display is not Python", first.text, map[bool]string{true: "dict", false: "list, tuple or set"}[isDict]))
				}
				se.pre = append(se.pre, opEdit{at: first.start, del: len(first.text), s: ""})
				continue
			}
			if !inRun {
				se.pre = append(se.pre, opEdit{at: first.start, s: runOpen})
				inRun = true
			}
			last := n == len(its)-1
			if last || isOpTok(toks[its[n+1][0]], star) {
				se.post = append(se.post, opEdit{at: toks[it[1]].end, s: runClose, closing: true})
				inRun = false
			}
		}
		se.post = append(se.post, opEdit{at: toks[j].start, del: 1, s: close})
	}
	return nil
}

// compOp returns the end (last token) of the comparison operator at
// token k, or -1 when k doesn't start one: <, >, <=, >=, ==, !=, in, not
// in, is, is not. A for's in (for x in y) isn't one.
func compOp(toks []pyToken, match []int, k int) int {
	t := toks[k]
	switch {
	case t.kind == tokOp:
		switch t.text {
		case "<", ">", "<=", ">=", "==", "!=":
			return k
		}
	case isKw(t, "is"):
		if k+1 < len(toks) && isKw(toks[k+1], "not") {
			return k + 1
		}
		return k
	case isKw(t, "not"):
		if k+1 < len(toks) && isKw(toks[k+1], "in") {
			return k + 1
		}
	case isKw(t, "in"):
		if k > 0 && isKw(toks[k-1], "not") {
			return -1 // the end of not in
		}
		// A for's target: names, commas and brackets back to the for.
		for m := k - 1; m >= 0; m-- {
			u := toks[m]
			if u.kind == tokClose && match[m] >= 0 {
				m = match[m]
				continue
			}
			if isKw(u, "for") {
				return -1
			}
			if u.kind == tokName && !pyKeywords[u.text] || isOpTok(u, ",") {
				continue
			}
			break
		}
		return k
	}
	return -1
}

// operandStop reports whether token t ends a comparison's operand: what
// binds less tightly than a comparison, or ends an expression.
func operandStop(t pyToken) bool {
	switch t.kind {
	case tokNewline:
		return true
	case tokOp:
		switch t.text {
		case "+", "-", "*", "/", "//", "%", "@", "**", "<<", ">>", "&", "|", "^", "~", ".":
			return false
		}
		return true
	case tokName:
		return pyKeywords[t.text] && t.text != "None" && t.text != "True" && t.text != "False"
	}
	return false
}

// chains rewrites chained comparisons.
func (se *syntaxEdits) chains(src string, toks []pyToken, match []int) error {
	done := map[int]bool{}
	for k := range toks {
		if done[k] {
			continue
		}
		end := compOp(toks, match, k)
		if end < 0 {
			continue
		}
		// The left operand: back to what stops it.
		left := k
		for m := k - 1; m >= 0; m-- {
			u := toks[m]
			if u.kind == tokClose && match[m] >= 0 {
				m = match[m]
				left = m
				continue
			}
			if u.kind == tokOpen || operandStop(u) {
				break
			}
			left = m
		}
		if left == k {
			continue // not Python; Starlark reports it
		}
		// The operands and operators that follow.
		type part struct{ start, end, opStart, opEnd int }
		var parts []part // each operand after an operator
		opStart, opEnd := k, end
		for {
			start := opEnd + 1
			m := start
			last := -1
			next := -1
			for m < len(toks) {
				u := toks[m]
				if u.kind == tokOpen && match[m] >= 0 {
					last = match[m]
					m = match[m] + 1
					continue
				}
				if e := compOp(toks, match, m); e >= 0 {
					next = m
					break
				}
				if u.kind == tokClose || operandStop(u) {
					break
				}
				last = m
				m++
			}
			if last < start {
				return nil // no operand; Starlark reports it
			}
			parts = append(parts, part{start, last, opStart, opEnd})
			if next < 0 {
				break
			}
			opStart, opEnd = next, compOp(toks, match, next)
		}
		for _, p := range parts {
			done[p.opStart] = true
		}
		if len(parts) < 2 {
			continue
		}
		se.pre = append(se.pre, opEdit{at: toks[left].start, s: "("})
		for n := 0; n < len(parts)-1; n++ {
			mid := parts[n]
			if !plainOperand(toks, match, mid.start, mid.end) {
				return unsupported(src, toks[mid.start].start, "a chained comparison (a < b < c) whose middle operand isn't a name, a literal or a name's attribute or subscript is not supported in gottp's macros: gottp evaluates it twice; assign it to a variable first")
			}
			text := src[toks[mid.start].start:toks[mid.end].end]
			next := parts[n+1]
			se.pre = append(se.pre, opEdit{at: toks[next.opStart].start, s: " and " + text + " "})
		}
		lastPart := parts[len(parts)-1]
		se.post = append(se.post, opEdit{at: toks[lastPart.end].end, s: ")", closing: true})
	}
	return nil
}

// plainOperand reports whether tokens [a, b] are a name or a literal,
// perhaps with attributes (.x) and subscripts of names and literals
// ([k], ["k"]), which evaluating twice can't change.
func plainOperand(toks []pyToken, match []int, a, b int) bool {
	t := toks[a]
	switch t.kind {
	case tokNumber, tokString:
	case tokName:
		if pyKeywords[t.text] && t.text != "None" && t.text != "True" && t.text != "False" {
			return false
		}
	default:
		return false
	}
	for k := a + 1; k <= b; k++ {
		switch u := toks[k]; {
		case isOpTok(u, ".") && k+1 <= b && toks[k+1].kind == tokName:
			k++
		case u.kind == tokOpen && u.text == "[" && match[k] == k+2 && match[k] <= b:
			if x := toks[k+1]; x.kind != tokNumber && x.kind != tokString && (x.kind != tokName || pyKeywords[x.text]) {
				return false
			}
			k += 2
		default:
			return false
		}
	}
	return true
}

// compoundHeads are the keywords of a compound statement's header, after
// whose ":" a simple statement may follow on the same line.
var compoundHeads = map[string]bool{"if": true, "elif": true, "else": true, "for": true, "while": true, "def": true, "with": true, "try": true, "except": true, "finally": true, "class": true}

// statements returns the token ranges [start, end] of src's simple
// statements: logical lines split at ";", without a compound statement's
// header (if x: a = b = 0 gives a = b = 0).
func statements(toks []pyToken, match []int) [][2]int {
	var out [][2]int
	start := 0
	flush := func(end int) {
		s := start
		for s <= end && compoundHeads[toks[s].text] && toks[s].kind == tokName {
			// Skip to the header's ":" (not a lambda's).
			lambdas := 0
			k := s + 1
			for ; k <= end; k++ {
				if toks[k].kind == tokOpen && match[k] >= 0 {
					k = match[k]
					continue
				}
				if isKw(toks[k], "lambda") {
					lambdas++
				}
				if isOpTok(toks[k], ":") {
					if lambdas == 0 {
						break
					}
					lambdas--
				}
			}
			s = k + 1
		}
		if s <= end {
			out = append(out, [2]int{s, end})
		}
	}
	for k := 0; k < len(toks); k++ {
		t := toks[k]
		if t.kind == tokOpen && match[k] >= 0 {
			k = match[k]
			continue
		}
		if t.kind == tokNewline || isOpTok(t, ";") {
			flush(k - 1)
			start = k + 1
		}
	}
	flush(len(toks) - 1)
	return out
}

// statement rewrites the simple statement of tokens [a, b]: a chained or
// starred assignment, del x[k] and assert.
func (se *syntaxEdits) statement(src string, toks []pyToken, match []int, a, b int) error {
	first := toks[a]
	switch {
	case isKw(first, "assert"):
		comma := -1
		for k := a + 1; k <= b; k++ {
			if toks[k].kind == tokOpen && match[k] >= 0 {
				k = match[k]
				continue
			}
			if isOpTok(toks[k], ",") {
				comma = k
				break
			}
		}
		if a == b || comma == a+1 {
			return nil
		}
		se.pre = append(se.pre, opEdit{at: first.start, del: len("assert"), s: "("})
		if comma < 0 {
			se.post = append(se.post, opEdit{at: toks[b].end, s: ") or " + pyAssertName + "()", closing: true})
			return nil
		}
		se.pre = append(se.pre, opEdit{at: toks[comma].start, del: 1, s: ") or " + pyAssertName + "(("})
		se.post = append(se.post, opEdit{at: toks[b].end, s: "))", closing: true})
		return nil
	case isKw(first, "del"):
		// del x[k]: the last token closes a subscript of a primary.
		if b <= a+1 || toks[b].kind != tokClose || toks[b].text != "]" {
			return nil
		}
		open := match[b]
		if open <= a+1 || !toks[open-1].endsOperand() || hasTopLevel(toks, match, a+1, b, ",") ||
			hasTopLevel(toks, match, open+1, b-1, ":") || open+1 == b {
			return nil
		}
		if primaryStart(toks, match, b) != a+1 {
			return nil
		}
		se.pre = append(se.pre,
			opEdit{at: first.start, del: len("del") + spacesAt(src, first.end), s: pyDelName + "("},
			opEdit{at: toks[open].start, del: 1, s: ", "})
		se.post = append(se.post, opEdit{at: toks[b].start, del: 1, s: ")"})
		return nil
	}
	// Assignments: the "=" at the statement's own level.
	var eqs []int
	lambda := false
	for k := a; k <= b; k++ {
		if toks[k].kind == tokOpen && match[k] >= 0 {
			k = match[k]
			continue
		}
		if isKw(toks[k], "lambda") {
			lambda = true
		}
		if isOpTok(toks[k], "=") && !lambda {
			eqs = append(eqs, k)
		}
	}
	if len(eqs) == 0 {
		return nil
	}
	last := eqs[len(eqs)-1]
	if len(eqs) >= 2 {
		if eqs[0] != a+1 || toks[a].kind != tokName || pyKeywords[toks[a].text] {
			return unsupported(src, toks[eqs[1]].start, "a chained assignment (a = b = v) whose first target isn't a name is not supported in gottp's macros; assign the value to a name first (x = v), then the targets")
		}
		name := toks[a].text
		from, to := toks[eqs[0]+1].start, toks[last].end
		if last+1 > b {
			return nil // a = b = (nothing): not Python
		}
		var tail strings.Builder
		for n := 0; n < len(eqs)-1; n++ {
			target := strings.TrimSpace(src[toks[eqs[n]+1].start:toks[eqs[n+1]-1].end])
			if strings.Contains(target, "\n") {
				return unsupported(src, toks[eqs[n]+1].start, "a chained assignment with a target over several lines is not supported in gottp's macros")
			}
			fmt.Fprintf(&tail, "; %s = %s", target, name)
		}
		// Delete "b = c = ", the targets after the first, and assign them
		// after the value.
		se.pre = append(se.pre, opEdit{at: from, del: to - from + spacesAt(src, to), s: ""})
		se.moved = append(se.moved, [2]int{from, to})
		se.post = append(se.post, opEdit{at: toks[b].end, s: tail.String(), closing: true})
		return nil
	}
	// a, *b, c = x
	targets := splitTop(toks, match, a, last-1)
	star := -1
	for n, tg := range targets {
		if isOpTok(toks[tg[0]], "*") {
			if star >= 0 {
				return nil // two starred targets: a SyntaxError in Python
			}
			star = n
		}
	}
	if star < 0 || last+1 > b {
		return nil
	}
	se.pre = append(se.pre,
		opEdit{at: toks[targets[star][0]].start, del: 1, s: ""},
		opEdit{at: toks[last+1].start, s: pyUnpackName + "(("})
	se.post = append(se.post, opEdit{at: toks[b].end, s: fmt.Sprintf("), %d, %d)", star, len(targets)-star-1), closing: true})
	return nil
}

// splitTop returns the token ranges of [a, b] between its top-level
// commas.
func splitTop(toks []pyToken, match []int, a, b int) [][2]int {
	var out [][2]int
	start := a
	for k := a; k <= b; k++ {
		if toks[k].kind == tokOpen && match[k] >= 0 {
			k = match[k]
			continue
		}
		if isOpTok(toks[k], ",") {
			out = append(out, [2]int{start, k - 1})
			start = k + 1
		}
	}
	if start <= b {
		out = append(out, [2]int{start, b})
	}
	return out
}

// spacesAt is the number of spaces and tabs at offset i of src.
func spacesAt(src string, i int) int {
	n := 0
	for i+n < len(src) && (src[i+n] == ' ' || src[i+n] == '\t') {
		n++
	}
	return n
}
