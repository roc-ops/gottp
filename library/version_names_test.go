package library_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

// #862: a four-part software version (9.12.4.37) has the shape of an IPv4
// address, and is a version wherever the library and its exports hold it
// as one: the library's guard flags no address, and its schema bundle
// passes with no acceptance. The bundle's version list names it in its
// description, bundle.yaml in versions[].software_version, and its folder
// names the list and the templates' folder.
func TestFourPartVersionExports(t *testing.T) {
	for _, c := range []struct{ v, dir string }{
		{"9.12.4.37", "9-12-4-37"},
		{"v9.12.4.37", "v9-12-4-37"},
		{"fd00::1:2", "fd00-1-2"},
	} {
		t.Run(c.v, func(t *testing.T) {
			f := bundleLibrary(t)
			arpVariant(t, f, c.v, "age", "2026-11-25")

			// The fixture's samples hold MACs (flagged); its addresses
			// are documentation addresses (never flagged): no address is
			// flagged.
			if got := ipFindings(t, f); len(got) > 0 {
				t.Errorf("guard flags the version: %v", got)
			}
			res := mustExport(t, f, exportOpts("example-os"))
			files := fileMap(res.Files)
			list := "example-os/versions/" + c.dir + ".json"
			for _, p := range []string{list, "example-os/templates/example-os/" + c.dir + "/show-arp.ttp"} {
				if _, ok := files[p]; !ok {
					t.Errorf("no %s in %v", p, bundlePaths(res))
				}
			}
			if !strings.Contains(files[list], "software version "+c.v+":") {
				t.Errorf("the version list doesn't name the version:\n%s", files[list])
			}
			if !strings.Contains(files["example-os/bundle.yaml"], "software_version: "+c.v+"\n") && !strings.Contains(files["example-os/bundle.yaml"], "software_version: \""+c.v+"\"\n") {
				t.Errorf("bundle.yaml doesn't name the version:\n%s", files["example-os/bundle.yaml"])
			}
		})
	}
}

// #862: the exemption is the version's alone. An address in a sample of
// the four-part version's parser is still flagged.
func TestFourPartVersionSampleStillBlocks(t *testing.T) {
	f := bundleLibrary(t)
	arpVariant(t, f, "9.12.4.37", "age", "2026-11-25")
	for p, file := range f {
		if strings.HasPrefix(p, "example-os/commands/show-arp/samples/9-12-4-37/") {
			file.Data = append(file.Data, []byte("10.1.2.3 02:00:00:aa:bb:03 Gi0/2 7\n")...)
		}
	}
	got := ipFindings(t, f)
	if len(got) != 1 || !strings.HasPrefix(got[0].File, "example-os/commands/show-arp/samples/9-12-4-37/") {
		t.Errorf("got %v, want the sample's address flagged", got)
	}
}

// ipFindings returns the library guard's IPv4 and IPv6 findings.
func ipFindings(t *testing.T, f fs.FS) []guard.Finding {
	t.Helper()
	gres, err := library.GuardScan(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []guard.Finding
	for _, x := range gres.Findings {
		if x.Kind == guard.KindIPv4 || x.Kind == guard.KindIPv6 {
			out = append(out, x)
		}
	}
	return out
}
