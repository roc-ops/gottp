package cli_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/library"
)

// sample add and parser new refuse the dashed forms of an address and a
// host name, which the names cleanup rule makes of the dotted ones (#487),
// masked; an ordinary dashed name passes.
func TestNameChecksRefuseDashedForms(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	for _, c := range []struct{ name, kind string }{
		{"10-1-2-3", "ipv4"},
		{"rtr1-corp-lab-zz", "hostname"},
	} {
		before := treeSnapshot(t, root)
		r := run(t, root, "sample", "add", "--name", c.name, sIfaces, f)
		if r.code != 2 || !strings.Contains(r.stderr, "the sample name looks like "+map[bool]string{true: "an ", false: "a "}[c.kind == "ipv4"]+c.kind) || strings.Contains(r.stderr, c.name) {
			t.Errorf("--name %s: %+v", c.name, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("--name %s: a refusal wrote", c.name)
		}
	}
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route 10-1-2-3", "--template", sampleFile(t, "t.ttp", sTemplate)); r.code != 2 || !strings.Contains(r.stderr, "--command looks like an ipv4") {
		t.Errorf("parser new: %+v", r)
	}
	if r := run(t, root, "sample", "add", "--name", "show-ip-int-br-after-reload", sIfaces, f); r.code != 0 {
		t.Errorf("an ordinary name: %+v", r)
	}
}

// The name checks look at a name's cleaned form too: a name with spaces
// (or other separators) becomes a dashed address or host name only once
// it is cleaned into a folder or file name. The software version keeps
// the version folder's exemption (#487): its address rule is skipped, so
// a four-part version passes, but a host name doesn't.
func TestNameChecksRefuseSpacedForms(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := sampleFile(t, "t.ttp", miTemplate)
	v1 := sampleFile(t, "t1.ttp", sTemplate)
	capture := sampleFile(t, "a.txt", "192.0.2.10 0000.5e00.5301\n")
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")
	multi := func(name string) []string {
		return []string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", name, "--input", "arp=show arp", "--input", "version=show version", "--template", tmpl}
	}
	single := func(platform, version, command string) []string {
		return []string{"parser", "new", "--platform", platform, "--version", version, "--command", command, "--template", v1}
	}
	set := []string{"--input", "interfaces=" + sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n"), "--input", "version=" + ver}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"v2 --name host":       {multi("rtr1 corp lab zz"), "--name looks like a hostname"},
		"v2 --name address":    {multi("10 1 2 3"), "--name looks like an ipv4"},
		"v1 --command host":    {single("Example OS", "1.2(3)A", "show rtr1 corp lab zz"), "--command looks like a hostname"},
		"v1 --command address": {single("Example OS", "1.2(3)A", "show ip route 10 1 2 3"), "--command looks like an ipv4"},
		"--platform host":      {single("rtr1 corp lab zz", "1.2(3)A", "show arp"), "--platform looks like a hostname"},
		"--platform address":   {single("OS 10 1 2 3", "1.2(3)A", "show arp"), "--platform looks like an ipv4"},
		"--version host":       {single("Example OS", "rtr1 corp lab zz", "show arp"), "--version looks like a hostname"},
		"parser new --sample":  {append(multi("arp join"), "--sample", "rtr1_corp_lab_zz", "--sample-input", "arp="+capture, "--sample-input", "version="+ver), "the sample name looks like a hostname"},
		"sample add --name":    {append([]string{"sample", "add", miParser, "--name", "rtr1_corp_lab_zz"}, set...), "the sample name looks like a hostname"},
		"sample add v1 --name": {[]string{"sample", "add", miSingle, ver, "--name", "10_1_2_3"}, "the sample name looks like an ipv4"},
	} {
		before := treeSnapshot(t, root)
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stderr, "rtr1") || strings.Contains(r.stderr, "10 1 2 3") {
			t.Errorf("%s: want exit 2 with %q, masked: %+v", name, c.want, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("%s: a refusal wrote", name)
		}
	}
	// The version folder's exemption, where the guard keeps it: the
	// version is one token (#862 review), so 9_12_4_37 passes and
	// "9 12 4 37", whose folder the guard would flag, doesn't.
	if r := run(t, root, single("Example OS", "9_12_4_37", "show arp")...); r.code != 0 {
		t.Errorf("--version 9_12_4_37: %+v", r)
	}
	if r := run(t, root, single("Example OS", "9 12 4 37", "show arp")...); r.code != 2 || !strings.Contains(r.stderr, "--version looks like an ipv4") {
		t.Errorf("--version 9 12 4 37: %+v", r)
	}
}

