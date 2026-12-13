package guard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/internal/resultpath"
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
	// and Pointer names it. Both are 0 for a value in the name of the file,
	// or of the folder File names; a value flagged in a name is masked in
	// File (and in every other finding's File and problem).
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
	// unacceptable is true for a finding no acceptance covers: one in a
	// guard.yaml's own free text.
	unacceptable bool
	// inPath is true for a finding in the file's (or folder's) path: Line
	// and Column are 0.
	inPath bool
	// copy is, for a copy of a sample's value found in another file
	// (copyFindings), the copy as it stands there, in its case: an
	// acceptance of it covers the finding too.
	copy string
	// copySpan is, for such a copy, where it stands in the text the copy
	// search read the file as (the file's text, or its JSON strings
	// joined: copiesInLeaves), so copies of two values in one file can be
	// told one inside the other.
	copySpan [2]int
}

// String describes the finding without its value: file, line, column,
// kind, layer and the masked preview. fmt's %v and %+v use it.
func (f Finding) String() string {
	where := fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column)
	if f.Pointer != "" {
		where += " " + f.Pointer
	}
	detail := f.Layer
	if f.Variable != "" {
		detail += " " + f.Variable
	}
	if f.Rule != "" {
		detail += " " + f.Rule
	}
	return fmt.Sprintf("%s %s %q (%s)", where, f.Kind, f.Preview, detail)
}

// GoString is fmt's %#v: the exported fields only, never the value.
func (f Finding) GoString() string {
	return fmt.Sprintf("guard.Finding{File:%q, Line:%d, Column:%d, Pointer:%q, Kind:%q, Layer:%q, Rule:%q, Variable:%q, Preview:%q}",
		f.File, f.Line, f.Column, f.Pointer, f.Kind, f.Layer, f.Rule, f.Variable, f.Preview)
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
	// Limits, when not nil, bound every parse the field layer runs (see
	// parser.Limits). A parse past a limit is a problem that blocks.
	Limits *parser.Limits
}

// Scan runs the sample guard over the files of fsys, a library or a
// standalone parser folder. It reads only and never writes.
//
// The pattern layer scans every file: IPv4 and IPv6
// addresses, MACs in three notations, emails and secret lines. The field
// layer parses each parser's samples (parser.Parser.Captures; a
// multi-input parser's set of captures as one parse, CaptureInputs, each
// finding in its capture's file) and reads its approved outputs, and flags
// the values of sensitive variables (the default names, DefaultSensitive,
// and the manifest's sensitive tags), and looks for the values it flags in
// all of a parser's samples in the parser's other selected files (its
// template, schema, manifest, notes and version evidence: copyFindings).
// A command-line prompt's device name in a sample or version evidence
// (PromptHosts) is a host name finding, and a value after a label naming
// a sensitive variable there ("System Name: edge-1", LabelValues) a
// finding of the name's kind. Dotfiles and
// dot folders get the pattern layer too; only .git and a library's write lock
// (parser.LockFile, at the top) are skipped. In file and folder names the
// pattern layer also flags the dashed forms of addresses and host names
// (10-1-2-3, 2600-1700--5, rtr1-corp-lab-zz), except an address in a parser's software
// version folder, which is named from its manifest. A file that
// isn't UTF-8 text (or UTF-16 with a byte order mark, which is decoded), or
// holds a NUL byte, is a problem. In guard.yaml the pattern layer scans
// everything but the accepted values, and no acceptance covers what it finds
// there.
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

	s := &scanner{fsys: fsys, res: res, limits: opts.Limits}
	files, err := s.walk(selected)
	if err != nil {
		return nil, err
	}
	s.loadAcceptances(files)

	for _, f := range files {
		if !selected(f) {
			continue
		}
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		res.Files++
		s.patternPath(f)
		if path.Base(f) == FileName {
			s.patternGuardFile(f, data)
			continue
		}
		s.patternFile(f, data)
		if sampleOrEvidenceFile(f) {
			s.promptFindings(f, data)
			s.labelFindings(f, data)
		}
	}

	// The field layer, per parser with a selected sample or approved
	// output.
	dirs := make([]string, 0, len(s.parserDirs))
	for d := range s.parserDirs {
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
	s.flushLabels()
	// The values the field layer flags in a parser's samples, in its
	// other selected files.
	for _, f := range files {
		dir := s.parserOf(f)
		if !selected(f) || dir == "" || !otherParserFile(dir, f) {
			continue
		}
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		s.copyFindings(f, data, dir, nil)
	}
	s.finish()
	return res, nil
}

// FoundValue is a value the guard finds, with its kind (the first of
// kindRank when it is found as more than one). It is the real value: it
// never belongs in anything that leaves the machine.
type FoundValue struct {
	Kind  string
	Value string
}

