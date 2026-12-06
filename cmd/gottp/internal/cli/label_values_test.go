package cli_test

import (
	"regexp"
	"strings"
	"testing"
)

// #616: a value after a label naming a sensitive variable, on a sample
// line no template line matches, is a value the guard finds: gottp guard
// blocks it (without printing it), and gottp reduce leaves it to the
// anonymizer, which replaces it with a fake of its shape. The names are
// invented.
func TestGuardAndReduceLabelValues(t *testing.T) {
	isolateConfig(t)
	root, _ := parseLibrary(t)
	writeTree(t, root, map[string]string{parseParser + "/samples/edge-1.txt": "System Name: rtr-north-2\nGi0/0 192.0.2.1 up\n"})
	r := run(t, root, "guard")
	if r.code == 0 || !strings.Contains(r.stdout, "hostname") || strings.Contains(r.stdout+r.stderr, "rtr-north-2") {
		t.Fatalf("guard: %+v", r)
	}

	root, samples := parseLibrary(t)

	file := reduceSample(t, samples, map[int]string{7: "System Name: rtr-north-2"})
	r = run(t, root, "reduce", parseParser, file)
	if r.code != 0 {
		t.Fatalf("reduce: %+v", r)
	}
	if strings.Contains(r.stdout+r.stderr, "rtr-north-2") {
		t.Fatalf("the original is printed: %+v", r)
	}
	if !regexp.MustCompile(`^System Name: [a-z]{3}-[a-z]{5}-[0-9]\n$`).MatchString(r.stdout) {
		t.Fatalf("the reduced line doesn't keep the label and the shape: %q", r.stdout)
	}
}
