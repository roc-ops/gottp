package library

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// assembly is a library arranged by command (ADR 0005), put together in
// memory as one parser folder per software version and command: the
// parser that version's list names, checked like any parser folder.
//
// Its view is a library in the shape the parser package reads:
// library.yaml, the root guard.yaml, each platform.yaml, a folder
// <platform>/<software_version>/ for each version list, and in it a
// parser folder <command_stem>/ for each command the list names
// (manifest.yaml, template.ttp, schema.yang, guard.yaml, samples/,
// expected/, evidence/). A parser's id, "<platform>/<software_version>/
// <command_stem>", is its view folder.
//
// The view is in memory only: no library stores it. Paths into it are
// mapped back to the library's own files (realPath) wherever a person sees
// them, and writes to it are mapped back by Writeback.
type assembly struct {
	fsys     fs.FS
	view     fstest.MapFS
	problems []*parser.Problem
	warnings []parser.Problem
	// platforms are the platform folders, sorted; platform maps a folder
	// to its platform (the folder name when platform.yaml is broken).
	platforms []string
	platform  map[string]string
	// commands are by "<platform>/<command_stem>".
	commands map[string]*commandFolder
	// lists are by "<platform>/<software_version folder>".
	lists map[string]*versionListFile
	// parsers are the assembled parsers, by view folder (their id).
	parsers map[string]*assembledParser
	// broken are the parsers a version list names that couldn't be put
	// together, and brokenView their files as they are, as parser folders
	// (the manifest.yaml is the command's command.yaml): what the sample
	// guard checks them through (guardView). The loader never sees them.
	broken     map[string]*assembledParser
	brokenView fstest.MapFS
	// covered are the library files the view holds a copy (or a
	// translation) of.
	covered map[string]bool
	// modules are the library's standard YANG modules (YANGDir), by file
	// name: the module folder its bound parsers read first.
	modules fstest.MapFS
}

// assembledParser is what one view parser folder was put together from.
type assembledParser struct {
	platform, version, stem string
	// template and schema are the numbers the version list names; schema
	// is 0 when there is none. binding is the number of the binding to a
	// standard model the list names in schema's place, or 0.
	template, schema, binding int
}

func (p *assembledParser) commandDir() string {
	return p.platform + "/" + CommandsDir + "/" + p.stem
}

// commandFolder is one <platform>/commands/<command_stem>/ folder.
type commandFolder struct {
	platform, stem, dir string
	cfg                 *CommandConfig
	templates           *TemplatesConfig
	revisions           *RevisionsConfig
	// bindings is bindings.yaml, or nil when there is none.
	bindings      *BindingsConfig
	templateFiles map[int]bool
	schemaFiles   map[int]bool
	// sampleDirs are the software version folders under samples/,
	// expected/ and evidence/, each with whether it holds anything under
	// samples/.
	sampleDirs map[string]bool
	hasGuard   bool
	// ok is false when the command's own files have a problem: none of
	// its parsers is put together.
	ok bool
}

// versionListFile is one <platform>/versions/<software_version>.yaml.
type versionListFile struct {
	platform, path, folder string
	list                   *VersionList
}

func (a *assembly) fail(p, format string, args ...any) {
	a.problems = append(a.problems, &parser.Problem{Path: p, Message: fmt.Sprintf(format, args...)})
}

func (a *assembly) warn(p, format string, args ...any) {
	a.warnings = append(a.warnings, parser.Problem{Path: p, Message: fmt.Sprintf(format, args...)})
}

// reservedFolders are the folder names of a platform's layout, which no
// software version may clean to (its view folder would clash).
var reservedFolders = map[string]bool{CommandsDir: true, VersionsDir: true}

// assemble reads the library at the root of fsys and puts its parsers
// together. It never fails as a whole: every problem it finds is in
// problems, and every parser it can put together is in the view.
func assemble(fsys fs.FS) *assembly {
	a := &assembly{
		fsys: fsys, view: fstest.MapFS{}, platform: map[string]string{},
		commands: map[string]*commandFolder{}, lists: map[string]*versionListFile{},
		parsers: map[string]*assembledParser{}, covered: map[string]bool{},
		broken: map[string]*assembledParser{}, brokenView: fstest.MapFS{},
		modules: fstest.MapFS{},
	}
	ents, err := fs.ReadDir(fsys, ".")
	if err != nil {
		a.fail(".", "cannot read folder: %v", err)
		return a
	}
	var rootGuard []byte
	for _, e := range ents {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case e.IsDir() && name == YANGDir:
			a.loadModules()
		case e.IsDir():
			a.platforms = append(a.platforms, name)
		case name == GuardFile && e.Type().IsRegular():
			data, err := fs.ReadFile(fsys, name)
			if err != nil {
				a.fail(name, "cannot read: %v", err)
				continue
			}
			rootGuard = data
			a.covered[name] = true
		default:
			a.copyEntry(name, name, e)
		}
	}
	sort.Strings(a.platforms)
	for _, p := range a.platforms {
		a.loadPlatform(p)
	}
	a.checkPins()
	if rootGuard != nil {
		a.view[GuardFile] = &fstest.MapFile{Data: a.rootGuardView(rootGuard), Mode: 0o644}
	}
	return a
}

