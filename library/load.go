package library

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// Library is a loaded parser library. Every path in it is library-relative
// and slash-separated.
type Library struct {
	Config Config
	// Platforms are sorted by folder.
	Platforms []*Platform
	// Parsers are sorted by folder, across all platforms.
	Parsers []*parser.Parser

	// Warnings are what isn't wrong but a person may want to fix, such as
	// a schema revision with no samples, sorted by path.
	Warnings []parser.Problem

	// unplaced are the parsers that loaded cleanly under a platform folder
	// whose platform.yaml is missing or broken. They aren't in Parsers,
	// since their platform can't be confirmed, but the test runner still
	// checks them.
	unplaced []*parser.Parser

	// asm is the library put together in memory: each parser's folder is
	// in its view (View).
	asm *assembly
}

// View returns the library as its parsers are put together in memory
// (ADR 0005): library.yaml, the root guard.yaml, each platform.yaml, and a
// parser folder "<platform>/<software_version>/<command_stem>" for each
// command each version list names, in the format of a standalone parser
// folder (package parser). Each of Parsers was loaded from it, so every
// path a parser holds is a path in the view. RealPath maps one back to the
// library's own files.
func (l *Library) View() fs.FS {
	if l == nil || l.asm == nil {
		return fstest.MapFS{}
	}
	return l.asm.view
}

// RealPath maps a path in the view (View) to the library file or folder
// it comes from: a parser's template.ttp to the template file its version
// list names, its manifest.yaml to its command.yaml, a sample to
// samples/<software_version>/ of its command folder, and so on. A parser
// folder (the parser's id) and any path outside the parser folders are
// returned as they are.
func (l *Library) RealPath(p string) string {
	if l == nil || l.asm == nil {
		return p
	}
	return l.asm.realPath(p)
}

// selectable is the view with a folder for every parser a version list
// names, also one that couldn't be put together (its problems say why):
// what a selection path may name.
func (l *Library) selectable() fs.FS {
	out := fstest.MapFS{}
	if l == nil || l.asm == nil {
		return out
	}
	for k, v := range l.asm.view {
		out[k] = v
	}
	for _, lf := range l.asm.lists {
		for stem := range lf.list.Commands {
			if p := lf.platform + "/" + lf.folder + "/" + stem; out[p] == nil {
				out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
			}
		}
	}
	return out
}

// commandSelection replaces each command folder among selection paths
// (<platform>/commands/<command_stem>) with the ids of the parsers put
// together from it, <platform>/<software_version>/<command_stem>: one for
// every software version whose list names the command. Other paths are
// kept as they are.
func (l *Library) commandSelection(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		parts := strings.Split(p, "/")
		if len(parts) < 2 || parts[1] != CommandsDir {
			out = append(out, p)
			continue
		}
		if len(parts) != 3 {
			return nil, &PathError{p, "a selection names a platform, a software version, a parser (<platform>/<software_version>/<command_stem>) or a command folder (<platform>/commands/<command_stem>)"}
		}
		var ids []string
		if l != nil && l.asm != nil {
			for _, lf := range l.asm.lists {
				if _, ok := lf.list.Commands[parts[2]]; ok && lf.platform == parts[0] {
					ids = append(ids, lf.platform+"/"+lf.folder+"/"+parts[2])
				}
			}
		}
		if len(ids) == 0 {
			return nil, &PathError{p, "no version list names this command, so no parser is put together from it"}
		}
		sort.Strings(ids)
		out = append(out, ids...)
	}
	return out, nil
}

// GuardView returns the file system the sample guard checks the library
// through: the view (View), so the guard finds each parser's samples,
// template and tags, together with every library file the view holds no
// copy of (version lists, schema.yaml, a template no list names, and so
// on) at its own path. A path in a guard result maps back with RealPath.
func (l *Library) GuardView() fs.FS {
	if l == nil || l.asm == nil {
		return fstest.MapFS{}
	}
	return l.asm.guardView()
}

