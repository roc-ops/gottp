package library_test

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const warnDir = "example-os/1-2-3-a/show-hosts"

// warnLibrary holds the fifth review's fixture with a template that puts
// the host name in variable, made with the given provenance (YAML lines
// under provenance:).
func warnLibrary(provenance, variable string) fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
	}
	placeView(f,
		parser.File{Path: warnDir + "/manifest.yaml", Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + provenance +
			"samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
		parser.File{Path: warnDir + "/template.ttp", Data: []byte("<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ " + variable + " | re(\"[a-z0-9-]+\") }}\n</group>\n")},
		parser.File{Path: warnDir + "/samples/lab-1.txt", Data: []byte("interface Gi0/0 host core-rtr1\ninterface Gi0/1 host edge-sw2\n")})
	return f
}

// Approving a model-made template that captures host names into a
// variable the guard doesn't know warns, by variable and kind, and still
// passes; a person-made one, or a recognised name, doesn't warn.
func TestApproveWarnsAboutUnguardedCaptures(t *testing.T) {
	for _, c := range []struct {
		name, prov, variable string
		want                 []parser.CaptureWarning
	}{
		{"model", "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n", "x", []parser.CaptureWarning{{Variable: "hosts.x", Kind: "hostname"}}},
		{"model, recognised name", "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n", "hostname", nil},
		{"human", "  generator: human\n", "x", nil},
	} {
		f := warnLibrary(c.prov, c.variable)
		res, err := library.Approve(f, mustID(t, warnDir), library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: stampAt})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		fitsResultSchema(t, res)
		if !res.Passed || len(res.Files) == 0 {
			t.Fatalf("%s: the warning blocked: %+v", c.name, res)
		}
		if !reflect.DeepEqual(res.CaptureWarnings, c.want) {
			t.Errorf("%s: warnings %+v, want %+v", c.name, res.CaptureWarnings, c.want)
		}
		// The warning never carries a value.
		for _, w := range res.CaptureWarnings {
			if strings.Contains(w.Variable+w.Kind, "core-rtr1") {
				t.Errorf("%s: warning %+v holds a value", c.name, w)
			}
		}
	}
}
