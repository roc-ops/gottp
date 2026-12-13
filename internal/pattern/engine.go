package pattern

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"
)

// Built-in pattern constants
const (
	PatternPHRASE   = `(?:\S+ {1})+?\S+`
	PatternROW      = `(?:\S+ +)+?\S+`
	PatternORPHRASE = `\S+|(?:\S+ {1})+?\S+`
	PatternDIGIT    = `\d+`
	PatternIP       = `(?:[0-9]{1,3}\.){3}[0-9]{1,3}`
	PatternPREFIX   = `(?:[0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}`
	PatternIPV6     = `(?:[a-fA-F0-9]{1,4}:|:){1,7}(?:[a-fA-F0-9]{1,4}|:?)`
	PatternPREFIXV6 = `(?:[a-fA-F0-9]{1,4}:|:){1,7}(?:[a-fA-F0-9]{1,4}|:?)/[0-9]{1,3}`
	PatternLINE     = `.+`
	PatternWORD     = `\S+`
	PatternMAC      = `(?:[0-9a-fA-F]{2}(?::|\.|\-)){5}(?:[0-9a-fA-F]{2})|(?:[0-9a-fA-F]{4}(?::|\.|\-)){2}(?:[0-9a-fA-F]{4})`
)

// Names of the indicator variables and functions. A template marks a line
// with these instead of capturing a value: {{ _start_ }}, {{ x | _end_ }}.
const (
	IndicatorStart      = "_start_"
	IndicatorEnd        = "_end_"
	IndicatorLine       = "_line_"
	IndicatorHeaders    = "_headers_"
	IndicatorExact      = "_exact_"
	IndicatorExactSpace = "_exact_space_"
	// VarIgnore is the variable name whose match is discarded.
	VarIgnore = "ignore"
)

// IsIndicatorVar reports whether a variable (or result key) named name is
// ignore, _start_, _end_ or _line_: a name whose match is never a result
// value of its own.
func IsIndicatorVar(name string) bool {
	return name == VarIgnore || IsMarkerVar(name)
}

// IsMarkerVar reports whether a variable (or result key) named name is
// _start_, _end_ or _line_. A match whose result has only such keys is a pure
// indicator match.
func IsMarkerVar(name string) bool {
	switch name {
	case IndicatorStart, IndicatorEnd, IndicatorLine:
		return true
	}
	return false
}

// IsNonCapturingVar reports whether a variable named name captures nothing:
// ignore, _start_, _end_, _exact_ or _exact_space_. Unlike IsIndicatorVar it
// excludes _line_, which captures the whole line. A standalone {{ _exact_ }}
// is a gottp extension: Python TTP reads it as a WORD variable named _exact_
// (#160, KNOWN_DIFFERENCES).
func IsNonCapturingVar(name string) bool {
	switch name {
	case VarIgnore, IndicatorStart, IndicatorEnd, IndicatorExact, IndicatorExactSpace:
		return true
	}
	return false
}

// IsExactIndicator reports whether a variable named name is a standalone
// {{ _exact_ }} or {{ _exact_space_ }}, which has no capture group in the
// line's regex (GenerateRegexFromVariables), unlike the other
// non-capturing variables.
func IsExactIndicator(name string) bool {
	return name == IndicatorExact || name == IndicatorExactSpace
}

// MatchVariable represents a parsed match variable
type MatchVariable struct {
	Name      string
	Functions []string // function pipeline
	Pattern   string   // regex pattern for this variable

	// Compile-time cached function flags. Populated by CompiledPattern.PopulateFlags
	// to avoid per-match scans of Functions in the runtime hot path.
	HasSet         bool // a function is set()
	HasJoinMatches bool // a function is joinmatches()
	HasIgnore      bool // a function is ignore: {{ v | ignore }}

	// NameFunction is true when Functions[0] is the function the
	// variable's name runs, as in Python TTP ({{ default }} runs
	// default(), see NameFunction). Such a default() gives the group
	// default only: TTP's regex for {{ default }} is a WORD, so the
	// regex extensions of a written default() (#64) don't apply to it.
	NameFunction bool

	// NameCall is the variable's name as the template writes it when the
	// name runs its function (see NameFunction): "default",
	// `default("x")`, `chain("v")`. A chain() naming a variable is
	// expanded in its place, so NameFunction is false for it.
	NameCall string

	// DefaultFallback is true when Pattern is the .*? the engine gives a
	// default() variable with no pattern of its own (not a user re(".*?")).
	DefaultFallback bool

	// wordFirst marks a DefaultFallback variable next to a variable that
	// can match spaces: its line tries TTP's regex first (#218, see
	// GenerateRegexFromVariables). Only regex generation reads it.
	wordFirst bool

	// Columns are the header texts of the variable's column("HDR")
	// calls (gottp extension, ADR 0007), in order; ColumnBad is set
	// when one of them has no valid header text (one string argument,
	// non-empty, without leading or trailing space, tab, newline or two
	// spaces in a row), which fails every match of the line.
	Columns   []string
	ColumnBad bool

	// calls is Functions read as calls (see Calls), built once.
	calls atomic.Pointer[VariableCalls]
}

// VariableCalls are a variable's functions read as calls (package call).
type VariableCalls struct {
	// All are the variable's functions in order.
	All []*call.Call
	// NoJoin are All without joinmatches, which the record assembler
	// applies instead.
	NoJoin []*call.Call
	// AllBound and NoJoinBound hold, for each call of All and NoJoin, the
	// call bound to the signature of TTP's match function of its name
	// (match.Bind), or nil for a name that isn't one.
	AllBound, NoJoinBound []*match.Binding
}

// Calls returns the variable's functions read as calls. They are read once,
// the first time Calls is called (the compiler calls it, so a compiled
// template's calls are read at compile time), and bound to the signatures
// of TTP's match functions then. A function that can't be
// read is left out: the compiler reports it as an error (CheckCalls).
func (v *MatchVariable) Calls() *VariableCalls {
	if c := v.calls.Load(); c != nil {
		return c
	}
	c := &VariableCalls{}
	for _, f := range v.Functions {
		if strings.HasPrefix(f, ignorePatternPrefix) {
			continue
		}
		parsed, err := call.Parse(f)
		if err != nil {
			continue
		}
		b := match.Bind(parsed)
		c.All = append(c.All, parsed)
		c.AllBound = append(c.AllBound, b)
		if parsed.Name != "joinmatches" {
			c.NoJoin = append(c.NoJoin, parsed)
			c.NoJoinBound = append(c.NoJoinBound, b)
		}
	}
	if v.calls.CompareAndSwap(nil, c) {
		return c
	}
	return v.calls.Load()
}

// nameFunctions are the functions of Python TTP's extract_functions table
// (ttp.py, _variable_class.extract_functions) that gottp doesn't read as an
// indicator name: ignore, _start_, _end_, _line_, _exact_, _exact_space_
// and _headers_ are read as such, and columns does nothing there. TTP looks
// a match variable's name up in that table too, so a variable named after
// one of these runs it, with the arguments its name is written with
// ({{ default("x") }}) or none (#779).
var nameFunctions = map[string]bool{
	"chain": true, "set": true, "default": true, "joinmatches": true, "re": true,
	"contains_re": true, "startswith_re": true, "endswith_re": true,
	"notstartswith_re": true, "notendswith_re": true, "exclude_re": true,
	"exclude": true, "contains": true, "equal": true, "notequal": true, "sformat": true,
}

// NameFunction reports whether a match variable named name runs the
// function of that name, as in Python TTP (#779): {{ default }} is
// {{ default | default }}.
func NameFunction(name string) bool { return nameFunctions[name] }

// ignorePatternPrefix marks the entry of Functions that holds the regex of
// ignore("regex").
const ignorePatternPrefix = "pattern:"

// FunctionName returns the name of one of Functions (call.Name).
func FunctionName(f string) string {
	return call.Name(f)
}

// firstArg returns the first positional argument of function f as a
// string (Python str()), read as Python TTP reads it.
func firstArg(f string) (string, bool) {
	c, err := call.Parse(f)
	if err != nil || len(c.Strs) == 0 {
		return "", false
	}
	return c.Strs[0], true
}

// CutIndex returns the index in variables of the variable a line's regex is
// cut at, or -1. Python TTP's regex_deleteVar ends the regex just before a
// variable named _start_ or _end_ ("interface {{ _start_ }}" is
// \ninterface[\t ]*(?=\n|\r\n)), so the line matches only its text up to
// there, and variables after it capture nothing. A _start_ or _end_
// variable with its own re() is not cut: matching the regex is a gottp
// extension (TTP ignores the re()).
func CutIndex(variables []*MatchVariable) int {
	for i, v := range variables {
		if v.Name != IndicatorStart && v.Name != IndicatorEnd {
			continue
		}
		if !hasReFunction(v) {
			return i
		}
	}
	return -1
}

