package library

// TEMPORARY (#661): the one-off migration from the layout before ADR 0005
// (a folder per software version) to the library arranged by command. It
// is deleted before the next release, together with the hidden command
// that runs it (cmd/gottp: gottp library migrate-layout). Everything it
// needs is in this file, so one commit removes it: the old reader is a
// private copy of library/load.go before #667 (commit b16fc5d3).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// MigrateOptions are the options of MigrateLayout.
type MigrateOptions struct {
	// GottpVersion is the running gottp's version, which the before and
	// after test runs classify failures and report stamps against.
	GottpVersion string
}

// MigrateResult is a migration (MigrateLayout): the files of the new
// library, what became of each command, and how its test results and
// guard findings compare with the old library's.
type MigrateResult struct {
	// Files are the new library's files, sorted by path.
	Files []File
	// Commands are the migrated commands, sorted by folder.
	Commands []MigratedCommand
	// Parsers is the number of parsers (software version and command)
	// migrated, and Samples their samples.
	Parsers, Samples int
	// Notes are things left behind or worth knowing that don't change a
	// result: an empty software version folder, a dotfile, a warning of
	// the new library.
	Notes []string
	// Differences are where the new library's test results or guard
	// findings differ from the old one's. A migration with any is not to
	// be written.
	Differences []string
}

// MigratedCommand is one command folder of the new library.
type MigratedCommand struct {
	// Dir is <platform>/commands/<command_stem>.
	Dir string
	// Templates and Revisions are how many numbered templates and schema
	// revisions the command's software versions were grouped into.
	Templates, Revisions int
	// Versions maps each software version folder to the template and
	// revision its list names.
	Versions map[string]VersionCommand
}

// MigrateRefusedError is a library MigrateLayout refuses to migrate: what
// it would have to guess, merge or drop, each with the files involved.
type MigrateRefusedError struct {
	Reasons []string
}

func (e *MigrateRefusedError) Error() string {
	return "the library can't be migrated without guessing:\n  " + strings.Join(e.Reasons, "\n  ")
}

// MigrateLayout converts the library at the root of old, in the layout
// before ADR 0005 (<platform>/<software_version>/<command_stem>/, each a
// parser folder), to a library arranged by command. It reads only and
// never writes: the new library is returned as files.
//
// Nothing is merged on a guess. For each command, schemas with the same
// normalised digest (as a schema bundle compares them) become one
// numbered revision, and templates with identical bytes, identical
// provenance and the same revision become one numbered template. The
// command's sensitive tags, its command (or name and inputs) and its
// notes must be the same in every software version. Samples, approved
// outputs, version evidence and their metadata move under each command's
// samples/, expected/ and evidence/ folders by software version. Two
// schemas join one revision only when the sample guard finds the same
// values in both. Guard acceptances keep their reach: a parser-scope
// acceptance stays command-wide only when every software version of the
// command has it, and otherwise becomes file-scope acceptances on that
// version's files; one that would land on a file other versions share is
// refused unless each of them accepts the same kind and value there.
//
// The old library must load without problems; it is read into memory
// once. MigrateLayout then runs the tests and the sample guard over both
// libraries (with their acceptances, and with none), checks that no
// acceptance covers a file it didn't cover before, and reports every
// difference in the result (Differences). A library it can't migrate
// without guessing is a *MigrateRefusedError.
func MigrateLayout(old fs.FS, opts *MigrateOptions) (*MigrateResult, error) {
	if opts == nil {
		opts = &MigrateOptions{}
	}
	// Planning and verifying read the same bytes.
	old, err := oldSnapshot(old)
	if err != nil {
		return nil, err
	}
	ol, err := oldLoad(old)
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			var rs []string
			for _, p := range le.Problems {
				rs = append(rs, p.Error())
			}
			return nil, &MigrateRefusedError{Reasons: append([]string{"the library doesn't load in the layout before ADR 0005; fix these first:"}, rs...)}
		}
		return nil, err
	}
	m := &migration{old: old, lib: ol, out: fstest.MapFS{}, res: &MigrateResult{}}
	var pdirs []string
	for _, p := range ol.Parsers {
		pdirs = append(pdirs, p.Dir)
	}
	m.oldGuard = newGuardIndex(old, pdirs)
	m.plan()
	if len(m.refused) > 0 {
		return nil, &MigrateRefusedError{Reasons: m.refused}
	}
	m.verify(opts.GottpVersion)
	for _, p := range sortedNames(m.out) {
		if f := m.out[p]; !f.Mode.IsDir() {
			m.res.Files = append(m.res.Files, File{Path: p, Data: f.Data})
		}
	}
	return m.res, nil
}

