package guard

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/internal/strictyaml"
	"github.com/roc-ops/gottp/parser"
)

// FileName is the name of the accepted-findings file, at the library root
// (for the whole library) or in a parser folder (for that parser).
const FileName = parser.GuardFile

// FormatVersion is the guard.yaml format this gottp reads and writes.
const FormatVersion = 1

// Scopes an accepted finding may have besides a file.
const (
	// ScopeLibrary: anywhere in the library. Only in the library root's
	// guard.yaml.
	ScopeLibrary = "library"
	// ScopeParser: anywhere in the parser folder. Only in a parser's
	// guard.yaml.
	ScopeParser = "parser"
)

// GuardFile is a guard.yaml file: the findings a person accepted.
type GuardFile struct {
	FormatVersion int `yaml:"format_version"`
	// Accepted is sorted by scope, kind, then value.
	Accepted []Acceptance `yaml:"accepted"`
}

// Acceptance is one accepted finding. The value is stored as it is: a
// person accepting it has declared it safe to publish, and the guard
// compares values exactly.
type Acceptance struct {
	// Value is the literal value the finding flagged.
	Value string `yaml:"value"`
	// Kind is the finding's kind, or "anonymized" for a fake value the
	// anonymizer produced (it accepts the value whatever its kind).
	Kind string `yaml:"kind"`
	// Scope is "library" (library root only), "parser" (parser folder
	// only), or one file: its path relative to the folder holding this
	// guard.yaml.
	Scope string `yaml:"scope"`
	// Reason says why the value is safe to publish.
	Reason string `yaml:"reason"`
	// AcceptedBy is who accepted it: a person, never an LLM.
	AcceptedBy string `yaml:"accepted_by"`
	// AcceptedAt is when, as an RFC 3339 timestamp.
	AcceptedAt string `yaml:"accepted_at"`
}

var (
	timestampRe = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	// fileScopeRe: a relative slash path with no empty, "." or ".." part,
	// no backslash, not starting with whitespace. The JSON Schema has the
	// same pattern.
	fileScopeRe = regexp.MustCompile(`^(?:[^/\\.\s][^/\\]*|\.[^/\\.][^/\\]*|\.\.[^/\\]+)(?:/(?:[^/\\.][^/\\]*|\.[^/\\.][^/\\]*|\.\.[^/\\]+))*$`)
	nonBlankRe  = regexp.MustCompile(`\S`)
)

//go:embed schemas/guard.schema.json
var guardSchema []byte

// Schema returns the published JSON Schema of guard.yaml. It describes the
// rules ParseFile enforces; the engine never evaluates it at run time.
func Schema() []byte { return append([]byte(nil), guardSchema...) }

// ParseFile strictly decodes guard.yaml: unknown fields, wrong YAML types,
// missing fields, a kind or scope outside its set, and a repeated
// (scope, kind, value) are errors.
func ParseFile(data []byte) (*GuardFile, error) {
	var f GuardFile
	if err := strictyaml.Decode(data, &f); err != nil {
		return nil, err
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func (f *GuardFile) validate() error {
	if f.FormatVersion != FormatVersion {
		return fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d)", f.FormatVersion, FormatVersion)
	}
	seen := map[[3]string]bool{}
	for i, a := range f.Accepted {
		if err := a.validate(); err != nil {
			return fmt.Errorf("accepted[%d]: %w", i, err)
		}
		k := [3]string{a.Scope, a.Kind, a.Value}
		if seen[k] {
			return fmt.Errorf("accepted[%d]: value already accepted as %s in scope %s", i, a.Kind, a.Scope)
		}
		seen[k] = true
	}
	return nil
}

func (a Acceptance) validate() error {
	if a.Value == "" {
		return errors.New("value is missing")
	}
	if !oneOf(a.Kind, AcceptKinds()) {
		return fmt.Errorf("kind %q is not one of %s", a.Kind, strings.Join(AcceptKinds(), ", "))
	}
	if a.Scope == "" {
		return errors.New("scope is missing")
	}
	if a.Scope != ScopeLibrary && a.Scope != ScopeParser && !validFileScope(a.Scope) {
		return fmt.Errorf("scope %q is not library, parser, or a relative file path", a.Scope)
	}
	if !nonBlankRe.MatchString(a.Reason) {
		return errors.New("reason is missing")
	}
	if !nonBlankRe.MatchString(a.AcceptedBy) {
		return errors.New("accepted_by is missing")
	}
	if !timestampRe.MatchString(a.AcceptedAt) {
		return fmt.Errorf("accepted_at %q is not an RFC 3339 timestamp", a.AcceptedAt)
	}
	if _, err := time.Parse(time.RFC3339Nano, a.AcceptedAt); err != nil {
		return fmt.Errorf("accepted_at %q is not an RFC 3339 timestamp", a.AcceptedAt)
	}
	return nil
}

func validFileScope(s string) bool { return fileScopeRe.MatchString(s) }

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// Encode writes f deterministically: entries sorted by scope, kind, then
// value; fixed indentation. The same entries always give the same bytes.
func (f *GuardFile) Encode() ([]byte, error) {
	out := GuardFile{FormatVersion: f.FormatVersion, Accepted: append([]Acceptance(nil), f.Accepted...)}
	sort.SliceStable(out.Accepted, func(i, j int) bool {
		a, b := out.Accepted[i], out.Accepted[j]
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Value < b.Value
	})
	if err := out.validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&out); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if _, err := ParseFile(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("%s does not read back: %w", FileName, err)
	}
	return buf.Bytes(), nil
}

