package guard_test

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// The property over sample sets (#477 slice 4), at the library level: MCP
// withholds multi-input parsers until slice 6, so the MCP property test
// (cmd/gottp's mcp_anon_property_test.go) can't reach their sets. Each seed
// makes a set of two captures holding random values of several kinds (a
// device host name, which also stands in the other capture as a link's
// peer; other peers; private IPv4 addresses; MACs; a serial), with its
// approved output made by parsing it, and anonymizes it. Then:
//
//   - no written file (either capture, the approved output, the manifest,
//     guard.yaml) holds a copy of any original value (guard.HoldsCopy);
//   - a value in both captures gets one fake, standing in both;
//   - each capture changes only where its values stand (byte for byte
//     otherwise; CRLF line ends on odd seeds);
//   - the anonymized set passes its check (the self-check's promise), and
//     the guard passes the anonymized library.
//
// TestAnonymizeSetsProperty runs 40 seeds (more with
// GOTTP_ANON_SEEDS=<n>).
func TestAnonymizeSetsProperty(t *testing.T) {
	n := 40
	if s := os.Getenv("GOTTP_ANON_SEEDS"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			n = v
		}
	}
	refused := 0
	for seed := 0; seed < n; seed++ {
		if !anonymizeSetsSeed(t, int64(seed)) {
			refused++
		}
	}
	t.Logf("%d of %d seeds refused", refused, n)
	// A seed may be refused (a fake equal to its value, two values with
	// one fake), but the property must not be vacuous.
	if refused > n/4 {
		t.Errorf("%d of %d seeds refused", refused, n)
	}
}

const propSetTmpl = `<group name="dev" input="version">
Example OS Software, Version {{ version }}
hostname {{ hostname | WORD }}
serial {{ serial | WORD }}
</group>
<group name="links*" input="links">
link {{ port | re("Gi\\S+") }} {{ ip | IP }} {{ mac | MAC }} to {{ peer | WORD }}
</group>
`

func propWord(r *rand.Rand, n int) string {
	const letters = "bcdfghjkmnpqrstvwxz"
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(letters[r.Intn(len(letters))])
	}
	return b.String()
}

// anonymizeSetsSeed checks the property for one seed; it returns false
// when the anonymizer refused (for a reason a random value can cause).
func anonymizeSetsSeed(t *testing.T, seed int64) bool {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	eol := "\n"
	if seed%2 == 1 {
		eol = "\r\n"
	}
	host := "lab-" + propWord(r, 5) + strconv.Itoa(1+r.Intn(9))
	serial := strings.ToUpper(propWord(r, 3)) + strconv.Itoa(1000+r.Intn(9000)) + strings.ToUpper(propWord(r, 2))
	values := map[string]string{host: guard.KindHostname, serial: guard.KindSerial}
	version := "Example OS Software, Version 1.2(3)A" + eol + "hostname " + host + eol + "serial " + serial + eol
	var links strings.Builder
	links.WriteString("link Gi0/0 10." + strconv.Itoa(r.Intn(250)) + ".1.1 02:00:00:00:00:01 to " + host + eol)
	for i := 1; i <= 1+r.Intn(3); i++ {
		ip := fmt.Sprintf("10.%d.%d.%d", r.Intn(250), r.Intn(250), 1+r.Intn(250))
		mac := fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", r.Intn(256), r.Intn(256), r.Intn(256), r.Intn(256), r.Intn(256))
		peer := "core-" + propWord(r, 4) + strconv.Itoa(i)
		values[ip], values[mac], values[peer] = guard.KindIPv4, guard.KindMAC, guard.KindHostname
		fmt.Fprintf(&links, "link Gi0/%d %s %s to %s%s", i, ip, mac, peer, eol)
	}
	first := strings.Fields(strings.SplitN(links.String(), eol, 2)[0])
	values[first[2]], values[first[3]] = guard.KindIPv4, guard.KindMAC

	f := setLibraryWith(t, propSetTmpl, links.String(), version)
	m := setDir + "/manifest.yaml"
	f[m].Data = []byte(strings.Replace(string(f[m].Data), "links.peer: hostname", "links.peer: hostname\n  dev.serial: serial", 1))
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, By: "tester", At: "2026-12-03T10:00:00Z"})
	if err != nil {
		t.Fatalf("seed %d: %v", seed, err)
	}
	if res.Refused {
		for _, fl := range res.Failures {
			if fl.Check != guard.CheckUnchanged && fl.Check != guard.CheckCollision {
				t.Errorf("seed %d: refused: %+v", seed, res.Failures)
				break
			}
		}
		return false
	}
	files := setFiles(res)
	fakes := map[string]string{}
	for _, mp := range res.Mapping {
		fakes[mp.Original] = mp.Fake
	}
	for v, kind := range values {
		if fakes[v] == "" {
			t.Errorf("seed %d: %s %q has no fake", seed, kind, v)
			continue
		}
		for p, data := range files {
			if guard.HoldsCopy(string(data), kind, v) {
				t.Errorf("seed %d: %s holds the %s %q", seed, p, kind, v)
			}
		}
	}
	// One fake for the host name, in both captures.
	gotLinks, gotVersion := string(files[setDir+"/samples/lab-1/links.txt"]), string(files[setDir+"/samples/lab-1/version.txt"])
	if !strings.Contains(gotLinks, "to "+fakes[host]+eol) || !strings.Contains(gotVersion, "hostname "+fakes[host]+eol) {
		t.Errorf("seed %d: the host name's one fake %q isn't in both captures:\n%q\n%q", seed, fakes[host], gotLinks, gotVersion)
	}
	// Byte for byte but the values.
	var pairs []string
	for v := range values {
		pairs = append(pairs, v, fakes[v])
	}
	rep := strings.NewReplacer(pairs...)
	if want := rep.Replace(links.String()); gotLinks != want {
		t.Errorf("seed %d: links:\n%q\nwant\n%q", seed, gotLinks, want)
	}
	if want := rep.Replace(version); gotVersion != want {
		t.Errorf("seed %d: version:\n%q\nwant\n%q", seed, gotVersion, want)
	}
	// The anonymized library passes its check and the guard.
	over := fstest.MapFS{}
	for p, mf := range f {
		over[p] = mf
	}
	for p, d := range files {
		over[p] = &fstest.MapFile{Data: d}
	}
	p, err := parser.Load(over, setDir)
	if err != nil {
		t.Fatalf("seed %d: %v", seed, err)
	}
	if chk, err := p.Check(); err != nil || !chk.Passed {
		t.Errorf("seed %d: the anonymized set fails its check: %v %+v", seed, err, chk)
	}
	if g, err := guard.Scan(over, nil); err != nil || !g.Passed {
		t.Errorf("seed %d: the guard blocks the anonymized library: %v %+v %+v", seed, err, g.Findings, g.Problems)
	}
	return true
}
