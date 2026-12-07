package library

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// Writeback maps files written to the library's view (Library.View) to
// the library's own files, arranged by command (ADR 0005), reading the
// library as it is now from fsys. It is how the steps that write a parser
// folder (approve, stamp, sample add, a new or saved parser, the guard's
// acceptances, the anonymizer) write a library:
//
//   - a parser's manifest.yaml updates its command's command.yaml (the
//     command, its sensitive tags, and the samples of the parser's
//     software version), its template's entry in templates.yaml
//     (provenance, and the revision it fills) and its version list;
//   - template.ttp and schema.yang: the template or revision the version
//     list names is changed in place when no other software version uses
//     it, or every one that does is written now with the same change, or
//     (the shared-change rule, below) the change passes for each of them;
//     a published revision never is. Otherwise the parser gets an
//     identical template or revision the command has already, or the
//     next number, and only its version list is repointed. A template's provenance belongs to it:
//     a new gottp_version alone (a stamp) updates its entry in
//     templates.yaml in place, but a change of what vouches for it
//     (accepted, generator, ...) is held to the same rule as its bytes,
//     so approving one version never approves another;
//   - samples/, expected/ and evidence/ go to the command's folder for
//     the parser's software version; guard.yaml to the command's
//     guard.yaml, its scopes relative to the command folder. A new
//     acceptance of scope parser becomes acceptances of the parser's own
//     files (see below).
//
// What every software version of a command shares is changed from one
// version's write only when that can't weaken another version's guard,
// unless opts confirm it (WritebackOptions.CommandWide): a sensitive tag
// may be added command-wide, but removing or weakening one needs every
// version of the command written with the same tags, or the confirmation;
// a new acceptance whose value is in a template, revision or command file
// another version uses needs every such version written with the same
// acceptance, or the confirmation, and so does removing or changing an
// acceptance other versions use (scope parser, or of a shared file).
//
// Files outside the parser folders are returned as they are, except the
// root guard.yaml, whose scopes are mapped back. A published schema
// revision is never written: that is an error. A library with load
// errors of its layout (a version list or command folder that doesn't
// add up) is refused: which versions share a file can't be told.
//
// The shared-change rule (ADR 0005): a shared template or draft revision
// changed for versions the write doesn't write alike is changed in place
// only when it still passes gate 1, gate 2 and the compare for each of
// them (SharedChangeError lists the conditions); otherwise Writeback
// returns a *SharedChangeError naming them. With WritebackOptions.NewNumber
// the change always goes to a new number for the versions written alone,
// and no other version changes. A library that doesn't load is never
// written.
func Writeback(fsys fs.FS, files []parser.File, opts ...WritebackOptions) ([]parser.File, error) {
	var o WritebackOptions
	for _, x := range opts {
		o.CommandWide = append(o.CommandWide, x.CommandWide...)
		o.allWide = o.allWide || x.allWide
		o.InMemory = o.InMemory || x.InMemory
		o.NewNumber = o.NewNumber || x.NewNumber
		o.checkWriters = o.checkWriters || x.checkWriters
		o.noClaims = o.noClaims || x.noClaims
		o.YANGDirs = append(o.YANGDirs, x.YANGDirs...)
	}
	a := assemble(fsys)
	if len(a.problems) > 0 && !o.InMemory {
		var msgs []string
		for _, p := range a.problems {
			msgs = append(msgs, p.Path+": "+p.Message)
		}
		return nil, fmt.Errorf("the library has load errors, so a write can't tell which software versions share a file; fix them first: %s", strings.Join(msgs, "; "))
	}
	if !o.InMemory {
		// Nor one whose parsers don't load (a sample file missing, say):
		// what a change does to them can't be checked.
		if _, err := Load(fsys); err != nil {
			return nil, fmt.Errorf("the library doesn't load, so a write can't check what it does to the software versions that share a file; fix it first: %w", err)
		}
	}
	if o.NewNumber {
		// A new number, asked for: only the versions written move to it,
		// whether or not the change would hold for the others.
		o.noClaims = true
		w := newWriteback(a, o)
		out, err := w.run(files)
		if err != nil {
			return nil, err
		}
		if err := w.untouched(out); err != nil {
			return nil, err
		}
		return out, nil
	}
	w := newWriteback(a, o)
	out, err := w.run(files)
	if err != nil || o.InMemory || len(w.claims) == 0 {
		return out, err
	}
	// The shared-change rule (ADR 0005): a shared template or draft
	// revision changed in place must still pass for every other software
	// version that uses it.
	failing, warnings, err := w.sharedFailures(out)
	if err != nil || len(failing) == 0 {
		return out, err
	}
	return nil, w.sharedChangeError(failing, warnings)
}

// WritebackOptions are a write's confirmations.
type WritebackOptions struct {
	// CommandWide confirms that a change to what every software version
	// of a command shares (removing or weakening a sensitive tag, or a
	// guard acceptance that must cover a template, revision or command
	// file other software versions use too) may reach these parsers (view
	// ids, "<platform>/<software_version>/<command_stem>"): the versions
	// a *CommandWideError named, as a person confirmed them. A write that
	// would reach any other version is refused, naming every version it
	// reaches.
	CommandWide []string
	// allWide confirms every command-wide reach: RealCopy's in-memory
	// copy only.
	allWide bool
	// InMemory says the files returned are never written to the library:
	// an in-memory copy of it (what a guard checks, an anonymized copy) or
	// a test's fixture. A library with load errors is mapped then too,
	// instead of refused. The shared-change rule isn't checked (the write
	// that saves it is): a change to a shared template or draft revision
	// gives the writing version its own number, and no other version's
	// view changes.
	InMemory bool
	// NewNumber saves a change to a shared template or draft revision as
	// a new number, and repoints only the software versions written to
	// it, whether or not the change would hold for the others: the shared
	// one keeps its content for every other version, so none of them
	// changes behaviour. It is how the shared-change rule's refusal (a
	// *SharedChangeError) is answered.
	NewNumber bool
	// checkWriters holds the versions the write is made through to the
	// shared-change rule too (WriteTemplate: a change addressed to a
	// template, not made for one version).
	checkWriters bool
	// noClaims changes no shared template or revision in place for a
	// version the write doesn't write alike: the writing versions get
	// their own number (NewNumber's second pass).
	noClaims bool
	// YANGDir is TestOptions.YANGDir: a module folder a person supplies,
	// which the shared-change rule's checks of parsers bound to a
	// standard YANG model read after the library's yang/ folder. Never
	// written.
	YANGDirs []fs.FS
}

func newWriteback(a *assembly, o WritebackOptions) *writeback {
	return &writeback{a: a, opts: o, docs: map[string]*doc{}, alloc: map[string]map[int]bool{}, written: map[string][]byte{}, entries: map[string]TemplateEntry{}, tags: map[string]map[string]string{}, guardVals: map[string]map[string]bool{}, claims: map[string]*claim{}, cmdGuards: map[string]*cmdGuard{}, directGuards: map[string]bool{}}
}

// claim is a shared template or draft revision this write changes in
// place for software versions it doesn't write: the bytes it gets, and
// the parsers (view folders) whose write asked for them.
type claim struct {
	cdir, kind string
	n          int
	data       []byte
	writers    map[string]bool
}

func claimKey(cdir, kind string, n int) string { return fmt.Sprintf("%s/%s/%d", cdir, kind, n) }

type writeback struct {
	a    *assembly
	opts WritebackOptions
	// byDir are this write's intents, by view parser folder.
	byDir map[string]*intent
	// tags are each written command's sensitive tags after the write, by
	// command folder.
	tags map[string]map[string]string
	// guardVals are the "<kind>\x00<value>" pairs each written parser's
	// guard.yaml accepts, by view parser folder.
	guardVals map[string]map[string]bool
	// cmdGuards are the command guard.yaml files the write changes, by
	// command folder: every written version's acceptances are merged.
	cmdGuards map[string]*cmdGuard
	// directGuards are the command folders whose guard.yaml the write
	// carries as it is, not through a version's view.
	directGuards map[string]bool
	// docs are the YAML files the writes change, by library path.
	docs map[string]*doc
	// alloc are the template ("<command dir>/t") and revision ("<command
	// dir>/s") numbers this write has taken.
	alloc map[string]map[int]bool
	// written and entries are the files and template entries this write
	// has numbered, by path and by "<command dir>/<n>".
	written map[string][]byte
	entries map[string]TemplateEntry
	out     []parser.File
	// claims are the shared templates and draft revisions this write
	// changes in place for versions it doesn't write, by claimKey.
	claims map[string]*claim
	// wide are the command-wide reaches the write's checks found, each
	// a *CommandWideError: every one is collected before the write is
	// refused, so the refusal names every version it reaches.
	wide []*CommandWideError
}

