package parser

import (
	"regexp"
	"strings"
)

// ExcerptContext is how many lines an Excerpt shows on each side of its
// line: a template excerpt is the failing template line and up to three
// lines before and after it, seven lines at most; a schema excerpt the same
// around the failing node's statement.
const ExcerptContext = 3

// Excerpt is a few lines of a file around one line, for a failure report
// built from a reduced sample (FailureReport.TemplateExcerpt,
// SchemaExcerpt).
type Excerpt struct {
	// Line is the 1-based line the excerpt is about.
	Line int `json:"line"`
	// StartLine is the 1-based line Text starts at.
	StartLine int `json:"start_line"`
	// Text is lines StartLine to Line+ExcerptContext (or the file's end),
	// each ending with a newline.
	Text string `json:"text"`
}

// ExcerptAround returns the excerpt of text around its 1-based line: the
// line and up to ExcerptContext lines either side. It returns nil when
// text has no such line.
func ExcerptAround(text []byte, line int) *Excerpt {
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	if line < 1 || line > len(lines) || len(text) == 0 {
		return nil
	}
	start := max(line-ExcerptContext, 1)
	end := min(line+ExcerptContext, len(lines))
	return &Excerpt{Line: line, StartLine: start, Text: strings.Join(lines[start-1:end], "\n") + "\n"}
}

var yangNodeRe = regexp.MustCompile(`^\s*(?:container|list|leaf|leaf-list|choice|case|anydata|anyxml)\s+([A-Za-z_][A-Za-z0-9_.-]*)\b`)

// SchemaNodeLine returns the 1-based line of schema the gate 2 validation
// error v is about: the statement of v's field (a leaf) under the node of
// v's path, or of the deepest node of its path it finds. It reads the
// schema's text, not the module: each name of the path (its prefixes and
// list predicates dropped) is the next data node statement of that name
// after the previous one's. It returns 0 when it finds none.
func SchemaNodeLine(schema []byte, v *ValidationError) int {
	if v == nil {
		return 0
	}
	var names []string
	for _, seg := range strings.Split(v.Path, "/") {
		seg, _, _ = strings.Cut(seg, "[")
		if i := strings.LastIndex(seg, ":"); i >= 0 {
			seg = seg[i+1:]
		}
		if seg != "" {
			names = append(names, seg)
		}
	}
	if v.Field != "" {
		names = append(names, v.Field)
	}
	lines := strings.Split(string(schema), "\n")
	found, from := 0, 0
	for _, name := range names {
		for i := from; i < len(lines); i++ {
			if m := yangNodeRe.FindStringSubmatch(lines[i]); m != nil && m[1] == name {
				found, from = i+1, i+1
				break
			}
		}
	}
	return found
}
