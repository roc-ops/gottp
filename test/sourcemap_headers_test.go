package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// #431: the {{ _headers_ }} line consumes the table's header row, so the
// source map reports the row as matched by that line, with no variables
// and no result path, as a void group's line is. Only a header row: one
// whose every column, stripped, is its header.
func TestSourceMapHeadersRowMatched(t *testing.T) {
	tests := []struct {
		name, template, input string
		header                []int // 0-indexed lines that are header rows
		data                  []int // 0-indexed lines that are data rows
		dropped               []int // 0-indexed rows TTP drops that aren't header rows
	}{
		{
			name:     "issue 431",
			template: "<group name=\"interfaces*\">\nInterface              IP-Address      OK? Method Status                Protocol {{ _headers_ }}\n</group>",
			input:    "Interface              IP-Address      OK? Method Status                Protocol\nVlan10                 192.0.2.10      YES NVRAM  up                    up\n",
			header:   []int{0},
			data:     []int{1},
		},
		{
			// A header row repeated mid-table (a paged listing) is
			// consumed by the header line too.
			name:     "repeated header row",
			template: "<group name=\"ports\">\nPort    Name    Status {{ _headers_ }}\n</group>",
			input:    "Port    Name    Status\nGi0/1   up1     up\nPort    Name    Status\nGi0/2   up2     down\n",
			header:   []int{0, 2},
			data:     []int{1, 3},
		},
		{
			// A data row with a header's name inside its column is
			// dropped by TTP's exclude(header) too, but it is no header
			// row: its data is lost, so it stays unmatched (#630 review).
			name:     "rows holding a header's name",
			template: "<group name=\"g\">\nPort      Name    Status {{ _headers_ }}\n</group>",
			input:    "Port      Name    Status\nGi0/1     Namex   up\nGi0/2     a       Status\nxPort     b       up\nGi0/3     c       down\n",
			header:   []int{0},
			data:     []int{4},
			dropped:  []int{1, 2, 3},
		},
		{
			// A group with a child group runs the tree path.
			name:     "with a child group",
			template: "<group name=\"t\">\ntable {{ id }}\n<group name=\"rows\">\nPort    Name    Status {{ _headers_ }}\n</group>\n</group>",
			input:    "table 1\nPort    Name    Status\nGi0/1   up1     up\n",
			header:   []int{1},
			data:     []int{2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tt.template)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": tt.input}, nil, &gottp.ParseOptions{EnableSourceMap: true})
			if err != nil {
				t.Fatal(err)
			}
			lines := res.SourceMap.Inputs["Default_Input"].Lines
			for _, n := range tt.header {
				lm := lines[n]
				if !lm.Matched || len(lm.Matches) != 1 {
					t.Fatalf("header row %d: Matched %v, %d matches; want one match", n, lm.Matched, len(lm.Matches))
				}
				m := lm.Matches[0]
				if len(m.Variables) != 0 || m.ResultPath != "" {
					t.Errorf("header row %d: variables %v, ResultPath %q; want none", n, m.Variables, m.ResultPath)
				}
				if m.StartCol != 0 || m.EndCol == 0 {
					t.Errorf("header row %d: columns %d-%d", n, m.StartCol, m.EndCol)
				}
			}
			for _, n := range tt.dropped {
				if lm := lines[n]; lm.Matched || len(lm.Matches) != 0 {
					t.Errorf("dropped data row %d is matched: %+v", n, lm)
				}
			}
			for _, n := range tt.data {
				lm := lines[n]
				if !lm.Matched || len(lm.Matches) != 1 || len(lm.Matches[0].Variables) == 0 || lm.Matches[0].ResultPath == "" {
					t.Errorf("data row %d: %+v", n, lm)
				}
			}
		})
	}
}
