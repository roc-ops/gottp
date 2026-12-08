package yang

import "testing"

// Round 5, item 4: a copy the walker maps to the node it stands for is
// held by the mapping, so its address can't be reused by another map
// while the walker lives, and a lookup checks the copy's identity.
func TestCanonCopyHoldsCopy(t *testing.T) {
	w := &walker{}
	orig := map[string]interface{}{"a": 1}
	c := map[string]interface{}{"a": 1, "k": 2}
	w.noteCopy(c, orig)
	if got := w.standsFor(c); got == nil || got["k"] != nil {
		t.Fatalf("standsFor(copy) = %v, want the original", got)
	}
	other := map[string]interface{}{"b": 1}
	if got := w.standsFor(other); got != nil {
		t.Fatalf("standsFor(other) = %v, want nil", got)
	}
	e, ok := w.canonCopies[mapPtr(c)]
	if !ok || mapPtr(e.copy) != mapPtr(c) {
		t.Fatalf("the mapping doesn't hold the copy")
	}
}