// doc is one YAML file of the layout, decoded, with whether a write
// changed it.
type doc struct {
	value   any
	changed bool
	// orig is the file as decoded, encoded again: a write that leaves the
	// value as it was writes nothing.
	orig []byte
}

func (w *writeback) run(files []parser.File) ([]parser.File, error) {
	groups := map[string][]parser.File{}
	var dirs []string
	for _, f := range files {
		if dir, ok := w.viewDir(f.Path); ok {
			if _, seen := groups[dir]; !seen {
				dirs = append(dirs, dir)
			}
			groups[dir] = append(groups[dir], f)
			continue
		}
		if parts := strings.Split(f.Path, "/"); len(parts) == 4 && parts[1] == CommandsDir && parts[3] == GuardFile {
			// A command's guard.yaml written as it is: a version's
			// guard.yaml in the same write is refused (finishGuards).
			w.directGuards[path.Dir(f.Path)] = true
		}
		if f.Path == GuardFile && f.Data != nil {
			data, err := w.rootGuard(f.Data)
			if err != nil {
				return nil, err
			}
			f = parser.File{Path: f.Path, Data: data}
		}
		w.out = append(w.out, f)
	}
	sort.Strings(dirs)
	var intents []*intent
	for _, dir := range dirs {
		in, err := w.intent(dir, groups[dir])
		if err != nil {
			return nil, err
		}
		intents = append(intents, in)
	}
	w.byDir = map[string]*intent{}
	for _, in := range intents {
		w.byDir[in.vdir] = in
	}
	w.resolve(intents)
	if err := w.checkTags(intents); err != nil {
		return nil, err
	}
	if err := w.checkEntries(intents); err != nil {
		return nil, err
	}
	for _, in := range intents {
		if err := w.emit(in); err != nil {
			return nil, err
		}
	}
	if err := w.finishGuards(); err != nil {
		return nil, err
	}
	if err := w.wideRefusal(); err != nil {
		return nil, err
	}
	var paths []string
	for p, d := range w.docs {
		if d.changed {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		data, err := encodeYAML(w.docs[p].value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if w.docs[p].orig != nil && bytes.Equal(data, w.docs[p].orig) {
			continue
		}
		w.out = append(w.out, parser.File{Path: p, Data: data})
	}
	return w.out, nil
}

// viewDir returns the parser folder of the view a path is in:
// "<platform>/<software_version>/<command_stem>", for any second part but
// the platform's own folders.
func (w *writeback) viewDir(p string) (string, bool) {
	parts := strings.SplitN(p, "/", 4)
	if len(parts) < 4 || reservedFolders[parts[1]] {
		return "", false
	}
	return parts[0] + "/" + parts[1] + "/" + parts[2], true
}

// load returns the decoded YAML file at p, read from the library on first
// use; nil when there is none.
func (w *writeback) load(p string, decode func([]byte) (any, error)) (*doc, error) {
	if d, ok := w.docs[p]; ok {
		return d, nil
	}
	data, err := fs.ReadFile(w.a.fsys, p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	orig, err := encodeYAML(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	d := &doc{value: v, orig: orig}
	w.docs[p] = d
	return d, nil
}

// intent is what one write to a parser folder of the view wants.
type intent struct {
	vdir, plat, folder, stem, cdir string
	// p is the parser as the library has it now; a new parser's has no
	// template or revision.
	p *assembledParser
	// m is the manifest written, or nil.
	m *parser.Manifest
	// rest are the parser's other files written (samples, approved
	// outputs, version evidence, guard.yaml).
	rest []parser.File
	// curT, curEntry and curS are the template, its templates.yaml entry
	// and the revision the parser has now; desT, desProv and desS what
	// the write wants.
	curT, desT []byte
	curEntry   TemplateEntry
	desProv    parser.Provenance
	curS, desS []byte
	// curB and desB are the binding to a standard YANG model the parser
	// has now and the one the write wants (its manifest's binding); nil
	// for none. binding is the number desB gets: a binding number never
	// changes once written, so a different binding is another number.
	curB, desB  []parser.StandardModule
	binding     int
	template    int
	schema      int
	writeT      bool
	writeS      bool
	cfgDoc      *doc
	tmplDoc     *doc
	listDoc     *doc
	listPath    string
	hadTemplate bool
	// bindErr is why bindings.yaml can't be read.
	bindErr error
}

func (w *writeback) intent(vdir string, files []parser.File) (*intent, error) {
	parts := strings.Split(vdir, "/")
	in := &intent{vdir: vdir, plat: parts[0], folder: parts[1], stem: parts[2]}
	in.cdir = in.plat + "/" + CommandsDir + "/" + in.stem
	var tmpl, schema *parser.File
	for i, f := range files {
		switch strings.TrimPrefix(f.Path, vdir+"/") {
		case parser.ManifestFile:
			m, err := parser.ParseManifest(f.Data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			if parser.CleanName(m.SoftwareVersion) != in.folder || m.CommandStem != in.stem {
				return nil, fmt.Errorf("%s: software_version %q and command_stem %q don't name the parser %s", f.Path, m.SoftwareVersion, m.CommandStem, vdir)
			}
			in.m = m
		case parser.TemplateFile:
			tmpl = &files[i]
		case parser.SchemaFile:
			schema = &files[i]
		default:
			in.rest = append(in.rest, f)
		}
	}
	var err error
	if in.cfgDoc, err = w.load(in.cdir+"/"+CommandFile, func(b []byte) (any, error) { return ParseCommandConfig(b) }); err != nil {
		return nil, err
	}
	if in.tmplDoc, err = w.load(in.cdir+"/"+TemplatesFile, func(b []byte) (any, error) { return ParseTemplatesConfig(b) }); err != nil {
		return nil, err
	}
	in.listPath = in.plat + "/" + VersionsDir + "/" + in.folder + ".yaml"
	if in.listDoc, err = w.load(in.listPath, func(b []byte) (any, error) { return ParseVersionList(b) }); err != nil {
		return nil, err
	}
	in.p = w.a.parsers[vdir]
	if in.p == nil {
		if in.m == nil {
			return nil, fmt.Errorf("%s: no such parser, and no %s to make it from", vdir, parser.ManifestFile)
		}
		in.p = &assembledParser{platform: in.plat, version: in.folder, stem: in.stem}
	}
	if in.p.template != 0 {
		in.hadTemplate = true
		in.curT, _ = fs.ReadFile(w.a.fsys, fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, in.p.template))
		if in.tmplDoc != nil {
			in.curEntry = in.tmplDoc.value.(*TemplatesConfig).Templates[in.p.template]
		}
	}
	if in.p.schema != 0 {
		in.curS, _ = fs.ReadFile(w.a.fsys, fmt.Sprintf("%s/%s/%d.yang", in.cdir, SchemaDir, in.p.schema))
	}
	if in.p.binding != 0 {
		if c := w.a.commands[in.plat+"/"+in.stem]; c != nil {
			in.curB = c.bindingsOf()[in.p.binding].Modules
		}
	}
	in.desB = in.curB
	if in.m != nil {
		in.desB = in.m.Binding
	}
	in.desT, in.desProv, in.desS = in.curT, in.curEntry.Provenance, in.curS
	if tmpl != nil {
		in.desT = tmpl.Data
	}
	if in.m != nil {
		in.desProv = in.m.Provenance
	}
	if schema != nil {
		in.desS = schema.Data
	}
	if !in.hadTemplate && tmpl == nil {
		return nil, fmt.Errorf("%s: a new parser needs its %s", vdir, parser.TemplateFile)
	}
	for _, f := range in.rest {
		if f.Path != vdir+"/"+parser.GuardFile || f.Data == nil {
			continue
		}
		if gf, err := guard.ParseFile(f.Data); err == nil {
			vals := map[string]bool{}
			for _, acc := range gf.Accepted {
				vals[acc.Kind+"\x00"+acc.Value] = true
			}
			w.guardVals[vdir] = vals
		}
	}
	return in, nil
}

// users returns the parsers of the library that point at template (kind
// "t") or revision ("s") n of the command at in.cdir.
func (w *writeback) users(in *intent, kind string, n int) []string {
	var out []string
	for dir, p := range w.a.parsers {
		if p.platform != in.plat || p.stem != in.stem {
			continue
		}
		if kind == "t" && p.template == n || kind == "s" && p.schema == n {
			out = append(out, dir)
		}
	}
	return out
}

// agree reports whether every parser pointing at n (users) is written now
// and wants the same of it (same).
func agree(users []string, byDir map[string]*intent, same func(*intent) bool) bool {
	for _, u := range users {
		o := byDir[u]
		if o == nil || !same(o) {
			return false
		}
	}
	return true
}

func (w *writeback) published(in *intent, n int) bool {
	c := w.a.commands[in.plat+"/"+in.stem]
	if c == nil || c.revisions == nil {
		return false
	}
	_, ok := c.revisions.Revisions[n]
	return ok
}

// resolve decides each written parser's template and revision numbers: a
// template or revision is changed in place only when every software
// version pointing at it is written now and wants the same change (and a
// revision only when it isn't published); otherwise the parser gets an
// identical one the command has, or the next number, and only it is
// repointed.
func (w *writeback) resolve(intents []*intent) {
	byDir := map[string]*intent{}
	for _, in := range intents {
		byDir[in.vdir] = in
	}
	for _, in := range intents {
		w.resolveBinding(in)
	}
	for _, in := range intents {
		n := in.p.schema
		switch {
		case in.desS == nil:
			in.schema = 0
		case n != 0 && bytes.Equal(in.desS, in.curS):
			in.schema = n
		case w.identical(in, "s", in.desS, TemplateEntry{}) != 0:
			in.schema = w.identical(in, "s", in.desS, TemplateEntry{})
		case n != 0 && !w.published(in, n) && agree(w.users(in, "s", n), byDir, func(o *intent) bool { return bytes.Equal(o.desS, in.desS) }):
			in.schema, in.writeS = n, true
			w.written[fmt.Sprintf("%s/%s/%d.yang", in.cdir, SchemaDir, n)] = in.desS
		case n != 0 && !w.published(in, n) && w.claim(in, "s", n, in.desS):
			// A shared draft changed for versions this write doesn't
			// write: in place, if it passes for each of them (Writeback).
			in.schema, in.writeS = n, true
			w.written[fmt.Sprintf("%s/%s/%d.yang", in.cdir, SchemaDir, n)] = in.desS
		default:
			in.schema, in.writeS = w.number(in, "s", in.desS, TemplateEntry{})
		}
	}
	// A template is the same when its bytes, the revision it fills and
	// the provenance that vouches for it (sameTemplateEntry: everything
	// but the informational gottp_version stamp) are. Its provenance
	// belongs to it: a new gottp_version alone updates its entry in place,
	// for every version that uses it. A change of what vouches for it
	// (generator, accepted, human_edited, allowlist_version, ...) is
	// made in place only when every version that uses it is written alike
	// (a command-wide confirmation doesn't cover it); otherwise the writing
	// version gets its own copy, so approving one version never approves
	// another.
	for _, in := range intents {
		n := in.p.template
		entry := TemplateEntry{Provenance: in.desProv, Schema: in.schema}
		same := func(o *intent) bool {
			return bytes.Equal(o.desT, in.desT) && sameTemplateEntry(TemplateEntry{Provenance: o.desProv, Schema: o.schema}, entry)
		}
		switch {
		case n != 0 && bytes.Equal(in.desT, in.curT) && sameTemplateEntry(in.curEntry, entry):
			in.template = n
		case w.identical(in, "t", in.desT, entry) != 0:
			in.template = w.identical(in, "t", in.desT, entry)
		case n != 0 && agree(w.users(in, "t", n), byDir, same):
			in.template, in.writeT = n, !bytes.Equal(in.desT, in.curT)
			w.written[fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, n)] = in.desT
		case n != 0 && !bytes.Equal(in.desT, in.curT) && in.curEntry.Schema == in.schema && w.claim(in, "t", n, in.desT):
			// A shared template's text changed for versions this write
			// doesn't write: in place only if the shared-change rule
			// holds for each of them (Writeback), its provenance
			// unchanged among it.
			in.template, in.writeT = n, true
			w.written[fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, n)] = in.desT
		default:
			in.template, in.writeT = w.number(in, "t", in.desT, entry)
		}
		w.entries[fmt.Sprintf("%s/%d", in.cdir, in.template)] = entry
	}
}

// resolveBinding decides the number of the binding a written parser
// points at. A binding number never changes once written: the parser
// keeps its number while its binding is the same, takes the number of an
// identical binding the command has (or this write has numbered), and
// otherwise the command's next number, a new entry in bindings.yaml. No
// entry is ever changed or removed, so no other software version moves.
func (w *writeback) resolveBinding(in *intent) {
	switch {
	case len(in.desB) == 0:
		in.binding = 0
		return
	case in.p.binding != 0 && parser.SameBinding(in.desB, in.curB):
		in.binding = in.p.binding
		return
	}
	path := in.cdir + "/" + BindingsFile
	d, err := w.load(path, func(b []byte) (any, error) { return ParseBindingsConfig(b) })
	if err != nil {
		in.bindErr = err
		return
	}
	if d == nil {
		d = &doc{value: &BindingsConfig{}}
		w.docs[path] = d
	}
	bc := d.value.(*BindingsConfig)
	next := 1
	for _, n := range sortedNumbers(bc.Bindings) {
		if parser.SameBinding(bc.Bindings[n].Modules, in.desB) {
			in.binding = n
			return
		}
		next = max(next, n+1)
	}
	if bc.Bindings == nil {
		bc.Bindings = map[int]Binding{}
	}
	bc.Bindings[next] = Binding{Modules: parser.SortedBinding(in.desB)}
	d.changed = true
	in.binding = next
}

// identical returns the number of a template (kind "t") or revision
// ("s") the command has, or this write has numbered, that holds data (and,
// for a template, entry) already; 0 for none.
func (w *writeback) identical(in *intent, kind string, data []byte, entry TemplateEntry) int {
	sub, ext := TemplatesDir, ".ttp"
	if kind == "s" {
		sub, ext = SchemaDir, ".yang"
	}
	ents, _ := fs.ReadDir(w.a.fsys, in.cdir+"/"+sub)
	for _, e := range ents {
		n := numberedFile(e.Name(), ext)
		if n == 0 {
			continue
		}
		cur, rewritten := w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, n, ext)]
		if !rewritten {
			var err error
			if cur, err = fs.ReadFile(w.a.fsys, in.cdir+"/"+sub+"/"+e.Name()); err != nil {
				continue
			}
		}
		if !bytes.Equal(cur, data) {
			continue
		}
		if kind == "t" {
			have, ok := w.entries[fmt.Sprintf("%s/%d", in.cdir, n)]
			if !ok && in.tmplDoc != nil {
				have, ok = in.tmplDoc.value.(*TemplatesConfig).Templates[n]
			}
			if !ok || !sameTemplateEntry(have, entry) {
				continue
			}
		}
		return n
	}
	for n := range w.alloc[in.cdir+"/"+kind] {
		if f, ok := w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, n, ext)]; ok && bytes.Equal(f, data) {
			if kind == "s" || sameTemplateEntry(w.entries[fmt.Sprintf("%s/%d", in.cdir, n)], entry) {
				return n
			}
		}
	}
	return 0
}

