package cli_test

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// The property test of #490: under --anonymize no MCP tool returns a value
// the guard can find in a sample, wherever else in the library a copy of
// it is planted. Each seed makes a library whose sample holds one value of
// every kind (IPv4, IPv6, MAC, host name, a fully-qualified name and its
// bare first label, a prompt's device name, a description's host word,
// email, serial, secret, AS number), and a generated, unapproved parser
// whose sample has a prompt of its own (no template of a served parser
// captures it). It plants copies of random ones in every kind of file the
// server reads: version evidence (which always gets the unapproved
// parser's prompt), another parser's sample and approved output, a
// template's <doc>, a schema's description, the manifest, a guard.yaml, a
// notes file, a sample's file name, another parser's template, a parser
// that doesn't load (its load error), platform.yaml (a library problem)
// and the unapproved parser's sample. Every fourth seed's host name is one
// whose fake under the seed's key is itself, which the anonymizer must
// refuse; every seed's evidence holds an XML element line
// ("<command>show device</command>"), which is no prompt. An AS number is planted after "AS"
// or a BGP keyword, as the guard finds it. A prompt is sometimes shaped
// like an interface with a leading zero ("mgmt042"), which is a host
// name. Every tool is then called through the SDK's in-memory transport,
// and no reply may hold any of the values, in any case.
//
// The library also holds a multi-input parser (#477) whose one sample set
// splits the device sample over two captures, the device's host name in
// both, with version evidence of its own that gets planted values too: no
// reply may hold a value from any capture or that evidence either, and a
// served set must give the host name one fake across its captures.
//
// It also checks it isn't vacuous: on a seed that plants nothing the
// device parser can't be served with, read_parser must serve it with its
// sample, not withheld; and the same of the multi-input parser's set.
//
// TestMCPAnonymizeProperty runs a fixed set of seeds (more with
// GOTTP_ANON_SEEDS=<n>); FuzzMCPAnonymizeProperty runs random ones with
// go test -fuzz=FuzzMCPAnonymizeProperty ./internal/cli/.

const (
	propDir    = "example-os/1-2-3-a/show-device"
	propOther  = "example-os/1-2-3-a/show-other"
	propBroken = "example-os/1-2-3-a/show-broken"
	propModel  = "example-os/1-2-3-a/show-model"
	propSet    = "example-os/1-2-3-a/device-set"
	propSetID  = "set-1"
)

// propSetTmpl reads a set of two captures of the device sample: the
// device capture (its first seven lines) and the neighbors capture (its
// neighbor line, and the host name once more).
const propSetTmpl = `<group name="device" input="device">
{{ prompt | re("[A-Za-z0-9-]+") }}#show device
hostname {{ hostname | WORD }}
fqdn {{ fqdn | WORD }}
serial {{ serial | WORD }}
asn {{ asn | DIGIT }}
password {{ password | WORD }}
</group>
<group name="interfaces*" input="device">
interface {{ name | re("Gi\\S+") }} description {{ description | ORPHRASE }}
</group>
<group name="neighbors*" input="neighbors">
neighbor {{ ip | IP }} {{ ip6 | IPV6 }} {{ mac | MAC }} {{ email | WORD }}
</group>
<group name="peer" input="neighbors">
peer-host {{ hostname | WORD }}
</group>
`

// propSetCaptures splits the device sample into the set's two captures.
func propSetCaptures(v propValues) map[string]string {
	lines := strings.SplitAfter(propSample(v), "\n")
	return map[string]string{
		"device":    strings.Join(lines[:7], ""),
		"neighbors": lines[7] + "peer-host " + v["hostname"] + "\n",
	}
}

func propSetManifest() string {
	return "format_version: 2\nplatform: Example OS\nsoftware_version: 1.2(3)A\nname: device set\ncommand_stem: device-set\n" +
		"inputs:\n  device: show device\n  neighbors: show neighbors\n" +
		"provenance:\n  generator: human\n  gottp_version: v0.4.0\nsamples:\n  " + propSetID + ":\n    software_version: 1.2(3)A\n" +
		"    version_source: evidence\n    version_evidence: evidence/" + propSetID + ".txt\n"
}

