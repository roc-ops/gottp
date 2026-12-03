//go:build unix

package cli_test

import (
	"context"
	"syscall"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// The command's context is cancelled by SIGINT, SIGTERM and SIGHUP alike,
// so a writer killed by any of them returns and releases the library's
// write lock (#497).
func TestSignalContextCancels(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, stop := cli.SignalContext(context.Background())
			defer stop()
			if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Fatalf("%v didn't cancel the context", sig)
			}
		})
	}
}
