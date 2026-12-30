package parser

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/sandbox"
	"github.com/roc-ops/gottp/internal/variable"
)

// Template represents a parsed TTP template
type Template struct {
	Name          string
	BasePath      string
	ResultsMethod string // "per_input" or "per_template"
	PathChar      string // character to separate path items, default "."
	Doc           string
	Vars          map[string]interface{}
	VarsKeyOrder  variable.VarsOrder // the written order of Vars' dicts (variable.KeyOrder)
	VarsWithName  []*VarsWithName    // vars tags with name attribute
	Groups        []*Group
	Inputs        []*Input
	Outputs       []*Output
	Lookups       []*Lookup
	// VarsUnread are the statements of python <vars> bodies gottp
	// doesn't run, or whose value it keeps as text (#904).
	VarsUnread []VarsUnread
	// goMacro is Options.GoMacro, for child templates' <extend> tags.
	goMacro func(name string) bool
	// skipFiles is Options.SkipFiles.
	skipFiles func(what string)
	// mem is Options.Mem.
	mem       *memlimit.Meter
	Macros    []*Macro
	Templates []*Template // child templates

	// Text is the template's text after its <extend> tags are expanded,
	// written as Python TTP keeps it (elementText).
	Text string

	// Warnings lists non-fatal issues found while parsing, such as text
	// outside any <group> that is ignored.
	Warnings []string

	// Sandbox is set for a template parsed with the Sandbox option
	// (ParseTemplateWithOptions): its <extend> and include= tags fail
	// instead of reading files, and the compiler refuses its other side
	// effects (compiler.CheckSandbox).
	Sandbox bool
}

// Options are the options of ParseTemplateWithOptions.
type Options struct {
	// Sandbox refuses the template's side effects: an <extend> or an
	// include= fails the parse instead of reading a file.
	Sandbox bool
	// BasePath is the template's base_path when it has no base_path
	// attribute: Python TTP's ttp(base_path=...), which every template
	// added gets.
	BasePath string
	// GoMacro reports whether the caller provides a Go macro of the name
	// (CompileOptions.Functions.Macro, AddFunction with scope "macro");
	// nil when it provides none. An <extend macro=...> naming one fails
	// (#295).
	GoMacro func(name string) bool
	// SkipFiles, when set, is called instead of each file read the
	// template's <extend> and include= tags ask for, which are skipped
	// (sandbox.Policy.Skip): the template is read as if they added
	// nothing.
	SkipFiles func(what string)
	// Mem, when set, bounds the memory the template's <vars> and
	// <lookup> bodies may take as they load (#929).
	Mem *memlimit.Meter
}

// policy is the template's side-effect policy.
func (t *Template) policy() sandbox.Policy {
	return sandbox.Policy{Enabled: t.Sandbox, Skip: t.skipFiles}
}

// VarsWithName represents a vars tag with a name attribute
type VarsWithName struct {
	Name       string                 // name attribute (path in result structure)
	Vars       map[string]interface{} // parsed vars
	Load       string                 // load attribute (python, yaml, json, etc.)
	Attributes map[string]string      // all attributes
	KeyOrder   []string               // the written order of Vars' names, when known (#414)
}

// Group represents a parsing group
type Group struct {
	Name      string
	Input     string
	Output    string
	Method    string
	Functions string
	Chain     string
	Macro     string
	Pattern   string
	// TailStart is the byte offset in Pattern where the first child group
	// begins, or -1 when the group has no child groups. Pattern is the
	// group's own text followed by the text after each child (the XML tails);
	// Python TTP treats every line from TailStart on as a tail line, which is
	// never a start pattern.
	TailStart  int
	Groups     []*Group // nested groups
	Attributes map[string]string
	// AttrOrder lists Attributes' names in template order: TTP runs a
	// group's function attributes in that order.
	AttrOrder []string
}

// Input represents an input tag
type Input struct {
	Name   string
	Groups []string
	Load   string
	// URL is the url parameter, its paths joined with ",".
	URL string
	// URLs are the paths the url parameter names (a body's url may be a
	// list): files or directories the input's data is read from.
	URLs            []string
	Extensions      []string
	Filters         []string
	Functions       string   // pipe-separated list of input functions
	Macro           string   // comma-separated list of macro function names
	ExtractCommands []string // comma-separated list of commands to extract
	// FunctionAttrs lists the input's function attributes (extract_commands,
	// functions and macro) in template order: Python TTP runs input
	// functions in attribute order (ttp/ttp.py _input_class.get_attributes).
	FunctionAttrs []string
	Content       string
	Attributes    map[string]string
	// Parameters is the tag's body as its load= loader loaded it, when it
	// isn't load="text" and loads as a dict: Python TTP's
	// _input_class.parameters (ttp.get_input_load). nil otherwise.
	Parameters map[string]interface{}
}

// Output represents an output tag
type Output struct {
	Name      string
	Format    string
	Functions string
	Path      string
	Returner  string
	Headers   string
	// Macro is the macro attribute: macro names run on the results like
	// functions="macro('name')" (Python TTP output macro()).
	Macro string
	// MacroBeforeFunctions reports whether the macro attribute comes before
	// the functions attribute in the tag. Python TTP runs output functions
	// in attribute order (ttp/ttp.py _outputter_class.get_attributes).
	MacroBeforeFunctions bool
	// FuncAttrs are the settings that are output functions Python TTP
	// runs (functions and each output function written as an attribute,
	// see OutputFuncAttrs), in the order TTP's get_attributes runs them:
	// the tag's attributes in the order written, then the new keys of its
	// body in body order.
	FuncAttrs []string
	// SettingOrder is every setting's name in the order TTP's
	// get_attributes reads them: the tag's attributes in the order
	// written, then the new keys of its body in body order. A setting that
	// names a custom output function runs as that function, as in TTP.
	SettingOrder []string
	Content      string
	// Attributes holds every setting as text (see Settings).
	Attributes map[string]string
	// Settings holds every setting as Python TTP's _outputter_class
	// attributes do: the tag's attributes (strings), overridden by the
	// settings in its body with their loaded values (strict = False is a
	// bool, headers = ["a", "b"] a list).
	Settings map[string]interface{}
	// TagLoad is Python TTP's tag_load, what is_equal compares the results
	// with: the body loaded as a dict, or else the body's text.
	TagLoad interface{}
}

// OutputFuncAttrs are the output settings FuncAttrs lists: functions and
// Python TTP 0.10.1's output functions (ttp/output), each of which TTP
// runs when it is written as an attribute, traverse="x" as traverse(x)
// (_outputter_class.extract_function).
var OutputFuncAttrs = map[string]bool{
	"functions": true, "deepdiff": true, "dict_to_list": true, "is_equal": true,
	"macro": true, "traverse": true, "validate": true, "validate_yangson": true,
}

// Lookup represents a lookup table
type Lookup struct {
	Name    string
	Load    string
	Include string
	// Included holds the text of each file Include names, read when the
	// template is parsed (nil without include=).
	Included   []string
	Key        string
	Content    string
	Attributes map[string]string
}

// Macro represents a macro tag
type Macro struct {
	Language   string // "starlark", "javascript", "python" (default: "starlark")
	Content    string
	Attributes map[string]string
}

// knownTags lists the XML element names that are valid in TTP templates.
// Any '<' not followed by one of these (or '/', '!--', '?') is bare content
// and must be escaped before XML parsing.
var knownTags = []string{
	"template", "group", "vars", "variables",
	"input", "output", "lookup", "macro",
	"doc", "extend", "_root_",
}

// shortTags lists TTP's short tag names (ttp/ttp.py
// _template_class.collect_tags): <v> for <vars>, <g> and <grp> for <group>,
// <i> and <in> for <input>, and <o> and <out> for <output>. Python TTP reads
// the whole template as XML, so any of them is a tag. gottp reads a '<'
// that doesn't start a tag as text (see escapeContentBlocks), so a short
// name, which can well be data ("<i>" in a group's line), is a tag only
// where its long form would make sense (see scanShortTags).
var shortTags = []string{"v", "g", "grp", "i", "in", "o", "out"}

// caseTags are the tag names TTP reads in any case: _template_class's
// collect_tags looks up child.tag.lower(), and construct_etree takes a root
// whose tag.lower() is "template". (TTP compares "extend" without
// lower(), so <Extend> is no extend tag.) gottp reads such a name written
// in another case than lower case (<Group>, <OUTPUT>, <G>) by the rules of
// the short tag names (see scanShortTags), as it can well be data too.
var caseTags = []string{
	"template", "group", "vars", "variables", "input", "output", "lookup",
	"macro", "doc", "v", "g", "grp", "i", "in", "o", "out",
}

// caseTagAt returns the tag name in caseTags that text has at i (just
// after '<' or '</') written in another case than lower case, followed by
// whitespace, '>' or '/', as written (raw) and in lower case (name), or "".
func caseTagAt(text string, i int) (raw, name string) {
	rest := text[i:]
	for _, tag := range caseTags {
		if len(rest) < len(tag) || rest[:len(tag)] == tag || !strings.EqualFold(rest[:len(tag)], tag) {
			continue
		}
		if len(tag) < len(rest) && strings.IndexByte(" \t\n\r>/", rest[len(tag)]) < 0 {
			continue
		}
		return rest[:len(tag)], tag
	}
	return "", ""
}

// caseTagName returns the lower-case name of the tag name not in lower
// case that text has at i (see caseTagAt), or "".
func caseTagName(text string, i int) string {
	_, name := caseTagAt(text, i)
	return name
}

// longName returns the long form of a tag name (see longTagName).
func longName(name string) string {
	if long, ok := longTagName[name]; ok {
		return long
	}
	return name
}

// topLevelTags are the tag names that mean something only at a
// template's top level: in a group, TTP reads every child tag as a child
// group. gottp reads them there as child groups when they are in lower
// case and long (<output>, <input>), which are always tags, and as text,
// with a warning, when they are short or not in lower case (<o>, <Output>),
// which can well be data (#262, #305).
var topLevelTags = map[string]bool{
	"i": true, "in": true, "o": true, "out": true, "v": true,
	"input": true, "output": true, "vars": true, "variables": true,
	"lookup": true, "macro": true, "doc": true, "template": true,
}

// escapeContentBlocks escapes bare < characters that are not part of known TTP
// XML tags. It scans the template text in a single pass, checking each '<' to
// see if it starts a recognized tag. Bare '<' (from re() patterns, Starlark
// code, doc text, CLI values) are replaced with &lt;.
// The XML decoder automatically unescapes &lt; back to '<' in CharData.
// The warnings are scanShortTags's.
func escapeContentBlocks(text string) (string, []string) {
	escaped, _, warnings := escapeTemplateText(text)
	return escaped, warnings
}

// escapeTemplateText is escapeContentBlocks, also returning the offsets
// in the escaped text of the &lt; it wrote for a bare '<' outside text
// bodies: the '<' the template has as a character, not as an entity, so
// the XML reader can tell a tag written out (<b>) from one written with
// entities (&lt;b&gt;), which is text (#499).
func escapeTemplateText(text string) (string, map[int]bool, []string) {
	short, warnings := scanShortTags(text)
	bare := map[int]bool{}
	var b strings.Builder
	b.Grow(len(text))
	groupDepth := 0 // group tags open at i
	lit := newLiteralScan(text)
	for i := 0; i < len(text); i++ {
		if text[i] == '<' {
			// Skip CDATA sections and comments entirely — content is literal
			if end := lit.end(i, false); end >= 0 {
				b.WriteString(text[i:end])
				i = end - 1 // loop increments i
				continue
			}
			_, isShort := short[i]
			if !isShort && !isKnownTagStart(text, i) {
				bare[b.Len()] = true
				b.WriteString("&lt;")
				continue
			}
			if groupDepth == 0 {
				if bodyStart, bodyEnd := textBodyAtScan(lit, i, isShort); bodyStart >= 0 {
					// The body is text: every '<' in it but CDATA and
					// comments is escaped, so the XML reader reads no
					// tag in it.
					b.WriteString(text[i:bodyStart])
					writeTextBody(&b, text[bodyStart:bodyEnd])
					i = bodyEnd - 1
					continue
				}
			}
			groupDepth += groupTagDelta(text, i, short)
			b.WriteByte('<')
		} else {
			b.WriteByte(text[i])
		}
	}
	return b.String(), bare, warnings
}

