package parser

import (
	"sort"

	"github.com/roc-ops/gottp"
)

// SourceMap is a parse's source map in the published result format
// (ParseResult.SourceMap, ParseOptions.SourceMap): for each line of the
// sample, the template lines whose patterns matched it and where their
// variables are. It holds no sample text: only line and column numbers,
// the template's group and variable names, and result paths, whose keys
// are the output's.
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
	// ResultPath is where the match's record is in the output
	// (gottp.MatchMapping.ResultPath); empty for a match whose record
	// isn't in it (a void group's line, a header row, a record a filter
	// dropped).
	ResultPath string `json:"result_path"`
	// Template and TemplateIndex name the child template whose group
	// matched, for a template with child <template>s; left out otherwise.
	Template      string `json:"template,omitempty"`
	TemplateIndex int    `json:"template_index,omitempty"`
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
						ResultPath:    m.ResultPath,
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