type migration struct {
	old     fs.FS
	lib     *oldLibrary
	out     fstest.MapFS
	res     *MigrateResult
	refused []string
	// parsers are the old parser folders, by folder; dirs maps each to
	// its command folder in the new library.
	parsers map[string]*oldParser
	dirs    map[string]string
	// commands are each command folder's old parsers, in version order.
	commands map[string][]*oldParser
	// oldGuard is the old library's acceptances.
	oldGuard *guardIndex
}

func (m *migration) refuse(format string, args ...any) {
	m.refused = append(m.refused, fmt.Sprintf(format, args...))
}

func (m *migration) note(format string, args ...any) {
	m.res.Notes = append(m.res.Notes, fmt.Sprintf(format, args...))
}

func (m *migration) put(p string, data []byte) {
	m.out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
}

// oldParser is one parser folder of the old library.
type oldParser struct {
	p *parser.Parser
	// folder is its software version folder's name.
	folder string
	// files are its files, relative to its folder, with their bytes:
	// every regular file but dotfiles.
	files map[string][]byte
	// template and revision are the numbers it is given (revision 0 when
	// it has no schema).
	template, revision int
}

func (m *migration) plan() {
	m.parsers, m.dirs, m.commands = map[string]*oldParser{}, map[string]string{}, map[string][]*oldParser{}
	// The library root: library.yaml and notes as they are; guard.yaml
	// once every parser's files have moved.
	ents, err := fs.ReadDir(m.old, ".")
	if err != nil {
		m.refuse(".: cannot read folder: %v", err)
		return
	}
	var rootGuard []byte
	for _, e := range ents {
		name := e.Name()
		switch {
		case e.IsDir():
		case strings.HasPrefix(name, "."):
			if name != parser.LockFile {
				m.note("%s: a dotfile at the library root, left behind", name)
			}
		case name == GuardFile:
			rootGuard = m.read(name)
		default: // library.yaml and notes
			if data := m.read(name); data != nil {
				m.put(name, data)
			}
		}
	}
	for _, plat := range m.lib.Platforms {
		m.planPlatform(plat)
	}
	if rootGuard != nil {
		m.rootGuard(rootGuard)
	}
}

func (m *migration) read(p string) []byte {
	data, err := fs.ReadFile(m.old, p)
	if err != nil {
		m.refuse("%s: cannot read: %v", p, err)
		return nil
	}
	return data
}

func (m *migration) planPlatform(plat *Platform) {
	ents, err := fs.ReadDir(m.old, plat.Dir)
	if err != nil {
		m.refuse("%s: cannot read folder: %v", plat.Dir, err)
		return
	}
	for _, e := range ents {
		name, p := e.Name(), plat.Dir+"/"+e.Name()
		switch {
		case e.IsDir() && strings.HasPrefix(name, "."):
			m.note("%s: a dot folder, left behind", p)
		case e.IsDir():
			if reservedFolders[name] {
				m.refuse("%s: a software version folder named %q clashes with the %s/ folder of the new layout", p, name, name)
			}
			if vents, err := fs.ReadDir(m.old, p); err == nil {
				for _, ve := range vents {
					if !ve.IsDir() {
						m.note("%s/%s: a file in a software version folder, left behind (the new layout has no software version folder)", p, ve.Name())
					}
				}
			}
		case strings.HasPrefix(name, "."):
			m.note("%s: a dotfile, left behind", p)
		default: // platform.yaml and notes
			if data := m.read(p); data != nil {
				m.put(p, data)
			}
		}
	}
	// The parsers of the platform, by command stem, each in version order.
	byStem := map[string][]*oldParser{}
	lists := map[string]*VersionList{}
	for _, p := range m.lib.Parsers {
		if !strings.HasPrefix(p.Dir, plat.Dir+"/") {
			continue
		}
		folder := path.Base(path.Dir(p.Dir))
		op := &oldParser{p: p, folder: folder, files: m.parserFiles(p.Dir)}
		m.parsers[p.Dir] = op
		byStem[p.Manifest.CommandStem] = append(byStem[p.Manifest.CommandStem], op)
		if lists[folder] == nil {
			lists[folder] = &VersionList{SoftwareVersion: p.Manifest.SoftwareVersion, Commands: map[string]VersionCommand{}}
		}
	}
	for _, vdir := range plat.Versions {
		if folder := path.Base(vdir); lists[folder] == nil {
			m.note("%s: a software version folder with no parsers, left behind (a version list needs at least the software version, which only a parser's manifest records)", vdir)
		}
	}
	for _, stem := range sortedNames(byStem) {
		ps := byStem[stem]
		sort.Slice(ps, func(i, j int) bool { return naturalLess(ps[i].folder, ps[j].folder) })
		m.planCommand(plat, stem, ps)
		for _, op := range ps {
			lists[op.folder].Commands[stem] = VersionCommand{Template: op.template, Schema: op.revision}
		}
	}
	for _, folder := range sortedNames(lists) {
		data, err := encodeYAML(lists[folder])
		if err != nil {
			m.refuse("%s/%s: %v", plat.Dir, folder, err)
			continue
		}
		m.put(plat.Dir+"/"+VersionsDir+"/"+folder+".yaml", data)
	}
}

