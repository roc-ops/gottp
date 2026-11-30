package pyfmt

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// YAMLDump returns data as PyYAML 6.0's yaml.dump(data,
// default_flow_style=False) writes it, which is Python TTP's yaml formatter
// (ttp/formatters/yaml_formatter.py). It is a port of yaml.Dumper's
// Representer, Serializer, Resolver (YAML 1.1's implicit types) and
// Emitter, with dump's defaults: sort_keys=True, allow_unicode=False,
// indent 2, width 80. So:
//
//   - lists and dicts are block collections, except an empty one ([] or
//     {}); a list in a dict isn't indented under its key;
//   - a str is plain unless plain text would read back as another type
//     (yes, no, on, null, ~, 1, 1.5, 2024-01-01, = and <<), or it has
//     leading or trailing whitespace, an indicator (": ", " #", a leading
//     "-", "?", "[" and so on) or a line break; then it is single-quoted,
//     or double-quoted with escapes when it has a character other than
//     printable ASCII or line feed (every non-ASCII character is escaped),
//     or spaces next to line breaks;
//   - long plain, single- and double-quoted scalars are folded at a space
//     past column 80, and a key of 123 characters or more is written as a
//     complex key ("? key");
//   - a float is its repr, lower-cased, with ".0" put before an exponent
//     that has no point (1.0e+17), and .nan, .inf and -.inf;
//   - a plain scalar at the top level is followed by "...".
//
// PyYAML writes a list or dict it meets twice, by Python object identity,
// in full the first time with an anchor (&id001) and as an alias (*id001)
// after that. gottp does the same for a Go map met twice, or a slice
// whose array and length it met before (identity): a value shared where
// TTP shares the dict, such as a lookup's result added to several
// records, or the results' dicts in a deepdiff report (#293).
func YAMLDump(data interface{}) (string, error) {
	return YAMLDumpWith(data, nil)
}

// YAMLDumpWith is YAMLDump, reading data with opts. A dict with both int
// and str keys PyYAML can't sort, and writes in the dict's insertion
// order: Options.MixedKeyOrder's; without one it fails.
func YAMLDumpWith(data interface{}, opts *Options) (string, error) {
	v, err := newValWith(data, 0, opts)
	if err != nil {
		return "", err
	}
	if opts == nil || opts.MixedKeyOrder == nil {
		if err := checkMixedKeys(v, map[*val]bool{}); err != nil {
			return "", err
		}
	}
	root := (&representer{objects: map[identity]*ynode{}}).represent(v)
	e := &emitter{indent: -1, whitespace: true, indention: true, bestIndent: 2, bestWidth: 80,
		anchors: anchorNodes(root), serialized: map[*ynode]bool{}}
	e.node(root, true, false, false, false)
	// expect_document_end
	e.writeIndent()
	// expect_document_start at the StreamEndEvent
	if e.openEnded {
		e.writeIndicator("...", true, false, false)
		e.writeIndent()
	}
	return e.b.String(), nil
}

const (
	tagNull  = "tag:yaml.org,2002:null"
	tagBool  = "tag:yaml.org,2002:bool"
	tagInt   = "tag:yaml.org,2002:int"
	tagFloat = "tag:yaml.org,2002:float"
	tagStr   = "tag:yaml.org,2002:str"
)

// ynode is a representation node; for a scalar, its ScalarEvent's tag,
// value and implicit flags.
type ynode struct {
	k        kind // kStr for any scalar, kList or kDict
	tag      string
	value    []rune
	implicit [2]bool
	items    []*ynode
	keys     []*ynode
}

// representer is the Representer's state: the nodes of the lists and
// dicts it represented, by identity (represented_objects).
type representer struct {
	objects map[identity]*ynode
}

