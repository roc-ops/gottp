package udiff

// SetMaxWork sets the work bound for a test and returns a func restoring it.
func SetMaxWork(n int) func() {
	old := maxWork
	maxWork = n
	return func() { maxWork = old }
}