// parserFiles reads every regular file of the old parser folder dir but
// dotfiles, by folder-relative path.
func (m *migration) parserFiles(dir string) map[string][]byte {
	out := map[string][]byte{}
	_ = fs.WalkDir(m.old, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			m.refuse("%s: %v", p, err)
			return nil
		}
		if p == dir {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			m.note("%s: a dotfile, left behind", p)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if data := m.read(p); data != nil {
			out[strings.TrimPrefix(p, dir+"/")] = data
		}
		return nil
	})
	return out
}

// notes returns a parser folder's top-level notes (*.md).
func (op *oldParser) notes() map[string][]byte {
	out := map[string][]byte{}
	for rel, data := range op.files {
		if !strings.Contains(rel, "/") && strings.HasSuffix(rel, ".md") {
			out[rel] = data
		}
	}
	return out
}

// newRel is where a file of op's folder (rel, folder-relative) goes in its
// command folder, and whether it is one every software version that
// shares it sees (the command's own files, its template or revision).
func (op *oldParser) newRel(rel string) (string, bool) {
	first, rest, _ := strings.Cut(rel, "/")
	switch {
	case rel == parser.ManifestFile:
		return CommandFile, true
	case rel == parser.TemplateFile:
		return fmt.Sprintf("%s/%d.ttp", TemplatesDir, op.template), true
	case rel == parser.SchemaFile:
		return fmt.Sprintf("%s/%d.yang", SchemaDir, op.revision), true
	case rel == parser.GuardFile:
		return GuardFile, true
	case rest != "" && (first == parser.SamplesDir || first == parser.ExpectedDir || first == parser.EvidenceDir):
		return first + "/" + op.folder + "/" + rest, false
	case rest == "" && strings.HasSuffix(rel, ".md"):
		return rel, true
	}
	return "", false
}