// Modules returns the library's standard YANG modules (YANGDir) as a
// module folder: "<module>@<revision>.yang" files at its top.
func (l *Library) Modules() fs.FS {
	if l == nil || l.asm == nil {
		return fstest.MapFS{}
	}
	return l.asm.modules
}

// BindingOf returns the number of the binding to a standard YANG model the
// parser at view folder dir points at, and the library file that holds it
// (its command's bindings.yaml); 0 and "" when it points at none.
func (l *Library) BindingOf(dir string) (int, string) {
	if l == nil || l.asm == nil {
		return 0, ""
	}
	ap := l.asm.parsers[dir]
	if ap == nil || ap.binding == 0 {
		return 0, ""
	}
	return ap.binding, ap.commandDir() + "/" + BindingsFile
}

// SupplyModules adds module folders a person supplies (such as gottp's
// --yang-dir) to where every parser bound to a standard YANG model reads
// its pinned modules from, after the library's own yang/ folder: a module
// is taken from the first folder whose copy has the pinned SHA-256. The
// folders are only read; nothing in them is written to the library or
// exported.
func (l *Library) SupplyModules(dirs ...fs.FS) {
	if l == nil {
		return
	}
	for _, p := range append(append([]*parser.Parser(nil), l.Parsers...), l.unplaced...) {
		for _, d := range dirs {
			if d != nil {
				p.StandardModules = append(p.StandardModules, d)
			}
		}
	}
}

// Platform is one platform folder.
type Platform struct {
	// Dir is the platform folder, the cleaned form of Config.Platform.
	Dir    string
	Config PlatformConfig
	// Versions are the software version folders, library-relative and
	// sorted, including those with no parsers.
	Versions []string
}

// NamespaceBase returns the platform's schema namespace base: its own
// override, else the library's.
func (p *Platform) NamespaceBase(lib Config) string {
	if p.Config.Schema != nil && p.Config.Schema.NamespaceBase != "" {
		return p.Config.Schema.NamespaceBase
	}
	return lib.NamespaceBase()
}

// NamespaceBase returns the schema namespace base of a parser of the
// library: its platform's override, else the library's, else
// DefaultNamespaceBase. It is the base the schema inferrer
// (parser.InferOptions.NamespaceBase) names the parser's schema with.
func (l *Library) NamespaceBase(p *parser.Parser) string {
	for _, plat := range l.Platforms {
		if plat.Config.Platform == p.Manifest.Platform {
			return plat.NamespaceBase(l.Config)
		}
	}
	return l.Config.NamespaceBase()
}

// Load loads the library whose root (holding library.yaml) is the root of
// fsys. It checks every parser it can, so one broken parser doesn't hide
// another. On any problem it returns a *parser.LoadError listing every
// problem sorted by path, each naming its file, together with a Library
// holding the parsers that loaded cleanly.
//
// The library is arranged by command (ADR 0005): Load puts each software
// version's parser together in memory from its version list (see View)
// and checks it as a parser folder. Each problem names the library's own
// file. A schema revision with no samples is a warning (Warnings), not a
// problem.
func Load(fsys fs.FS) (*Library, error) {
	a := assemble(fsys)
	l := &libLoader{fsys: a.view, lib: &Library{asm: a}}
	l.load()
	problems := append([]*parser.Problem(nil), a.problems...)
	seen := map[parser.Problem]bool{}
	for _, p := range a.problems {
		seen[*p] = true
	}
	for _, p := range l.problems {
		r := a.realProblem(p)
		if !seen[*r] {
			seen[*r] = true
			problems = append(problems, r)
		}
	}
	for _, p := range append(append([]*parser.Parser(nil), l.lib.Parsers...), l.lib.unplaced...) {
		p.StandardModules = []fs.FS{a.modules}
		p.BindingRecord = a.bindingRecord(p.Dir)
	}
	l.lib.Warnings = append([]parser.Problem{}, a.warnings...)
	sort.SliceStable(l.lib.Warnings, func(i, j int) bool { return l.lib.Warnings[i].Path < l.lib.Warnings[j].Path })
	if len(problems) > 0 {
		sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
		return l.lib, &parser.LoadError{Problems: problems}
	}
	return l.lib, nil
}