// moduleFileRe is a standard module's file name in the library's yang/
// folder: "<module>@<revision>.yang".
var moduleFileRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*@[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])\.yang$`)

// loadModules reads the library's standard YANG modules (YANGDir): a flat
// folder of "<module>@<revision>.yang" files. They aren't checked as
// YANG here: a binding pins each by its SHA-256, and gate 2 checks what
// it pins. The folder is never a platform: no platform may clean to its
// name.
func (a *assembly) loadModules() {
	for _, e := range a.entries(YANGDir) {
		p := YANGDir + "/" + e.Name()
		if e.IsDir() || !moduleFileRe.MatchString(e.Name()) {
			a.fail(p, "unexpected %s in %s/: the library's standard YANG modules are flat files <module>@<revision>.yang (and %q is no platform's folder name)", kindOf(e), YANGDir, YANGDir)
			continue
		}
		if data := a.read(p); data != nil {
			a.modules[e.Name()] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
	}
}

// copyEntry copies one library entry into the view at to, keeping a
// non-regular entry as one so the loader reports it.
func (a *assembly) copyEntry(from, to string, e fs.DirEntry) {
	switch {
	case e.IsDir():
		a.view[to] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	case !e.Type().IsRegular():
		a.view[to] = &fstest.MapFile{Mode: e.Type()}
	default:
		data, err := fs.ReadFile(a.fsys, from)
		if err != nil {
			a.fail(from, "cannot read: %v", err)
			return
		}
		a.view[to] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	a.covered[from] = true
}

// copyTree copies the folder from, and everything under it, into the
// view at to.
func (a *assembly) copyTree(from, to string) {
	a.view[to] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	ents, err := fs.ReadDir(a.fsys, from)
	if err != nil {
		a.fail(from, "cannot read folder: %v", err)
		return
	}
	for _, e := range ents {
		f, t := from+"/"+e.Name(), to+"/"+e.Name()
		if e.IsDir() {
			a.copyTree(f, t)
			continue
		}
		a.copyEntry(f, t, e)
	}
}

func (a *assembly) loadPlatform(dir string) {
	a.view[dir] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	a.platform[dir] = dir
	ents, err := fs.ReadDir(a.fsys, dir)
	if err != nil {
		a.fail(dir, "cannot read folder: %v", err)
		return
	}
	var hasCommands, hasVersions bool
	for _, e := range ents {
		name, p := e.Name(), dir+"/"+e.Name()
		switch {
		case parser.Ignored(name, e.IsDir()) && (e.IsDir() || strings.HasPrefix(name, ".") || e.Type().IsRegular()):
		case e.IsDir() && name == CommandsDir:
			hasCommands = true
		case e.IsDir() && name == VersionsDir:
			hasVersions = true
		case e.IsDir():
			a.fail(p, "unexpected folder in a platform folder (expected %s, %s/ and %s/): a folder per software version is the layout before ADR 0005, which this gottp no longer reads", PlatformFile, CommandsDir, VersionsDir)
		default:
			// platform.yaml, and anything the loader refuses there.
			a.copyEntry(p, p, e)
			if name == PlatformFile && e.Type().IsRegular() {
				if c, err := ParsePlatformConfig(a.view[p].Data); err == nil {
					a.platform[dir] = c.Platform
				}
			}
		}
	}
	if hasCommands {
		a.loadCommands(dir)
	}
	if hasVersions {
		a.loadVersions(dir)
	}
	a.assemblePlatform(dir)
}

func (a *assembly) loadCommands(plat string) {
	dir := plat + "/" + CommandsDir
	ents, err := fs.ReadDir(a.fsys, dir)
	if err != nil {
		a.fail(dir, "cannot read folder: %v", err)
		return
	}
	for _, e := range ents {
		name, p := e.Name(), dir+"/"+e.Name()
		switch {
		case parser.Ignored(name, e.IsDir()) && (e.IsDir() || strings.HasPrefix(name, ".") || e.Type().IsRegular()):
		case !e.IsDir():
			a.fail(p, "unexpected file in %s/ (expected one folder per command)", CommandsDir)
		case parser.CleanName(name) != name:
			a.fail(p, "folder name %q is not a cleaned name (should be %q); command folders are named by the cleanup rule", name, parser.CleanName(name))
		default:
			a.loadCommand(plat, name)
		}
	}
}

// entries lists a folder of the library, leaving out ignored names and
// reporting what isn't a folder or a regular file.
func (a *assembly) entries(dir string) []fs.DirEntry {
	ents, err := fs.ReadDir(a.fsys, dir)
	if err != nil {
		a.fail(dir, "cannot read folder: %v", err)
		return nil
	}
	var out []fs.DirEntry
	for _, e := range ents {
		if parser.Ignored(e.Name(), e.IsDir()) && (e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Type().IsRegular()) {
			continue
		}
		if !e.IsDir() && !e.Type().IsRegular() {
			a.fail(dir+"/"+e.Name(), "not a regular file (symlinks and special files are not allowed)")
			continue
		}
		out = append(out, e)
	}
	return out
}

func (a *assembly) read(p string) []byte {
	data, err := fs.ReadFile(a.fsys, p)
	if err != nil {
		a.fail(p, "cannot read: %v", err)
		return nil
	}
	return data
}

func (a *assembly) loadCommand(plat, stem string) {
	dir := plat + "/" + CommandsDir + "/" + stem
	c := &commandFolder{platform: plat, stem: stem, dir: dir, templateFiles: map[int]bool{}, schemaFiles: map[int]bool{}, sampleDirs: map[string]bool{}}
	a.commands[plat+"/"+stem] = c
	before := len(a.problems)
	var cfgData, tmplData, revData, bindData []byte
	var hasCfg, hasTmpl bool
	for _, e := range a.entries(dir) {
		name, p := e.Name(), dir+"/"+e.Name()
		switch {
		case !e.IsDir() && name == CommandFile:
			hasCfg = true
			cfgData = a.read(p)
		case !e.IsDir() && name == TemplatesFile:
			hasTmpl = true
			tmplData = a.read(p)
		case !e.IsDir() && name == RevisionsFile:
			revData = a.read(p)
		case !e.IsDir() && name == BindingsFile:
			bindData = a.read(p)
		case !e.IsDir() && name == GuardFile:
			c.hasGuard = true
		case e.IsDir() && name == TemplatesDir:
			a.numbered(p, ".ttp", "a template is templates/<n>.ttp, numbered from 1", c.templateFiles)
		case e.IsDir() && name == SchemaDir:
			a.numbered(p, ".yang", "a schema revision is schema/<n>.yang, numbered from 1", c.schemaFiles)
		case e.IsDir() && (name == parser.SamplesDir || name == parser.ExpectedDir || name == parser.EvidenceDir):
			a.versionFolders(c, name)
		case e.IsDir():
			a.fail(p, "unexpected folder in a command folder (expected %s/, %s/, %s/, %s/, %s/)", TemplatesDir, SchemaDir, parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir)
		default:
			a.fail(p, "unexpected file in a command folder (expected %s, %s, %s, %s, %s)", CommandFile, TemplatesFile, RevisionsFile, BindingsFile, GuardFile)
		}
	}
	cfgPath, tmplPath, revPath := dir+"/"+CommandFile, dir+"/"+TemplatesFile, dir+"/"+RevisionsFile
	if !hasCfg {
		a.fail(cfgPath, "missing: every command folder needs %s", CommandFile)
	} else if cfgData == nil {
	} else if cfg, err := ParseCommandConfig(cfgData); err != nil {
		a.fail(cfgPath, "%v", err)
	} else if cfg.CommandStem != stem {
		a.fail(cfgPath, "folder name %q should be %q, the command_stem in %s", stem, cfg.CommandStem, CommandFile)
	} else if err := checkCommand(cfg); err != nil {
		a.fail(cfgPath, "%v", err)
	} else {
		c.cfg = cfg
	}
	if !hasTmpl {
		a.fail(tmplPath, "missing: every command folder needs %s", TemplatesFile)
	} else if tmplData == nil {
	} else if t, err := ParseTemplatesConfig(tmplData); err != nil {
		a.fail(tmplPath, "%v", err)
	} else {
		c.templates = t
	}
	if revData != nil {
		if r, err := ParseRevisionsConfig(revData); err != nil {
			a.fail(revPath, "%v", err)
		} else {
			c.revisions = r
		}
	}
	if bindData != nil {
		if b, err := ParseBindingsConfig(bindData); err != nil {
			a.fail(dir+"/"+BindingsFile, "%v", err)
		} else {
			c.bindings = b
			ns := sortedNumbers(b.Bindings)
			for i, n := range ns {
				for _, m := range ns[i+1:] {
					if parser.SameBinding(b.Bindings[n].Modules, b.Bindings[m].Modules) {
						a.warn(dir+"/"+BindingsFile, "bindings %d and %d pin the same modules: one is enough. Point the software versions on %d at %d (a binding number is never removed or reused, so %d stays, unused)", n, m, m, n, m)
					}
				}
			}
		}
	}
	a.checkNumbers(c)
	if c.cfg != nil && c.templates != nil {
		for _, n := range sortedNumbers(c.templates.Templates) {
			if err := checkProvenance(c.cfg, c.templates.Templates[n].Provenance); err != nil {
				a.fail(tmplPath, "templates.%d.%v", n, err)
			}
		}
	}
	if c.cfg != nil {
		for _, v := range sortedNames(c.cfg.Samples) {
			for _, name := range sortedNames(c.cfg.Samples[v]) {
				sv := c.cfg.Samples[v][name].SoftwareVersion
				if want := parser.CleanName(sv); want != v {
					a.fail(cfgPath, "samples.%s.%s: the sample's folder %s disagrees with its software_version %q, which cleans to %q", v, name, v, sv, want)
				}
			}
		}
	}
	c.ok = len(a.problems) == before
}

// numbered records the files <n><ext> of a templates/ or schema/ folder.
func (a *assembly) numbered(dir, ext, rule string, found map[int]bool) {
	for _, e := range a.entries(dir) {
		p := dir + "/" + e.Name()
		n := numberedFile(e.Name(), ext)
		if e.IsDir() || n == 0 {
			a.fail(p, "unexpected %s: %s", kindOf(e), rule)
			continue
		}
		found[n] = true
	}
}

func kindOf(e fs.DirEntry) string {
	if e.IsDir() {
		return "folder"
	}
	return "file"
}

// versionFolders records the software version folders of a command's
// samples/, expected/ or evidence/ folder.
func (a *assembly) versionFolders(c *commandFolder, sub string) {
	dir := c.dir + "/" + sub
	for _, e := range a.entries(dir) {
		p := dir + "/" + e.Name()
		switch {
		case !e.IsDir():
			a.fail(p, "unexpected file: %s/ holds one folder per software version (%s/<software_version>/)", sub, sub)
		case parser.CleanName(e.Name()) != e.Name():
			a.fail(p, "folder name %q is not a cleaned name (should be %q); software version folders are named by the cleanup rule", e.Name(), parser.CleanName(e.Name()))
		default:
			has := c.sampleDirs[e.Name()]
			if sub == parser.SamplesDir {
				ents, _ := fs.ReadDir(a.fsys, p)
				has = has || len(ents) > 0
			}
			c.sampleDirs[e.Name()] = has
		}
	}
}

// checkNumbers checks that templates.yaml and schema.yaml name exactly the
// files there are, and that no published revision has changed.
func (a *assembly) checkNumbers(c *commandFolder) {
	tmplPath, revPath := c.dir+"/"+TemplatesFile, c.dir+"/"+RevisionsFile
	if c.templates != nil {
		for _, n := range sortedNumbers(c.templates.Templates) {
			if !c.templateFiles[n] {
				a.fail(tmplPath, "templates.%d: %s/%s/%d.ttp not found", n, c.dir, TemplatesDir, n)
			}
			if s := c.templates.Templates[n].Schema; s != 0 && !c.schemaFiles[s] {
				a.fail(tmplPath, "templates.%d.schema: revision %d doesn't exist (%s/%s/%d.yang not found)", n, s, c.dir, SchemaDir, s)
			}
		}
		for _, n := range sortedNumbers(c.templateFiles) {
			if _, ok := c.templates.Templates[n]; !ok {
				a.fail(fmt.Sprintf("%s/%s/%d.ttp", c.dir, TemplatesDir, n), "template has no entry under templates in %s", TemplatesFile)
			}
		}
	}
	if c.revisions == nil {
		return
	}
	next := 1
	for n := range c.schemaFiles {
		next = max(next, n+1)
	}
	for n := range c.revisions.Revisions {
		next = max(next, n+1)
	}
	for _, n := range sortedNumbers(c.revisions.Drafts) {
		if !c.schemaFiles[n] {
			a.fail(revPath, "drafts.%d: %s/%s/%d.yang not found", n, c.dir, SchemaDir, n)
		}
		if b := c.revisions.Drafts[n].BasedOn; !c.schemaFiles[b] {
			a.fail(revPath, "drafts.%d.based_on: revision %d doesn't exist (%s/%s/%d.yang not found)", n, b, c.dir, SchemaDir, b)
		}
	}
	for _, n := range sortedNumbers(c.revisions.Revisions) {
		r := c.revisions.Revisions[n]
		file := fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, n)
		if r.BasedOn != 0 && !c.schemaFiles[r.BasedOn] {
			a.fail(revPath, "revisions.%d.based_on: revision %d doesn't exist (%s/%s/%d.yang not found)", n, r.BasedOn, c.dir, SchemaDir, r.BasedOn)
		}
		if !c.schemaFiles[n] {
			a.fail(revPath, "revisions.%d: %s not found: a published revision is never removed", n, file)
			continue
		}
		data, err := fs.ReadFile(a.fsys, file)
		if err != nil {
			a.fail(file, "cannot read: %v", err)
			continue
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != r.SHA256 {
			a.fail(file, "revision %d was published on %s and has changed since (its sha256 no longer matches %s): a published revision never changes. Save the change as revision %d (%s/%d.yang) and point the version lists that need it there", n, r.Date, RevisionsFile, next, SchemaDir, next)
		}
	}
}

func (a *assembly) loadVersions(plat string) {
	dir := plat + "/" + VersionsDir
	for _, e := range a.entries(dir) {
		name, p := e.Name(), dir+"/"+e.Name()
		stem, ok := strings.CutSuffix(name, ".yaml")
		if e.IsDir() || !ok || stem == "" {
			a.fail(p, "unexpected %s: a version list is %s/<software_version>.yaml", kindOf(e), VersionsDir)
			continue
		}
		data := a.read(p)
		if data == nil {
			continue
		}
		v, err := ParseVersionList(data)
		if err != nil {
			a.fail(p, "%v", err)
			continue
		}
		switch want := parser.CleanName(v.SoftwareVersion); {
		case want != stem:
			a.fail(p, "file name %q should be %q, the cleaned form of software_version %q", name, want+".yaml", v.SoftwareVersion)
			continue
		case reservedFolders[want]:
			a.fail(p, "software_version %q cleans to %q, a folder name the library layout reserves", v.SoftwareVersion, want)
			continue
		}
		a.lists[plat+"/"+stem] = &versionListFile{platform: plat, path: p, folder: stem, list: v}
	}
}

// assemblePlatform puts together the parser each version list names, and
// checks the platform's commands and lists against each other.
func (a *assembly) assemblePlatform(plat string) {
	var lists []*versionListFile
	for _, l := range a.lists {
		if l.platform == plat {
			lists = append(lists, l)
		}
	}
	sort.Slice(lists, func(i, j int) bool { return lists[i].folder < lists[j].folder })
	var cmds []*commandFolder
	for _, c := range a.commands {
		if c.platform == plat {
			cmds = append(cmds, c)
		}
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].stem < cmds[j].stem })

	for _, l := range lists {
		a.view[plat+"/"+l.folder] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
		for _, stem := range sortedNames(l.list.Commands) {
			vc := l.list.Commands[stem]
			c := a.commands[plat+"/"+stem]
			if c == nil {
				a.fail(l.path, "commands.%s: no such command (%s/%s/%s/ not found)", stem, plat, CommandsDir, stem)
				continue
			}
			if !c.ok {
				a.brokenParser(c, l, vc)
				continue
			}
			before := len(a.problems)
			if !c.templateFiles[vc.Template] {
				a.fail(l.path, "commands.%s.template: template %d doesn't exist (%s/%s/%d.ttp not found)", stem, vc.Template, c.dir, TemplatesDir, vc.Template)
			} else if fills := c.templates.Templates[vc.Template].Schema; fills != vc.Schema {
				a.fail(l.path, "commands.%s: template %d fills %s (%s), but this list names %s", stem, vc.Template, revisionText(fills), TemplatesFile, revisionText(vc.Schema))
			}
			if vc.Schema != 0 && !c.schemaFiles[vc.Schema] {
				a.fail(l.path, "commands.%s.schema: revision %d doesn't exist (%s/%s/%d.yang not found)", stem, vc.Schema, c.dir, SchemaDir, vc.Schema)
			}
			if vc.Binding != 0 {
				if _, ok := c.bindingsOf()[vc.Binding]; !ok {
					a.fail(l.path, "commands.%s.binding: binding %d doesn't exist (no bindings.%d in %s/%s)", stem, vc.Binding, vc.Binding, c.dir, BindingsFile)
				}
			}
			for _, name := range sortedNames(c.cfg.Samples[l.folder]) {
				if sv := c.cfg.Samples[l.folder][name].SoftwareVersion; sv != l.list.SoftwareVersion {
					a.fail(c.dir+"/"+CommandFile, "samples.%s.%s: software_version %q differs from %q in %s, which cleans to the same folder (a collision after cleanup)", l.folder, name, sv, l.list.SoftwareVersion, l.path)
				}
			}
			if len(a.problems) > before {
				a.brokenParser(c, l, vc)
				continue
			}
			a.assembleParser(c, l, vc)
		}
	}

	for _, c := range cmds {
		if !c.ok {
			continue
		}
		versions := map[string]bool{}
		for v := range c.sampleDirs {
			versions[v] = true
		}
		for v := range c.cfg.Samples {
			versions[v] = true
		}
		for _, v := range sortedNames(versions) {
			at := c.dir + "/" + parser.SamplesDir + "/" + v
			if _, ok := c.sampleDirs[v]; !ok {
				at = c.dir + "/" + CommandFile
			}
			l := a.lists[plat+"/"+v]
			switch {
			case l == nil:
				a.fail(at, "%s has samples for software version %s, but there is no version list %s/%s/%s.yaml to name a template for them", c.stem, v, plat, VersionsDir, v)
			case l.list.Commands[c.stem].Template == 0:
				a.fail(at, "%s has samples for software version %s, but %s names no template for %s", c.stem, v, l.path, c.stem)
			}
		}
		// A revision with no samples: no software version that points at
		// it has a sample of the command to check it with.
		for _, n := range sortedNumbers(c.schemaFiles) {
			sampled := false
			for _, l := range lists {
				if vc, ok := l.list.Commands[c.stem]; ok && vc.Schema == n && (c.sampleDirs[l.folder] || len(c.cfg.Samples[l.folder]) > 0) {
					sampled = true
				}
			}
			if !sampled {
				a.warn(fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, n), "revision %d has no samples: no software version whose list names it has a sample of %s", n, c.stem)
			}
		}
		// A template no version list names: no software version checks it.
		// One that doesn't even compile is an error.
		for _, n := range sortedNumbers(c.templateFiles) {
			named := false
			for _, l := range lists {
				if vc, ok := l.list.Commands[c.stem]; ok && vc.Template == n {
					named = true
				}
			}
			if named {
				continue
			}
			at := fmt.Sprintf("%s/%s/%d.ttp", c.dir, TemplatesDir, n)
			text, err := fs.ReadFile(a.fsys, at)
			if err != nil {
				a.fail(at, "cannot read: %v", err)
				continue
			}
			if _, err := gottp.CompileTemplateWithOptions(string(text), &gottp.CompileOptions{Sandbox: true}); err != nil {
				a.fail(at, "template %d doesn't compile, and no version list names it, so no software version's check would report it: %v", n, err)
				continue
			}
			a.warn(at, "template %d is unused: no version list names it, so no software version checks it", n)
		}
	}
}

func revisionText(n int) string {
	if n == 0 {
		return "no schema revision"
	}
	return fmt.Sprintf("schema revision %d", n)
}

// assembleParser puts the parser version list l names for command c into
// the view, as the parser folder <platform>/<software_version>/<stem>/.
func (a *assembly) assembleParser(c *commandFolder, l *versionListFile, vc VersionCommand) {
	p := &assembledParser{platform: c.platform, version: l.folder, stem: c.stem, template: vc.Template, schema: vc.Schema, binding: vc.Binding}
	vdir := c.platform + "/" + l.folder + "/" + c.stem
	m := manifestOf(c.cfg, c.templates.Templates[vc.Template].Provenance)
	if vc.Binding != 0 {
		m.Binding = parser.SortedBinding(c.bindingsOf()[vc.Binding].Modules)
		a.covered[c.dir+"/"+BindingsFile] = true
	}
	m.Platform = a.platform[c.platform]
	m.SoftwareVersion = l.list.SoftwareVersion
	if s := c.cfg.Samples[l.folder]; len(s) > 0 {
		m.Samples = s
	}
	data, err := encodeYAML(m)
	if err != nil {
		a.fail(c.dir+"/"+CommandFile, "cannot put the parser for %s together: %v", l.list.SoftwareVersion, err)
		return
	}
	a.parsers[vdir] = p
	a.view[vdir+"/"+parser.ManifestFile] = &fstest.MapFile{Data: data, Mode: 0o644}
	a.covered[c.dir+"/"+CommandFile] = true
	a.covered[c.dir+"/"+TemplatesFile] = true
	tmpl := fmt.Sprintf("%s/%s/%d.ttp", c.dir, TemplatesDir, vc.Template)
	if data := a.read(tmpl); data != nil {
		a.view[vdir+"/"+parser.TemplateFile] = &fstest.MapFile{Data: data, Mode: 0o644}
		a.covered[tmpl] = true
	}
	if vc.Schema != 0 {
		sch := fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, vc.Schema)
		if data := a.read(sch); data != nil {
			a.view[vdir+"/"+parser.SchemaFile] = &fstest.MapFile{Data: data, Mode: 0o644}
			a.covered[sch] = true
		}
	}
	for _, sub := range []string{parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir} {
		from := c.dir + "/" + sub + "/" + l.folder
		if fi, err := fs.Stat(a.fsys, from); err == nil && fi.IsDir() {
			a.copyTree(from, vdir+"/"+sub)
		}
	}
	// A command folder's notes (*.md) are the parser's notes too.
	if ents, err := fs.ReadDir(a.fsys, c.dir); err == nil {
		for _, e := range ents {
			if name := e.Name(); !e.IsDir() && e.Type().IsRegular() && strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ".") {
				a.copyEntry(c.dir+"/"+name, vdir+"/"+name, e)
			}
		}
	}
	if c.hasGuard {
		g := c.dir + "/" + GuardFile
		if data := a.read(g); data != nil {
			a.view[vdir+"/"+parser.GuardFile] = &fstest.MapFile{Data: a.commandGuardView(p, data), Mode: 0o644}
			a.covered[g] = true
		}
	}
}

// brokenParser keeps the files of the parser version list l names for
// command c, which couldn't be put together, as they are in a parser
// folder of brokenView: the command's command.yaml as its manifest.yaml,
// the template and revision the list names, and the version's samples,
// approved outputs and version evidence.
func (a *assembly) brokenParser(c *commandFolder, l *versionListFile, vc VersionCommand) {
	vdir := c.platform + "/" + l.folder + "/" + c.stem
	a.broken[vdir] = &assembledParser{platform: c.platform, version: l.folder, stem: c.stem, template: vc.Template, schema: vc.Schema, binding: vc.Binding}
	put := func(from, to string) {
		data, err := fs.ReadFile(a.fsys, from)
		if err != nil {
			return
		}
		a.brokenView[to] = &fstest.MapFile{Data: data, Mode: 0o644}
		a.covered[from] = true
	}
	put(c.dir+"/"+CommandFile, vdir+"/"+parser.ManifestFile)
	put(fmt.Sprintf("%s/%s/%d.ttp", c.dir, TemplatesDir, vc.Template), vdir+"/"+parser.TemplateFile)
	if vc.Schema != 0 {
		put(fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, vc.Schema), vdir+"/"+parser.SchemaFile)
	}
	for _, sub := range []string{parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir} {
		from := c.dir + "/" + sub + "/" + l.folder
		_ = fs.WalkDir(a.fsys, from, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				put(p, vdir+"/"+sub+strings.TrimPrefix(p, from))
			}
			return nil
		})
	}
}

// bindingsOf returns the command's bindings by number; nil when it has no
// bindings.yaml.
func (c *commandFolder) bindingsOf() map[int]Binding {
	if c == nil || c.bindings == nil {
		return nil
	}
	return c.bindings.Bindings
}

// manifestOf is the manifest of a parser of command c with template
// provenance pv, without its platform, software version or samples.
func manifestOf(c *CommandConfig, pv parser.Provenance) *parser.Manifest {
	m := &parser.Manifest{
		FormatVersion: parser.FormatVersion,
		Command:       c.Command,
		CommandStem:   c.CommandStem,
		Provenance:    pv,
		Sensitive:     c.Sensitive,
	}
	if c.MultiInput() {
		m.FormatVersion = parser.MultiInputFormatVersion
		m.Name, m.Inputs = c.Name, c.Inputs
	}
	return m
}

// placeholder names a platform and software version for checking the
// fields of command.yaml and templates.yaml on their own.
const placeholder = "check"

// checkCommand checks the fields command.yaml shares with a manifest
// (command or name and inputs, command_stem, sensitive), as the manifest
// check would.
func checkCommand(c *CommandConfig) error {
	return checkManifest(manifestOf(c, parser.Provenance{Generator: parser.GeneratorHuman}))
}

// checkProvenance checks a template's provenance for command c, as the
// manifest check would. The error starts with "provenance".
func checkProvenance(c *CommandConfig, pv parser.Provenance) error {
	return checkManifest(manifestOf(c, pv))
}

func checkManifest(m *parser.Manifest) error {
	m.Platform, m.SoftwareVersion = placeholder, placeholder
	data, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	_, err = parser.ParseManifest(data)
	return err
}

// rootGuardView is the library root's guard.yaml as the view holds it:
// each file scope that names a file the view holds under another path is
// moved there (a shared template's acceptance to each parser that uses
// it). A guard.yaml that doesn't decode is kept as it is, for the guard
// to report.
func (a *assembly) rootGuardView(data []byte) []byte {
	gf, err := guard.ParseFile(data)
	if err != nil {
		return data
	}
	out := &guard.GuardFile{FormatVersion: gf.FormatVersion}
	seen := map[[3]string]bool{}
	for _, acc := range gf.Accepted {
		scopes := []string{acc.Scope}
		if acc.Scope != guard.ScopeLibrary && acc.Scope != guard.ScopeParser {
			if v := a.viewPaths(acc.Scope); len(v) > 0 {
				scopes = v
			}
		}
		for _, s := range scopes {
			k := [3]string{s, acc.Kind, acc.Value}
			if seen[k] {
				continue
			}
			seen[k] = true
			acc.Scope = s
			out.Accepted = append(out.Accepted, acc)
		}
	}
	return encodeGuard(out, data)
}

// commandGuardView is a command's guard.yaml as parser p's folder in the
// view holds it: the acceptances of the whole command (scope parser) and
// those of the files p is put together from, with their scopes relative
// to p's folder. Scopes naming another version's files are left out.
func (a *assembly) commandGuardView(p *assembledParser, data []byte) []byte {
	gf, err := guard.ParseFile(data)
	if err != nil {
		return data
	}
	out := &guard.GuardFile{FormatVersion: gf.FormatVersion}
	seen := map[[3]string]bool{}
	for _, acc := range gf.Accepted {
		s := acc.Scope
		if s != guard.ScopeLibrary && s != guard.ScopeParser {
			v, ok := p.viewRel(s)
			if !ok {
				continue
			}
			s = v
		}
		k := [3]string{s, acc.Kind, acc.Value}
		if seen[k] {
			continue
		}
		seen[k] = true
		acc.Scope = s
		out.Accepted = append(out.Accepted, acc)
	}
	return encodeGuard(out, data)
}

func encodeGuard(gf *guard.GuardFile, fallback []byte) []byte {
	if gf.Accepted == nil {
		gf.Accepted = []guard.Acceptance{}
	}
	data, err := gf.Encode()
	if err != nil {
		return fallback
	}
	return data
}

// viewRel maps a command-folder-relative path of p's command to the path
// relative to p's view folder it is copied to, when p's folder holds it.
func (p *assembledParser) viewRel(rel string) (string, bool) {
	first, rest, _ := strings.Cut(rel, "/")
	switch first {
	case CommandFile, TemplatesFile:
		return parser.ManifestFile, rest == ""
	case GuardFile:
		return parser.GuardFile, rest == ""
	case TemplatesDir:
		return parser.TemplateFile, rest == fmt.Sprintf("%d.ttp", p.template)
	case SchemaDir:
		return parser.SchemaFile, p.schema != 0 && rest == fmt.Sprintf("%d.yang", p.schema)
	case parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir:
		v, r, ok := strings.Cut(rest, "/")
		if !ok || v != p.version || r == "" {
			return "", false
		}
		return first + "/" + r, true
	}
	if rest == "" && strings.HasSuffix(first, ".md") {
		return first, true // the command's notes, copied into every version
	}
	return "", false
}

// realRel maps a path relative to p's view folder to the path relative to
// p's command folder it was put together from.
func (p *assembledParser) realRel(rel string) string {
	first, rest, _ := strings.Cut(rel, "/")
	switch first {
	case "", ".":
		return ""
	case parser.ManifestFile:
		return CommandFile
	case parser.TemplateFile:
		return fmt.Sprintf("%s/%d.ttp", TemplatesDir, p.template)
	case parser.SchemaFile:
		if p.schema == 0 {
			return SchemaDir
		}
		return fmt.Sprintf("%s/%d.yang", SchemaDir, p.schema)
	case parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir:
		if rest == "" {
			return first + "/" + p.version
		}
		return first + "/" + p.version + "/" + rest
	}
	return rel
}

// parserOf returns the assembled parser whose view folder holds view path
// v, and v relative to that folder ("" for the folder itself).
func (a *assembly) parserOf(v string) (*assembledParser, string, string) {
	parts := strings.SplitN(v, "/", 4)
	if len(parts) < 3 {
		return nil, "", ""
	}
	dir := parts[0] + "/" + parts[1] + "/" + parts[2]
	p := a.parsers[dir]
	if p == nil {
		p = a.broken[dir]
	}
	if p == nil {
		return nil, "", ""
	}
	rel := ""
	if len(parts) == 4 {
		rel = parts[3]
	}
	return p, dir, rel
}

// realPath maps a view path to the library file or folder it comes from.
// A parser folder itself stays as it is (it is the parser's id), and so
// does any path outside the parser folders.
func (a *assembly) realPath(v string) string {
	p, _, rel := a.parserOf(v)
	if p == nil || rel == "" {
		return v
	}
	return p.commandDir() + "/" + p.realRel(rel)
}

// viewPaths returns the view paths a library file is copied to, sorted:
// several for a shared template or revision, none for a file the view
// holds at its own path or not at all.
func (a *assembly) viewPaths(real string) []string {
	parts := strings.SplitN(real, "/", 4)
	if len(parts) < 4 || parts[1] != CommandsDir {
		return nil
	}
	var out []string
	for dir, p := range a.parsers {
		if p.platform != parts[0] || p.stem != parts[2] {
			continue
		}
		if rel, ok := p.viewRel(parts[3]); ok {
			out = append(out, dir+"/"+rel)
		}
	}
	sort.Strings(out)
	return out
}

// viewPathRe finds the paths in a message that may name a file in the view.
var viewPathRe = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9._-]+){2,}/?`)