// propTmpl reads every line of a propSample into a field the guard knows
// (but the prompt, which no template field names a host).
const propTmpl = `<group name="device">
{{ prompt | re("[A-Za-z0-9-]+") }}#show device
hostname {{ hostname | WORD }}
fqdn {{ fqdn | WORD }}
serial {{ serial | WORD }}
asn {{ asn | DIGIT }}
password {{ password | WORD }}
</group>
<group name="interfaces*">
interface {{ name | re("Gi\\S+") }} description {{ description | ORPHRASE }}
</group>
<group name="neighbors*">
neighbor {{ ip | IP }} {{ ip6 | IPV6 }} {{ mac | MAC }} {{ email | WORD }}
</group>
`

// propValues are the planted values of one seed, by name.
type propValues map[string]string

// word is n random lower-case letters, from an alphabet no fixed reply
// text is likely to spell.
func word(r *rand.Rand, n int) string {
	const letters = "bcdfghjkmnpqrstvwxz"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

// hostName is a random host-shaped name: letters, a digit, "-", letters,
// a digit ("qxvr4-tkp2").
func hostName(r *rand.Rand) string {
	return word(r, 3+r.Intn(3)) + strconv.Itoa(1+r.Intn(9)) + "-" + word(r, 3) + strconv.Itoa(1+r.Intn(9))
}

// promptName is a device name for a prompt: host-shaped, or now and then
// an interface type with a number with a leading zero ("mgmt042"), which
// is no interface name.
func promptName(r *rand.Rand) string {
	if r.Intn(3) == 0 {
		return []string{"mgmt", "vlan", "eth", "lo"}[r.Intn(4)] + "0" + strconv.Itoa(10+r.Intn(90))
	}
	return hostName(r)
}

func genValues(r *rand.Rand) propValues {
	org := word(r, 5) + "-corp"
	fqdnLabel := hostName(r)
	var ip6 [16]byte
	ip6[0] = 0xfd
	for i := 1; i < 16; i++ {
		ip6[i] = byte(r.Intn(256))
	}
	secret := word(r, 4) + strconv.Itoa(1000+r.Intn(9000)) + word(r, 4)
	return propValues{
		"ipv4":        fmt.Sprintf("10.%d.%d.%d", 1+r.Intn(254), 1+r.Intn(254), 1+r.Intn(254)),
		"ipv6":        netip.AddrFrom16(ip6).String(),
		"mac":         fmt.Sprintf("52:54:%02x:%02x:%02x:%02x", r.Intn(256), r.Intn(256), r.Intn(256), r.Intn(256)),
		"hostname":    hostName(r),
		"fqdn":        fqdnLabel + "." + org + ".net",
		"fqdn-label":  fqdnLabel,
		"prompt":      promptName(r),
		"description": hostName(r),
		"email":       word(r, 5) + "@" + org + ".net",
		"serial":      "FOC" + strconv.Itoa(1000+r.Intn(9000)) + strings.ToUpper(word(r, 3)),
		"secret":      secret,
		"asn":         strconv.Itoa(64512 + r.Intn(1000)),
		// The unapproved parser's own prompt.
		"model-prompt": promptName(r),
	}
}

// propSample is the sample text holding one value of each kind.
func propSample(v propValues) string {
	return v["prompt"] + "#show device\n" +
		"hostname " + v["hostname"] + "\n" +
		"fqdn " + v["fqdn"] + "\n" +
		"serial " + v["serial"] + "\n" +
		"asn " + v["asn"] + "\n" +
		"password " + v["secret"] + "\n" +
		"interface Gi0/0 description uplink to " + v["description"] + "\n" +
		"neighbor " + v["ipv4"] + " " + v["ipv6"] + " " + v["mac"] + " " + v["email"] + "\n"
}

// modelSample is the unapproved parser's sample: the device sample under
// a prompt of its own, whose "hostname" line names that prompt too. The
// values after its labels are values the server hands the anonymizer
// (guard.PromptValues, #616), found in no sample it anonymizes, so a
// self-fake host name there would fail the whole copy (#532); the device
// parser's self-fake is what this test plants.
func modelSample(v propValues) string {
	_, rest, _ := strings.Cut(propSample(v), "\n")
	rest = strings.Replace(rest, "hostname "+v["hostname"]+"\n", "hostname "+v["model-prompt"]+"\n", 1)
	return v["model-prompt"] + "#show device\n" + rest
}

// caseOf returns v as it is, in upper case or in title case.
func caseOf(r *rand.Rand, v string) string {
	switch r.Intn(3) {
	case 1:
		return strings.ToUpper(v)
	case 2:
		return strings.ToUpper(v[:1]) + v[1:]
	}
	return v
}

// propLibrary writes the library of one seed to a new folder and returns
// its root, the values, and what was planted where (for a failure
// message).
// clean is true when nothing was planted where the device parser can't
// be served (its template, schema, manifest, guard.yaml, notes or a
// sample's name) or where its sample is withheld (an AS number in its
// version evidence: the anonymizer replaces an AS number only where a
// field captures it): then it must be served, its sample too. setClean
// says the same of the multi-input parser and its set.
func propLibrary(t *testing.T, seed int64) (root string, v propValues, where []string, clean, setClean bool) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	v = genValues(r)
	clean, setClean = true, true
	// Half the seeds plant only where the device parser can still be
	// served whole (dirty is false), so the served path is always tested.
	dirty := r.Intn(2) == 0
	maybe := func() bool { return dirty && r.Intn(3) == 0 }
	names := make([]string, 0, len(v))
	for k := range v {
		names = append(names, k)
	}
	// Map order is random: sort, so a seed always plants the same.
	sortStrings(names)
	pick := func() (string, string) {
		k := names[r.Intn(len(names))]
		return k, v[k]
	}
	plant := func(target string) string {
		var parts []string
		for n := 1 + r.Intn(3); n > 0; n-- {
			k, val := pick()
			for !dirty && (target == "evidence" || target == "set evidence") && k == "asn" {
				k, val = pick()
			}
			if k != "ipv6" && k != "mac" && k != "ipv4" && k != "asn" {
				val = caseOf(r, val)
			}
			if k == "asn" {
				val = []string{"AS", "AS ", "remote-as ", "router bgp "}[r.Intn(4)] + val
				switch target {
				case "evidence":
					clean = false
				case "set evidence":
					setClean = false
				}
			}
			parts = append(parts, val)
			where = append(where, target+": "+k)
		}
		return strings.Join(parts, " and ")
	}

	root = filepath.Join(t.TempDir(), "lib")
	if res := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); res.code != 0 {
		t.Fatalf("init: %+v", res)
	}
	if h, ok := selfFakeHost(rand.New(rand.NewSource(seed)), propKey(seed)); ok && seed%4 == 0 {
		// A host name whose fake under the seed's key is itself: the
		// anonymizer refuses it (fail closed), so the device parser is
		// withheld, and its value must not reach a reply either way.
		v["hostname"] = h
		where = append(where, "self-fake hostname")
		clean, setClean = false, false
	}
	sample := propSample(v)
	sampleName := "edge-1"
	if maybe() {
		// The sample named after a host name.
		sampleName = v["hostname"]
		where = append(where, "sample name: hostname")
		clean = false
	}
	// The evidence always holds the unapproved parser's prompt, which only
	// its sample's prompt gives, and an XML element line, which is no
	// prompt ("command" would be a host name the manifest's "command:"
	// holds, and the parser would not be served).
	evidence := "1.2(3)A " + plant("evidence") + " via " + caseOf(r, v["model-prompt"]) + " uptime\n" +
		"<command>show device</command>\n"
	where = append(where, "evidence: model-prompt")

	// The approved output, as the template reads the sample.
	tmpl := propTmpl
	if maybe() {
		tmpl = "<doc>\nCaptured on " + plant("template doc") + ".\n</doc>\n" + tmpl
		clean = false
	}
	fsys := fstest.MapFS{
		propDir + "/manifest.yaml":                   {Data: []byte(propManifest(sampleName, ""))},
		propDir + "/template.ttp":                    {Data: []byte(tmpl)},
		propDir + "/samples/" + sampleName + ".txt":  {Data: []byte(sample)},
		propDir + "/evidence/" + sampleName + ".txt": {Data: []byte(evidence)},
	}
	p, err := parser.Load(fsys, propDir)
	if err != nil {
		t.Fatalf("seed %d: the parser doesn't load: %v", seed, err)
	}
	pr, err := p.Parse(sampleName, []byte(sample), nil)
	if err != nil || !pr.Passed {
		t.Fatalf("seed %d: the sample doesn't pass: %v %+v", seed, err, pr)
	}
	expected := string(pr.Output)

	// The multi-input parser's set: the device sample over two captures,
	// with version evidence of its own.
	captures := propSetCaptures(v)
	setEvidence := "1.2(3)A " + plant("set evidence") + " uptime\n"
	setFS := fstest.MapFS{
		propSet + "/manifest.yaml":                  {Data: []byte(propSetManifest())},
		propSet + "/template.ttp":                   {Data: []byte(propSetTmpl)},
		propSet + "/evidence/" + propSetID + ".txt": {Data: []byte(setEvidence)},
	}
	setInputs := map[string][]byte{}
	for in, text := range captures {
		setFS[propSet+"/samples/"+propSetID+"/"+in+".txt"] = &fstest.MapFile{Data: []byte(text)}
		setInputs[in] = []byte(text)
	}
	sp, err := parser.Load(setFS, propSet)
	if err != nil {
		t.Fatalf("seed %d: the multi-input parser doesn't load: %v", seed, err)
	}
	spr, err := sp.ParseInputs(propSetID, setInputs, nil)
	if err != nil || !spr.Passed {
		t.Fatalf("seed %d: the set doesn't pass: %v %+v", seed, err, spr)
	}

	files := map[string]string{
		"example-os/platform.yaml":                    "platform: Example OS\n",
		propDir + "/manifest.yaml":                    propManifest(sampleName, ""),
		propDir + "/template.ttp":                     tmpl,
		propDir + "/samples/" + sampleName + ".txt":   sample,
		propDir + "/evidence/" + sampleName + ".txt":  evidence,
		propDir + "/expected/" + sampleName + ".json": expected + "\n",
		propOther + "/manifest.yaml":                  otherManifestStamped(),
		propOther + "/template.ttp":                   hostsTmpl,
		propOther + "/samples/other-1.txt":            "interface Gi0/7 host lab-sw7\n",
		propOther + "/expected/other-1.json":          `[{"hosts": [{"hostname": "lab-sw7", "name": "Gi0/7"}]}]` + "\n",
		propModel + "/manifest.yaml":                  strings.Replace(propManifestFor("show model", "show-model", "model-1", ""), "  generator: human\n  gottp_version: v0.4.0\n", modelProvenance, 1),
		propModel + "/template.ttp":                   propTmpl,
		propModel + "/samples/model-1.txt":            modelSample(v),
		propModel + "/notes.md":                       "model notes\n",
		propDir + "/notes.md":                         "Notes: none.\n",
		propBroken + "/template.ttp":                  hostsTmpl,
		propBroken + "/samples/broken-1.txt":          "interface Gi0/9 host lab-sw9\n",
		propBroken + "/manifest.yaml":                 propManifestFor("show broken", "show-broken", "broken-1", "    "+strings.ToLower(word(r, 4))+"-"+plantKey(r, v, &where)+": x\n"),
		propSet + "/manifest.yaml":                    propSetManifest(),
		propSet + "/template.ttp":                     propSetTmpl,
		propSet + "/evidence/" + propSetID + ".txt":   setEvidence,
		propSet + "/expected/" + propSetID + ".json":  string(spr.Output) + "\n",
	}
	for in, text := range captures {
		files[propSet+"/samples/"+propSetID+"/"+in+".txt"] = text
	}
	if maybe() {
		files[propDir+"/manifest.yaml"] = propManifest(sampleName, "# reviewed on "+plant("manifest comment")+"\n")
		clean = false
	}
	if maybe() {
		files[propDir+"/notes.md"] = "Notes: " + plant("notes") + "\n"
		clean = false
	}
	if maybe() {
		// A guard.yaml whose reason quotes values (the final check reads
		// it).
		files[propDir+"/guard.yaml"] = "format_version: 1\naccepted:\n  - value: Gi0/0\n    kind: description\n    scope: parser\n    reason: \"seen with " +
			plant("guard.yaml") + "\"\n    accepted_by: Example Person\n    accepted_at: \"2026-12-03T00:00:00Z\"\n"
		clean = false
	}
	if r.Intn(3) == 0 {
		// Another parser's sample and approved output hold a host-shaped
		// value of the device sample (its template captures it).
		k := []string{"hostname", "fqdn-label", "prompt", "description", "model-prompt"}[r.Intn(5)]
		where = append(where, "other sample and approved output: "+k)
		files[propOther+"/samples/other-1.txt"] = "interface Gi0/7 host " + v[k] + "\n"
		files[propOther+"/expected/other-1.json"] = `[{"hosts": [{"hostname": "` + v[k] + `", "name": "Gi0/7"}]}]` + "\n"
	}
	if r.Intn(4) == 0 {
		files[propOther+"/template.ttp"] = "<doc>\nSee also " + plant("other template") + ".\n</doc>\n" + hostsTmpl
	}
	if r.Intn(4) == 0 {
		files["example-os/platform.yaml"] = "platform: Example OS\nnote: " + plant("platform.yaml") + "\n"
	}
	if maybe() {
		// A schema with a description quoting values: the stored parser
		// is judged with it (gate 2), and read_parser returns it.
		clean = false
		files[propDir+"/schema.yang"] = "module example-os-1-2-3-a-show-device {\n  yang-version 1.1;\n  namespace \"urn:example:show-device\";\n  prefix d;\n  description \"from " + plant("schema") + "\";\n}\n"
	}
	writeTree(t, root, files)
	return root, v, where, clean, setClean
}

