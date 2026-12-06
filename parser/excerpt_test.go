package parser_test

import (
	"testing"

	"github.com/roc-ops/gottp/parser"
)

func TestExcerptAround(t *testing.T) {
	text := []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n")
	for _, c := range []struct {
		line, start int
		text        string
	}{
		{1, 1, "1\n2\n3\n4\n"},
		{5, 2, "2\n3\n4\n5\n6\n7\n8\n"},
		{9, 6, "6\n7\n8\n9\n"},
	} {
		ex := parser.ExcerptAround(text, c.line)
		if ex == nil || ex.Line != c.line || ex.StartLine != c.start || ex.Text != c.text {
			t.Errorf("line %d: %+v", c.line, ex)
		}
	}
	for _, line := range []int{0, 10} {
		if ex := parser.ExcerptAround(text, line); ex != nil {
			t.Errorf("line %d: %+v", line, ex)
		}
	}
	if parser.ExcerptAround(nil, 1) != nil {
		t.Error("empty text")
	}
}

func TestSchemaNodeLine(t *testing.T) {
	// ifSchema: list interface is line 8, leaf status line 12.
	for _, c := range []struct {
		v    parser.ValidationError
		want int
	}{
		{parser.ValidationError{Path: "/sib:interfaces/interface[name='Gi0/1']", Field: "status"}, 12},
		{parser.ValidationError{Path: "/sib:interfaces/interface"}, 8},
		{parser.ValidationError{Path: "/sib:interfaces/interface", Field: "nonesuch"}, 8},
		{parser.ValidationError{Path: "/other"}, 0},
	} {
		if got := parser.SchemaNodeLine([]byte(ifSchema), &c.v); got != c.want {
			t.Errorf("%+v: line %d, want %d", c.v, got, c.want)
		}
	}
	if parser.SchemaNodeLine([]byte(ifSchema), nil) != 0 {
		t.Error("nil")
	}
}