// #512: the name checks refuse a dashed IPv6 address too, full or
// "::"-compressed ("--"), as given or once cleaned, masked; a software
// version keeps the version folder's exemption from the address rule.
func TestNameChecksRefuseDashedIPv6(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	for _, name := range []string{"fd12-3456--1", "nbr-fd12-3456-789a-1-0-0-0-5"} {
		before := treeSnapshot(t, root)
		r := run(t, root, "sample", "add", "--name", name, sIfaces, f)
		if r.code != 2 || !strings.Contains(r.stderr, "the sample name looks like an ipv6") || strings.Contains(r.stderr, "fd12-3456") {
			t.Errorf("--name %s: %+v", name, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("--name %s: a refusal wrote", name)
		}
	}
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ipv6 neighbor fd12 3456 789a 1 0 0 0 5", "--template", tmpl); r.code != 2 || !strings.Contains(r.stderr, "--command looks like an ipv6") || strings.Contains(r.stderr, "fd12") {
		t.Errorf("parser new --command: %+v", r)
	}
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "fd12_3456_789a_1_0_0_0_5", "--command", "show ipv6 neighbor", "--template", tmpl); r.code != 0 {
		t.Errorf("--version keeps the exemption: %+v", r)
	}
	// Only for one token (#862 review).
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "fd12 3456 789a 1 0 0 0 5", "--command", "show ipv6 neighbor", "--template", tmpl); r.code != 2 || !strings.Contains(r.stderr, "--version looks like an ipv6") {
		t.Errorf("--version with white space: %+v", r)
	}
	if r := run(t, root, "sample", "add", "--name", "show-ipv6-route-cafe-babe", sIfaces, f); r.code != 0 {
		t.Errorf("an ordinary name: %+v", r)
	}
}

// fourPartVersions are the spellings of a four-part software version in
// #862, with the version list file each cleans to.
var fourPartVersions = []struct{ v, file string }{
	{"9.12.4.37", "9-12-4-37"},
	{"9-12-4-37", "9-12-4-37"},
	{"9_12_4_37", "9-12-4-37"},
	{"v9.12.4.37", "v9-12-4-37"},
	{"R9.12.4.37", "r9-12-4-37"},
	{"9.12.4.37-x", "9-12-4-37-x"},
}

// versionNameFindings returns the guard's lines that flag the name of a
// version list file, <platform>/versions/<v>.yaml.
func versionNameFindings(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "/versions/") && strings.Contains(l, "(name)") {
			got = append(got, l)
		}
	}
	return got
}

// #862: a four-part software version is a version, not an address, in
// every spelling: parser new (dry run and real) and sample add --version
// take it, and the guard passes the library with no acceptance: neither
// the version list file named after it nor the fields that hold it as a
// version (the list's software_version, command.yaml's) are flagged.
func TestFourPartVersionsAreAdded(t *testing.T) {
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	for _, c := range fourPartVersions {
		t.Run("parser new "+c.v, func(t *testing.T) {
			root := newLibrary(t)
			args := []string{"parser", "new", "--platform", "Example OS", "--version", c.v, "--command", "show ip route", "--template", tmpl}
			before := treeSnapshot(t, root)
			if r := run(t, root, append(args, "--dry-run")...); r.code != 0 {
				t.Fatalf("--dry-run: %+v", r)
			}
			if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
				t.Fatal("a dry run wrote")
			}
			if r := run(t, root, args...); r.code != 0 {
				t.Fatalf("parser new: %+v", r)
			}
			checkVersionGuard(t, root, c.file)
		})
		t.Run("sample add "+c.v, func(t *testing.T) {
			root := newLibrary(t)
			if r := run(t, root, "sample", "add", "--version", c.v, "--asserted", "--name", "edge-9", sIfaces, f); r.code != 0 {
				t.Fatalf("sample add: %+v", r)
			}
			checkVersionGuard(t, root, c.file)
		})
	}
}