// propKey is the anonymizer key of a seed.
func propKey(seed int64) []byte {
	sum := sha256.Sum256([]byte("gottp-anon-property:" + strconv.FormatInt(seed, 10)))
	return sum[:]
}

// selfFakeHost returns a host-shaped name (hostName's shape, starting
// with a lower-case letter, an upper-case one or a digit) whose fake under
// key is itself, and false when there is none. The text rule is
// prefix-preserving, so it is built a character at a time: each one a
// character its prefix's permutation leaves in place, backtracking when
// there is none.
func selfFakeHost(r *rand.Rand, key []byte) (string, bool) {
	a, err := guard.NewAnonymizer(key)
	if err != nil {
		return "", false
	}
	const lower, upper, digits = "abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789"
	for _, first := range []string{lower, upper, digits} {
		shape := []string{first, lower, lower, digits, "-", lower, lower, lower, digits}
		var build func(prefix string, i int) (string, bool)
		build = func(prefix string, i int) (string, bool) {
			if i == len(shape) {
				return prefix, true
			}
			for _, j := range r.Perm(len(shape[i])) {
				p := prefix + shape[i][j:j+1]
				if f, _ := a.Fake(guard.KindHostname, p); f != p {
					continue
				}
				if out, ok := build(p, i+1); ok {
					return out, true
				}
			}
			return "", false
		}
		if out, ok := build("", 0); ok {
			return out, true
		}
	}
	return "", false
}

