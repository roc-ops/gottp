package library_test

import (
	"bytes"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

const libraryYAML = `format_version: 1
id: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69
name: example-parsers
description: Invented parsers for tests.
schema:
  namespace_base: urn:example:parsers
`

const templateText = "<group name=\"interfaces\">\n{{ name }} {{ ip }} {{ status }}\n</group>\n"

// parserSpec is one parser of a fixture library: the command stem in a
// software version's list, with template 1 and at most one sample.
type parserSpec struct {
	dir                   string // the parser id: <platform>/<software_version>/<command_stem>
	platform, version     string
	command, stem         string
	sampleVersion, source string
}

func (p parserSpec) parts() (plat, folder, stem string) {
	parts := strings.Split(p.dir, "/")
	return parts[0], parts[1], parts[2]
}

// commandDir is the parser's command folder.
func (p parserSpec) commandDir() string {
	plat, _, stem := p.parts()
	return plat + "/commands/" + stem
}

// commandYAML is the command.yaml of a command with the one parser p.
func commandYAML(p parserSpec) string {
	_, folder, _ := p.parts()
	s := "command: " + p.command + "\n" +
		"command_stem: " + p.stem + "\n"
	if p.source != "" {
		s += "samples:\n  " + folder + ":\n    edge-1:\n      software_version: " + q(p.sampleVersion) + "\n      version_source: " + p.source + "\n"
		if p.source == "evidence" {
			s += "      version_evidence: evidence/edge-1.txt\n"
		}
	}
	return s
}

const templatesYAML = "templates:\n  1:\n    provenance:\n      generator: human\n      gottp_version: v0.3.0\n"

// q quotes a value YAML would read as a number, as the layout's files must.
func q(v string) string {
	if numericRe.MatchString(v) {
		return `"` + v + `"`
	}
	return v
}

var numericRe = regexp.MustCompile(`^[0-9.]+$`)

// addParser adds a command with one template, and names it in its software
// version's list (made when missing).
func addParser(f fstest.MapFS, p parserSpec) {
	plat, folder, _ := p.parts()
	cdir := p.commandDir()
	if _, ok := f[cdir+"/command.yaml"]; ok {
		panic("fixture: command " + cdir + " exists already")
	}
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte(commandYAML(p))}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte(templateText)}
	if p.source != "" {
		sv := folder
		f[cdir+"/samples/"+sv+"/edge-1.txt"] = &fstest.MapFile{Data: []byte("Gi0/0 192.0.2.1 up\nGi0/1 2001:db8::1 down\n")}
		f[cdir+"/expected/"+sv+"/edge-1.json"] = &fstest.MapFile{Data: []byte(`[{"interfaces":[]}]` + "\n")}
		if p.source == "evidence" {
			f[cdir+"/evidence/"+sv+"/edge-1.txt"] = &fstest.MapFile{Data: []byte("Example OS Software, Version " + p.sampleVersion + "\nuptime is 3 days\n")}
		}
	}
	addToList(f, plat, folder, p.version, p.stem, "{template: 1}")
}

// addToList names a command in a version list, making the list when it is
// missing.
func addToList(f fstest.MapFS, plat, folder, version, stem, entry string) {
	list := plat + "/versions/" + folder + ".yaml"
	if _, ok := f[list]; !ok {
		f[list] = &fstest.MapFile{Data: []byte("software_version: " + q(version) + "\ncommands:\n")}
	}
	f[list] = &fstest.MapFile{Data: append(f[list].Data, []byte("  "+stem+": "+entry+"\n")...)}
}