// represent is the Representer's representation of v, with the
// Serializer's implicit flags for its scalars. A list or dict represented
// before is the node it got then; scalars never are (ignore_aliases).
func (r *representer) represent(v *val) *ynode {
	if v.id != (identity{}) {
		if n, ok := r.objects[v.id]; ok {
			return n
		}
	}
	switch v.k {
	case kList:
		n := &ynode{k: kList}
		r.remember(v, n)
		for _, item := range v.items {
			n.items = append(n.items, r.represent(item))
		}
		return n
	case kDict:
		n := &ynode{k: kDict}
		r.remember(v, n)
		for i, k := range v.keys {
			if v.intKeys != nil && v.intKeys[i] {
				n.keys = append(n.keys, scalar(tagInt, k))
			} else {
				n.keys = append(n.keys, scalar(tagStr, k))
			}
			n.items = append(n.items, r.represent(v.items[i]))
		}
		return n
	case kNone:
		return scalar(tagNull, "null")
	case kBool:
		if v.b {
			return scalar(tagBool, "true")
		}
		return scalar(tagBool, "false")
	case kInt:
		return scalar(tagInt, v.s)
	case kFloat:
		return scalar(tagFloat, yamlFloat(v.f))
	}
	return scalar(tagStr, v.s)
}

func (r *representer) remember(v *val, n *ynode) {
	if v.id != (identity{}) {
		r.objects[v.id] = n
	}
}

// anchorNodes is the Serializer's anchor_node pass: a node met a second
// time, in document order, gets the next anchor, id001, id002, ...
func anchorNodes(root *ynode) map[*ynode]string {
	seen := map[*ynode]bool{}
	anchors := map[*ynode]string{}
	var walk func(n *ynode)
	walk = func(n *ynode) {
		if n.k == kStr {
			return
		}
		if seen[n] {
			if _, ok := anchors[n]; !ok {
				anchors[n] = fmt.Sprintf("id%03d", len(anchors)+1)
			}
			return
		}
		seen[n] = true
		for i, item := range n.items {
			if n.k == kDict {
				walk(n.keys[i])
			}
			walk(item)
		}
	}
	walk(root)
	return anchors
}

// yamlFloat is SafeRepresenter.represent_float's text.
func yamlFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	s := strings.ToLower(call.Repr(f))
	if !strings.Contains(s, ".") && strings.Contains(s, "e") {
		s = strings.Replace(s, "e", ".0e", 1)
	}
	return s
}

func scalar(tag, value string) *ynode {
	return &ynode{k: kStr, tag: tag, value: []rune(value),
		implicit: [2]bool{resolve(value) == tag, tag == tagStr}}
}

// resolver is one of Resolver's implicit resolvers: the first characters
// it is tried for ("" for the empty value) and its regexp, with Python's
// "$" (the end, or before a newline at the end) as \n?\z.
type resolver struct {
	tag   string
	first string
	empty bool
	re    *regexp.Regexp
}

