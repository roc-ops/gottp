package guard

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// KindGuard is the kind of a Result document in the result format.
const KindGuard = "guard"

// Detection layers.
const (
	// LayerPattern: found in raw text by its shape (an address, a MAC,
	// an email, a secret line).
	LayerPattern = "pattern"
	// LayerField: captured by a sensitive variable, found through the
	// parser's source map or in an approved output.
	LayerField = "field"
)

// Finding is one value the sample guard flags. Its value is never part of
// it: Preview masks it.
type Finding struct {
	// File is the file's path relative to the root of the fs.FS scanned
	// (library-relative in a library), or the name of an exported file.
	File string `json:"file"`
	// Line and Column are 1-based; Column counts bytes. In a JSON file
	// they are where the string, number or key holding the value starts,
	// and Pointer names it.
	Line   int `json:"line"`
	Column int `json:"column"`
	// Pointer is the JSON Pointer (RFC 6901) of the string, number or key
	// holding the value, in a JSON file only. For a key, it points at the
	// value the key names.
	Pointer string `json:"pointer,omitempty"`
	Kind    string `json:"kind"`
	// Layer is pattern or field.
	Layer string `json:"layer"`
	// Rule names the secret-line rule that found a secret.
	Rule string `json:"rule,omitempty"`
	// Variable is the sensitive variable's path, for the field layer.
	Variable string `json:"variable,omitempty"`
	// Preview is the value masked (see Preview).
	Preview string `json:"preview"`

	value string
	// scopes are the files (relative to the scan root) whose
	// acceptances apply, when they aren't just File (an exported file).
	scopes []string
	// parserDir is the parser folder whose guard.yaml applies, or ""
	// when the finding is outside a parser.
	parserDir string
}

// Result is a sample guard run: the findings no acceptance covers, which
// block, and the problems that kept the guard from checking something,
// which block too.
type Result struct {
	// Kind is KindGuard.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state, when
	// the caller sets them (SetLibrary).
	LibraryID     string `json:"library_id,omitempty"`
	LibraryDigest string `json:"library_digest,omitempty"`
	// Paths is the selection, sorted; empty for everything.
	Paths []string `json:"paths"`
	// Passed is true when there is no finding and no problem: the data may
	// leave.
	Passed bool `json:"passed"`
	// Files is the number of files scanned.
	Files int `json:"files"`
	// Accepted is the number of findings an acceptance in guard.yaml
	// covers.
	Accepted int `json:"accepted"`
	// Findings are the findings no acceptance covers, sorted by file,
	// line, column, pointer and kind.
	Findings []Finding `json:"findings"`
	// Problems are what the guard couldn't check, sorted by path: a parser
	// that doesn't load or parse (so its field layer can't run), a broken
	// guard.yaml or approved output.
	Problems []parser.Problem `json:"problems"`
}

// SetLibrary records the library the guard ran over.
func (r *Result) SetLibrary(id, digest string) { r.LibraryID, r.LibraryDigest = id, digest }

// Options are Scan's options.
type Options struct {
	// Paths selects what to scan: files or folders relative to the root,
	// slash-separated. Empty scans everything.
	Paths []string
}