// AcceptRequest is one finding a person accepts.
type AcceptRequest struct {
	// File is the file the finding is in, relative to the root of the
	// fs.FS (library-relative in a library).
	File string
	// Value, Kind and Reason as in Acceptance.
	Value  string
	Kind   string
	Reason string
	// By is who accepts it; At when (RFC 3339).
	By string
	At string
	// Scope is how widely the acceptance applies: ScopeFile (the default
	// when empty) for File alone, ScopeParser for File's whole parser
	// (both recorded in the parser's guard.yaml), or ScopeLibrary for the
	// whole library (recorded in the library root's guard.yaml).
	Scope string
}

// ScopeFile asks Accept for an acceptance of one file. It is never written
// to guard.yaml: the file's own path is.
const ScopeFile = "file"

// Accept records a person's acceptance of a finding: it returns the new
// guard.yaml that holds it, for the caller to write. It reads the existing
// guard.yaml, if any, and never writes. The guard.yaml is the nearest one
// for File: its parser folder's (a folder holding manifest.yaml at or above
// File), else the library root's. It is an error when the same value, kind
// and scope is already accepted, or File doesn't exist.
func Accept(fsys fs.FS, req AcceptRequest) (parser.File, error) {
	file := path.Clean(req.File)
	if !fs.ValidPath(file) || file == "." {
		return parser.File{}, fmt.Errorf("%q is not a file path relative to the library root", req.File)
	}
	if fi, err := fs.Stat(fsys, file); err != nil {
		return parser.File{}, fmt.Errorf("%s: %w", file, err)
	} else if fi.IsDir() {
		return parser.File{}, fmt.Errorf("%s is a folder: name the file the finding is in", file)
	}
	dir, inParser := parserDirOf(fsys, file)
	a := Acceptance{Value: req.Value, Kind: req.Kind, Reason: req.Reason, AcceptedBy: req.By, AcceptedAt: req.At}
	switch req.Scope {
	case "", ScopeFile:
		a.Scope = relTo(dir, file)
	case ScopeParser:
		if !inParser {
			return parser.File{}, fmt.Errorf("%s is not in a parser folder, so it has no parser scope", file)
		}
		a.Scope = ScopeParser
	case ScopeLibrary:
		if inParser && dir == "." {
			return parser.File{}, fmt.Errorf("%s is in a standalone parser, not a library", file)
		}
		dir, a.Scope = ".", ScopeLibrary
	default:
		return parser.File{}, fmt.Errorf("scope %q is not one of file, parser, library", req.Scope)
	}
	if path.Base(file) == FileName {
		return parser.File{}, fmt.Errorf("%s is the accepted-findings file: no acceptance covers a finding in it; reword or remove the flagged text instead", file)
	}
	if err := a.validate(); err != nil {
		return parser.File{}, err
	}
	gpath := path.Join(dir, FileName)
	gf := &GuardFile{FormatVersion: FormatVersion}
	if data, err := fs.ReadFile(fsys, gpath); err == nil {
		if gf, err = ParseFile(data); err != nil {
			return parser.File{}, fmt.Errorf("%s: %w", gpath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return parser.File{}, fmt.Errorf("%s: %w", gpath, err)
	}
	for _, x := range gf.Accepted {
		if x.Scope == a.Scope && x.Kind == a.Kind && x.Value == a.Value {
			return parser.File{}, fmt.Errorf("%s already accepts this %s value in scope %s", gpath, a.Kind, a.Scope)
		}
	}
	gf.Accepted = append(gf.Accepted, a)
	data, err := gf.Encode()
	if err != nil {
		return parser.File{}, err
	}
	return parser.File{Path: gpath, Data: data}, nil
}

// parserDirOf returns the parser folder holding file (the nearest folder at
// or above it holding manifest.yaml), or the root "." when there is none.
func parserDirOf(fsys fs.FS, file string) (string, bool) {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if fi, err := fs.Stat(fsys, path.Join(dir, parser.ManifestFile)); err == nil && fi.Mode().IsRegular() {
			return dir, true
		}
		if dir == "." {
			return ".", false
		}
	}
}

func relTo(dir, file string) string {
	if dir == "." {
		return file
	}
	return strings.TrimPrefix(file, dir+"/")
}
