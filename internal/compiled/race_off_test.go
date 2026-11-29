//go:build !race

package compiled

// raceEnabled skips tests the race detector makes too slow or whose
// memory it changes.
const raceEnabled = false