func (m *migration) planCommand(plat *Platform, stem string, ps []*oldParser) {
	dir := plat.Dir + "/" + CommandsDir + "/" + stem
	m.commands[dir] = ps
	first := ps[0]
	fm := first.p.Manifest
	at := func(op *oldParser) string { return op.p.Dir + "/" + parser.ManifestFile }
	before := len(m.refused)

	// What the command is, its tags and notes: one for every version.
	for _, op := range ps[1:] {
		om := op.p.Manifest
		if om.Command != fm.Command || om.Name != fm.Name || !maps.Equal(om.Inputs, fm.Inputs) {
			m.refuse("%s and %s: the same command stem %q names different commands (command, or name and inputs); the new layout has one command.yaml per command", at(first), at(op), stem)
		}
		if !maps.Equal(om.Sensitive, fm.Sensitive) {
			m.refuse("%s and %s: different sensitive tags for %s (%s against %s); the new layout has one set of tags per command, and they aren't merged on a guess. Make them the same first", at(first), at(op), stem, tagText(fm.Sensitive), tagText(om.Sensitive))
		}
		if a, b := first.notes(), op.notes(); !maps.EqualFunc(a, b, bytes.Equal) {
			m.refuse("%s and %s: different notes (*.md); the new layout has one set of notes per command. Make them the same first", first.p.Dir, op.p.Dir)
		}
	}
	// The new layout files a sample under the folder its own
	// software_version cleans to; the old one let an unconfirmed sample
	// say another (often "unknown") in any version's folder.
	for _, op := range ps {
		for _, name := range sortedNames(op.p.Manifest.Samples) {
			meta := op.p.Manifest.Samples[name]
			if want := parser.CleanName(meta.SoftwareVersion); want != op.folder {
				m.refuse("%s: samples.%s has software_version %q (version_source %s), which cleans to %q, not to its parser's folder %q; the new layout files a sample by its own software_version, and doesn't change it on a guess. Set it to %q, or move the sample to the parser of %q, first", at(op), name, meta.SoftwareVersion, meta.VersionSource, want, op.folder, op.p.Manifest.SoftwareVersion, meta.SoftwareVersion)
			}
		}
	}
	if len(m.refused) > before {
		return
	}

	// Revisions: schemas with the same normalised digest.
	mc := MigratedCommand{Dir: dir, Versions: map[string]VersionCommand{}}
	// Within one digest, a schema joins a revision only when the sample
	// guard, with no acceptance, finds the same values in both files: the
	// normalised form leaves out comments, and the revision serves the
	// first version's file to every version that uses it.
	revisions := map[string][]int{}
	var revisionBytes [][]byte
	var revisionFrom []*oldParser
	var revisionValues []string
	byDigest := map[string][]string{} // normalised digest -> "<folder> (<module>)"
	for _, op := range ps {
		if op.p.Schema == nil {
			continue
		}
		k, digest, module := m.schemaKey(plat, op)
		if digest != "" {
			byDigest[digest] = append(byDigest[digest], fmt.Sprintf("%s (%s)", op.folder, module))
		}
		values := guardValues(op.p.Schema)
		n := 0
		for _, c := range revisions[k] {
			if revisionValues[c-1] == values {
				n = c
				break
			}
		}
		if n == 0 {
			if len(revisions[k]) > 0 {
				m.note("%s: %s's schema is the same as %s's after normalisation, but the sample guard finds different values in the two files (in comments, say), so they stay separate revisions", dir, op.folder, revisionFrom[revisions[k][0]-1].folder)
			}
			revisionBytes = append(revisionBytes, op.p.Schema)
			revisionFrom = append(revisionFrom, op)
			revisionValues = append(revisionValues, values)
			n = len(revisionBytes)
			revisions[k] = append(revisions[k], n)
		} else if src := revisionFrom[n-1]; !bytes.Equal(src.p.Schema, op.p.Schema) {
			m.note("%s: %s's schema differs from %s's only in what normalisation ignores (layout, comments, namespace, prefix, revision statements), so both use revision %d, which holds %s's file. The approved_with and added_with records of %s's samples name a schema digest no file has any more: a failure of one of its samples is classified regression rather than unknown, or unknown rather than drift", dir, op.folder, src.folder, n, src.folder, op.folder)
		}
		op.revision = n
	}
	for _, d := range sortedNames(byDigest) {
		if names := byDigest[d]; len(uniqueModules(names)) > 1 {
			m.note("%s: the schemas of %s are the same after normalisation but name different standalone modules, which their templates' yang= bindings name; they stay separate revisions (merging them would mean rewriting the templates)", dir, strings.Join(names, ", "))
		}
	}
	// Templates: identical bytes, provenance and revision.
	templates := map[string]int{}
	tc := &TemplatesConfig{Templates: map[int]TemplateEntry{}}
	for _, op := range ps {
		pv, err := yaml.Marshal(op.p.Manifest.Provenance)
		if err != nil {
			m.refuse("%s: %v", at(op), err)
			continue
		}
		sum := sha256.Sum256(op.p.Template)
		k := fmt.Sprintf("%x\x00%d\x00%s", sum, op.revision, pv)
		n, ok := templates[k]
		if !ok {
			n = len(templates) + 1
			templates[k] = n
			tc.Templates[n] = TemplateEntry{Provenance: op.p.Manifest.Provenance, Schema: op.revision}
			m.put(fmt.Sprintf("%s/%s/%d.ttp", dir, TemplatesDir, n), op.p.Template)
		}
		op.template = n
		mc.Versions[op.folder] = VersionCommand{Template: op.template, Schema: op.revision}
	}
	for i, data := range revisionBytes {
		m.put(fmt.Sprintf("%s/%s/%d.yang", dir, SchemaDir, i+1), data)
	}
	mc.Templates, mc.Revisions = len(templates), len(revisionBytes)

	cc := &CommandConfig{Command: fm.Command, CommandStem: stem, Inputs: fm.Inputs, Name: fm.Name, Sensitive: fm.Sensitive}
	for _, op := range ps {
		if len(op.p.Manifest.Samples) > 0 {
			if cc.Samples == nil {
				cc.Samples = map[string]map[string]parser.SampleMeta{}
			}
			cc.Samples[op.folder] = op.p.Manifest.Samples
		}
		m.res.Parsers++
		m.res.Samples += len(op.p.Samples)
	}
	if data, err := encodeYAML(cc); err != nil {
		m.refuse("%s: %v", dir, err)
	} else {
		m.put(dir+"/"+CommandFile, data)
	}
	if data, err := encodeYAML(tc); err != nil {
		m.refuse("%s: %v", dir, err)
	} else {
		m.put(dir+"/"+TemplatesFile, data)
	}
	for rel, data := range first.notes() {
		m.put(dir+"/"+rel, data)
	}
	// Each version's own files.
	for _, op := range ps {
		m.dirs[op.p.Dir] = dir
		for _, rel := range sortedNames(op.files) {
			nr, shared := op.newRel(rel)
			if nr == "" {
				m.refuse("%s/%s: a file the new layout has no place for", op.p.Dir, rel)
				continue
			}
			if !shared {
				m.put(dir+"/"+nr, op.files[rel])
			}
		}
	}
	m.commandGuard(dir, ps)
	m.res.Commands = append(m.res.Commands, mc)
}

