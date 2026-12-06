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
//   - template.ttp and schema.yang are written over the template and the
//     revision the version list names, in place. A new parser gets the
//     next template and revision numbers, or the number of an identical
//     template or revision the command has already;
//   - samples/, expected/ and evidence/ go to the command's folder for
//     the parser's software version; guard.yaml to the command's
//     guard.yaml, its scopes relative to the command folder.
//
// Files outside the parser folders are returned as they are, except the
// root guard.yaml, whose scopes are mapped back. A published schema
// revision is never written: that is an error.
//
// This mapping is the bridge for the steps that still write a parser
// folder; it writes a shared template or revision in place.
func Writeback(fsys fs.FS, files []parser.File) ([]parser.File, error) {
	w := &writeback{a: assemble(fsys), docs: map[string]*doc{}, alloc: map[string]map[int]bool{}, written: map[string][]byte{}, entries: map[string]TemplateEntry{}}
	return w.run(files)
}

type writeback struct {
	a *assembly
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
	w.resolve(intents)
	for _, in := range intents {
		if err := w.emit(in); err != nil {
			return nil, err
		}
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
	curT, desT  []byte
	curEntry    TemplateEntry
	desProv     parser.Provenance
	curS, desS  []byte
	template    int
	schema      int
	writeT      bool
	writeS      bool
	cfgDoc      *doc
	tmplDoc     *doc
	listDoc     *doc
	listPath    string
	hadTemplate bool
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
		default:
			in.schema, in.writeS = w.number(in, "s", in.desS, TemplateEntry{})
		}
	}
	for _, in := range intents {
		n := in.p.template
		entry := TemplateEntry{Provenance: in.desProv, Schema: in.schema}
		same := func(o *intent) bool {
			return bytes.Equal(o.desT, in.desT) && sameEntry(TemplateEntry{Provenance: o.desProv, Schema: o.schema}, entry)
		}
		switch {
		case n != 0 && bytes.Equal(in.desT, in.curT) && sameEntry(entry, in.curEntry):
			in.template = n
		case w.identical(in, "t", in.desT, entry) != 0:
			in.template = w.identical(in, "t", in.desT, entry)
		case n != 0 && agree(w.users(in, "t", n), byDir, same):
			in.template, in.writeT = n, !bytes.Equal(in.desT, in.curT)
			w.written[fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, n)] = in.desT
			w.entries[fmt.Sprintf("%s/%d", in.cdir, n)] = entry
		default:
			in.template, in.writeT = w.number(in, "t", in.desT, entry)
		}
	}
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
			if !ok || !sameEntry(have, entry) {
				continue
			}
		}
		return n
	}
	for n := range w.alloc[in.cdir+"/"+kind] {
		if f, ok := w.written[fmt.Sprintf("%s/%s/%d%s", in.cdir, sub, n, ext)]; ok && bytes.Equal(f, data) {
			if kind == "s" || sameEntry(w.entries[fmt.Sprintf("%s/%d", in.cdir, n)], entry) {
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
		cur, err := fs.ReadFile(w.a.fsys, in.cdir+"/"+sub+"/"+e.Name())
		if err != nil || !bytes.Equal(cur, data) {
			continue
		}
		if kind == "t" && (in.tmplDoc == nil || !sameEntry(in.tmplDoc.value.(*TemplatesConfig).Templates[n], entry)) {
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
			if kind == "s" || sameEntry(w.entries[fmt.Sprintf("%s/%d", in.cdir, n)], entry) {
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

// emit writes one parser's files and updates its command's and version's
// YAML files.
func (w *writeback) emit(in *intent) error {
	old := in.p
	p := &assembledParser{platform: in.plat, version: in.folder, stem: in.stem, template: in.template, schema: in.schema}
	if in.writeS {
		w.put(fmt.Sprintf("%s/%s/%d.yang", in.cdir, SchemaDir, in.schema), in.desS)
	}
	if in.writeT {
		w.put(fmt.Sprintf("%s/%s/%d.ttp", in.cdir, TemplatesDir, in.template), in.desT)
	}
	for _, f := range in.rest {
		rel := strings.TrimPrefix(f.Path, in.vdir+"/")
		if rel == parser.GuardFile {
			data, err := w.commandGuard(old, p, f.Data)
			if err != nil {
				return err
			}
			w.put(in.cdir+"/"+GuardFile, data)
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
	if cur, ok := tc.Templates[in.template]; !ok || !sameEntry(cur, entry) {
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
		cfg.Command, cfg.CommandStem, cfg.Name, cfg.Inputs, cfg.Sensitive = m.Command, m.CommandStem, m.Name, m.Inputs, m.Sensitive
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
	if want := (VersionCommand{Template: in.template, Schema: in.schema}); vl.Commands[in.stem] != want {
		vl.Commands[in.stem] = want
		in.listDoc.changed = true
	}
	return nil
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
// its command's guard.yaml: the acceptances of the command's other
// software versions are kept, and the parser's own are replaced.
func (w *writeback) commandGuard(old, p *assembledParser, data []byte) ([]byte, error) {
	cdir := p.commandDir()
	gf, err := guard.ParseFile(data)
	if err != nil {
		return nil, fmt.Errorf("%s/%s: %w", cdir, GuardFile, err)
	}
	out := &guard.GuardFile{FormatVersion: guard.FormatVersion}
	seen := map[[3]string]bool{}
	add := func(acc guard.Acceptance) {
		k := [3]string{acc.Scope, acc.Kind, acc.Value}
		if !seen[k] {
			seen[k] = true
			out.Accepted = append(out.Accepted, acc)
		}
	}
	if cur, err := fs.ReadFile(w.a.fsys, cdir+"/"+GuardFile); err == nil {
		if prev, err := guard.ParseFile(cur); err == nil {
			for _, acc := range prev.Accepted {
				if acc.Scope == guard.ScopeLibrary || acc.Scope == guard.ScopeParser {
					continue // the parser's view holds these: its file has them
				}
				if _, mine := old.viewRel(acc.Scope); !mine {
					add(acc)
				}
			}
		}
	}
	for _, acc := range gf.Accepted {
		if acc.Scope != guard.ScopeLibrary && acc.Scope != guard.ScopeParser {
			acc.Scope = p.realRel(acc.Scope)
		}
		add(acc)
	}
	return encodeGuardFile(out)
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
	case CommandFile, TemplatesFile, RevisionsFile, parser.ManifestFile:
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
func realChanges(snap fs.FS, lib *Library, files []parser.File, changes []parser.Change) ([]parser.File, []parser.Change, error) {
	real, err := Writeback(snap, files)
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
	real, err := Writeback(base, changed)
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
