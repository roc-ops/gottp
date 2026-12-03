package library

// BreakRewriteForTest replaces the template rewrite and the submodule
// transform's output with deliberately broken ones (nil keeps one as it
// is), to show the proof catches a broken rewrite. It returns a function
// that restores them.
func BreakRewriteForTest(rebind func(template []byte, from, to string) ([]byte, error), submodule func(text []byte) []byte) (restore func()) {
	oldRebind, oldTamper := rebindTemplate, tamperSubmodule
	if rebind != nil {
		rebindTemplate = rebind
	}
	if submodule != nil {
		tamperSubmodule = submodule
	}
	return func() { rebindTemplate, tamperSubmodule = oldRebind, oldTamper }
}
