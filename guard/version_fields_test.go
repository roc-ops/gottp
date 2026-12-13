package guard_test

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// #862: a software version is exempt from the address rules (IPv4, IPv6)
// only where the library's own files hold it as a version, found by key
// and place in the layout (ADR 0005): a parser manifest's software_version
// and each sample's, a command.yaml sample's software_version, and a
// version list's software_version and based_on. Everything else in those
// files, and the same files outside the layout, are scanned as before;
// the other rules (MAC, email, host name) still apply to a version.
func TestVersionFieldsSkipAddresses(t *testing.T) {
	const platform = "example-os/platform.yaml"
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string // summary of the findings
	}{
		{
			name: "version list",
			files: map[string]string{
				"example-os/versions/9-12-4-37.yaml": "based_on: 9.12.4.36\ncommands:\n  show-arp:\n    template: 1\nsoftware_version: 9.12.4.37\n",
			},
		},
		{
			name: "version list, quoted",
			files: map[string]string{
				"example-os/versions/9-12-4-37.yaml": "commands:\n  show-arp:\n    template: 1\nsoftware_version: \"9.12.4.37\"\n",
			},
		},
		{
			name: "version list, an address in a comment, another key and the version's line",
			files: map[string]string{
				"example-os/versions/9-12-4-37.yaml": "# from 10.1.2.3\ncommands:\n  show-arp:\n    template: 1\nnotes: 9.12.4.37\nsoftware_version: 9.12.4.37 # 10.1.2.4\n",
			},
			want: []string{
				"example-os/versions/9-12-4-37.yaml:1:8 ipv4 pattern",
				"example-os/versions/9-12-4-37.yaml:5:8 ipv4 pattern",
				"example-os/versions/9-12-4-37.yaml:6:31 ipv4 pattern",
			},
		},
		{
			// The whole value is the version: every address in it, as the
			// 9.12.4.37 of v9.12.4.37, is the version's.
			name: "version list, addresses within the version",
			files: map[string]string{
				"example-os/versions/x.yaml": "based_on: R9.12.4.36\nsoftware_version: v9.12.4.37-x\n",
			},
		},
		{
			name: "version list, a version nested under another key",
			files: map[string]string{
				"example-os/versions/x.yaml": "commands:\n  software_version: 9.12.4.37\n",
			},
			want: []string{"example-os/versions/x.yaml:2:21 ipv4 pattern"},
		},
		{
			name: "version list, a MAC version",
			files: map[string]string{
				"example-os/versions/x.yaml": "software_version: 02:00:5e:00:53:01\n",
			},
			want: []string{"example-os/versions/x.yaml:1:19 mac pattern"},
		},
		{
			name: "version list, a block scalar",
			files: map[string]string{
				"example-os/versions/x.yaml": "software_version: |\n  9.12.4.37\n",
			},
			want: []string{"example-os/versions/x.yaml:2:3 ipv4 pattern"},
		},
		{
			name: "manifest",
			files: map[string]string{
				"example-os/9-12-4-37/show-arp/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 9.12.4.37\ncommand: show arp\ncommand_stem: show-arp\nsamples:\n  edge-9:\n    software_version: \"9.12.4.37\"\n    version_source: asserted\n",
				"example-os/9-12-4-37/show-arp/template.ttp":  "{{ ip }}\n",
			},
		},
		{
			name: "manifest, an address in another key, a comment and a sample",
			files: map[string]string{
				"example-os/9-12-4-37/show-arp/manifest.yaml":      "format_version: 1\nplatform: Example OS\nsoftware_version: 9.12.4.37\ncommand: show arp 10.1.2.3\ncommand_stem: show-arp\n# 9.12.4.37\nsamples:\n  edge-9:\n    software_version: 9.12.4.37\n    version_source: 9.12.4.37\n",
				"example-os/9-12-4-37/show-arp/template.ttp":       "{{ ip }}\n",
				"example-os/9-12-4-37/show-arp/samples/edge-9.txt": "Version 9.12.4.37\n",
			},
			want: []string{
				"example-os/9-12-4-37/show-arp/manifest.yaml:4:19 ipv4 pattern",
				"example-os/9-12-4-37/show-arp/manifest.yaml:6:3 ipv4 pattern",
				"example-os/9-12-4-37/show-arp/manifest.yaml:10:21 ipv4 pattern",
				"example-os/9-12-4-37/show-arp/samples/edge-9.txt:1:9 ipv4 pattern",
			},
		},
		{
			name: "manifest, a MAC version",
			files: map[string]string{
				"example-os/x/show-arp/manifest.yaml": "software_version: 02:00:5e:00:53:01\n",
			},
			want: []string{"example-os/x/show-arp/manifest.yaml:1:19 mac pattern"},
		},
		{
			name: "command.yaml",
			files: map[string]string{
				"example-os/commands/show-arp/command.yaml": "command: show arp\ncommand_stem: show-arp\nsamples:\n  9-12-4-37:\n    edge-9:\n      software_version: 9.12.4.37\n      version_source: asserted\n",
			},
		},
		{
			name: "command.yaml, an address in another key",
			files: map[string]string{
				"example-os/commands/show-arp/command.yaml": "command: show arp 10.1.2.3\ncommand_stem: show-arp\nsamples:\n  9-12-4-37:\n    edge-9:\n      software_version: 9.12.4.37\n      hardware: 9.12.4.37\n",
			},
			want: []string{
				"example-os/commands/show-arp/command.yaml:1:19 ipv4 pattern",
				"example-os/commands/show-arp/command.yaml:7:17 ipv4 pattern",
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fstest.MapFS{platform: {Data: []byte("platform: Example OS\n")}}
			for p, d := range c.files {
				f[p] = &fstest.MapFile{Data: []byte(d)}
			}
			if got := summary(scan(t, f)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// #862: the same files outside a library's layout get no exemption: no
// platform.yaml, the wrong depth, a dot folder, another file name.
func TestVersionFieldsOutsideTheLayout(t *testing.T) {
	const version = "software_version: 9.12.4.37\n"
	for _, c := range []struct {
		name  string
		files map[string]string
	}{
		{"version list with no platform.yaml", map[string]string{"example-os/versions/x.yaml": version}},
		{"version list one folder down", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/versions/old/x.yaml": version}},
		{"version list in a library folder", map[string]string{"lib/example-os/platform.yaml": "platform: Example OS\n", "lib/example-os/versions/x.yaml": version}},
		{"version list in a dot folder", map[string]string{".example-os/platform.yaml": "platform: Example OS\n", ".example-os/versions/x.yaml": version}},
		{"version list as .yml", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/versions/x.yml": version}},
		{"platform.yaml", map[string]string{"example-os/platform.yaml": "platform: Example OS\n" + version}},
		{"standalone parser", map[string]string{"manifest.yaml": version, "template.ttp": "{{ ip }}\n"}},
		{"manifest with no platform.yaml", map[string]string{"example-os/x/show-arp/manifest.yaml": version}},
		{"manifest one folder up", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/show-arp/manifest.yaml": version}},
		{"manifest one folder down", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/x/y/show-arp/manifest.yaml": version}},
		{"manifest in a dot folder", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/.x/show-arp/manifest.yaml": version}},
		{"command.yaml outside commands", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/other/show-arp/command.yaml": "samples:\n  x:\n    edge-9:\n      " + version}},
		{"command.yaml with no platform.yaml", map[string]string{"example-os/commands/show-arp/command.yaml": "samples:\n  x:\n    edge-9:\n      " + version}},
		{"a sample's file", map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "example-os/x/show-arp/manifest.yaml": "software_version: x\n", "example-os/x/show-arp/samples/edge-9.txt": version}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fstest.MapFS{}
			for p, d := range c.files {
				f[p] = &fstest.MapFile{Data: []byte(d)}
			}
			if got := kindsIn(scan(t, f)); !reflect.DeepEqual(got, []string{guard.KindIPv4}) {
				t.Errorf("got %q, want the version flagged", got)
			}
		})
	}
}

// #862: an outgoing file's producer names where it put the software
// version (VersionFields) and the paths named by its version folder
// (VersionNames); only those, with the version exactly there, skip the
// address rules.
func TestCheckFilesVersionFields(t *testing.T) {
	lib := fstest.MapFS{"library.yaml": {Data: []byte("format_version: 1\n")}}
	const desc = "The modules of Example OS, software version "
	json := []byte(`{"set": {"description": ["` + desc + `9.12.4.37: one each."], "name": "x", "other": "9.12.4.37"}}` + "\n")
	yml := []byte("versions:\n- dir: 9-12-4-37\n  software_version: 9.12.4.37 # 10.1.2.3\n- dir: x\n  software_version: 9.12.4.37\n")
	for _, c := range []struct {
		name string
		out  guard.Outgoing
		want []string
	}{
		{"json, nothing named", guard.Outgoing{Path: "p/versions/9-12-4-37.json", Data: json}, []string{
			"p/versions/9-*******.json:0:0 ipv4 pattern",
			"p/versions/9-*******.json:1:26 ipv4 pattern /set/description/0",
			"p/versions/9-*******.json:1:117 ipv4 pattern /set/other",
		}},
		{"json, named", guard.Outgoing{Path: "p/versions/9-12-4-37.json", Data: json, VersionNames: []guard.VersionName{{Path: "p/versions/9-12-4-37.json", Version: "9.12.4.37"}},
			VersionFields: []guard.VersionField{{Pointer: "/set/description/0", Offset: len(desc), Value: "9.12.4.37"}}}, []string{
			"p/versions/9-12-4-37.json:1:117 ipv4 pattern /set/other",
		}},
		{"json, the wrong offset", guard.Outgoing{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "/set/description/0", Offset: 1, Value: "9.12.4.37"}}}, []string{
			"p/x.json:1:26 ipv4 pattern /set/description/0",
			"p/x.json:1:117 ipv4 pattern /set/other",
		}},
		{"json, another value", guard.Outgoing{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "/set/description/0", Offset: len(desc), Value: "9.12.4.3"}}}, []string{
			"p/x.json:1:26 ipv4 pattern /set/description/0",
			"p/x.json:1:117 ipv4 pattern /set/other",
		}},
		{"yaml, named", guard.Outgoing{Path: "p/bundle.yaml", Data: yml, VersionFields: []guard.VersionField{{Pointer: "/versions/0/software_version", Value: "9.12.4.37"}}}, []string{
			"p/bundle.yaml:3:33 ipv4 pattern",
			"p/bundle.yaml:5:21 ipv4 pattern",
		}},
		{"a folder", guard.Outgoing{Path: "p/templates/p/9-12-4-37/show-arp.ttp", Data: []byte("{{ ip }}\n"), VersionNames: []guard.VersionName{{Path: "p/templates/p/9-12-4-37", Version: "9.12.4.37"}}}, nil},
		// A name is tied to its version: the name must be the version's
		// cleaned form, and the version one token with one address.
		{"a folder, another version", guard.Outgoing{Path: "p/templates/p/10-1-2-6/show-arp.ttp", Data: []byte("{{ ip }}\n"), VersionNames: []guard.VersionName{{Path: "p/templates/p/10-1-2-6", Version: "9.1"}}}, []string{
			"p/templates/p/10******:0:0 ipv4 pattern",
		}},
		{"a folder, a version of two addresses", guard.Outgoing{Path: "p/templates/p/9-12-4-37-mgmt-10-1-2-3/show-arp.ttp", Data: []byte("{{ ip }}\n"), VersionNames: []guard.VersionName{{Path: "p/templates/p/9-12-4-37-mgmt-10-1-2-3", Version: "9.12.4.37 mgmt 10.1.2.3"}}}, []string{
			"p/templates/p/9-*******-mgmt-10******:0:0 ipv4 pattern",
			"p/templates/p/9-*******-mgmt-10******:0:0 ipv4 pattern",
		}},
		{"json, a version that isn't one token", guard.Outgoing{Path: "p/x.json", Data: []byte(`{"set": {"description": ["` + desc + `mgmt at 10.1.2.3: one each."]}}` + "\n"),
			VersionFields: []guard.VersionField{{Pointer: "/set/description/0", Offset: len(desc), Value: "mgmt at 10.1.2.3"}}}, []string{
			"p/x.json:1:26 ipv4 pattern /set/description/0",
		}},
		{"yaml, a version that isn't one token", guard.Outgoing{Path: "p/bundle.yaml", Data: []byte("versions:\n- software_version: http://10.1.2.3/x\n"),
			VersionFields: []guard.VersionField{{Pointer: "/versions/0/software_version", Value: "http://10.1.2.3/x"}}}, []string{
			"p/bundle.yaml:2:28 ipv4 pattern",
		}},
		{"a folder, not named", guard.Outgoing{Path: "p/templates/p/9-12-4-37/show-arp.ttp", Data: []byte("{{ ip }}\n")}, []string{
			"p/templates/p/9-*******:0:0 ipv4 pattern",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := guard.CheckFiles(lib, []guard.Outgoing{c.out})
			if len(c.want) == 0 && err != nil {
				t.Fatalf("CheckFiles: %v", err)
			}
			if got := summary(res); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	// A named path must be the file's or a folder above it, and a field
	// a pointer.
	for _, o := range []guard.Outgoing{
		{Path: "p/x.json", Data: json, VersionNames: []guard.VersionName{{Path: "q/x.json", Version: "x"}}},
		{Path: "p/x.json", Data: json, VersionNames: []guard.VersionName{{Path: "p/x", Version: "x"}}},
		{Path: "p/x.json", Data: json, VersionNames: []guard.VersionName{{Path: "p/x.json"}}},
		{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "set", Value: "9.12.4.37"}}},
		{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "/set/name"}}},
	} {
		if _, err := guard.CheckFiles(lib, []guard.Outgoing{o}); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
}

// #862 review: a version field skips the address rules only for a value
// that is one token holding one address, bounded by the token's ends, a
// letter, '-' or '_' (9.12.4.37, v9.12.4.37, R9.12.4.37, 9.12.4.37-x,
// fd00::1:2). Anything else under a version key is scanned as before, in
// every library file that holds a version.
func TestVersionFieldsOneToken(t *testing.T) {
	files := map[string]func(v string) (string, string){
		"version list": func(v string) (string, string) {
			return "example-os/versions/x.yaml", "software_version: " + v + "\nbased_on: " + v + "\n"
		},
		"manifest": func(v string) (string, string) {
			return "example-os/x/show-arp/manifest.yaml", "software_version: " + v + "\nsamples:\n  edge-9:\n    software_version: " + v + "\n"
		},
		"command.yaml": func(v string) (string, string) {
			return "example-os/commands/show-arp/command.yaml", "samples:\n  x:\n    edge-9:\n      software_version: " + v + "\n"
		},
	}
	pass := []string{"9.12.4.37", "v9.12.4.37", "R9.12.4.37", "9.12.4.37-x", "9.12.4.37_x", "fd00::1:2", "\"9.12.4.37\"", "'fd00::1:2'"}
	block := []string{
		"mgmt at 10.1.2.3",
		"\"router 10.1.2.3 fe80::1234:5678\"",
		"http://10.1.2.3/x",
		"a/10.1.2.3",
		"10.1.2.3:22",
		"10.1.2.3,10.1.2.4",
		"9.12.4.37-10.1.2.3",
		"\"9.12.4.37\\t10.1.2.3\"",
		"fd00::1:2/64",
		"(10.1.2.3)",
	}
	for name, file := range files {
		for _, v := range pass {
			p, d := file(v)
			f := fstest.MapFS{"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")}, p: {Data: []byte(d)}}
			if got := kindsIn(scan(t, f)); len(got) > 0 {
				t.Errorf("%s, %s: flagged %v", name, v, got)
			}
		}
		for _, v := range block {
			p, d := file(v)
			f := fstest.MapFS{"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")}, p: {Data: []byte(d)}}
			if got := kindsIn(scan(t, f)); len(got) == 0 {
				t.Errorf("%s, %s: not flagged", name, v)
			}
		}
	}
}

