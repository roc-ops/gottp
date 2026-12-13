package bridge_test

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// An invented sample: documentation-range addresses and a locally
// administered MAC, which the sample guard flags.
const newSampleText = "192.0.2.30 02:00:5e:10:00:30 Gi0/3\n"

func addSampleResult(t *testing.T, r *bridge.Response) bridge.AddSampleResult {
	t.Helper()
	got := decode(t, r)
	if got.Error != "" {
		t.Fatalf("error: %s (problems %v)", got.Error, got.Problems)
	}
	var out bridge.AddSampleResult
	if err := json.Unmarshal(got.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func withFiles(f bridge.Files, w bridge.Written) bridge.Files {
	out := bridge.Files{}
	for p, b := range f {
		out[p] = b
	}
	for _, x := range w {
		out[x.Path] = x.Data
	}
	return out
}

func TestAddSampleEqualsEngine(t *testing.T) {
	evidence := "Example OS 9.0\n"
	for _, tc := range []struct {
		name string
		opts bridge.AddSampleOptions
		want parser.AddSampleRequest
	}{
		{"asserted", bridge.AddSampleOptions{Name: "lab-3", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "asserted"},
			parser.AddSampleRequest{Name: "lab-3", Text: []byte(newSampleText), SoftwareVersion: "9.0", VersionSource: "asserted"}},
		{"evidence", bridge.AddSampleOptions{Name: "lab-3", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "evidence", Evidence: &evidence},
			parser.AddSampleRequest{Name: "lab-3", Text: []byte(newSampleText), SoftwareVersion: "9.0", VersionSource: "evidence", Evidence: []byte(evidence)}},
		{"unknown", bridge.AddSampleOptions{Name: "lab-3", Text: newSampleText},
			parser.AddSampleRequest{Name: "lab-3", Text: []byte(newSampleText), SoftwareVersion: "unknown", VersionSource: "unknown"}},
		{"expect-empty", bridge.AddSampleOptions{Name: "quiet", Text: "", ExpectEmpty: true, SoftwareVersion: "unknown", VersionSource: "unknown"},
			parser.AddSampleRequest{Name: "quiet", Text: []byte{}, SoftwareVersion: "unknown", VersionSource: "unknown", ExpectEmpty: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, _ := library.ParseID(pArpPass)
			req := tc.want
			want, err := library.AddSample(engineFS(), id, &req)
			if err != nil {
				t.Fatal(err)
			}
			opts := tc.opts
			opts.Parser = pArpPass
			w, resp := bridge.AddSample(files(t), opts)
			got := addSampleResult(t, resp)
			sameFiles(t, w, want.Files)
			if got.Kind != library.KindSampleAdd || got.Parser != want.Parser || got.Sample != req.Name || got.LibraryDigest != want.LibraryDigest || got.LibraryID != want.LibraryID || strings.Join(got.Files, ",") != strings.Join(want.Paths, ",") {
				t.Errorf("result %+v, engine %+v", got, want)
			}
			for _, f := range w {
				if !strings.HasPrefix(f.Path, "other-os/") || strings.Contains(f.Path, "/expected/") {
					t.Errorf("writes %s", f.Path)
				}
			}
			// The guard ran over the new files, and only them.
			if got.Guard == nil {
				t.Fatal("no guard result")
			}
			after := withFiles(files(t), w)
			wantGuard, err := library.GuardScan(after.FS(), &guard.Options{Paths: want.Paths})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Guard.Findings) != len(wantGuard.Findings) {
				t.Errorf("guard: %d findings, want %d", len(got.Guard.Findings), len(wantGuard.Findings))
			}
			for _, f := range got.Guard.Findings {
				if !strings.HasPrefix(f.File, "other-os/commands/show-arp/samples/") {
					t.Errorf("guard finding outside the new files: %s", f.File)
				}
			}
			if tc.name == "asserted" && len(got.Guard.Findings) == 0 {
				t.Error("the guard found nothing in a sample holding a MAC")
			}
		})
	}
}

func TestAddSampleRefusals(t *testing.T) {
	evidence := "x\n"
	for _, tc := range []struct {
		name string
		opts bridge.AddSampleOptions
		want string
	}{
		{"clash", bridge.AddSampleOptions{Parser: pArpPass, Name: "dist-1", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "asserted"}, "already has a sample dist-1"},
		{"dotdot", bridge.AddSampleOptions{Parser: pArpPass, Name: "..", Text: newSampleText}, "must start with"},
		{"slash", bridge.AddSampleOptions{Parser: pArpPass, Name: "a/b", Text: newSampleText}, "must start with"},
		{"escape", bridge.AddSampleOptions{Parser: pArpPass, Name: "../../x", Text: newSampleText}, "must start with"},
		{"absolute", bridge.AddSampleOptions{Parser: pArpPass, Name: "/etc/passwd", Text: newSampleText}, "must start with"},
		{"upper", bridge.AddSampleOptions{Parser: pArpPass, Name: "Lab", Text: newSampleText}, "must start with"},
		{"unicode", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab\u202e1", Text: newSampleText}, "must start with"},
		{"txt", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab.txt", Text: newSampleText}, "ends in .txt"},
		{"address", bridge.AddSampleOptions{Parser: pArpPass, Name: "10.20.30.40", Text: newSampleText}, "looks like"},
		{"host", bridge.AddSampleOptions{Parser: pArpPass, Name: "core-rtr1.corp-lab.zz", Text: newSampleText}, "looks like"},
		{"no-source", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText, SoftwareVersion: "9.0"}, "say how"},
		{"evidence-missing", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "evidence"}, "needs the version evidence"},
		{"evidence-asserted", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "asserted", Evidence: &evidence}, "not both"},
		{"evidence-no-version", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText, Evidence: &evidence}, "give the version too"},
		{"empty", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: " \n"}, "the sample is empty"},
		{"nul", bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: "a\x00b"}, "NUL"},
		{"no-parser", bridge.AddSampleOptions{Parser: "other-os/9-0/show-nothing", Name: "lab-3", Text: newSampleText}, "no such parser"},
		{"sample-id", bridge.AddSampleOptions{Parser: pArpPass + "/samples/dist-1", Name: "lab-3", Text: newSampleText}, "names a sample"},
		{"parser-escape", bridge.AddSampleOptions{Parser: "../other-os/9-0/show-arp", Name: "lab-3", Text: newSampleText}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, resp := bridge.AddSample(files(t), tc.opts)
			got := decode(t, resp)
			if w != nil || got.Result != nil || got.Error == "" || !strings.Contains(got.Error, tc.want) {
				t.Errorf("got files %v, %+v; want an error holding %q", w, got, tc.want)
			}
		})
	}
	// A bad file path is refused before anything runs.
	_, resp := bridge.AddSample(bridge.Files{"../evil.txt": []byte("x")}, bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText})
	if !strings.Contains(decode(t, resp).Error, "not a library-relative path") {
		t.Errorf("took a bad path: %+v", decode(t, resp))
	}
}