// ScanValues runs Scan and returns, with its result, the distinct values of
// the findings no acceptance covers, sorted by value. A caller checking
// that a copy of the library holds none of them uses it (with HoldsCopy).
func ScanValues(fsys fs.FS, opts *Options) (*Result, []FoundValue, error) {
	res, err := Scan(fsys, opts)
	if err != nil {
		return nil, nil, err
	}
	kinds := map[string]string{}
	for _, f := range res.Findings {
		if k, ok := kinds[f.value]; !ok || kindRank[f.Kind] < kindRank[k] {
			kinds[f.value] = f.Kind
		}
	}
	// A host-shaped word of a description or username is a host name
	// value of its own (as the anonymizer takes it), unless a guard.yaml
	// accepts it in every file the phrase was found in.
	where := map[string][]string{}
	for _, f := range res.Findings {
		where[f.value] = append(where[f.value], f.File)
	}
	idx, err := acceptanceIndex(fsys)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range sortedStrings(kinds) {
		if k := kinds[v]; k != KindDescription && k != KindUsername {
			continue
		}
		for _, w := range hostShapedWords(v) {
			if _, ok := kinds[w]; ok {
				continue
			}
			accepted := len(where[v]) > 0
			for _, file := range where[v] {
				accepted = accepted && idx.valueAccepted(w, file)
			}
			if !accepted {
				kinds[w] = KindHostname
				where[w] = where[v]
			}
		}
	}
	// The device names in the prompts of the selected samples and version
	// evidence (PromptHosts) are host name values, as the anonymizer
	// takes them, unless a guard.yaml accepts them for the file.
	prompts, err := promptValues(fsys, opts)
	if err != nil {
		return nil, nil, err
	}
	for _, pv := range prompts {
		if _, ok := kinds[pv.Value]; ok || idx.valueAccepted(pv.Value, pv.file) {
			continue
		}
		kinds[pv.Value] = KindHostname
		where[pv.Value] = append(where[pv.Value], pv.file)
	}
	// The first label (and the other label prefixes, HostLabels) of a
	// fully-qualified host name is a host name value of its own, as the
	// anonymizer takes it, under the same acceptance rule.
	for _, v := range sortedStrings(kinds) {
		for _, w := range HostLabels(kinds[v], v) {
			if _, ok := kinds[w]; ok {
				continue
			}
			accepted := len(where[v]) > 0
			for _, file := range where[v] {
				accepted = accepted && idx.valueAccepted(w, file)
			}
			if !accepted {
				kinds[w] = KindHostname
			}
		}
	}
	out := make([]FoundValue, 0, len(kinds))
	for v, k := range kinds {
		out = append(out, FoundValue{Kind: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return res, out, nil
}

// promptValue is a device name of a prompt (PromptHosts) and the file it
// is in.
type promptValue struct {
	Value, file string
}

// PromptValues returns the device names in the prompts (PromptHosts) of
// files of fsys, a sample's text or version evidence each, as host name
// values, and the values after their labels (LabelValues), with the file
// each is in, in order (TextValues): the values of the samples of
// a parser whose template must not run (a generated, unapproved one), for
// AnonymizeOptions.Values and the final check. A name a guard.yaml of
// fsys accepts with a scope covering its file is left out, as ScanValues
// leaves it out. It reads the files as text and runs no template.
func PromptValues(fsys fs.FS, files []string) ([]PlacedValue, error) {
	idx, err := acceptanceIndex(fsys)
	if err != nil {
		return nil, err
	}
	var out []PlacedValue
	seen := map[string]bool{}
	for _, f := range files {
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, err
		}
		for _, v := range TextValues(string(data)) {
			if seen[v.Value+"\x00"+f] || idx.valueAccepted(v.Value, f) {
				continue
			}
			seen[v.Value+"\x00"+f] = true
			out = append(out, PlacedValue{Kind: v.Kind, Value: v.Value, File: f})
		}
	}
	return out, nil
}

// promptValues returns the device names in the prompts of the samples and
// version evidence of fsys's parsers that opts selects (as Scan selects
// files), with their files, in order.
func promptValues(fsys fs.FS, opts *Options) ([]promptValue, error) {
	var paths []string
	if opts != nil {
		paths = opts.Paths
	}
	selected := func(f string) bool {
		if len(paths) == 0 {
			return true
		}
		for _, p := range paths {
			if p == "." || f == p || strings.HasPrefix(f, p+"/") {
				return true
			}
		}
		return false
	}
	var out []promptValue
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !selected(p) || !sampleOrEvidenceFile(p) {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		for _, w := range PromptHosts(string(data)) {
			out = append(out, promptValue{Value: w, file: p})
		}
		return nil
	})
	return out, err
}

// sampleOrEvidenceFile reports whether p is a sample text or version
// evidence file by where it is: in a samples or evidence folder, or a
// multi-input parser's capture (samples/<set>/<input>.txt).
func sampleOrEvidenceFile(p string) bool {
	dir := path.Base(path.Dir(p))
	return dir == parser.SamplesDir || dir == parser.EvidenceDir || path.Base(path.Dir(path.Dir(p))) == parser.SamplesDir
}

// walk lists the regular files of the scanned file system (all but .git
// and a library's write lock, parser.LockFile),
// sorted, and records its parser folders. A selected file that isn't a
// regular file is a problem.
func (s *scanner) walk(selected func(string) bool) ([]string, error) {
	var files []string
	parserDirs := map[string]bool{}
	err := fs.WalkDir(s.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Dotfiles and dot folders leave with the library too (a zip of
		// the folder, a careless copy): the pattern layer scans them. Only
		// git's own folder is skipped.
		if d.Name() == ".git" && d.IsDir() {
			return fs.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		// The write lock of a library at the top of fsys is the gottp
		// command's own, short-lived bookkeeping (which process holds it),
		// never part of the library.
		if p == parser.LockFile {
			return nil
		}
		if !d.Type().IsRegular() {
			if selected(p) {
				s.problem(p, "not a regular file, so the guard can't scan it (symlinks and special files are not allowed)")
			}
			return nil
		}
		// A manifest under a dot folder makes no parser (the loader skips
		// dot folders): its files get the pattern layer only.
		if d.Name() == parser.ManifestFile && !inDotFolder(p) {
			parserDirs[path.Dir(p)] = true
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.parserDirs = parserDirs
	return files, nil
}

type scanner struct {
	fsys       fs.FS
	res        *Result
	parserDirs map[string]bool
	// accepts maps a folder ("." or a parser folder) to its guard.yaml's
	// entries.
	accepts  map[string][]Acceptance
	findings []Finding
	// versionFolders are the folders right above the parser folders
	// (versionFolder), made on first use.
	versionFolders map[string]bool
	// pathsSeen are the paths whose segments patternPath scanned.
	pathsSeen map[string]bool
	// versionNames are the outgoing paths named after a software
	// version, with the versions (Outgoing.VersionNames).
	versionNames map[string][]string
	// versionOf caches the software_version of library files
	// (versionNamed).
	versionOf map[string]string
	// limits bound the field layer's parses (Options.Limits).
	limits *parser.Limits
	// sampleVals are the values the field layer flags in each parser's
	// samples and approved outputs (sampleValues), by parser folder.
	sampleVals map[string][]sampleValue
	// labels are the findings of values after labels (labelFindings),
	// added once the field layer ran (flushLabels); untagged are the
	// places where a template captures a value under a variable the
	// manifest tags none.
	labels   []Finding
	untagged map[labelSpan]bool
}

// problem records what the guard couldn't check. The values the message
// quotes (an error often quotes what it read) are masked.
func (s *scanner) problem(p, format string, args ...any) {
	s.res.Problems = append(s.res.Problems, parser.Problem{Path: p, Message: maskQuoted(fmt.Sprintf(format, args...))})
}

// inDotFolder reports whether a file is under a folder whose name starts
// with ".".
func inDotFolder(file string) bool {
	for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
		if strings.HasPrefix(path.Base(dir), ".") {
			return true
		}
	}
	return false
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
	if f.unacceptable {
		return false
	}
	files := f.scopes
	if files == nil {
		files = []string{f.File}
	}
	pdir := f.parserDir
	if f.scopes == nil {
		pdir = s.parserOf(f.File)
	}
	return s.acceptedIn(func(a Acceptance) bool {
		return (a.Value == f.value || f.copy != "" && a.Value == f.copy) && (a.Kind == f.Kind || a.Kind == KindAnonymized)
	}, files, pdir)
}

// valueAccepted reports whether a guard.yaml entry accepts value, of any
// kind, with a scope covering file: the library, file's parser, or file
// itself.
func (s *scanner) valueAccepted(value, file string) bool {
	return s.acceptedIn(func(a Acceptance) bool { return a.Value == value }, []string{file}, s.parserOf(file))
}

// acceptedIn reports whether an acceptance match takes, with a scope
// covering one of files (of the parser at pdir), is in a guard.yaml.
func (s *scanner) acceptedIn(match func(Acceptance) bool, files []string, pdir string) bool {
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

// acceptanceIndex reads the guard.yaml files of fsys (as Scan does) into a
// scanner that answers valueAccepted.
func acceptanceIndex(fsys fs.FS) (*scanner, error) {
	s := &scanner{fsys: fsys, res: &Result{Problems: []parser.Problem{}}}
	files, err := s.walk(func(string) bool { return true })
	if err != nil {
		return nil, err
	}
	s.loadAcceptances(files)
	return s, nil
}

// patternFile runs the pattern layer over one file: line by line, or for a
// JSON file over each decoded string and key.
func (s *scanner) patternFile(name string, data []byte) {
	data, ok := s.text(name, data)
	if ok && strings.HasSuffix(name, ".json") {
		leaves, err := walkJSON(data)
		if err == nil {
			s.patternJSON(name, data, leaves, nil)
			return
		}
		s.problem(name, "not one JSON value (%v): scanned as text", err)
	}
	s.patternLines(name, data, false)
}

// textMode says how the pattern layer reads a text: a template's variables
// ("{{") are not secrets, and a parser's YANG schema has key statements
// that are not secret lines.
type textMode int

const (
	modePlain textMode = iota
	modeTemplate
	modeYANG
)

// leafCtx is how a value of an exported or printed JSON document is
// scoped and read.
type leafCtx struct {
	// scoped is true when scopes and parserDir replace the file's own.
	scoped    bool
	scopes    []string
	parserDir string
	mode      textMode
	// versions are where an outgoing file holds a software version
	// (Outgoing.VersionFields).
	versions []VersionField
}

// patternJSON runs the pattern layer over the strings and keys of a JSON
// file. ctxOf, when set, gives a leaf's acceptance scope and text mode (an
// exported or printed document).
func (s *scanner) patternJSON(name string, data []byte, leaves []jsonLeaf, ctxOf func(jsonLeaf) leafCtx) {
	pos := newPositions(data)
	for _, l := range leaves {
		if l.number {
			continue
		}
		line, col := pos.at(l.offset)
		var c leafCtx
		if ctxOf != nil {
			c = ctxOf(l)
		}
		hits := textHits(l.value, c.mode)
		if !l.isKey && isResultPath(l) {
			// A source map's result path escapes the dots of a key
			// (by_ip.10\.0\.3\.77), so an address in it reads as no
			// address: each key, unescaped, is scanned too.
			for _, seg := range resultpath.Split(l.value) {
				hits = append(hits, textHits(seg.Key, c.mode)...)
			}
		}
		for _, h := range hits {
			if c.mode != modeYANG && jsonVersionHit(c.versions, l, h) {
				continue
			}
			f := Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value}
			if c.scoped {
				f.scopes, f.parserDir = c.scopes, c.parserDir
			}
			s.add(f)
		}
	}
}

// isResultPath reports whether l is a source map's result path: the value
// of a "result_path" or "ResultPath" key (gottp.MatchMapping.ResultPath).
func isResultPath(l jsonLeaf) bool {
	if len(l.keys) == 0 {
		return false
	}
	k := l.keys[len(l.keys)-1]
	return k == "result_path" || k == "ResultPath"
}

// libraryYANGDir is the parser library's folder of standard YANG modules
// (library.YANGDir), at the top of a library.
const libraryYANGDir = "yang"

// modeOf returns how the pattern layer reads a file: a parser's own
// template.ttp and schema.yang, at their exact paths, are read as such,
// and so is a standard module in the library's yang/ folder
// ("yang/<module>@<revision>.yang"), which is YANG like a schema.yang.
func (s *scanner) modeOf(name string) textMode {
	if path.Dir(name) == libraryYANGDir && strings.HasSuffix(name, ".yang") {
		return modeYANG
	}
	if !s.parserDirs[path.Dir(name)] {
		return modePlain
	}
	switch path.Base(name) {
	case parser.TemplateFile:
		return modeTemplate
	case parser.SchemaFile:
		return modeYANG
	}
	return modePlain
}

// patternPath runs the pattern layer over the segments of a file's path:
// the file's name and each folder's, once per folder. A finding is against
// the path (the file's, or the folder's), with line and column 0.
func (s *scanner) patternPath(file string) {
	if s.pathsSeen == nil {
		s.pathsSeen = map[string]bool{}
	}
	parts := strings.Split(file, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		if s.pathsSeen[p] {
			continue
		}
		s.pathsSeen[p] = true
		seg := parts[i]
		name := seg
		if p == file {
			name = strings.TrimSuffix(seg, path.Ext(seg))
		}
		// The dashed forms, but no address in a name made from a
		// software version (#862): a parser's version folder (its
		// manifest's software_version), a library's version list file,
		// <platform>/versions/<v>.yaml, and the names an outgoing file's
		// producer declares (Outgoing.VersionNames: a schema bundle's
		// versions/<v>.json and templates/<platform>/<v>/). A four-part
		// version such as 9.12.4.37 would otherwise flag the name
		// 9-12-4-37. Only a name that is its own version's cleaned form,
		// with that version one token (versionNamed). The version's own
		// fields in the contents skip the address rules too
		// (versionfields.go).
		dashed := dashedHits(name, s.versionNamed(p, file, name))
		var v6 []hit
		for _, h := range dashed {
			if h.kind == KindIPv6 {
				v6 = append(v6, h)
			}
		}
		var hits []hit
		for _, h := range lineHits(seg, false) {
			// A MAC or IPv4 address inside a dashed IPv6 address is part
			// of it.
			if (h.kind == KindMAC || h.kind == KindIPv4) && within(h.col, len(h.value), v6) {
				continue
			}
			hits = append(hits, h)
		}
		for _, m := range hostnameRe.FindAllString(name, -1) {
			if !documentationDomain(m) {
				hits = append(hits, hit{value: m, kind: KindHostname})
			}
		}
		hits = append(hits, dashed...)
		for _, h := range hits {
			s.add(Finding{File: p, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value, inPath: true})
		}
	}
}

// versionFolder reports whether p is the folder right above a parser
// folder (its software version folder in a library).
func (s *scanner) versionFolder(p string) bool {
	if s.versionFolders == nil {
		s.versionFolders = map[string]bool{}
		for d := range s.parserDirs {
			if v := path.Dir(d); v != "." {
				s.versionFolders[v] = true
			}
		}
	}
	return s.versionFolders[p]
}

// Names in a library's own layout (ADR 0005; library.VersionsDir,
// library.PlatformFile): a platform folder at the top of the library holds
// platform.yaml and a versions folder of version lists.
const (
	libraryVersionsDir  = "versions"
	libraryPlatformFile = "platform.yaml"
)

// versionList reports whether the file p is a version list of a library's
// platform, <platform>/versions/<v>.yaml right in the versions folder of a
// platform folder (not a dot folder) at the top of the scanned file
// system, holding platform.yaml. Its name is the cleaned form of its
// software_version.
func (s *scanner) versionList(p string) bool {
	parts := strings.Split(p, "/")
	if len(parts) != 3 || parts[1] != libraryVersionsDir || path.Ext(parts[2]) != ".yaml" || parts[2] == ".yaml" {
		return false
	}
	return s.platformFolder(parts[0])
}

// hostnameRe is a dotted name in a file or folder name: two labels or more,
// the last starting with a letter ("rtr1.corp-internal.zz").
var hostnameRe = regexp.MustCompile(`[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*\.[A-Za-z][A-Za-z0-9-]*[A-Za-z0-9]`)

// text returns a file's text for the pattern layer: the file as it is when
// it is UTF-8, decoded when it starts with a UTF-16 byte order mark. A file
// that is neither, or holds a NUL byte, is a problem (the guard can't read
// it as text, so it can't vouch for it); its bytes are still scanned, and ok
// is false.
func (s *scanner) text(name string, data []byte) ([]byte, bool) {
	text, problem := decodeText(data)
	if problem != "" {
		s.problem(name, "%s", problem)
		return text, false
	}
	return text, true
}

// decodeText returns a file's text as the scanner's text reads it, and
// the problem when it can't be read as text (the bytes are returned then).
func decodeText(data []byte) ([]byte, string) {
	if len(data) >= 2 && (data[0] == 0xff && data[1] == 0xfe || data[0] == 0xfe && data[1] == 0xff) {
		if len(data)%2 == 0 {
			order := binary.ByteOrder(binary.LittleEndian)
			if data[0] == 0xfe {
				order = binary.BigEndian
			}
			u := make([]uint16, 0, len(data)/2-1)
			for i := 2; i < len(data); i += 2 {
				u = append(u, order.Uint16(data[i:]))
			}
			text := []byte(string(utf16.Decode(u)))
			if !bytes.ContainsRune(text, 0) {
				return text, ""
			}
		}
		return data, "starts with a UTF-16 byte order mark but isn't UTF-16 text without NUL, so the guard can't read it"
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return data, "is not UTF-8 text (or holds a NUL byte), so the guard can't read it; save it as UTF-8 text"
	}
	return data, ""
}

// promptFindings flags the device name of each command-line prompt
// (PromptHosts) in a sample's text or version evidence as a host name, as
// ScanValues and the anonymizer take it: the name, or, when only its label
// prefixes are taken, the first of them.
func (s *scanner) promptFindings(name string, data []byte) {
	text, _ := decodeText(data)
	for i, line := range strings.Split(string(text), "\n") {
		for _, p := range linePrompts(strings.TrimSuffix(line, "\r")) {
			s.add(Finding{File: name, Line: i + 1, Column: p.col + 1, Kind: KindHostname, Layer: LayerPattern, value: p.names[0]})
		}
	}
}

// labelFindings flags the value after a label naming a sensitive variable
// (lineLabels: "edge-1" of "System Name: edge-1") in a sample's text or
// version evidence, with the name's kind, as ScanValues and the
// anonymizer take it. The findings are added after the field layer runs
// (flushLabels).
func (s *scanner) labelFindings(name string, data []byte) {
	text, _ := decodeText(data)
	for i, line := range strings.Split(string(text), "\n") {
		for _, h := range labelHits(strings.TrimSuffix(line, "\r")) {
			s.labels = append(s.labels, Finding{File: name, Line: i + 1, Column: h.col + 1, Kind: h.kind, Layer: LayerPattern, value: h.value})
		}
	}
}

// patternGuardFile runs the pattern layer over a guard.yaml: every scalar
// but the accepted values themselves (reasons and names are free text). A
// guard.yaml that doesn't read as YAML is scanned whole, as text.
func (s *scanner) patternGuardFile(name string, data []byte) {
	data, _ = s.text(name, data)
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		s.patternLines(name, data, true)
		return
	}
	var walk func(n *yaml.Node, skip bool)
	walk = func(n *yaml.Node, skip bool) {
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, false)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				walk(n.Content[i], false)
				walk(n.Content[i+1], n.Content[i].Value == "value")
			}
		case yaml.ScalarNode:
			if skip {
				return
			}
			for j, text := range strings.Split(n.Value, "\n") {
				for _, h := range lineHits(strings.TrimSuffix(text, "\r"), false) {
					line, col := n.Line, n.Column
					// A plain one-line scalar is where it is written: the
					// column is exact. Otherwise it is the scalar's start.
					if n.Style == 0 && j == 0 && !strings.Contains(n.Value, "\n") {
						col += h.col
					}
					s.add(Finding{File: name, Line: line, Column: col, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value, unacceptable: true})
				}
			}
		case yaml.AliasNode:
			if n.Alias != nil {
				walk(n.Alias, skip)
			}
		}
	}
	walk(&doc, false)
}

