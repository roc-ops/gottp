//go:build unix

package cli

import (
	"errors"
	"syscall"
)

// processAlive reports whether process pid exists on this host: signal 0
// checks without sending anything. A process of another user (EPERM)
// exists.
func processAlive(pid int) (alive, known bool) {
	err := syscall.Kill(pid, 0)
	switch {
	case err == nil, errors.Is(err, syscall.EPERM):
		return true, true
	case errors.Is(err, syscall.ESRCH):
		return false, true
	}
	return false, false
}
