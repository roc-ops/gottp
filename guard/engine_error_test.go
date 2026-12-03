package guard_test

import (
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// failingMacroTmpl is a template whose macro fails quoting the value it
// captured: the engine's error text holds the sample's host name.
const failingMacroTmpl = "<macro>\ndef m(d):\n    fail(\"V=\" + d.get(\"hostname\", \"\"))\n</macro>\n<group name=\"hosts*\" macro=\"m\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }}\n</group>\n"

const engineErrSample = "interface Gi0/0 host core-rtr1\n"

// The "can't check it by variable" problem names the file and says the
// template couldn't read it; it never quotes the engine's error, which can
// quote the sample (the messages are compared whole, so neither holds any
// part of core-rtr1).
func TestCantReadByVariableQuotesNoEngineError(t *testing.T) {
	fs := lib("", failingMacroTmpl, engineErrSample, "", nil)
	res := scan(t, fs)
	if res.Passed || len(res.Problems) != 1 {
		t.Fatalf("problems = %v", res.Problems)
	}
	pr := res.Problems[0]
	want := "the template couldn't read " + pdir + "/samples/edge-1.txt, so the guard can't check it by variable"
	if pr.Path != pdir+"/samples/edge-1.txt" || pr.Message != want {
		t.Fatalf("problem = %+v", pr)
	}

	// The same in a failure report CheckOutput reads by variable.
	doc := struct {
		Reports []parser.FailureReport `json:"reports"`
	}{[]parser.FailureReport{{Kind: parser.KindFailureReport, FormatVersion: parser.ResultFormatVersion, Parser: parser.ParserRef{Path: pdir}, Sample: "edge-1", Input: engineErrSample, Template: failingMacroTmpl}}}
	res, err := guard.CheckOutput(fs, "stdout", mustJSON(t, doc))
	if _, ok := guard.IsBlocked(err); !ok || res == nil || len(res.Problems) != 1 {
		t.Fatalf("CheckOutput: %v %+v", err, res)
	}
	pr = res.Problems[0]
	if pr.Message != "report 0 ("+pdir+"): the template couldn't read /reports/0/input, so the guard can't check it by variable" {
		t.Fatalf("problem = %+v", pr)
	}
}
