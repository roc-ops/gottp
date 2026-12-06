package library

// What a change to a whole library (the migration to ADR 0005's layout,
// gottp schema rename-modules) compares before and after: test results,
// guard findings, and the reach of guard acceptances.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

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

// findingDifferences lists the differences between two guard results,
// the old library's and the new one's (nl).
func findingDifferences(nl *Library, how string, og, ng *guard.Result) []string {
	var out []string
	ok, nk := guardKeys(og), guardKeys(ng)
	for _, k := range sortedNames(ok) {
		if d := ok[k] - nk[k]; d > 0 {
			out = append(out, "a guard finding of the old library is gone"+how+": "+k)
		}
	}
	for _, k := range sortedNames(nk) {
		if d := nk[k] - ok[k]; d > 0 {
			out = append(out, "a guard finding the old library doesn't have"+how+": "+nl.RealPath(strings.SplitN(k, " ", 2)[0])+" "+k)
		}
	}
	return out
}