// Scan runs the sample guard over the files of fsys, a library or a
// standalone parser folder. It reads only and never writes.
//
// The pattern layer scans every file but guard.yaml: IPv4 and IPv6
// addresses, MACs in three notations, emails and secret lines. The field
// layer parses each parser's samples (parser.Parser.Captures) and reads its
// approved outputs, and flags the values of sensitive variables (the default
// names, DefaultSensitive, and the manifest's sensitive tags). Dotfiles and
// dot folders are skipped, as the library digest skips them.
//
// A finding is accepted, and doesn't block, when an entry of guard.yaml with
// its value and kind (or kind anonymized) covers its file: the library root's
// guard.yaml with scope library or the file's library-relative path, or its
// parser folder's guard.yaml with scope parser or the file's parser-relative
// path.
//
// It returns an error only for a path in opts that names nothing, or a file
// system that can't be read.
func Scan(fsys fs.FS, opts *Options) (*Result, error) {
	if opts == nil {
		opts = &Options{}
	}
	res := &Result{Kind: KindGuard, FormatVersion: parser.ResultFormatVersion, Paths: []string{}, Findings: []Finding{}, Problems: []parser.Problem{}}
	var sel []string
	for _, p := range opts.Paths {
		c := path.Clean(strings.TrimPrefix(p, "./"))
		if !fs.ValidPath(c) {
			return nil, fmt.Errorf("%q is not a path relative to the root", p)
		}
		if _, err := fs.Stat(fsys, c); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
		sel = append(sel, c)
	}
	sort.Strings(sel)
	res.Paths = append(res.Paths, sel...)
	selected := func(file string) bool {
		if len(sel) == 0 {
			return true
		}
		for _, s := range sel {
			if s == "." || file == s || strings.HasPrefix(file, s+"/") {
				return true
			}
		}
		return false
	}

	s := &scanner{fsys: fsys, res: res}
	var files []string
	parserDirs := map[string]bool{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			if selected(p) {
				s.problem(p, "not a regular file, so the guard can't scan it (symlinks and special files are not allowed)")
			}
			return nil
		}
		if d.Name() == parser.ManifestFile {
			parserDirs[path.Dir(p)] = true
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.parserDirs = parserDirs
	s.loadAcceptances(files)

	for _, f := range files {
		if path.Base(f) == FileName || !selected(f) {
			continue
		}
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		res.Files++
		s.patternFile(f, data)
	}

	// The field layer, per parser with a selected sample or approved
	// output.
	dirs := make([]string, 0, len(parserDirs))
	for d := range parserDirs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		var want []string
		for _, f := range files {
			if !selected(f) || s.parserOf(f) != dir {
				continue
			}
			rel := relTo(dir, f)
			if strings.HasPrefix(rel, parser.SamplesDir+"/") || strings.HasPrefix(rel, parser.ExpectedDir+"/") {
				want = append(want, f)
			}
		}
		if len(want) > 0 {
			s.fieldParser(dir, want)
		}
	}
	s.finish()
	return res, nil
}

type scanner struct {
	fsys       fs.FS
	res        *Result
	parserDirs map[string]bool
	// accepts maps a folder ("." or a parser folder) to its guard.yaml's
	// entries.
	accepts  map[string][]Acceptance
	findings []Finding
}

func (s *scanner) problem(p, format string, args ...any) {
	s.res.Problems = append(s.res.Problems, parser.Problem{Path: p, Message: fmt.Sprintf(format, args...)})
}

// parserOf returns the parser folder holding file, or "" for none.
func (s *scanner) parserOf(file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if s.parserDirs[dir] {
			return dir
		}
		if dir == "." {
			return ""
		}
	}
}

// loadAcceptances reads every guard.yaml: at the library root or in a
// parser folder. One anywhere else is a problem, as is one that doesn't
// decode, or an entry whose scope doesn't fit where it is.
func (s *scanner) loadAcceptances(files []string) {
	s.accepts = map[string][]Acceptance{}
	for _, f := range files {
		if path.Base(f) != FileName {
			continue
		}
		dir := path.Dir(f)
		if dir != "." && !s.parserDirs[dir] {
			s.problem(f, "%s belongs at the library root or in a parser folder; it accepts nothing here", FileName)
			continue
		}
		data, err := fs.ReadFile(s.fsys, f)
		if err != nil {
			s.problem(f, "cannot read: %v", err)
			continue
		}
		gf, err := ParseFile(data)
		if err != nil {
			s.problem(f, "%v", err)
			continue
		}
		ok := true
		for i, a := range gf.Accepted {
			switch {
			case a.Scope == ScopeLibrary && s.parserDirs[dir]:
				s.problem(f, "accepted[%d]: scope library belongs in the library root's %s, not a parser's", i, FileName)
				ok = false
			case a.Scope == ScopeParser && !s.parserDirs[dir]:
				s.problem(f, "accepted[%d]: scope parser belongs in a parser folder's %s", i, FileName)
				ok = false
			}
		}
		if ok {
			s.accepts[dir] = gf.Accepted
		}
	}
}