// DuplicateSetCut returns, for a template line with text whose variables
// are uses (every {{ variable }} in template order, a name used twice once
// per use), the index in uses Python TTP cuts the line's regex at when a
// name's last use has set() (written, or brought in by chain()) and an
// earlier use of the name captures before that cut, or -1 for any other
// line (#588). TTP's regex_deleteVar ends the regex before every set()
// variable and every _start_ or _end_ without re(), so the cut is the first
// of them. TTP keeps a name's last use, so the value the earlier use
// captures goes through set(), and set_func rejects it: a captured value
// is never the line's text. CompiledPattern.SetRejects marks such a line.
// A name whose set() comes first ("x {{ v | set(1) }} y {{ v }}") is the
// gottp extension for text after a set() variable (#338) and gives -1.
func DuplicateSetCut(line string, uses []*MatchVariable) int {
	if strings.TrimSpace(variableSyntaxRe.ReplaceAllString(line, "")) == "" {
		return -1 // no text: a set-only line, TTP's group defaults
	}
	cut := -1
	for i, v := range uses {
		if v == nil {
			continue
		}
		if ((v.Name == IndicatorStart || v.Name == IndicatorEnd) && !hasReFunction(v)) || (hasFunctionNamed(v, "set") && !hasFunctionNamed(v, VarIgnore)) {
			cut = i
			break
		}
	}
	if cut < 0 {
		return -1
	}
	last := make(map[string]int, len(uses))
	for i, v := range uses {
		if v != nil {
			last[v.Name] = i
		}
	}
	for i, v := range uses[:cut] {
		if v == nil || v.Name == VarIgnore || IsNonCapturingVar(v.Name) || hasFunctionNamed(v, VarIgnore) {
			continue
		}
		if j := last[v.Name]; j > i && hasFunctionNamed(uses[j], "set") {
			return cut
		}
	}
	return -1
}

func hasReFunction(v *MatchVariable) bool {
	for _, f := range v.Functions {
		if FunctionName(f) == "re" {
			return true
		}
	}
	return false
}

// CutVariables returns the indicator (_start_ or _end_) cp's regex is cut at
// (see CutIndex) and the names of the variables after it, in template order
// and each once, that would capture a value if they weren't cut: not
// indicators, ignore, _exact_ or set() variables (set() sets its value
// without a capture).
func CutVariables(cp *CompiledPattern) (indicator string, names []string) {
	vars := cp.orderedVariables()
	cut := CutIndex(vars)
	if cut < 0 {
		return "", nil
	}
	for _, v := range vars[cut+1:] {
		if IsNonCapturingVar(v.Name) || slices.Contains(names, v.Name) {
			continue
		}
		hasSet := false
		for _, f := range v.Functions {
			if FunctionName(f) == "set" {
				hasSet = true
				break
			}
		}
		if !hasSet {
			names = append(names, v.Name)
		}
	}
	return vars[cut].Name, names
}

// CompiledPattern represents a compiled regex pattern with variable information
type CompiledPattern struct {
	// Regex is the line's regex, a Python regex compiled by package
	// pyre (#151).
	Regex         *pyre.Regexp
	Variables     map[string]*MatchVariable
	VariableOrder []string // Order of variables as they appear in the pattern
	Original      string
	// Tail is true when the template line follows a child group (it is in
	// the XML tail of a child, not the group's own text).
	Tail bool
	// Headers is true for a {{ _headers_ }} line, whose Variables are its
	// column headers (HeadersLine). The line starts a record.
	Headers bool

	// Compile-time cached flags consumed by the runtime hot path. Populated by
	// PopulateFlags after Variables and Regex are assigned.
	HasAnchors               bool // regex contains ^ or $ -> match line-by-line
	HasOnlySpecialIndicators bool // every variable is ignore/_start_/_end_/_line_/_exact_/_exact_space_
	HasJoinMatches           bool // any variable has a joinmatches function
	// WholeMatch is true when the regex is cut at _start_ or _end_ (see
	// CutIndex) and no variable before the cut captures: TTP's regex then
	// has no named group, and its check_matches gives every variable of
	// the line the whole match text, "\n" first ("exit {{ _end_ }} {{ w }}"
	// saves "\n exit" in _end_ and w). It is false for a line with no
	// variable after the cut, whose values TTP drops.
	WholeMatch bool
	// SetMatchLine is, for a line of text whose only variables are set()
	// variables (and indicators: {{ _start_ }}, {{ _exact_ }}), with no text
	// after the first set() variable, the text Python TTP's conditional
	// set() (set_func) compares the matched line with: the template line
	// without its variables, trailing whitespace stripped, a newline
	// first, its runs of spaces and tabs one space. Such a line matches
	// only when the data line is that text (SetLineMatches)
	// (#291): " mtu 9000 {{ j | set(1) }}" doesn't match " mtu 1500",
	// which its regex (digits are \d+) does. It is "" for other lines;
	// text or a variable after the set() variable keeps gottp's
	// whole-line match (gottp extension).
	SetMatchLine string
	// fallbackGroups is, for a line that tries TTP's regex first (#218,
	// fallbackPrefix), the number of groups of each of its two regexes;
	// Matcher maps the matches to them.
	fallbackGroups int
	// UnconditionalSet is true for a line of set() variables without
	// text to match: TTP makes them group defaults and has no regex for
	// the line, so it calls none of its functions.
	UnconditionalSet bool
	// SetRejects is true for a line with text where a name's last use has
	// set() and an earlier use captures before the line's regex is cut
	// (DuplicateSetCut, #588). Python TTP keeps a name's last use, so the
	// captured value goes through set(), whose check of the line's text
	// (set_func) never passes: TTP rejects every match of the line. gottp's
	// regex is TTP's, cut at the line's first set() variable, and every
	// match is rejected too: the line never adds a value, and as a start
	// line it ends its group.
	SetRejects bool
	// SetUncalled is true for a line with text, a set() variable and a
	// capturing variable: TTP's check_matches calls the functions of the
	// variables the match captured only, so it never calls that set()
	// (set_func). gottp sets the variable whenever the line matches
	// (#154); a set() call TTP's binding would reject is skipped (#352).
	SetUncalled bool
	// ColumnHeaders are the header texts every column("HDR") of the line
	// names, each once, in template order (ADR 0007): the line's header
	// line is the nearest line above holding all of them. nil when the
	// line has no column() call, so the runtime reads no submatch
	// offsets for it.
	ColumnHeaders []string
}

// PopulateFlags computes the compile-time cached booleans from the pattern's
// regex and variable functions. Must be called after Regex and Variables are
// assigned. Idempotent.
func (cp *CompiledPattern) PopulateFlags() { cp.PopulateFlagsWithUses(nil) }

