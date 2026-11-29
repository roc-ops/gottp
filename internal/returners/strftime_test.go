package returners

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// TestStrftimeMatchesPython compares Strftime with Python's time.strftime
// (GOTTP_PYTHON) for every directive letter, with and without flags and
// modifiers. Python calls the platform's strftime, and gottp writes what
// macOS's writes, so it runs on macOS only.
func TestStrftimeMatchesPython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("gottp's strftime is macOS's; Python on this platform calls another")
	}
	const zone = "America/New_York"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Skip(err)
	}
	var formats []string
	for _, prefix := range []string{"", "-", "_", "0", "E", "O", "-E", "_O"} {
		for c := byte(' '); c < 127; c++ {
			formats = append(formats, "%"+prefix+string(c))
		}
		formats = append(formats, "x%"+prefix)
	}
	formats = append(formats, "%Y-%m-%d_%H-%M-%S", "%", "%%Y", "a%%%", "%10d")
	const script = `
import json, sys, time
spec = json.loads(sys.argv[1])
out = {}
for ts in spec["times"]:
    lt = time.localtime(ts)
    out[str(ts)] = [time.strftime(f, lt) for f in spec["formats"]]
sys.stdout.write(json.dumps(out))
`
	times := []int64{1767225600, 1795885445, 1704067199, 1719792000, 1735689600, 1609459200}
	spec, _ := json.Marshal(map[string]interface{}{"times": times, "formats": formats})
	cmd := exec.Command(py, "-I", "-c", script, string(spec))
	cmd.Env = append(os.Environ(), "TZ="+zone)
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want map[string][]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for _, ts := range times {
		tm := time.Unix(ts, 0).In(loc)
		w := want[json.Number(itoa(ts)).String()]
		for i, f := range formats {
			if got := Strftime(f, tm); got != w[i] {
				t.Errorf("%s: Strftime(%q) = %q, Python %q", tm, f, got, w[i])
			}
		}
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
