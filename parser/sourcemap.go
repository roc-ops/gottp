package parser

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/resultpath"
)

// SourceMap is a parse's source map in the published result format
// (ParseResult.SourceMap, ParseOptions.SourceMap): for each line of the
// sample, the template lines whose patterns matched it and where their
// variables are. It holds no sample text but names, which may be values
// the sample held: the keys of each record's place in the results
// (ResultKeys; a dynamic path, <group name="by_ip.{{ ip }}">) and the
// names in Variables (a field a group macro named after a value, which the
// #25 rename aliasing gives a span), even where a group's output has
// reshaped the output: the sample guard checks them as it checks the
// output.
type SourceMap struct {
	// Inputs holds one entry for a single-command parser's sample, and
	// one per declared input, in input name order, for a multi-input
	// parser's set of captures.
	Inputs []SourceMapInput `json:"inputs"`
}

// SourceMapInput is the source map of one capture.
type SourceMapInput struct {
	// Input is the capture's input, for a multi-input parser's set; empty
	// (and left out of JSON) for a single-command parser's sample.
	Input string `json:"input,omitempty"`
	// Lines holds one entry per line of the capture, in order (a capture
	// ending with a newline has an empty last line).
	Lines []SourceMapLine `json:"lines"`
}

// SourceMapLine is one line of a capture.
type SourceMapLine struct {
	// Line is the 1-based line number.
	Line int `json:"line"`
	// Matched is set when a template line consumed the line: a data
	// group's line, a void group's, or a {{ _headers_ }} line's header row.
	Matched bool `json:"matched"`
	// Matches are the template lines that matched it, in the order the
	// parse made them; empty for an unmatched line.
	Matches []SourceMapMatch `json:"matches"`
}

// SourceMapMatch is one template line's match of a capture line.
type SourceMapMatch struct {
	// Group is the name of the group whose line matched, as the template
	// writes it ("interfaces*"); empty for an unnamed group.
	Group string `json:"group"`
	// PatternIndex is the line's index among its group's lines.
	PatternIndex int `json:"pattern_index"`
	// TemplateLine is the 1-based line of the template that matched
	// (gottp.MatchMapping.TemplateLine), as gate 1 counts template lines;
	// left out when it can't be found (a line an <extend> brought in).
	TemplateLine int `json:"template_line,omitempty"`
	// StartCol and EndCol are the match's 0-based byte offsets in the
	// line, EndCol exclusive.
	StartCol int `json:"start_col"`
	EndCol   int `json:"end_col"`
	// Variables maps each variable the match captured to its columns.
	Variables map[string]SourceMapSpan `json:"variables"`
	// ResultKeys is where the match's record is in the results: its keys,
	// unescaped, each followed by its list index when it is an item of a
	// list (gottp.MatchMapping.ResultPath, read). It is empty for a match
	// whose record isn't in the results (a void group's line, a header
	// row, a record a filter dropped). A group with its own output= saves
	// its records in an item of their own, and that output may reshape
	// them (format="csv"), so the keys need not be in Output.
	ResultKeys []ResultKey `json:"result_keys"`
	// Template and TemplateIndex name the child template whose group
	// matched, for a template with child <template>s; left out otherwise.
	Template      string `json:"template,omitempty"`
	TemplateIndex int    `json:"template_index,omitempty"`
}

// ResultKey is one step of SourceMapMatch.ResultKeys: a key, or the index
// of an item of a list. In JSON it is a string or an integer.
type ResultKey struct {
	Key     string
	Index   int
	IsIndex bool
}

// MarshalJSON writes k as a string, or an integer for an index.
func (k ResultKey) MarshalJSON() ([]byte, error) {
	if k.IsIndex {
		return json.Marshal(k.Index)
	}
	return json.Marshal(k.Key)
}

// UnmarshalJSON reads a string or an integer.
func (k *ResultKey) UnmarshalJSON(b []byte) error {
	var i int
	if err := json.Unmarshal(b, &i); err == nil {
		*k = ResultKey{Index: i, IsIndex: true}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("a result key is a string or an integer: %s", b)
	}
	*k = ResultKey{Key: s}
	return nil
}

// resultKeys reads a gottp result path into its keys.
func resultKeys(path string) []ResultKey {
	out := []ResultKey{}
	for _, seg := range resultpath.Split(path) {
		out = append(out, ResultKey{Key: seg.Key})
		for _, i := range seg.Indices {
			out = append(out, ResultKey{Index: i, IsIndex: true})
		}
	}
	return out
}

// SourceMapSpan is a variable's columns: 0-based byte offsets in the line,
// EndCol exclusive.
type SourceMapSpan struct {
	StartCol int `json:"start_col"`
	EndCol   int `json:"end_col"`
}

// publishSourceMap turns the engine's source map of sample s into the
// published one.
func publishSourceMap(sm *gottp.SourceMap, s *Sample) *SourceMap {
	if sm == nil {
		return nil
	}
	out := &SourceMap{Inputs: []SourceMapInput{}}
	for _, c := range s.captures() {
		in := SourceMapInput{Input: c.label, Lines: []SourceMapLine{}}
		if ism := sm.Inputs[c.input]; ism != nil {
			for _, lm := range ism.Lines {
				line := SourceMapLine{Line: lm.LineNumber + 1, Matched: lm.Matched, Matches: []SourceMapMatch{}}
				for _, m := range lm.Matches {
					mm := SourceMapMatch{
						Group:         m.GroupName,
						PatternIndex:  m.PatternIndex,
						TemplateLine:  m.TemplateLine,
						StartCol:      m.StartCol,
						EndCol:        m.EndCol,
						Variables:     make(map[string]SourceMapSpan, len(m.Variables)),
						ResultKeys:    resultKeys(m.ResultPath),
						Template:      m.Template,
						TemplateIndex: m.TemplateIndex,
					}
					for name, vr := range m.Variables {
						mm.Variables[name] = SourceMapSpan{StartCol: vr.StartCol, EndCol: vr.EndCol}
					}
					line.Matches = append(line.Matches, mm)
				}
				in.Lines = append(in.Lines, line)
			}
		}
		out.Inputs = append(out.Inputs, in)
	}
	sort.SliceStable(out.Inputs, func(i, j int) bool { return out.Inputs[i].Input < out.Inputs[j].Input })
	return out
}
