package test

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"testing"
)

// captureOutput runs fn and returns what it wrote to stdout and stderr.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	if runtime.GOOS == "js" {
		// No pipes in js/wasm: nothing is captured.
		fn()
		return "", ""
	}
	capture := func(f **os.File) (func() string, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		old := *f
		*f = w
		done := make(chan string)
		go func() {
			var b bytes.Buffer
			_, _ = io.Copy(&b, r)
			done <- b.String()
		}()
		return func() string {
			*f = old
			w.Close()
			return <-done
		}, nil
	}
	stopOut, err := capture(&os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	stopErr, err := capture(&os.Stderr)
	if err != nil {
		stopOut()
		t.Fatal(err)
	}
	defer func() {
		stdout, stderr = stopOut(), stopErr()
	}()
	fn()
	return
}