// number returns the number of a template (kind "t") or revision ("s") of
// in's command holding data (and, for a template, entry): one the command
// has already, or has been given in this write, else the next free one,
// which is to be written.
func (w *writeback) number(in *intent, kind string, data []byte, entry TemplateEntry) (int, bool) {
	sub, ext := TemplatesDir, ".ttp"
	if kind == "s" {
		sub, ext = SchemaDir, ".yang"
	}
	key := in.cdir + "/" + kind
	if w.alloc[key] == nil {
		w.alloc[key] = map[int]bool{}
	}
	next := 1
	ents, _ := fs.ReadDir(w.a.fsys, in.cdir+"/"+sub)
	for _, e := range ents {
		n := numberedFile(e.Name(), ext)
		if n == 0 {
			continue
		}
		next = max(next, n+1)
		cur, rewritten := w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, n, ext)]
		if !rewritten {
			var err error
			if cur, err = fs.ReadFile(w.a.fsys, in.cdir+"/"+sub+"/"+e.Name()); err != nil {
				continue
			}
		}
		if !bytes.Equal(cur, data) {
			continue
		}
		if kind == "t" && (in.tmplDoc == nil || !sameTemplateEntry(in.tmplDoc.value.(*TemplatesConfig).Templates[n], entry)) {
			continue
		}
		if kind == "s" && w.published(in, n) {
			continue
		}
		return n, false
	}
	for n := range w.alloc[key] {
		next = max(next, n+1)
		if f, ok := w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, n, ext)]; ok && bytes.Equal(f, data) {
			if kind == "s" || sameTemplateEntry(w.entries[fmt.Sprintf("%s/%d", in.cdir, n)], entry) {
				return n, false
			}
		}
	}
	if c := w.a.commands[in.plat+"/"+in.stem]; c != nil && kind == "s" && c.revisions != nil {
		for n := range c.revisions.Revisions {
			next = max(next, n+1)
		}
	}
	w.alloc[key][next] = true
	if kind == "t" {
		w.entries[fmt.Sprintf("%s/%d", in.cdir, next)] = entry
	}
	w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, next, ext)] = data
	return next, true
}

