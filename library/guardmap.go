package library

import (
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// RealGuard maps a guard result over the library's guard view (GuardView)
// back to the library's own files: each finding's and problem's path, and
// the selection. A finding in a template or revision several software
// versions share is one finding, of the shared file.
func (l *Library) RealGuard(r *guard.Result) {
	if r == nil || l == nil || l.asm == nil {
		return
	}
	seen := map[string]bool{}
	out := r.Findings[:0:0]
	for _, f := range r.Findings {
		f.File = l.RealPath(f.File)
		k := fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s", f.File, f.Line, f.Column, f.Pointer, f.Kind, f.Layer, f.Rule, f.Variable, f.Preview)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, f)
	}
	if out == nil {
		out = []guard.Finding{}
	}
	r.Findings = out
	r.Problems = l.realProblems(r.Problems)
	for i, p := range r.Paths {
		r.Paths[i] = l.RealPath(p)
	}
}

// GuardFiles is the number of library files a guard scan of the guard
// view (GuardView) reads: a file the view copies to several parsers, such
// as a shared template, counts once.
func (l *Library) GuardFiles() int {
	if l == nil || l.asm == nil {
		return 0
	}
	files := map[string]bool{}
	_ = fs.WalkDir(l.asm.guardView(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files[l.RealPath(p)] = true
		}
		return nil
	})
	return len(files)
}

func (l *Library) realProblems(ps []parser.Problem) []parser.Problem {
	seen := map[parser.Problem]bool{}
	out := []parser.Problem{}
	for _, p := range ps {
		r := *l.asm.realProblem(&p)
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// RealAnonymize maps an anonymizer result over the guard view back to the
// library's own files: the files to write (Writeback, reading the library
// as it is from fsys), and every path it reports.
func (l *Library) RealAnonymize(fsys fs.FS, r *guard.AnonymizeResult) error {
	if r == nil || l == nil || l.asm == nil {
		return nil
	}
	var err error
	if r.Files, err = Writeback(fsys, r.Files); err != nil {
		return err
	}
	// The originals are the library's files the writes replace, as they
	// are now (nil for a new file).
	r.Originals = r.Originals[:0]
	for _, f := range r.Files {
		prev, err := fs.ReadFile(fsys, f.Path)
		if err != nil {
			prev = nil
		}
		r.Originals = append(r.Originals, parser.File{Path: f.Path, Data: prev})
	}
	for i := range r.Paths {
		r.Paths[i] = l.RealPath(r.Paths[i])
	}
	changed := map[string]bool{}
	for _, c := range r.Changed {
		changed[l.RealPath(c)] = true
	}
	for _, f := range r.Files {
		if changed[f.Path] || isLayoutDoc(f.Path) || len(r.Changed) > 0 && f.Path == GuardFile {
			changed[f.Path] = true
		}
	}
	r.Changed = r.Changed[:0]
	for c := range changed {
		r.Changed = append(r.Changed, c)
	}
	sort.Strings(r.Changed)
	for i := range r.Failures {
		r.Failures[i].Path = l.RealPath(r.Failures[i].Path)
	}
	if r.Report != nil {
		for i := range r.Report.Failures {
			r.Report.Failures[i].Path = l.RealPath(r.Report.Failures[i].Path)
		}
	}
	return nil
}

// viewSelection maps selection paths of the library (files or folders, as
// a person names them) to paths of the guard view: a path the view holds
// as it is stays, and any other is replaced by the view's files that come
// from at or under it.
func (l *Library) viewSelection(paths []string) []string {
	if len(paths) == 0 || l == nil || l.asm == nil {
		return paths
	}
	gv := l.asm.guardView().(fstest.MapFS)
	var out []string
	for _, p := range paths {
		if _, ok := gv[p]; ok {
			out = append(out, p)
			continue
		}
		if _, err := fs.Stat(gv, p); err == nil {
			out = append(out, p)
			continue
		}
		hit := l.asm.viewPaths(p)
		for v := range gv {
			if r := l.RealPath(v); r != v && (r == p || strings.HasPrefix(r, p+"/")) && !slices.Contains(hit, v) {
				hit = append(hit, v)
			}
		}
		if len(hit) == 0 {
			out = append(out, p) // the guard says it isn't there
		}
		sort.Strings(hit)
		out = append(out, hit...)
	}
	return out
}

// GuardScan runs the sample guard (guard.Scan) over the library at the
// root of fsys, through its guard view (GuardView): each software
// version's parser is checked as a parser folder, and every result path
// is the library's own file. Selection paths (opts.Paths) are the
// library's files or folders.
func GuardScan(fsys fs.FS, opts *guard.Options) (*guard.Result, error) {
	lib, _ := Load(fsys)
	o := guard.Options{}
	if opts != nil {
		o = *opts
	}
	sel := append([]string(nil), o.Paths...)
	o.Paths = lib.viewSelection(o.Paths)
	res, err := guard.Scan(lib.GuardView(), &o)
	if res != nil {
		lib.RealGuard(res)
		res.Paths = sel
		if res.Paths == nil {
			res.Paths = []string{}
		}
		if len(sel) == 0 {
			res.Files = lib.GuardFiles()
		}
	}
	return res, err
}

// GuardAccept accepts a finding (guard.Accept) in the library at the root
// of fsys: req.File is a library file, and the returned guard.yaml is the
// library's own (the root's, or the command folder's), ready to write.
func GuardAccept(fsys fs.FS, req guard.AcceptRequest) (parser.File, error) {
	lib, _ := Load(fsys)
	if v := lib.asm.viewPaths(req.File); len(v) > 0 {
		req.File = v[0]
	}
	f, err := guard.Accept(lib.GuardView(), req)
	if err != nil {
		return f, err
	}
	real, err := Writeback(fsys, []parser.File{f})
	if err != nil {
		return parser.File{}, err
	}
	if len(real) != 1 {
		return parser.File{}, fmt.Errorf("internal error: accepting wrote %d files", len(real))
	}
	return real[0], nil
}
