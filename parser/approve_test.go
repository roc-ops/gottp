package parser_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/parser"
)

var approveAt = time.Date(2026, 12, 2, 10, 30, 0, 0, time.FixedZone("example", 3600))

const approveAccepted = "2026-12-02T09:30:00Z"

func approve(t *testing.T, fsys fstest.MapFS, sample string) *parser.ApproveResult {
	t.Helper()
	p, err := parser.Load(fsys, ".")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	res, err := p.Approve(&parser.ApproveOptions{Sample: sample, GottpVersion: "v0.5.0", Accepted: approveAt})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	checkResultJSON(t, "", res)
	for _, r := range res.Reports {
		checkResultJSON(t, "", r)
	}
	return res
}

// apply writes files into fsys, as the caller of Approve would.
func apply(fsys fstest.MapFS, files []parser.File) {
	for _, f := range files {
		fsys[f.Path] = &fstest.MapFile{Data: f.Data}
	}
}

func paths(files []parser.File) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

// ifApproved is ifOutput as Approve writes it.
const ifApproved = `[
    {
        "interface": [
            {
                "ip": "192.0.2.1",
                "name": "Gi0/0",
                "status": "up"
            },
            {
                "ip": "198.51.100.2",
                "name": "Gi0/1",
                "status": "down"
            }
        ]
    }
]
`

// Approve on failing gates returns the failures and no file.
func TestApproveFailingGatesReturnsNoFiles(t *testing.T) {
	cases := map[string]struct {
		f      fixture
		sample string
	}{
		"gate 1":           {fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample + "Total: 2 interfaces\n"}}, ""},
		"gate 2":           {fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": "Gi0/0 192.0.2.1 testing\n"}}, ""},
		"one of two":       {fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": "Gi0/0 192.0.2.1 testing\n"}}, ""},
		"the one sample":   {fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": "Gi0/0 192.0.2.1 testing\n"}}, "edge-2"},
		"parser-level":     {fixture{template: ifTemplate, schema: strings.Replace(ifSchema, "list interface", "list iface", 1), samples: map[string]string{"edge-1": ifSample}}, ""},
		"no samples":       {fixture{template: ifTemplate, schema: ifSchema}, ""},
		"does not compile": {fixture{template: "<group name=\"g\">\n{{ v | nosuchfunction }}\n</group>\n", samples: map[string]string{"edge-1": "x\n"}}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res := approve(t, c.f.fs(), c.sample)
			if res.Passed || len(res.Files) != 0 || len(res.Changes) != 0 {
				t.Fatalf("want no files on failing gates, got passed=%v files=%v changes=%+v", res.Passed, paths(res.Files), res.Changes)
			}
			if len(res.Reports) == 0 {
				t.Errorf("want a failure report")
			}
		})
	}
}

