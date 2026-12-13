package bridge

import (
	"strings"
	"testing"
)

// A panic in a YANG call comes back as an error response, not a crash of
// the editor's wasm (#883).
func TestRecoverTo(t *testing.T) {
	r := func() (resp *Response) {
		defer recoverTo(&resp, "tree")
		panic("boom")
	}()
	if r == nil || !strings.Contains(r.Error, "tree: internal error: boom") {
		t.Fatalf("got %+v, want an error response", r)
	}
	ok := func() (resp *Response) {
		defer recoverTo(&resp, "tree")
		return &Response{Result: []byte("{}")}
	}()
	if ok.Error != "" {
		t.Fatalf("no panic: got error %q", ok.Error)
	}
}