// resolvers are in the order Resolver adds them.
var resolvers = []resolver{
	{tag: tagBool, first: "yYnNtTfFoO", re: regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)\n?\z`)},
	{tag: tagFloat, first: "-+0123456789.", re: regexp.MustCompile(`^(?:[-+]?(?:[0-9][0-9_]*)\.[0-9_]*(?:[eE][-+][0-9]+)?|\.[0-9][0-9_]*(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))\n?\z`)},
	{tag: tagInt, first: "-+0123456789", re: regexp.MustCompile(`^(?:[-+]?0b[0-1_]+|[-+]?0[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)\n?\z`)},
	{tag: "tag:yaml.org,2002:merge", first: "<", re: regexp.MustCompile(`^(?:<<)\n?\z`)},
	{tag: tagNull, first: "~nN", empty: true, re: regexp.MustCompile(`^(?:~|null|Null|NULL|)\n?\z`)},
	{tag: "tag:yaml.org,2002:timestamp", first: "0123456789", re: regexp.MustCompile(`^(?:[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]|[0-9][0-9][0-9][0-9]-[0-9][0-9]?-[0-9][0-9]?(?:[Tt]|[ \t]+)[0-9][0-9]?:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9][0-9]?(?::[0-9][0-9])?))?)\n?\z`)},
	{tag: "tag:yaml.org,2002:value", first: "=", re: regexp.MustCompile(`^(?:=)\n?\z`)},
	{tag: "tag:yaml.org,2002:yaml", first: "!&*", re: regexp.MustCompile(`^(?:!|&|\*)\n?\z`)},
}

// resolve is Resolver.resolve(ScalarNode, value, (True, False)): the tag a
// plain scalar with this text reads back as.
func resolve(value string) string {
	for _, r := range resolvers {
		if value == "" {
			if !r.empty {
				continue
			}
		} else if !strings.ContainsRune(r.first, []rune(value)[0]) {
			continue
		}
		if r.re.MatchString(value) {
			return r.tag
		}
	}
	return tagStr
}

// emitter is yaml.Emitter's state: its methods are the Emitter's methods
// of the same name, the expect_* states folded into the recursion of node.
type emitter struct {
	b strings.Builder

	indents   []int
	indent    int // -1 for None
	flowLevel int

	rootContext, sequenceContext, mappingContext, simpleKeyContext bool

	column                int
	whitespace, indention bool
	openEnded             bool

	bestIndent, bestWidth int

	// anchors are the nodes' anchors (anchorNodes), and serialized the
	// nodes written so far, which are written as aliases after.
	anchors    map[*ynode]string
	serialized map[*ynode]bool
}

func (e *emitter) write(s string) {
	e.b.WriteString(s)
}

func (e *emitter) increaseIndent(flow, indentless bool) {
	e.indents = append(e.indents, e.indent)
	if e.indent < 0 {
		if flow {
			e.indent = e.bestIndent
		} else {
			e.indent = 0
		}
	} else if !indentless {
		e.indent += e.bestIndent
	}
}

func (e *emitter) popIndent() {
	e.indent = e.indents[len(e.indents)-1]
	e.indents = e.indents[:len(e.indents)-1]
}

// node is expect_node.
func (e *emitter) node(n *ynode, root, sequence, mapping, simpleKey bool) {
	e.rootContext = root
	e.sequenceContext = sequence
	e.mappingContext = mapping
	e.simpleKeyContext = simpleKey
	if n.k != kStr {
		// serialize_node: an alias for a node written before, and the
		// anchor before the first (process_anchor).
		anchor, ok := e.anchors[n]
		if e.serialized[n] {
			e.writeIndicator("*"+anchor, true, false, false)
			return
		}
		e.serialized[n] = true
		if ok {
			e.writeIndicator("&"+anchor, true, false, false)
		}
	}
	switch n.k {
	case kStr:
		a := analyze(n.value)
		style := e.chooseScalarStyle(n, a)
		// process_tag
		if !((style == "" && n.implicit[0]) || (style != "" && n.implicit[1])) {
			e.writeIndicator(prepareTag(n.tag), true, false, false)
		}
		// expect_scalar
		e.increaseIndent(true, false)
		split := !e.simpleKeyContext
		switch style {
		case `"`:
			e.writeDoubleQuoted(a.scalar, split)
		case "'":
			e.writeSingleQuoted(a.scalar, split)
		default:
			e.writePlain(a.scalar, split)
		}
		e.popIndent()
	case kList:
		if e.flowLevel > 0 || len(n.items) == 0 {
			e.flowSequence(n)
		} else {
			e.blockSequence(n)
		}
	case kDict:
		if e.flowLevel > 0 || len(n.keys) == 0 {
			e.flowMapping(n)
		} else {
			e.blockMapping(n)
		}
	}
}

func (e *emitter) flowSequence(n *ynode) {
	e.writeIndicator("[", true, true, false)
	e.flowLevel++
	e.increaseIndent(true, false)
	for i, item := range n.items {
		if i > 0 {
			e.writeIndicator(",", false, false, false)
		}
		if e.column > e.bestWidth {
			e.writeIndent()
		}
		e.node(item, false, true, false, false)
	}
	e.popIndent()
	e.flowLevel--
	e.writeIndicator("]", false, false, false)
}

func (e *emitter) flowMapping(n *ynode) {
	e.writeIndicator("{", true, true, false)
	e.flowLevel++
	e.increaseIndent(true, false)
	for i, k := range n.keys {
		if i > 0 {
			e.writeIndicator(",", false, false, false)
		}
		if e.column > e.bestWidth {
			e.writeIndent()
		}
		if checkSimpleKey(k) {
			e.node(k, false, false, true, true)
			e.writeIndicator(":", false, false, false)
		} else {
			e.writeIndicator("?", true, false, false)
			e.node(k, false, false, true, false)
			if e.column > e.bestWidth {
				e.writeIndent()
			}
			e.writeIndicator(":", true, false, false)
		}
		e.node(n.items[i], false, false, true, false)
	}
	e.popIndent()
	e.flowLevel--
	e.writeIndicator("}", false, false, false)
}