// checkVersionGuard runs the guard on a library with the version list
// example-os/versions/<file>.yaml: the library passes.
func checkVersionGuard(t *testing.T, root, file string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, "example-os", library.VersionsDir, file+".yaml")); err != nil {
		t.Fatalf("no version list: %v", err)
	}
	r := run(t, root, "guard")
	if got := versionNameFindings(r.stdout); len(got) > 0 {
		t.Errorf("the version list's name is flagged: %v", got)
	}
	if r.code != 0 {
		t.Errorf("guard: %+v", r)
	}
}

// #862: a library with a parser for 9.12.4.37 leaves the machine with no
// acceptance: the guard passes it, and so do the zip export and the
// schema bundle export (whose version list and templates' folder are
// named after the version, and whose version list and bundle.yaml hold
// it).
func TestFourPartVersionExportsClean(t *testing.T) {
	released(t, "v0.5.0")
	root := newLibrary(t)
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "9.12.4.37", "--command", "show ip route", "--template", tmpl); r.code != 0 {
		t.Fatalf("parser new: %+v", r)
	}
	const id = "example-os/9-12-4-37/show-ip-route"
	f := sampleFile(t, "edge.txt", "192.0.2.0/24 via 198.51.100.1\n")
	if r := run(t, root, "sample", "add", "--version", "9.12.4.37", "--asserted", "--name", "edge-9", id, f); r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	if r := run(t, root, "approve", "--yes", id+"/samples/edge-9"); r.code != 0 {
		t.Fatalf("approve: %+v", r)
	}
	if r := run(t, root, "schema", "infer", "--revision", "2026-11-01", id); r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("guard: %+v", r)
	}
	if r := run(t, root, "zip", "export", "--out", filepath.Join(t.TempDir(), "lib.zip")); r.code != 0 {
		t.Fatalf("zip export: %+v", r)
	}
	out := filepath.Join(t.TempDir(), "bundles")
	if r := runExport(t, root, "--out", out, "example-os"); r.code != 0 {
		t.Fatalf("export bundle: %+v", r)
	}
	for _, p := range []string{"example-os/versions/9-12-4-37.json", "example-os/templates/example-os/9-12-4-37/show-ip-route.ttp"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("bundle: %v", err)
		}
	}
	bm, err := os.ReadFile(filepath.Join(out, "example-os", "bundle.yaml"))
	if err != nil || !strings.Contains(string(bm), "software_version: 9.12.4.37\n") {
		t.Errorf("bundle.yaml: %v\n%s", err, bm)
	}
}

// #862: the version's exemption is from the address rules only. A MAC, an
// email or a host name as a version is refused, as given or cleaned; an
// address in another name (platform, command, sample, the sample file's
// name) is refused as before.
func TestFourPartVersionExemptionIsNarrow(t *testing.T) {
	root := newLibrary(t)
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	single := func(platform, version, command string) []string {
		return []string{"parser", "new", "--platform", platform, "--version", version, "--command", command, "--template", tmpl}
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"--version mac":            {single("Example OS", "00:11:22:33:44:55", "show arp"), "--version looks like a mac"},
		"--version dashed mac":     {single("Example OS", "00-11-22-33-44-55", "show arp"), "--version looks like a mac"},
		"--version email":          {single("Example OS", "ops@corp-lab.zz", "show arp"), "--version looks like an email"},
		"--version host":           {single("Example OS", "rtr1.corp-lab.zz", "show arp"), "--version looks like a hostname"},
		"--platform ipv4":          {single("10.1.2.3", "9.12.4.37", "show arp"), "--platform looks like an ipv4"},
		"--platform dashed ipv4":   {single("OS 10 1 2 3", "9.12.4.37", "show arp"), "--platform looks like an ipv4"},
		"--command ipv4":           {single("Example OS", "9.12.4.37", "show ip route 10.1.2.3"), "--command looks like an ipv4"},
		"sample add --name ipv4":   {[]string{"sample", "add", "--version", "9.12.4.37", "--asserted", "--name", "10.1.2.3", sIfaces, f}, "the sample name looks like an ipv4"},
		"sample add file ipv4":     {[]string{"sample", "add", "--version", "9.12.4.37", "--asserted", sIfaces, sampleFile(t, "10.1.2.3.txt", "Gi0/9 192.0.2.9 up\n")}, "the sample file's name looks like an ipv4"},
		"sample add --name dashed": {[]string{"sample", "add", "--version", "9.12.4.37", "--asserted", "--name", "10-1-2-3", sIfaces, f}, "the sample name looks like an ipv4"},
	} {
		before := treeSnapshot(t, root)
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stderr, "10.1.2.3") || strings.Contains(r.stderr, "corp-lab") || strings.Contains(r.stderr, "22:33") {
			t.Errorf("%s: want exit 2 with %q, masked: %+v", name, c.want, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("%s: a refusal wrote", name)
		}
	}
}

