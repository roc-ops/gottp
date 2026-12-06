package parser_test

import (
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// Gate 1 never names a commented-out copy of a template line as the line
// that failed (#630 review): the comment's line is no template line.
func TestGate1TemplateLineSkipsComments(t *testing.T) {
	tmpl := "<group name=\"a\">\ninterface {{ name | WORD }}\n<!--\n{{ row | ROW }}\n-->\n{{ row | ROW }}\n</group>\n"
	fs := wantFail(t, gate1(t, generatedV2, tmpl, map[string]string{"s": "interface Gi0/1\nfoo bar\n"}), parser.RuleCatchAll)
	for _, f := range fs {
		if f.TemplateLine != 6 {
			t.Errorf("catch-all names template line %d (%q), want 6:\n%s", f.TemplateLine, f.TemplateText, describe(fs))
		}
	}
}

// A data row TTP's exclude(header) drops (a column holding its header's
// name) is lost data: gate 1 fails it as an unmatched line, while the
// header row itself is matched (#431, #630 review).
func TestGate1HeadersDroppedRowIsUnmatched(t *testing.T) {
	const tmpl = "<group name=\"ports*\">\nPort      Name    Status {{ _headers_ }}\n</group>\n"
	res := gate1(t, humanMade, tmpl, map[string]string{"s": "Port      Name    Status\nGi0/2     up2     down\nPort-ch   uplink  up\n"})
	fs := wantFail(t, res, parser.RuleUnmatchedLine)
	if len(fs) != 1 || len(fs[0].Lines) != 1 || fs[0].Lines[0] != 3 {
		t.Errorf("want one unmatched-line failure on sample line 3:\n%s", describe(res.Failures))
	}
	t.Logf("failures: %s", describe(res.Failures))
}
