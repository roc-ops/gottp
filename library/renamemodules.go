package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// RenameOptions are the options of RenameModules.
type RenameOptions struct {
	// GottpVersion is the running gottp's version, which the before and
	// after test runs classify failures and report stamps against.
	GottpVersion string
	// Platforms limits the rename to these platform folders; empty means
	// every platform.
	Platforms []string
}

// RenameResult is a rename (RenameModules): the files to write and to
// remove, what became of each command, and how the library's test results
// and guard findings compare with what they were.
type RenameResult struct {
	// Files are the files to write, new or changed, sorted by path.
	Files []File `json:"files"`
	// Removed are the files to remove, sorted: a template or draft
	// revision merged into another number.
	Removed []string `json:"removed"`
	// Commands are the commands with anything to rename or merge, sorted
	// by folder.
	Commands []RenamedCommand `json:"commands"`
	// NeedsApproval are the parsers (view ids) a reset approval leaves
	// unapproved: a person approves them again (gottp approve). Their test
	// results show them as unapproved; that is the only difference the
	// rename makes to any result.
	NeedsApproval []string `json:"needs_approval"`
	// Notes are worth knowing but change no result: a published revision
	// no version list names any more, a new warning.
	Notes []string `json:"notes"`
	// Differences are where the renamed library's test results or guard
	// findings differ from the library's now. A rename with any is not to
	// be written.
	Differences []string `json:"differences"`
}

// RenamedCommand is what the rename does to one command folder.
type RenamedCommand struct {
	// Dir is <platform>/commands/<command_stem>, and Module the module
	// name every revision of it now has.
	Dir    string `json:"dir"`
	Module string `json:"module"`
	// Revisions are the revisions renamed, by number.
	Revisions []RenamedRevision `json:"revisions"`
	// Templates are the templates whose yang= bindings were rewritten.
	Templates []RenamedTemplate `json:"templates"`
	// Merges are the templates and revisions merged into another number.
	Merges []RenameMerge `json:"merges"`
	// Versions are the version lists' new pointers, by software version
	// folder, for the versions repointed.
	Versions map[string]VersionCommand `json:"versions"`
}

// RenamedRevision is one schema revision renamed.
type RenamedRevision struct {
	// Number is the revision's number, and From the module name it had.
	Number int    `json:"number"`
	From   string `json:"from"`
	// Draft is the new draft revision a published revision's versions
	// move to (the published one is never changed), based on Number; 0
	// when Number, a draft, was renamed in place.
	Draft int `json:"draft,omitempty"`
}

// RenamedTemplate is one template whose yang= bindings now name the
// version-free module.
type RenamedTemplate struct {
	Number int `json:"number"`
	// ApprovalReset is set when the template had provenance.accepted,
	// which the rename removed.
	ApprovalReset bool `json:"approval_reset"`
}

// RenameMerge is a template or revision merged into another number.
type RenameMerge struct {
	// Kind is "template" or "revision".
	Kind string `json:"kind"`
	From int    `json:"from"`
	Into int    `json:"into"`
}

// RenameRefusedError is a library RenameModules won't rename: it doesn't
// load, or a schema or template can't be rewritten without a guess.
type RenameRefusedError struct {
	Reasons []string
}

func (e *RenameRefusedError) Error() string {
	return "the library's modules can't be renamed:\n  " + strings.Join(e.Reasons, "\n  ")
}