func (e *emitter) blockSequence(n *ynode) {
	indentless := e.mappingContext && !e.indention
	e.increaseIndent(false, indentless)
	for _, item := range n.items {
		e.writeIndent()
		e.writeIndicator("-", true, false, true)
		e.node(item, false, true, false, false)
	}
	e.popIndent()
}

func (e *emitter) blockMapping(n *ynode) {
	e.increaseIndent(false, false)
	for i, k := range n.keys {
		e.writeIndent()
		if checkSimpleKey(k) {
			e.node(k, false, false, true, true)
			e.writeIndicator(":", false, false, false)
		} else {
			e.writeIndicator("?", true, false, true)
			e.node(k, false, false, true, false)
			e.writeIndent()
			e.writeIndicator(":", true, false, true)
		}
		e.node(n.items[i], false, false, true, false)
	}
	e.popIndent()
}

// checkSimpleKey is check_simple_key for a scalar key: its tag ("!!str",
// prepared though not written) and text are shorter than 128 characters
// and it isn't empty or multi-line.
func checkSimpleKey(k *ynode) bool {
	a := analyze(k.value)
	length := len([]rune(prepareTag(k.tag))) + len(a.scalar)
	return length < 128 && !a.empty && !a.multiline
}

// prepareTag is prepare_tag for the tags of yaml.org's types: "!!" and the
// suffix.
func prepareTag(tag string) string {
	if s, ok := strings.CutPrefix(tag, "tag:yaml.org,2002:"); ok && s != "" {
		return "!!" + s
	}
	return "!<" + tag + ">"
}

type analysis struct {
	scalar                               []rune
	empty, multiline                     bool
	allowFlowPlain, allowBlockPlain      bool
	allowSingleQuoted, allowDoubleQuoted bool
	allowBlock                           bool
}

func isBreak(r rune) bool {
	return r == '\n' || r == 0x85 || r == 0x2028 || r == 0x2029
}

func isBlankOrBreak(r rune) bool {
	return r == 0 || r == ' ' || r == '\t' || r == '\r' || isBreak(r)
}

// analyze is analyze_scalar, with allow_unicode False.
func analyze(s []rune) analysis {
	if len(s) == 0 {
		return analysis{scalar: s, empty: true, allowBlockPlain: true,
			allowSingleQuoted: true, allowDoubleQuoted: true}
	}
	var blockIndicators, flowIndicators, lineBreaks, specialCharacters bool
	var leadingSpace, leadingBreak, trailingSpace, trailingBreak, breakSpace, spaceBreak bool
	str := string(s)
	if strings.HasPrefix(str, "---") || strings.HasPrefix(str, "...") {
		blockIndicators, flowIndicators = true, true
	}
	precededByWhitespace := true
	followedByWhitespace := len(s) == 1 || isBlankOrBreak(s[1])
	previousSpace, previousBreak := false, false
	for index := 0; index < len(s); {
		ch := s[index]
		if index == 0 {
			if strings.ContainsRune("#,[]{}&*!|>'\"%@`", ch) {
				flowIndicators, blockIndicators = true, true
			}
			if ch == '?' || ch == ':' {
				flowIndicators = true
				if followedByWhitespace {
					blockIndicators = true
				}
			}
			if ch == '-' && followedByWhitespace {
				flowIndicators, blockIndicators = true, true
			}
		} else {
			if strings.ContainsRune(",?[]{}", ch) {
				flowIndicators = true
			}
			if ch == ':' {
				flowIndicators = true
				if followedByWhitespace {
					blockIndicators = true
				}
			}
			if ch == '#' && precededByWhitespace {
				flowIndicators, blockIndicators = true, true
			}
		}
		if isBreak(ch) {
			lineBreaks = true
		}
		if !(ch == '\n' || (0x20 <= ch && ch <= 0x7e)) {
			// A printable non-ASCII character is special too, as
			// allow_unicode is False.
			specialCharacters = true
		}
		switch {
		case ch == ' ':
			if index == 0 {
				leadingSpace = true
			}
			if index == len(s)-1 {
				trailingSpace = true
			}
			if previousBreak {
				breakSpace = true
			}
			previousSpace, previousBreak = true, false
		case isBreak(ch):
			if index == 0 {
				leadingBreak = true
			}
			if index == len(s)-1 {
				trailingBreak = true
			}
			if previousSpace {
				spaceBreak = true
			}
			previousSpace, previousBreak = false, true
		default:
			previousSpace, previousBreak = false, false
		}
		index++
		precededByWhitespace = isBlankOrBreak(ch)
		followedByWhitespace = index+1 >= len(s) || isBlankOrBreak(s[index+1])
	}
	a := analysis{scalar: s, multiline: lineBreaks, allowFlowPlain: true, allowBlockPlain: true,
		allowSingleQuoted: true, allowDoubleQuoted: true, allowBlock: true}
	if leadingSpace || leadingBreak || trailingSpace || trailingBreak {
		a.allowFlowPlain, a.allowBlockPlain = false, false
	}
	if trailingSpace {
		a.allowBlock = false
	}
	if breakSpace {
		a.allowFlowPlain, a.allowBlockPlain, a.allowSingleQuoted = false, false, false
	}
	if spaceBreak || specialCharacters {
		a.allowFlowPlain, a.allowBlockPlain, a.allowSingleQuoted, a.allowBlock = false, false, false, false
	}
	if lineBreaks {
		a.allowFlowPlain, a.allowBlockPlain = false, false
	}
	if flowIndicators {
		a.allowFlowPlain = false
	}
	if blockIndicators {
		a.allowBlockPlain = false
	}
	return a
}