// PopulateFlagsWithUses is PopulateFlags given uses, every {{ variable }} of
// the line in template order, a name used twice once per use (Variables
// keeps a name's last use only). nil uses the variables of Variables.
func (cp *CompiledPattern) PopulateFlagsWithUses(uses []*MatchVariable) {
	if uses == nil {
		uses = cp.orderedVariables()
	}
	regexStr := ""
	if cp.Regex != nil {
		regexStr = cp.Regex.String()
	}
	cp.HasAnchors = strings.Contains(regexStr, "^") || strings.Contains(regexStr, "$")
	cp.fallbackGroups = 0
	if strings.HasPrefix(regexStr, fallbackPrefix) && cp.Regex != nil {
		cp.fallbackGroups = (cp.Regex.NumSubexp() - 1) / 2
	}

	hasOnlySpecial := true
	patternHasJoinMatches := false
	for _, v := range cp.Variables {
		if v.Name != "ignore" && v.Name != "_start_" && v.Name != "_end_" &&
			v.Name != "_line_" && v.Name != "_exact_" && v.Name != "_exact_space_" {
			hasOnlySpecial = false
		}

		varHasSet := false
		varHasJoinMatches := false
		varHasIgnore := false
		for _, f := range v.Functions {
			switch FunctionName(f) {
			case "set":
				varHasSet = true
			case "joinmatches":
				varHasJoinMatches = true
			case VarIgnore:
				varHasIgnore = true
			}
		}
		v.HasSet = varHasSet
		v.HasJoinMatches = varHasJoinMatches
		v.HasIgnore = varHasIgnore
		if varHasJoinMatches {
			patternHasJoinMatches = true
		}
	}
	cp.HasOnlySpecialIndicators = hasOnlySpecial
	cp.HasJoinMatches = patternHasJoinMatches
	// TTP's extract_set makes a line with no text a group default line
	// when any use of a variable on it has set(), written or brought in
	// by chain(): "{{ x | set("a") }} {{ x }}" is one too (#580).
	cp.UnconditionalSet = false
	if strings.TrimSpace(variableSyntaxRe.ReplaceAllString(cp.Original, "")) == "" {
		for _, v := range uses {
			if hasFunctionNamed(v, "set") {
				cp.UnconditionalSet = true
				break
			}
		}
	}

	cp.SetMatchLine = setMatchLine(cp.Original, cp.Variables)
	cp.SetRejects = !cp.UnconditionalSet && DuplicateSetCut(cp.Original, uses) >= 0
	cp.SetUncalled = false
	if !cp.UnconditionalSet && !cp.SetRejects {
		hasSet, captures := false, false
		for name, v := range cp.Variables {
			switch {
			case v.HasSet:
				hasSet = true
			case name != VarIgnore && !IsNonCapturingVar(name) && !v.HasIgnore:
				captures = true
			}
		}
		cp.SetUncalled = hasSet && captures
	}

	cp.ColumnHeaders = nil
	for _, v := range cp.Variables {
		populateColumns(v)
	}
	for _, v := range uses {
		populateColumns(v)
		for _, h := range v.Columns {
			if !slices.Contains(cp.ColumnHeaders, h) {
				cp.ColumnHeaders = append(cp.ColumnHeaders, h)
			}
		}
		if v.ColumnBad && cp.ColumnHeaders == nil {
			// The line still checks its columns (and fails).
			cp.ColumnHeaders = []string{}
		}
	}

	vars := cp.orderedVariables()
	cp.WholeMatch = false
	// Only a variable after the cut can make the line keep its values (an
	// end or startempty line drops them), so a line that ends at the
	// indicator skips the work.
	if cut := CutIndex(vars); cut >= 0 && cut < len(vars)-1 {
		cp.WholeMatch = true
		for _, v := range vars[:cut] {
			if !IsNonCapturingVar(v.Name) && !v.HasSet {
				cp.WholeMatch = false
				break
			}
		}
	}
}

// ColumnFunction is the gottp-only match variable function that pins a
// value to a table column (ADR 0007).
const ColumnFunction = "column"

// populateColumns sets v.Columns and v.ColumnBad from its column() calls.
func populateColumns(v *MatchVariable) {
	v.Columns, v.ColumnBad = nil, false
	for _, f := range v.Functions {
		if FunctionName(f) != ColumnFunction {
			continue
		}
		c, err := call.Parse(f)
		if err != nil || len(c.Args) != 1 || len(c.Kwargs) != 0 || len(c.BareWords) != 0 {
			v.ColumnBad = true
			continue
		}
		h, ok := c.Args[0].(string)
		if !ok || !ValidColumnHeader(h) {
			v.ColumnBad = true
			continue
		}
		v.Columns = append(v.Columns, h)
	}
}

// ValidColumnHeader reports whether h can name a column header: not
// empty, no leading or trailing space, no tab or newline and no two
// spaces in a row (a header is one line's text, its words set apart by
// single spaces).
func ValidColumnHeader(h string) bool {
	return h != "" && h[0] != ' ' && h[len(h)-1] != ' ' && !strings.ContainsAny(h, "\t\r\n") && !strings.Contains(h, "  ")
}

// setMatchLine returns the CompiledPattern.SetMatchLine of template line
// line, whose variables are vars, or "".
func setMatchLine(line string, vars map[string]*MatchVariable) string {
	text := variableSyntaxRe.ReplaceAllString(line, "")
	if strings.TrimSpace(text) == "" {
		return "" // an unconditional set(): a group default
	}
	hasSet := false
	for name, v := range vars {
		switch {
		case v.HasSet && !hasFunctionNamed(v, VarIgnore):
			hasSet = true
		case isLineIndicator(name):
			// TTP's set_func runs on a line with an indicator too: its
			// match_line is the line without any {{ variable }}.
		default:
			return "" // a capture: not TTP's exact-text line
		}
	}
	if !hasSet {
		return ""
	}
	for _, loc := range variableSyntaxRe.FindAllStringSubmatchIndex(line, -1) {
		if !IsSetVariable(line[loc[2]:loc[3]], vars) {
			continue
		}
		if strings.TrimSpace(variableSyntaxRe.ReplaceAllString(line[loc[1]:], "")) != "" {
			return "" // text after the set() variable (gottp extension)
		}
		break
	}
	text = strings.TrimRightFunc(text, pymethod.IsSpace)
	var b strings.Builder
	b.Grow(len(text) + 1)
	b.WriteByte('\n')
	blank := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == ' ' || c == '\t' {
			blank = true
			continue
		}
		if blank {
			b.WriteByte(' ')
			blank = false
		}
		b.WriteByte(c)
	}
	return b.String()
}

// isLineIndicator reports whether a variable named name marks its line
// instead of capturing a value: _start_, _end_, _line_, _exact_ or
// _exact_space_. A set() line's text check ignores it, as TTP's set_func
// does, and so does the warning about text after a set() variable.
func isLineIndicator(name string) bool {
	switch name {
	case IndicatorStart, IndicatorEnd, IndicatorLine, IndicatorExact, IndicatorExactSpace:
		return true
	}
	return false
}

// IsLineIndicator is isLineIndicator for the inside of a {{ variable }}:
// its name, without functions, is an indicator.
func IsLineIndicator(inner string) bool {
	name, _, _ := strings.Cut(inner, "|")
	return isLineIndicator(strings.TrimSpace(name))
}

// SetLineMatches reports whether data, a matched data line, is setLine, a
// CompiledPattern.SetMatchLine, as TTP's conditional set() (set_func)
// checks with data.rstrip() == match_line: trailing whitespace doesn't
// count. A run of spaces and tabs in data matches one space of setLine,
// where TTP compares them as written: the line's regex matches any run
// ([ \t]+), and a data line that differs from the template only in its
// spacing keeps gottp's match (gottp extension), as it did before #291.
// It runs for every match of such a line, so it compares in place.
func SetLineMatches(data, setLine string) bool {
	data = strings.TrimRightFunc(data, pymethod.IsSpace)
	want := setLine[1:] // without the leading newline
	i, j := 0, 0
	for i < len(data) {
		c := data[i]
		if c == ' ' || c == '\t' {
			if j >= len(want) || want[j] != ' ' {
				return false
			}
			j++
			for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
				i++
			}
			continue
		}
		if j >= len(want) || want[j] != c {
			return false
		}
		i++
		j++
	}
	return j == len(want)
}

// IsSetVariable reports whether inner, the inside of a {{ variable }} of a
// line whose variables are vars, is a set() variable: it has a set()
// function, or a chain() that brings one in (vars has the chain expanded).
func IsSetVariable(inner string, vars map[string]*MatchVariable) bool {
	parts := strings.Split(inner, "|")
	chained := false
	for _, f := range parts[1:] {
		switch FunctionName(strings.TrimSpace(f)) {
		case "set":
			return true
		case "chain", "functions":
			chained = true
		}
	}
	if !chained {
		return false
	}
	v := vars[strings.TrimSpace(parts[0])]
	return v != nil && v.HasSet && !hasFunctionNamed(v, VarIgnore)
}

// regexDefault reports whether v has a default() that shapes its line's
// regex (#64, #166, #218, #381): one written as a function, not the one a
// variable named default runs (NameFunction), which TTP's regex doesn't
// see.
func regexDefault(v *MatchVariable) bool {
	for i, f := range v.Functions {
		if FunctionName(f) == "default" && (i > 0 || !v.NameFunction) {
			return true
		}
	}
	return false
}

func hasFunctionNamed(v *MatchVariable, name string) bool {
	for _, f := range v.Functions {
		if FunctionName(f) == name {
			return true
		}
	}
	return false
}

// orderedVariables returns cp's variables in template order.
func (cp *CompiledPattern) orderedVariables() []*MatchVariable {
	vars := make([]*MatchVariable, 0, len(cp.VariableOrder))
	for _, name := range cp.VariableOrder {
		if v := cp.Variables[name]; v != nil {
			vars = append(vars, v)
		}
	}
	return vars
}

// Engine handles pattern generation and compilation
type Engine struct {
	patterns map[string]string // built-in patterns
}