// commandTitle is what a command.yaml is for: its command, or a
// multi-input parser's name.
func commandTitle(c *CommandConfig) string {
	if c.MultiInput() {
		return c.Name
	}
	return c.Command
}

func sameEntry(a, b TemplateEntry) bool {
	return a.Schema == b.Schema && sameProvenance(a.Provenance, b.Provenance)
}

// sameTemplateEntry reports whether two entries are of the same template:
// the same revision and the same provenance but for gottp_version, the
// informational stamp of the gottp that last vouched for it.
func sameTemplateEntry(a, b TemplateEntry) bool {
	a.Provenance.GottpVersion, b.Provenance.GottpVersion = "", ""
	return sameEntry(a, b)
}

// checkEntries refuses two versions written together that give the same
// template different provenance: templates.yaml holds one.
func (w *writeback) checkEntries(intents []*intent) error {
	by := map[string]*intent{}
	for _, in := range intents {
		if in.m == nil {
			continue
		}
		k := fmt.Sprintf("%s/%d", in.cdir, in.template)
		if o := by[k]; o != nil && !sameProvenance(o.desProv, in.desProv) {
			return fmt.Errorf("%s and %s give template %d of %s different provenance, and %s holds one: write them alike", o.vdir, in.vdir, in.template, in.cdir, TemplatesFile)
		}
		by[k] = in
	}
	return nil
}

// emit writes one parser's files and updates its command's and version's
// YAML files.
func (w *writeback) emit(in *intent) error {
	if len(in.desB) > 0 && in.desS != nil {
		return fmt.Errorf("%s: the parser has a %s and a binding to a standard YANG model: a software version uses the command's own schema or a binding, never both", in.vdir, parser.SchemaFile)
	}
	if in.bindErr != nil {
		return in.bindErr
	}
	old := in.p
	p := &assembledParser{platform: in.plat, version: in.folder, stem: in.stem, template: in.template, schema: in.schema, binding: in.binding}
	if in.writeS {
		w.put(fmt.Sprintf("%s/%s/%d.yang", in.cdir, SchemaDir, in.schema), in.desS)
		if err := w.recordBasedOn(in); err != nil {
			return err
		}
	}
	if in.writeT {
		w.put(fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, in.template), in.desT)
	}
	var guardData []byte
	hasGuard := false
	for _, f := range in.rest {
		rel := strings.TrimPrefix(f.Path, in.vdir+"/")
		if rel == parser.GuardFile {
			guardData, hasGuard = f.Data, true
			continue
		}
		w.put(in.cdir+"/"+p.realRel(rel), f.Data)
	}

	// templates.yaml: the template's provenance and revision.
	entry := TemplateEntry{Provenance: in.desProv, Schema: in.schema}
	if in.tmplDoc == nil {
		if d := w.docs[in.cdir+"/"+TemplatesFile]; d != nil {
			in.tmplDoc = d
		} else {
			in.tmplDoc = &doc{value: &TemplatesConfig{}}
			w.docs[in.cdir+"/"+TemplatesFile] = in.tmplDoc
		}
	}
	tc := in.tmplDoc.value.(*TemplatesConfig)
	if tc.Templates == nil {
		tc.Templates = map[int]TemplateEntry{}
	}
	// A write without a manifest keeps the entry as it is (another
	// version's manifest in this write may update it).
	if cur, ok := tc.Templates[in.template]; !ok || in.m != nil && !sameEntry(cur, entry) || in.m == nil && cur.Schema != entry.Schema {
		tc.Templates[in.template] = entry
		in.tmplDoc.changed = true
	}

	if in.m != nil {
		// command.yaml: the command, its tags, and this version's samples.
		m := in.m
		if in.cfgDoc == nil {
			if d := w.docs[in.cdir+"/"+CommandFile]; d != nil {
				in.cfgDoc = d
			} else {
				in.cfgDoc = &doc{value: &CommandConfig{}}
				w.docs[in.cdir+"/"+CommandFile] = in.cfgDoc
			}
		}
		cfg := in.cfgDoc.value.(*CommandConfig)
		if cfg.CommandStem != "" && (cfg.Command != m.Command || cfg.Name != m.Name || !maps.Equal(cfg.Inputs, m.Inputs)) {
			return fmt.Errorf("%s: %s/%s is the command %q, not %q: a command folder holds one command (and a multi-input parser's name may not be a command stem of its platform, ADR 0004)", in.vdir, in.cdir, CommandFile, commandTitle(cfg), m.Title())
		}
		cfg.Command, cfg.CommandStem, cfg.Name, cfg.Inputs, cfg.Sensitive = m.Command, m.CommandStem, m.Name, m.Inputs, w.tags[in.cdir]
		if len(m.Samples) > 0 {
			if cfg.Samples == nil {
				cfg.Samples = map[string]map[string]parser.SampleMeta{}
			}
			cfg.Samples[in.folder] = m.Samples
		} else if cfg.Samples != nil {
			delete(cfg.Samples, in.folder)
			if len(cfg.Samples) == 0 {
				cfg.Samples = nil
			}
		}
		in.cfgDoc.changed = true
	}

	// The version list.
	if in.listDoc == nil {
		if in.m == nil {
			return fmt.Errorf("%s: no version list %s", in.vdir, in.listPath)
		}
		if d := w.docs[in.listPath]; d != nil {
			in.listDoc = d
		} else {
			in.listDoc = &doc{value: &VersionList{SoftwareVersion: in.m.SoftwareVersion}}
			w.docs[in.listPath] = in.listDoc
		}
	}
	vl := in.listDoc.value.(*VersionList)
	if in.m != nil && vl.SoftwareVersion != in.m.SoftwareVersion {
		return fmt.Errorf("%s: software_version %q and %q (in %s) both clean to %q (a collision after cleanup)", in.vdir, in.m.SoftwareVersion, vl.SoftwareVersion, in.listPath, in.folder)
	}
	if vl.Commands == nil {
		vl.Commands = map[string]VersionCommand{}
	}
	if want := (VersionCommand{Template: in.template, Schema: in.schema, Binding: in.binding}); vl.Commands[in.stem] != want {
		vl.Commands[in.stem] = want
		in.listDoc.changed = true
	}

	// Last, with the files it may name written: the guard.yaml, merged
	// with the other written versions' when every version is emitted
	// (finishGuards).
	if hasGuard {
		if err := w.commandGuard(in, old, p, guardData); err != nil {
			return err
		}
	}
	return nil
}

