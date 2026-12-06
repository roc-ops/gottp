package bridge_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/library"
)

// #662: Load describes the library by command: templates and revisions
// with the software versions that use them, samples by version with their
// metadata, and the version lists.
func TestLoadByCommand(t *testing.T) {
	r := bridge.Load(sharedFiles(t))
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	var res struct {
		Commands     []library.CommandInfo     `json:"commands"`
		VersionLists []library.VersionListInfo `json:"version_lists"`
		Parsers      []bridge.ParserEntry      `json:"parsers"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Commands) != 1 || len(res.Commands[0].Templates) != 2 || strings.Join(res.Commands[0].Templates[0].Users, " ") != "example-os/1-0/show-arp example-os/1-1/show-arp" {
		t.Fatalf("commands = %+v", res.Commands)
	}
	if len(res.VersionLists) != 3 || res.VersionLists[2].Commands["show-arp"].Template != 2 {
		t.Errorf("version lists = %+v", res.VersionLists)
	}
	if res.Parsers[0].Samples[0].Hardware != "EX-9000-48" {
		t.Errorf("a parser's sample has no hardware: %+v", res.Parsers[0].Samples[0])
	}
}

// #662: approve by template, through the editor's bridge: a dry run shows
// the versions approved; a development build refuses the write.
func TestApproveTemplateThroughTheBridge(t *testing.T) {
	f := sharedFiles(t)
	opts := bridge.ApproveTemplateOptions{Template: "example-os/commands/show-arp/templates/1", Accepted: testAt, DryRun: true}
	w, r := bridge.ApproveTemplate(f, opts)
	if r.Error != "" || len(w) != 0 {
		t.Fatalf("dry run: %v %q", w, r.Error)
	}
	var res library.ApproveTemplateResult
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if !res.Passed || len(res.Parsers) != 2 {
		t.Errorf("dry run = %+v", res)
	}
	opts.DryRun = false
	if _, r := bridge.ApproveTemplate(f, opts); !strings.Contains(r.Error, "development build") {
		t.Errorf("a development build approved: %q", r.Error)
	}
	withVersion(t, "v9.9.9")
	w, r = bridge.ApproveTemplate(f, opts)
	if r.Error != "" || len(w) == 0 {
		t.Fatalf("approve: %v %q", w, r.Error)
	}
	for _, x := range w {
		if strings.Count(x.Path, "/") > 0 && !strings.HasPrefix(x.Path, "example-os/commands/show-arp/") {
			t.Errorf("approve by template wrote %s, outside the command", x.Path)
		}
	}
	if _, r := bridge.ApproveTemplate(f, bridge.ApproveTemplateOptions{Template: "example-os/1-0/show-arp"}); r.Error == "" {
		t.Error("a parser id taken as a template")
	}
}

// #662: a sample's hardware is set in the view's manifest, which Writeback
// writes to command.yaml, and nothing else changes.
func TestSampleHardwareWritesCommandYAML(t *testing.T) {
	f := sharedFiles(t)
	w, r := bridge.SampleHardware(f, bridge.SampleHardwareOptions{Parser: "example-os/1-1/show-arp", Sample: "lab-1", Hardware: "EX-9100-24"})
	if r.Error != "" || len(w) != 1 || w[0].Path != "example-os/1-1/show-arp/manifest.yaml" {
		t.Fatalf("%v %q", w, r.Error)
	}
	real, r := bridge.Writeback(f, bridge.Files{w[0].Path: w[0].Data}, bridge.WritebackOptions{})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if len(real) != 1 || real[0].Path != "example-os/commands/show-arp/command.yaml" {
		t.Fatalf("written: %v", real)
	}
	g := withFiles(f, real)
	lib, err := library.Load(g.FS())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range lib.Commands()[0].Versions {
		want := "EX-9000-48"
		if v.Folder == "1-1" {
			want = "EX-9100-24"
		}
		if got := v.Samples[0].Hardware; got != want {
			t.Errorf("%s hardware = %q, want %q", v.Folder, got, want)
		}
	}
	// Information only: the library's checks are what they were.
	before, _ := library.Test(f.FS(), &library.TestOptions{})
	after, _ := library.Test(g.FS(), &library.TestOptions{})
	if before.Summary != after.Summary {
		t.Errorf("checks changed: %+v → %+v", before.Summary, after.Summary)
	}
	for _, bad := range []bridge.SampleHardwareOptions{
		{Parser: "example-os/1-1/show-arp", Sample: "nope", Hardware: "X"},
		{Parser: "example-os/1-1/show-arp", Sample: "lab-1", Hardware: "X\x07"},
		{Parser: "example-os/9-9/show-arp", Sample: "lab-1", Hardware: "X"},
	} {
		if _, r := bridge.SampleHardware(f, bad); r.Error == "" {
			t.Errorf("%+v: no error", bad)
		}
	}
}

// #662: the bundle export, with the opt-in record: a zip of the bundle and
// the schema.yaml records as files to write; without the opt-in, none.
func TestExportBundleWithRecord(t *testing.T) {
	f := sharedFiles(t)
	opts := bridge.BundleExportOptions{Platforms: []string{"example-os"}, Now: "2026-12-06T12:00:00Z"}
	if _, _, r := bridge.ExportBundle(f, opts); !strings.Contains(r.Error, "development build") {
		t.Errorf("a development build exported: %q", r.Error)
	}
	// #657: revision 2 adds a mandatory leaf to revision 1, an
	// incompatible change that needs a person's confirmation.
	opts.DryRun = true
	w0, z0, r0 := bridge.ExportBundle(f, opts)
	if !strings.Contains(r0.Error, "an incompatible change no one has confirmed: example-os-show-arp@") || w0 != nil || z0 != nil {
		t.Fatalf("unconfirmed: %v %d %q", w0, len(z0), r0.Error)
	}
	var unconfirmed bridge.BundleExportResult
	if err := json.Unmarshal(r0.Result, &unconfirmed); err != nil {
		t.Fatal(err)
	}
	for _, l := range unconfirmed.Bundle.Unconfirmed() {
		opts.ConfirmIncompatible = append(opts.ConfirmIncompatible, l.Module+"@"+l.Date)
	}
	if w, z, r := bridge.ExportBundle(f, opts); r.Error != "" || w != nil || z != nil {
		t.Errorf("dry run: %v %d %q", w, len(z), r.Error)
	}
	withVersion(t, "v9.9.9")
	opts.DryRun = false
	w, z, r := bridge.ExportBundle(f, opts)
	if r.Error != "" || len(w) != 0 || len(z) == 0 {
		t.Fatalf("no record: %v %d %q", w, len(z), r.Error)
	}
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range zr.File {
		names = append(names, e.Name)
	}
	if !strings.Contains(strings.Join(names, " "), "example-os/bundle.yaml") {
		t.Errorf("zip = %v", names)
	}
	opts.Record = true
	w, _, r = bridge.ExportBundle(f, opts)
	if r.Error != "" || len(w) != 1 || w[0].Path != "example-os/commands/show-arp/schema.yaml" {
		t.Fatalf("record: %v %q", w, r.Error)
	}
	var res bridge.BundleExportResult
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Bundle.Publications) != 2 || strings.Join(res.Recorded, " ") != "example-os/commands/show-arp/schema.yaml" {
		t.Errorf("result = %+v", res)
	}
	// Recorded, the export reuses the dates and has nothing new to record.
	g := withFiles(f, w)
	if w, _, r := bridge.ExportBundle(g, bridge.BundleExportOptions{Platforms: []string{"example-os"}, Now: "2026-12-20T12:00:00Z", Record: true}); r.Error != "" || len(w) != 0 {
		t.Errorf("again: %v %q", w, r.Error)
	}
	// A recorded revision changed: the engine's refusal, nothing exported.
	g["example-os/commands/show-arp/schema/1.yang"] = append(g["example-os/commands/show-arp/schema/1.yang"], '\n')
	if w, z, r := bridge.ExportBundle(g, bridge.BundleExportOptions{Platforms: []string{"example-os"}, Record: true}); r.Error == "" || w != nil || z != nil {
		t.Errorf("changed after record: %v %d %q", w, len(z), r.Error)
	}
}

// #662: sample add through the bridge records hardware, takes --based-on,
// and reports the base and the new version's tests.
func TestAddSampleBasedOnAndHardware(t *testing.T) {
	f := sharedFiles(t)
	text := "192.0.2.20 00:00:5e:00:53:04 Gi0/4\n"
	w, r := bridge.AddSample(f, bridge.AddSampleOptions{Parser: "example-os/1-0/show-arp", Name: "lab-2", Text: text, SoftwareVersion: "1.5", VersionSource: "asserted", Hardware: "EX-9000-24"})
	res := addSampleResult(t, r)
	if res.BasedOn != "1.1" || len(res.Tests) == 0 {
		t.Errorf("nearest: based_on %q, tests %v", res.BasedOn, res.Tests)
	}
	lib, err := library.Load(withFiles(f, w).FS())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range lib.Commands()[0].Versions {
		if v.Folder == "1-5" {
			found = len(v.Samples) == 1 && v.Samples[0].Hardware == "EX-9000-24" && v.Template == 1
		}
	}
	if !found {
		t.Errorf("1.5 = %+v", lib.Commands()[0].Versions)
	}
	_, r = bridge.AddSample(f, bridge.AddSampleOptions{Parser: "example-os/1-0/show-arp", Name: "lab-2", Text: text, SoftwareVersion: "1.5", VersionSource: "asserted", BasedOn: "2.0"})
	if res := addSampleResult(t, r); res.BasedOn != "2.0" {
		t.Errorf("--based-on 2.0: %q", res.BasedOn)
	}
}