// NewEngine creates a new pattern engine
func NewEngine() *Engine {
	return &Engine{
		patterns: map[string]string{
			"PHRASE":   PatternPHRASE,
			"ROW":      PatternROW,
			"ORPHRASE": PatternORPHRASE,
			"DIGIT":    PatternDIGIT,
			"IP":       PatternIP,
			"PREFIX":   PatternPREFIX,
			"IPV6":     PatternIPV6,
			"PREFIXV6": PatternPREFIXV6,
			"_line_":   PatternLINE,
			"WORD":     PatternWORD,
			"MAC":      PatternMAC,
		},
	}
}

// ExtractVariables extracts match variables from a template line
func (e *Engine) ExtractVariables(line string) []*MatchVariable {
	return e.ExtractVariablesWithVars(line, nil)
}

// ExtractVariablesWithVars extracts match variables from a template line with access to template variables
// This allows chain() function to expand functions from variables
func (e *Engine) ExtractVariablesWithVars(line string, vars map[string]interface{}) []*MatchVariable {
	var variables []*MatchVariable

	// Special case: if line is just "_start_", "_end_", or "_line_" (possibly with whitespace), treat as variable
	trimmedLine := strings.TrimSpace(line)
	if trimmedLine == "_start_" || trimmedLine == "_end_" || trimmedLine == "_line_" {
		variable := &MatchVariable{
			Name:      trimmedLine,
			Functions: []string{},
			Pattern:   "", // Will be set by getPatternForVariable
		}
		// Set pattern using the same logic as other variables
		variable.Pattern = e.getPatternForVariable(variable, nil)
		variables = append(variables, variable)
		return variables
	}

	// Find all {{ variable }} patterns
	re := regexp.MustCompile(`\{\{([\S\s]+?)\}\}`)
	matches := re.FindAllStringSubmatch(line, -1)

	for _, match := range matches {
		if len(match) < 2 {
			continue
		}

		variable := e.parseVariableWithVars(match[1], vars)
		variables = append(variables, variable)
	}
	dropSetOnlyLineRegexes(line, variables)

	// Of the line's default() variables without a pattern of their own,
	// only the last keeps the .*? fallback (#64), so it can match a
	// missing last column. The others are \S*: TTP's WORD when their
	// column is there, and empty when it is missing. Two such variables
	// separated by a space then split "foo bar" as TTP does, where two
	// lazy .*? gave the first nothing and the second all of it (#166).
	// Such variables that end the line get their own regex, which fills
	// missing columns from the right (rightAlignedDefaults).
	last := -1
	for i, v := range variables {
		if v.DefaultFallback {
			if last >= 0 {
				variables[last].Pattern = PatternDefaultWord
			}
			last = i
		}
	}
	// Next to a variable that can match spaces (PHRASE, ORPHRASE, a re()
	// with a space), the .*? would take that variable's text, or give it
	// all of it, and split the text differently from TTP's WORD (#218):
	// " {{ a | default("x") }} {{ b | PHRASE }}" gives a "p", b "q r" for
	// " p q r". The line then tries TTP's regex first, and falls back to
	// the .*? one only for a line TTP's doesn't match (which TTP drops),
	// so no line the .*? matched is lost.
	if last >= 0 && ((last > 0 && canMatchSpace(variables[last-1].Pattern)) ||
		(last+1 < len(variables) && canMatchSpace(variables[last+1].Pattern))) {
		variables[last].wordFirst = true
	}
	// The same goes for a run of such variables that ends the line (the
	// right-aligned columns of rightAlignedDefaults) after a variable that
	// can match spaces: "D {{ desc | ORPHRASE }} {{ a | default("") }}
	// {{ b | default("") }}" splits "D foo bar 1 2" as TTP does, desc
	// "foo bar" (#351), and a line TTP's regex doesn't match keeps the
	// right-aligned missing columns (#64, #166).
	if last == len(variables)-1 {
		start := last
		for start > 0 && variables[start-1].DefaultFallback {
			start--
		}
		if start < last && start > 0 && canMatchSpace(variables[start-1].Pattern) {
			variables[last].wordFirst = true
		}
	}
	// And for a run of two or more variables ending the line with a
	// default() variable, after a variable that can match spaces, when
	// the others have a default() or a regex of their own that can't
	// match spaces (DIGIT): TTP's regex makes their separators one or
	// more spaces, where default() makes gottp's optional, so "D {{ desc
	// | ORPHRASE }} {{ a | DIGIT | default("") }} {{ b | default("") }}"
	// splits "D foo bar 1 2 3" as TTP does, desc "foo bar 1", and so does
	// "... {{ a | DIGIT }} {{ b | default("") }}" (#381).
	if n := len(variables); n > 2 && regexDefault(variables[n-1]) {
		start := n - 1
		for start > 0 && (regexDefault(variables[start-1]) ||
			variables[start-1].Pattern != "" && !canMatchSpace(variables[start-1].Pattern)) {
			start--
		}
		if start < n-1 && start > 0 && canMatchSpace(variables[start-1].Pattern) {
			variables[n-1].wordFirst = true
		}
	}
	// A default() variable with a regex of its own, anywhere on the line:
	// default() makes the separator before it optional in gottp's regex,
	// where TTP's keeps it as written, so "D {{ desc | ORPHRASE }} {{ a |
	// DIGIT | default("") }}" matched "D foo12" (desc "foo1", a "2") where
	// TTP's regex doesn't. The line tries TTP's regex first, and gottp's
	// only for a line TTP's doesn't match (the #64 extension), so no line
	// gottp matched is lost (#395). A line whose two regexes are the same
	// keeps its one regex (fallbackRegex).
	for _, v := range variables {
		if v.Pattern != "" && !v.DefaultFallback && v.Pattern != PatternDefaultWord && regexDefault(v) {
			v.wordFirst = true
			break
		}
	}

	return variables
}

// dropSetOnlyLineRegexes gives the set() variables of line, a line of
// text whose only variables are set() variables and indicators (a
// CompiledPattern.SetMatchLine line), the regex .*?, whatever regex
// their functions give them: TTP's regex_deleteVar cuts the line's regex
// at a set() variable, so its ROW, _line_, DIGIT or re() doesn't count,
// and set_func checks the line's text instead. With its own regex
// "foo {{ y | ROW | set("a") }}" didn't match "foo", which TTP sets.
func dropSetOnlyLineRegexes(line string, variables []*MatchVariable) {
	byName := make(map[string]*MatchVariable, len(variables))
	for _, v := range variables {
		v.HasSet = hasFunctionNamed(v, "set")
		byName[v.Name] = v
	}
	if setMatchLine(line, byName) == "" {
		return
	}
	for _, v := range variables {
		if v.HasSet && !hasFunctionNamed(v, VarIgnore) {
			v.Pattern = `.*?`
		}
	}
}

// canMatchSpace reports whether regex pat can match a space: it has a
// literal space, a class with one or an any-character. A regex Go can't
// parse is taken as matching none.
func canMatchSpace(pat string) bool {
	re, err := syntax.Parse(pat, syntax.Perl)
	if err != nil {
		return false
	}
	var walk func(re *syntax.Regexp) bool
	walk = func(re *syntax.Regexp) bool {
		switch re.Op {
		case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
			return true
		case syntax.OpLiteral:
			return slices.Contains(re.Rune, ' ')
		case syntax.OpCharClass:
			for i := 0; i+1 < len(re.Rune); i += 2 {
				if re.Rune[i] <= ' ' && ' ' <= re.Rune[i+1] {
					return true
				}
			}
			return false
		}
		return slices.ContainsFunc(re.Sub, walk)
	}
	return walk(re)
}

// trailingDefaultRun returns the index of the first of two or more default()
// variables without a pattern of their own that end the line, separated only
// by spaces and tabs, or -1 if the line doesn't end so. Such columns are
// filled from the right (see rightAlignedDefaults).
func trailingDefaultRun(line string, matches [][]int, variables []*MatchVariable, cut int) int {
	n := len(variables)
	if n < 2 || len(matches) != n || (cut >= 0 && cut < n) {
		return -1
	}
	if !isBlank(line[matches[n-1][1]:]) {
		return -1
	}
	start := -1
	for i := n - 1; i >= 0 && variables[i].DefaultFallback; i-- {
		start = i
		if i == 0 {
			break
		}
		if sep := line[matches[i-1][1]:matches[i][0]]; sep == "" || !isBlank(sep) {
			break
		}
	}
	if start < 0 || n-start < 2 {
		return -1
	}
	return start
}

func isBlank(s string) bool {
	return strings.Trim(s, " \t") == ""
}