// #862 review: "*" in a version key's path is any mapping key, never a
// sequence's item, and a duplicate key's values each go through the
// one-token rule.
func TestVersionFieldsLayoutKeys(t *testing.T) {
	for _, c := range []struct{ name, file, data string }{
		{"manifest samples as a sequence", "example-os/x/show-arp/manifest.yaml", "samples:\n- software_version: 10.1.2.3\n"},
		{"command.yaml samples as a sequence", "example-os/commands/show-arp/command.yaml", "samples:\n  x:\n  - software_version: 10.1.2.3\n"},
		{"command.yaml samples as sequences", "example-os/commands/show-arp/command.yaml", "samples:\n- - software_version: 10.1.2.3\n"},
		{"a duplicate key", "example-os/versions/x.yaml", "software_version: 9.12.4.37\nsoftware_version: mgmt 10.1.2.3\n"},
		{"a duplicate key, first", "example-os/versions/x.yaml", "software_version: mgmt 10.1.2.3\nsoftware_version: 9.12.4.37\n"},
	} {
		f := fstest.MapFS{"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")}, c.file: {Data: []byte(c.data)}}
		if got := kindsIn(scan(t, f)); !reflect.DeepEqual(got, []string{guard.KindIPv4}) {
			t.Errorf("%s: got %v, want the address flagged", c.name, got)
		}
	}
}