// goodLibrary has two platforms, three software versions (one "unknown")
// and four parsers, plus the files a library may hold besides parsers.
func goodLibrary() fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":                        {Data: []byte(libraryYAML)},
		"guard.yaml":                          {Data: []byte("accepted: []\n")},
		"README.md":                           {Data: []byte("# Example parsers\n")},
		".git/HEAD":                           {Data: []byte("ref: refs/heads/main\n")},
		".gitignore":                          {Data: []byte("*.zip\n")},
		"example-os/platform.yaml":            {Data: []byte("platform: Example OS\ndisplay_name: Example OS (invented)\nschema:\n  namespace_base: urn:example:os\n")},
		"example-os/NOTES.md":                 {Data: []byte("notes\n")},
		"other-os/platform.yaml":              {Data: []byte("platform: Other-OS\n")},
		"other-os/commands/show-arp/USE.md":   {Data: []byte("usage\n")},
		"example-os/versions/.keep":           {Data: nil},
		"example-os/commands/.DS_Store":       {Data: nil},
		"example-os/commands/show-clock/x.md": {Data: []byte("clock notes\n")},
	}
	addParser(f, parserSpec{"example-os/1-2-3-a/show-interfaces-brief", "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "1.2(3)A", "evidence"})
	addParser(f, parserSpec{"example-os/1-2-3-a/show-version", "Example OS", "1.2(3)A", "show version", "show-version", "", ""})
	addParser(f, parserSpec{"example-os/unknown/show-clock", "Example OS", "unknown", "show clock", "show-clock", "unknown", "unknown"})
	addParser(f, parserSpec{"other-os/9-0/show-arp", "Other-OS", "9.0", "show arp", "show-arp", "9.0", "asserted"})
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

// placeView writes files given as a parser folder of the library's view
// (library.View: "<platform>/<software_version>/<command_stem>/...") into
// the library f, arranged by command, as the steps that write a parser do
// (library.Writeback).
func placeView(f fstest.MapFS, files ...parser.File) {
	real, err := library.Writeback(f, files, library.WritebackOptions{InMemory: true})
	if err != nil {
		panic("fixture: " + err.Error())
	}
	for _, r := range real {
		f[r.Path] = &fstest.MapFile{Data: r.Data}
	}
}

// viewFile returns a file of f's view.
func viewFile(f fstest.MapFS, p string) []byte {
	lib, _ := library.Load(f)
	data, err := fs.ReadFile(lib.View(), p)
	if err != nil {
		panic("fixture: " + err.Error())
	}
	return data
}

// replaceInView edits a file of f's view, such as a parser's manifest.yaml,
// and writes it back into f.
func replaceInView(f fstest.MapFS, p, old, new string) {
	s := string(viewFile(f, p))
	if !strings.Contains(s, old) {
		panic("fixture edit " + old + " doesn't apply to " + p + ":\n" + s)
	}
	placeView(f, parser.File{Path: p, Data: []byte(strings.Replace(s, old, new, 1))})
}

// realPath is the library file a path of f's view comes from.
func realPath(f fstest.MapFS, p string) string {
	lib, _ := library.Load(f)
	return lib.RealPath(p)
}

// removeParser takes the parser id dir out of f: its command leaves its
// software version's list, and that version's samples, approved outputs,
// version evidence and sample entries go. Its template and revision stay.
func removeParser(f fstest.MapFS, dir string) {
	parts := strings.Split(dir, "/")
	plat, folder, stem := parts[0], parts[1], parts[2]
	list := plat + "/versions/" + folder + ".yaml"
	if mf, ok := f[list]; ok {
		vl, err := library.ParseVersionList(mf.Data)
		if err != nil {
			panic("fixture: " + err.Error())
		}
		delete(vl.Commands, stem)
		f[list] = &fstest.MapFile{Data: encodeYAML(vl)}
	}
	cdir := plat + "/commands/" + stem
	for _, sub := range []string{"samples", "expected", "evidence"} {
		for k := range f {
			if strings.HasPrefix(k, cdir+"/"+sub+"/"+folder+"/") {
				delete(f, k)
			}
		}
	}
	if mf, ok := f[cdir+"/command.yaml"]; ok {
		c, err := library.ParseCommandConfig(mf.Data)
		if err != nil {
			panic("fixture: " + err.Error())
		}
		delete(c.Samples, folder)
		if len(c.Samples) == 0 {
			c.Samples = nil
		}
		f[cdir+"/command.yaml"] = &fstest.MapFile{Data: encodeYAML(c)}
	}
}

// removeVersion takes every parser of a software version out of f, and
// its version list.
func removeVersion(f fstest.MapFS, plat, folder string) {
	lib, _ := library.Load(f)
	for _, p := range lib.Parsers {
		if strings.HasPrefix(p.Dir, plat+"/"+folder+"/") {
			removeParser(f, p.Dir)
		}
	}
	delete(f, plat+"/versions/"+folder+".yaml")
}

func encodeYAML(v any) []byte {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	enc.Close()
	return buf.Bytes()
}

// placeAll writes the files of v, given as parser folders of the view,
// into the library f (placeView).
func placeAll(f, v fstest.MapFS) {
	var files []parser.File
	for _, k := range sortedFiles(v) {
		files = append(files, parser.File{Path: k, Data: v[k].Data})
	}
	placeView(f, files...)
}

func sortedFiles(v fstest.MapFS) []string {
	var out []string
	for k := range v {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// loadView loads the parser id dir from the library f, as put together in
// its view.
func loadView(f fs.FS, dir string) (*parser.Parser, error) {
	lib, lerr := library.Load(f)
	p, err := parser.Load(lib.View(), dir)
	if err != nil && lerr != nil {
		return nil, lerr
	}
	return p, err
}