// patternLines runs the pattern layer over text line by line.
func (s *scanner) patternLines(name string, data []byte, unacceptable bool) {
	mode := s.modeOf(name)
	if unacceptable {
		mode = modePlain
	}
	var versions []versionSpan
	if !unacceptable && mode == modePlain {
		if keys := s.libraryVersionKeys(name); keys != nil {
			versions = yamlVersionSpans(data, keys)
		}
	}
	for i, hs := range modeLineHits(string(data), mode) {
		for _, h := range hs {
			if versionHit(versions, i, h) {
				continue
			}
			s.add(Finding{File: name, Line: i + 1, Column: h.col + 1, Kind: h.kind, Layer: LayerPattern, Rule: h.rule, value: h.value, unacceptable: unacceptable})
		}
	}
}

// lineHits finds the pattern layer's values in one line. With templateVars,
// a secret holding "{{" is a template variable and is skipped.
//
// A bare MAC (12 hex digits) inside a secret's value is the secret, not a
// MAC: a Cisco type 7 password is often 12 hex digits (password 7
// 0822455D0A16).
func lineHits(line string, templateVars bool) []hit {
	pat, sec := patternHits(line), secretHits(line, templateVars)
	if len(sec) == 0 {
		return pat
	}
	out := pat[:0:0]
	for _, h := range pat {
		if h.kind == KindMAC && allHex(h.value) && within(h.col, len(h.value), sec) {
			continue
		}
		out = append(out, h)
	}
	return append(out, sec...)
}