// An added sample approves nothing: a model-made parser no person approved
// stays unapproved (neither pass nor fail), and the new sample has no
// approved output.
func TestAddSampleKeepsModelParserUnapproved(t *testing.T) {
	gen, resp := bridge.SaveGenerated(files(t), bridge.GeneratedOptions{
		Platform: "Other-OS", SoftwareVersion: "9.0", Command: "show ip arp",
		Template:   "<group name=\"arp\">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n",
		Provenance: library.GeneratedProvenance{ModelID: "example-model"},
		Samples:    []bridge.GeneratedSampleOption{{Name: "lab-1", Text: "192.0.2.1 02:00:5e:10:00:01 Gi0/1\n"}},
		Created:    testAt,
	})
	var g library.GeneratedResult
	if err := json.Unmarshal(decode(t, resp).Result, &g); err != nil {
		t.Fatal(err)
	}
	lib := withFiles(files(t), gen)
	w, resp := bridge.AddSample(lib, bridge.AddSampleOptions{Parser: g.Path, Name: "lab-2", Text: newSampleText, SoftwareVersion: "9.0", VersionSource: "asserted"})
	addSampleResult(t, resp)
	manifest := viewFile(t, withFiles(lib, w), g.Path+"/manifest.yaml")
	before := viewFile(t, lib, g.Path+"/manifest.yaml")
	mb, err := parser.ParseManifest(before)
	if err != nil {
		t.Fatal(err)
	}
	ma, err := parser.ParseManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ma.Provenance, mb.Provenance) {
		t.Errorf("provenance changed: %+v → %+v", mb.Provenance, ma.Provenance)
	}
	after := withFiles(lib, w)
	res, err := library.Test(after.FS(), &library.TestOptions{Paths: []string{g.Path}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Parsers) != 1 || !res.Parsers[0].Unapproved || res.Parsers[0].Passed {
		t.Fatalf("model-made parser after add sample: %+v", res.Parsers)
	}
}