// chooseScalarStyle is choose_scalar_style for a scalar with no style of
// its own: "" (plain), "'" or `"`.
func (e *emitter) chooseScalarStyle(n *ynode, a analysis) string {
	if n.implicit[0] {
		if !(e.simpleKeyContext && (a.empty || a.multiline)) &&
			(e.flowLevel > 0 && a.allowFlowPlain || e.flowLevel == 0 && a.allowBlockPlain) {
			return ""
		}
	}
	if a.allowSingleQuoted && !(e.simpleKeyContext && a.multiline) {
		return "'"
	}
	return `"`
}

func (e *emitter) writeIndicator(indicator string, needWhitespace, whitespace, indention bool) {
	data := indicator
	if !e.whitespace && needWhitespace {
		data = " " + indicator
	}
	e.whitespace = whitespace
	e.indention = e.indention && indention
	e.column += pyLen(data)
	e.openEnded = false
	e.write(data)
}

func (e *emitter) writeIndent() {
	indent := e.indent
	if indent < 0 {
		indent = 0
	}
	if !e.indention || e.column > indent || (e.column == indent && !e.whitespace) {
		e.writeLineBreak("\n")
	}
	if e.column < indent {
		e.whitespace = true
		e.write(strings.Repeat(" ", indent-e.column))
		e.column = indent
	}
}

func (e *emitter) writeLineBreak(data string) {
	e.whitespace = true
	e.indention = true
	e.column = 0
	e.write(data)
}

func (e *emitter) writeText(text []rune) {
	e.column += len(text)
	e.write(string(text))
}

// writeBreaks writes the line breaks text[start:end], as the scalar
// writers do: "\n" as the line break and any other as itself.
func (e *emitter) writeBreaks(text []rune) {
	for _, br := range text {
		e.writeLineBreak(string(br))
	}
}

func (e *emitter) writeSingleQuoted(text []rune, split bool) {
	e.writeIndicator("'", true, false, false)
	spaces, breaks := false, false
	start, end := 0, 0
	for end <= len(text) {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		switch {
		case spaces:
			if ch != ' ' {
				if start+1 == end && e.column > e.bestWidth && split && start != 0 && end != len(text) {
					e.writeIndent()
				} else {
					e.writeText(text[start:end])
				}
				start = end
			}
		case breaks:
			if ch < 0 || !isBreak(ch) {
				if text[start] == '\n' {
					e.writeLineBreak("\n")
				}
				e.writeBreaks(text[start:end])
				e.writeIndent()
				start = end
			}
		default:
			if ch < 0 || ch == ' ' || isBreak(ch) || ch == '\'' {
				if start < end {
					e.writeText(text[start:end])
					start = end
				}
			}
		}
		if ch == '\'' {
			e.column += 2
			e.write("''")
			start = end + 1
		}
		if ch >= 0 {
			spaces = ch == ' '
			breaks = isBreak(ch)
		}
		end++
	}
	e.writeIndicator("'", false, false, false)
}