// recordBasedOn records in schema.yaml, for a revision this write
// creates, the revision it was made from (ADR 0006: its draft's
// based_on), which its label is classified against when it is published:
// the revision the parser had before, or, for a parser that had none (a
// new software version of the command), the revision of the nearest
// software version that has one, by the rule sample add uses (natural
// sort, lower first, then higher; never unknown). A module's first
// revision records none, and a revision changed in place keeps the one it
// has.
func (w *writeback) recordBasedOn(in *intent) error {
	base := in.p.schema
	if base == 0 {
		base = w.nearestRevision(in)
	}
	if base == 0 || in.schema == base {
		return nil
	}
	p := in.cdir + "/" + RevisionsFile
	d, err := w.load(p, func(b []byte) (any, error) { return ParseRevisionsConfig(b) })
	if err != nil {
		return err
	}
	if d == nil {
		d = &doc{value: &RevisionsConfig{}}
		w.docs[p] = d
	}
	rc := d.value.(*RevisionsConfig)
	if _, published := rc.Revisions[in.schema]; published {
		return nil
	}
	if _, ok := rc.Drafts[in.schema]; ok {
		return nil
	}
	if rc.Drafts == nil {
		rc.Drafts = map[int]Draft{}
	}
	rc.Drafts[in.schema] = Draft{BasedOn: base}
	d.changed = true
	return nil
}

// nearestRevision is the revision of in's command that the nearest other
// software version of the platform naming the command uses (seedVersion's
// rule), or 0 when there is none, or it names no revision.
func (w *writeback) nearestRevision(in *intent) int {
	sv := ""
	switch {
	case in.m != nil:
		sv = in.m.SoftwareVersion
	case in.listDoc != nil:
		sv = in.listDoc.value.(*VersionList).SoftwareVersion
	}
	if sv == "" || sv == parser.UnknownSoftwareVersion {
		return 0
	}
	// seedVersion's rule: the lists of the platform's other versions that
	// name the command, in folder order, the nearest by natural sort.
	var lists []*versionListFile
	for _, vl := range w.a.lists {
		if vl.platform == in.plat && vl.folder != in.folder {
			lists = append(lists, vl)
		}
	}
	sort.Slice(lists, func(i, j int) bool { return lists[i].folder < lists[j].folder })
	var lower, higher *versionListFile
	for _, vl := range lists {
		v := vl.list.SoftwareVersion
		if _, names := vl.list.Commands[in.stem]; !names || v == parser.UnknownSoftwareVersion {
			continue
		}
		switch {
		case naturalLess(v, sv):
			if lower == nil || naturalLess(lower.list.SoftwareVersion, v) {
				lower = vl
			}
		case naturalLess(sv, v):
			if higher == nil || naturalLess(v, higher.list.SoftwareVersion) {
				higher = vl
			}
		}
	}
	if lower == nil {
		lower = higher
	}
	if lower == nil {
		return 0
	}
	return lower.list.Commands[in.stem].Schema
}

// put adds a file to write, once per path.
func (w *writeback) put(p string, data []byte) {
	for i, f := range w.out {
		if f.Path == p {
			w.out[i].Data = data
			return
		}
	}
	w.out = append(w.out, parser.File{Path: p, Data: data})
}

func sameProvenance(a, b parser.Provenance) bool {
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// rootGuard maps the scopes of the root guard.yaml as written to the view
// back to the library's files.
func (w *writeback) rootGuard(data []byte) ([]byte, error) {
	gf, err := guard.ParseFile(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", GuardFile, err)
	}
	out := &guard.GuardFile{FormatVersion: gf.FormatVersion}
	seen := map[[3]string]bool{}
	for _, acc := range gf.Accepted {
		if acc.Scope != guard.ScopeLibrary && acc.Scope != guard.ScopeParser {
			acc.Scope = w.a.realPath(acc.Scope)
		}
		k := [3]string{acc.Scope, acc.Kind, acc.Value}
		if !seen[k] {
			seen[k] = true
			out.Accepted = append(out.Accepted, acc)
		}
	}
	return encodeGuardFile(out)
}

// commandGuard maps a parser's guard.yaml as written to the view back to
// its command's guard.yaml, recording it for finishGuards, which merges
// the command's written versions: the acceptances of the command's other
// software versions are kept, and the parser's own are replaced. An
// acceptance the command's guard.yaml has already keeps its scope (one of
// scope parser there covers every software version). A new one of scope
// parser becomes acceptances of the parser's own files: its samples,
// approved outputs and evidence, and each file it shares that holds the
// value (its template and revision, command.yaml, templates.yaml, notes)
// when no other software version uses that file, or every one that does
// accepts the value in this write too, or the write is confirmed
// command-wide. A new acceptance of a shared file is held to the same
// rule. One of manifest.yaml stands for the existing command.yaml or
// templates.yaml acceptances of its kind and value, and keeps their
// files (#703); only a new value goes to command.yaml.
func (w *writeback) commandGuard(in *intent, old, p *assembledParser, data []byte) error {
	cdir := p.commandDir()
	gf, err := guard.ParseFile(data)
	if err != nil {
		return fmt.Errorf("%s/%s: %w", cdir, GuardFile, err)
	}
	cg := w.cmdGuards[cdir]
	if cg == nil {
		cg = &cmdGuard{had: map[[3]string]guard.Acceptance{}}
		cur, err := fs.ReadFile(w.a.fsys, cdir+"/"+GuardFile)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return fmt.Errorf("%s/%s: %w", cdir, GuardFile, err)
		default:
			// One that reads but doesn't parse (an entry twice, an
			// unknown kind, another format_version) is refused: written
			// over, every acceptance in it would be lost.
			prev, err := guard.ParseFile(cur)
			if err != nil {
				return fmt.Errorf("%s/%s doesn't parse, so a write can't keep its acceptances; fix it first: %w", cdir, GuardFile, err)
			}
			for _, acc := range prev.Accepted {
				k := acceptanceKey(acc)
				cg.had[k] = acc
				cg.orig = append(cg.orig, acc)
			}
		}
		w.cmdGuards[cdir] = cg
	}
	gw := &guardWrite{in: in, reach: map[[3]string]bool{}, recs: map[[3]string]guard.Acceptance{}}
	for _, acc := range cg.orig {
		if w.a.parsers[in.vdir] == nil {
			break // a new software version: its view never held any
		}
		if acc.Scope == guard.ScopeLibrary || acc.Scope == guard.ScopeParser {
			gw.reach[acceptanceKey(acc)] = true // the parser's view holds these
			continue
		}
		// In the version's view before the write and after it: one that
		// moves off a file (to a new template number, say) doesn't
		// remove its acceptance, which another version may still use.
		_, before := old.viewRel(acc.Scope)
		_, after := p.viewRel(acc.Scope)
		if before && after {
			gw.reach[acceptanceKey(acc)] = true
		}
	}
	had := func(acc guard.Acceptance) bool {
		_, ok := cg.had[acceptanceKey(acc)]
		return ok
	}
	// Two entries landing on one acceptance (a parser-scope one
	// expanded onto a file, and that file's own, say) are one when they
	// say the same; else the write is refused rather than one dropped.
	var clash error
	add := func(acc guard.Acceptance) {
		k := acceptanceKey(acc)
		prev, seen := gw.recs[k]
		switch {
		case !seen:
			gw.recs[k] = acc
			gw.order = append(gw.order, k)
		case !sameDecision(prev, acc) && clash == nil:
			clash = fmt.Errorf("%s/%s: two of its entries write the acceptance of %s %q %s differently (reason %q, accepted_by %q; reason %q, accepted_by %q): write them alike", in.vdir, parser.GuardFile, acc.Kind, acc.Value, scopeText(acc.Scope), prev.Reason, prev.AcceptedBy, acc.Reason, acc.AcceptedBy)
		}
	}
	for _, acc := range gf.Accepted {
		switch acc.Scope {
		case guard.ScopeLibrary:
			add(acc) // misplaced: the guard reports it
			continue
		case guard.ScopeParser:
			if had(acc) {
				add(acc)
				continue
			}
			files, err := w.parserFiles(in, p)
			if err != nil {
				return err
			}
			for _, rel := range files {
				if !w.versionOwn(rel) && !strings.Contains(strings.ToLower(string(w.content(cdir+"/"+rel))), strings.ToLower(acc.Value)) {
					continue // a shared file that doesn't hold the value needs no acceptance
				}
				if cw := w.mayAccept(in, p, rel, acc); cw != nil {
					cw.msg += fmt.Sprintf(". Scope parser would cover it there: accept it on %s's own files with file scope instead (samples/<name>.txt, expected/<name>.json in its parser folder)", p.version)
					w.wide = append(w.wide, cw)
				}
				a := acc
				a.Scope = rel
				add(a)
			}
			continue
		}
		if acc.Scope == parser.ManifestFile {
			// The view shows command.yaml's and templates.yaml's
			// acceptances as manifest.yaml (#703): an existing one
			// keeps its own file, and only a new one goes to
			// command.yaml.
			if ms := manifestAcceptances(cg.orig, acc); len(ms) > 0 {
				shown := ms[0]
				shown.Scope = acc.Scope
				for _, m := range ms {
					a := acc
					if sameDecision(acc, shown) {
						a = m // as the view showed it: each kept as it was
					}
					a.Scope = m.Scope
					add(a)
				}
				continue
			}
		}
		acc.Scope = p.realRel(acc.Scope)
		if !had(acc) {
			if cw := w.mayAccept(in, p, acc.Scope, acc); cw != nil {
				w.wide = append(w.wide, cw)
			}
		}
		add(acc)
	}
	if clash != nil {
		return clash
	}
	cg.writes = append(cg.writes, gw)
	return nil
}