func TestNewParserEqualsEngine(t *testing.T) {
	tmpl := "<group name=\"clock\">\n{{ time }}\n</group>\n"
	at, _ := time.Parse(time.RFC3339, testAt)
	for _, platform := range []string{"Other-OS", "Third OS"} {
		t.Run(platform, func(t *testing.T) {
			want, err := library.NewParser(engineFS(), &library.NewParserRequest{Platform: platform, SoftwareVersion: "9.1", Command: "show clock", Template: tmpl, Created: at})
			if err != nil {
				t.Fatal(err)
			}
			w, resp := bridge.NewParser(files(t), bridge.NewParserOptions{Platform: platform, SoftwareVersion: "9.1", Command: "show clock", Template: tmpl, Created: testAt})
			sameFiles(t, w, want.Files)
			var got bridge.NewParserResult
			if err := json.Unmarshal(decode(t, resp).Result, &got); err != nil {
				t.Fatal(err)
			}
			if got.Kind != library.KindParserNew || got.Parser != want.Parser || got.NewPlatform != want.NewPlatform || got.Guard == nil || got.Sample != "" {
				t.Errorf("result %+v, engine %+v", got, want)
			}
			m, err := parser.ParseManifest(viewFile(t, withFiles(files(t), w), want.Parser+"/manifest.yaml"))
			if err != nil || m.Provenance.Generator != parser.GeneratorHuman {
				t.Errorf("manifest %+v: %v", m, err)
			}
		})
	}
}

