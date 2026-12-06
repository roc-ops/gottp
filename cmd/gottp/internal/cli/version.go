package cli

import (
	"context"
	"runtime"
	"runtime/debug"
)

// Version is the gottp version. Release builds set it with
// -ldflags "-X github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version=v1.2.3";
// otherwise it comes from the build info.
var Version = ""

// develVersion is the version of a build with no version of its own.
const develVersion = "(devel)"

// gottpVersion returns the version of this gottp build.
func gottpVersion() string {
	if Version != "" {
		return Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return develVersion
}

func runVersion(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	if e.format == "json" {
		return e.json(struct {
			Go      string `json:"go"`
			Version string `json:"version"`
		}{runtime.Version(), gottpVersion()})
	}
	e.printf("gottp %s (%s)\n", gottpVersion(), runtime.Version())
	return nil
}

// recordVersion is the gottp version a new sample's added_with records:
// this build's, or none for a development build, so the test runner
// never takes a development build's failures for drift.
func recordVersion() string {
	if v := gottpVersion(); v != develVersion {
		return v
	}
	return ""
}