var escapeReplacements = map[rune]string{
	0: "0", 0x07: "a", 0x08: "b", 0x09: "t", 0x0a: "n", 0x0b: "v", 0x0c: "f",
	0x0d: "r", 0x1b: "e", '"': `"`, '\\': `\`, 0x85: "N", 0xa0: "_",
	0x2028: "L", 0x2029: "P",
}

func (e *emitter) writeDoubleQuoted(text []rune, split bool) {
	e.writeIndicator(`"`, true, false, false)
	start, end := 0, 0
	for end <= len(text) {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if ch < 0 || ch == '"' || ch == '\\' || ch == 0x85 || ch == 0x2028 || ch == 0x2029 || ch == 0xfeff ||
			!(0x20 <= ch && ch <= 0x7e) {
			if start < end {
				e.writeText(text[start:end])
				start = end
			}
			if ch >= 0 {
				var data string
				if r, ok := escapeReplacements[ch]; ok {
					data = `\` + r
				} else if ch <= 0xff {
					data = fmt.Sprintf(`\x%02X`, ch)
				} else if ch <= 0xffff {
					data = fmt.Sprintf(`\u%04X`, ch)
				} else {
					data = fmt.Sprintf(`\U%08X`, ch)
				}
				e.column += len(data)
				e.write(data)
				start = end + 1
			}
		}
		if 0 < end && end < len(text)-1 && (ch == ' ' || start >= end) &&
			e.column+(end-start) > e.bestWidth && split {
			var data string
			if start < end {
				data = string(text[start:end]) + `\`
				start = end
			} else {
				data = `\`
			}
			e.column += pyLen(data)
			e.write(data)
			e.writeIndent()
			e.whitespace = false
			e.indention = false
			if text[start] == ' ' {
				e.column++
				e.write(`\`)
			}
		}
		end++
	}
	e.writeIndicator(`"`, false, false, false)
}

func (e *emitter) writePlain(text []rune, split bool) {
	if e.rootContext {
		e.openEnded = true
	}
	if len(text) == 0 {
		return
	}
	if !e.whitespace {
		e.column++
		e.write(" ")
	}
	e.whitespace = false
	e.indention = false
	spaces, breaks := false, false
	start, end := 0, 0
	for end <= len(text) {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		switch {
		case spaces:
			if ch != ' ' {
				if start+1 == end && e.column > e.bestWidth && split {
					e.writeIndent()
					e.whitespace = false
					e.indention = false
				} else {
					e.writeText(text[start:end])
				}
				start = end
			}
		case breaks:
			if ch < 0 || !isBreak(ch) {
				if text[start] == '\n' {
					e.writeLineBreak("\n")
				}
				e.writeBreaks(text[start:end])
				e.writeIndent()
				e.whitespace = false
				e.indention = false
				start = end
			}
		default:
			if ch < 0 || ch == ' ' || isBreak(ch) {
				e.writeText(text[start:end])
				start = end
			}
		}
		if ch >= 0 {
			spaces = ch == ' '
			breaks = isBreak(ch)
		}
		end++
	}
}

// checkMixedKeys fails for a dict in v with both int and str keys.
func checkMixedKeys(v *val, seen map[*val]bool) error {
	if seen[v] {
		return nil
	}
	seen[v] = true
	if v.mixedKeys {
		var ints, strs []string
		for i, k := range v.keys {
			if v.intKeys[i] {
				ints = append(ints, k)
			} else {
				strs = append(strs, call.Repr(k))
			}
		}
		return fmt.Errorf("yaml formatter: a dict has int keys (%s) and str keys (%s), which PyYAML writes in the dict's insertion order, unsorted; gottp has no insertion order for it", strings.Join(ints, ", "), strings.Join(strs, ", "))
	}
	for _, item := range v.items {
		if err := checkMixedKeys(item, seen); err != nil {
			return err
		}
	}
	return nil
}