// plantKey returns a host-shaped value of v for a YAML key (a load error
// quotes it), recording it in where.
func plantKey(r *rand.Rand, v propValues, where *[]string) string {
	k := []string{"hostname", "fqdn-label", "prompt", "description"}[r.Intn(4)]
	*where = append(*where, "broken manifest key: "+k)
	return v[k]
}

func propManifest(sample, extra string) string {
	return propManifestFor("show device", "show-device", sample, "") + extra
}

// propManifestFor is a stamped, person-made manifest with one sample,
// whose version evidence is evidence/<sample>.txt when it is the device
// parser's; extra is more YAML under the sample's entry.
func propManifestFor(command, stem, sample, extra string) string {
	m := "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: " + command + "\ncommand_stem: " + stem +
		"\nprovenance:\n  generator: human\n  gottp_version: v0.4.0\nsamples:\n  " + sample + ":\n    software_version: 1.2(3)A\n"
	if stem == "show-device" {
		m += "    version_source: evidence\n    version_evidence: evidence/" + sample + ".txt\n"
	} else {
		m += "    version_source: asserted\n"
	}
	return m + extra
}

func otherManifestStamped() string {
	return propManifestFor("show other", "show-other", "other-1", "")
}

// replyNoise matches what a reply carries that no value is in: keyed
// digests and the library id.
var replyNoise = regexp.MustCompile(`hmac-sha256:[0-9a-f]+|5f0c6a8e-[0-9a-f-]+|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// propCalls are the calls made on every seed's library.
func propCalls(sampleName string) []toolCall {
	sampleID := propDir + "/samples/" + sampleName
	draft := "<group name=\"lines*\">\n{{ line | ORPHRASE }}\n</group>\n"
	var calls []toolCall
	for _, dir := range []string{propDir, propOther, propBroken, propModel} {
		calls = append(calls,
			toolCall{"read_parser", map[string]any{"parser": dir}},
			toolCall{"check", map[string]any{"parser": dir}},
			toolCall{"infer_schema", map[string]any{"parser": dir}},
			toolCall{"run_tests", map[string]any{"paths": []string{dir}}},
		)
	}
	setDraft := "<group name=\"lines*\" input=\"device\">\n{{ line | ORPHRASE }}\n</group>\n<group name=\"nlines*\" input=\"neighbors\">\n{{ line | ORPHRASE }}\n</group>\n"
	calls = append(calls,
		toolCall{"read_parser", map[string]any{"parser": propSet}},
		toolCall{"read_parser", map[string]any{"parser": propSet + "/samples/" + propSetID}},
		toolCall{"check", map[string]any{"parser": propSet}},
		toolCall{"infer_schema", map[string]any{"parser": propSet}},
		toolCall{"run_tests", map[string]any{"paths": []string{propSet}}},
		toolCall{"parse", map[string]any{"parser": propSet, "sample": propSetID}},
		toolCall{"parse", map[string]any{"parser": propSet, "sample": propSetID, "template": setDraft}},
		toolCall{"check", map[string]any{"parser": propSet, "template": setDraft}},
		toolCall{"parse", map[string]any{"parser": propSet, "inputs": map[string]any{"device": "hostname lab-rtr9\n", "neighbors": ""}}},
	)
	return append(calls,
		toolCall{"list_parsers", nil},
		toolCall{"run_tests", nil},
		toolCall{"read_parser", map[string]any{"parser": sampleID}},
		toolCall{"parse", map[string]any{"parser": propDir, "sample": sampleName}},
		toolCall{"parse", map[string]any{"parser": propDir, "sample": sampleName, "template": draft}},
		toolCall{"check", map[string]any{"parser": propDir, "template": draft}},
		toolCall{"parse", map[string]any{"parser": propOther, "sample": "other-1"}},
		toolCall{"parse", map[string]any{"parser": propDir, "text": "hostname lab-rtr9\n"}},
	)
}

// checkSeed builds one seed's library, makes every call under
// --anonymize with a key made from the seed, and fails on a reply holding
// a planted value in any case. It returns whether the device parser, and
// the multi-input parser's set, were served.
//
// When nothing unanonymizable was planted in the device parser, read_parser
// must serve it with its sample, not withheld. A host name whose fake is
// itself (planted on every fourth seed) is refused, so the samples holding
// it are withheld then, and the rest of the library is still served
// (#532).
func checkSeed(t *testing.T, seed int64) (served, setServed bool) {
	t.Helper()
	isolateConfig(t)
	root, v, where, clean, setClean := propLibrary(t, seed)
	sampleName := "edge-1"
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(propDir), "samples", v["hostname"]+".txt")); err == nil {
		sampleName = v["hostname"]
	}
	enc, err := guard.EncodeKey(propKey(seed))
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := run(t, root, "anonymize", "key", "import", keyFile); res.code != 0 {
		t.Fatalf("key import: %+v", res)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for i, c := range propCalls(sampleName) {
		res := call(t, cs, c.tool, c.args)
		if i == 0 {
			// Served with its sample: a withheld sample leaves "samples"
			// empty.
			samples, _ := res.data["samples"].([]any)
			served = !res.isError && strings.Contains(res.text, `"template"`) && len(samples) > 0
		}
		if i == 0 && os.Getenv("GOTTP_ANON_DEBUG") != "" {
			t.Logf("SEED %d clean=%v served=%v withheld=%v planted=%s", seed, clean, served, strings.Contains(res.text, `"withheld"`), strings.Join(where, "; "))
		}
		if i == 0 && served && slices.Contains(where, "self-fake hostname") {
			// A re-rolled fake is some other value's fake under the same
			// key, so two parsers anonymized apart could share it.
			t.Errorf("seed %d: the device parser's host name %q fakes to itself, but read_parser serves it under another fake:\n%s", seed, v["hostname"], res.text)
		}
		if c.tool == "list_parsers" && slices.Contains(where, "self-fake hostname") && res.isError && strings.Contains(res.text, mcpserver.SelfCheckMessage) {
			// #532: a self-fake withholds the samples holding it; the rest
			// of the library is still served.
			t.Errorf("seed %d: a self-fake host name fails the whole anonymized copy:\n%s", seed, res.text)
		}
		if i == 0 && clean && (!served || strings.Contains(res.text, `"withheld"`) || !strings.Contains(res.text, " uptime")) {
			t.Errorf("seed %d: nothing unanonymizable was planted in %s (planted: %s), but read_parser doesn't serve it whole:\n%s", seed, propDir, strings.Join(where, "; "), res.text)
		}
		if os.Getenv("GOTTP_ANON_DEBUG") != "" {
			_, first, _ := strings.Cut(res.text, "\n")
			first, _, _ = strings.Cut(first, "\n{")
			if len(first) > 160 {
				first = first[:160]
			}
			t.Logf("%s %v error=%v %s", c.tool, c.args, res.isError, strings.ReplaceAll(first, "\n", " | "))
		}
		if c.tool == "read_parser" && c.args["parser"] == propSet {
			setServed = checkSetServed(t, seed, res, v, setClean, where)
		}
		text := strings.ToLower(replyNoise.ReplaceAllString(res.text, ""))
		for _, k := range sortedKeys(v) {
			if strings.Contains(text, strings.ToLower(v[k])) {
				t.Errorf("seed %d: %s %v holds the %s value %q (planted: %s):\n%s", seed, c.tool, c.args, k, v[k], strings.Join(where, "; "), res.text)
			}
		}
	}
	return served, setServed
}

// checkSetServed checks read_parser's reply on the multi-input parser:
// when nothing unanonymizable was planted in it, its set is served, and
// the host name in both captures has one fake. It returns whether the set
// was served.
func checkSetServed(t *testing.T, seed int64, res toolResult, v propValues, setClean bool, where []string) bool {
	t.Helper()
	var samples []any
	if !res.isError {
		samples, _ = res.data["samples"].([]any)
	}
	if len(samples) == 0 {
		if setClean {
			t.Errorf("seed %d: nothing unanonymizable was planted in %s (planted: %s), but read_parser doesn't serve its set:\n%s", seed, propSet, strings.Join(where, "; "), res.text)
		}
		return false
	}
	inputs, _ := samples[0].(map[string]any)["inputs"].(map[string]any)
	dev, _ := inputs["device"].(string)
	nb, _ := inputs["neighbors"].(string)
	_, afterHost, _ := strings.Cut(dev, "\nhostname ")
	fake, _, _ := strings.Cut(afterHost, "\n")
	if fake == "" || !strings.HasSuffix(nb, "\npeer-host "+fake+"\n") {
		t.Errorf("seed %d: the host name has no one fake (%q) across the set's captures:\n%s", seed, fake, res.text)
	}
	return true
}

func sortedKeys(m propValues) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestMCPAnonymizeProperty(t *testing.T) {
	n := 12
	if s := os.Getenv("GOTTP_ANON_SEEDS"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			n = v
		}
	}
	served, setServed, selfFake := 0, 0, 0
	for seed := int64(1); seed <= int64(n); seed++ {
		if _, ok := selfFakeHost(rand.New(rand.NewSource(seed)), propKey(seed)); ok && seed%4 == 0 {
			selfFake++
		}
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			d, s := checkSeed(t, seed)
			if d {
				served++
			}
			if s {
				setServed++
			}
		})
	}
	// The seeds must reach the served path too, or the test proves
	// nothing about anonymized replies.
	if served < max(2, n/3) {
		t.Errorf("the device parser was served on %d of %d seeds, want %d at least", served, n, max(2, n/3))
	}
	if setServed < max(2, n/3) {
		t.Errorf("the multi-input parser's set was served on %d of %d seeds, want %d at least", setServed, n, max(2, n/3))
	}
	if selfFake == 0 && n >= 12 {
		t.Errorf("no seed plants a host name whose fake is itself (does the anonymizer re-roll such a fake?)")
	}
}

func FuzzMCPAnonymizeProperty(f *testing.F) {
	for seed := int64(1); seed <= 4; seed++ {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed int64) { checkSeed(t, seed) })
}