// rightAlignedDefaults is the regex of k trailing default() variables
// without a pattern of their own (see trailingDefaultRun). When all k
// columns are there they split as TTP's WORDs do ("foo bar" gives a:"foo",
// b:"bar", #166), the last one also taking any further text (#64). When
// fewer are there, the values fill the last columns, so a blank column
// before the last one stays blank: "0" gives a:"", b:"0". TTP matches no
// such line (its WORD can't be empty), so this is a gottp extension (#64).
// For k = 3 the regex is
//
//	(?:(?:(?:(\S+)[ \t]+)?(\S+)[ \t]+)?(\S.*?))?
//
// A column that isn't there is an unmatched capture, which reads as "".
func rightAlignedDefaults(k int) string {
	prefix := ""
	for m := 0; m < k-1; m++ {
		prefix = `(?:` + prefix + `(\S+)[ \t]+)?`
	}
	return `(?:` + prefix + `(\S.*?))?`
}

// PatternDefaultWord is the pattern of a default() variable without a
// pattern of its own that a later such variable on its line follows.
const PatternDefaultWord = `\S*`

// fallbackPrefix starts the regex of a line that tries TTP's regex first
// and gottp's regex second (#218): "(?:()" + ttp + "|" + gottp + ")". The
// empty group says which one matched; CompiledPattern.Matcher maps the
// groups back to the variables.
const fallbackPrefix = "(?:()"

// parseVariableWithVars parses a variable string into a MatchVariable with access to template variables
func (e *Engine) parseVariableWithVars(variableStr string, vars map[string]interface{}) *MatchVariable {
	variable := &MatchVariable{
		Functions: []string{},
	}

	// Split on "|" as Python TTP does, quotes or not (#23): the first part
	// is the variable name, the rest its functions.
	parts := strings.Split(variableStr, "|")
	varName := strings.TrimSpace(parts[0])

	// ignore("regex") takes the regex to match, read as a Python string,
	// so ignore("\\d+") is the regex \d+.
	if call.Name(varName) == VarIgnore && varName != VarIgnore {
		variable.Name = VarIgnore
		if arg, ok := firstArg(varName); ok && arg != "" {
			variable.Functions = append(variable.Functions, ignorePatternPrefix+arg)
		}
	} else if name := call.Name(varName); NameFunction(name) {
		// TTP's extract_functions looks the variable's name up in its
		// function table (#779): {{ default }} runs default() with no
		// arguments, {{ re("DIGIT") }} re("DIGIT"), before the functions
		// written after it.
		// {{ chain("v") }} brings in v's functions, as a written
		// chain("v") does.
		variable.Name = name
		variable.NameCall = varName
		if cn, ok := chainName(varName); ok {
			variable.Functions = append(variable.Functions, e.expandChain(cn, vars, nil)...)
		} else {
			variable.Functions = append(variable.Functions, varName)
			variable.NameFunction = true
		}
	} else {
		variable.Name = varName
	}

	for _, funcStr := range call.Split(strings.Join(parts[1:], "|")) {
		// chain(var) is replaced by the functions in the variable var, at
		// compile time as TTP's extract_chain does; an unknown variable
		// drops it.
		if name, ok := chainName(funcStr); ok {
			variable.Functions = append(variable.Functions, e.expandChain(name, vars, nil)...)
			continue
		}
		variable.Functions = append(variable.Functions, funcStr)
	}

	// Determine pattern based on variable name or functions
	variable.Pattern = e.getPatternForVariable(variable, vars)

	return variable
}

// chainName returns the variable a chain() function names, and whether
// funcStr is such a chain().
func chainName(funcStr string) (string, bool) {
	if c, err := call.Parse(funcStr); err == nil && c.Name == "chain" && len(c.Strs) > 0 {
		return c.Strs[0], true
	}
	return "", false
}

// expandChain returns the functions of the template variable name that a
// chain() brings in, a chain() among them expanded in its place, at any
// depth, as TTP's extract_chain runs each function through extract_funcs
// again (#588). An unknown variable brings in nothing. inChain are the
// variables being expanded around this one: a variable that brings itself
// in again is a cycle, which TTP fails to load (RecursionError) and
// ChainCycle reports; it brings in nothing here.
func (e *Engine) expandChain(name string, vars map[string]interface{}, inChain []string) []string {
	value, ok := vars[name]
	if !ok || slices.Contains(inChain, name) {
		return nil
	}
	inChain = append(inChain, name)
	var funcs []string
	for _, f := range e.extractFunctionsFromChainValue(value) {
		if inner, ok := chainName(f); ok {
			funcs = append(funcs, e.expandChain(inner, vars, inChain)...)
			continue
		}
		funcs = append(funcs, f)
	}
	return funcs
}

// ChainCycle returns, for the inside of a {{ variable }}, the chain of
// template variables that brings a variable in again ("c", "d", "c"), or
// nil when its chain()s, expanded at any depth, have no cycle. Python TTP
// fails to load a template with such a cycle (RecursionError).
func ChainCycle(inner string, vars map[string]interface{}) []string {
	parts := strings.Split(inner, "|")
	e := &Engine{}
	var walk func(name string, path []string) []string
	walk = func(name string, path []string) []string {
		if i := slices.Index(path, name); i >= 0 {
			return append(slices.Clone(path[i:]), name)
		}
		value, ok := vars[name]
		if !ok {
			return nil
		}
		path = append(path, name)
		for _, f := range e.extractFunctionsFromChainValue(value) {
			if next, ok := chainName(f); ok {
				if c := walk(next, path); c != nil {
					return c
				}
			}
		}
		return nil
	}
	fns := call.Split(strings.Join(parts[1:], "|"))
	if head := strings.TrimSpace(parts[0]); call.Name(head) == "chain" {
		// {{ chain("v") }}: the variable's name runs chain("v") (#779).
		fns = append([]string{head}, fns...)
	}
	for _, f := range fns {
		if name, ok := chainName(f); ok {
			if c := walk(name, nil); c != nil {
				return c
			}
		}
	}
	return nil
}

// ChainProblem is a chain() that brings in nothing, or less than its
// variable holds (#843). Python TTP's extract_chain logs "chain var not
// found" for a variable the template doesn't have, or whose value is None,
// and fails to load the template for a value that is not a string or a
// list of strings; gottp drops what it can't read and keeps the match.
type ChainProblem struct {
	// Call is the chain() as written, trimmed: chain("v").
	Call string
	// Via are the chain()s, outermost first, that bring Call in from the
	// variables they name; empty for a chain() the match variable has.
	Via []string
	// Var is the variable Call names.
	Var string
	// Kind says what is wrong.
	Kind ChainProblemKind
	// Value is the variable's value (ChainNotText), or the list item
	// (ChainItemNotText).
	Value interface{}
	// Item is the 1-based position of the item in the variable's list
	// (ChainItemNotText).
	Item int
}

// ChainProblemKind is what is wrong with a ChainProblem.
type ChainProblemKind int

const (
	// ChainNotFound: the template has no variable of the name.
	ChainNotFound ChainProblemKind = iota
	// ChainNone: the variable's value is None.
	ChainNone
	// ChainNotText: the variable's value is not a string or a list.
	ChainNotText
	// ChainItemNotText: an item of the variable's list is not a string.
	ChainItemNotText
)

// ChainProblems returns, for the inside of a {{ variable }}, every chain()
// that brings in nothing or drops a list item, its chain()s expanded at any
// depth as expandChain expands them, in the order TTP reads them. A cycle
// is ChainCycle's to report; it is not walked again here.
func ChainProblems(inner string, vars map[string]interface{}) []ChainProblem {
	var problems []ChainProblem
	e := &Engine{}
	// names are the variables being expanded around this one.
	var walk func(text, name string, via, names []string)
	walk = func(text, name string, via, names []string) {
		if slices.Contains(names, name) {
			return
		}
		value, ok := vars[name]
		switch {
		case !ok:
			problems = append(problems, ChainProblem{Call: text, Via: via, Var: name, Kind: ChainNotFound})
			return
		case value == nil:
			problems = append(problems, ChainProblem{Call: text, Via: via, Var: name, Kind: ChainNone})
			return
		}
		switch v := value.(type) {
		case string, []string:
		case []interface{}:
			for i, item := range v {
				if _, ok := item.(string); !ok {
					problems = append(problems, ChainProblem{Call: text, Via: via, Var: name, Kind: ChainItemNotText, Value: item, Item: i + 1})
				}
			}
		default:
			problems = append(problems, ChainProblem{Call: text, Via: via, Var: name, Kind: ChainNotText, Value: value})
			return
		}
		via, names = append(slices.Clone(via), text), append(slices.Clone(names), name)
		for _, f := range e.extractFunctionsFromChainValue(value) {
			if c, err := call.Parse(f); err == nil && c.Name == "chain" && len(c.Strs) > 0 {
				walk(c.Text, c.Strs[0], via, names)
			}
		}
	}
	parts := strings.Split(inner, "|")
	fns := call.Split(strings.Join(parts[1:], "|"))
	if head := strings.TrimSpace(parts[0]); call.Name(head) == "chain" {
		// {{ chain("v") }}: the variable's name runs chain("v") (#779).
		fns = append([]string{head}, fns...)
	}
	for _, f := range fns {
		if c, err := call.Parse(f); err == nil && c.Name == "chain" && len(c.Strs) > 0 {
			walk(c.Text, c.Strs[0], nil, nil)
		}
	}
	return problems
}

