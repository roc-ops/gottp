package library_test

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func dirs(ps []*parser.Parser) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Dir)
	}
	return out
}

func loadMulti(t *testing.T) *library.Library {
	t.Helper()
	lib, err := library.Load(os.DirFS(multiInputLibrary))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return lib
}

func TestParsersFor(t *testing.T) {
	lib := loadMulti(t)
	both := []string{multiInputParser, singleParser}
	for _, tc := range []struct {
		name              string
		platform, version string
		have              []string
		want              []string
	}{
		{"single command", "Example OS", "1.2(3)A", []string{"show version"}, []string{singleParser}},
		{"every input of the multi-input parser, both returned in folder order", "Example OS", "1.2(3)A", []string{"show version", "show interfaces brief"}, both},
		{"order of have doesn't matter", "Example OS", "1.2(3)A", []string{"show interfaces brief", "show version"}, both},
		{"extra and repeated captures are ignored", "Example OS", "1.2(3)A", []string{"show clock", "show version", "show version", "show interfaces brief"}, both},
		{"one input of a multi-input parser is not enough", "Example OS", "1.2(3)A", []string{"show interfaces brief"}, nil},
		{"folder names match too", "example-os", "1-2-3-a", []string{"show version"}, []string{singleParser}},
		{"cleaned forms match", "EXAMPLE  os", "1.2 3-A", []string{"show version"}, []string{singleParser}},
		{"command case differs", "Example OS", "1.2(3)A", []string{"Show Version"}, nil},
		{"command spacing differs", "Example OS", "1.2(3)A", []string{"show  version"}, nil},
		{"command has surrounding space", "Example OS", "1.2(3)A", []string{" show version", "show version\n"}, nil},
		{"unknown platform", "Other OS", "1.2(3)A", []string{"show version"}, nil},
		{"unknown version", "Example OS", "1.2(4)A", []string{"show version"}, nil},
		{"empty platform", "", "1.2(3)A", []string{"show version"}, nil},
		{"empty version", "Example OS", "", []string{"show version"}, nil},
		{"no captures", "Example OS", "1.2(3)A", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := lib.ParsersFor(tc.platform, tc.version, tc.have)
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("got %v, want none", dirs(got))
				}
				return
			}
			if !reflect.DeepEqual(dirs(got), tc.want) {
				t.Fatalf("got %v, want %v", dirs(got), tc.want)
			}
		})
	}
}

// Several parsers of one platform and version come back sorted by folder,
// whatever order have lists their commands in, and parsers of other
// versions and platforms never do.
func TestParsersForOrderAcrossLibrary(t *testing.T) {
	lib, err := library.Load(goodLibrary())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	have := []string{"show version", "show clock", "show arp", "show interfaces brief"}
	got := dirs(lib.ParsersFor("Example OS", "1.2(3)A", have))
	want := []string{"example-os/1-2-3-a/show-interfaces-brief", "example-os/1-2-3-a/show-version"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := dirs(lib.ParsersFor("Example OS", "unknown", have)); !reflect.DeepEqual(got, []string{"example-os/unknown/show-clock"}) {
		t.Errorf("unknown version: got %v", got)
	}
	if got := dirs(lib.ParsersFor("Other-OS", "9.0", have)); !reflect.DeepEqual(got, []string{"other-os/9-0/show-arp"}) {
		t.Errorf("other platform: got %v", got)
	}
}

func TestInputsFromAndParse(t *testing.T) {
	lib := loadMulti(t)
	dir := multiInputLibrary + "/example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/"
	intf, err := os.ReadFile(dir + "interfaces.txt")
	if err != nil {
		t.Fatal(err)
	}
	ver, err := os.ReadFile(dir + "version.txt")
	if err != nil {
		t.Fatal(err)
	}
	captures := map[string]string{
		"show interfaces brief": string(intf),
		"show version":          string(ver),
		"show clock":            "12:00:00\n",
	}
	have := []string{}
	for c := range captures {
		have = append(have, c)
	}
	ps := lib.ParsersFor("Example OS", "1.2(3)A", have)
	if len(ps) != 2 {
		t.Fatalf("got %v", dirs(ps))
	}
	want := map[string]gottp.Inputs{
		multiInputParser: {"interfaces": string(intf), "version": string(ver)},
		singleParser:     {parser.DefaultInput: string(ver)},
	}
	for _, p := range ps {
		in, err := p.InputsFrom(captures)
		if err != nil {
			t.Fatalf("%s: InputsFrom: %v", p.Dir, err)
		}
		if !reflect.DeepEqual(in, want[p.Dir]) {
			t.Errorf("%s: inputs %q, want %q", p.Dir, in, want[p.Dir])
		}
	}
	// The multi-input parser's output, parsed as a consumer would, is its
	// approved output for the sample set.
	ct, err := gottp.CompileTemplateWithOptions(string(ps[0].Template), &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	in, _ := ps[0].InputsFrom(captures)
	out, err := ct.Parse(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(multiInputLibrary + "/example-os/commands/interfaces-with-version/expected/1-2-3-a/edge-1.json")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := parser.Compare(expected, actual)
	if err != nil || len(diffs) > 0 {
		t.Errorf("output differs from the approved output: %v %v", diffs, err)
	}
}

func TestInputsFromMissing(t *testing.T) {
	lib := loadMulti(t)
	byDir := map[string]*parser.Parser{}
	for _, p := range lib.Parsers {
		byDir[p.Dir] = p
	}
	multi, single := byDir[multiInputParser], byDir[singleParser]
	for _, tc := range []struct {
		name     string
		p        *parser.Parser
		captures map[string]string
		missing  []string
	}{
		{"single, none", single, nil, []string{"show version"}},
		{"single, case differs", single, map[string]string{"Show Version": "x"}, []string{"show version"}},
		{"multi, one missing", multi, map[string]string{"show version": "x"}, []string{"show interfaces brief"}},
		{"multi, all missing", multi, map[string]string{"show  version": "x", "show interfaces brief ": "y"}, []string{"show interfaces brief", "show version"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, err := tc.p.InputsFrom(tc.captures)
			if err == nil {
				t.Fatalf("no error, inputs %q", in)
			}
			var me *parser.MissingCapturesError
			if !errors.As(err, &me) {
				t.Fatalf("error %T %v, want *parser.MissingCapturesError", err, err)
			}
			if !reflect.DeepEqual(me.Commands, tc.missing) {
				t.Errorf("missing %q, want %q", me.Commands, tc.missing)
			}
			for _, c := range tc.missing {
				if !strings.Contains(err.Error(), `"`+c+`"`) {
					t.Errorf("error %q doesn't name %q", err, c)
				}
			}
			if in != nil {
				t.Errorf("inputs %q with an error", in)
			}
		})
	}
	// An empty capture is a capture: a command that printed nothing.
	in, err := single.InputsFrom(map[string]string{"show version": ""})
	if err != nil || !reflect.DeepEqual(in, gottp.Inputs{parser.DefaultInput: ""}) {
		t.Errorf("empty capture: %q, %v", in, err)
	}
}