// realText maps the view paths a message names to the library's files.
func (a *assembly) realText(msg string) string {
	return viewPathRe.ReplaceAllStringFunc(msg, func(s string) string {
		trail := ""
		if strings.HasSuffix(s, "/") {
			s, trail = strings.TrimSuffix(s, "/"), "/"
		}
		return a.realPath(s) + trail
	})
}

// realFailures maps the messages of failures to the library's files.
func (a *assembly) realFailures(fs []parser.Failure) {
	for i := range fs {
		fs[i].Message = a.realText(fs[i].Message)
	}
}

// realCheck maps the file paths a check result's messages name (an
// approved output, say) to the library's own files.
func (a *assembly) realCheck(c *parser.CheckResult) {
	a.realFailures(c.Failures)
	a.realFailures(c.Warnings)
	for i := range c.Samples {
		s := &c.Samples[i]
		a.realFailures(s.Gate1.Failures)
		if s.Gate2 != nil {
			a.realFailures(s.Gate2.Failures)
		}
		if s.Compare != nil {
			a.realFailures(s.Compare.Failures)
		}
	}
	for i := range c.Reports {
		a.realFailures(c.Reports[i].Failures)
	}
}

// realProblem maps a problem the loader found in the view to the library's
// own files: its path, the paths its message names, and the manifest
// fields it names, which live in command.yaml (by software version) and
// templates.yaml (provenance, by template number).
func (a *assembly) realProblem(pr *parser.Problem) *parser.Problem {
	p, _, rel := a.parserOf(pr.Path)
	msg := viewPathRe.ReplaceAllStringFunc(pr.Message, func(s string) string {
		trail := ""
		if strings.HasSuffix(s, "/") {
			s, trail = strings.TrimSuffix(s, "/"), "/"
		}
		return a.realPath(s) + trail
	})
	out := &parser.Problem{Path: a.realPath(pr.Path), Message: msg}
	if p != nil && rel == parser.ManifestFile {
		cdir := p.commandDir()
		switch {
		case strings.HasPrefix(msg, "provenance"):
			out.Path = cdir + "/" + TemplatesFile
			out.Message = fmt.Sprintf("templates.%d.%s", p.template, msg)
		case strings.HasPrefix(msg, "samples."):
			out.Message = "samples." + p.version + "." + strings.TrimPrefix(msg, "samples.")
		}
		out.Message = strings.ReplaceAll(out.Message, " in "+parser.ManifestFile, " in "+CommandFile)
	} else if p != nil {
		out.Message = strings.ReplaceAll(out.Message, "under samples in "+parser.ManifestFile, fmt.Sprintf("under samples.%s in %s", p.version, CommandFile))
		out.Message = strings.ReplaceAll(out.Message, " in "+parser.ManifestFile, " in "+CommandFile)
	}
	return out
}