// accepted reports whether an acceptance covers a finding.
func (s *scanner) accepted(f *Finding) bool {
	files := f.scopes
	if files == nil {
		files = []string{f.File}
	}
	pdir := f.parserDir
	if f.scopes == nil {
		pdir = s.parserOf(f.File)
	}
	match := func(a Acceptance) bool {
		return a.Value == f.value && (a.Kind == f.Kind || a.Kind == KindAnonymized)
	}
	// The library root's guard.yaml (or a standalone parser's own).
	for _, a := range s.accepts["."] {
		if !match(a) {
			continue
		}
		if a.Scope == ScopeLibrary || (a.Scope == ScopeParser && pdir == ".") {
			return true
		}
		for _, file := range files {
			if a.Scope == file {
				return true
			}
		}
	}
	if pdir == "" || pdir == "." {
		return false
	}
	for _, a := range s.accepts[pdir] {
		if !match(a) {
			continue
		}
		if a.Scope == ScopeParser {
			return true
		}
		for _, file := range files {
			if pdir+"/"+a.Scope == file {
				return true
			}
		}
	}
	return false
}

// patternFile runs the pattern layer over one file: line by line, or for a
// JSON file over each decoded string and key.
func (s *scanner) patternFile(name string, data []byte) {
	if strings.HasSuffix(name, ".json") {
		leaves, err := walkJSON(data)
		if err == nil {
			s.patternJSON(name, data, leaves, nil)
			return
		}
		s.problem(name, "not one JSON value (%v): scanned as text", err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		for _, h := range lineHits(strings.TrimSuffix(line, "\r")) {
			s.add(Finding{File: name, Line: i + 1, Column: h.col + 1, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value})
		}
	}
}

// patternJSON runs the pattern layer over the strings and keys of a JSON
// file. scopeOf, when set, gives a leaf's acceptance scope (an exported
// file).
func (s *scanner) patternJSON(name string, data []byte, leaves []jsonLeaf, scopeOf func(jsonLeaf) ([]string, string)) {
	pos := newPositions(data)
	for _, l := range leaves {
		if l.number {
			continue
		}
		line, col := pos.at(l.offset)
		for _, text := range strings.Split(l.value, "\n") {
			for _, h := range lineHits(strings.TrimSuffix(text, "\r")) {
				f := Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value}
				if scopeOf != nil {
					f.scopes, f.parserDir = scopeOf(l)
				}
				s.add(f)
			}
		}
	}
}

func lineHits(line string) []hit {
	return append(patternHits(line), secretHits(line)...)
}

// fieldParser runs the field layer over the selected samples and approved
// outputs of the parser in dir.
func (s *scanner) fieldParser(dir string, files []string) {
	p, err := parser.Load(s.fsys, dir)
	if err != nil {
		var le *parser.LoadError
		msg := err.Error()
		if errors.As(err, &le) && len(le.Problems) > 0 {
			msg = le.Problems[0].Error()
			if len(le.Problems) > 1 {
				msg += fmt.Sprintf(" (and %d more)", len(le.Problems)-1)
			}
		}
		s.problem(dir, "the parser doesn't load, so the guard can't check its samples and approved outputs by variable: %s", msg)
		return
	}
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	tags := p.Manifest.Sensitive
	for _, smp := range p.Samples {
		if want[smp.Path] {
			caps, err := p.Captures(smp.Text)
			if err != nil {
				s.problem(smp.Path, "the template can't parse this sample, so the guard can't check it by variable: %v", err)
			} else {
				for _, c := range caps {
					s.fieldValue(Finding{File: smp.Path, Line: c.Line, Column: c.Column, Layer: LayerField, Variable: c.Variable, value: c.Value}, c.Variable, c.Name, tags)
				}
			}
		}
		if smp.ExpectedPath != "" && want[smp.ExpectedPath] {
			leaves, err := walkJSON(smp.Expected)
			if err != nil {
				continue // the pattern layer reported it
			}
			s.fieldJSON(smp.ExpectedPath, smp.Expected, leaves, 0, tags, nil)
		}
	}
}

// fieldJSON runs the field layer over a JSON document's values: a value is
// a sensitive variable's when its object keys, from skip on, joined by "."
// name one.
func (s *scanner) fieldJSON(name string, data []byte, leaves []jsonLeaf, skip int, tags map[string]string, scopeOf func(jsonLeaf) ([]string, string)) {
	pos := newPositions(data)
	for _, l := range leaves {
		if l.isKey || len(l.keys) <= skip {
			continue
		}
		keys := l.keys[skip:]
		line, col := pos.at(l.offset)
		variable := strings.Join(keys, ".")
		f := Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Layer: LayerField, Variable: variable, value: l.value}
		if scopeOf != nil {
			f.scopes, f.parserDir = scopeOf(l)
		}
		s.fieldValue(f, variable, keys[len(keys)-1], tags)
	}
}

