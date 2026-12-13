package guard_test

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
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
		{"json, named", guard.Outgoing{Path: "p/versions/9-12-4-37.json", Data: json, VersionNames: []string{"p/versions/9-12-4-37.json"},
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
		{"a folder", guard.Outgoing{Path: "p/templates/p/9-12-4-37/show-arp.ttp", Data: []byte("{{ ip }}\n"), VersionNames: []string{"p/templates/p/9-12-4-37"}}, nil},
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
		{Path: "p/x.json", Data: json, VersionNames: []string{"q/x.json"}},
		{Path: "p/x.json", Data: json, VersionNames: []string{"p/x"}},
		{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "set", Value: "9.12.4.37"}}},
		{Path: "p/x.json", Data: json, VersionFields: []guard.VersionField{{Pointer: "/set/name"}}},
	} {
		if _, err := guard.CheckFiles(lib, []guard.Outgoing{o}); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
}