// textBodyTags are the tags whose body escapeContentBlocks reads as text,
// not tags: the tags whose body the short tag rules skip (dataBodyTags),
// and <output>, whose body is settings or text to format.
var textBodyTags = map[string]bool{"output": true}

func init() {
	for tag := range dataBodyTags {
		textBodyTags[tag] = true
	}
}

// literalScan finds the comments, CDATA sections and processing
// instructions of a text. A search for one's end that fails means no
// later one of that kind is closed either, so it remembers that, and a
// text of many unclosed openers ("<!--<!--...") is read in linear time
// (#586 review).
type literalScan struct {
	text string
	// unclosed[k]: a search for kind k's end failed.
	unclosed [3]bool
}

func newLiteralScan(text string) *literalScan { return &literalScan{text: text} }

// literal kinds, with their openers and closers.
var literalKinds = [3]struct{ open, close string }{
	{"<!--", "-->"},
	{"<![CDATA[", "]]>"},
	{"<?", "?>"},
}

// end returns the offset just after the comment or CDATA section that
// starts at i, or, with pi, the processing instruction (<?name ... ?>);
// or -1 when none does or it isn't closed. A processing instruction's
// name must start right after "<?", as Python's XML parser requires.
func (s *literalScan) end(i int, pi bool) int {
	text := s.text
	if i+1 >= len(text) || text[i] != '<' {
		return -1
	}
	k := -1
	switch text[i+1] {
	case '!':
		switch {
		case strings.HasPrefix(text[i:], "<!--"):
			k = 0
		case strings.HasPrefix(text[i:], "<![CDATA["):
			k = 1
		}
	case '?':
		if pi && i+2 < len(text) && isNameStart(text[i+2]) {
			k = 2
		}
	}
	if k < 0 || s.unclosed[k] {
		return -1
	}
	from := i + len(literalKinds[k].open)
	end := strings.Index(text[from:], literalKinds[k].close)
	if end < 0 {
		s.unclosed[k] = true
		return -1
	}
	return from + end + len(literalKinds[k].close)
}

// isNameStart reports whether c can start an XML name: an ASCII letter,
// '_' or ':', or a byte of a non-ASCII character.
func isNameStart(c byte) bool {
	return c == '_' || c == ':' || c >= 0x80 || (c|0x20 >= 'a' && c|0x20 <= 'z')
}

// textBodyAt returns the body [start, end) of the text-body tag (see
// textBodyTags) whose start tag is at i, or -1, -1. The tag is a long tag
// in lower case, or one in another case read as a tag (isShort: see
// scanShortTags), that isn't self-closing; its body ends at its first own
// end tag outside comments, CDATA sections and processing instructions,
// where Python TTP's XML parser ends it (#582; see textBodyEnd). A start
// tag without one has no body here, so the XML reader reports it as not
// closed.
//
// gottp reads a text body's '<' as text, as the short tag rules do for
// short names (#262, #269), so documentation, macro code or an input's
// text can hold "<group>" as a word. Python TTP reads it as a tag, and
// fails to load the template when it isn't closed ("mismatched tag").
func textBodyAt(text string, i int, isShort bool) (int, int) {
	return textBodyAtScan(newLiteralScan(text), i, isShort)
}

// textBodyAtScan is textBodyAt with the text's literalScan.
func textBodyAtScan(lit *literalScan, i int, isShort bool) (int, int) {
	text := lit.text
	if strings.HasPrefix(text[i:], "</") {
		return -1, -1
	}
	name := tagNameAt(text, i+1, knownTags)
	canon := name
	if name == "" && isShort {
		name, canon = caseTagAt(text, i+1)
	}
	if name == "" || !textBodyTags[canon] {
		return -1, -1
	}
	gt := longTagEnd(text, i+1+len(name))
	if gt < 0 || text[gt-1] == '/' {
		return -1, -1
	}
	if k := textBodyEnd(lit, gt+1, name); k >= 0 {
		return gt + 1, k
	}
	return -1, -1
}

// textBodyEnd returns the offset of the end tag (</name>, with optional
// whitespace before the '>') that ends a text body starting at from, or
// -1. A "</name" in a comment, CDATA section or processing instruction is
// text, as Python TTP's XML parser reads it (#582, #586 review). textBodyAt
// and scanShortTags both end a body here, so they agree.
func textBodyEnd(lit *literalScan, from int, name string) int {
	text := lit.text
	for j := from; j < len(text); {
		k := strings.IndexByte(text[j:], '<')
		if k < 0 {
			break
		}
		k += j
		if end := lit.end(k, true); end >= 0 {
			j = end
			continue
		}
		if !strings.HasPrefix(text[k:], "</"+name) {
			j = k + 1
			continue
		}
		e := k + 2 + len(name)
		for e < len(text) && strings.IndexByte(" \t\r\n", text[e]) >= 0 {
			e++
		}
		if e < len(text) && text[e] == '>' {
			return k
		}
		j = k + 2
	}
	return -1
}

// writeTextBody writes a text body (see textBodyAt), with each '<'
// escaped but those of CDATA sections, comments and processing
// instructions, which the XML reader drops as ElementTree does (#586
// review).
func writeTextBody(b *strings.Builder, body string) {
	lit := newLiteralScan(body)
	for i := 0; i < len(body); i++ {
		if body[i] != '<' {
			b.WriteByte(body[i])
			continue
		}
		if end := lit.end(i, true); end >= 0 {
			b.WriteString(body[i:end])
			i = end - 1
			continue
		}
		b.WriteString("&lt;")
	}
}

// groupTagDelta returns 1 for the start tag of a group (<group>, or a
// short or not lower-case group tag read as a tag) at i, -1 for its end
// tag, and 0 for any other tag or a self-closing one. short is
// scanShortTags's.
func groupTagDelta(text string, i int, short map[int]int) int {
	closing := strings.HasPrefix(text[i:], "</")
	nameAt := i + 1
	if closing {
		nameAt++
	}
	end, isShort := short[i]
	switch {
	case tagNameAt(text, nameAt, []string{"group"}) != "":
		if !closing {
			gt := longTagEnd(text, nameAt+len("group"))
			if gt < 0 || text[gt-1] == '/' {
				return 0
			}
		}
	case isShort:
		name := tagNameAt(text, nameAt, shortTags)
		if name == "" {
			name = caseTagName(text, nameAt)
		}
		if name != "group" && !groupTagNames[name] {
			return 0
		}
		if !closing && text[end-2] == '/' {
			return 0
		}
	default:
		return 0
	}
	if closing {
		return -1
	}
	return 1
}

// tagNameAt returns the tag name in tags that text has at i (just after
// '<' or '</'), followed by whitespace, '>' or '/', or "".
func tagNameAt(text string, i int, tags []string) string {
	rest := text[i:]
	for _, tag := range tags {
		if !strings.HasPrefix(rest, tag) {
			continue
		}
		if len(tag) == len(rest) {
			return tag
		}
		switch rest[len(tag)] {
		case ' ', '\t', '\n', '\r', '>', '/':
			return tag
		}
	}
	return ""
}

// shortTagStarts returns the offsets of the '<' of each short tag (see
// shortTags) in text that is read as a tag (see scanShortTags).
func shortTagStarts(text string) map[int]bool {
	spans, _ := scanShortTags(text)
	starts := make(map[int]bool, len(spans))
	for start := range spans {
		starts[start] = true
	}
	return starts
}