// fieldValue adds f when its variable is sensitive and its value is one the
// guard flags.
func (s *scanner) fieldValue(f Finding, variable, name string, tags map[string]string) {
	kind := fieldKind(variable, name, tags)
	if kind == "" || strings.TrimSpace(f.value) == "" || fieldNeverFlagged(kind, f.value) {
		return
	}
	f.Kind = kind
	s.add(f)
}

// fieldNeverFlagged applies the exclusions to a sensitive variable's value:
// the addresses the pattern layer never flags, documentation domains, and
// documentation AS numbers.
func fieldNeverFlagged(kind, v string) bool {
	v = strings.TrimSpace(v)
	switch kind {
	case KindIPv4:
		a, ok := parseIPv4(v)
		return ok && neverFlaggedIPv4(a)
	case KindIPv6:
		a, err := netip.ParseAddr(v)
		if err != nil {
			return false
		}
		if a.Is4() || a.Is4In6() {
			return neverFlaggedIPv4(a.Unmap())
		}
		return neverFlaggedIPv6(a)
	case KindMAC:
		for _, re := range []*regexp.Regexp{macColonRe, macDashRe, macDottedRe} {
			if m := re.FindString(v); m == v {
				return neverFlaggedMAC(macBytes(v))
			}
		}
		return false
	case KindEmail:
		_, d, ok := strings.Cut(v, "@")
		return ok && documentationDomain(d)
	case KindDomain, KindHostname:
		return documentationDomain(v)
	case KindASN:
		n, ok := parseASN(v)
		return ok && documentationASN(n)
	}
	return false
}

// parseASN reads an AS number as plain digits or in asdot form (1.10).
func parseASN(v string) (uint64, bool) {
	if hi, lo, ok := strings.Cut(v, "."); ok {
		h, err1 := strconv.ParseUint(hi, 10, 16)
		l, err2 := strconv.ParseUint(lo, 10, 16)
		if err1 != nil || err2 != nil {
			return 0, false
		}
		return h<<16 | l, true
	}
	n, err := strconv.ParseUint(v, 10, 32)
	return n, err == nil
}

func (s *scanner) add(f Finding) {
	f.Preview = Preview(f.value)
	s.findings = append(s.findings, f)
}

// finish drops repeated findings, applies the acceptances and sorts.
func (s *scanner) finish() {
	type key struct {
		file, pointer, kind, value string
		line, col                  int
	}
	seen := map[key]int{}
	var uniq []Finding
	for _, f := range s.findings {
		k := key{f.File, f.Pointer, f.Kind, f.value, f.Line, f.Column}
		if i, ok := seen[k]; ok {
			// The field layer says more (the variable).
			if f.Layer == LayerField && uniq[i].Layer != LayerField {
				uniq[i] = f
			}
			continue
		}
		seen[k] = len(uniq)
		uniq = append(uniq, f)
	}
	for _, f := range uniq {
		if s.accepted(&f) {
			s.res.Accepted++
			continue
		}
		s.res.Findings = append(s.res.Findings, f)
	}
	sort.SliceStable(s.res.Findings, func(i, j int) bool {
		a, b := s.res.Findings[i], s.res.Findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Pointer != b.Pointer {
			return a.Pointer < b.Pointer
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Layer < b.Layer
	})
	sort.SliceStable(s.res.Problems, func(i, j int) bool { return s.res.Problems[i].Path < s.res.Problems[j].Path })
	s.res.Passed = len(s.res.Findings) == 0 && len(s.res.Problems) == 0
}

// positions turns byte offsets into 1-based lines and columns.
type positions struct{ starts []int }

func newPositions(data []byte) positions {
	p := positions{starts: []int{0}}
	for i, c := range data {
		if c == '\n' {
			p.starts = append(p.starts, i+1)
		}
	}
	return p
}

func (p positions) at(off int) (int, int) {
	i := sort.Search(len(p.starts), func(i int) bool { return p.starts[i] > off }) - 1
	return i + 1, off - p.starts[i] + 1
}