func TestNewParserWithFirstSample(t *testing.T) {
	tmpl := "<group name=\"arp\">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n"
	opts := bridge.NewParserOptions{Platform: "Other-OS", SoftwareVersion: "9.1", Command: "show ip arp", Template: tmpl, Created: testAt,
		Sample: &bridge.AddSampleOptions{Name: "lab-1", Text: newSampleText, SoftwareVersion: "9.1", VersionSource: "asserted"}}
	w, resp := bridge.NewParser(files(t), opts)
	var got bridge.NewParserResult
	r := decode(t, resp)
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if err := json.Unmarshal(r.Result, &got); err != nil {
		t.Fatal(err)
	}
	dir := "other-os/9-1/show-ip-arp"
	const cmd = "other-os/commands/show-ip-arp"
	want := []string{cmd + "/command.yaml", cmd + "/samples/9-1/lab-1.txt", cmd + "/templates.yaml", cmd + "/templates/1.ttp", "other-os/versions/9-1.yaml"}
	if got.Parser != dir || got.Sample != "lab-1" || strings.Join(got.Files, ",") != strings.Join(want, ",") || len(w) != 5 {
		t.Fatalf("result %+v, %d files", got, len(w))
	}
	if len(got.Guard.Findings) == 0 {
		t.Error("the guard found nothing in a first sample holding a MAC")
	}
	after := withFiles(files(t), w)
	res, err := library.Test(after.FS(), &library.TestOptions{Paths: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Parsers) != 1 || res.Parsers[0].Passed || len(res.Parsers[0].Samples) != 1 || res.Parsers[0].Samples[0].Status != "unapproved" {
		t.Fatalf("new parser with a sample: %+v", res.Parsers)
	}
	// A bad first sample refuses the whole step.
	opts.Sample.Name = "../x"
	if w, resp := bridge.NewParser(files(t), opts); w != nil || decode(t, resp).Error == "" {
		t.Error("a bad first sample was accepted")
	}
}

func TestNewParserRefusals(t *testing.T) {
	tmpl := "<group name=\"x\">\n{{ x }}\n</group>\n"
	ok := bridge.NewParserOptions{Platform: "Other-OS", SoftwareVersion: "9.1", Command: "show clock", Template: tmpl}
	for _, tc := range []struct {
		name string
		edit func(*bridge.NewParserOptions)
		want string
	}{
		{"exists", func(o *bridge.NewParserOptions) { o.SoftwareVersion, o.Command = "9.0", "show arp" }, "exists already"},
		{"exists-spelling", func(o *bridge.NewParserOptions) { o.SoftwareVersion, o.Command = "9.0", "Show  ARP" }, "exists already"},
		{"platform-mismatch", func(o *bridge.NewParserOptions) { o.Platform = "other os" }, "doesn't match"},
		{"no-letter", func(o *bridge.NewParserOptions) { o.Command = "../.." }, "no letter or digit"},
		{"control", func(o *bridge.NewParserOptions) { o.Command = "show\nclock" }, "control character"},
		{"bidi", func(o *bridge.NewParserOptions) { o.Command = "show \u202eclock" }, "isn't printable"},
		{"address", func(o *bridge.NewParserOptions) { o.Command = "ping 10.20.30.40" }, "looks like"},
		// The cleaned forms name folders too, so they are checked as the
		// gottp command checks them (a version skips the address rule).
		{"dashed-address-platform", func(o *bridge.NewParserOptions) { o.Platform = "edge 10 1 2 3" }, "ipv4"},
		{"dashed-host-platform", func(o *bridge.NewParserOptions) { o.Platform = "rtr1 corp-lab zz" }, "hostname"},
		{"dashed-host-version", func(o *bridge.NewParserOptions) { o.SoftwareVersion = "rtr1 corp-lab zz" }, "hostname"},
		{"dashed-address-command", func(o *bridge.NewParserOptions) { o.Command = "ping 10 1 2 3" }, "ipv4"},
		{"dashed-ipv6-command", func(o *bridge.NewParserOptions) { o.Command = "ping fd12 3456 789a 1 0 0 0 5" }, "ipv6"},
		{"dashed-ipv6-platform", func(o *bridge.NewParserOptions) { o.Platform = "edge fd12-3456--1" }, "ipv6"},
		{"empty-template", func(o *bridge.NewParserOptions) { o.Template = " " }, "template is empty"},
		{"bad-template", func(o *bridge.NewParserOptions) {
			o.Template = "<vars include=\"vars.yaml\"/>\n<group>\n{{ a }}\n</group>\n"
		}, "compile"},
		{"no-platform", func(o *bridge.NewParserOptions) { o.Platform = "" }, "required"},
		{"bad-created", func(o *bridge.NewParserOptions) { o.Created = "yesterday" }, "created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := ok
			tc.edit(&o)
			w, resp := bridge.NewParser(files(t), o)
			got := decode(t, resp)
			if w != nil || got.Result != nil || !strings.Contains(got.Error, tc.want) {
				t.Errorf("got %d files, %+v; want an error holding %q", len(w), got, tc.want)
			}
			if strings.Contains(got.Error, "rtr1-corp-lab-zz") || strings.Contains(got.Error, "10-1-2-3") || strings.Contains(got.Error, "fd12-3456") {
				t.Errorf("unmasked name in %q", got.Error)
			}
		})
	}
	// A version's cleaned form keeps the guard's exemption from the
	// address rules only where the guard keeps it (guard.VersionNameSkips,
	// #862 review): the version is one token. With white space in it, its
	// cleaned form is any name, as gottp parser new's --version does.
	v := ok
	for _, sv := range []string{"9_12_4_37", "fd12_3456_789a_1_0_0_0_5"} {
		v.SoftwareVersion = sv
		if _, resp := bridge.NewParser(files(t), v); decode(t, resp).Error != "" {
			t.Errorf("refused %s: %+v", sv, decode(t, resp))
		}
	}
	for sv, kind := range map[string]string{"edge 10 1 2 3": "ipv4", "fd12 3456 789a 1 0 0 0 5": "ipv6"} {
		v.SoftwareVersion = sv
		if _, resp := bridge.NewParser(files(t), v); !strings.Contains(decode(t, resp).Error, "looks like an "+kind) {
			t.Errorf("took %s: %+v", sv, decode(t, resp))
		}
	}
	if _, resp := bridge.NewParser(bridge.Files{"/abs": []byte("x")}, ok); !strings.Contains(decode(t, resp).Error, "not a library-relative path") {
		t.Error("took a bad path")
	}
}