// textHits runs the pattern layer over a (multi-line) text in a mode.
func textHits(text string, mode textMode) []hit {
	var out []hit
	for _, hs := range modeLineHits(text, mode) {
		out = append(out, hs...)
	}
	return out
}

// modeLineHits runs the pattern layer over a text in a mode, giving each
// line's hits: a YANG schema is read by its statements (yangHits), other
// texts line by line.
func modeLineHits(text string, mode textMode) [][]hit {
	if mode == modeYANG {
		return yangHits(text)
	}
	lines := strings.Split(text, "\n")
	out := make([][]hit, len(lines))
	for i, line := range lines {
		out[i] = lineHits(strings.TrimSuffix(line, "\r"), mode == modeTemplate)
	}
	return out
}

// fieldParser runs the field layer over the selected samples and approved
// outputs of the parser in dir. A multi-input parser's sample set is
// parsed whole when any of its captures is selected, and a finding is
// reported in a selected capture only.
func (s *scanner) fieldParser(dir string, files []string) {
	p, err := parser.Load(s.fsys, dir)
	if p != nil {
		p.Limits = s.limits
	}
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
	all := true
	for i := range p.Samples {
		for _, f := range append(p.Samples[i].Files(), p.Samples[i].ExpectedPath) {
			if f == "" {
				continue
			}
			if files == nil {
				want[f] = true
			}
			all = all && want[f]
		}
	}
	if all {
		// Every sample and approved output is read: their values are the
		// parser's sample values (sampleValues).
		before := len(s.findings)
		defer func() { s.recordSampleValues(dir, s.findings[before:]) }()
	}
	tags := p.Manifest.Sensitive
	dyn := dynamicKeysOf(string(p.Template))
	for i := range p.Samples {
		smp := &p.Samples[i]
		// A multi-input parser's sample is a set of captures, parsed
		// together (each capture under its input's name), as the check
		// parses it: a finding is in its capture's file, at its line.
		fileOf := map[string]string{"": smp.Path}
		selected := false
		for _, in := range smp.Inputs {
			fileOf[in.Input] = in.Path
		}
		for _, f := range smp.Files() {
			selected = selected || want[f]
		}
		if selected {
			caps, err := sampleCaptures(p, smp)
			if err != nil {
				// The engine's error isn't quoted: it can quote the
				// sample (a macro's fail message, for one).
				for _, f := range smp.Files() {
					if !want[f] {
						continue
					}
					if smp.Inputs != nil {
						s.problem(f, "the template couldn't read sample set %s, so the guard can't check its captures by variable", smp.Path)
					} else {
						s.problem(f, "the template couldn't read %s, so the guard can't check it by variable", f)
					}
				}
			} else {
				for _, c := range caps {
					file := fileOf[c.Input]
					if !want[file] {
						continue
					}
					if k, ok := tagKind(c.Variable, tags); ok && k == parser.SensitiveNone {
						if s.untagged == nil {
							s.untagged = map[labelSpan]bool{}
						}
						s.untagged[labelSpan{file, c.Line, c.Column, c.Value}] = true
					}
					s.fieldValue(Finding{File: file, Line: c.Line, Column: c.Column, Layer: LayerField, Variable: c.Variable, value: c.Value}, c.Variable, c.Name, tags)
				}
			}
		}
		if smp.ExpectedPath != "" && want[smp.ExpectedPath] {
			leaves, err := walkJSON(smp.Expected)
			if err != nil {
				continue // the pattern layer reported it
			}
			s.fieldJSON(smp.ExpectedPath, smp.Expected, leaves, 0, tags, dyn, nil)
		}
	}
}

