package library

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	goyang "github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// BindOptions are Bind's options.
type BindOptions struct {
	// Modules name the modules to bind the parser to, each "<module>" or
	// "<module>@<revision>": the model the template fills, and any
	// deviation module. The modules they import and include are worked
	// out from Dir; naming one with its revision picks that revision
	// where Dir holds several.
	Modules []string
	// Dir is the module folder the binding is worked out from: flat
	// "<module>@<revision>.yang" files, such as a checkout of a vendor's
	// or a standards body's YANG. Only read; nothing outside the files
	// the binding pins is used.
	Dir fs.FS
	// Store copies every pinned module's file into the library's yang/
	// folder, for modules whose licence lets the library hold them. A
	// file there already must have the same bytes: a library module is
	// never replaced.
	Store bool
}

// BindResult is what Bind would write.
type BindResult struct {
	// Parser is the parser bound, "<platform>/<software_version>/<command_stem>".
	Parser string `json:"parser"`
	// Binding is the binding's number in the command's bindings.yaml.
	Binding int `json:"binding"`
	// New is true when the number is new: no binding of the command pinned
	// these modules already.
	New bool `json:"new"`
	// Modules are the pinned modules, sorted by name.
	Modules []parser.StandardModule `json:"modules"`
	// Files are the library files to write, library-relative: the
	// command's bindings.yaml (when the number is new), the version list,
	// templates.yaml when the template gets its own number, and with
	// Store the modules' files under yang/.
	Files []File `json:"-"`
}