// #862 review: a name made from a software version skips the address
// rules only when it is the cleaned form of the version its file or
// parser holds, and that version is one token with one address.
func TestVersionNamesTiedToTheVersion(t *testing.T) {
	const platform = "example-os/platform.yaml"
	manifest := func(v string) string {
		return "format_version: 1\nplatform: Example OS\nsoftware_version: " + v + "\ncommand: show arp\ncommand_stem: show-arp\n"
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string // the flagged paths, with their kinds
	}{
		{"list, its version", map[string]string{"example-os/versions/10-1-2-6.yaml": "software_version: 10.1.2.6\n"}, nil},
		{"list, its version dashed", map[string]string{"example-os/versions/10-1-2-6.yaml": "software_version: 10-1-2-6\n"}, nil},
		{"list, its version v", map[string]string{"example-os/versions/v9-12-4-37.yaml": "software_version: \"v9.12.4.37\"\n"}, nil},
		{"list, its version with no address", map[string]string{"example-os/versions/9-12-4-37.yaml": "software_version: 9_12_4_37\n"}, nil},
		{"list, its version with white space", map[string]string{"example-os/versions/9-12-4-37.yaml": "software_version: 9 12 4 37\n"}, []string{"example-os/versions/9-*******.yaml ipv4"}},
		{"list, its version a URL", map[string]string{"example-os/versions/http-10-1-2-3-x.yaml": "software_version: http://10.1.2.3/x\n"}, []string{"example-os/versions/http-10******-x.yaml ipv4", "example-os/versions/http-10******-x.yaml ipv4"}},
		{"list, another version", map[string]string{"example-os/versions/rtr-10-1-2-6.yaml": "software_version: \"9.1\"\n"}, []string{"example-os/versions/rtr-10******.yaml ipv4"}},
		{"list, no version", map[string]string{"example-os/versions/10-1-2-6.yaml": "commands: {}\n"}, []string{"example-os/versions/10******.yaml ipv4"}},
		{"list, a block version", map[string]string{"example-os/versions/10-1-2-6.yaml": "software_version: |\n  10.1.2.6\n"}, []string{"example-os/versions/10******.yaml ipv4", "example-os/versions/10******.yaml ipv4"}},
		{"list, not YAML", map[string]string{"example-os/versions/10-1-2-6.yaml": "software_version: [\n"}, []string{"example-os/versions/10******.yaml ipv4"}},
		{"list, a version of two addresses", map[string]string{"example-os/versions/9-12-4-37-mgmt-10-1-2-3.yaml": "software_version: 9.12.4.37 mgmt 10.1.2.3\n"}, []string{
			"example-os/versions/9-*******-mgmt-10******.yaml ipv4", "example-os/versions/9-*******-mgmt-10******.yaml ipv4",
			"example-os/versions/9-*******-mgmt-10******.yaml ipv4", "example-os/versions/9-*******-mgmt-10******.yaml ipv4",
		}},
		{"folder, its version", map[string]string{"example-os/10-1-2-6/show-arp/manifest.yaml": manifest("10.1.2.6")}, nil},
		{"folder, fd00::1:2", map[string]string{"example-os/fd00-1-2/show-arp/manifest.yaml": manifest("fd00::1:2")}, nil},
		{"folder, another version", map[string]string{"example-os/10-1-2-6/show-arp/manifest.yaml": manifest("\"9.1\"")}, []string{"example-os/10****** ipv4"}},
		{"folder, a version of two addresses", map[string]string{"example-os/9-12-4-37-mgmt-10-1-2-3/show-arp/manifest.yaml": manifest("9.12.4.37 mgmt 10.1.2.3")}, []string{
			"example-os/9-*******-mgmt-10****** ipv4", "example-os/9-*******-mgmt-10****** ipv4",
			"example-os/9-*******-mgmt-10******/show-arp/manifest.yaml ipv4", "example-os/9-*******-mgmt-10******/show-arp/manifest.yaml ipv4",
		}},
		{"folder, one parser of two with its version", map[string]string{
			"example-os/10-1-2-6/show-arp/manifest.yaml": manifest("\"9.1\""),
			"example-os/10-1-2-6/show-ver/manifest.yaml": manifest("10.1.2.6"),
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fstest.MapFS{platform: {Data: []byte("platform: Example OS\n")}}
			for p, d := range c.files {
				f[p] = &fstest.MapFile{Data: []byte(d)}
			}
			var got []string
			for _, x := range scan(t, f).Findings {
				got = append(got, x.File+" "+x.Kind)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// hiddenSecondAddress are versions that hold a second IPv4 address the
// pattern layer doesn't count on its own: one run of four numbers right
// after another (the dashed and dotted scans skip a group that follows a
// number), or after an address the guard never flags (a documentation
// address, a link-local, a mask). #862 round-2 review.
var hiddenSecondAddress = []string{
	"9-12-4-37-10-1-2-3",
	"10-1-2-3-10-1-2-4",
	"9-12-4-37-0-10-1-2-3",
	"9.12.4.37.10.1.2.3",
	"1.10.1.2.3",
	"10.1.2.3.4",
	"192.0.2.1-10.1.2.3",
	"fe80::1-10.1.2.3",
	"255.255.255.0-10.1.2.3",
	"9.12.4.37-2",
}

// unflaggedName are hiddenSecondAddress versions whose dashed name the
// pattern layer doesn't flag, before #862 too.
var unflaggedName = map[string]bool{"192.0.2.1-10.1.2.3": true, "255.255.255.0-10.1.2.3": true}

// oneAddressVersions are versions of one address that stay exempt.
var oneAddressVersions = []string{
	"9.12.4.37", "v9.12.4.37", "R9.12.4.37", "9.12.4.37-x", "fd00::1:2",
	"::ffff:10.1.2.3", "rtr-10.1.2.3", "R10.1.2.3", "fd12:3456:789a:1:0:0:0:5",
}

// #862 round-2 review: a version that hides a second IPv4 address is not
// a version token, so neither its fields nor the names made from it skip
// the address rules: the version list's name and the parser's version
// folder are flagged as on base.
func TestVersionHidingASecondAddress(t *testing.T) {
	files := func(v string) map[string]fstest.MapFS {
		c := parser.CleanName(v)
		return map[string]fstest.MapFS{
			"version list": {"example-os/versions/" + c + ".yaml": {Data: []byte("software_version: \"" + v + "\"\n")}},
			"version folder": {"example-os/" + c + "/show-arp/manifest.yaml": {Data: []byte(
				"format_version: 1\nplatform: Example OS\nsoftware_version: \"" + v + "\"\ncommand: show arp\ncommand_stem: show-arp\n")}},
		}
	}
	findings := func(f fstest.MapFS) (named, any bool) {
		f["example-os/platform.yaml"] = &fstest.MapFile{Data: []byte("platform: Example OS\n")}
		for _, x := range scan(t, f).Findings {
			if x.Kind == guard.KindIPv4 || x.Kind == guard.KindIPv6 {
				any = true
				named = named || x.Line == 0
			}
		}
		return named, any
	}
	for _, v := range hiddenSecondAddress {
		if guard.VersionToken(v) {
			t.Errorf("VersionToken(%q) = true", v)
		}
		if c := parser.CleanName(v); guard.VersionNameSkips(v, c) {
			t.Errorf("VersionNameSkips(%q, %q) = true", v, c)
		}
		for what, f := range files(v) {
			named, any := findings(f)
			if !any {
				t.Errorf("%s %q: not flagged", what, v)
			}
			// The pattern layer never flags the dashed names of these
			// two (as on base): the first group is an address it
			// ignores, and it skips the group after a number. Their
			// software_version field is flagged, so the file blocks.
			if !named && !unflaggedName[v] {
				t.Errorf("%s %q: the name was not flagged", what, v)
			}
		}
	}
	for _, v := range append(oneAddressVersions, "9_12_4_37") {
		if v != "9_12_4_37" && !guard.VersionToken(v) {
			t.Errorf("VersionToken(%q) = false", v)
		}
		for what, f := range files(v) {
			if _, any := findings(f); any {
				t.Errorf("%s %q: flagged", what, v)
			}
		}
	}
}