// extractFunctionsFromChainValue extracts function strings from a chain variable value
// The value can be a string (pipe-separated functions) or a list of strings
func (e *Engine) extractFunctionsFromChainValue(value interface{}) []string {
	var funcs []string

	// TTP reads a string, and each string of a list, with get_attributes,
	// which splits it on "|".
	switch v := value.(type) {
	case string:
		funcs = call.Split(v)
	case []interface{}:
		for _, item := range v {
			if str, ok := item.(string); ok {
				funcs = append(funcs, call.Split(str)...)
			}
		}
	case []string:
		for _, str := range v {
			funcs = append(funcs, call.Split(str)...)
		}
	}

	return funcs
}

// getPatternForVariable determines the regex pattern for a variable
func (e *Engine) getPatternForVariable(variable *MatchVariable, vars map[string]interface{}) string {
	variable.DefaultFallback = false
	// Check if variable name matches a built-in pattern
	// BUT: Only use built-in patterns if the name is exactly uppercase (e.g., "IP", not "ip")
	// This matches Python TTP behavior where {{ IP }} uses built-in pattern but {{ ip }} uses default
	upperName := strings.ToUpper(variable.Name)
	if upperName == variable.Name {
		// Name is already uppercase - use built-in pattern if available
		if pattern, ok := e.patterns[upperName]; ok {
			return pattern
		}
	}
	// If name is lowercase, don't use built-in patterns even if they match when uppercased
	// This matches Python TTP behavior

	// Check for special variables
	switch variable.Name {
	case "_line_":
		return PatternLINE
	case "_end_", "_start_":
		// _start_ matches the entire line but doesn't capture
		// _end_ matches until end
		// Check if re() function provides a custom regex before using default
		for _, funcStr := range variable.Functions {
			if FunctionName(funcStr) == "re" {
				if arg, ok := firstArg(funcStr); ok && arg != "" {
					return arg
				}
			}
		}
		return `.*?` // match anything (non-greedy)
	case "_exact_", "_exact_space_":
		// _exact_ and _exact_space_ are indicators, not variables that capture
		// They should not appear in the pattern at all
		// Return empty pattern - these will be handled specially
		return ``
	case "ignore":
		// ignore matches but doesn't save
		// Check if a custom pattern was provided
		for _, funcStr := range variable.Functions {
			if strings.HasPrefix(funcStr, ignorePatternPrefix) {
				// Extract the pattern from "pattern:..."
				patternName := strings.TrimPrefix(funcStr, ignorePatternPrefix)
				var pattern string
				// First check if it's a template variable
				if vars != nil {
					if varValue, ok := vars[patternName]; ok {
						// It's a template variable - use its value as the pattern
						pattern = fmt.Sprintf("%v", varValue)
					} else {
						// Check if it's a built-in pattern name (like ORPHRASE)
						if builtInPattern, ok := e.patterns[patternName]; ok {
							pattern = builtInPattern
						} else {
							// Otherwise use as-is (it's a regex pattern string)
							pattern = patternName
						}
					}
				} else {
					// Check if it's a built-in pattern name (like ORPHRASE)
					if builtInPattern, ok := e.patterns[patternName]; ok {
						pattern = builtInPattern
					} else {
						// Otherwise use as-is (it's a regex pattern string)
						pattern = patternName
					}
				}
				// The regex is used as written, as re() does; package
				// pyre reads it as a Python regex (#151).
				return pattern
			}
		}
		// Default pattern for ignore is \S+ (non-space characters)
		return `\S+`
	}

	// Check Functions list for pattern formatters (like DIGIT, IP, etc.)
	// These are used as pattern formatters, not as functions
	// Pattern formatters should be checked before other functions
	// Every pattern formatter and re() adds a regex; several are
	// alternatives, as TTP joins its var_res: (?:a)|(?:b).
	var res []string
	for _, funcStr := range variable.Functions {
		funcName := FunctionName(funcStr)

		// Check if this is a built-in pattern formatter
		if pattern, ok := e.patterns[funcName]; ok {
			res = append(res, pattern)
			continue
		}
		// re("regex"): the argument is read as a Python string (#151), so
		// re("\\d+") and re(r"\d+") are both the regex \d+. It may name a
		// template variable or a built-in pattern instead. Without a
		// positional argument TTP's extract_re uses the function's name,
		// so re() is the regex "re".
		if funcName == "re" {
			arg, ok := firstArg(funcStr)
			if !ok {
				arg = funcName
			}
			if varValue, ok := vars[arg]; ok {
				res = append(res, fmt.Sprintf("%v", varValue))
			} else if pattern, ok := e.patterns[arg]; ok {
				res = append(res, pattern)
			} else {
				res = append(res, arg)
			}
		}
	}
	switch len(res) {
	case 0:
	case 1:
		return res[0]
	default:
		return "(?:" + strings.Join(res, ")|(?:") + ")"
	}

	// Check if variable has a default function - if so, allow empty matches
	// This allows default() to work when the value is empty or whitespace-only
	// Use .*? (any characters, non-greedy) to allow empty matches including whitespace
	if regexDefault(variable) {
		// Use .*? (any characters, non-greedy) to allow empty matches
		// This matches Python TTP behavior where default() can handle empty values
		// Note: We use .*? instead of \S* because trailing spaces are trimmed from lines,
		// so we need to match the end of the line (which may be empty after trimming)
		variable.DefaultFallback = true
		return `.*?`
	}

	// Check if variable has set() function - if so, allow empty matches
	// Variables with set() can match empty strings since set() will set the value regardless
	for _, funcStr := range variable.Functions {
		if FunctionName(funcStr) == "set" {
			// Use .*? (any characters, non-greedy) to allow empty matches
			// This allows set() to work even when the variable doesn't match anything
			return `.*?`
		}
	}

	// Default pattern - match non-whitespace (at least one character)
	return PatternWORD
}

// GenerateRegex generates a regex pattern from a template line
func (e *Engine) GenerateRegex(line string, exactSpace, exact bool) (string, []*MatchVariable, error) {
	// Extract variables
	variables := e.ExtractVariables(line)
	regexStr, err := e.GenerateRegexFromVariables(line, variables, exactSpace, exact)
	return regexStr, variables, err
}

// GenerateRegexFromVariables generates a regex pattern from a template line using pre-extracted variables
func (e *Engine) GenerateRegexFromVariables(line string, variables []*MatchVariable, exactSpace, exact bool) (string, error) {
	if slices.ContainsFunc(variables, func(v *MatchVariable) bool { return v.wordFirst }) {
		return e.fallbackRegex(line, variables, exactSpace, exact)
	}
	return e.generateRegex(line, variables, exactSpace, exact)
}

// fallbackRegex is the regex of a line with a wordFirst variable: TTP's
// regex, where each default() variable without a pattern of its own is a
// WORD that needs its column, tried first; then gottp's, where they are
// \S* and the last one .*? (#64), for a line TTP's doesn't match (#218).
func (e *Engine) fallbackRegex(line string, variables []*MatchVariable, exactSpace, exact bool) (string, error) {
	ttpVars := make([]*MatchVariable, len(variables))
	for i, v := range variables {
		ttpVars[i] = v
		if !regexDefault(v) {
			continue
		}
		// A default() variable in TTP's regex: a WORD when it has no
		// regex of its own, its regex otherwise, with the separators
		// around it as written (default() makes them optional in
		// gottp's regex, #381).
		w := &MatchVariable{Name: v.Name, Pattern: v.Pattern}
		if v.DefaultFallback || v.Pattern == PatternDefaultWord {
			w.Pattern = PatternWORD
		}
		for _, f := range v.Functions {
			if FunctionName(f) != "default" {
				w.Functions = append(w.Functions, f)
			}
		}
		ttpVars[i] = w
	}
	ttp, err := e.generateRegex(line, ttpVars, exactSpace, exact)
	if err != nil {
		return "", err
	}
	gottp, err := e.generateRegex(line, variables, exactSpace, exact)
	if err != nil {
		return "", err
	}
	if ttp == gottp {
		return gottp, nil
	}
	return fallbackPrefix + ttp + "|" + gottp + ")", nil
}

