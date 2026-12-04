package guard

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/parser"
)

// timingLib is a library of n parsers, each with one sample of rows rows,
// every row holding its own host name and address, approved.
func timingLib(t *testing.T, n, rows int) fstest.MapFS {
	t.Helper()
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
	}
	tmpl := "<group name=\"peers*\">\npeer {{ host | re(\"[a-z0-9-]+\") }} ip {{ ip | IP }} note {{ note | ORPHRASE }}\n</group>\n"
	for p := range n {
		stem := fmt.Sprintf("show-peers-%03d", p)
		dir := "example-os/1-2-3-a/" + stem
		var b strings.Builder
		for r := range rows {
			fmt.Fprintf(&b, "peer kilo-core-%03d-%03d ip 10.%d.%d.%d note link to kilo-core-%03d-%03d up\n",
				p, r, p%250, r/250, 1+r%250, p, (r+1)%rows)
		}
		f[dir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show peers " +
			fmt.Sprintf("%03d", p) + "\ncommand_stem: " + stem + "\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")}
		f[dir+"/template.ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
		f[dir+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte(b.String())}
		pr, err := parser.Load(f, dir)
		if err != nil {
			t.Fatal(err)
		}
		s := pr.Samples[0]
		res, err := pr.Parse(s.Name, s.Text, nil)
		if err != nil || !res.Passed {
			t.Fatalf("fixture %s doesn't pass: %v %+v", dir, err, res)
		}
		data, err := parser.ApprovedOutput(res.Output)
		if err != nil {
			t.Fatal(err)
		}
		f[dir+"/expected/edge-1.json"] = &fstest.MapFile{Data: data}
	}
	return f
}

// anonymizeTime is how long Anonymize takes over f, the best of two runs.
func anonymizeTime(t *testing.T, f fstest.MapFS) time.Duration {
	t.Helper()
	best := time.Duration(1<<63 - 1)
	for range 2 {
		start := time.Now()
		res, err := Anonymize(f, &AnonymizeOptions{Key: make([]byte, KeySize), By: "Test Person", At: "2026-12-02T10:00:00Z"})
		best = min(best, time.Since(start))
		if err != nil || res.Refused {
			t.Fatalf("Anonymize: %v %+v", err, res)
		}
	}
	return best
}

// #550: the anonymizer's rewrite of approved outputs indexes the replaced
// values once, not checking every string against every value, so a
// library four times the size (twice the parsers, twice the rows) takes
// about four times as long (once per value per string: sixteen).
func TestAnonymizeNearLinear(t *testing.T) {
	n, rows := 10, 50
	if timeScale > 1 {
		n, rows = 5, 25
	}
	anonymizeTime(t, timingLib(t, 2, 10)) // warm up
	t1 := anonymizeTime(t, timingLib(t, n, rows))
	t4 := anonymizeTime(t, timingLib(t, 2*n, 2*rows))
	t.Logf("x1 %s, x4 %s", t1, t4)
	if t4 > 8*t1+200*time.Millisecond*timeScale {
		t.Errorf("x4 took %s, x1 %s: not near-linear", t4, t1)
	}
	if t4 > 20*time.Second*timeScale {
		t.Errorf("x4 took %s", t4)
	}
}
