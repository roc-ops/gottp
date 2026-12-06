package parser

import "testing"

// Schema node paths and output paths lose list keys, indexes and any name
// the template and schema don't hold, so no sample value reaches a
// fingerprint.
func TestFingerprintShapes(t *testing.T) {
	fp := newFingerprinter(&Parser{
		Template: []byte(`<group name="intf*" yang="m:c/l">{{ name }} {{ x }}</group>`),
		Schema:   []byte("module m { container c { list l { key name; leaf name { type string; } leaf x { type string; } } } }"),
	}, nil)
	nodes := map[string]string{
		"/m:c/l[name='Gi0/1']/x":        "/m:c/l/x",
		"/m:c/l[name='a]b'][x=\"1\"]/x": "/m:c/l/x",
		"m:c/l/3/x":                     "m:c/l/x",
		"/m:c/Gi0":                      "/m:c/*",
		"/other:c/l":                    "/*:c/l",
	}
	for in, want := range nodes {
		if got := fp.nodeShape(in); got != want {
			t.Errorf("nodeShape(%q) = %q, want %q", in, got, want)
		}
	}
	ptrs := map[string]string{
		"":                    "",
		"/0/intf/12/x":        "/intf/x",
		"/0/intf/Gi0~11/x":    "/intf/*/x",
		"/0/intf/192.0.2.1/x": "/intf/*/x",
		"/0/name":             "/name",
	}
	for in, want := range ptrs {
		if got := fp.pointerShape(in); got != want {
			t.Errorf("pointerShape(%q) = %q, want %q", in, got, want)
		}
	}
}