// Matcher returns the engine to run cp's regex on s (pyre's ForText). For
// a line that tries TTP's regex first (#218), its matches have one group
// per capture, as for any other line.
func (cp *CompiledPattern) Matcher(s string, allASCII bool) pyre.Matcher {
	m := cp.Regex.ForText(s, allASCII)
	if cp.fallbackGroups == 0 {
		return m
	}
	return fallbackMatcher{m, cp.fallbackGroups}
}

// FallbackGroups is, for a line that tries TTP's regex first and gottp's
// second (#218), the number of groups of each; 0 for other lines.
func (cp *CompiledPattern) FallbackGroups() int { return cp.fallbackGroups }

// fallbackMatcher maps the groups of a fallbackPrefix regex, 1 + 2n, to
// the n groups of whichever of its two regexes matched.
type fallbackMatcher struct {
	pyre.Matcher
	n int
}

func (f fallbackMatcher) indices(loc []int) []int {
	if loc == nil {
		return nil
	}
	first := 4 // the first regex's groups, after the empty group
	if loc[2] < 0 {
		first += 2 * f.n
	}
	out := make([]int, 2+2*f.n)
	out[0], out[1] = loc[0], loc[1]
	copy(out[2:], loc[first:first+2*f.n])
	return out
}

func (f fallbackMatcher) FindStringSubmatchIndex(s string) []int {
	return f.indices(f.Matcher.FindStringSubmatchIndex(s))
}

func (f fallbackMatcher) FindStringSubmatch(s string) []string {
	loc := f.FindStringSubmatchIndex(s)
	if loc == nil {
		return nil
	}
	out := make([]string, len(loc)/2)
	for i := range out {
		if loc[2*i] >= 0 {
			out[i] = s[loc[2*i]:loc[2*i+1]]
		}
	}
	return out
}

func (f fallbackMatcher) FindAllStringSubmatchIndex(s string, n int) [][]int {
	all := f.Matcher.FindAllStringSubmatchIndex(s, n)
	for i, loc := range all {
		all[i] = f.indices(loc)
	}
	return all
}

func (f fallbackMatcher) NumSubexp() int { return f.n }

// generateRegex is GenerateRegexFromVariables for one regex.
func (e *Engine) generateRegex(line string, variables []*MatchVariable, exactSpace, exact bool) (string, error) {
	if len(variables) == 0 {
		// Lines without variables are treated as literal text that must match exactly
		// Escape the line and return it as a regex pattern
		escaped := e.escapeText(line, exactSpace, exact)
		regexStr := "^" + escaped + "$"
		return regexStr, nil
	}

	// Special handling for _start_, _end_, and _line_ patterns on their own lines
	// This must be checked before looking for {{ }} patterns, since they can be without {{ }}
	trimmedLine := strings.TrimSpace(line)
	// TTP keeps a line's indent in its regex (#30), also for a line that is
	// only {{ _start_ }} or {{ _end_ }}.
	lineIndent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	if len(variables) == 1 {
		if variables[0].Name == "_start_" {
			// Check if line only has _start_ variable (possibly with whitespace)
			// Can be either "{{ _start_ }}" or just "_start_"
			if trimmedLine == "{{ _start_ }}" || trimmedLine == "{{_start_}}" {
				// {{ _start_ }} on its own line should match empty lines (or whitespace-only lines).
				// This matches Python TTP behavior where standalone {{ _start_ }} generates
				// regex \n[\t ]*(?=\n|\r\n), which matches blank lines.
				return "^" + lineIndent + `[\t ]*$`, nil
			}
			if trimmedLine == "_start_" {
				// Bare _start_ (without {{ }}) on its own line - match any line.
				// In Python TTP, bare _start_ is actually skipped (not compiled as a pattern),
				// but gottp treats it as a pattern. Using ^.*$ preserves backward compatibility.
				return "^.*$", nil
			}
		}
		if variables[0].Name == "_end_" {
			// Check if line only has _end_ variable (possibly with whitespace)
			// Can be either "{{ _end_ }}" or just "_end_"
			if trimmedLine == "{{ _end_ }}" || trimmedLine == "{{_end_}}" {
				// {{ _end_ }} on its own line should match empty lines (or whitespace-only lines).
				// This matches Python TTP behavior where standalone {{ _end_ }} generates
				// regex \n[\t ]*(?=\n|\r\n), which matches blank lines.
				return "^" + lineIndent + `[\t ]*$`, nil
			}
			if trimmedLine == "_end_" {
				// Bare _end_ (without {{ }}) on its own line - match any line.
				// In Python TTP, bare _end_ is actually skipped (not compiled as a pattern),
				// but gottp treats it as a pattern. Using ^.*$ preserves backward compatibility.
				return "^.*$", nil
			}
		}
		if variables[0].Name == "_line_" {
			// Check if line only has _line_ variable (possibly with whitespace)
			// Can be either "{{ _line_ }}" or just "_line_"
			if trimmedLine == "{{ _line_ }}" || trimmedLine == "{{_line_}}" || trimmedLine == "_line_" {
				// _line_ on its own line should match any line
				return "^(.+)$", nil
			}
		}
	}

	// Python TTP rebuilds the line's leading whitespace verbatim
	// ("\n" + indent + ...), so an indented line matches only data with
	// exactly that indent (#30). Emit it literally (spaces and tabs need no
	// escaping) and build the rest of the regex from the unindented line.
	indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
	indent := line[:indentLen]
	line = line[indentLen:]

	// Find variable positions
	re := regexp.MustCompile(`\{\{([\S\s]+?)\}\}`)
	matches := re.FindAllStringSubmatchIndex(line, -1)

	if len(matches) == 0 {
		return "", fmt.Errorf("no variable matches found")
	}

	// Build regex by replacing variables and escaping text
	regexParts := []string{indent}
	lastEnd := 0
	cut := CutIndex(variables)
	if d := DuplicateSetCut(line, variables); d >= 0 {
		cut = d // the line rejects every match (SetRejects), as in TTP
	}
	tail := -1
	if !exactSpace {
		tail = trailingDefaultRun(line, matches, variables, cut)
	}

	for i, match := range matches {
		if i == cut {
			// TTP's regex_deleteVar: keep the regex before the variable,
			// less one trailing [ \t]+ (a space kept by _exact_space_
			// stays), and end the line there.
			if match[0] > lastEnd {
				escaped := e.escapeText(line[lastEnd:match[0]], exactSpace, exact)
				regexParts = append(regexParts, strings.TrimSuffix(escaped, `[ \t]+`))
			}
			lastEnd = len(line)
			break
		}
		// Text before variable
		if match[0] > lastEnd {
			text := line[lastEnd:match[0]]
			escaped := e.escapeText(text, exactSpace, exact)
			// Make the space before the variable optional for a _start_ or
			// _end_ variable with its own re() (any other is cut above), for
			// a variable with default() or set(), and for a standalone
			// {{ _exact_ }} or {{ _exact_space_ }}, which matches nothing, so
			// " mtu {{ x }} {{ _exact_ }}" matches " mtu 1500" (#160).
			if i < len(variables) {
				hasDefault := regexDefault(variables[i])
				hasSet := hasFunctionNamed(variables[i], "set")
				name := variables[i].Name
				if name == IndicatorStart || name == IndicatorEnd || name == IndicatorExact || name == IndicatorExactSpace || hasDefault || hasSet {
					// Make trailing space optional for _start_, _end_, and variables with default() or set()
					if t := strings.TrimSuffix(escaped, `[ \t]+`); t != escaped {
						escaped = t + `[ \t]*`
					} else if strings.HasSuffix(escaped, `\ `) {
						escaped = strings.TrimSuffix(escaped, `\ `) + `[ \t]*`
					} else if strings.HasSuffix(escaped, ` `) {
						escaped = strings.TrimSuffix(escaped, ` `) + `[ \t]*`
					}
				}
			}
			regexParts = append(regexParts, escaped)
		}

		if i == tail {
			regexParts = append(regexParts, rightAlignedDefaults(len(variables)-tail))
			lastEnd = len(line)
			break
		}

		// Variable pattern
		if i < len(variables) {
			// Skip _exact_ and _exact_space_ variables - they are indicators, not capture groups
			if variables[i].Name != "_exact_" && variables[i].Name != "_exact_space_" {
				regexParts = append(regexParts, "("+variables[i].Pattern+")")
			}
		}

		lastEnd = match[1]
	}

	// Text after last variable
	// Note: trailing whitespace has already been stripped by the compiler;
	// optional trailing whitespace is matched at the end.
	if lastEnd < len(line) {
		text := line[lastEnd:]
		escaped := e.escapeText(text, exactSpace, exact)
		regexParts = append(regexParts, escaped)
	}

	regexStr := strings.Join(regexParts, "")

	// Add start and end anchors if not present
	// If the original line has leading spaces, we need to account for them in the regex
	// Python TTP preserves leading spaces in the pattern
	if !strings.HasPrefix(regexStr, "^") {
		regexStr = "^" + regexStr
	}

	// Optional trailing spaces/tabs before the end anchor, as TTP's
	// form_regex appends r"[\t ]*(?=\n|\r\n)". TTP appends it whether or
	// not _exact_space_ is set, and data lines keep their trailing
	// whitespace (#33), so this must be unconditional.
	regexStr = regexStr + `[\t ]*`

	if !strings.HasSuffix(regexStr, "$") {
		regexStr = regexStr + "$"
	}

	return regexStr, nil
}