// Approving one sample needs only that sample to pass the gates.
func TestApproveOneSampleIgnoresTheOthers(t *testing.T) {
	f := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": "Gi0/0 192.0.2.1 testing\n"}}
	res := approve(t, f.fs(), "edge-1")
	if !res.Passed || res.Sample != "edge-1" || len(res.Samples) != 1 || res.Samples[0].Sample != "edge-1" {
		t.Fatalf("want edge-1 approved alone, got %+v", res)
	}
	if got, want := paths(res.Files), []string{"expected/edge-1.json", "manifest.yaml"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if !strings.Contains(res.StampKept, "edge-2 fails") {
		t.Errorf("edge-2 fails its gates, so the stamp must stay: %q", res.StampKept)
	}
}

// Approving one sample writes its approved output and accepted, but sets
// gottp_version only when every other sample passes its full test.
func TestApproveOneSampleStampsOnlyWhenTheOthersPass(t *testing.T) {
	stamped := humanMade + "  gottp_version: v0.4.0\n"
	wrong := strings.Replace(ifApproved, `"up"`, `"down"`, 1)
	cases := map[string]struct {
		expected map[string]string
		version  string // the gottp_version after approving edge-1
		kept     string // in StampKept; "" when stamped
	}{
		"edge-2 passes":     {map[string]string{"edge-2": ifApproved}, "v0.5.0", ""},
		"edge-2 compare":    {map[string]string{"edge-2": wrong}, "v0.4.0", "stamped by gottp v0.4.0, because not every other sample passes its test: edge-2 fails"},
		"edge-2 unapproved": {nil, "v0.4.0", "edge-2 has no approved output"},
		"edge-2 not JSON":   {map[string]string{"edge-2": "not json\n"}, "v0.4.0", "edge-2 fails"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := fixture{provenance: stamped, template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": ifSample}, expected: c.expected}
			fsys := f.fs()
			res := approve(t, fsys, "edge-1")
			if !res.Passed || !strings.Contains(res.StampKept, c.kept) || (c.kept == "") != (res.StampKept == "") {
				t.Fatalf("passed=%v stamp kept %q, want %q", res.Passed, res.StampKept, c.kept)
			}
			if got, want := paths(res.Files), []string{"expected/edge-1.json", "manifest.yaml"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("files = %v, want %v", got, want)
			}
			m, err := parser.ParseManifest(res.Files[1].Data)
			if err != nil {
				t.Fatal(err)
			}
			if m.Provenance.GottpVersion != c.version || m.Provenance.Accepted != approveAccepted {
				t.Errorf("provenance = %+v, want gottp_version %s, accepted %s", m.Provenance, c.version, approveAccepted)
			}
			// With edge-1's output already approved and the stamp kept,
			// approving it again writes nothing.
			apply(fsys, res.Files)
			if again := approve(t, fsys, "edge-1"); c.kept != "" && len(again.Files) != 0 {
				t.Errorf("approving again rewrote %v", paths(again.Files))
			}
		})
	}

	// An unstamped parser stays unstamped.
	f := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": ifSample}}
	res := approve(t, f.fs(), "edge-1")
	if !strings.Contains(res.StampKept, "stays unstamped") {
		t.Errorf("stamp kept %q", res.StampKept)
	}
	if m, err := parser.ParseManifest(res.Files[1].Data); err != nil || m.Provenance.GottpVersion != "" {
		t.Errorf("an unstamped parser got stamped: %v %+v", err, m)
	}
}

func TestApproveUnknownSample(t *testing.T) {
	p := fixture{template: ifTemplate, samples: map[string]string{"edge-1": ifSample}}.load(t)
	_, err := p.Approve(&parser.ApproveOptions{Sample: "edge-9", GottpVersion: "v0.5.0", Accepted: approveAt})
	if !errors.Is(err, parser.ErrNoSuchSample) {
		t.Fatalf("want ErrNoSuchSample, got %v", err)
	}
	for _, opts := range []*parser.ApproveOptions{nil, {Accepted: approveAt}, {GottpVersion: "v0.5.0"}} {
		if _, err := p.Approve(opts); err == nil {
			t.Errorf("want an error without a version and time: %+v", opts)
		}
	}
}

// Approve returns each sample's diff against its approved output: new,
// changed (with the differences by JSON Pointer) or unchanged (not
// written), then the stamped manifest.
func TestApproveReturnsTheDiff(t *testing.T) {
	stale := strings.Replace(ifApproved, "198.51.100.2", "198.51.100.3", 1)
	f := fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"a-new": ifSample, "b-changed": ifSample, "c-same": ifSample, "d-reformatted": ifSample},
		expected: map[string]string{"b-changed": stale, "c-same": ifApproved, "d-reformatted": ifOutput}}
	fsys := f.fs()
	res := approve(t, fsys, "")
	if !res.Passed {
		t.Fatalf("want the gates to pass: %+v", res)
	}
	if res.GottpVersion != "v0.5.0" || res.Accepted != approveAccepted {
		t.Errorf("stamp = %q %q", res.GottpVersion, res.Accepted)
	}
	byPath := map[string]parser.Change{}
	var order []string
	for _, c := range res.Changes {
		byPath[c.Path] = c
		order = append(order, c.Path)
	}
	if want := []string{"expected/a-new.json", "expected/b-changed.json", "expected/c-same.json", "expected/d-reformatted.json", "manifest.yaml"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("changes = %v, want %v", order, want)
	}
	if c := byPath["expected/a-new.json"]; c.Status != parser.ChangeNew || c.Previous != "" || c.Data != ifApproved || c.Sample != "a-new" {
		t.Errorf("new: %+v", c)
	}
	c := byPath["expected/b-changed.json"]
	if c.Status != parser.ChangeChanged || c.Previous != stale || c.Data != ifApproved {
		t.Errorf("changed: %+v", c)
	}
	if len(c.Differences) != 1 || c.Differences[0].Path != "/0/interface/1/ip" || string(c.Differences[0].Expected) != `"198.51.100.3"` || string(c.Differences[0].Actual) != `"198.51.100.2"` {
		t.Errorf("differences: %+v", c.Differences)
	}
	if c := byPath["expected/c-same.json"]; c.Status != parser.ChangeUnchanged {
		t.Errorf("unchanged: %+v", c)
	}
	if c := byPath["expected/d-reformatted.json"]; c.Status != parser.ChangeChanged || len(c.Differences) != 0 {
		t.Errorf("reformatted: same value, other bytes: %+v", c)
	}
	m := byPath["manifest.yaml"]
	if m.Status != parser.ChangeChanged || m.Previous != string(fsys["manifest.yaml"].Data) {
		t.Errorf("manifest: %+v", m)
	}
	if got, want := paths(res.Files), []string{"expected/a-new.json", "expected/b-changed.json", "expected/d-reformatted.json", "manifest.yaml"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	man, err := parser.ParseManifest([]byte(m.Data))
	if err != nil {
		t.Fatal(err)
	}
	if man.Provenance.GottpVersion != "v0.5.0" || man.Provenance.Accepted != approveAccepted {
		t.Errorf("stamped provenance = %+v", man.Provenance)
	}
}