// RenameModules gives every command's schema the one version-free module
// name ADR 0004 names it by, "<platform>-<command_stem>", with the
// namespace "<base>:<platform>:<command_stem>" (gottp schema
// rename-modules, #666). It reads the library at the root of fsys and
// returns the files to write and remove; it never writes.
//
//   - A draft revision whose module has another name is renamed in place:
//     its module name, namespace and prefix, and references through its
//     prefix. Nothing else in it changes.
//   - A published revision is never changed. Its renamed text becomes a new
//     draft revision, recorded in schema.yaml as based on it (drafts), and
//     every version list and template that named it names the draft.
//   - Each template filling a renamed revision gets its yang= bindings
//     rewritten (parser.RebindTemplate), and its provenance.accepted is
//     removed: a person approves it again. A model-made template is then
//     unapproved; nothing re-stamps an approval.
//   - Then, within each command, revisions and templates are merged into
//     one number only when nothing is in doubt: two draft revisions with
//     the same normalised digest (as a schema bundle compares them), the
//     same values for the sample guard, the same based_on and the same
//     file-scope acceptances; two templates with identical bytes, entry
//     (provenance and revision) and file-scope acceptances. The lowest
//     number stays; the version lists are repointed and the others'
//     files, entries and acceptances removed, so every acceptance keeps
//     exactly its reach.
//
// The library must load; a rename that would need a guess is a
// *RenameRefusedError. RenameModules then runs the tests and the sample
// guard over the library before and after, and lists every difference in
// the result (Differences): each version's results must be the same,
// apart from the parsers a reset approval leaves unapproved
// (NeedsApproval), and with the module's old name read as its new one.
func RenameModules(fsys fs.FS, opts *RenameOptions) (*RenameResult, error) {
	if opts == nil {
		opts = &RenameOptions{}
	}
	snap, err := oldSnapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			rs := []string{"the library doesn't load; fix these first:"}
			for _, p := range le.Problems {
				rs = append(rs, p.Error())
			}
			return nil, &RenameRefusedError{Reasons: rs}
		}
		return nil, err
	}
	r := &renamer{lib: lib, snap: snap, out: map[string][]byte{}, removed: map[string]bool{}, res: &RenameResult{}, reset: map[string]bool{}, names: map[string][2][2]string{}}
	want := map[string]bool{}
	for _, p := range opts.Platforms {
		want[p] = true
	}
	for _, p := range opts.Platforms {
		found := false
		for _, plat := range lib.Platforms {
			found = found || plat.Dir == p
		}
		if !found {
			r.refuse("%s: no such platform folder", p)
		}
	}
	r.rootGuard = r.readGuard(GuardFile)
	for _, plat := range lib.Platforms {
		if len(want) > 0 && !want[plat.Dir] {
			continue
		}
		for _, stem := range r.stems(plat.Dir) {
			r.command(plat, stem)
		}
	}
	if r.rootGuard != nil && r.rootGuard.changed {
		r.putGuard(GuardFile, r.rootGuard.gf)
	}
	if len(r.refused) > 0 {
		return nil, &RenameRefusedError{Reasons: r.refused}
	}
	for _, p := range sortedNames(r.out) {
		r.res.Files = append(r.res.Files, File{Path: p, Data: r.out[p]})
	}
	r.res.Removed = sortedNames(r.removed)
	if len(r.res.Files) > 0 || len(r.res.Removed) > 0 {
		r.verify(opts.GottpVersion)
	}
	return r.res, nil
}

type renamer struct {
	lib     *Library
	snap    fstest.MapFS
	out     map[string][]byte
	removed map[string]bool
	res     *RenameResult
	refused []string
	// rootGuard is the library root's guard.yaml, nil when there is none.
	rootGuard *guardDoc
	// reset are the commands' templates whose approval was reset, as
	// "<command dir>/<n>".
	reset map[string]bool
	// names maps each command folder renamed to its old module names and
	// namespaces by new: {{old module, new module}, {old ns, new ns}}
	// for each revision number's text, keyed "<dir>/<n>" by the revision
	// the version lists named before.
	names map[string][2][2]string
}

// guardDoc is a guard.yaml being edited.
type guardDoc struct {
	gf      *guard.GuardFile
	changed bool
}

func (r *renamer) refuse(format string, args ...any) {
	r.refused = append(r.refused, fmt.Sprintf(format, args...))
}

func (r *renamer) note(format string, args ...any) {
	r.res.Notes = append(r.res.Notes, fmt.Sprintf(format, args...))
}