// schemaKey is what two schemas of a command are grouped by: the
// normalised digest a schema bundle compares them by (no revision
// statement, one layout), with the standalone module's name, which the
// template's yang= bindings name. A schema the bundle transform can't
// read is grouped by its bytes.
// It also returns the normalised digest and the standalone module's name
// ("" for a schema grouped by its bytes).
func (m *migration) schemaKey(plat *Platform, op *oldParser) (key, digest, standalone string) {
	platName := parser.CleanName(plat.Config.Platform)
	stem := op.p.Manifest.CommandStem
	module := platName + "-" + stem
	namespace := plat.NamespaceBase(m.lib.Config) + ":" + platName + ":" + stem
	if mod, probs := toModule(op.p.Dir+"/"+parser.SchemaFile, op.p.Schema, stem, module, namespace); len(probs) == 0 {
		sum := sha256.Sum256([]byte(mod.normalised()))
		digest = hex.EncodeToString(sum[:])
		return "normalised:" + digest + ":" + mod.standalone, digest, mod.standalone
	}
	sum := sha256.Sum256(op.p.Schema)
	return "bytes:" + hex.EncodeToString(sum[:]), "", ""
}

// uniqueModules returns the distinct module names of "<folder> (<module>)"
// entries.
func uniqueModules(names []string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		_, mod, _ := strings.Cut(n, " (")
		out[mod] = true
	}
	return out
}

func tagText(tags map[string]string) string {
	if len(tags) == 0 {
		return "none"
	}
	var out []string
	for _, k := range sortedNames(tags) {
		out = append(out, k+"="+tags[k])
	}
	return strings.Join(out, ", ")
}

// acceptKey identifies an acceptance in one guard.yaml.
type acceptKey struct{ scope, kind, value string }

// guardOut collects the acceptances of one new guard.yaml, refusing two
// that collide with different reasons, people or times.
type guardOut struct {
	at   string
	acc  map[acceptKey]guard.Acceptance
	from map[acceptKey]string
}

func newGuardOut(at string) *guardOut {
	return &guardOut{at: at, acc: map[acceptKey]guard.Acceptance{}, from: map[acceptKey]string{}}
}

func (m *migration) add(g *guardOut, a guard.Acceptance, from string) {
	k := acceptKey{a.Scope, a.Kind, a.Value}
	if prev, ok := g.acc[k]; ok {
		if prev != a {
			m.refuse("%s and %s: both accept %s %q for %s in %s, with a different reason, person or time; the new layout has one acceptance there. Make them the same first", g.from[k], from, a.Kind, a.Value, a.Scope, g.at)
		}
		return
	}
	g.acc[k], g.from[k] = a, from
}

func (m *migration) writeGuard(g *guardOut, formatVersion int) {
	if len(g.acc) == 0 {
		return
	}
	gf := &guard.GuardFile{FormatVersion: formatVersion}
	for _, a := range g.acc {
		gf.Accepted = append(gf.Accepted, a)
	}
	data, err := gf.Encode()
	if err != nil {
		m.refuse("%s: %v", g.at, err)
		return
	}
	m.put(g.at, data)
}

// commandGuard writes the command's guard.yaml from its versions' own.
// A parser-scope acceptance stays parser scope (command-wide) only when
// every version of the command has it, the same; otherwise it becomes a
// file-scope acceptance of each of that version's own files (samples,
// approved outputs, version evidence), and of each file it shares
// (command.yaml, its template and revision, notes) whose text holds the
// value. An acceptance that lands on a shared file, by any route, is
// refused unless every version sharing the file accepts the same kind and
// value there in the old library (mayAccept, as Writeback's).
func (m *migration) commandGuard(dir string, ps []*oldParser) {
	g := newGuardOut(dir + "/" + GuardFile)
	parsed := make([]*guard.GuardFile, len(ps))
	formatVersion := guard.FormatVersion
	for i, op := range ps {
		data, ok := op.files[parser.GuardFile]
		if !ok {
			continue
		}
		gf, err := guard.ParseFile(data)
		if err != nil {
			m.refuse("%s/%s: %v", op.p.Dir, parser.GuardFile, err)
			return
		}
		parsed[i] = gf
		formatVersion = gf.FormatVersion
	}
	everyVersion := func(a guard.Acceptance) bool {
		for _, gf := range parsed {
			if gf == nil || !containsAcceptance(gf.Accepted, a) {
				return false
			}
		}
		return true
	}
	for i, op := range ps {
		if parsed[i] == nil {
			continue
		}
		from := op.p.Dir + "/" + parser.GuardFile
		for _, a := range parsed[i].Accepted {
			switch a.Scope {
			case guard.ScopeLibrary:
				m.refuse("%s: scope library belongs in the library root's %s, not a parser's. Remove it first", from, GuardFile)
			case guard.ScopeParser:
				if everyVersion(a) {
					m.add(g, a, from)
					continue
				}
				for _, rel := range sortedNames(op.files) {
					nr, shared := op.newRel(rel)
					if nr == "" || rel == parser.GuardFile {
						continue
					}
					if shared && !strings.Contains(strings.ToLower(string(op.files[rel])), strings.ToLower(a.Value)) {
						continue
					}
					if !m.mayAccept(dir, op, rel, a, from) {
						continue
					}
					b := a
					b.Scope = nr
					m.add(g, b, from)
				}
			default:
				// Moved by its path, also when the file is gone.
				nr, _ := op.newRel(a.Scope)
				if nr == "" {
					m.refuse("%s: an acceptance for %s, a path the new layout has no place for. Remove it first", from, a.Scope)
					continue
				}
				if !m.mayAccept(dir, op, a.Scope, a, from) {
					continue
				}
				b := a
				b.Scope = nr
				m.add(g, b, from)
			}
		}
	}
	m.writeGuard(g, formatVersion)
}

