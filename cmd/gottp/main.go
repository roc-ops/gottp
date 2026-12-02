// Command gottp works with parser libraries from the terminal and CI: create
// one, summarise it, test it, approve and stamp it, and (in later releases)
// guard and export it.
//
// Run "gottp help" for the commands. Every command exits 0 when it succeeds,
// 1 when a check fails, 2 when the library or the invocation is broken and 3
// when the sample guard blocks.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

func main() {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gottp:", err)
		os.Exit(cli.ExitBroken)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, cli.Invocation{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Dir:    wd,
	})
	stop()
	os.Exit(code)
}