// manifestAcceptances returns the acceptances of the library's command
// guard.yaml (orig, in its order) that a view acceptance of manifest.yaml
// stands for: those of command.yaml and templates.yaml with its kind and
// value. The first is the one the view shows (commandGuardView keeps the
// first of each).
func manifestAcceptances(orig []guard.Acceptance, acc guard.Acceptance) []guard.Acceptance {
	var out []guard.Acceptance
	for _, o := range orig {
		if (o.Scope == CommandFile || o.Scope == TemplatesFile) && o.Kind == acc.Kind && o.Value == acc.Value {
			out = append(out, o)
		}
	}
	return out
}

// cmdGuard is a command's guard.yaml in a write: as the library has it
// (orig, and had by acceptanceKey), and what each software version
// written makes of it.
type cmdGuard struct {
	orig   []guard.Acceptance
	had    map[[3]string]guard.Acceptance
	writes []*guardWrite
}

// guardWrite is one software version's guard.yaml as written: the
// acceptances it writes (recs, in order), with scopes mapped to the
// command folder, and the ones of the library's command guard.yaml its
// view holds before and after the write (reach), which it keeps, changes
// or removes.
type guardWrite struct {
	in    *intent
	reach map[[3]string]bool
	recs  map[[3]string]guard.Acceptance
	order [][3]string
}

func acceptanceKey(acc guard.Acceptance) [3]string {
	return [3]string{acc.Scope, acc.Kind, acc.Value}
}

// sameDecision reports whether two acceptances say the same: accepted_at
// aside, as a timestamp is not a decision.
func sameDecision(a, b guard.Acceptance) bool {
	a.AcceptedAt, b.AcceptedAt = "", ""
	return a == b
}

// earlier reports whether timestamp a is before b; one that doesn't
// parse is after every one that does.
func earlier(a, b string) bool {
	ta, ea := time.Parse(time.RFC3339Nano, a)
	tb, eb := time.Parse(time.RFC3339Nano, b)
	switch {
	case ea != nil || eb != nil:
		return ea == nil && eb != nil
	default:
		return ta.Before(tb)
	}
}

// guardDecision is what one version makes of an acceptance: keeps it as
// it was, writes it as acc, or removes it.
type guardDecision struct {
	vdir          string
	acc           guard.Acceptance
	kept, removed bool
}

func (d guardDecision) describe() string {
	switch {
	case d.kept:
		return d.vdir + " keeps it as it was"
	case d.removed:
		return d.vdir + " removes it"
	}
	return fmt.Sprintf("%s has reason %q, accepted_by %q", d.vdir, d.acc.Reason, d.acc.AcceptedBy)
}

func (d guardDecision) agrees(e guardDecision) bool {
	return d.kept == e.kept && d.removed == e.removed && (d.kept || d.removed || sameDecision(d.acc, e.acc))
}

// finishGuards writes each command guard.yaml the write changes, merging
// what every written software version makes of it (#673): every
// version's acceptances are kept, and one version's change never changes
// another's. An acceptance in more than one version's view (scope
// parser, or of a file they share) is changed or removed only when every
// written version that holds it changes or removes it alike (else the
// write is refused, naming two that differ); and, as an added one is, it
// reaches the versions that use it and aren't written (a
// *CommandWideError, unless confirmed). Two versions adding the same
// acceptance differently are refused. accepted_at alone is no
// difference: the library's is kept, or the earliest written.
func (w *writeback) finishGuards() error {
	for _, cdir := range sortedNames(w.cmdGuards) {
		cg := w.cmdGuards[cdir]
		if w.directGuards[cdir] {
			return fmt.Errorf("%s/%s: the write carries it as it is and through %s's %s too; write one or the other", cdir, GuardFile, cg.writes[0].in.vdir, parser.GuardFile)
		}
		conflict := func(k [3]string, a, b guardDecision) error {
			return fmt.Errorf("%s/%s: %s and %s write the acceptance of %s %q %s differently (%s; %s): write them alike", cdir, GuardFile, a.vdir, b.vdir, k[1], k[2], scopeText(k[0]), a.describe(), b.describe())
		}
		// merged is the agreed acceptance of decisions that write it,
		// with the earliest accepted_at.
		merged := func(ds []guardDecision) guard.Acceptance {
			acc := ds[0].acc
			for _, d := range ds[1:] {
				if earlier(d.acc.AcceptedAt, acc.AcceptedAt) {
					acc.AcceptedAt = d.acc.AcceptedAt
				}
			}
			return acc
		}
		var out []guard.Acceptance
		for _, o := range cg.orig {
			k := acceptanceKey(o)
			var all, changes []guardDecision
			for _, gw := range cg.writes {
				r, wrote := gw.recs[k]
				d := guardDecision{vdir: gw.in.vdir, acc: r}
				switch {
				case wrote && sameDecision(r, o):
					d.kept = true
				case gw.reach[k]:
					d.removed = !wrote
				case !wrote:
					continue // not in its view
				}
				all = append(all, d)
				if !d.kept {
					changes = append(changes, d)
				}
			}
			if len(changes) == 0 {
				out = append(out, o)
				continue
			}
			for _, d := range all {
				if !d.agrees(changes[0]) {
					return conflict(k, changes[0], d)
				}
			}
			// The versions that use it and aren't written with it.
			var missing []string
			for _, dir := range w.sharers(w.writeOf(cg, changes[0].vdir).in, o.Scope) {
				if w.writeOf(cg, dir) == nil {
					missing = append(missing, dir)
				}
			}
			if len(missing) > 0 {
				what := "removing"
				if !changes[0].removed {
					what = "changing"
				}
				to := ""
				if !changes[0].removed {
					to = fmt.Sprintf(" (to reason %q, accepted_by %q)", changes[0].acc.Reason, changes[0].acc.AcceptedBy)
				}
				w.wide = append(w.wide, &CommandWideError{Command: cdir, Versions: missing, msg: fmt.Sprintf("%s/%s: %s the acceptance of %s %q %s%s for %s would change it for %s too, which use it: write it alike in each of them, or confirm that it applies command-wide", cdir, GuardFile, what, k[1], k[2], scopeText(k[0]), to, changes[0].vdir, strings.Join(missing, ", "))})
			}
			if !changes[0].removed {
				out = append(out, merged(changes))
			}
		}
		// The new ones, in the order first written.
		var added [][3]string
		news := map[[3]string][]guardDecision{}
		for _, gw := range cg.writes {
			for _, k := range gw.order {
				if _, ok := cg.had[k]; ok {
					continue
				}
				d := guardDecision{vdir: gw.in.vdir, acc: gw.recs[k]}
				if prev := news[k]; len(prev) > 0 && !prev[0].agrees(d) {
					return conflict(k, prev[0], d)
				}
				if news[k] == nil {
					added = append(added, k)
				}
				news[k] = append(news[k], d)
			}
		}
		for _, k := range added {
			out = append(out, merged(news[k]))
		}
		data, err := encodeGuardFile(&guard.GuardFile{FormatVersion: guard.FormatVersion, Accepted: out})
		if err != nil {
			return err
		}
		w.put(cdir+"/"+GuardFile, data)
	}
	return nil
}