// moduleFileName reads a module folder's file name "<module>@<revision>.yang".
var moduleFileName = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.-]*)@([0-9]{4}-[0-9]{2}-[0-9]{2})\.yang$`)

// Bind binds the parser id names to a standard YANG model (#633): it works
// out the closure of opts.Modules from opts.Dir (every module they import
// or include, at the revision-date an import names, else the one revision
// Dir holds; several without a revision-date is an error asking for one),
// pins each by revision and SHA-256, and points the parser's software
// version at that binding in place of a schema revision. Only that
// software version moves: an identical binding of the command keeps its
// number, a different one gets the next number, and no binding number is
// ever changed (Writeback). The parser's template is kept; when another
// software version shares it with a schema revision, this version gets
// its own number of the same text.
//
// It reads only and returns the files to write; a front end that may
// write (the command line) writes them. The MCP server never binds.
func Bind(fsys fs.FS, id ID, opts BindOptions) (*BindResult, error) {
	if opts.Dir == nil {
		return nil, errors.New("bind needs a module folder to work the binding out from")
	}
	if len(opts.Modules) == 0 {
		return nil, errors.New("bind needs at least one module: the model the template fills")
	}
	snap, _, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	if p == nil {
		return nil, fmt.Errorf("%w %s", ErrNoSuchParser, id.ParserDir())
	}
	files, err := moduleClosure(opts.Dir, opts.Modules)
	if err != nil {
		return nil, err
	}
	if err := lib.pinConflicts(files); err != nil {
		return nil, err
	}
	binding := make([]parser.StandardModule, 0, len(files))
	for _, f := range files {
		binding = append(binding, f.m)
	}
	binding = parser.SortedBinding(binding)

	m := p.Manifest
	m.Binding = binding
	data, err := encodeYAML(&m)
	if err != nil {
		return nil, err
	}
	write := []parser.File{{Path: p.Dir + "/" + parser.ManifestFile, Data: data}}
	if p.Schema != nil {
		// Either/or: the version leaves its schema revision.
		write = append(write, parser.File{Path: p.Dir + "/" + parser.SchemaFile})
	}
	out, err := Writeback(snap, write, WritebackOptions{NewNumber: true})
	if err != nil {
		return nil, err
	}
	res := &BindResult{Parser: p.Dir, Modules: binding}
	cdir := lib.RealPath(p.Dir + "/" + parser.ManifestFile)
	cdir = cdir[:strings.LastIndex(cdir, "/")]
	for _, f := range out {
		res.Files = append(res.Files, File(f))
		if f.Path == cdir+"/"+BindingsFile {
			res.New = true
		}
	}
	// The number the version list now names.
	after, err := Load(overlay(snap, res.Files))
	if err != nil {
		return nil, fmt.Errorf("bug: the library doesn't load after binding %s: %w", p.Dir, err)
	}
	ap := after.asm.parsers[p.Dir]
	if ap == nil || ap.binding == 0 {
		return nil, fmt.Errorf("bug: %s isn't bound after binding it", p.Dir)
	}
	res.Binding = ap.binding
	if opts.Store {
		for _, f := range files {
			at := YANGDir + "/" + f.m.File()
			if cur, err := fs.ReadFile(snap, at); err == nil {
				if !bytes.Equal(cur, f.data) {
					return nil, fmt.Errorf("%s is in the library with other bytes (sha256 %s, not %s): a library module is never replaced. Bind to the one the library holds, or remove it by hand if nothing pins it", at, parser.ModuleSHA256(cur), f.m.SHA256)
				}
				continue
			}
			res.Files = append(res.Files, File{Path: at, Data: f.data})
		}
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })
	return res, nil
}

// overlay is fsys with files written over it.
func overlay(fsys fs.FS, files []File) fs.FS {
	pf := make([]parser.File, len(files))
	for i, f := range files {
		pf[i] = parser.File(f)
	}
	return guard.OverlayFS(fsys, pf)
}

// boundModule is one module of a closure, with its file's bytes.
type boundModule struct {
	m    parser.StandardModule
	data []byte
}

// moduleClosure works out the modules of a binding from dir: the modules
// named (each "<module>" or "<module>@<revision>") and every module they
// import or include, recursively, each pinned to one revision. It refuses
// rather than guesses: a module dir holds in several revisions where no
// import names one, a module it doesn't hold, and two revisions of one
// module in the closure are errors.
func moduleClosure(dir fs.FS, names []string) ([]boundModule, error) {
	revs := map[string][]string{} // module -> revisions dir holds, sorted
	ents, err := fs.ReadDir(dir, ".")
	if err != nil {
		return nil, fmt.Errorf("cannot read the module folder: %w", err)
	}
	for _, e := range ents {
		if sm := moduleFileName.FindStringSubmatch(e.Name()); sm != nil && e.Type().IsRegular() {
			revs[sm[1]] = append(revs[sm[1]], sm[2])
		}
	}
	for _, r := range revs {
		sort.Strings(r)
	}
	chosen := map[string]string{} // module -> revision
	pick := func(name, rev, by string) (string, error) {
		if have, ok := chosen[name]; ok {
			if rev != "" && rev != have {
				return "", fmt.Errorf("%s needs revision %s of %s, but the binding has revision %s of it already: a schema context holds one revision of each module", by, rev, name, have)
			}
			return have, nil
		}
		held := revs[name]
		switch {
		case len(held) == 0:
			return "", fmt.Errorf("%s needs module %s, but the module folder holds no %s@<revision>.yang", by, name, name)
		case rev != "":
			for _, h := range held {
				if h == rev {
					return rev, nil
				}
			}
			return "", fmt.Errorf("%s needs revision %s of module %s, but the module folder holds only %s", by, rev, name, strings.Join(held, ", "))
		case len(held) > 1:
			return "", fmt.Errorf("%s needs module %s, and the module folder holds revisions %s of it: name the one to pin (%s@<revision>)", by, name, strings.Join(held, ", "), name)
		}
		return held[0], nil
	}
	var queue []string
	for _, n := range names {
		name, rev, _ := strings.Cut(n, "@")
		r, err := pick(name, rev, "the binding")
		if err != nil {
			return nil, err
		}
		if _, ok := chosen[name]; !ok {
			chosen[name] = r
			queue = append(queue, name)
		}
	}
	var out []boundModule
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		m := parser.StandardModule{Name: name, Revision: chosen[name]}
		data, err := fs.ReadFile(dir, m.File())
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", m.File(), err)
		}
		m.SHA256 = parser.ModuleSHA256(data)
		out = append(out, boundModule{m, data})
		stmts, err := goyang.Parse(string(data), m.File())
		if err != nil {
			return nil, fmt.Errorf("%s doesn't parse as YANG: %w", m.File(), err)
		}
		if len(stmts) != 1 || stmts[0].Argument != name {
			return nil, fmt.Errorf("%s doesn't hold exactly the module %s", m.File(), name)
		}
		latest := ""
		for _, s := range stmts[0].SubStatements() {
			if s.Keyword == "revision" && s.Argument > latest {
				latest = s.Argument
			}
		}
		if latest != m.Revision {
			return nil, fmt.Errorf("%s's latest revision is %s, not the %s its name says: rename the file to %s@%s.yang, or supply the right file", m.File(), orNone(latest), m.Revision, name, orNone(latest))
		}
		for _, s := range stmts[0].SubStatements() {
			if s.Keyword != "import" && s.Keyword != "include" && s.Keyword != "belongs-to" {
				continue
			}
			rev := ""
			for _, sub := range s.SubStatements() {
				if sub.Keyword == "revision-date" {
					rev = sub.Argument
				}
			}
			r, err := pick(s.Argument, rev, "module "+name)
			if err != nil {
				return nil, err
			}
			if _, ok := chosen[s.Argument]; !ok {
				chosen[s.Argument] = r
				queue = append(queue, s.Argument)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].m.Name < out[j].m.Name })
	return out, nil
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// pinConflicts refuses a module the library already has at the same
// name@revision with another sha256, in any command's bindings.yaml or in
// its yang/ folder: one name@revision is one module.
func (l *Library) pinConflicts(files []boundModule) error {
	for _, f := range files {
		for _, key := range sortedNames(l.asm.commands) {
			c := l.asm.commands[key]
			for _, n := range sortedNumbers(c.bindingsOf()) {
				for _, m := range c.bindingsOf()[n].Modules {
					if m.Name == f.m.Name && m.Revision == f.m.Revision && m.SHA256 != f.m.SHA256 {
						return fmt.Errorf("%s in the module folder has sha256 %s, but binding %d in %s/%s pins %s with sha256 %s: one name@revision is one module. Use the library's copy, or find out which is right before binding", f.m.File(), f.m.SHA256, n, c.dir, BindingsFile, f.m, m.SHA256)
					}
				}
			}
		}
		if have, ok := l.asm.modules[f.m.File()]; ok {
			if sum := parser.ModuleSHA256(have.Data); sum != f.m.SHA256 {
				return fmt.Errorf("%s in the module folder has sha256 %s, but the library's %s/%s has sha256 %s: one name@revision is one module. Use the library's copy, or find out which is right before binding", f.m.File(), f.m.SHA256, YANGDir, f.m.File(), sum)
			}
		}
	}
	return nil
}