// guardView is the view together with every library file it holds no copy
// of, at its own path.
func (a *assembly) guardView() fs.FS {
	out := fstest.MapFS{}
	for k, v := range a.view {
		out[k] = v
	}
	for k, v := range a.brokenView {
		out[k] = v
	}
	_ = fs.WalkDir(a.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return nil
		}
		if d.Name() == ".git" && d.IsDir() {
			return fs.SkipDir
		}
		if d.IsDir() || a.covered[p] || p == parser.LockFile {
			return nil
		}
		if _, ok := out[p]; ok {
			return nil
		}
		if !d.Type().IsRegular() {
			out[p] = &fstest.MapFile{Mode: d.Type()}
			return nil
		}
		if data, err := fs.ReadFile(a.fsys, p); err == nil {
			out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
		return nil
	})
	return out
}

// bindingRecord is the record of the binding the parser at view folder dir
// points at (parser.BindingRecord), or nil when it points at none.
func (a *assembly) bindingRecord(dir string) *parser.BindingRecord {
	ap := a.parsers[dir]
	if ap == nil || ap.binding == 0 {
		return nil
	}
	c := a.commands[ap.platform+"/"+ap.stem]
	rec := &parser.BindingRecord{Number: ap.binding, Known: map[string]bool{}}
	for _, b := range c.bindingsOf() {
		rec.Known[parser.BindingDigest(b.Modules)] = true
	}
	for n := range c.schemaFiles {
		if data, err := fs.ReadFile(a.fsys, fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, n)); err == nil {
			rec.Known[parser.TemplateDigest(data)] = true
		}
	}
	return rec
}

// checkPins refuses two sha256s for one module revision anywhere in the
// library: the library's yang/ copy and every binding of every command
// must agree, since one name@revision is one module (#633).
func (a *assembly) checkPins() {
	type pin struct{ sha, what string }
	seen := map[string]pin{}
	add := func(key, sha, file, what string) {
		if p, ok := seen[key]; ok {
			if p.sha != sha {
				a.fail(file, "%s pins %s with sha256 %s, but %s has sha256 %s: one name@revision is one module, library-wide. Make them agree (a different module is a different revision or name)", what, key, sha, p.what, p.sha)
			}
			return
		}
		seen[key] = pin{sha, what}
	}
	for _, name := range sortedNames(a.modules) {
		add(strings.TrimSuffix(name, ".yang"), parser.ModuleSHA256(a.modules[name].Data), YANGDir+"/"+name, YANGDir+"/"+name)
	}
	for _, key := range sortedNames(a.commands) {
		c := a.commands[key]
		file := c.dir + "/" + BindingsFile
		for _, n := range sortedNumbers(c.bindingsOf()) {
			for _, m := range c.bindingsOf()[n].Modules {
				add(m.String(), m.SHA256, file, fmt.Sprintf("binding %d in %s", n, file))
			}
		}
	}
}