func (r *renamer) readGuard(p string) *guardDoc {
	data, err := fs.ReadFile(r.snap, p)
	if err != nil {
		return nil
	}
	gf, err := guard.ParseFile(data)
	if err != nil {
		r.refuse("%s: %v", p, err)
		return nil
	}
	return &guardDoc{gf: gf}
}

func (r *renamer) putGuard(p string, gf *guard.GuardFile) {
	data, err := encodeGuardFile(gf)
	if err != nil {
		r.refuse("%s: %v", p, err)
		return
	}
	r.out[p] = data
}

func (r *renamer) put(p string, v any) {
	data, err := encodeYAML(v)
	if err != nil {
		r.refuse("%s: %v", p, err)
		return
	}
	r.out[p] = data
}

// stems are the command folders of platform plat, sorted.
func (r *renamer) stems(plat string) []string {
	var out []string
	for _, c := range r.lib.asm.commands {
		if c.platform == plat {
			out = append(out, c.stem)
		}
	}
	sort.Strings(out)
	return out
}

// acceptanceSet is the (kind, value) pairs the file-scope acceptances of
// one command file hold, in the command's guard.yaml and the root's, as one
// comparable string.
func (r *renamer) acceptanceSet(cmd *guardDoc, cdir, rel string) string {
	var keys []string
	if cmd != nil {
		for _, a := range cmd.gf.Accepted {
			if a.Scope == rel {
				keys = append(keys, a.Kind+"\x00"+a.Value)
			}
		}
	}
	if r.rootGuard != nil {
		for _, a := range r.rootGuard.gf.Accepted {
			if a.Scope == cdir+"/"+rel {
				keys = append(keys, a.Kind+"\x00"+a.Value)
			}
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}

// moveAcceptances removes (copy false) the file-scope acceptances of the
// command file from, or copies (copy true) them to the file to.
func (r *renamer) moveAcceptances(cmd *guardDoc, cdir, from, to string, copy bool) {
	edit := func(g *guardDoc, scope, toScope string) {
		if g == nil {
			return
		}
		var keep []guard.Acceptance
		for _, a := range g.gf.Accepted {
			if a.Scope != scope {
				keep = append(keep, a)
				continue
			}
			g.changed = true
			if copy {
				keep = append(keep, a)
				b := a
				b.Scope = toScope
				keep = append(keep, b)
			}
		}
		g.gf.Accepted = keep
	}
	edit(cmd, from, to)
	edit(r.rootGuard, cdir+"/"+from, cdir+"/"+to)
}

func revisionRel(n int) string { return fmt.Sprintf("%s/%d.yang", SchemaDir, n) }
func templateRel(n int) string { return fmt.Sprintf("%s/%d.ttp", TemplatesDir, n) }

// command renames and merges one command's revisions and templates.
func (r *renamer) command(plat *Platform, stem string) {
	c := r.lib.asm.commands[plat.Dir+"/"+stem]
	if c == nil || !c.ok {
		return
	}
	module := parser.ModuleName(plat.Config.Platform, stem)
	namespace := parser.ModuleNamespace(plat.NamespaceBase(r.lib.Config), plat.Config.Platform, stem)
	rc := RenamedCommand{Dir: c.dir, Module: module, Revisions: []RenamedRevision{}, Templates: []RenamedTemplate{}, Merges: []RenameMerge{}, Versions: map[string]VersionCommand{}}
	before := len(r.refused)

	read := func(rel string) []byte {
		data, err := fs.ReadFile(r.snap, c.dir+"/"+rel)
		if err != nil {
			r.refuse("%s/%s: cannot read: %v", c.dir, rel, err)
		}
		return data
	}
	revs := map[int][]byte{}
	for n := range c.schemaFiles {
		revs[n] = read(revisionRel(n))
	}
	tmpls := map[int][]byte{}
	for n := range c.templateFiles {
		tmpls[n] = read(templateRel(n))
	}
	entries := maps.Clone(c.templates.Templates)
	published := map[int]bool{}
	drafts := map[int]Draft{}
	if c.revisions != nil {
		for n := range c.revisions.Revisions {
			published[n] = true
		}
		maps.Copy(drafts, c.revisions.Drafts)
	}
	// The version lists naming the command, by folder.
	lists := map[string]*versionListFile{}
	pointers := map[string]VersionCommand{}
	for _, l := range r.lib.asm.lists {
		if l.platform != plat.Dir {
			continue
		}
		if vc, ok := l.list.Commands[stem]; ok {
			lists[l.folder] = l
			pointers[l.folder] = vc
		}
	}
	cmdGuard := r.readGuard(c.dir + "/" + GuardFile)
	if len(r.refused) > before {
		return
	}
	next := 0
	for n := range revs {
		next = max(next, n)
	}
	if c.revisions != nil {
		for n := range c.revisions.Revisions {
			next = max(next, n)
		}
	}

	// 1. Revisions: a draft is renamed in place; a published one's text
	// becomes a new draft based on it.
	from := map[int]string{} // revision (after the step) -> the module name its text had
	for _, n := range sortedNumbers(revs) {
		old, err := parser.SchemaModule(revs[n])
		if err != nil {
			r.refuse("%s/%s: %v", c.dir, revisionRel(n), err)
			continue
		}
		if old == module {
			continue
		}
		text, err := renameSchema(revs[n], old, module, namespace, stem)
		if err != nil {
			r.refuse("%s/%s: %v", c.dir, revisionRel(n), err)
			continue
		}
		rr := RenamedRevision{Number: n, From: old}
		at := n
		if published[n] {
			next++
			at = next
			rr.Draft = at
			revs[at] = text
			drafts[at] = Draft{BasedOn: n}
			for v, vc := range pointers {
				if vc.Schema == n {
					vc.Schema = at
					pointers[v] = vc
				}
			}
			for t, e := range entries {
				if e.Schema == n {
					e.Schema = at
					entries[t] = e
				}
			}
			r.moveAcceptances(cmdGuard, c.dir, revisionRel(n), revisionRel(at), true)
		} else {
			revs[n] = text
		}
		from[at] = old
		rc.Revisions = append(rc.Revisions, rr)
	}
	if len(r.refused) > before {
		return
	}
	// The names the version lists' revisions had, for comparing results.
	for v, vc := range pointers {
		if old, ok := from[vc.Schema]; ok {
			was := lists[v].list.Commands[stem]
			oldNS := schemaNamespace(r.lib.asm, c.dir, was.Schema)
			r.names[plat.Dir+"/"+v+"/"+stem] = [2][2]string{{old, module}, {oldNS, namespace}}
		}
	}

	// 2. Templates filling a renamed revision: yang= rewritten, and the
	// approval reset.
	for _, t := range sortedNumbers(tmpls) {
		old, ok := from[entries[t].Schema]
		if !ok {
			continue
		}
		text, err := parser.RebindTemplate(tmpls[t], old, module)
		if err != nil {
			r.refuse("%s/%s: %v", c.dir, templateRel(t), err)
			continue
		}
		if bytes.Equal(text, tmpls[t]) {
			continue
		}
		tmpls[t] = text
		e := entries[t]
		rt := RenamedTemplate{Number: t, ApprovalReset: e.Provenance.Accepted != ""}
		e.Provenance.Accepted = ""
		entries[t] = e
		r.reset[c.dir+"/"+fmt.Sprint(t)] = true
		rc.Templates = append(rc.Templates, rt)
	}
	if len(r.refused) > before {
		return
	}

	// 3. Merges, only when nothing is in doubt.
	revKey := func(n int) string {
		var key string
		if mod, probs := toModule(c.dir+"/"+revisionRel(n), revs[n], stem, module, namespace); len(probs) == 0 {
			sum := sha256.Sum256([]byte(mod.normalised()))
			key = "normalised:" + hex.EncodeToString(sum[:])
		} else {
			sum := sha256.Sum256(revs[n])
			key = "bytes:" + hex.EncodeToString(sum[:])
		}
		return fmt.Sprintf("%s\x01%s\x01%d\x01%s", key, guardValues(revs[n]), drafts[n].BasedOn, r.acceptanceSet(cmdGuard, c.dir, revisionRel(n)))
	}
	into := map[string]int{}
	for _, n := range sortedNumbers(revs) {
		if published[n] {
			continue
		}
		k := revKey(n)
		k0, ok := into[k]
		if !ok {
			into[k] = n
			continue
		}
		for v, vc := range pointers {
			if vc.Schema == n {
				vc.Schema = k0
				pointers[v] = vc
			}
		}
		for t, e := range entries {
			if e.Schema == n {
				e.Schema = k0
				entries[t] = e
			}
		}
		delete(revs, n)
		delete(drafts, n)
		r.removed[c.dir+"/"+revisionRel(n)] = true
		r.moveAcceptances(cmdGuard, c.dir, revisionRel(n), "", false)
		rc.Merges = append(rc.Merges, RenameMerge{Kind: "revision", From: n, Into: k0})
	}
	tmplKey := func(n int) string {
		e, err := json.Marshal(entries[n])
		if err != nil {
			r.refuse("%s: %v", c.dir, err)
		}
		sum := sha256.Sum256(tmpls[n])
		return hex.EncodeToString(sum[:]) + "\x01" + string(e) + "\x01" + r.acceptanceSet(cmdGuard, c.dir, templateRel(n))
	}
	tinto := map[string]int{}
	for _, n := range sortedNumbers(tmpls) {
		k := tmplKey(n)
		k0, ok := tinto[k]
		if !ok {
			tinto[k] = n
			continue
		}
		for v, vc := range pointers {
			if vc.Template == n {
				vc.Template = k0
				pointers[v] = vc
			}
		}
		delete(tmpls, n)
		delete(entries, n)
		r.removed[c.dir+"/"+templateRel(n)] = true
		r.moveAcceptances(cmdGuard, c.dir, templateRel(n), "", false)
		rc.Merges = append(rc.Merges, RenameMerge{Kind: "template", From: n, Into: k0})
		if r.reset[c.dir+"/"+fmt.Sprint(n)] {
			r.reset[c.dir+"/"+fmt.Sprint(k0)] = true
		}
	}
	if len(r.refused) > before {
		return
	}

	// 4. The files.
	changed := false
	for _, n := range sortedNumbers(revs) {
		rel := c.dir + "/" + revisionRel(n)
		if cur, err := fs.ReadFile(r.snap, rel); err != nil || !bytes.Equal(cur, revs[n]) {
			r.out[rel] = revs[n]
			changed = true
		}
	}
	for _, n := range sortedNumbers(tmpls) {
		rel := c.dir + "/" + templateRel(n)
		if cur, err := fs.ReadFile(r.snap, rel); err != nil || !bytes.Equal(cur, tmpls[n]) {
			r.out[rel] = tmpls[n]
			changed = true
		}
	}
	if !reflect.DeepEqual(entries, c.templates.Templates) {
		r.put(c.dir+"/"+TemplatesFile, &TemplatesConfig{Templates: entries})
		changed = true
	}
	var oldDrafts map[int]Draft
	if c.revisions != nil {
		oldDrafts = c.revisions.Drafts
	}
	if !maps.Equal(drafts, oldDrafts) && (len(drafts) > 0 || len(oldDrafts) > 0) {
		rcfg := &RevisionsConfig{}
		if c.revisions != nil {
			rcfg.Revisions = c.revisions.Revisions
		}
		if len(drafts) > 0 {
			rcfg.Drafts = drafts
		}
		if len(rcfg.Drafts) == 0 && len(rcfg.Revisions) == 0 {
			r.removed[c.dir+"/"+RevisionsFile] = true
		} else {
			r.put(c.dir+"/"+RevisionsFile, rcfg)
		}
		changed = true
	}
	for _, v := range sortedNames(pointers) {
		l := lists[v]
		if pointers[v] == l.list.Commands[stem] {
			continue
		}
		rc.Versions[v] = pointers[v]
		vl := *l.list
		if p, ok := r.out[l.path]; ok {
			// Another command of the platform repointed this list already.
			done, err := ParseVersionList(p)
			if err != nil {
				r.refuse("%s: %v", l.path, err)
				return
			}
			vl = *done
		}
		vl.Commands = maps.Clone(vl.Commands)
		vl.Commands[stem] = pointers[v]
		r.put(l.path, &vl)
		changed = true
	}
	if cmdGuard != nil && cmdGuard.changed {
		r.putGuard(c.dir+"/"+GuardFile, cmdGuard.gf)
		changed = true
	}
	for _, n := range sortedNumbers(published) {
		used := false
		for _, vc := range pointers {
			used = used || vc.Schema == n
		}
		if !used && c.revisions.Revisions[n].SHA256 != "" && revs[n] != nil {
			for _, rr := range rc.Revisions {
				if rr.Number == n {
					r.note("%s/%s: published revision %d is kept as it is and no version list names it any more (its versions use draft %d); it stays because it was published", c.dir, revisionRel(n), n, rr.Draft)
				}
			}
		}
	}
	if changed || len(rc.Revisions) > 0 {
		r.res.Commands = append(r.res.Commands, rc)
	}
}

// schemaNamespace is the namespace of command dir's revision n as the
// library holds it, or "".
func schemaNamespace(a *assembly, dir string, n int) string {
	if n == 0 {
		return ""
	}
	data, err := fs.ReadFile(a.fsys, dir+"/"+revisionRel(n))
	if err != nil {
		return ""
	}
	if m := namespaceStmtRe.FindSubmatch(data); m != nil {
		return unquoteYANG(string(m[2]))
	}
	return ""
}

var (
	namespaceStmtRe = regexp.MustCompile(`(\bnamespace\s+)("[^"]*"|'[^']*'|[^\s;{}"']+)(\s*;)`)
	prefixStmtRe    = regexp.MustCompile(`(\bprefix\s+)("[^"]*"|'[^']*'|[^\s;{}"']+)(\s*;)`)
)

func unquoteYANG(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// renameSchema renames the module of a schema file from old to module,
// with namespace namespace: the module statement's argument, the
// namespace, and, when the prefix is the old module name (as the schema
// inferrer writes it), the prefix and every reference through it.
// Nothing else changes. It checks that the result holds the one module
// module, and that it is the same schema in the form a schema bundle
// compares two schemas in.
func renameSchema(text []byte, old, module, namespace, stem string) ([]byte, error) {
	s := string(text)
	modRe := regexp.MustCompile(`(\bmodule\s+)("` + regexp.QuoteMeta(old) + `"|'` + regexp.QuoteMeta(old) + `'|` + regexp.QuoteMeta(old) + `)(\s*\{)`)
	loc := modRe.FindStringSubmatchIndex(s)
	if loc == nil {
		return nil, fmt.Errorf("can't find the statement module %s to rename it", old)
	}
	if regexp.MustCompile(`(^|[^A-Za-z0-9_.\-])` + regexp.QuoteMeta(module) + `($|[^A-Za-z0-9_.\-])`).MatchString(s) {
		return nil, fmt.Errorf("it names %s already, besides its module %s, so renaming the module to %s would be a guess; rename it by hand", module, old, module)
	}
	s = s[:loc[4]] + module + s[loc[5]:]
	body := loc[4] + len(module)
	ns := namespaceStmtRe.FindStringSubmatchIndex(s[body:])
	if ns == nil {
		return nil, fmt.Errorf("can't find the module's namespace statement")
	}
	arg := quoteYANG(namespace)
	if q := s[body+ns[4]]; q == '"' || q == '\'' {
		arg = string(q) + namespace + string(q)
	}
	s = s[:body+ns[4]] + arg + s[body+ns[5]:]
	px := prefixStmtRe.FindStringSubmatchIndex(s[body:])
	if px == nil {
		return nil, fmt.Errorf("can't find the module's prefix statement")
	}
	if unquoteYANG(s[body+px[4]:body+px[5]]) == old {
		s = s[:body+px[4]] + module + s[body+px[5]:]
		ref := regexp.MustCompile(`(^|[^A-Za-z0-9_.\-])` + regexp.QuoteMeta(old) + `:`)
		s = ref.ReplaceAllString(s, "${1}"+module+":")
	}
	out := []byte(s)
	got, err := parser.SchemaModule(out)
	if err != nil {
		return nil, fmt.Errorf("renamed, it doesn't read: %v", err)
	}
	if got != module {
		return nil, fmt.Errorf("renamed, it holds module %s, not %s", got, module)
	}
	a, pa := toModule(parser.SchemaFile, text, stem, module, namespace)
	b, pb := toModule(parser.SchemaFile, out, stem, module, namespace)
	switch {
	case len(pa) == 0 && len(pb) == 0:
		if a.normalised() != b.normalised() {
			return nil, fmt.Errorf("renamed, it is no longer the same schema (as a schema bundle compares them); rename it by hand")
		}
	case len(pa) != len(pb):
		return nil, fmt.Errorf("renamed, a schema bundle reads it differently; rename it by hand")
	}
	return out, nil
}

// verify loads the renamed library and compares its test results and
// guard findings with the library's now, recording every difference.
func (r *renamer) verify(gottpVersion string) {
	after := fstest.MapFS{}
	maps.Copy(after, r.snap)
	for p, data := range r.out {
		after[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	for p := range r.removed {
		delete(after, p)
	}
	nl, err := Load(after)
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		for _, p := range le.Problems {
			r.res.Differences = append(r.res.Differences, "the renamed library has a load problem: "+p.Error())
		}
	case err != nil:
		r.res.Differences = append(r.res.Differences, "the renamed library doesn't load: "+err.Error())
	}
	if nl == nil {
		return
	}
	was := map[string]bool{}
	for _, w := range r.lib.Warnings {
		was[w.Error()] = true
	}
	for _, w := range nl.Warnings {
		if !was[w.Error()] {
			r.note("new warning: %s", w.Error())
		}
	}

	// The parsers a reset approval leaves unapproved.
	unapproved := map[string]bool{}
	for _, p := range nl.Parsers {
		ap := nl.asm.parsers[p.Dir]
		if ap != nil && r.reset[ap.commandDir()+"/"+fmt.Sprint(ap.template)] && ModelMadeUnapproved(p.Manifest) {
			unapproved[p.Dir] = true
		}
	}
	for _, p := range r.lib.Parsers {
		if unapproved[p.Dir] && ModelMadeUnapproved(p.Manifest) {
			delete(unapproved, p.Dir) // unapproved already
		}
	}
	r.res.NeedsApproval = sortedNames(unapproved)

	before, beforeClass := renameResults(r.lib.Parsers, gottpVersion, func(p *parser.Parser, c *parser.CheckResult) {
		if unapproved[p.Dir] {
			markUnapproved(c)
		}
	}, r.names)
	afterRes, afterClass := renameResults(nl.Parsers, gottpVersion, nil, nil)
	for _, id := range sortedNames(beforeClass) {
		if a, ok := afterClass[id]; ok && a != beforeClass[id] {
			r.note("%s: the classification of a failure changes (%s, was %s): its approval records the template and revision digests from before the rename", id, a, beforeClass[id])
		}
	}
	for _, id := range sortedNames(before) {
		a, ok := afterRes[id]
		switch {
		case !ok:
			r.res.Differences = append(r.res.Differences, id+": the renamed library has no such parser")
		case a != before[id]:
			r.res.Differences = append(r.res.Differences, id+": test results differ: "+firstDifference(before[id], a))
		}
	}
	for _, id := range sortedNames(afterRes) {
		if _, ok := before[id]; !ok {
			r.res.Differences = append(r.res.Differences, id+": a parser the library doesn't have now")
		}
	}

	og, oerr := guard.Scan(r.lib.GuardView(), nil)
	ng, nerr := guard.Scan(nl.GuardView(), nil)
	if oerr != nil || nerr != nil {
		r.res.Differences = append(r.res.Differences, fmt.Sprintf("the sample guard can't run (now: %v; renamed: %v)", oerr, nerr))
		return
	}
	r.res.Differences = append(r.res.Differences, findingDifferences(nl, "", og, ng)...)
	orw, oerr := guard.Scan(withoutGuardFiles(r.lib.GuardView()), nil)
	nrw, nerr := guard.Scan(withoutGuardFiles(nl.GuardView()), nil)
	if oerr != nil || nerr != nil {
		r.res.Differences = append(r.res.Differences, fmt.Sprintf("the sample guard can't run without acceptances (now: %v; renamed: %v)", oerr, nerr))
		return
	}
	r.res.Differences = append(r.res.Differences, findingDifferences(nl, " (with no acceptance)", orw, nrw)...)

	// Acceptance reach: whatever an acceptance covers in the renamed
	// library, one of the same kind and value covers at the same path now.
	var pdirs []string
	for _, p := range nl.Parsers {
		pdirs = append(pdirs, p.Dir)
	}
	oldView, newView := r.lib.GuardView(), nl.GuardView()
	oldGuard, newGuard := newGuardIndex(oldView, pdirs), newGuardIndex(newView, pdirs)
	_ = fs.WalkDir(newView, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == GuardFile {
			return nil
		}
		wasCovered := oldGuard.covering(p)
		var keys []string
		for kv := range newGuard.covering(p) {
			if !wasCovered[kv] {
				keys = append(keys, kv[0]+" "+masked(kv[1]))
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			r.res.Differences = append(r.res.Differences, fmt.Sprintf("an acceptance of %s covers %s (%s) in the renamed library, and none does now", k, p, nl.RealPath(p)))
		}
		return nil
	})
}

// renameResults runs the checks a test run does on each parser, by id: its
// check result as JSON, and its stamp information. Left out are what a
// rename changes by its nature: fingerprints (a failure's includes the
// module name), the template and schema digests a failure report names,
// and the classification of a failure (which compares the digests its
// approval recorded with the ones now); the classifications are returned
// on their own, by id. adjust, when given, changes a result before it is
// written; names, when given, maps a parser's old module name and
// namespace to its new ones in the result's text.
func renameResults(ps []*parser.Parser, gottpVersion string, adjust func(*parser.Parser, *parser.CheckResult), names map[string][2][2]string) (map[string]string, map[string]string) {
	out, classes := map[string]string{}, map[string]string{}
	for _, p := range ps {
		c := checkOne(p)
		var b strings.Builder
		if c.err != nil {
			b.WriteString("the checks can't run: " + c.err.Error())
		} else {
			if ModelMadeUnapproved(p.Manifest) {
				markUnapproved(c.res)
			}
			if adjust != nil {
				adjust(p, c.res)
			}
			p.Classify(c.res, gottpVersion)
			data, err := json.Marshal(c.res)
			if err != nil {
				data = []byte(err.Error())
			}
			var doc any
			if err := json.Unmarshal(data, &doc); err == nil {
				var class []string
				doc = renameNeutral(doc, names[p.Dir], &class)
				data, _ = json.MarshalIndent(doc, "", "  ")
				if len(class) > 0 {
					classes[p.Dir] = strings.Join(class, ", ")
				}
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
	return out, classes
}

// renameNeutral drops from a decoded result what a rename changes by its
// nature (see renameResults), appending each classification to class in
// order, and reads each old name in a string as its new one.
func renameNeutral(v any, names [2][2]string, class *[]string) any {
	switch x := v.(type) {
	case map[string]any:
		if c, ok := x["classification"].(string); ok {
			*class = append(*class, c)
		}
		for _, k := range []string{"fingerprint", "classification", "template_digest", "schema_digest"} {
			delete(x, k)
		}
		for _, k := range sortedNames(x) {
			x[k] = renameNeutral(x[k], names, class)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = renameNeutral(e, names, class)
		}
		return x
	case string:
		for _, n := range names {
			if n[0] != "" && n[0] != n[1] {
				x = strings.ReplaceAll(x, n[0], n[1])
			}
		}
		return x
	}
	return v
}