type libLoader struct {
	fsys     fs.FS
	lib      *Library
	problems []*parser.Problem
}

func (l *libLoader) fail(path, format string, args ...any) {
	l.problems = append(l.problems, &parser.Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

// dirs lists a folder, reporting unexpected files (any file not in allowed)
// and returning its sub-folders. It records which allowed files exist.
func (l *libLoader) dirs(dir string, allowed map[string]bool, level string) (sub []string, files map[string]bool) {
	files = map[string]bool{}
	ents, err := fs.ReadDir(l.fsys, dir)
	if err != nil {
		l.fail(dir, "cannot read folder: %v", err)
		return nil, files
	}
	for _, e := range ents {
		name := e.Name()
		if parser.Ignored(name, e.IsDir()) && (e.IsDir() || strings.HasPrefix(name, ".") || e.Type().IsRegular()) {
			continue
		}
		p := join(dir, name)
		switch {
		case e.IsDir():
			sub = append(sub, name)
		case !e.Type().IsRegular():
			l.fail(p, "not a regular file (symlinks and special files are not allowed)")
		case allowed[name]:
			files[name] = true
		default:
			l.fail(p, "unexpected file in %s", level)
		}
	}
	return sub, files
}

func join(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

func (l *libLoader) load() {
	platforms, files := l.dirs(".", map[string]bool{LibraryFile: true, GuardFile: true},
		"the library root (expected library.yaml, guard.yaml and platform folders)")
	if !files[LibraryFile] {
		l.fail(LibraryFile, "missing: a library root needs library.yaml")
	} else if data, err := fs.ReadFile(l.fsys, LibraryFile); err != nil {
		l.fail(LibraryFile, "cannot read: %v", err)
	} else if c, err := ParseConfig(data); err != nil {
		l.fail(LibraryFile, "%v", err)
	} else {
		l.lib.Config = *c
	}
	for _, dir := range platforms {
		l.loadPlatform(dir)
	}
}

func (l *libLoader) loadPlatform(dir string) {
	versions, files := l.dirs(dir, map[string]bool{PlatformFile: true},
		"a platform folder (expected platform.yaml, commands/ and versions/)")
	cfgPath := join(dir, PlatformFile)
	var cfg *PlatformConfig
	if !files[PlatformFile] {
		l.fail(cfgPath, "missing: every platform folder needs platform.yaml")
	} else if data, err := fs.ReadFile(l.fsys, cfgPath); err != nil {
		l.fail(cfgPath, "cannot read: %v", err)
	} else if c, err := ParsePlatformConfig(data); err != nil {
		l.fail(cfgPath, "%v", err)
	} else if want := parser.CleanName(c.Platform); want != dir {
		l.fail(cfgPath, "folder name %q should be %q, the cleaned form of platform %q", dir, want, c.Platform)
	} else {
		cfg = c
	}
	var plat *Platform
	if cfg != nil {
		plat = &Platform{Dir: dir, Config: *cfg}
		l.lib.Platforms = append(l.lib.Platforms, plat)
	}
	for _, v := range versions {
		vdir := join(dir, v)
		if plat != nil {
			plat.Versions = append(plat.Versions, vdir)
		}
		l.loadVersion(plat, v, vdir)
	}
	if plat != nil {
		l.checkStems(plat)
	}
}

// checkStems refuses a multi-input parser whose name equals a command stem
// of a single-command parser on the same platform, in any software version
// folder: a command's schema module is "<platform>-<command_stem>", and a
// multi-input parser's is "<platform>-<cleaned name>" (ADR 0004), so the
// two would be one module.
func (l *libLoader) checkStems(plat *Platform) {
	single := map[string]string{} // command stem -> the first single-command parser with it
	var multi []*parser.Parser
	for _, p := range l.lib.Parsers {
		if !strings.HasPrefix(p.Dir, plat.Dir+"/") {
			continue
		}
		if p.Manifest.MultiInput() {
			multi = append(multi, p)
		} else if _, ok := single[p.Manifest.CommandStem]; !ok {
			single[p.Manifest.CommandStem] = p.Dir
		}
	}
	for _, p := range multi {
		if other, ok := single[p.Manifest.CommandStem]; ok {
			l.fail(join(p.Dir, parser.ManifestFile), "name %q equals the command stem %q of the single-command parser %s on the same platform; both would be the schema module %s-%s (ADR 0004). Rename the multi-input parser", p.Manifest.Name, p.Manifest.CommandStem, other, parser.CleanName(plat.Config.Platform), p.Manifest.CommandStem)
		}
	}
}

// loadVersion loads the parsers of one software version folder. plat is nil
// when the platform itself is broken: its parsers are still loaded and
// checked against their folders, and those that load go in unplaced, not
// Parsers (whether their manifest's platform is right can't be told).
func (l *libLoader) loadVersion(plat *Platform, v, vdir string) {
	parsers, _ := l.dirs(vdir, nil, "a software version folder (expected parser folders)")
	if len(parsers) == 0 && parser.CleanName(v) != v {
		l.fail(vdir, "folder name %q is not a cleaned name (should be %q); software version folders are named by the cleanup rule", v, parser.CleanName(v))
	}
	var firstVersion, firstVersionAt string
	for _, stem := range parsers {
		pdir := join(vdir, stem)
		p, err := parser.Load(l.fsys, pdir)
		if err != nil {
			var le *parser.LoadError
			if errors.As(err, &le) {
				l.problems = append(l.problems, le.Problems...)
			} else {
				l.fail(pdir, "%v", err)
			}
			continue
		}
		m := p.Manifest
		at := join(pdir, parser.ManifestFile)
		before := len(l.problems)
		switch {
		case plat != nil && m.Platform != plat.Config.Platform:
			l.fail(at, "platform %q differs from %q in %s", m.Platform, plat.Config.Platform, join(plat.Dir, PlatformFile))
		case parser.CleanName(m.SoftwareVersion) != v:
			l.fail(at, "folder name %q should be %q, the cleaned form of software_version %q: the parser is in the wrong software version folder", v, parser.CleanName(m.SoftwareVersion), m.SoftwareVersion)
		case m.CommandStem != stem:
			l.fail(at, "folder name %q should be %q, the manifest's command_stem", stem, m.CommandStem)
		case firstVersionAt != "" && m.SoftwareVersion != firstVersion:
			l.fail(at, "collision after cleanup: software_version %q and %q (in %s) both clean to %q", m.SoftwareVersion, firstVersion, firstVersionAt, v)
		}
		if len(l.problems) > before {
			continue
		}
		if firstVersionAt == "" {
			firstVersion, firstVersionAt = m.SoftwareVersion, at
		}
		if plat != nil {
			l.lib.Parsers = append(l.lib.Parsers, p)
		} else {
			l.lib.unplaced = append(l.lib.unplaced, p)
		}
	}
}

// Listed reports whether a version list of the library names the parser
// id ("<platform>/<software_version>/<command_stem>"), whether or not it
// could be put together: one that couldn't is in the load problems.
func (l *Library) Listed(id string) bool {
	if l == nil || l.asm == nil {
		return false
	}
	parts := strings.Split(id, "/")
	if len(parts) != 3 {
		return false
	}
	lf := l.asm.lists[parts[0]+"/"+parts[1]]
	if lf == nil {
		return false
	}
	_, ok := lf.list.Commands[parts[2]]
	return ok
}
