package library

// BreakRewriteForTest replaces the template rewrite and the module
// transform's output with deliberately broken ones (nil keeps one as it
// is), to show the proof catches a broken rewrite. It returns a function
// that restores them.
func BreakRewriteForTest(rebind func(template []byte, from, to string) ([]byte, error), module func(text []byte) []byte) (restore func()) {
	oldRebind, oldTamper := rebindTemplate, tamperModule
	if rebind != nil {
		rebindTemplate = rebind
	}
	if module != nil {
		tamperModule = module
	}
	return func() { rebindTemplate, tamperModule = oldRebind, oldTamper }
}

// WeakenedTagsForTest is weakened: the variable paths whose tagging want
// weakens from cur.
var WeakenedTagsForTest = weakened