// mayAccept refuses an acceptance by op of its file rel (folder-relative)
// when the file goes to a file other versions of the command share
// (command.yaml, templates.yaml, a template, a revision, notes) and one of
// them doesn't accept the same kind and value for its own copy in the old
// library: the acceptance would widen to it. Each version's manifest.yaml
// comes from command.yaml, so a one-version acceptance there is always
// refused.
func (m *migration) mayAccept(dir string, op *oldParser, rel string, a guard.Acceptance, from string) bool {
	nr, shared := op.newRel(rel)
	if !shared {
		return true
	}
	var missing []string
	for _, other := range m.commands[dir] {
		if other == op || !sharesFile(op, other, rel) {
			continue
		}
		if !m.oldGuard.covering(other.p.Dir + "/" + rel)[[2]string{a.Kind, a.Value}] {
			missing = append(missing, other.p.Dir)
		}
	}
	if len(missing) == 0 {
		return true
	}
	m.refuse("%s: accepting %s %q for %s/%s would accept it for %s too, which share %s/%s in the new layout and don't accept it. Accept it in each of them, or remove it, first", from, a.Kind, a.Value, op.p.Dir, rel, strings.Join(missing, ", "), dir, nr)
	return false
}

// sharesFile reports whether other's file rel goes to the same new file as
// op's.
func sharesFile(op, other *oldParser, rel string) bool {
	switch rel {
	case parser.TemplateFile:
		return other.template == op.template
	case parser.SchemaFile:
		return other.revision == op.revision
	}
	return true
}

// guardValues is the values the sample guard, with no acceptance, finds in
// a schema file on its own, as one comparable string.
func guardValues(schema []byte) string {
	_, vals, err := guard.ScanValues(fstest.MapFS{parser.SchemaFile: {Data: schema, Mode: 0o644}}, nil)
	if err != nil {
		return "error: " + err.Error()
	}
	var b strings.Builder
	for _, v := range vals {
		fmt.Fprintf(&b, "%s\x00%s\n", v.Kind, v.Value)
	}
	return b.String()
}

// guardIndex is a library's acceptances in the shape of parser folders:
// the root guard.yaml's, and each parser folder's.
type guardIndex struct {
	root    []guard.Acceptance
	parsers map[string][]guard.Acceptance
}

func newGuardIndex(fsys fs.FS, pdirs []string) *guardIndex {
	read := func(p string) []guard.Acceptance {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil
		}
		gf, err := guard.ParseFile(data)
		if err != nil {
			return nil
		}
		return gf.Accepted
	}
	idx := &guardIndex{root: read(GuardFile), parsers: map[string][]guard.Acceptance{}}
	for _, d := range pdirs {
		idx.parsers[d] = read(d + "/" + GuardFile)
	}
	return idx
}

// covering returns the (kind, value) pairs an acceptance covers at file.
func (g *guardIndex) covering(file string) map[[2]string]bool {
	out := map[[2]string]bool{}
	for _, a := range g.root {
		if a.Scope == guard.ScopeLibrary || a.Scope == file {
			out[[2]string{a.Kind, a.Value}] = true
		}
	}
	if parts := strings.SplitN(file, "/", 4); len(parts) == 4 {
		pdir := strings.Join(parts[:3], "/")
		for _, a := range g.parsers[pdir] {
			if a.Scope == guard.ScopeParser || a.Scope == parts[3] {
				out[[2]string{a.Kind, a.Value}] = true
			}
		}
	}
	return out
}

// oldSnapshot reads the library at the root of fsys into memory once: every
// folder and file but .git and the write lock, non-regular entries kept as
// entries for the loader to report.
func oldSnapshot(fsys fs.FS) (fstest.MapFS, error) {
	out := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case p == ".":
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case p == parser.LockFile:
		case d.IsDir():
			out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
		case !d.Type().IsRegular():
			out[p] = &fstest.MapFile{Mode: d.Type()}
		default:
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
		return nil
	})
	return out, err
}