// scopeText words an acceptance's scope for a message.
func scopeText(scope string) string {
	if scope == guard.ScopeParser || scope == guard.ScopeLibrary {
		return "with scope " + scope
	}
	return "on " + scope
}

// writeOf returns the guard write of view parser folder dir in cg, or
// nil.
func (w *writeback) writeOf(cg *cmdGuard, dir string) *guardWrite {
	for _, gw := range cg.writes {
		if gw.in.vdir == dir {
			return gw
		}
	}
	return nil
}

// versionOwn reports whether a command-folder-relative path is one
// software version's own: under samples/, expected/ or evidence/.
func (w *writeback) versionOwn(rel string) bool {
	first, _, _ := strings.Cut(rel, "/")
	return first == parser.SamplesDir || first == parser.ExpectedDir || first == parser.EvidenceDir
}

// parserFiles returns the command-folder-relative paths of the files the
// parser p is put together from after this write: its software version's
// samples, approved outputs and evidence, its template and revision, and
// the command's files the view copies into every version (command.yaml,
// templates.yaml, notes).
func (w *writeback) parserFiles(in *intent, p *assembledParser) ([]string, error) {
	set := map[string]bool{
		CommandFile:   true,
		TemplatesFile: true,
		fmt.Sprintf("%s/%d.ttp", TemplatesDir, p.template): true,
	}
	if p.schema != 0 {
		set[fmt.Sprintf("%s/%d.yang", SchemaDir, p.schema)] = true
	}
	ents, _ := fs.ReadDir(w.a.fsys, in.cdir)
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			set[e.Name()] = true
		}
	}
	for _, sub := range []string{parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir} {
		root := in.cdir + "/" + sub + "/" + p.version
		if _, err := fs.Stat(w.a.fsys, root); err != nil {
			continue
		}
		err := fs.WalkDir(w.a.fsys, root, func(f string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				set[strings.TrimPrefix(f, in.cdir+"/")] = true
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	for _, f := range w.out {
		if rel, ok := strings.CutPrefix(f.Path, in.cdir+"/"); ok && f.Data != nil && w.versionOwn(rel) {
			if _, v, _ := strings.Cut(rel, "/"); strings.HasPrefix(v, p.version+"/") {
				set[rel] = true
			}
		}
	}
	return sortedNames(set), nil
}

// content returns a library file as this write leaves it.
func (w *writeback) content(p string) []byte {
	for _, f := range w.out {
		if f.Path == p {
			return f.Data
		}
	}
	if d := w.docs[p]; d != nil {
		if data, err := encodeYAML(d.value); err == nil {
			return data
		}
	}
	data, _ := fs.ReadFile(w.a.fsys, p)
	return data
}

// sharers returns the other software versions' parsers of in's command
// that use the file at the command-folder-relative path rel after this
// write: for a template or revision, those pointing at it; for
// command.yaml, templates.yaml, guard.yaml and notes, every other
// version of the command; none for a version's own files.
func (w *writeback) sharers(in *intent, rel string) []string {
	if w.versionOwn(rel) {
		return nil
	}
	kind, n := "", 0
	if t, ok := strings.CutPrefix(rel, TemplatesDir+"/"); ok {
		kind, n = "t", numberedFile(t, ".ttp")
	} else if r, ok := strings.CutPrefix(rel, SchemaDir+"/"); ok {
		kind, n = "s", numberedFile(r, ".yang")
	}
	uses := func(tmpl, schema int) bool {
		switch kind {
		case "t":
			return tmpl == n
		case "s":
			return schema == n
		}
		return true
	}
	set := map[string]bool{}
	for dir, p := range w.a.parsers {
		if dir == in.vdir || p.platform != in.plat || p.stem != in.stem || w.byDir[dir] != nil {
			continue
		}
		if uses(p.template, p.schema) {
			set[dir] = true
		}
	}
	for dir, o := range w.byDir {
		if dir != in.vdir && o.cdir == in.cdir && uses(o.template, o.schema) {
			set[dir] = true
		}
	}
	return sortedNames(set)
}

// mayAccept returns the command-wide reach of a new acceptance of a file
// other software versions use too (nil when each of them accepts the same
// value in this write): an acceptance from one version's view must not
// pass another's samples unasked, so wideRefusal refuses it unless the
// write is confirmed for those versions.
func (w *writeback) mayAccept(in *intent, p *assembledParser, rel string, acc guard.Acceptance) *CommandWideError {
	var missing []string
	for _, dir := range w.sharers(in, rel) {
		if !w.guardVals[dir][acc.Kind+"\x00"+acc.Value] {
			missing = append(missing, dir)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &CommandWideError{Command: in.cdir, Versions: missing, msg: fmt.Sprintf("%s/%s: accepting %s %q for %s would accept it for %s too, which share %s/%s: accept it in each of them, or confirm that it applies command-wide", in.vdir, parser.GuardFile, acc.Kind, acc.Value, p.version, strings.Join(missing, ", "), in.cdir, rel)}
}

// CommandWideError is a write refused because it would change what every
// software version of a command shares (a sensitive tag removed or
// weakened, or a guard acceptance of a file other versions use too) for
// versions the write doesn't name. It lands only when each of them is
// written alike, or the write is confirmed command-wide
// (WritebackOptions.CommandWide), which is a person's confirmation: a
// front end passes it only after asking.
type CommandWideError struct {
	// Command is the command folder, "<platform>/commands/<command_stem>"
	// (several, comma-separated, when one write reaches more than one).
	Command string
	// Versions are the other software versions' parsers the change would
	// reach, sorted: across every check of the write, so a confirmation
	// (WritebackOptions.CommandWide) of exactly these lands it.
	Versions []string
	msg      string
}

func (e *CommandWideError) Error() string { return e.msg }

// wideRefusal refuses the write when a command-wide reach it collected
// (w.wide) names a version the confirmation (WritebackOptions.CommandWide)
// doesn't: one *CommandWideError naming every version the write reaches,
// across all its checks, so a person confirms the whole reach or none.
func (w *writeback) wideRefusal() error {
	if len(w.wide) == 0 || w.opts.allWide {
		return nil
	}
	ok := map[string]bool{}
	for _, v := range w.opts.CommandWide {
		ok[v] = true
	}
	all := map[string]bool{}
	cmds := map[string]bool{}
	var msgs []string
	unconfirmed := false
	for _, e := range w.wide {
		cmds[e.Command] = true
		msgs = append(msgs, e.msg)
		for _, v := range e.Versions {
			all[v] = true
			unconfirmed = unconfirmed || !ok[v]
		}
	}
	if !unconfirmed {
		return nil
	}
	return &CommandWideError{Command: strings.Join(sortedNames(cmds), ", "), Versions: sortedNames(all), msg: strings.Join(msgs, "; ")}
}

// checkTags decides each written command's sensitive tags. A command's
// tags are every software version's: a write may add a tag (or drop a
// "none" that removed a default one), but removing or weakening one
// needs every software version of the command written with the same
// tags, or the write confirmed command-wide.
func (w *writeback) checkTags(intents []*intent) error {
	byCmd := map[string][]*intent{}
	var cdirs []string
	for _, in := range intents {
		if in.m == nil {
			continue
		}
		if _, ok := byCmd[in.cdir]; !ok {
			cdirs = append(cdirs, in.cdir)
		}
		byCmd[in.cdir] = append(byCmd[in.cdir], in)
	}
	sort.Strings(cdirs)
	for _, cdir := range cdirs {
		ins := byCmd[cdir]
		var cur map[string]string
		existing := false
		if d := ins[0].cfgDoc; d != nil {
			cfg := d.value.(*CommandConfig)
			cur, existing = cfg.Sensitive, cfg.CommandStem != ""
		}
		want := cur
		var from *intent
		for _, in := range ins {
			if maps.Equal(in.m.Sensitive, cur) {
				continue
			}
			if from != nil && !maps.Equal(in.m.Sensitive, want) {
				return fmt.Errorf("%s and %s write different sensitive tags, and %s/%s holds one set for the command", from.vdir, in.vdir, cdir, CommandFile)
			}
			from, want = in, in.m.Sensitive
		}
		w.tags[cdir] = want
		if from == nil || !existing {
			continue
		}
		weak := weakened(cur, want)
		if len(weak) == 0 {
			continue
		}
		var others []string
		for dir, p := range w.a.parsers {
			if p.platform != from.plat || p.stem != from.stem {
				continue
			}
			if o := w.byDir[dir]; o == nil || o.m == nil || !maps.Equal(o.m.Sensitive, want) {
				others = append(others, dir)
			}
		}
		if len(others) == 0 {
			continue
		}
		sort.Strings(others)
		w.wide = append(w.wide, &CommandWideError{Command: cdir, Versions: others, msg: fmt.Sprintf("%s: removing or weakening the sensitive tags %s would change them for %s too: %s/%s holds the tags of every software version of %s. Write every version with the same tags, or confirm that the change applies command-wide", from.vdir, strings.Join(weak, ", "), strings.Join(others, ", "), cdir, CommandFile, from.stem)})
	}
	return nil
}

// weakened returns the variable paths whose tagging want weakens from
// cur: a tag removed or changed (to "none" or another kind), or a "none"
// added that removes a default tag. Adding a tag, or dropping a "none",
// weakens nothing.
func weakened(cur, want map[string]string) []string {
	var out []string
	for path, k := range cur {
		nk, ok := want[path]
		switch {
		case !ok && k != parser.SensitiveNone, ok && nk != k && k != parser.SensitiveNone:
			out = append(out, path)
		}
	}
	for path, nk := range want {
		if _, ok := cur[path]; !ok && nk == parser.SensitiveNone {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

func encodeGuardFile(gf *guard.GuardFile) ([]byte, error) {
	sort.SliceStable(gf.Accepted, func(i, j int) bool {
		a, b := gf.Accepted[i], gf.Accepted[j]
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Value < b.Value
	})
	if gf.Accepted == nil {
		gf.Accepted = []guard.Acceptance{}
	}
	return gf.Encode()
}

// encodeYAML writes one of the layout's YAML files: two-space indents,
// keys in the order their structs declare (sorted) and maps sorted.
func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// isLayoutDoc reports whether a library path is one of the layout's YAML
// files that vouch for the files beside them (command.yaml,
// templates.yaml, schema.yaml, a version list), which a writer writes
// after the files they name.
func isLayoutDoc(p string) bool {
	switch path.Base(p) {
	case CommandFile, TemplatesFile, RevisionsFile, BindingsFile, parser.ManifestFile:
		return true
	}
	parts := strings.Split(p, "/")
	return len(parts) == 3 && parts[1] == VersionsDir && strings.HasSuffix(p, ".yaml")
}

// IsLayoutDoc reports whether a library path is a file a writer writes
// last, after the files it names: a parser's manifest.yaml, or a
// command.yaml, templates.yaml, schema.yaml or version list.
func IsLayoutDoc(p string) bool { return isLayoutDoc(p) }

// realChanges maps a step's files and changes, written to the view of the
// library at the root of snap, to the library's own files (Writeback): a
// change to a file the view copies names that file, and a manifest change
// becomes a change of each layout file the write updates (command.yaml,
// templates.yaml, the version list).
func realChanges(snap fs.FS, lib *Library, files []parser.File, changes []parser.Change, opts ...WritebackOptions) ([]parser.File, []parser.Change, error) {
	real, err := Writeback(snap, files, opts...)
	if err != nil {
		return nil, nil, err
	}
	out := []parser.Change{}
	for _, c := range changes {
		if path.Base(c.Path) == parser.ManifestFile {
			continue
		}
		c.Path = lib.RealPath(c.Path)
		out = append(out, c)
	}
	for _, f := range real {
		if !isLayoutDoc(f.Path) {
			continue
		}
		c := parser.Change{Path: f.Path, Status: parser.ChangeNew, Data: string(f.Data)}
		if prev, err := fs.ReadFile(snap, f.Path); err == nil {
			if bytes.Equal(prev, f.Data) {
				continue
			}
			c.Status, c.Previous = parser.ChangeChanged, string(prev)
		}
		out = append(out, c)
	}
	return real, out, nil
}

// RealCopy maps an edited copy of a library's view back to the library's
// own layout. base is the library as read; before is its view as
// GuardView returned it, and after that view with files changed, added or
// removed (an anonymized copy, say). It returns base, in memory, with the
// same changes: changed and added files through Writeback, a removed
// sample file (text, approved output, version evidence) removed, and a
// removed parser folder (its manifest.yaml gone) taken out of its version
// list, with that software version's samples of the command. Templates
// and schema revisions are never removed.
func RealCopy(base, before, after fs.FS) (fstest.MapFS, error) {
	out := fstest.MapFS{}
	err := fs.WalkDir(base, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		// Folders come from the files: one whose files are all removed
		// goes with them.
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			out[p] = &fstest.MapFile{Mode: d.Type()}
			return nil
		}
		data, err := fs.ReadFile(base, p)
		out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		return err
	})
	if err != nil {
		return nil, err
	}
	a := assemble(base)
	files := func(fsys fs.FS) map[string][]byte {
		m := map[string][]byte{}
		_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if data, err := fs.ReadFile(fsys, p); err == nil {
					m[p] = data
				}
			}
			return nil
		})
		return m
	}
	was, now := files(before), files(after)
	gone := map[string]*assembledParser{}
	for p := range was {
		if _, ok := now[p]; ok || path.Base(p) != parser.ManifestFile {
			continue
		}
		if ap, dir, rel := a.parserOf(p); ap != nil && rel == parser.ManifestFile {
			gone[dir] = ap
		}
	}
	inGone := func(p string) bool {
		_, dir, _ := a.parserOf(p)
		return dir != "" && gone[dir] != nil
	}
	var changed []parser.File
	for _, p := range sortedNames(now) {
		if old, ok := was[p]; (!ok || !bytes.Equal(old, now[p])) && !inGone(p) {
			changed = append(changed, parser.File{Path: p, Data: now[p]})
		}
	}
	// An in-memory copy, never written: a library with load errors is
	// copied too (the copy still says why), and its view's guard.yaml
	// keeps what the view accepted.
	real, err := newWriteback(a, WritebackOptions{allWide: true, InMemory: true}).run(changed)
	if err != nil {
		return nil, err
	}
	for _, f := range real {
		out[f.Path] = &fstest.MapFile{Data: f.Data, Mode: 0o644}
	}
	for _, p := range sortedNames(was) {
		if _, ok := now[p]; ok || inGone(p) {
			continue
		}
		ap, _, rel := a.parserOf(p)
		if ap == nil {
			delete(out, p)
			continue
		}
		switch strings.SplitN(rel, "/", 2)[0] {
		case parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir:
			delete(out, a.realPath(p))
		}
	}
	for _, dir := range sortedNames(gone) {
		ap := gone[dir]
		list := ap.platform + "/" + VersionsDir + "/" + ap.version + ".yaml"
		if f, ok := out[list]; ok {
			vl, err := ParseVersionList(f.Data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", list, err)
			}
			delete(vl.Commands, ap.stem)
			data, err := encodeYAML(vl)
			if err != nil {
				return nil, err
			}
			out[list] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
		cdir := ap.commandDir()
		// A command.yaml that doesn't decode (a parser that couldn't be
		// put together) is left as it is: the library still says why.
		if f, ok := out[cdir+"/"+CommandFile]; ok {
			c, err := ParseCommandConfig(f.Data)
			if err != nil {
				goto files
			}
			delete(c.Samples, ap.version)
			if len(c.Samples) == 0 {
				c.Samples = nil
			}
			data, err := encodeYAML(c)
			if err != nil {
				return nil, err
			}
			out[cdir+"/"+CommandFile] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
	files:
		for p := range out {
			for _, sub := range []string{parser.SamplesDir, parser.ExpectedDir, parser.EvidenceDir} {
				if strings.HasPrefix(p, cdir+"/"+sub+"/"+ap.version+"/") || p == cdir+"/"+sub+"/"+ap.version {
					delete(out, p)
				}
			}
		}
	}
	return out, nil
}
