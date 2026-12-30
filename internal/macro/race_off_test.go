//go:build !race

package macro

// raceEnabled skips tests the race detector makes too slow.
const raceEnabled = false
