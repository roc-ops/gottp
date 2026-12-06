package library_test

import (
	"regexp"
	"strings"
	"testing/fstest"
)

const libraryYAML = `format_version: 1
id: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69
name: example-parsers
description: Invented parsers for tests.
schema:
  namespace_base: urn:example:parsers
`

const templateText = "<group name=\"interfaces\">\n{{ name }} {{ ip }} {{ status }}\n</group>\n"

type parserSpec struct {
	dir                   string // library-relative parser folder
	platform, version     string
	command, stem         string
	sampleVersion, source string
}

func manifest(p parserSpec) string {
	s := "format_version: 1\n" +
		"platform: " + p.platform + "\n" +
		"software_version: " + q(p.version) + "\n" +
		"command: " + p.command + "\n" +
		"command_stem: " + p.stem + "\n" +
		"provenance:\n  generator: human\n  gottp_version: v0.3.0\n"
	if p.source != "" {
		s += "samples:\n  edge-1:\n    software_version: " + q(p.sampleVersion) + "\n    version_source: " + p.source + "\n"
		if p.source == "evidence" {
			s += "    version_evidence: evidence/edge-1.txt\n"
		}
	}
	return s
}

// q quotes a value YAML would read as a number, as manifests must.
func q(v string) string {
	if numericRe.MatchString(v) {
		return `"` + v + `"`
	}
	return v
}

var numericRe = regexp.MustCompile(`^[0-9.]+$`)

func addParser(f fstest.MapFS, p parserSpec) {
	f[p.dir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(manifest(p))}
	f[p.dir+"/template.ttp"] = &fstest.MapFile{Data: []byte(templateText)}
	if p.source != "" {
		f[p.dir+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("Gi0/0 192.0.2.1 up\nGi0/1 2001:db8::1 down\n")}
		f[p.dir+"/expected/edge-1.json"] = &fstest.MapFile{Data: []byte(`[{"interfaces":[]}]` + "\n")}
		if p.source == "evidence" {
			f[p.dir+"/evidence/edge-1.txt"] = &fstest.MapFile{Data: []byte("Example OS Software, Version " + p.sampleVersion + "\nuptime is 3 days\n")}
		}
	}
}

// goodLibrary has two platforms, three software versions (one "unknown")
// and four parsers, plus the files a library may hold besides parsers.
func goodLibrary() fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":                 {Data: []byte(libraryYAML)},
		"guard.yaml":                   {Data: []byte("accepted: []\n")},
		"README.md":                    {Data: []byte("# Example parsers\n")},
		".git/HEAD":                    {Data: []byte("ref: refs/heads/main\n")},
		".gitignore":                   {Data: []byte("*.zip\n")},
		"example-os/platform.yaml":     {Data: []byte("platform: Example OS\ndisplay_name: Example OS (invented)\nschema:\n  namespace_base: urn:example:os\n")},
		"example-os/NOTES.md":          {Data: []byte("notes\n")},
		"example-os/unknown/.keep":     {Data: nil},
		"other-os/platform.yaml":       {Data: []byte("platform: Other-OS\n")},
		"other-os/9-0/show-arp/USE.md": {Data: []byte("usage\n")},
	}
	addParser(f, parserSpec{"example-os/1-2-3-a/show-interfaces-brief", "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "1.2(3)A", "evidence"})
	addParser(f, parserSpec{"example-os/1-2-3-a/show-version", "Example OS", "1.2(3)A", "show version", "show-version", "", ""})
	addParser(f, parserSpec{"example-os/unknown/show-clock", "Example OS", "unknown", "show clock", "show-clock", "unknown", "unknown"})
	addParser(f, parserSpec{"other-os/9-0/show-arp", "Other-OS", "9.0", "show arp", "show-arp", "9.1", "asserted"})
	return f
}

func replaceIn(f fstest.MapFS, file, old, new string) {
	s := string(f[file].Data)
	if !strings.Contains(s, old) {
		panic("fixture edit " + old + " doesn't apply to " + file)
	}
	f[file] = &fstest.MapFile{Data: []byte(strings.Replace(s, old, new, 1))}
}

// moveDir renames every file under from/ to under to/.
func moveDir(f fstest.MapFS, from, to string) {
	for k, v := range f {
		if rest, ok := strings.CutPrefix(k, from+"/"); ok {
			delete(f, k)
			f[to+"/"+rest] = v
		}
	}
}
