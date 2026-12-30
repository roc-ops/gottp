//go:build !race

package test

// raceEnabled skips tests the race detector makes too slow.
const raceEnabled = false
