package bridge_test

// Tests for the editor's engine calls on multi-input parsers (#477 slice
// 7): the load result's per-capture paths, Add sample with a sample set,
// and New parser with a name and inputs, each the gottp command's step
// (library.AddSample, library.NewParser) byte for byte, with the gottp
// command's refusals.

import (
	"encoding/json"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const (
	multiLibrary = "../../../testdata/multi-input-library"
	multiDir     = "example-os/1-2-3-a/interfaces-with-version"
)

func multiFS() fs.FS { return os.DirFS(multiLibrary) }

func multiFiles(t *testing.T) bridge.Files {
	t.Helper()
	out := bridge.Files{}
	err := fs.WalkDir(multiFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(multiFS(), p)
		out[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	refreshView(t, out)
	return out
}

// The load result gives a multi-input parser's inputs (name to command)
// and each sample set's captures (input to file path), expect_empty
// inputs and version input, so the editor can open and edit a set's
// captures. Its sample path stays empty: nothing written as "the sample"
// can land on a set's folder.
func TestLoadGivesSampleSetCaptures(t *testing.T) {
	var res bridge.LoadResult
	if err := json.Unmarshal(decode(t, bridge.Load(multiFiles(t))).Result, &res); err != nil {
		t.Fatal(err)
	}
	var multi, single *bridge.ParserEntry
	for i := range res.Parsers {
		if res.Parsers[i].MultiInput {
			multi = &res.Parsers[i]
		} else {
			single = &res.Parsers[i]
		}
	}
	if multi == nil || single == nil {
		t.Fatalf("parsers %+v", res.Parsers)
	}
	if want := map[string]string{"interfaces": "show interfaces brief", "version": "show version"}; !reflect.DeepEqual(multi.Inputs, want) {
		t.Errorf("inputs %v, want %v", multi.Inputs, want)
	}
	if single.Inputs != nil || single.Samples[0].Inputs != nil || single.Samples[0].ExpectEmptyInputs != nil {
		t.Errorf("a single-command parser has inputs: %+v", single)
	}
	want := []bridge.SampleEntry{
		{
			Expected: multiDir + "/expected/edge-1.json", Name: "edge-1", SoftwareVersion: "1.2(3)A", VersionSource: "input", VersionInput: "version",
			Inputs: map[string]string{"interfaces": multiDir + "/samples/edge-1/interfaces.txt", "version": multiDir + "/samples/edge-1/version.txt"},
		},
		{
			Name: "edge-2", SoftwareVersion: "1.2(3)A", VersionSource: "asserted", ExpectEmptyInputs: []string{"interfaces"},
			Inputs: map[string]string{"interfaces": multiDir + "/samples/edge-2/interfaces.txt", "version": multiDir + "/samples/edge-2/version.txt"},
		},
	}
	if !reflect.DeepEqual(multi.Samples, want) {
		t.Errorf("samples\n%+v\nwant\n%+v", multi.Samples, want)
	}
	// The single-command parser's entry is as before: no new key.
	b, _ := json.Marshal(single)
	for _, k := range []string{`"inputs"`, `"expect_empty_inputs"`, `"version_input"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("single-command entry holds %s: %s", k, b)
		}
	}
}

const (
	setInterfaces = "Gi0/2 203.0.113.5 up\r\n"
	setVersion    = "Example OS Software, Version 1.2(3)A\nlab-rtr-beta uptime is 1 day\n"
)

// Add sample with a sample set is gottp sample add --name --input...: the
// same files as library.AddSample, captures byte for byte (CRLF kept).
func TestAddSampleSetEqualsEngine(t *testing.T) {
	evidence := "Example OS Software, Version 1.2(3)A\n"
	for _, tc := range []struct {
		name string
		opts bridge.AddSampleOptions
		want parser.AddSampleRequest
	}{
		{"version-input",
			bridge.AddSampleOptions{Name: "edge-3", Inputs: map[string]string{"interfaces": setInterfaces, "version": setVersion}, VersionSource: "input", VersionInput: "version"},
			parser.AddSampleRequest{Name: "edge-3", Inputs: map[string][]byte{"interfaces": []byte(setInterfaces), "version": []byte(setVersion)}, VersionSource: "input", VersionInput: "version"}},
		{"evidence",
			bridge.AddSampleOptions{Name: "edge-3", Inputs: map[string]string{"interfaces": setInterfaces, "version": setVersion}, SoftwareVersion: "1.2(3)A", VersionSource: "evidence", Evidence: &evidence},
			parser.AddSampleRequest{Name: "edge-3", Inputs: map[string][]byte{"interfaces": []byte(setInterfaces), "version": []byte(setVersion)}, SoftwareVersion: "1.2(3)A", VersionSource: "evidence", Evidence: []byte(evidence)}},
		{"expect-empty-unknown",
			bridge.AddSampleOptions{Name: "quiet", Inputs: map[string]string{"interfaces": "", "version": setVersion}, ExpectEmptyInputs: []string{"interfaces"}},
			parser.AddSampleRequest{Name: "quiet", Inputs: map[string][]byte{"interfaces": {}, "version": []byte(setVersion)}, SoftwareVersion: "unknown", VersionSource: "unknown", ExpectEmptyInputs: []string{"interfaces"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, _ := library.ParseID(multiDir)
			req := tc.want
			want, err := library.AddSample(multiFS(), id, &req)
			if err != nil {
				t.Fatal(err)
			}
			opts := tc.opts
			opts.Parser = multiDir
			w, resp := bridge.AddSample(multiFiles(t), opts)
			got := addSampleResult(t, resp)
			sameFiles(t, w, want.Files)
			if got.Parser != want.Parser || got.Sample != req.Name || strings.Join(got.Files, ",") != strings.Join(want.Paths, ",") {
				t.Errorf("result %+v, engine %+v", got, want)
			}
			for _, f := range w {
				if f.Path == multiDir+"/samples/"+req.Name+"/interfaces.txt" && string(f.Data) != string(req.Inputs["interfaces"]) {
					t.Errorf("capture %q, want %q", f.Data, req.Inputs["interfaces"])
				}
			}
			// The set loads and checks as a set.
			var res bridge.LoadResult
			if err := json.Unmarshal(decode(t, bridge.Load(withFiles(multiFiles(t), w))).Result, &res); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, p := range res.Parsers {
				for _, s := range p.Samples {
					found = found || (s.Name == req.Name && len(s.Inputs) == 2)
				}
			}
			if !found {
				t.Errorf("the new set doesn't load: %+v", res.Parsers)
			}
		})
	}
}

// The gottp command's refusals for a sample set, before any file.
func TestAddSampleSetRefusals(t *testing.T) {
	set := map[string]string{"interfaces": setInterfaces, "version": setVersion}
	for _, tc := range []struct {
		name string
		opts bridge.AddSampleOptions
		want string
	}{
		{"text and inputs", bridge.AddSampleOptions{Name: "e3", Text: "x\n", Inputs: set}, "with no text"},
		{"expect_empty true", bridge.AddSampleOptions{Name: "e3", Inputs: set, ExpectEmpty: true}, "by input"},
		{"version input without source", bridge.AddSampleOptions{Name: "e3", Inputs: set, VersionInput: "version"}, "version_source is input"},
		{"source input without input", bridge.AddSampleOptions{Name: "e3", Inputs: set, VersionSource: "input"}, "needs version_input"},
		{"input and evidence", bridge.AddSampleOptions{Name: "e3", Inputs: set, VersionSource: "input", VersionInput: "version", Evidence: new(string)}, "no version evidence"},
		{"undeclared version input", bridge.AddSampleOptions{Name: "e3", Inputs: set, VersionSource: "input", VersionInput: "nope"}, "nope"},
		{"missing capture", bridge.AddSampleOptions{Name: "e3", Inputs: map[string]string{"interfaces": setInterfaces}}, "version"},
		{"undeclared capture", bridge.AddSampleOptions{Name: "e3", Inputs: map[string]string{"interfaces": setInterfaces, "version": setVersion, "extra": "x\n"}}, "extra"},
		{"empty capture not listed", bridge.AddSampleOptions{Name: "e3", Inputs: map[string]string{"interfaces": "", "version": setVersion}}, "interfaces"},
		{"existing set", bridge.AddSampleOptions{Name: "edge-1", Inputs: set, SoftwareVersion: "1.2(3)A", VersionSource: "asserted"}, "edge-1"},
		{"dashed host name", bridge.AddSampleOptions{Name: "core-rtr1-corp-lab-zz", Inputs: set}, "hostname"},
		{"single-command fields", bridge.AddSampleOptions{Name: "e3", Text: "x\n", ExpectEmptyInputs: []string{"interfaces"}}, "multi-input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Parser = multiDir
			w, resp := bridge.AddSample(multiFiles(t), o)
			got := decode(t, resp)
			if w != nil || got.Result != nil || !strings.Contains(got.Error, tc.want) {
				t.Errorf("got %d files, %+v; want an error holding %q", len(w), got, tc.want)
			}
		})
	}
	// A single-command parser refuses a set.
	w, resp := bridge.AddSample(multiFiles(t), bridge.AddSampleOptions{Parser: "example-os/1-2-3-a/show-version", Name: "e3", Inputs: set})
	if got := decode(t, resp); w != nil || got.Error == "" {
		t.Errorf("a single-command parser took a set: %+v", got)
	}
}

const multiTemplate = "<group name=\"arp*\" input=\"arp\">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n</group>\n"

func newMultiOpts() bridge.NewParserOptions {
	return bridge.NewParserOptions{
		Platform: "Example OS", SoftwareVersion: "1.2(3)A", Name: "arp with version",
		Inputs:   map[string]string{"arp": "show ip arp", "version": "show version"},
		Template: multiTemplate, Created: testAt,
	}
}

// New parser with a name and inputs is gottp parser new --name --input...:
// the same files as library.NewParser, with or without a first sample set.
func TestNewMultiInputParserEqualsEngine(t *testing.T) {
	at, _ := time.Parse(time.RFC3339, testAt)
	arp := "192.0.2.30 02:00:5e:10:00:30 Gi0/3\n"
	for _, withSample := range []bool{false, true} {
		o := newMultiOpts()
		req := &library.NewParserRequest{Platform: o.Platform, SoftwareVersion: o.SoftwareVersion, Name: o.Name, Inputs: o.Inputs, Template: o.Template, Created: at}
		if withSample {
			o.Sample = &bridge.AddSampleOptions{Name: "lab-1", Inputs: map[string]string{"arp": arp, "version": setVersion}, VersionSource: "input", VersionInput: "version"}
			req.Sample = &parser.AddSampleRequest{Name: "lab-1", Inputs: map[string][]byte{"arp": []byte(arp), "version": []byte(setVersion)}, VersionSource: "input", VersionInput: "version"}
		}
		want, err := library.NewParser(multiFS(), req)
		if err != nil {
			t.Fatal(err)
		}
		w, resp := bridge.NewParser(multiFiles(t), o)
		got := decode(t, resp)
		if got.Error != "" {
			t.Fatalf("sample %v: %s %v", withSample, got.Error, got.Problems)
		}
		sameFiles(t, w, want.Files)
		var r bridge.NewParserResult
		if err := json.Unmarshal(got.Result, &r); err != nil {
			t.Fatal(err)
		}
		if r.Parser != "example-os/1-2-3-a/arp-with-version" || r.Sample != want.Sample || (withSample && r.Sample != "lab-1") || r.Guard == nil {
			t.Errorf("result %+v", r)
		}
		// It loads as a multi-input parser.
		var res bridge.LoadResult
		lr := decode(t, bridge.Load(withFiles(multiFiles(t), w)))
		if len(lr.Problems) != 0 {
			t.Fatalf("problems %v", lr.Problems)
		}
		if err := json.Unmarshal(lr.Result, &res); err != nil {
			t.Fatal(err)
		}
		ok := false
		for _, p := range res.Parsers {
			ok = ok || (p.Parser.Path == r.Parser && p.MultiInput && len(p.Inputs) == 2)
		}
		if !ok {
			t.Errorf("not a multi-input parser after the write: %+v", res.Parsers)
		}
	}
}

// The gottp command's refusals for a new multi-input parser: a name equal
// to a cleaned command, two inputs with one cleaned command, fewer than
// two inputs, a command beside the name, and names (the parser's, an
// input's) the sample guard flags, dashed forms included (#487).
func TestNewMultiInputParserRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*bridge.NewParserOptions)
		want string
	}{
		{"name is a cleaned command", func(o *bridge.NewParserOptions) { o.Name = "Show  IP ARP" }, "cleaned form of its own input"},
		{"duplicate cleaned commands", func(o *bridge.NewParserOptions) {
			o.Inputs = map[string]string{"arp": "show version", "version": "Show  Version"}
		}, "once cleaned"},
		{"one input", func(o *bridge.NewParserOptions) { o.Inputs = map[string]string{"arp": "show ip arp"} }, "at least 2"},
		{"command and name", func(o *bridge.NewParserOptions) { o.Command = "show ip arp" }, "not both"},
		{"no name", func(o *bridge.NewParserOptions) { o.Name = "" }, "the name is required"},
		{"dotted host name", func(o *bridge.NewParserOptions) { o.Name = "rtr1.corp-lab.zz joined" }, "hostname"},
		{"dashed address", func(o *bridge.NewParserOptions) { o.Name = "arp 10 1 2 3" }, "ipv4"},
		{"dashed address platform", func(o *bridge.NewParserOptions) { o.Platform = "edge 10 1 2 3" }, "ipv4"},
		{"dashed host name platform", func(o *bridge.NewParserOptions) { o.Platform = "rtr1 corp-lab zz" }, "hostname"},
		{"dashed host name version", func(o *bridge.NewParserOptions) { o.SoftwareVersion = "rtr1 corp-lab zz" }, "hostname"},
		{"dashed host name input", func(o *bridge.NewParserOptions) {
			o.Inputs = map[string]string{"rtr1-corp-lab-zz": "show ip arp", "version": "show version"}
		}, "hostname"},
		{"bad input name", func(o *bridge.NewParserOptions) {
			o.Inputs = map[string]string{"ARP": "show ip arp", "version": "show version"}
		}, "input name"},
		{"first sample as text", func(o *bridge.NewParserOptions) { o.Sample = &bridge.AddSampleOptions{Name: "lab-1", Text: "x\n"} }, "sample set"},
		{"first set missing a capture", func(o *bridge.NewParserOptions) {
			o.Sample = &bridge.AddSampleOptions{Name: "lab-1", Inputs: map[string]string{"arp": "192.0.2.1 x y\n"}}
		}, "version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newMultiOpts()
			tc.edit(&o)
			w, resp := bridge.NewParser(multiFiles(t), o)
			got := decode(t, resp)
			if w != nil || got.Result != nil || !strings.Contains(got.Error+problemText(got.Problems), tc.want) {
				t.Errorf("got %d files, %+v; want an error holding %q", len(w), got, tc.want)
			}
			if strings.Contains(got.Error, "rtr1.corp-lab.zz") || (tc.name != "dashed host name input" && strings.Contains(got.Error, "rtr1-corp-lab-zz")) || strings.Contains(got.Error, "10-1-2-3") {
				t.Errorf("unmasked name in %q", got.Error)
			}
		})
	}
	// A version's cleaned form keeps the guard's version-folder exemption
	// from the address rule, as gottp parser new's --version does, where
	// the guard keeps it: the version is one token (#862 review).
	v := newMultiOpts()
	v.SoftwareVersion = "edge_10_1_2_3"
	if _, resp := bridge.NewParser(multiFiles(t), v); decode(t, resp).Error != "" {
		t.Errorf("refused a version whose cleaned form is a dotted-quad-like version: %+v", decode(t, resp))
	}
	v.SoftwareVersion = "edge 10 1 2 3"
	if _, resp := bridge.NewParser(multiFiles(t), v); !strings.Contains(decode(t, resp).Error, "looks like an ipv4") {
		t.Errorf("took a version with white space whose cleaned form is an address: %+v", decode(t, resp))
	}
	// A single-command parser can't take a first sample set.
	o := bridge.NewParserOptions{Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show ip arp", Template: "{{ x }}\n", Created: testAt,
		Sample: &bridge.AddSampleOptions{Name: "lab-1", Inputs: map[string]string{"a": "x\n"}}}
	if w, resp := bridge.NewParser(multiFiles(t), o); w != nil || !strings.Contains(decode(t, resp).Error, "multi-input") {
		t.Errorf("a single-command parser took a first set: %+v", decode(t, resp))
	}
}

func problemText(ps []parser.Problem) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Path + ": " + p.Message + "\n")
	}
	return b.String()
}

// Approve on a multi-input parser's sample set (and the whole parser) is
// library.Approve's, as for a single-command parser: the editor's Approve
// sample and Approve parser buttons call it with <parser>/samples/<set>.
func TestApproveSampleSetEqualsEngine(t *testing.T) {
	withVersion(t, "v9.9.9")
	at, _ := time.Parse(time.RFC3339, testAt)
	for _, id := range []string{multiDir + "/samples/edge-2", multiDir + "/samples/edge-1", multiDir} {
		lid, err := library.ParseID(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := library.Approve(multiFS(), lid, library.ApproveOptions{GottpVersion: "v9.9.9", Accepted: at})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Passed {
			t.Fatalf("%s: the gates fail: %+v", id, res)
		}
		w, resp := bridge.Approve(multiFiles(t), bridge.ApproveOptions{ID: id, Accepted: testAt})
		wantResult(t, resp, engineJSON(t, res))
		sameFiles(t, w, res.Files)
		if id == multiDir+"/samples/edge-2" {
			found := false
			for _, f := range w {
				found = found || f.Path == "example-os/commands/interfaces-with-version/expected/1-2-3-a/edge-2.json"
			}
			if !found {
				t.Errorf("no approved output for the set: %v", w)
			}
		}
	}
}