// withoutGuardFiles is a copy of fsys with every guard.yaml left out.
func withoutGuardFiles(fsys fs.FS) fstest.MapFS {
	out := fstest.MapFS{}
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || p == ".":
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.IsDir():
			out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
		case d.Name() == GuardFile:
		case !d.Type().IsRegular():
			out[p] = &fstest.MapFile{Mode: d.Type()}
		default:
			if data, err := fs.ReadFile(fsys, p); err == nil {
				out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
			}
		}
		return nil
	})
	return out
}

// masked shows the first two characters of a value, as the guard's
// previews do.
func masked(v string) string {
	if len(v) <= 2 {
		return strings.Repeat("*", len(v))
	}
	return v[:2] + strings.Repeat("*", len(v)-2)
}

func containsAcceptance(as []guard.Acceptance, a guard.Acceptance) bool {
	for _, b := range as {
		if b == a {
			return true
		}
	}
	return false
}

// rootGuard writes the library root's guard.yaml, each file scope moved
// with its file.
func (m *migration) rootGuard(data []byte) {
	gf, err := guard.ParseFile(data)
	if err != nil {
		m.refuse("%s: %v", GuardFile, err)
		return
	}
	g := newGuardOut(GuardFile)
	for _, a := range gf.Accepted {
		if parts := strings.SplitN(a.Scope, "/", 4); a.Scope != guard.ScopeLibrary && a.Scope != guard.ScopeParser && len(parts) >= 3 {
			// A file of a parser folder is moved by its path, also when
			// the file is gone; any other path must be a platform's.
			op := m.parsers[strings.Join(parts[:3], "/")]
			nr := ""
			if op != nil && len(parts) == 4 {
				nr, _ = op.newRel(parts[3])
			}
			if nr == "" {
				m.refuse("%s: an acceptance for %s, a path the new layout has no place for. Remove it first", GuardFile, a.Scope)
				continue
			}
			if !m.mayAccept(m.dirs[op.p.Dir], op, parts[3], a, GuardFile) {
				continue
			}
			a.Scope = m.dirs[op.p.Dir] + "/" + nr
		}
		m.add(g, a, GuardFile)
	}
	m.writeGuard(g, gf.FormatVersion)
}

// verify loads the new library and compares its test results and guard
// findings with the old library's, recording every difference.
func (m *migration) verify(gottpVersion string) {
	nl, err := Load(m.out)
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		for _, p := range le.Problems {
			m.res.Differences = append(m.res.Differences, "the new library has a load problem the old one doesn't: "+p.Error())
		}
	case err != nil:
		m.res.Differences = append(m.res.Differences, "the new library doesn't load: "+err.Error())
	}
	for _, w := range nl.Warnings {
		m.note("warning in the new library: %s", w.Error())
	}

	before := migrateResults(m.lib.Parsers, gottpVersion)
	after := migrateResults(append(append([]*parser.Parser(nil), nl.Parsers...), nl.unplaced...), gottpVersion)
	for _, id := range sortedNames(before) {
		a, ok := after[id]
		switch {
		case !ok:
			m.res.Differences = append(m.res.Differences, id+": the new library has no such parser")
		case a != before[id]:
			m.res.Differences = append(m.res.Differences, id+": test results differ: "+firstDifference(before[id], a))
		}
	}
	for _, id := range sortedNames(after) {
		if _, ok := before[id]; !ok {
			m.res.Differences = append(m.res.Differences, id+": a parser the old library doesn't have")
		}
	}

	og, oerr := guard.Scan(m.old, nil)
	ng, nerr := guard.Scan(nl.GuardView(), nil)
	if oerr != nil || nerr != nil {
		m.res.Differences = append(m.res.Differences, fmt.Sprintf("the sample guard can't run (old library: %v; new library: %v)", oerr, nerr))
		return
	}
	m.compareFindings(nl, "", og, ng)

	// The same files with no acceptance at all: the values themselves.
	orw, oerr := guard.Scan(withoutGuardFiles(m.old), nil)
	nrw, nerr := guard.Scan(withoutGuardFiles(nl.GuardView()), nil)
	if oerr != nil || nerr != nil {
		m.res.Differences = append(m.res.Differences, fmt.Sprintf("the sample guard can't run without acceptances (old library: %v; new library: %v)", oerr, nerr))
		return
	}
	m.compareFindings(nl, " (with no acceptance)", orw, nrw)

	// Acceptance reach: whatever an acceptance covers in the new library,
	// one of the same kind and value covers at the same path in the old.
	var pdirs []string
	for _, p := range append(append([]*parser.Parser(nil), nl.Parsers...), nl.unplaced...) {
		pdirs = append(pdirs, p.Dir)
	}
	view := nl.GuardView()
	newGuard := newGuardIndex(view, pdirs)
	_ = fs.WalkDir(view, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == GuardFile {
			return nil
		}
		was := m.oldGuard.covering(p)
		now := newGuard.covering(p)
		var keys []string
		for kv := range now {
			if !was[kv] {
				keys = append(keys, kv[0]+" "+masked(kv[1]))
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			m.res.Differences = append(m.res.Differences, fmt.Sprintf("an acceptance of %s covers %s (%s) in the new library, and none did in the old one", k, p, nl.RealPath(p)))
		}
		return nil
	})
}

