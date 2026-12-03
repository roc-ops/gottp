package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// SignalContext returns a context cancelled when the process gets SIGINT
// (Ctrl-C), SIGTERM or SIGHUP, so a command stops as it would on Ctrl-C:
// its deferred steps run, and a writer releases the library's write lock.
// stop stops the notification.
func SignalContext(parent context.Context) (ctx context.Context, stop context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}