// flushLabels adds the findings of values after labels (labelFindings)
// held back until the field layer ran: but one the parser's template
// captures where it stands under a variable the manifest tags none (the
// person said that value isn't sensitive).
func (s *scanner) flushLabels() {
	for _, f := range s.labels {
		if !s.untagged[labelSpan{f.File, f.Line, f.Column, f.value}] {
			s.add(f)
		}
	}
	s.labels = nil
}

// labelSpan is where a value stands in a file.
type labelSpan struct {
	file      string
	line, col int
	value     string
}

// sampleValue is a value the field layer flags in a parser's samples or
// approved outputs, with its kind and variable.
type sampleValue struct {
	FoundValue
	variable string
}

// recordSampleValues keeps, as the parser in dir's sample values, the
// values of the field layer's findings that are looked for in its other
// files (copySought), each once.
func (s *scanner) recordSampleValues(dir string, found []Finding) {
	if s.sampleVals == nil {
		s.sampleVals = map[string][]sampleValue{}
	}
	out := []sampleValue{}
	at := map[string]int{}
	for _, f := range found {
		if f.Layer != LayerField {
			continue
		}
		v := FoundValue{Kind: f.Kind, Value: f.value}
		if !copySought(v) {
			continue
		}
		if i, ok := at[v.Value]; ok {
			if kindRank[v.Kind] < kindRank[out[i].Kind] {
				out[i] = sampleValue{v, f.Variable}
			}
			continue
		}
		at[v.Value] = len(out)
		out = append(out, sampleValue{v, f.Variable})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	s.sampleVals[dir] = out
}

// sampleValues returns the values the field layer flags in all the
// samples and approved outputs of the parser in dir that are looked for in
// its other files (copySought). A parser that doesn't load, or a sample
// the template can't read, gives what can be read: the field layer
// reports that as a problem where the samples are scanned.
func (s *scanner) sampleValues(dir string) []sampleValue {
	if v, ok := s.sampleVals[dir]; ok {
		return v
	}
	sub := &scanner{fsys: s.fsys, res: &Result{Problems: []parser.Problem{}}, parserDirs: s.parserDirs, limits: s.limits}
	sub.fieldParser(dir, nil)
	if _, ok := sub.sampleVals[dir]; !ok {
		sub.recordSampleValues(dir, sub.findings)
	}
	if s.sampleVals == nil {
		s.sampleVals = map[string][]sampleValue{}
	}
	s.sampleVals[dir] = sub.sampleVals[dir]
	return s.sampleVals[dir]
}

// copySought reports whether a value the field layer flags in a sample is
// looked for in the parser's other files: one the anonymizer's final check
// counts (FinalValue: a host name, domain, email, secret, serial, AS number
// of four digits or more, or a host-shaped value of any kind), or an
// address or MAC, of four characters or more and not all digits (byValue).
// An ordinary word of a description or username, a short or all-digit
// value, and a device's default name ("Router", "Switch": genericPrompts,
// genericLabels, which the prompt rule doesn't take either) stand for too
// much else.
func copySought(v FoundValue) bool {
	if l := strings.ToLower(strings.TrimSpace(v.Value)); genericPrompts[l] || genericLabels[l] {
		return false
	}
	switch v.Kind {
	case KindIPv4, KindIPv6, KindMAC:
		return byValue(v.Value)
	case KindASN:
		return FinalValue(v)
	}
	return FinalValue(v) && byValue(v.Value)
}

// copyFindings flags, in a file of the parser in dir other than its
// samples and approved outputs (its template, schema, manifest, notes,
// version evidence, or an outgoing file made from them), each copy of a
// value its samples hold (sampleValues), as a field layer finding: a
// value a person typed into the template's literal text leaves with it.
// A JSON file is searched string by string; ctx, when set, scopes the
// findings (an outgoing file). The file is read once for all the values
// (copyText).
func (s *scanner) copyFindings(name string, data []byte, dir string, ctx *leafCtx) {
	values := s.sampleValues(dir)
	if len(values) == 0 {
		return
	}
	text, _ := decodeText(data)
	add := func(f Finding) {
		if ctx != nil {
			f.scopes, f.parserDir = ctx.scopes, ctx.parserDir
		}
		s.add(f)
	}
	if strings.HasSuffix(name, ".json") {
		if leaves, err := walkJSON(text); err == nil {
			var strs []jsonLeaf
			for _, l := range leaves {
				if !l.number {
					strs = append(strs, l)
				}
			}
			pos := newPositions(text)
			copiesInLeaves(strs, values, func(l jsonLeaf, v sampleValue, copy string, span [2]int) {
				line, col := pos.at(l.offset)
				add(Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Kind: v.Kind, Layer: LayerField, Variable: v.variable, value: v.Value, copy: copy, copySpan: span})
			})
			return
		}
	}
	pos := newPositions(text)
	ct := newCopyText(string(text))
	for _, v := range values {
		for _, sp := range ct.copySpansIn(v.FoundValue, nil) {
			line, col := pos.at(sp[0])
			add(Finding{File: name, Line: line, Column: col, Kind: v.Kind, Layer: LayerField, Variable: v.variable, value: v.Value, copy: string(text[sp[0]:sp[1]]), copySpan: sp})
		}
	}
}