// Approving and then testing passes with no difference, whole floats,
// non-ASCII text, HTML characters and an expect_empty sample included;
// approving the same thing again writes nothing.
func TestApproveThenCheckPasses(t *testing.T) {
	tmpl := `<group name="ports*">
port {{ name | re("\\S+") }} load {{ load | re("\\S+") | to_float }} site {{ site | re("\\S+") }}
</group>
<group void="">
No ports {{ _start_ }}
</group>
`
	f := fixture{template: tmpl, samples: map[string]string{
		"edge-1": "port Gi0/0 load 3 site Zürich\nport Gi0/1 load 0.25 site <a&b>\nport Gi0/2 load 1e20 site 東京😀\n",
		"empty":  "No ports\n",
	}, expectEmpty: []string{"empty"}}
	fsys := f.fs()
	res := approve(t, fsys, "")
	if !res.Passed {
		t.Fatalf("want the gates to pass: %+v", res)
	}
	want := `[
    {
        "ports": [
            {
                "load": 3.0,
                "name": "Gi0/0",
                "site": "Z\u00fcrich"
            },
            {
                "load": 0.25,
                "name": "Gi0/1",
                "site": "<a&b>"
            },
            {
                "load": 1e+20,
                "name": "Gi0/2",
                "site": "\u6771\u4eac\ud83d\ude00"
            }
        ]
    }
]
`
	got := map[string]string{}
	for _, f := range res.Files {
		got[f.Path] = string(f.Data)
	}
	if got["expected/edge-1.json"] != want {
		t.Errorf("approved output:\n%s\nwant (as Python TTP's json formatter writes it):\n%s", got["expected/edge-1.json"], want)
	}
	if got["expected/empty.json"] != "[\n    {}\n]\n" {
		t.Errorf("expect_empty approved output: %q", got["expected/empty.json"])
	}
	apply(fsys, res.Files)
	p, err := parser.Load(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Passed {
		b, _ := json.MarshalIndent(c.Samples, "", "  ")
		t.Fatalf("approve then check must pass, got %s", b)
	}

	again := approve(t, fsys, "")
	if len(again.Files) != 0 {
		t.Errorf("approving the same outputs with the same gottp version writes nothing, got %v", paths(again.Files))
	}
	for _, c := range again.Changes {
		if c.Status != parser.ChangeUnchanged {
			t.Errorf("want every output unchanged: %+v", c)
		}
	}
}

// The same parser and options always give the same bytes.
func TestApproveIsDeterministic(t *testing.T) {
	f := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample, "edge-2": ifSample}}
	a, b := approve(t, f.fs(), ""), approve(t, f.fs(), "")
	if !reflect.DeepEqual(a.Files, b.Files) {
		t.Fatalf("two approvals differ:\n%v\n%v", a.Files, b.Files)
	}
}