// #862: a four-part software version is a version, not an address, in
// every spelling, as gottp parser new takes it: the version as given and
// cleaned skip the address rules, the guard leaves the version list file
// named after it (<platform>/versions/<v>.yaml) alone, and every other
// rule (a MAC, an email, a host name) still refuses a version.
func TestNewParserFourPartVersions(t *testing.T) {
	tmpl := "<group name=\"x\">\n{{ x }}\n</group>\n"
	for _, v := range []string{"9.12.4.37", "9-12-4-37", "9_12_4_37", "v9.12.4.37", "R9.12.4.37", "9.12.4.37-x", "fd00::1:2", "::ffff:10.1.2.3", "rtr-10.1.2.3", "R10.1.2.3"} {
		for name, o := range map[string]bridge.NewParserOptions{
			"single": {Platform: "Other-OS", SoftwareVersion: v, Command: "show clock", Template: tmpl, Created: testAt},
			"multi":  {Platform: "Other-OS", SoftwareVersion: v, Name: "clock with version", Inputs: map[string]string{"clock": "show clock", "version": "show version"}, Template: tmpl, Created: testAt},
		} {
			w, resp := bridge.NewParser(files(t), o)
			got := decode(t, resp)
			if got.Error != "" || w == nil {
				t.Errorf("%s %s: %+v", name, v, got)
				continue
			}
			var res bridge.NewParserResult
			if err := json.Unmarshal(got.Result, &res); err != nil {
				t.Fatal(err)
			}
			if !hasPrefix(res.Files, "other-os/versions/") {
				t.Errorf("%s %s: no version list in %v", name, v, res.Files)
			}
			for _, f := range res.Guard.Findings {
				if f.Line == 0 && strings.Contains(f.File, "/versions/") {
					t.Errorf("%s %s: the version list's name is flagged: %+v", name, v, f)
				}
			}
		}
	}
	for v, kind := range map[string]string{
		"02:00:5e:00:53:01": "mac", "ops@corp-lab.zz": "email", "rtr1.corp-lab.zz": "hostname", "02-00-5e-00-53-01": "mac",
		// #862 review: a version is one token with one address, bounded
		// by the token's ends, a letter, '-' or '_'.
		"9.12.4.37 mgmt 10.1.2.3": "ipv4", "mgmt at 10.1.2.3": "ipv4", "http://10.1.2.3/x": "ipv4", "a/10.1.2.3": "ipv4",
		"10.1.2.3:22": "ipv4", "9.12.4.37-10.1.2.3": "ipv4", "(10.1.2.3)": "ipv4", "fd00::1:2/64": "ipv6",
		// Round 2: a second IPv4 address the pattern layer doesn't count
		// on its own, after a number or an address it never flags.
		"9-12-4-37-10-1-2-3": "ipv4", "10-1-2-3-10-1-2-4": "ipv4", "9-12-4-37-0-10-1-2-3": "ipv4", "9.12.4.37.10.1.2.3": "ipv4",
		"1.10.1.2.3": "ipv4", "10.1.2.3.4": "ipv4", "192.0.2.1-10.1.2.3": "ipv4", "fe80::1-10.1.2.3": "ipv4",
		"255.255.255.0-10.1.2.3": "ipv4", "9.12.4.37-2": "ipv4",
	} {
		o := bridge.NewParserOptions{Platform: "Other-OS", SoftwareVersion: v, Command: "show clock", Template: tmpl}
		w, resp := bridge.NewParser(files(t), o)
		if got := decode(t, resp); w != nil || !strings.Contains(got.Error, "the software version looks like") || !strings.Contains(got.Error, kind) || strings.Contains(got.Error, v) {
			t.Errorf("version %s: %+v", v, got)
		}
	}
	// The other names are as before: an address in the platform or the
	// command is refused, with a four-part version beside it.
	for name, o := range map[string]bridge.NewParserOptions{
		"platform": {Platform: "edge 10.1.2.3", SoftwareVersion: "9.12.4.37", Command: "show clock", Template: tmpl},
		"command":  {Platform: "Other-OS", SoftwareVersion: "9.12.4.37", Command: "ping 10.1.2.3", Template: tmpl},
	} {
		w, resp := bridge.NewParser(files(t), o)
		if got := decode(t, resp); w != nil || !strings.Contains(got.Error, "looks like an ipv4") || strings.Contains(got.Error, "10.1.2.3") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// hasPrefix reports whether one of files starts with prefix.
func hasPrefix(files []string, prefix string) bool {
	for _, f := range files {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

// A sample named from its file's name (the editor's suggestion, as gottp
// sample add names one with no --name) is refused when the file's own name
// looks like an address or a dotted host name, even where the cleaned name
// alone wouldn't be; the refusal is the gottp command's, masked. A name the
// person typed in place of the suggestion is theirs, as --name is. The
// guard flags most dashed forms in names too (#487): 10-20-30-40 and
// core-rtr1-corp-lab-zz (the host name rtr1-corp-lab-zz inside a longer
// name) alone are refused, as the sample name.
func TestAddSampleChecksTheFilesOwnName(t *testing.T) {
	for _, tc := range []struct {
		file, clean, kind string
		cleanFlagged      bool
	}{
		{"10.20.30.40.txt", "10-20-30-40", "ipv4", true},
		{`C:\samples\10.20.30.40.txt`, "10-20-30-40", "ipv4", true},
		{"core-rtr1.corp-lab.zz.txt", "core-rtr1-corp-lab-zz", "hostname", true},
		{"dir/core-rtr1.corp-lab.zz.txt", "core-rtr1-corp-lab-zz", "hostname", true},
		{"core-rtr.corp-lab.zz.txt", "core-rtr-corp-lab-zz", "hostname", false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			_, resp := bridge.AddSample(files(t), bridge.AddSampleOptions{Parser: pArpPass, Name: tc.clean, Text: newSampleText})
			e := decode(t, resp).Error
			switch {
			case tc.cleanFlagged && (!strings.HasPrefix(e, "the sample name looks like a") || !strings.Contains(e, tc.kind) || strings.Contains(e, tc.clean)):
				t.Fatalf("the cleaned name alone: want a masked refusal, got %q", e)
			case !tc.cleanFlagged && e != "":
				t.Fatalf("the cleaned name alone: %s", e)
			}
			opts := bridge.AddSampleOptions{Parser: pArpPass, Name: tc.clean, Text: newSampleText, SourceName: tc.file}
			w, resp := bridge.AddSample(files(t), opts)
			got := decode(t, resp)
			if w != nil || got.Result != nil || !strings.HasPrefix(got.Error, "the sample file's name looks like") || !strings.Contains(got.Error, "names must not identify a device or a network; type another name") {
				t.Fatalf("got %d files, %+v", len(w), got)
			}
			if !strings.Contains(got.Error, tc.kind) || strings.Contains(got.Error, "10.20.30.40") || strings.Contains(got.Error, "corp-lab.zz") {
				t.Errorf("not the masked preview of a %s: %s", tc.kind, got.Error)
			}
			// The same for New parser's first sample.
			np := bridge.NewParserOptions{Platform: "Other-OS", SoftwareVersion: "9.1", Command: "show ip arp", Template: "<group name=\"arp\">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n", Created: testAt, Sample: &opts}
			w, resp = bridge.NewParser(files(t), np)
			if got := decode(t, resp); w != nil || !strings.HasPrefix(got.Error, "the sample file's name looks like") {
				t.Errorf("New parser's first sample: %d files, %+v", len(w), got)
			}
			// A name the person typed instead is checked as itself.
			opts.Name = "lab-3"
			if _, resp := bridge.AddSample(files(t), opts); decode(t, resp).Error != "" {
				t.Errorf("a typed name: %s", decode(t, resp).Error)
			}
		})
	}
	// An ordinary file name passes.
	if _, resp := bridge.AddSample(files(t), bridge.AddSampleOptions{Parser: pArpPass, Name: "lab-3", Text: newSampleText, SourceName: "Lab 3.txt"}); decode(t, resp).Error != "" {
		t.Errorf("Lab 3.txt: %s", decode(t, resp).Error)
	}
}

// viewFile reads a file of the library's view (library.View) of f.
func viewFile(t *testing.T, f bridge.Files, p string) []byte {
	t.Helper()
	lib, _ := library.Load(f.FS())
	data, err := fs.ReadFile(lib.View(), p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