// ShortTagSpans returns the byte offsets [start, end) of each short tag
// name's tag (<g ...>, </g>, <o .../>) in a template that the parser reads
// as a tag, in order, so the editor can highlight just those (see
// scanShortTags).
func ShortTagSpans(text string) [][2]int {
	spans, _ := scanShortTags(text)
	out := make([][2]int, 0, len(spans))
	for start, end := range spans {
		out = append(out, [2]int{start, end})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// bodyName is a short start tag name in a body that scanShortTags skips.
type bodyName struct {
	off int    // offset of '<'
	tag string // the long tag whose body it is in
}

// scanTag is a tag found by scanShortTags.
type scanTag struct {
	name    string // as written: XML end tags match their start tag's case
	canon   string // name in lower case
	start   int    // offset of '<'
	end     int    // offset just after '>'
	short   bool   // a short tag name, or a tag name not in lower case (see caseTags)
	closing bool
	self    bool   // <name .../>
	text    string // why a short tag is read as text, or ""
	// closedAt is the offset of the closing tag of a start tag read as
	// text, or -1; folded marks such a closing tag, whose warning is its
	// start tag's.
	closedAt int
	folded   bool
}

// scanShortTags decides which short tag names (see shortTags) in text are
// tags, and returns the offsets of their '<', each mapped to the offset
// just after its '>'. Python TTP reads the whole template as XML, where
// every short name is a tag; gottp reads a '<' that doesn't start a tag as
// text, and a short name can well be data ("<i>" in a group's line). So a
// short name is a tag only where its long form would make sense:
//
//   - It must be well formed: <name ...>, <name .../> or </name>.
//     CDATA sections, comments and the bodies of <macro>, <doc>, <input>,
//     <vars>, <variables> and <lookup> are skipped: their short names are
//     text (code, documentation or data). A short start tag in an input,
//     vars or lookup body gets a warning, as TTP drops it from the body.
//   - It is text when it is <i>, <in>, <o>, <out> or <v> inside a group
//     (TTP's input, output and vars tags only mean something at a
//     template's top level); when one of its attributes that TTP doesn't
//     read on its long form holds "{{" (see ttpAttributes: <g id="{{ id
//     }}"> is SVG, <g name="ifs.{{ ifname }}"> is TTP's dynamic path); or
//     when its line has other text once the tags are taken out of it
//     (<td>, words): text before a start tag or after a closing tag. The
//     body between them doesn't count, so <out ...>"a","b"</out> is a tag.
//     A closing tag that closes such a start tag is text too.
//   - A <g> or <grp> start tag is text when the template text directly
//     around it is markup: it sits between a line-leading start tag that
//     TTP doesn't know (<svg>, <rect>, <td>) and that tag's end tag, or its
//     enclosing template text (its parent group's own lines, or the
//     top-level lines) has a line that starts with such a tag.
//   - The short tags left are paired with each other and with the long
//     tags (<group>, <input>, ...) on one stack, innermost first, as XML
//     nests them. If they all nest, they are all tags. If not (an unclosed
//     <g>, a stray </g>), none is: every short name is text, as before
//     gottp read short names, so a template that worked then keeps
//     working. Python TTP fails to parse such a template ("mismatched
//     tag").
//
// The warnings name each line with a short name read as text.
func scanShortTags(text string) (map[int]int, []string) {
	var (
		tokens   []scanTag
		covered  = make([]bool, len(text)) // bytes of tags and comments
		skipped  = make([]bool, len(text)) // bytes of skipped bodies (dataBodyTags)
		loose    []int                     // offsets of short names that are not well formed
		mismatch string                    // the first nesting problem
		inBody   []bodyName                // short start tags in skipped data bodies
		lit      = newLiteralScan(text)
	)
	cover := func(from, to int) {
		for k := from; k < to && k < len(text); k++ {
			covered[k] = true
		}
	}
	lineOf := func(off int) int { return strings.Count(text[:off], "\n") + 1 }
	fail := func(format string, args ...interface{}) {
		if mismatch == "" {
			mismatch = fmt.Sprintf(format, args...)
		}
	}

	// Find the tags.
	for i := 0; i < len(text); i++ {
		if text[i] != '<' {
			continue
		}
		rest := text[i:]
		if strings.HasPrefix(rest, "<![CDATA[") || strings.HasPrefix(rest, "<!--") {
			endTok := "]]>"
			if rest[1:4] == "!--" {
				endTok = "-->"
			}
			end := strings.Index(rest, endTok)
			if end < 0 {
				break
			}
			cover(i, i+end+len(endTok))
			i += end + len(endTok) - 1
			continue
		}
		closing := strings.HasPrefix(rest, "</")
		nameAt := i + 1
		if closing {
			nameAt++
		}
		name, isShort := tagNameAt(text, nameAt, knownTags), false
		if name == "" {
			name, isShort = tagNameAt(text, nameAt, shortTags), true
		}
		canon := name
		if name == "" {
			name, canon = caseTagAt(text, nameAt)
		}
		if name == "" {
			continue
		}
		var end int // offset of the tag's '>'
		if closing {
			// The closing tag is </name> with optional whitespace.
			end = nameAt + len(name)
			for end < len(text) && strings.IndexByte(" \t\r\n", text[end]) >= 0 {
				end++
			}
			if end >= len(text) || text[end] != '>' {
				end = -1
			}
		} else {
			end = longTagEnd(text, nameAt+len(name))
			if isShort && end >= 0 && strings.IndexByte(unquoted(text[nameAt:end]), '<') >= 0 {
				// "<i <b>": a '<' outside quotes ends no tag.
				end = -1
			}
		}
		if end < 0 {
			if isShort {
				loose = append(loose, i)
			}
			continue
		}
		tag := scanTag{name: name, canon: canon, start: i, end: end + 1, short: isShort, closing: closing,
			self: !closing && text[end-1] == '/', closedAt: -1}
		tokens = append(tokens, tag)
		cover(tag.start, tag.end)
		if !closing && !tag.self && (!isShort || name != canon) && dataBodyTags[canon] {
			// The body is text or data (Python code, documentation, an
			// input's text, vars, a lookup table): skip to the closing
			// tag, where textBodyAt ends it (#586 review), or to the end.
			bodyEnd := textBodyEnd(lit, tag.end, name)
			if bodyEnd < 0 {
				bodyEnd = len(text)
			}
			for j := tag.end; j < bodyEnd; j++ {
				skipped[j] = true
				if canon != "macro" && canon != "doc" && text[j] == '<' && tagNameAt(text, j+1, shortTags) != "" {
					inBody = append(inBody, bodyName{j, canon})
				}
			}
			i = bodyEnd - 1
		}
	}

	// A short tag with an attribute that TTP doesn't read holding "{{", or
	// whose line has text besides tags, is text.
	for k := range tokens {
		tag := &tokens[k]
		if !tag.short {
			continue
		}
		if !tag.closing {
			if attr := nonTTPTemplateAttr(text[tag.start:tag.end], tag.canon); attr != "" {
				tag.text = fmt.Sprintf("its attribute %s, which TTP doesn't read on <%s>, holds {{", attr, longName(tag.canon))
				continue
			}
		}
		// The text before a start tag and after a closing tag counts;
		// a tag's body, which may follow the start tag on its line
		// (<out ...>"a","b"</out>), doesn't.
		from, to := tag.start, tag.end
		if !tag.closing {
			from = strings.LastIndexByte(text[:tag.start], '\n') + 1
		}
		if tag.closing || tag.self {
			to = len(text)
			if nl := strings.IndexByte(text[tag.end:], '\n'); nl >= 0 {
				to = tag.end + nl
			}
		}
		for j := from; j < to; j++ {
			if !covered[j] && strings.IndexByte(" \t\r", text[j]) < 0 {
				tag.text = "its line has text besides tags"
				break
			}
		}
	}

	// Markup: lines that start with a tag TTP doesn't know (<svg ...>,
	// <rect .../>, <td>), outside comments and skipped bodies.
	type markupLine struct {
		off  int
		name string
		end  int // offset of its end tag, or -1
	}
	var markup []markupLine
	// Each name's end tags are found once, so a template with many markup
	// lines that never close (<br/>, <rect .../>) stays linear.
	endsOf := map[string][]int{}
	for ls := 0; ls < len(text); {
		p := ls
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		if name := markupTagName(text, p); name != "" && !covered[p] && !skipped[p] {
			ends, ok := endsOf[name]
			if !ok {
				ends = markupEndTags(text, name)
				endsOf[name] = ends
			}
			end := -1
			if i := sort.SearchInts(ends, p+1); i < len(ends) {
				end = ends[i]
			}
			markup = append(markup, markupLine{p, name, end})
		}
		nl := strings.IndexByte(text[ls:], '\n')
		if nl < 0 {
			break
		}
		ls += nl + 1
	}
	// A short group tag between a markup start tag and its end tag is
	// text (<svg>, then <g> in it).
	for k := range tokens {
		tag := &tokens[k]
		if !tag.short || tag.closing || tag.text != "" || !groupTagNames[tag.canon] {
			continue
		}
		for _, m := range markup {
			if m.off >= tag.start {
				break
			}
			if m.end > tag.start {
				tag.text = fmt.Sprintf("it is inside markup (<%s> at line %d)", m.name, lineOf(m.off))
				break
			}
		}
	}
	base := make([]string, len(tokens))
	for k := range tokens {
		base[k] = tokens[k].text
	}

	// Pair the tags, innermost first. A short group tag whose enclosing
	// template text (its parent group's own lines, or the top-level lines)
	// has a markup line is text, as on main (<svg id="{{ id }}"> then
	// <g>): that can make more such tags text, so pair until none changes.
	for {
		for k := range tokens {
			tokens[k].text, tokens[k].closedAt, tokens[k].folded = base[k], -1, false
		}
		mismatch = ""
		parent := make([]int, len(tokens))   // index of each tag's enclosing start tag, or -1
		markupIn := make(map[int]markupLine) // enclosing start tag (or -1) -> its first markup line
		var stack []int
		next := 0                               // the next markup line
		textOpen := make(map[string][]*scanTag) // short start tags read as text, by name
		inGroup := func() bool {
			for _, open := range stack {
				if groupTagNames[tokens[open].canon] || tokens[open].canon == "group" {
					return true
				}
			}
			return false
		}
		top := func() int {
			if len(stack) == 0 {
				return -1
			}
			return stack[len(stack)-1]
		}
		for k := range tokens {
			tag := &tokens[k]
			for ; next < len(markup) && markup[next].off < tag.start; next++ {
				if _, ok := markupIn[top()]; !ok {
					markupIn[top()] = markup[next]
				}
			}
			parent[k] = top()
			if tag.short && tag.text == "" && topLevelTags[tag.canon] && inGroup() {
				tag.text = "it is inside a group, where Python TTP reads it as a child group"
			}
			if tag.short && tag.text == "" && tag.closing && len(textOpen[tag.name]) > 0 &&
				(len(stack) == 0 || tokens[top()].name != tag.name) {
				tag.text = fmt.Sprintf("it closes a <%s> read as text", tag.name)
			}
			if tag.text != "" {
				open := textOpen[tag.name]
				switch {
				case tag.closing && len(open) > 0:
					open[len(open)-1].closedAt = tag.start
					tag.folded = true
					textOpen[tag.name] = open[:len(open)-1]
				case !tag.closing && !tag.self:
					textOpen[tag.name] = append(open, tag)
				}
				continue
			}
			switch {
			case tag.self:
				// Nothing to pair.
			case !tag.closing:
				stack = append(stack, k)
			case len(stack) > 0 && tokens[top()].name == tag.name:
				stack = stack[:len(stack)-1]
			case tag.short:
				if len(stack) == 0 {
					fail("</%s> at line %d closes no tag", tag.name, lineOf(tag.start))
				} else {
					open := tokens[top()]
					fail("</%s> at line %d closes <%s> from line %d", tag.name, lineOf(tag.start), open.name, lineOf(open.start))
				}
			default:
				// A long closing tag: pop to its start tag, if there is
				// one. Short tags left open in between don't nest. A long
				// tag that doesn't nest is the XML decoder's to report.
				for j := len(stack) - 1; j >= 0; j-- {
					open := tokens[stack[j]]
					if open.name != tag.name || open.short {
						continue
					}
					for _, o := range stack[j+1:] {
						if tokens[o].short {
							fail("<%s> at line %d is not closed before </%s> at line %d", tokens[o].name, lineOf(tokens[o].start), tag.name, lineOf(tag.start))
							break
						}
					}
					stack = stack[:j]
					break
				}
			}
		}
		for ; next < len(markup); next++ {
			if _, ok := markupIn[top()]; !ok {
				markupIn[top()] = markup[next]
			}
		}
		for _, open := range stack {
			if tokens[open].short {
				fail("<%s> at line %d is never closed", tokens[open].name, lineOf(tokens[open].start))
				break
			}
		}
		changed := false
		for k := range tokens {
			tag := &tokens[k]
			if !tag.short || tag.closing || tag.text != "" || !groupTagNames[tag.canon] {
				continue
			}
			if m, ok := markupIn[parent[k]]; ok {
				base[k] = fmt.Sprintf("the template text around it is markup (<%s> at line %d)", m.name, lineOf(m.off))
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	type textName struct {
		off    int
		reason string
	}
	var asText []textName
	for _, off := range loose {
		asText = append(asText, textName{off, "it is not a well-formed tag"})
	}
	for _, b := range inBody {
		asText = append(asText, textName{b.off, fmt.Sprintf("it is in the body of <%s>, which is data; Python TTP drops a closed one from the body and fails to load an unclosed one", b.tag)})
	}
	cased := false // a tag name not in lower case is among the tags
	for _, tag := range tokens {
		cased = cased || tag.name != tag.canon
	}
	var starts map[int]int
	var warnings []string
	if mismatch != "" {
		names := "short tag names (<g>, <i>, <o>, ...)"
		if cased {
			names = "short tag names (<g>, <i>, <o>, ...) and tag names not in lower case (<Group>, <OUTPUT>, ...)"
		}
		warnings = append(warnings, fmt.Sprintf("%s are all read as text, not as tags, because they don't nest as XML tags: %s (Python TTP fails to parse this template: \"mismatched tag\")", names, mismatch))
	}
	for _, tag := range tokens {
		switch {
		case !tag.short:
		case tag.folded:
		case tag.text != "":
			reason := tag.text
			if tag.closedAt >= 0 && lineOf(tag.closedAt) != lineOf(tag.start) {
				reason += fmt.Sprintf(" (so is its </%s> at line %d)", tag.name, lineOf(tag.closedAt))
			}
			asText = append(asText, textName{tag.start, reason})
		case mismatch != "":
			asText = append(asText, textName{tag.start, "the short tags don't nest"})
		default:
			if starts == nil {
				starts = make(map[int]int)
			}
			starts[tag.start] = tag.end
		}
	}
	sort.Slice(asText, func(i, j int) bool { return asText[i].off < asText[j].off })
	lastLine := 0
	for _, t := range asText {
		line := lineOf(t.off)
		if line == lastLine {
			continue
		}
		lastLine = line
		nameAt := t.off + 1
		if strings.HasPrefix(text[t.off:], "</") {
			nameAt++
		}
		kind, name := "short tag name", tagNameAt(text, nameAt, shortTags)
		if name == "" {
			kind, name = "tag name", text[nameAt:nameAt+len(caseTagName(text, nameAt))]
		}
		ttp := " (Python TTP reads it as a tag)"
		if strings.Contains(t.reason, "Python TTP") {
			// The reason says how TTP reads it.
			ttp = ""
		}
		warnings = append(warnings, fmt.Sprintf("%s <%s> at line %d is read as text, not as a tag, because %s: %q%s", kind, name, line, t.reason, lineText(text, t.off), ttp))
	}
	return starts, warnings
}

// unquoted returns s with its quoted parts ("...", '...') taken out.
func unquoted(s string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// lineText returns the line of text holding offset off, without its line
// break.
func lineText(text string, off int) string {
	start := strings.LastIndexByte(text[:off], '\n') + 1
	end := strings.IndexByte(text[off:], '\n')
	if end < 0 {
		return strings.TrimRight(text[start:], "\r")
	}
	return strings.TrimRight(text[start:off+end], "\r")
}

// longTagEnd returns the offset of the '>' that ends the start tag of a
// long tag whose name ends at i, skipping quoted attribute values, or -1.
func longTagEnd(text string, i int) int {
	var quote byte
	for ; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return -1
}

// isKnownTagStart checks if the '<' at position i in text starts a known
// TTP XML tag, closing tag, comment, or processing instruction.
func isKnownTagStart(text string, i int) bool {
	rest := text[i+1:] // everything after '<'
	if len(rest) == 0 {
		return false
	}
	// XML comment: <!-- or CDATA: <![CDATA[
	if rest[0] == '!' {
		return true
	}
	// XML processing instruction: <?
	if rest[0] == '?' {
		return true
	}
	// Closing tag: </tagname
	j := i + 1
	if rest[0] == '/' {
		j++
	}
	return tagNameAt(text, j, knownTags) != ""
}

// ParseTemplate parses a TTP template from XML text
func ParseTemplate(templateText string) (*Template, error) {
	return ParseTemplateWithOptions(templateText, Options{})
}

// ParseTemplateWithOptions is ParseTemplate with options.
func ParseTemplateWithOptions(templateText string, opts Options) (*Template, error) {
	root, stray, shortTagWarnings, err := parseRoot(templateText)
	if err != nil {
		return nil, err
	}
	policy := sandbox.Policy{Enabled: opts.Sandbox, Skip: opts.SkipFiles}
	anonymous := len(root.Children) == 0 // before <extend> tags are expanded, as in TTP
	// Python TTP replaces each <extend> tag with the extended template's
	// tags before it reads the template (handle_extend).
	extendWarnings, err := expandExtends(&root, policy, opts.GoMacro)
	if err != nil {
		return nil, err
	}

	tmpl := &Template{
		goMacro:       opts.GoMacro,
		skipFiles:     opts.SkipFiles,
		mem:           opts.Mem,
		Name:          "_root_template_",
		ResultsMethod: "per_input",
		PathChar:      ".",
		Vars:          make(map[string]interface{}),
		Groups:        []*Group{},
		Inputs:        []*Input{},
		Outputs:       []*Output{},
		Lookups:       []*Lookup{},
		Macros:        []*Macro{},
		Templates:     []*Template{},
		Sandbox:       opts.Sandbox,
		BasePath:      opts.BasePath,
		Text:          rootText(root, anonymous, templateText),
	}

	// Extract template attributes
	for key, value := range root.Attrs {
		switch key {
		case "name":
			tmpl.Name = value
		case "base_path":
			tmpl.BasePath = value
		case "results":
			tmpl.ResultsMethod = value
		case "pathchar":
			tmpl.PathChar = value
		}
	}

	// Parse child elements
	if err := tmpl.parseElements(root.Children); err != nil {
		return nil, err
	}

	tmpl.applyTopText(root.Content, root.Children, false)
	// Text beside the top-level tags (e.g. after a top-level <group> or
	// <template>): Python TTP wraps the template in <template>, where that
	// text sits beside tags, so it is ignored.
	if line := FirstTextLine(stray); line != "" {
		tmpl.Warnings = append(tmpl.Warnings, TopTextIgnoredWarning(line))
	}
	warnings := append(shortTagWarnings, extendWarnings...)
	tmpl.Warnings = append(warnings, tmpl.Warnings...)

	return tmpl, nil
}

// parseRoot reads a template's text into its root <template> element. It
// returns the text beside the top-level elements, when the template isn't
// one <template> element, and the warnings of the short tag scan.
func parseRoot(templateText string) (xmlElement, string, []string, error) {
	// Escape bare < and > inside <macro> and <doc> blocks before XML parsing
	templateText, bare, shortTagWarnings := escapeTemplateText(templateText)

	// Wrap in <template> tag if not present
	// (<Template> and <GROUP> too: TTP reads tag names in any case.)
	trimmed := strings.ToLower(strings.TrimSpace(templateText))
	lineShift := 0 // lines put in front of the template's text
	if !strings.HasPrefix(trimmed, "<template") && !strings.HasPrefix(trimmed, "<group") {
		templateText = "<template>\n" + templateText + "\n</template>"
		lineShift = 1
		bare = shiftOffsets(bare, len("<template>\n"))
	}

	// Parse XML - collect all top-level elements to handle multiple <template> sections.
	// Multiple sibling <template> elements are not valid XML (no single root), so we
	// wrap them in a synthetic root element before parsing.
	wrappedText := "<_root_>" + templateText + "</_root_>"
	reader := newXMLReader(wrappedText, lineShift)
	reader.bare = shiftOffsets(bare, len("<_root_>"))
	decoder := reader.decoder

	var topLevelElements []xmlElement
	var strayText strings.Builder // text beside the top-level elements
	var strayOffsets []int        // strayText's length at each top-level element
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Fallback: try the original unwrapped approach for backward
			// compatibility. A second error is final: wrapping the text
			// again and starting over (as gottp once did) never ends,
			// growing the text each time (#144).
			topLevelElements = nil
			strayOffsets = nil
			reader = newXMLReader(templateText, lineShift)
			reader.bare = bare
			decoder2 := reader.decoder
			for {
				tok2, err2 := decoder2.Token()
				if err2 == io.EOF {
					break
				}
				if err2 != nil {
					return xmlElement{}, "", nil, fmt.Errorf("failed to parse template XML: %w", err2)
				}
				switch t := tok2.(type) {
				case xml.StartElement:
					topLevelElements = append(topLevelElements, reader.parseXMLElement(t))
				}
			}
			break
		}

		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "_root_" {
				// Parse children of synthetic root
				for {
					innerTok, innerErr := decoder.Token()
					if innerErr == io.EOF {
						break
					}
					if innerErr != nil {
						break
					}
					switch it := innerTok.(type) {
					case xml.StartElement:
						strayOffsets = append(strayOffsets, strayText.Len())
						topLevelElements = append(topLevelElements, reader.parseXMLElement(it))
					case xml.CharData:
						strayText.Write(it)
					case xml.EndElement:
						if it.Name.Local == "_root_" {
							goto doneParsingRoot
						}
					}
				}
			} else {
				topLevelElements = append(topLevelElements, reader.parseXMLElement(t))
			}
		}
	}
doneParsingRoot:
	if reader.err != nil {
		return xmlElement{}, "", nil, fmt.Errorf("failed to parse template XML: %w", reader.err)
	}

	// Handle the case where we found multiple top-level <template> elements.
	// Python TTP behavior: multiple <template> tags create independent template sections,
	// each processed separately, with results merged.
	var root xmlElement
	templateElements := []xmlElement{}
	nonTemplateElements := []xmlElement{}

	for _, elem := range topLevelElements {
		if strings.ToLower(elem.XMLName.Local) == "template" {
			templateElements = append(templateElements, elem)
		} else {
			nonTemplateElements = append(nonTemplateElements, elem)
		}
	}

	if len(templateElements) > 1 {
		// Multiple <template> sections: create a synthetic root template that
		// contains them as child templates. This matches Python TTP's behavior
		// where each <template> section is processed independently.
		root = xmlElement{
			XMLName:  xml.Name{Local: "template"},
			Attrs:    make(map[string]string),
			Children: append(nonTemplateElements, templateElements...),
		}
	} else if len(templateElements) == 1 {
		// Single <template> section - use it as the root
		root = templateElements[0]
		// If there are non-template elements, add them as children
		if len(nonTemplateElements) > 0 {
			root.Children = append(nonTemplateElements, root.Children...)
		}
	} else if len(topLevelElements) > 0 && len(strayOffsets) == len(topLevelElements) {
		// A template that starts with <group> (not wrapped above):
		// Python TTP wraps it as "<template>\n" + text + "\n</template>"
		// (construct_etree), so its root holds the text beside the tags
		// too, which get_template writes (GetTemplate). The text is
		// returned in the root, not as stray text, so applyTopText warns
		// about it once.
		offsets := make([]int, len(strayOffsets))
		for i, o := range strayOffsets {
			offsets[i] = o + 1
		}
		root = xmlElement{
			XMLName:      xml.Name{Local: "template"},
			Attrs:        make(map[string]string),
			Content:      "\n" + strayText.String() + "\n",
			Children:     topLevelElements,
			ChildOffsets: offsets,
		}
		return root, "", shortTagWarnings, nil
	} else if len(topLevelElements) == 1 {
		// No <template> elements found - use the element as root
		root = topLevelElements[0]
	} else if len(topLevelElements) > 1 {
		// Several top-level elements without <template> (a template that
		// starts with <group>, which isn't wrapped above): they are all the
		// template's, as in Python TTP, which wraps such a template in
		// <template>. Only the first was kept before.
		root = xmlElement{
			XMLName:  xml.Name{Local: "template"},
			Attrs:    make(map[string]string),
			Children: topLevelElements,
		}
	}

	// Ensure root is template tag
	if strings.ToLower(root.XMLName.Local) != "template" {
		// Wrap content in template tag
		root = xmlElement{
			XMLName:  xml.Name{Local: "template"},
			Children: []xmlElement{root},
		}
	}
	return root, strayText.String(), shortTagWarnings, nil
}

// The starts of the compile warnings about template text outside any
// <group>, which gottp and Python TTP ignore: TopTextIgnoredWarning and
// nestedTopTextIgnoredWarning. The quoted first ignored line follows.
// gottp's parser package matches warnings by them (IsTextOutsideGroupWarning).
const (
	TopTextIgnoredPrefix       = "top-level text outside any <group> is ignored because the template has XML tags (as in Python TTP): "
	NestedTopTextIgnoredPrefix = "text outside any <group> in a nested <template> is ignored (as in Python TTP): "
)

// TopTextIgnoredWarning is the compile warning for text outside any
// <group> that is ignored because the template has XML tags; line is the
// first ignored line.
func TopTextIgnoredWarning(line string) string {
	return TopTextIgnoredPrefix + strconv.Quote(line)
}

// nestedTopTextIgnoredWarning is the compile warning for text outside any
// <group> in a nested <template>, which Python TTP never parses.
func nestedTopTextIgnoredWarning(line string) string {
	return NestedTopTextIgnoredPrefix + strconv.Quote(line)
}

// IsTextOutsideGroupWarning reports whether w is a compile warning about
// template text outside any <group> (TopTextIgnoredWarning or its nested
// <template> variant).
func IsTextOutsideGroupWarning(w string) bool {
	return strings.HasPrefix(w, TopTextIgnoredPrefix) || strings.HasPrefix(w, NestedTopTextIgnoredPrefix)
}

// FirstTextLine returns the first non-blank line of text, trimmed, or "".
func FirstTextLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// NewImplicitAnonymousGroup returns the group Python TTP makes of a
// template's text when the template has no child tags.
func NewImplicitAnonymousGroup(text string) *Group {
	// Python TTP wraps such a template as <group name="_anonymous_">
	// (ttp/ttp.py:1396-1401), not as an unnamed <group>: the path has no
	// "*", so one match gives a dict and several give a list (#62).
	return &Group{
		Name:       "_anonymous_",
		Pattern:    strings.TrimRight(strings.TrimLeft(text, "\r\n"), " \t\r\n"),
		TailStart:  -1,
		Groups:     []*Group{},
		Attributes: make(map[string]string),
	}
}

// applyTopText ports Python TTP's rule for a template's text outside any
// child tag (ttp/ttp.py construct_etree, "if not list(template_ET)"): it
// becomes an implicit _anonymous_ group only when the template has no
// child tags at all. With any tag present (<vars>, <macro>, <doc>,
// <input>, <group>, ...) the text is ignored, and a warning says so.
//
// The <extend> tags are expanded by then (expandExtends): an extended
// template that is only text added its text, and other extended templates
// added their tags.
//
// A nested <template> never gets an implicit group: TTP builds it from
// ET.tostring(element, encoding="UTF-8"), bytes that construct_etree
// formats as "b'...'" when it wraps them, so its text never parses.
func (t *Template) applyTopText(text string, children []xmlElement, nested bool) {
	line := FirstTextLine(text)
	if line == "" {
		return
	}
	switch {
	case nested:
		t.Warnings = append(t.Warnings, nestedTopTextIgnoredWarning(line))
	case len(children) == 0 && unknownTag(text) != "":
		// gottp reads an unknown tag as text, but Python TTP parses it as
		// an (invalid) child element, so the template has a tag and the
		// text is not an implicit group.
		tag := unknownTag(text)
		t.Warnings = append(t.Warnings, fmt.Sprintf("unknown tag <%s> is ignored (Python TTP logs \"invalid tag\")", tag))
		t.Warnings = append(t.Warnings, TopTextIgnoredWarning(line))
	case len(children) == 0:
		t.Groups = append(t.Groups, NewImplicitAnonymousGroup(text))
	default:
		t.Warnings = append(t.Warnings, TopTextIgnoredWarning(line))
	}
}

// unknownTagRe finds a well-formed element with an unknown tag name at the
// start of a line: <name ...>...</name> or <name .../>. gottp escapes such
// tags into text (see escapeContentBlocks), while Python TTP's XML parser
// sees them as child elements. Bare '<' in template text (for example
// "for <{{ vr }}>") doesn't match, because a tag name starts with a letter
// or '_' and needs a closing tag or "/>".
var unknownTagRe = regexp.MustCompile(`(?m)^[ \t]*<([A-Za-z_][\w.-]*)(?:\s[^<>]*)?(/>|>[\s\S]*?</([A-Za-z_][\w.-]*)\s*>)`)

// unknownTag returns the name of the first well-formed unknown element in
// text (see unknownTagRe), or "" if there is none.
func unknownTag(text string) string {
	for _, m := range unknownTagRe.FindAllStringSubmatch(text, -1) {
		if m[2] == "/>" || m[3] == m[1] {
			return m[1]
		}
	}
	return ""
}

// parseElements parses child XML elements
func (t *Template) parseElements(elements []xmlElement) error {
	for _, elem := range elements {
		tagName := strings.ToLower(elem.XMLName.Local)

		switch tagName {
		case "template":
			childTmpl, err := parseChildTemplate(elem, len(t.Templates), t.BasePath, t.policy(), t.goMacro, t.mem)
			if err != nil {
				return err
			}
			t.Templates = append(t.Templates, childTmpl)
			t.Warnings = append(t.Warnings, childTmpl.Warnings...)

		case "v", "vars", "variables":
			if err := t.parseVars(elem); err != nil {
				return err
			}

		case "g", "grp", "group":
			group, err := t.parseGroup(elem)
			if err != nil {
				return err
			}
			t.Groups = append(t.Groups, group)

		case "i", "in", "input":
			input, err := t.parseInput(elem)
			if err != nil {
				return err
			}
			t.Inputs = append(t.Inputs, input)

		case "o", "out", "output":
			output, err := t.parseOutput(elem)
			if err != nil {
				return err
			}
			t.Outputs = append(t.Outputs, output)

		case "lookup":
			lookup, err := t.parseLookup(elem)
			if err != nil {
				return err
			}
			t.Lookups = append(t.Lookups, lookup)

		case "macro":
			macro, err := t.parseMacro(elem)
			if err != nil {
				return err
			}
			t.Macros = append(t.Macros, macro)

		case "doc":
			t.Doc += elem.Content + "\n"

		default:
			// Unknown tag, log warning but continue
			// TODO: add logging
		}
	}
	return nil
}

// groupOptions, inputOptions and outputOptions are the attribute names
// Python TTP reads in any case on <group>, <input> and <output>: the
// get_attributes of _group_class, _input_class and _outputter_class look
// up attr_name.lower() in their options and functions dicts. Any other
// attribute name (a group function such as contains=, an output function
// such as traverse=, an output's format=) is read only in lower case.
// TTP's _input_class sets load= and groups= defaults on the element
// before it reads the attributes, so a Load= or Groups= is overridden by
// the default: they are left out.
var (
	groupOptions = map[string]bool{
		"method": true, "input": true, "output": true, "name": true,
		"default": true, "chain": true, "functions": true,
	}
	inputOptions = map[string]bool{
		"name": true, "extensions": true, "filters": true, "url": true,
		"functions": true, "extract_commands": true,
	}
	outputOptions = map[string]bool{
		"name": true, "returner": true, "filename": true, "format_attributes": true,
		"path": true, "headers": true, "condition": true, "functions": true,
	}
)

// foldAttrNames returns attrs and their order with each name whose lower
// case is in options in lower case. Of two names that are then the same
// (Name= and name=), the later one's value wins, as TTP reads them in
// order; the name keeps the first one's place.
func foldAttrNames[V any](attrs map[string]V, order []string, options map[string]bool) (map[string]V, []string) {
	folded := false
	for _, key := range order {
		if lower := strings.ToLower(key); lower != key && options[lower] {
			folded = true
			break
		}
	}
	if !folded {
		return attrs, order
	}
	newAttrs := make(map[string]V, len(attrs))
	newOrder := make([]string, 0, len(order))
	for _, key := range order {
		name := key
		if lower := strings.ToLower(key); options[lower] {
			name = lower
		}
		if _, seen := newAttrs[name]; !seen {
			newOrder = append(newOrder, name)
		}
		newAttrs[name] = attrs[key]
	}
	return newAttrs, newOrder
}

// parseGroup parses a group element
func (t *Template) parseGroup(elem xmlElement) (*Group, error) {
	return t.parseGroupIn(elem, "")
}

// GroupLabel names a group in a warning: group "name", or for a group
// without a name, group "" (a child's name="") or anonymous group (no
// name=), followed by "in" and its parent's label, when it has a parent.
func GroupLabel(name string, named bool, parent string) string {
	switch {
	case name != "":
		return fmt.Sprintf("group %q", name)
	case named && parent != "":
		return `group "" in ` + parent
	case parent != "":
		return "anonymous group in " + parent
	}
	return "anonymous group"
}

// parseGroupIn is parseGroup for a group whose parent's label (see
// GroupLabel) is parent, "" for a top group.
func (t *Template) parseGroupIn(elem xmlElement, parent string) (*Group, error) {
	// TTP adds up a group's name, functions and chain options when one
	// is written twice in different case (<group Name="x" name="y"> is
	// the path x.y); gottp would keep only one, so it fails instead of
	// changing the results.
	seenOpt := map[string]string{}
	for _, key := range elem.AttrOrder {
		lower := strings.ToLower(key)
		if lower != "name" && lower != "functions" && lower != "chain" {
			continue
		}
		if prev, dup := seenOpt[lower]; dup {
			return nil, fmt.Errorf("<group> has both %s= and %s=: Python TTP combines them, gottp doesn't; write the option once", prev, key)
		}
		seenOpt[lower] = key
	}
	elem.Attrs, elem.AttrOrder = foldAttrNames(elem.Attrs, elem.AttrOrder, groupOptions)
	group := &Group{
		Attributes: make(map[string]string),
		Groups:     []*Group{},
		AttrOrder:  elem.AttrOrder,
	}

	// Extract attributes
	for key, value := range elem.Attrs {
		group.Attributes[key] = value

		switch key {
		case "name":
			group.Name = value
		case "input":
			group.Input = value
		case "output":
			group.Output = value
		case "method":
			group.Method = value
		case "functions":
			group.Functions = value
		case "chain":
			group.Chain = value
		case "macro":
			group.Macro = value
		case "void":
			// void attribute - if present (even empty), group results should be skipped
			// Store in attributes map, will be checked in runtime
		}
	}

	// Set pattern/content
	group.Pattern = elem.Content
	group.TailStart = -1
	_, named := group.Attributes["name"]
	label := GroupLabel(group.Name, named, parent)

	// Every child element is a child group, whatever its tag, as in TTP's
	// get_children: <output name="x">, <input> or <macro> inside a group
	// is a child group too (#305). The elements gottp's XML reading sees
	// here are <group>, <g> and <grp> and the lower-case long tags; the
	// short and not lower-case tag names (<o>, <Output>) and the tags TTP
	// doesn't know (<b>, <td>) are text (see scanShortTags and
	// unknownTagWarning).
	for childIdx, child := range elem.Children {
		if group.TailStart < 0 && childIdx < len(elem.ChildOffsets) {
			group.TailStart = elem.ChildOffsets[childIdx]
		}
		nestedGroup, err := t.parseGroupIn(child, label)
		if err != nil {
			return nil, err
		}
		group.Groups = append(group.Groups, nestedGroup)
	}
	if w := unknownTagWarning(label, elem.Content, elem.TagText); w != "" {
		t.Warnings = append(t.Warnings, w)
	}

	return group, nil
}

// elementStartRe finds an XML start tag: <name>, <name/>, or the same with
// attributes written name="value" or name='value'.
var elementStartRe = regexp.MustCompile(`<([A-Za-z_][\w.-]*)(?:\s+[A-Za-z_:][\w:.-]*\s*=\s*(?:"[^"<]*"|'[^'<]*'))*\s*(/?)>`)

// unknownTagWarning returns the warning for the tags in a group's text
// that TTP doesn't know (<b>, <td>, <svg>, <br/>), or "". gottp reads such
// a tag as text, so a template can match HTML-like data lines
// (<td>{{ v }}</td>), while Python TTP's XML parser reads every tag inside
// a group as a child group, whose lines then match on their own (#305).
// A tag counts when it is an element: self-closing, or with its end tag
// later in the text. The warning names the first such line and how many
// other lines have one.
//
// tagText is text with each '<' the template wrote as an entity (&lt;) or
// in CDATA masked (see xmlElement.TagText): such a '<' is text in Python
// TTP too, so it starts no tag and no end tag (#499). When it isn't
// text's length, every '<' counts.
func unknownTagWarning(groupLabel, text, tagText string) string {
	if len(tagText) != len(text) {
		tagText = text
	}
	var first, firstTag string
	others := 0
	seen := map[string]bool{}
	lastEnd := map[string]int{} // offset of the name's last end tag, or -1
	for _, m := range elementStartRe.FindAllStringSubmatchIndex(tagText, -1) {
		name := tagText[m[2]:m[3]]
		if tagNameAt(strings.ToLower(name), 0, caseTags) != "" || tagNameAt(name, 0, knownTags) != "" {
			// A TTP tag name read as text has a warning of its own
			// (scanShortTags).
			continue
		}
		if m[4] == m[5] { // not self-closing: its end tag must follow
			end, ok := lastEnd[name]
			if !ok {
				end = lastEndTag(tagText, name)
				lastEnd[name] = end
			}
			if end < m[1] {
				continue
			}
		}
		line := strings.TrimSpace(lineText(text, m[0]))
		if seen[line] {
			continue
		}
		seen[line] = true
		if first == "" {
			first, firstTag = line, name
			continue
		}
		others++
	}
	if first == "" {
		return ""
	}
	more := ""
	switch others {
	case 0:
	case 1:
		more = " (and 1 more line)"
	default:
		more = fmt.Sprintf(" (and %d more lines)", others)
	}
	return fmt.Sprintf("%s: tag <%s> is read as text, not as a tag: %q%s (Python TTP reads every tag inside a group as a child group, whose lines match on their own)", groupLabel, firstTag, first, more)
}

// lastEndTag returns the offset of the last end tag </name> (with optional
// whitespace before '>') in text, or -1.
func lastEndTag(text, name string) int {
	for i := len(text); i > 0; {
		j := strings.LastIndex(text[:i], "</"+name)
		if j < 0 {
			return -1
		}
		k := j + 2 + len(name)
		for k < len(text) && strings.IndexByte(" \t\r\n", text[k]) >= 0 {
			k++
		}
		if k < len(text) && text[k] == '>' {
			return j
		}
		i = j
	}
	return -1
}

// parseInput parses an input element as Python TTP's _input_class reads
// it (get_attributes): the tag's attributes, then the parameters in its
// body, which the load attribute's loader reads ("python" by default, so
// url = "..." lines; "yaml" and "json" too), as if they were attributes
// written where load= is (at the end when there is no load=), so a body
// parameter overrides an attribute written before it. With load="text"
// the body is the input's data instead.
func (t *Template) parseInput(elem xmlElement) (*Input, error) {
	elem.Attrs, elem.AttrOrder = foldAttrNames(elem.Attrs, elem.AttrOrder, inputOptions)
	input := &Input{
		Name:       "Default_Input",
		Groups:     []string{"all"},
		Attributes: make(map[string]string),
	}
	load := "python"
	if v, ok := elem.Attrs["load"]; ok {
		load = strings.TrimSpace(v)
	}
	order := append([]string(nil), elem.AttrOrder...)
	if len(order) < len(elem.Attrs) {
		// An element built without AttrOrder: its other attributes in
		// name order.
		seen := make(map[string]bool, len(order))
		for _, k := range order {
			seen[k] = true
		}
		var rest []string
		for k := range elem.Attrs {
			if !seen[k] {
				rest = append(rest, k)
			}
		}
		sort.Strings(rest)
		order = append(order, rest...)
	}
	if _, ok := elem.Attrs["load"]; !ok {
		order = append(order, "load")
	}
	for _, key := range order {
		if key == "load" {
			// Python TTP strips the load attribute (extract_load), so
			// load="text " is load="text".
			if _, ok := elem.Attrs["load"]; ok {
				input.Load = load
				input.Attributes["load"] = elem.Attrs["load"]
			}
			if load != "text" {
				if err := t.applyInputBody(input, elem.Content, load); err != nil {
					return nil, err
				}
			}
			continue
		}
		value, ok := elem.Attrs[key]
		if !ok {
			continue
		}
		input.Attributes[key] = value
		t.setInputParam(input, key, value)
	}
	input.Content = elem.Content
	return input, nil
}

// applyInputBody reads the parameters in an <input> tag's body with the
// loader load and sets them on input. Python TTP ignores a body that
// doesn't load (a Python SyntaxError, invalid YAML or JSON) or loads as an
// empty value, and logs why; a body that loads as any other value that
// isn't a dict (a YAML string, a list, a number) fails, as TTP's
// get_attributes fails on it with an AttributeError.
func (t *Template) applyInputBody(input *Input, content, load string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	loaded, err := t.loadTagBody("input", content, strings.ToLower(load))
	if fatal := fatalBodyError("input", err); fatal != nil {
		return fatal
	}
	if err != nil {
		t.Warnings = append(t.Warnings, fmt.Sprintf("<input> body not loaded: %v (Python TTP ignores it too)", err))
		return nil
	}
	if _, ok := loaded.(map[string]interface{}); !ok && !isEmptyValue(loaded) {
		// A python body that is one string literal is a docstring:
		// exec gives the dict {"__doc__": ...}, which sets no parameter.
		if _, isStr := loaded.(string); !(isStr && strings.ToLower(load) == "python") {
			return fmt.Errorf("<input name=%q> body loads with load=%q as a %s, not as input parameters (Python TTP fails with AttributeError: '%s' object has no attribute 'items'); add load=\"text\" to parse the body as data", input.Name, load, pyTypeName(loaded), pyTypeName(loaded))
		}
	}
	body, _ := loaded.(map[string]interface{})
	if len(body) > 0 {
		input.Parameters = body
	}
	if len(body) == 0 {
		t.Warnings = append(t.Warnings, fmt.Sprintf("<input name=%q> body is not input parameters with load=%q, so it is ignored, as Python TTP ignores it; add load=\"text\" to parse it as data", input.Name, load))
		return nil
	}
	// TTP reads the body's parameters as it reads attributes, whose
	// names fold to lower case.
	keys := bodyKeyOrder(content, body)
	body, keys = foldAttrNames(body, keys, inputOptions)
	for _, key := range keys {
		value := body[key]
		input.Attributes[key] = settingString(value)
		t.setInputParam(input, key, value)
	}
	return nil
}

// setInputParam sets the input parameter key, an attribute's text or a
// value from the tag's body (a string, or for url, extensions, filters and
// groups a list too), on input.
func (t *Template) setInputParam(input *Input, key string, value interface{}) {
	list := func(split bool) []string {
		switch v := value.(type) {
		case []interface{}:
			out := make([]string, 0, len(v))
			for _, item := range v {
				out = append(out, settingString(item))
			}
			return out
		case string:
			if !split {
				return []string{v}
			}
			out := strings.Split(v, ",")
			for i := range out {
				out[i] = strings.TrimSpace(out[i])
			}
			return out
		}
		return []string{settingString(value)}
	}
	addFunctionAttr := func() {
		for _, have := range input.FunctionAttrs {
			if have == key {
				return
			}
		}
		input.FunctionAttrs = append(input.FunctionAttrs, key)
	}
	switch key {
	case "name":
		input.Name = strings.TrimSpace(settingString(value))
	case "groups":
		input.Groups = list(true)
	case "url":
		// TTP reads a url string as one path (extract_urls), and a list
		// as several.
		input.URLs = list(false)
		input.URL = strings.Join(input.URLs, ",")
	case "extensions":
		// TTP reads a string as one extension; gottp splits it on commas
		// (extensions="txt,log"), which TTP would match against no file.
		input.Extensions = list(true)
	case "filters":
		// One regex, as in TTP: a regex may hold a comma.
		input.Filters = list(false)
	case "functions":
		input.Functions = settingString(value)
		addFunctionAttr()
	case "macro":
		input.Macro = settingString(value)
		addFunctionAttr()
	case "extract_commands":
		// extract_commands is a special attribute that maps to a function
		input.ExtractCommands = nil
		for _, c := range strings.Split(settingString(value), ",") {
			if c = strings.TrimSpace(c); c != "" {
				input.ExtractCommands = append(input.ExtractCommands, c)
			}
		}
		addFunctionAttr()
	}
}

// parseOutput parses an output element the way Python TTP's
// _outputter_class does: the tag's attributes, then the settings in its
// body, loaded with the load attribute's loader (Python by default, so
// "format = \"json\"" lines), which override attributes of the same name
// (extract_load). A body is not settings with load="text" or
// format="jinja2" (then it's the jinja2 template), and a body that doesn't
// load as a dict leaves the attributes as they are. TTP's tag_load (what
// is_equal compares with) is the loaded dict, or else the body's text.
func (t *Template) parseOutput(elem xmlElement) (*Output, error) {
	output := &Output{
		Attributes: make(map[string]string),
		Settings:   make(map[string]interface{}),
	}
	order := append([]string(nil), elem.AttrOrder...)
	for key, value := range elem.Attrs {
		output.Settings[key] = value
	}

	output.Content = elem.Content
	output.TagLoad = elem.Content
	load := "python"
	if v, ok := elem.Attrs["load"]; ok {
		load = strings.ToLower(strings.TrimSpace(v))
	}
	if elem.Attrs["format"] == "jinja2" {
		load = "text"
	}
	// include= adds the text of the files it names after the body's, as
	// TTP's load_struct does (every loader but text, which ignores it).
	var included []string
	if inc := elem.Attrs["include"]; inc != "" && load != "text" {
		var err error
		if included, err = readIncludeFiles(t.policy(), "output", inc); err != nil {
			return nil, err
		}
	}
	if load != "text" && (strings.TrimSpace(elem.Content) != "" || included != nil) {
		loaded, err := t.loadOutputBody(elem.Content, included, load)
		if fatal := fatalBodyError("output", err); fatal != nil {
			return nil, fatal
		}
		body, _ := loaded.(map[string]interface{})
		if err != nil {
			// Python TTP logs the error and keeps the attributes.
			t.Warnings = append(t.Warnings, fmt.Sprintf("<output> body not loaded: %v", err))
		} else if !isEmptyValue(loaded) {
			// tag_load = attribs if attribs else element.text: any value
			// the body loads that Python takes as true (a list too).
			output.TagLoad = loaded
		}
		if err == nil && len(body) > 0 {
			for _, key := range bodyKeyOrder(elem.Content, body) {
				if _, ok := output.Settings[key]; !ok {
					order = append(order, key)
				}
				output.Settings[key] = body[key]
			}
		}
	}
	// TTP reads the attributes and the body's settings together
	// (get_attributes(self.attributes)), so their names fold together.
	output.Settings, order = foldAttrNames(output.Settings, order, outputOptions)

	for _, key := range order {
		value := output.Settings[key]
		str := settingString(value)
		output.Attributes[key] = str

		switch key {
		case "name":
			output.Name = str
		case "format":
			output.Format = str
		case "macro":
			output.Macro = str
		case "functions":
			output.Functions = str
		case "path":
			output.Path = str
		case "returner":
			output.Returner = str
		case "headers":
			output.Headers = str
			if list, ok := value.([]interface{}); ok {
				parts := make([]string, len(list))
				for i, item := range list {
					parts[i] = settingString(item)
				}
				output.Headers = strings.Join(parts, ",")
			}
		}
	}

	output.SettingOrder = order
	for _, key := range order {
		if OutputFuncAttrs[key] {
			output.FuncAttrs = append(output.FuncAttrs, key)
		}
	}

	if output.Macro != "" {
		for _, key := range order {
			if key == "macro" || key == "functions" {
				output.MacroBeforeFunctions = key == "macro"
				break
			}
		}
	}

	return output, nil
}

// loadOutputBody loads an <output>'s body with the loader load names, as
// Python TTP's load_struct does: python (name = value lines, or else one
// Python literal, load_python_exec's eval), yaml and json (any value, not
// only a dict), and ini (which, as Python's configparser, needs a [section]
// header before its first key).
//
// included holds the text of the files the tag's include= names: each is
// added to content after a newline, as TTP's _get_include_data adds it,
// except with ini, where configparser reads the files and then the body,
// so the body's keys win.
func (t *Template) loadOutputBody(content string, included []string, load string) (interface{}, error) {
	if len(included) == 0 {
		return t.loadTagBody("output", content, load)
	}
	if load == "ini" {
		loader := variable.NewLoader()
		v, err := loader.LoadTag(content, included, load, "")
		for _, w := range loader.Warnings {
			t.Warnings = append(t.Warnings, strings.Replace(w, "<vars>", "<output>", 1))
		}
		return v, err
	}
	for _, inc := range included {
		content += "\n" + inc
	}
	return t.loadTagBody("output", content, load)
}

// loadTagBody is loadOutputBody for the body of a tag tag (output or
// input): warnings name the tag.
func (t *Template) loadTagBody(tag, content, load string) (interface{}, error) {
	loader := variable.NewLoader()
	defer func() {
		for _, w := range loader.Warnings {
			t.Warnings = append(t.Warnings, strings.Replace(w, "<vars>", "<"+tag+">", 1))
		}
	}()
	switch load {
	case "python":
		body, err := loader.LoadPythonLenient(content)
		if errors.Is(err, variable.ErrBytesVar) {
			return nil, err
		}
		if len(body) == 0 {
			if v, ok := variable.PythonLiteral(strings.TrimSpace(content)); ok {
				return v, nil
			}
			// gottp applies no settings from a body it can't read.
			return map[string]interface{}{}, nil
		}
		if err == nil && len(body) > 0 {
			// gottp reads the name = value lines and skips the rest, as
			// for <vars>; Python TTP execs the body, which fails.
			for _, nl := range loader.NotLiteral {
				if strings.ContainsAny(nl.Value, "\"';") {
					// Quotes or ';' that don't make a literal
					// (missing = "-"; sep = ";"): reading the value as
					// text would give garbage, so the line is skipped.
					if v, ok := body[nl.Key]; ok && (v == nl.Value || v == strings.Trim(nl.Value, `"'`)) {
						delete(body, nl.Key)
					}
					t.Warnings = append(t.Warnings, fmt.Sprintf("<%s> body line %q has a value that is not a Python literal; gottp can't read it, so it skips the line and applies the body's other settings (Python TTP execs the body as Python code)", tag, nl.Line))
					continue
				}
				t.Warnings = append(t.Warnings, fmt.Sprintf("<%s> body line %q has a value that is not a Python literal; gottp reads it as the text %q, but Python TTP can't run the body (it ignores the body on a SyntaxError and fails the parse on any other error)", tag, nl.Line, strings.Trim(nl.Value, `"'`)))
			}
			for _, line := range loader.Skipped {
				t.Warnings = append(t.Warnings, fmt.Sprintf("<%s> body line %q is not a Python name = value line; gottp skips it and applies the body's other settings, but Python TTP can't run the body (it ignores the body on a SyntaxError and fails the parse on any other error)", tag, line))
			}
		}
		return body, err
	case "yaml":
		var v interface{}
		if err := variable.UnmarshalYAML([]byte(content), &v); err != nil {
			return nil, fmt.Errorf("failed to parse YAML: %w", err)
		}
		return v, nil
	case "json":
		v, err := pyjson.Loads([]byte(content))
		if err != nil {
			return nil, fmt.Errorf("failed to parse JSON: %w", err)
		}
		return v, nil
	case "ini":
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			if !strings.HasPrefix(line, "[") {
				return nil, fmt.Errorf("unable to load ini: %q comes before any [section] header (Python's configparser: MissingSectionHeaderError)", line)
			}
			break
		}
	}
	return loader.Load(content, load)
}

// fatalBodyError returns err when it fails the compile of a tag tag's
// (output or input) body, as it fails a <vars> tag's: an ini interpolation
// error, which Python TTP raises when it loads the body, and a bytes value
// (b"x", a yaml !!binary), which TTP loads and gottp has no value for; nil
// for any other error, which TTP logs.
func fatalBodyError(tag string, err error) error {
	var interp *variable.INIInterpolationError
	if errors.Is(err, variable.ErrBytesVar) || errors.As(err, &interp) {
		return fmt.Errorf("<%s>: %w", tag, err)
	}
	return nil
}

// isEmptyValue reports whether Python takes v as false where TTP tests a
// loaded body: None, or an empty dict, list or string.
func isEmptyValue(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]interface{}:
		return len(x) == 0
	case []interface{}:
		return len(x) == 0
	case string:
		return x == ""
	case bool:
		return !x
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return false
}

// settingString is a setting's value as text: a string as it is, a bool
// or float as Python writes it, and anything else in Go's default format.
func settingString(value interface{}) string {
	switch v := value.(type) {
	case string:
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	case float64:
		return call.Str(v) // 1.0, as Python's str() writes it
	}
	return fmt.Sprint(value)
}

// bodyKeyOrder returns body's keys in the order text writes them (Python
// keeps a dict's insertion order; the loader's map doesn't): each key at
// its first "key =", "key:" or quoted "key" at a line start, else its
// first occurrence, with ties in name order.
func bodyKeyOrder(text string, body map[string]interface{}) []string {
	keys := make([]string, 0, len(body))
	pos := make(map[string]int, len(body))
	for key := range body {
		keys = append(keys, key)
		re := regexp.MustCompile(`(?m)^[ \t]*["']?` + regexp.QuoteMeta(key) + `["']?[ \t]*[=:]`)
		if loc := re.FindStringIndex(text); loc != nil {
			pos[key] = loc[0]
		} else if i := strings.Index(text, key); i >= 0 {
			pos[key] = i
		} else {
			pos[key] = len(text)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if pos[keys[i]] != pos[keys[j]] {
			return pos[keys[i]] < pos[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

// parseLookup parses a lookup element
func (t *Template) parseLookup(elem xmlElement) (*Lookup, error) {
	lookup := &Lookup{
		Load:       "python",
		Attributes: make(map[string]string),
	}

	// Extract attributes
	for key, value := range elem.Attrs {
		lookup.Attributes[key] = value

		switch key {
		case "name":
			lookup.Name = value
		case "load":
			lookup.Load = value
		case "include":
			lookup.Include = value
		case "key":
			lookup.Key = value
		}
	}

	lookup.Content = elem.Content
	if lookup.Include != "" {
		included, err := readIncludeFiles(t.policy(), "lookup", lookup.Include)
		if err != nil {
			return nil, err
		}
		lookup.Included = included
	}
	return lookup, nil
}

// parseMacro parses a macro element
func (t *Template) parseMacro(elem xmlElement) (*Macro, error) {
	macro := &Macro{
		Language:   "starlark", // default
		Attributes: make(map[string]string),
	}

	// Extract attributes
	for key, value := range elem.Attrs {
		macro.Attributes[key] = value

		switch key {
		case "language":
			macro.Language = value
		}
	}

	macro.Content = elem.Content
	return macro, nil
}

// parseVars parses a vars element, as Python TTP's parse_vars does: the
// tag's variables (load= picks the format, Python by default) update the
// template's variables, so a later tag overrides an earlier one, and a tag
// with a name= attribute also keeps its own variables, which a parse saves
// in the results at that path.
func (t *Template) parseVars(elem xmlElement) error {
	load := "python" // default
	name := ""       // name attribute (path in result structure)
	attrs := make(map[string]string)
	for key, value := range elem.Attrs {
		attrs[key] = value
		if key == "load" {
			load = value
		}
		if key == "name" {
			name = value
		}
	}

	var included []string
	if inc := attrs["include"]; inc != "" {
		var err error
		if included, err = readIncludeFiles(t.policy(), "vars", inc); err != nil {
			return err
		}
	}

	if _, named := elem.Attrs["name"]; named && attrs["include"] == "" {
		if why := varsLoadNone(elem.Content, load); why != "" {
			return fmt.Errorf("<vars name=%q>: AttributeError: 'NoneType' object has no attribute 'keys': %s, so Python TTP's parse_vars, which reads the keys a named tag loads, fails when it loads the template", name, why)
		}
	}

	if strings.EqualFold(load, "text") && (elem.Content != "" || attrs["include"] != "") {
		// load_text returns the text, and parse_vars's self.vars.update of
		// a non-empty str raises (each element is one character).
		return fmt.Errorf("<vars load=%q>: ValueError: dictionary update sequence element #0 has length 1; 2 is required: Python TTP's text loader returns the tag's text, which parse_vars can't add to the variables, so it fails when it loads the template", load)
	}

	_, named := elem.Attrs["name"]
	if strings.EqualFold(load, "python") && attrs["include"] == "" {
		// A syntax error Python's compile is sure to raise: TTP's
		// load_python logs it and loads nothing, and parse_vars then
		// fails reading a named tag's keys (#413).
		if err := variable.PythonSyntaxCheck(elem.Content); err != nil {
			if named {
				return fmt.Errorf("<vars name=%q>: AttributeError: 'NoneType' object has no attribute 'keys': its python body has a %v, so Python TTP's load_python loads None and parse_vars, which reads the keys a named tag loads, fails when it loads the template", name, err)
			}
			t.Warnings = append(t.Warnings, fmt.Sprintf("<vars> tag not loaded: %v", err))
			elem.Content = ""
		}
	}

	parsed := make(map[string]interface{})
	var order variable.VarsOrder
	var top []string
	if strings.TrimSpace(elem.Content) != "" || included != nil {
		loader := variable.NewLoader()
		loader.Mem = t.mem
		vars, err := loader.LoadTag(elem.Content, included, load, attrs["key"])
		if errors.Is(err, memlimit.ErrLimit) {
			return fmt.Errorf("<vars>: %w", err)
		}
		order = loader.KeyOrder(vars)
		top = loader.TopKeyOrder(vars)
		t.Warnings = append(t.Warnings, loader.Warnings...)
		t.Warnings = append(t.Warnings, PythonLineWarnings("vars", loader)...)
		if strings.EqualFold(load, "python") {
			t.VarsUnread = append(t.VarsUnread, varsUnread(loader)...)
		}
		var interp *variable.INIInterpolationError
		if errors.Is(err, variable.ErrBytesVar) || errors.As(err, &interp) {
			// Python TTP loads a bytes value, which gottp can't, and
			// raises a configparser interpolation error.
			return fmt.Errorf("<vars>: %w", err)
		}
		if named && strings.EqualFold(load, "python") {
			if err := namedPythonVarsError(name, elem.Content, vars, err, loader); err != nil {
				return err
			}
		}
		if err != nil {
			// Python TTP logs the error and loads nothing from the tag.
			t.Warnings = append(t.Warnings, fmt.Sprintf("<vars> tag not loaded: %v", err))
		}
		for k, v := range vars {
			parsed[k] = v
		}
	}

	if t.Vars == nil {
		t.Vars = make(map[string]interface{})
	}
	for k, v := range parsed {
		t.Vars[k] = v
	}
	if t.VarsKeyOrder == nil {
		t.VarsKeyOrder = variable.VarsOrder{}
	}
	t.VarsKeyOrder.SetVars(parsed, order)
	if name != "" {
		t.VarsWithName = append(t.VarsWithName, &VarsWithName{
			Name:       name,
			Load:       load,
			Attributes: attrs,
			Vars:       parsed,
			KeyOrder:   top,
		})
	}
	return nil
}

// namedPythonVarsError is the compile error of a named python <vars> tag
// whose body gottp couldn't read in full (#413), or nil. Python TTP execs
// the body: a syntax error makes load_python return None, and parse_vars
// then raises reading a named tag's keys; other code runs and can set
// variables gottp's name = value reading doesn't see. A named tag's
// variables are saved in the results, so gottp fails the compile rather
// than save other ones. body is the tag's text (empty with include=),
// vars and loadErr what the loader loaded from it.
//
// A body with lines gottp skips (pass, if x:, x += 1) or values that
// aren't literals (1 + 2) is run as Python code too, as a Starlark macro
// block (macro.ExecPythonVars): when that gives the variables gottp read,
// the tag loads, as before; when it gives others, or can't run, the
// compile fails. Running it is no proof of TTP's result, so it only
// keeps loading what gottp already loaded.
func namedPythonVarsError(name, body string, vars map[string]interface{}, loadErr error, loader *variable.Loader) error {
	var syn *variable.PythonSyntaxError
	switch {
	case errors.As(loadErr, &syn):
		return fmt.Errorf("<vars name=%q>: AttributeError: 'NoneType' object has no attribute 'keys': its python body has a %v, so Python TTP's load_python loads None and parse_vars, which reads the keys a named tag loads, fails when it loads the template", name, loadErr)
	case loadErr != nil:
		return fmt.Errorf("<vars name=%q>: its python body doesn't load (%v); Python TTP runs it as Python code, and either fails when it loads the template (a syntax error loads None, whose keys a named tag reads) or saves variables gottp can't read, so gottp fails the compile", name, loadErr)
	case len(loader.Skipped) == 0 && len(loader.NotLiteral) == 0:
		return nil
	}
	what := ""
	if len(loader.Skipped) > 0 {
		what = fmt.Sprintf("%s of its python body is not a name = value line gottp can read", skippedStatement(loader.Skipped[0]))
	} else {
		nl := loader.NotLiteral[0]
		what = fmt.Sprintf("the value of %q in its python body, %s, is not a Python literal", nl.Key, nl.Value)
	}
	if body == "" {
		return fmt.Errorf("<vars name=%q>: %s; Python TTP runs the body as Python code, and either fails when it loads the template or saves variables gottp doesn't read, so gottp fails the compile", name, what)
	}
	ran, err := macro.ExecPythonVars(body)
	if err != nil {
		return fmt.Errorf("<vars name=%q>: %s, and running the body as Python code in gottp fails (%v); Python TTP runs it, and either fails when it loads the template or saves variables gottp can't read, so gottp fails the compile", name, what, err)
	}
	if k, ok := varsDiffer(vars, ran); ok {
		return fmt.Errorf("<vars name=%q>: %s, and running the body as Python code sets %s to %s where gottp's reading of its name = value lines gives %s; Python TTP runs it, so gottp fails the compile rather than save another value", name, what, k, varText(ran, k), varText(vars, k))
	}
	return nil
}

// varsDiffer returns the first name (sorted) whose value differs in a and
// b, by their JSON text, or false when they hold the same variables.
func varsDiffer(a, b map[string]interface{}) (string, bool) {
	names := make([]string, 0, len(a)+len(b))
	for k := range a {
		names = append(names, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		x, inA := a[k]
		y, inB := b[k]
		if inA != inB {
			return k, true
		}
		jx, errX := json.Marshal(x)
		jy, errY := json.Marshal(y)
		if errX != nil || errY != nil || string(jx) != string(jy) {
			return k, true
		}
	}
	return "", false
}

// varText is vars[k]'s JSON text, or "no value".
func varText(vars map[string]interface{}, k string) string {
	v, ok := vars[k]
	if !ok {
		return "no value"
	}
	j, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(j)
}

// varsLoadNone says why Python TTP's load_struct loads None for a <vars>
// body content in format load without include=, or returns "": an empty
// body (in any format), a json body that isn't JSON or is null, a yaml
// body that is null (blank, only comments, "---" or "null"), and a python
// body of comments only (exec defines nothing and eval raises
// SyntaxError). A python body with other syntax errors loads None too,
// which gottp's python reading can't tell; a yaml body that doesn't parse
// loads {} in TTP.
func varsLoadNone(content, load string) string {
	if content == "" {
		return "its body is empty"
	}
	switch strings.ToLower(load) {
	case "json":
		v, err := pyjson.Loads([]byte(content))
		if err != nil {
			return "its json body doesn't parse"
		}
		if v == nil {
			return "its json body is null"
		}
	case "yaml":
		var v interface{}
		if err := variable.UnmarshalYAML([]byte(content), &v); err == nil && v == nil {
			return "its yaml body is null"
		}
	case "python":
		if strings.TrimSpace(content) == "" {
			return ""
		}
		for _, line := range strings.Split(content, "\n") {
			if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
				return ""
			}
		}
		return "its python body is only comments"
	}
	return ""
}

// PythonLineWarnings describes the lines of a python <vars> or <lookup>
// body (tag) that loader read differently from Python TTP, which runs the
// body as Python code: lines it skipped, and values it kept as their text.
func PythonLineWarnings(tag string, loader *variable.Loader) []string {
	var out []string
	names := loader.SkippedNames()
	anyNames := loader.SkippedAny()
	for i, line := range loader.Skipped {
		var ns []string
		if i < len(names) {
			ns = names[i]
		}
		clause := skippedNamesClause(ns)
		if i < len(anyNames) && anyNames[i] {
			clause += ", and it may set any variable, so gottp can't tell the value of a variable read after it"
		}
		out = append(out, fmt.Sprintf("<%s> %s is not a name = value line; gottp skips it%s (Python TTP runs the text as Python code)", tag, skippedStatement(line), clause))
	}
	for _, nl := range loader.NotLiteral {
		out = append(out, fmt.Sprintf("<%s> %s = %s is not a Python literal; gottp reads it as text (Python TTP evaluates it as Python code)", tag, nl.Key, nl.Value))
	}
	return out
}

// VarsUnread is a statement of a python <vars> body gottp doesn't run
// (for, def, an if whose condition it can't evaluate, ...), or an
// assignment whose value it keeps as its text where Python evaluates it:
// Python TTP may give the variables Names other values than gottp's
// (#904).
type VarsUnread struct {
	Statement string
	// Names are the variables it may set; Any: it may set any variable
	// (as when Names is empty).
	Names []string
	Any   bool
}

// varsUnread are the statements loader didn't run or read as text.
func varsUnread(loader *variable.Loader) []VarsUnread {
	var out []VarsUnread
	names := loader.SkippedNames()
	anyNames := loader.SkippedAny()
	for i, s := range loader.Skipped {
		u := VarsUnread{Statement: s}
		if i < len(names) {
			u.Names = names[i]
		}
		u.Any = i < len(anyNames) && anyNames[i]
		out = append(out, u)
	}
	for _, nl := range loader.NotLiteral {
		out = append(out, VarsUnread{Statement: nl.Line, Names: []string{nl.Key}})
	}
	// A name set from one of those may hold what Python TTP gives it.
	for _, u := range loader.UnsureSet() {
		out = append(out, VarsUnread{Statement: u.Line, Names: []string{u.Key}})
	}
	return out
}

// skippedStatement names a python statement gottp doesn't run: line "x"
// for one on one line, and lines "if x:\n..." for one over several (#904).
func skippedStatement(stmt string) string {
	if strings.Contains(stmt, "\n") {
		return fmt.Sprintf("lines %q", stmt)
	}
	return fmt.Sprintf("line %q", stmt)
}

// skippedNamesClause tells which variables a statement gottp doesn't run
// may set, whose values gottp therefore can't tell.
func skippedNamesClause(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf(", so it can't tell the value of %s, which it may set", names[0])
	}
	return fmt.Sprintf(", so it can't tell the values of %s, which it may set", strings.Join(names, ", "))
}

// parseChildTemplate parses a child template element, the index-th child
// <template> of its parent. A child without a name attribute is named by
// its index ("0", "1", ...), as Python TTP's parse_template names it. It
// has its parent's base_path unless it sets its own, as Python TTP passes
// the parent's base_path to its child templates.
func parseChildTemplate(elem xmlElement, index int, basePath string, policy sandbox.Policy, goMacro func(string) bool, mem *memlimit.Meter) (*Template, error) {
	sandboxed := policy.Enabled
	// Python TTP builds a nested template as a template of its own, which
	// expands its own <extend> tags with its own macros.
	extendWarnings, err := expandExtends(&elem, policy, goMacro)
	if err != nil {
		return nil, err
	}
	// Instead of re-serializing to XML and re-parsing (which loses child elements),
	// directly build the Template struct from the already-parsed xmlElement.
	childTmpl := &Template{
		goMacro:       goMacro,
		skipFiles:     policy.Skip,
		mem:           mem,
		Warnings:      extendWarnings,
		Sandbox:       sandboxed,
		Name:          strconv.Itoa(index),
		BasePath:      basePath,
		ResultsMethod: "per_input",
		PathChar:      ".",
		Vars:          make(map[string]interface{}),
		Groups:        []*Group{},
		Inputs:        []*Input{},
		Outputs:       []*Output{},
		Lookups:       []*Lookup{},
		Macros:        []*Macro{},
		Templates:     []*Template{},
		Text:          elementText(elem),
	}

	// Extract template attributes
	for key, value := range elem.Attrs {
		switch key {
		case "name":
			childTmpl.Name = value
		case "base_path":
			childTmpl.BasePath = value
		case "results":
			childTmpl.ResultsMethod = value
		case "pathchar":
			childTmpl.PathChar = value
		}
	}

	// Parse child elements (groups, vars, inputs, outputs, etc.)
	if err := childTmpl.parseElements(elem.Children); err != nil {
		return nil, err
	}

	childTmpl.applyTopText(elem.Content, elem.Children, true)

	return childTmpl, nil
}

// xmlElement represents an XML element for parsing
type xmlElement struct {
	XMLName xml.Name
	Attrs   map[string]string
	// AttrOrder lists the attribute names in document order.
	AttrOrder []string
	Content   string
	Children  []xmlElement
	// ChildOffsets[i] is the length of Content when Children[i] started.
	ChildOffsets []int
	// TagText is Content with each '<' that the template wrote as an
	// entity (&lt;, &#60;, &#x3c;) or in a CDATA section replaced by
	// tagTextMask, so only the '<' written out read as tags
	// (unknownTagWarning, #499). It is "" or Content when Content has none.
	TagText string

	// The fields below are only for writing the template's text as
	// Python TTP keeps it (elementText, GetTemplate); parsing doesn't
	// read them.

	// Tail is the text after an element that an <extend> put in place of
	// the tag, in the template it came from (its ElementTree tail), which
	// TTP writes after it. HasTail marks such an element.
	Tail    string
	HasTail bool
	// SkipText lists ranges of Content that TTP doesn't keep: the blank
	// text after an expanded <extend> tag, its tail, which TTP's
	// handle_extend drops with the tag. gottp keeps a tail with template
	// lines (KNOWN_DIFFERENCES.md), so that one is written.
	SkipText [][2]int
}

// xmlReader reads a template's elements from an XML decoder. The decoder
// isn't strict, so where an element isn't closed by its own end tag it
// makes one up: an ancestor's end tag (</group>) closes it, and every
// element still open inside it. Python TTP fails to load such a template
// ("mismatched tag"), and reading it on would put the lines after the
// unclosed tag into it, so the reader keeps the first such element as an
// error. src is the decoder's input; lineShift is the number of lines put
// in front of the template's text.
type xmlReader struct {
	decoder   *xml.Decoder
	src       string
	lineShift int
	err       error
	// bare holds the offsets in src of the &lt; that escapeTemplateText
	// wrote for a '<' the template has as a character (see TagText).
	bare map[int]bool
	// prefixes maps a namespace URI an xmlns:p attribute declared to p,
	// so an error names an attribute as the template writes it.
	prefixes map[string]string
}

func newXMLReader(src string, lineShift int) *xmlReader {
	d := xml.NewDecoder(strings.NewReader(src))
	d.Strict = false
	return &xmlReader{decoder: d, src: src, lineShift: lineShift}
}

// line is the template's line number of the decoder's position.
func (r *xmlReader) line() int {
	line, _ := r.decoder.InputPos()
	if line -= r.lineShift; line < 1 {
		line = 1
	}
	return line
}

// checkEnd records an error when the end element just read is not the
// element's own end tag (or the end of a self-closing tag), but one the
// decoder made up. startLine is the element's line.
func (r *xmlReader) checkEnd(name string, startLine int) {
	if r.err != nil {
		return
	}
	off := int(r.decoder.InputOffset())
	if off > len(r.src) || strings.HasSuffix(r.src[:off], "/>") {
		return
	}
	i := strings.LastIndex(r.src[:off], "</")
	if i < 0 {
		return
	}
	got := strings.TrimRight(r.src[i+2:off], " \t\r\n>")
	if c := strings.LastIndexByte(got, ':'); c >= 0 {
		got = got[c+1:]
	}
	if got == name {
		return
	}
	if got == "_root_" || got == "template" && r.lineShift > 0 && off >= len(r.src)-len("\n</template></_root_>") {
		r.err = fmt.Errorf("<%s> at line %d is never closed (Python TTP fails to load this template: \"mismatched tag\")", name, startLine)
		return
	}
	r.err = fmt.Errorf("<%s> at line %d is not closed before </%s> at line %d (Python TTP fails to load this template: \"mismatched tag\")", name, startLine, got, r.line())
}

// parseXMLElement recursively parses an XML element
func (r *xmlReader) parseXMLElement(start xml.StartElement) xmlElement {
	decoder := r.decoder
	startLine := r.line()
	elem := xmlElement{
		XMLName:  start.Name,
		Attrs:    make(map[string]string),
		Children: []xmlElement{},
	}

	// Extract attributes. An attribute written twice isn't well-formed
	// XML: Python TTP fails to load the template ("duplicate attribute",
	// #782), where the decoder keeps both and gottp kept the last.
	for _, attr := range start.Attr {
		if attr.Name.Space == "xmlns" {
			if r.prefixes == nil {
				r.prefixes = map[string]string{}
			}
			r.prefixes[attr.Value] = attr.Name.Local
		}
	}
	for i, attr := range start.Attr {
		if r.err == nil && slices.ContainsFunc(start.Attr[:i], func(a xml.Attr) bool { return a.Name == attr.Name }) {
			name := attr.Name.Local
			if space := attr.Name.Space; space != "" {
				// The decoder gives a declared prefix's URI.
				if p, ok := r.prefixes[space]; ok {
					space = p
				}
				name = space + ":" + name
			}
			r.err = fmt.Errorf("<%s> at line %d has the attribute %s= twice (Python TTP fails to load this template: \"duplicate attribute\"); write it once", start.Name.Local, startLine, name)
		}
		if _, dup := elem.Attrs[attr.Name.Local]; !dup {
			elem.AttrOrder = append(elem.AttrOrder, attr.Name.Local)
		}
		elem.Attrs[attr.Name.Local] = attr.Value
	}

	// Parse children and content
	var contentParts, tagParts []string
	masked := false
	for {
		before := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}

		switch t := tok.(type) {
		case xml.StartElement:
			contentLen := 0
			for _, part := range contentParts {
				contentLen += len(part)
			}
			child := r.parseXMLElement(t)
			elem.Children = append(elem.Children, child)
			elem.ChildOffsets = append(elem.ChildOffsets, contentLen)
		case xml.EndElement:
			if t.Name == start.Name {
				r.checkEnd(start.Name.Local, startLine)
				elem.setContent(contentParts, tagParts, masked)
				return elem
			}
		case xml.CharData:
			text := string(t)
			tag := r.tagText(before, int(decoder.InputOffset()), text)
			masked = masked || tag != text
			contentParts = append(contentParts, text)
			tagParts = append(tagParts, tag)
		}
	}

	elem.setContent(contentParts, tagParts, masked)
	return elem
}

// setContent sets the element's Content and TagText from its text parts.
func (e *xmlElement) setContent(contentParts, tagParts []string, masked bool) {
	e.Content = strings.Join(contentParts, "")
	if masked {
		e.TagText = strings.Join(tagParts, "")
	}
}

// tagTextMask stands for a '<' that is text, not a tag, in TagText.
const tagTextMask = '\x00'

// ltEntityRe matches an entity for '<' at the start of the text.
var ltEntityRe = regexp.MustCompile(`^&(?:lt|#0*60|#[xX]0*3[cC]);`)

// tagText returns text, the character data the decoder read from
// src[from:to], with each '<' it holds that the template wrote as an
// entity or in a CDATA section replaced by tagTextMask (see TagText). The
// &lt; of r.bare stand for a '<' written out, which stays. When the '<'
// of the raw text and of text don't pair up, text is returned as is.
func (r *xmlReader) tagText(from, to int, text string) string {
	if !strings.Contains(text, "<") || from < 0 || to > len(r.src) || from > to {
		return text
	}
	raw := r.src[from:to]
	if strings.HasPrefix(raw, "<![CDATA[") {
		return strings.ReplaceAll(text, "<", string(tagTextMask))
	}
	var literal []bool // for each '<' in text: whether it is text
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '<':
			// Unreachable in practice (a CharData token's raw text only holds
			// '<' inside CDATA, handled above); kept so the counts stay aligned.
			literal = append(literal, false)
		case '&':
			if loc := ltEntityRe.FindStringIndex(raw[i:]); loc != nil {
				literal = append(literal, !r.bare[from+i])
				i += loc[1] - 1
			}
		}
	}
	if strings.Count(text, "<") != len(literal) {
		return text
	}
	b := []byte(text)
	k := 0
	for i, c := range b {
		if c != '<' {
			continue
		}
		if literal[k] {
			b[i] = tagTextMask
		}
		k++
	}
	return string(b)
}

// shiftOffsets returns the offsets moved by n.
func shiftOffsets(offsets map[int]bool, n int) map[int]bool {
	shifted := make(map[int]bool, len(offsets))
	for off := range offsets {
		shifted[off+n] = true
	}
	return shifted
}

// pyTypeName is Python's type name for a value a tag's body loads as.
func pyTypeName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case []interface{}:
		return "list"
	case map[string]interface{}:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}