// Approve changes only the stamp and the sample's approved_with: generator, human_edited, the allowlist
// version and the rest of provenance stay as they were.
func TestApproveKeepsProvenance(t *testing.T) {
	f := fixture{provenance: modelEdited + "  created: 2026-11-30T08:00:00Z\n", template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}
	fsys := f.fs()
	before, _ := parser.ParseManifest(fsys["manifest.yaml"].Data)
	res := approve(t, fsys, "")
	after, err := parser.ParseManifest(res.Files[len(res.Files)-1].Data)
	if err != nil {
		t.Fatal(err)
	}
	want := *before
	want.Provenance.GottpVersion, want.Provenance.Accepted = "v0.5.0", approveAccepted
	// The approved sample records what made its approved output (#624).
	meta := want.Samples["edge-1"]
	meta.ApprovedWith = &parser.SampleRecord{TemplateDigest: parser.TemplateDigest([]byte(ifTemplate)), SchemaDigest: parser.TemplateDigest([]byte(ifSchema)), GottpVersion: "v0.5.0"}
	want.Samples = map[string]parser.SampleMeta{"edge-1": meta}
	if !reflect.DeepEqual(&want, after) {
		t.Errorf("manifest after approve = %+v\nwant %+v", after, &want)
	}
}

func TestStampManifestKeepsCommentsAndOrder(t *testing.T) {
	in := `# A parser for an invented platform.
format_version: 1
platform: Example OS # as platform.yaml says
software_version: "15.2"
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: model
  model_id: example-model
  # created by the generator
  created: 2026-11-30T08:00:00Z
  accepted: 2026-11-30T09:00:00Z # first approval
  allowlist_version: 2
samples:
  edge-1:
    software_version: "15.2"
    version_source: asserted
sensitive:
  interface.description: description
`
	got, err := parser.StampManifest([]byte(in), "v0.5.0", approveAccepted)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(in,
		"  model_id: example-model\n", "  model_id: example-model\n  gottp_version: v0.5.0\n", 1),
		"accepted: 2026-11-30T09:00:00Z", "accepted: "+approveAccepted, 1)
	if string(got) != want {
		t.Errorf("stamped manifest:\n%s\nwant:\n%s", got, want)
	}

	// Re-stamping replaces the value in place and leaves accepted alone.
	again, err := parser.StampManifest(got, "v0.6.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(want, "gottp_version: v0.5.0", "gottp_version: v0.6.0", 1); string(again) != want {
		t.Errorf("re-stamped manifest:\n%s\nwant:\n%s", again, want)
	}

	// A version YAML would read as a number is quoted.
	num, err := parser.StampManifest([]byte(in), "1.5", "")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := parser.ParseManifest(num); err != nil || m.Provenance.GottpVersion != "1.5" {
		t.Errorf("numeric version: %v %+v\n%s", err, m, num)
	}

	// accepted alone leaves the version as it is.
	acc, err := parser.StampManifest(got, "", "2026-12-03T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(want, approveAccepted, "2026-12-03T00:00:00Z", 1); string(acc) != want {
		t.Errorf("accepted alone:\n%s\nwant:\n%s", acc, want)
	}

	// A replaced value keeps its quoting style.
	quoted := strings.Replace(strings.Replace(in,
		"  model_id: example-model\n", "  model_id: example-model\n  gottp_version: 'v0.4.0'\n", 1),
		"accepted: 2026-11-30T09:00:00Z", `accepted: "2026-11-30T09:00:00Z"`, 1)
	q, err := parser.StampManifest([]byte(quoted), "v0.5.0", approveAccepted)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(strings.Replace(quoted, "'v0.4.0'", "'v0.5.0'", 1), `"2026-11-30T09:00:00Z"`, `"`+approveAccepted+`"`, 1); string(q) != want {
		t.Errorf("quoting style:\n%s\nwant:\n%s", q, want)
	}

	for name, bad := range map[string]struct{ data, version string }{
		"nothing to stamp": {in, ""},
		"not manifest":     {"format_version: 1\n", "v0.5.0"},
	} {
		if _, err := parser.StampManifest([]byte(bad.data), bad.version, ""); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