// #862 review: the name check skips the address rules on a software
// version only where the guard does (guard.VersionNameSkips): one token
// with one address, bounded by the token's ends, a letter, '-' or '_'.
// Anything else is refused, as before #862, and writes nothing.
func TestVersionNameCheckOneToken(t *testing.T) {
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	root := newLibrary(t)
	for _, v := range []string{"9.12.4.37 mgmt 10.1.2.3", "mgmt at 10.1.2.3", "http://10.1.2.3/x", "a/10.1.2.3", "10.1.2.3:22", "9.12.4.37-10.1.2.3", "(10.1.2.3)", "fd00::1:2/64",
		// Round 2: a second IPv4 address the pattern layer doesn't count
		// on its own, after a number or an address it never flags.
		"9-12-4-37-10-1-2-3", "10-1-2-3-10-1-2-4", "9-12-4-37-0-10-1-2-3", "9.12.4.37.10.1.2.3", "1.10.1.2.3", "10.1.2.3.4",
		"192.0.2.1-10.1.2.3", "fe80::1-10.1.2.3", "255.255.255.0-10.1.2.3", "9.12.4.37-2"} {
		before := treeSnapshot(t, root)
		for _, dry := range [][]string{{"--dry-run"}, nil} {
			r := run(t, root, append([]string{"parser", "new", "--platform", "Example OS", "--version", v, "--command", "show arp", "--template", tmpl}, dry...)...)
			if r.code != 2 || !strings.Contains(r.stderr, "--version looks like an ip") || strings.Contains(r.stderr, "10.1.2.3") || strings.Contains(r.stderr, "10-1-2-3") || strings.Contains(r.stderr, v) {
				t.Errorf("--version %q %v: %+v", v, dry, r)
			}
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("--version %q: a refusal wrote", v)
		}
	}
	for _, v := range []string{"9.12.4.37", "v9.12.4.37", "R9.12.4.37", "9.12.4.37-x", "9_12_4_37", "fd00::1:2", "::ffff:10.1.2.3", "rtr-10.1.2.3", "R10.1.2.3"} {
		root := newLibrary(t)
		if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", v, "--command", "show arp", "--template", tmpl); r.code != 0 {
			t.Errorf("--version %s: %+v", v, r)
			continue
		}
		if r := run(t, root, "guard"); r.code != 0 {
			t.Errorf("--version %s: guard: %+v", v, r)
		}
	}
}

// #862 review: a version list file whose name isn't its software
// version's cleaned form gets no exemption: the guard flags the address
// in its name, as before #862.
func TestVersionListNameIsItsVersion(t *testing.T) {
	root := newLibrary(t)
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "9.1", "--command", "show arp", "--template", tmpl); r.code != 0 {
		t.Fatalf("parser new: %+v", r)
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("guard: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(root, "example-os", library.VersionsDir, "rtr-10-1-2-6.yaml"), []byte("software_version: \"9.1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "guard")
	if r.code == 0 || !strings.Contains(r.stdout, "(name)") || !strings.Contains(r.stdout, "ipv4") || strings.Contains(r.stdout, "10-1-2-6") {
		t.Errorf("guard: %+v", r)
	}
}
