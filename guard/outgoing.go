package guard

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"sort"

	"github.com/roc-ops/gottp/parser"
)

// Outgoing is a file gottp made from a library's files that is about to
// leave the machine, such as a file of a schema bundle.
type Outgoing struct {
	// Path is where the file is going, slash-separated; the findings name
	// it.
	Path string
	Data []byte
	// Sources are the library-relative files its content was made from,
	// all in one parser folder. An acceptance of the library, of that
	// parser, or of one of these files covers a finding in it. With no
	// sources, only the library's acceptances (scope library) apply.
	//
	// A file made from identical files of several parser folders (a schema
	// bundle revision several software versions share) is given once per
	// parser folder, each entry with the same Path and Data and that
	// folder's sources: it is scanned for each parser's sample values, a
	// finding is reported once, and it is accepted only when it is
	// accepted for every entry.
	Sources []string
	// VersionNames are Path, or folders above it, named after a software
	// version, and VersionFields where the file's text holds a software
	// version: the address rules skip the version there, and only there,
	// when it is one token with one address (VersionToken) and a name is
	// its cleaned form (#862).
	VersionNames  []VersionName
	VersionFields []VersionField
}

// CheckFiles runs the sample guard's pattern layer over files about to
// leave the machine: each file's text and the parts of its path. fsys is
// the library the files were made from: its guard.yaml files hold the
// acceptances. A .json file is scanned string by string, a .ttp file as a
// template (a variable is not a secret) and a .yang file as a schema (a
// list's key statement is not a secret line).
//
// When the guard blocks it returns the result and a *Blocked error. It
// returns another error when a file's sources aren't library-relative
// files of one parser folder. It reads only and never writes.
func CheckFiles(fsys fs.FS, files []Outgoing) (*Result, error) {
	res := &Result{Kind: KindGuard, FormatVersion: parser.ResultFormatVersion, Paths: []string{}, Findings: []Finding{}, Problems: []parser.Problem{}}
	s := &scanner{fsys: fsys, res: res, parserDirs: map[string]bool{}}
	var guardFiles []string
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if d.IsDir() || inDotFolder(p) {
			return nil
		}
		switch d.Name() {
		case parser.ManifestFile:
			s.parserDirs[path.Dir(p)] = true
		case FileName:
			guardFiles = append(guardFiles, p)
		}
		return nil
	})
	sort.Strings(guardFiles)
	s.loadAcceptances(guardFiles)

	s.versionNames = map[string][]string{}
	for _, f := range files {
		if err := checkVersionNaming(f); err != nil {
			return nil, err
		}
		for _, n := range f.VersionNames {
			s.versionNames[n.Path] = append(s.versionNames[n.Path], n.Version)
		}
	}
	sorted := append([]Outgoing(nil), files...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for i, f := range sorted {
		if !fs.ValidPath(f.Path) {
			return nil, fmt.Errorf("%q is not a slash-separated relative path", f.Path)
		}
		again := i > 0 && sorted[i-1].Path == f.Path
		if again && (!bytes.Equal(sorted[i-1].Data, f.Data) || len(f.Sources) == 0 || len(sorted[i-1].Sources) == 0) {
			return nil, fmt.Errorf("%s is given twice, with other data or without sources", f.Path)
		}
		c := leafCtx{scoped: true, scopes: []string{}, versions: f.VersionFields}
		for i, src := range f.Sources {
			if !fs.ValidPath(src) {
				return nil, fmt.Errorf("%s: source %q is not a library-relative path", f.Path, src)
			}
			dir := s.parserOf(src)
			if i > 0 && dir != c.parserDir {
				return nil, fmt.Errorf("%s: sources %s and %s are not in one parser folder", f.Path, f.Sources[0], src)
			}
			c.parserDir = dir
			c.scopes = append(c.scopes, src)
		}
		switch path.Ext(f.Path) {
		case ".ttp":
			c.mode = modeTemplate
		case ".yang":
			c.mode = modeYANG
		}
		if !again {
			res.Files++
		}

		before := len(s.findings)
		s.patternPath(f.Path)
		data, _ := s.text(f.Path, f.Data)
		if path.Ext(f.Path) == ".json" {
			leaves, err := walkJSON(data)
			if err == nil {
				s.patternJSON(f.Path, data, leaves, func(jsonLeaf) leafCtx { return c })
			} else {
				s.problem(f.Path, "not one JSON value (%v): scanned as text", err)
				s.outgoingLines(f.Path, string(data), c, nil)
			}
		} else {
			var versions []versionSpan
			if path.Ext(f.Path) == ".yaml" {
				versions = outgoingYAMLSpans(data, f.VersionFields)
			}
			s.outgoingLines(f.Path, string(data), c, versions)
		}
		if c.parserDir != "" {
			s.copyFindings(f.Path, f.Data, c.parserDir, &c)
		}
		for i := before; i < len(s.findings); i++ {
			s.findings[i].scopes, s.findings[i].parserDir = c.scopes, c.parserDir
		}
	}
	s.finish()
	if !res.Passed {
		return res, &Blocked{Result: res}
	}
	return res, nil
}

// outgoingLines runs the pattern layer over an outgoing file's text line by
// line, read in c's mode, skipping the software versions at versions.
func (s *scanner) outgoingLines(name, text string, c leafCtx, versions []versionSpan) {
	for i, hs := range modeLineHits(text, c.mode) {
		for _, h := range hs {
			if versionHit(versions, i, h) {
				continue
			}
			s.add(Finding{File: name, Line: i + 1, Column: h.col + 1, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value})
		}
	}
}
