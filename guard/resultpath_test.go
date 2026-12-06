package guard_test

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// A source map's result path escapes the dots of a key, so an address in
// a dynamic path key (by_ip.10\.0\.3\.77) reads as no address: the guard
// scans each unescaped key of a result path too (#630 review).
func TestCheckOutputScansResultPathKeys(t *testing.T) {
	fsys := fstest.MapFS{"library.yaml": {Data: []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n")}}
	for name, c := range map[string]struct {
		path, kind string
	}{
		"ipv4":       {`by_ip.10\.0\.3\.77`, guard.KindIPv4},
		"dotted MAC": {`by_mac.0200\.5e10\.2030[0]`, guard.KindMAC},
	} {
		for _, key := range []string{"result_path", "ResultPath"} {
			data := []byte(`{"source_map": {"matches": [{"` + key + `": ` + jsonString(c.path) + `}]}}`)
			res, err := guard.CheckOutput(fsys, "stdout", data)
			if _, ok := guard.IsBlocked(err); !ok || res.Passed {
				t.Errorf("%s in %s: not blocked: %v", name, key, err)
				continue
			}
			found := false
			for _, f := range res.Findings {
				found = found || f.Kind == c.kind
			}
			if !found {
				t.Errorf("%s in %s: no %s finding: %v", name, key, c.kind, summary(res))
			}
		}
	}
	// Elsewhere, an escaped key is plain text, as before.
	if res, err := guard.CheckOutput(fsys, "stdout", []byte(`{"note": "by_ip.10\\.0\\.3\\.77"}`)); err != nil || !res.Passed {
		t.Errorf("an escaped path outside a result path blocked: %v %v", err, summary(res))
	}
}

func jsonString(s string) string {
	out := []byte{'"'}
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(append(out, '"'))
}
