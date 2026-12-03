//go:build !unix

package cli

// processAlive can't tell on this system whether a process runs: a lock is
// never reported stale here, only held.
func processAlive(int) (alive, known bool) { return false, false }
