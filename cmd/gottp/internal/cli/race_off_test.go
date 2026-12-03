//go:build !race

package cli_test

// timeScale stretches the time bounds of timing tests under the race
// detector, which slows the scan about tenfold.
const timeScale = 1