// compareFindings records the differences between two guard results.
func (m *migration) compareFindings(nl *Library, how string, og, ng *guard.Result) {
	ok, nk := guardKeys(og), guardKeys(ng)
	for _, k := range sortedNames(ok) {
		if d := ok[k] - nk[k]; d > 0 {
			m.res.Differences = append(m.res.Differences, "a guard finding of the old library is gone"+how+": "+k)
		}
	}
	for _, k := range sortedNames(nk) {
		if d := nk[k] - ok[k]; d > 0 {
			m.res.Differences = append(m.res.Differences, "a guard finding the old library doesn't have"+how+": "+nl.RealPath(strings.SplitN(k, " ", 2)[0])+" "+k)
		}
	}
}

// migrateResults runs the checks a test run does on each parser, by id:
// its check result as JSON, and its stamp information.
func migrateResults(ps []*parser.Parser, gottpVersion string) map[string]string {
	out := map[string]string{}
	for _, p := range ps {
		c := checkOne(p)
		var b strings.Builder
		if c.err != nil {
			b.WriteString("the checks can't run: " + c.err.Error())
		} else {
			if ModelMadeUnapproved(p.Manifest) {
				markUnapproved(c.res)
			}
			p.Classify(c.res, gottpVersion)
			data, err := json.MarshalIndent(c.res, "", "  ")
			if err != nil {
				data = []byte(err.Error())
			}
			b.Write(data)
		}
		if gottpVersion != "" {
			if info, ok := stampInfo(p, gottpVersion); ok {
				b.WriteString("\ninformation: " + info.Message)
			}
		}
		out[p.Dir] = b.String()
	}
	return out
}

// firstDifference shows the first line where two results differ.
func firstDifference(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return fmt.Sprintf("line %d was %q, is %q", i+1, strings.TrimSpace(x), strings.TrimSpace(y))
		}
	}
	return "(no line differs)"
}

// guardKeys counts a guard result's findings and problems. A finding in a
// manifest.yaml is counted without its line and column: the new layout
// puts each version's manifest together from command.yaml, so its lines
// move.
func guardKeys(r *guard.Result) map[string]int {
	out := map[string]int{}
	for _, f := range r.Findings {
		line, col := f.Line, f.Column
		if path.Base(f.File) == parser.ManifestFile {
			line, col = 0, 0
		}
		out[fmt.Sprintf("%s line %d:%d %s (%s %s %s %s) %q", f.File, line, col, f.Kind, f.Layer, f.Rule, f.Variable, f.Pointer, f.Preview)]++
	}
	for _, p := range r.Problems {
		out["problem: "+p.Error()]++
	}
	return out
}

// The old reader: library/load.go as it was before #667 (commit
// b16fc5d3), kept private to the migration.

// oldLibrary is a library loaded in the layout before ADR 0005.
type oldLibrary struct {
	Config    Config
	Platforms []*Platform
	Parsers   []*parser.Parser
	unplaced  []*parser.Parser
}

func oldLoad(fsys fs.FS) (*oldLibrary, error) {
	l := &oldLoader{fsys: fsys, lib: &oldLibrary{}}
	l.load()
	if len(l.problems) > 0 {
		sort.SliceStable(l.problems, func(i, j int) bool { return l.problems[i].Path < l.problems[j].Path })
		return l.lib, &parser.LoadError{Problems: l.problems}
	}
	return l.lib, nil
}

type oldLoader struct {
	fsys     fs.FS
	lib      *oldLibrary
	problems []*parser.Problem
}

func (l *oldLoader) fail(path, format string, args ...any) {
	l.problems = append(l.problems, &parser.Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (l *oldLoader) dirs(dir string, allowed map[string]bool, level string) (sub []string, files map[string]bool) {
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

func (l *oldLoader) load() {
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

func (l *oldLoader) loadPlatform(dir string) {
	versions, files := l.dirs(dir, map[string]bool{PlatformFile: true},
		"a platform folder (expected platform.yaml and software version folders)")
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

func (l *oldLoader) checkStems(plat *Platform) {
	single := map[string]string{}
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

func (l *oldLoader) loadVersion(plat *Platform, v, vdir string) {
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