// escapeText escapes special regex characters in text
func (e *Engine) escapeText(text string, exactSpace, exact bool) string {
	// Escape special regex characters
	escaped := regexp.QuoteMeta(text)

	// Handle spaces and tabs
	if !exactSpace {
		// Any run of spaces and tabs, mixed or not, becomes one [ \t]+, as
		// TTP's re.sub(r"(\\ |\\\t)+", r"[ \\t]+", ...) does. QuoteMeta
		// leaves spaces and tabs as they are.
		escaped = blankRunRe.ReplaceAllString(escaped, `[ \t]+`)
	}

	// Handle digits
	if !exact {
		// Replace digits with \d+ pattern
		escaped = digitRunRe.ReplaceAllString(escaped, `\d+`)
	}

	return escaped
}

var (
	blankRunRe = regexp.MustCompile(`[ \t]+`)
	// variableSyntaxRe is a {{ variable }} of a template line, as TTP
	// finds them.
	variableSyntaxRe = regexp.MustCompile(`\{\{([\S\s]+?)\}\}`)
	digitRunRe       = regexp.MustCompile(`\d+`)
)

// CompilePattern compiles a regex pattern and returns a CompiledPattern
func (e *Engine) CompilePattern(line string, exactSpace, exact bool) (*CompiledPattern, error) {
	// Validate pattern for common errors before processing
	if err := e.validatePattern(line); err != nil {
		return nil, err
	}

	variables := e.ExtractVariables(line)
	regexStr, headerVars, isHeaders, err := e.HeadersLine(line, variables)
	if err != nil {
		return nil, err
	}
	if isHeaders {
		variables = headerVars
	} else if regexStr, err = e.GenerateRegexFromVariables(line, variables, exactSpace, exact); err != nil {
		return nil, err
	}

	compiled, err := pyre.Compile(regexStr)
	if err != nil {
		return nil, fmt.Errorf("failed to compile regex: %w", err)
	}

	// Create variable map and preserve order
	varMap := make(map[string]*MatchVariable)
	varOrder := make([]string, len(variables))
	for i, v := range variables {
		varMap[v.Name] = v
		varOrder[i] = v.Name
	}

	cp := &CompiledPattern{
		Regex:         compiled,
		Variables:     varMap,
		VariableOrder: varOrder,
		Original:      line,
		Headers:       isHeaders,
	}
	cp.PopulateFlagsWithUses(variables)
	return cp, nil
}

// validatePattern validates a pattern string for common regex errors
func (e *Engine) validatePattern(pattern string) error {
	// For patterns without variables, they will be escaped, so we need to check
	// if they would be valid regex after escaping. However, unclosed brackets/parens
	// and trailing backslashes would still be invalid even after escaping, so we check those for all patterns.

	// Check for trailing backslash (applies to all patterns)
	// A trailing backslash is invalid because it escapes nothing
	// However, for literal patterns (no variables), escapeText will escape it,
	// so we need to check if it would be valid after escaping
	// For patterns with variables, a trailing backslash is always invalid
	hasVariables := strings.Contains(pattern, "{{")
	if hasVariables {
		// For patterns with variables, check for trailing backslash
		escaped := false
		for i, r := range pattern {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				// Check for trailing backslash (invalid escape sequence)
				if i == len(pattern)-1 {
					return fmt.Errorf("invalid escape sequence: trailing backslash")
				}
				continue
			}
		}
	} else {
		// For literal patterns, check for trailing backslash
		// However, if the pattern contains regex special characters that will be escaped,
		// a trailing backslash might be intentional (e.g., "test.*+?^$[]{}()|\\")
		// In this case, escapeText will escape it, making it valid
		// So we only check for trailing backslash if it's a simple pattern
		// For patterns with special regex chars, we allow trailing backslash
		if len(pattern) > 0 && pattern[len(pattern)-1] == '\\' {
			// Check if it's actually a trailing backslash (not escaped)
			// Count backslashes from the end
			backslashCount := 0
			for i := len(pattern) - 1; i >= 0 && pattern[i] == '\\'; i-- {
				backslashCount++
			}
			// If odd number of backslashes, the last one is unescaped
			// But for literal patterns with special chars, this is OK (will be escaped)
			// Only fail if it's a simple pattern (no special regex chars)
			hasSpecialChars := strings.ContainsAny(pattern[:len(pattern)-backslashCount], ".*+?^$[]{}()|")
			if backslashCount%2 == 1 && !hasSpecialChars {
				return fmt.Errorf("invalid escape sequence: trailing backslash")
			}
		}
	}

	// Check for unclosed character class (applies to all patterns)
	bracketCount := 0
	escaped := false
	for i, r := range pattern {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		// Count brackets (they'll be escaped if literal, but unclosed is still invalid)
		if r == '[' && (i == 0 || pattern[i-1] != '\\') {
			bracketCount++
		}
		if r == ']' && (i == 0 || pattern[i-1] != '\\') {
			bracketCount--
		}
	}
	if bracketCount > 0 {
		return fmt.Errorf("unclosed character class")
	}
	if bracketCount < 0 {
		return fmt.Errorf("unexpected closing bracket")
	}

	// Check for unclosed group (applies to all patterns)
	parenCount := 0
	escaped = false
	for i, r := range pattern {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		// Count parens (they'll be escaped if literal, but unclosed is still invalid)
		if r == '(' && (i == 0 || pattern[i-1] != '\\') {
			parenCount++
		}
		if r == ')' && (i == 0 || pattern[i-1] != '\\') {
			parenCount--
		}
	}
	if parenCount > 0 {
		return fmt.Errorf("unclosed group")
	}
	if parenCount < 0 {
		return fmt.Errorf("unexpected closing parenthesis")
	}

	// Check for invalid quantifier syntax like {a,b} or {5,3} (min > max)
	// This applies to all patterns, as quantifiers are regex syntax
	quantifierRe := regexp.MustCompile(`\{([^}]+)\}`)
	matches := quantifierRe.FindAllStringSubmatch(pattern, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		quantifier := match[1]
		if strings.Contains(quantifier, ",") {
			parts := strings.Split(quantifier, ",")
			if len(parts) == 2 {
				minStr := strings.TrimSpace(parts[0])
				maxStr := strings.TrimSpace(parts[1])
				// Check if both are numeric
				min, minErr := strconv.Atoi(minStr)
				max, maxErr := strconv.Atoi(maxStr)
				if minErr == nil && maxErr == nil {
					// Both are numeric - check if min > max
					if min > max {
						return fmt.Errorf("invalid quantifier: min (%d) > max (%d)", min, max)
					}
				} else {
					// At least one is not numeric - invalid syntax
					return fmt.Errorf("invalid quantifier syntax: non-numeric values")
				}
			}
		}
	}

	return nil
}

// PatternNames returns the names of the built-in patterns, such as PHRASE.
func (e *Engine) PatternNames() []string {
	names := make([]string, 0, len(e.patterns))
	for name := range e.patterns {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// GetBuiltinPattern returns a built-in pattern by name
func (e *Engine) GetBuiltinPattern(name string) (string, bool) {
	pattern, ok := e.patterns[strings.ToUpper(name)]
	return pattern, ok
}

// RegisterPattern registers a custom pattern
func (e *Engine) RegisterPattern(name, pattern string) {
	e.patterns[strings.ToUpper(name)] = pattern
}