// copiesInLeaves calls found for each copy of each of values in the JSON
// strings leaves, in leaf order and, within a leaf, in values' order: the
// strings are joined and read once (copyText), each match judged within
// its own string. span is where the copy stands in the joined strings.
func copiesInLeaves(leaves []jsonLeaf, values []sampleValue, found func(l jsonLeaf, v sampleValue, copy string, span [2]int)) {
	if len(leaves) == 0 || len(values) == 0 {
		return
	}
	strs := make([]string, len(leaves))
	for i, l := range leaves {
		strs[i] = l.value
	}
	joined, starts := joinedLeaves(strs)
	leafAt := func(at int) int {
		i, ok := slices.BinarySearch(starts, at)
		if !ok {
			i--
		}
		return i
	}
	within := func(at int) (string, int) {
		i := leafAt(at)
		return strs[i], starts[i]
	}
	type copyAt struct {
		leaf, value int
		span        [2]int
		copy        string
	}
	var all []copyAt
	ct := newCopyText(joined)
	for vi, v := range values {
		for _, sp := range ct.copySpansIn(v.FoundValue, within) {
			all = append(all, copyAt{leafAt(sp[0]), vi, sp, joined[sp[0]:sp[1]]})
		}
	}
	slices.SortStableFunc(all, func(a, b copyAt) int { return a.leaf - b.leaf })
	for _, c := range all {
		found(leaves[c.leaf], values[c.value], c.copy, c.span)
	}
}

