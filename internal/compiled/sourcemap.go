package compiled

import "github.com/roc-ops/gottp/internal/compiler"

// SourceMap tracks which parts of input text matched which template patterns
type SourceMap struct {
	// Inputs maps an input's name to its source map. When an input has
	// several datums (<input load="text"> tags that share a name or have
	// none, or the files an <input>'s url or a group's input= names),
	// each is an input of its own: the first is keyed by the name, the
	// i-th after it by the name, a NUL and i ("Default_Input\x001"). An
	// input's files come in name order.
	Inputs map[string]*InputSourceMap
}

// InputSourceMap contains source mapping for a single input
type InputSourceMap struct {
	Lines []*LineMapping // one entry per input line
	// File is the path of the file the input's lines came from, as
	// getfilename gives it; "" for text data.
	File string
	// data is the input's text, which MergeSourceMap compares.
	data string
}

// LineMapping represents the mapping for a single line of input
type LineMapping struct {
	LineNumber int             // 0-indexed line number
	Matched    bool            // whether this line matched
	Matches    []*MatchMapping // matches on this line
}

// MatchMapping represents a single match on a line
type MatchMapping struct {
	StartCol     int                  // start column (0-indexed)
	EndCol       int                  // end column (exclusive)
	GroupName    string               // group name that matched
	PatternIndex int                  // pattern index within group
	Variables    map[string]*VarRange // variable name -> character range
	ResultPath   string               // path in result structure (e.g., "interfaces[0]"); a ".", "*", "[" or "\" inside a key is escaped with "\" (escapePathKey)
	// Template is the name of the child template whose group matched, for
	// a template with child templates (MergeSourceMap); "" otherwise.
	Template string
	// TemplateIndex is the child template's position among the children
	// (CompiledTemplate.TemplateNames), set with Template; it tells apart
	// two children with one name.
	TemplateIndex int
	// Group is the compiled group whose pattern matched: it tells apart
	// groups that share a name (two groups named "x", a void and a data
	// group, unnamed groups). The public source map doesn't carry it;
	// gottp's parser package reads it (internal/smhook).
	Group *compiler.CompiledGroup
	// Dropped names the variables the match captured whose values never
	// reached the results, sorted: the record already had a value of that
	// name (TTP keeps the first; a repeated line that isn't a start,
	// joinmatches or _line_ line adds nothing), or the whole record was
	// dropped. nil when every captured value was kept.
	Dropped []string
}

// VarRange represents the character range for a variable within a match
type VarRange struct {
	StartCol int // start column (0-indexed)
	EndCol   int // end column (exclusive)
}