// otherParserFile reports whether f, a file of the parser in dir, is one
// copyFindings searches: not a sample, an approved output or a guard.yaml.
func otherParserFile(dir, f string) bool {
	rel := relTo(dir, f)
	return !strings.HasPrefix(rel, parser.SamplesDir+"/") && !strings.HasPrefix(rel, parser.ExpectedDir+"/") && path.Base(f) != FileName
}

// fieldJSON runs the field layer over a JSON document's values: a value is
// a sensitive variable's when its object keys, from skip on, joined by "."
// name one. With dyn (the template has dynamic group paths), a key that holds
// a captured value is checked as its variable's value, or flagged as a
// secret, the strictest kind, when the variable can't be told; such keys
// read as "{{ variable }}" in variable paths.
func (s *scanner) fieldJSON(name string, data []byte, leaves []jsonLeaf, skip int, tags map[string]string, dyn *dynamicKeys, ctxOf func(jsonLeaf) leafCtx) {
	pos := newPositions(data)
	for _, l := range leaves {
		if len(l.keys) <= skip {
			continue
		}
		keys := l.keys[skip:]
		line, col := pos.at(l.offset)
		f := Finding{File: name, Line: line, Column: col, Pointer: l.pointer, Layer: LayerField, value: l.value}
		if ctxOf != nil {
			c := ctxOf(l)
			f.scopes, f.parserDir = c.scopes, c.parserDir
		}
		if l.isKey {
			dynamic, v := dyn.variable(keys)
			if !dynamic || strings.TrimSpace(l.value) == "" {
				continue
			}
			parent := dyn.path(keys[:len(keys)-1])
			if v == "" {
				f.Variable = strings.Join(append(parent, "{{ ? }}"), ".")
				f.Kind = KindSecret
				s.add(f)
				continue
			}
			f.Variable = strings.Join(append(parent, v), ".")
			s.fieldValue(f, f.Variable, v, tags)
			continue
		}
		path := keys
		if dyn != nil {
			path = dyn.path(keys)
		}
		f.Variable = strings.Join(path, ".")
		s.fieldValue(f, f.Variable, keys[len(keys)-1], tags)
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
		for _, re := range []*regexp.Regexp{macColonRe, macDashRe, macDottedRe, macHuaweiRe} {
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
	f.Preview = PreviewKind(f.Kind, f.value)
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
	// others holds, per finding of uniq, the same finding made from
	// another parser folder: an outgoing file made from several parsers'
	// identical files (CheckFiles) is scanned once per parser, and the
	// finding is accepted only when it is accepted for each.
	others := map[int][]Finding{}
	for _, f := range s.findings {
		// A copy of a sample's value (copyFindings) is keyed by the copy as
		// written there, as the pattern layer's finding of the same text
		// is: another spelling of an address ("fd12:0:0:0:0:0:0:5" of
		// fd12::5) is one finding.
		v := f.value
		if f.copy != "" {
			v = f.copy
		}
		k := key{f.File, f.Pointer, f.Kind, v, f.Line, f.Column}
		if i, ok := seen[k]; ok {
			if f.scopes != nil && f.parserDir != uniq[i].parserDir {
				// The field layer says more (the variable).
				if f.Layer == LayerField && uniq[i].Layer != LayerField {
					uniq[i], f = f, uniq[i]
				}
				others[i] = append(others[i], f)
				continue
			}
			// The field layer says more (the variable).
			if f.Layer == LayerField && uniq[i].Layer != LayerField {
				uniq[i] = f
			}
			continue
		}
		seen[k] = len(uniq)
		uniq = append(uniq, f)
	}
	// A pointer names object keys, which may be values (an address as a
	// key, a dynamic group path): a part holding a value flagged in the
	// same file is masked.
	flagged := map[string][]string{}
	for _, f := range uniq {
		flagged[f.File] = append(flagged[f.File], f.value, f.copy)
	}
	for i := range uniq {
		uniq[i].Pointer = maskPointer(uniq[i].Pointer, flagged[uniq[i].File])
	}
	for i, f := range uniq {
		ok := s.accepted(&f)
		for _, o := range others[i] {
			ok = ok && s.accepted(&o)
		}
		if ok {
			s.res.Accepted++
			continue
		}
		s.res.Findings = append(s.res.Findings, f)
	}
	// A value in a file or folder name is masked wherever a path shows it:
	// in every finding's file and every problem.
	var inPath []Finding
	for _, f := range uniq {
		if f.inPath {
			inPath = append(inPath, f)
		}
	}
	sort.SliceStable(inPath, func(i, j int) bool { return len(inPath[i].value) > len(inPath[j].value) })
	maskPaths := func(text string) string {
		for _, f := range inPath {
			text = strings.ReplaceAll(text, f.value, f.Preview)
		}
		return text
	}
	if len(inPath) > 0 {
		for i := range s.res.Findings {
			s.res.Findings[i].File = maskPaths(s.res.Findings[i].File)
		}
		for i := range s.res.Problems {
			s.res.Problems[i].Path = maskPaths(s.res.Problems[i].Path)
			s.res.Problems[i].Message = maskPaths(s.res.Problems[i].Message)
		}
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

// maskPointer masks each part of a JSON Pointer that is one of values, or
// holds one of three bytes or more.
func maskPointer(ptr string, values []string) string {
	if ptr == "" {
		return ptr
	}
	parts := strings.Split(ptr, "/")
	for i, p := range parts[1:] {
		seg := strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
		for _, v := range values {
			if v != "" && (seg == v || len(v) >= 3 && strings.Contains(seg, v)) {
				parts[i+1] = strings.ReplaceAll(strings.ReplaceAll(Preview(seg), "~", "~0"), "/", "~1")
				break
			}
		}
	}
	return strings.Join(parts, "/")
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
