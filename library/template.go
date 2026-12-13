package library

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// KindApproveTemplate is the kind of an ApproveTemplateResult.
const KindApproveTemplate = "approve-template"

// TemplateRef names one numbered template of a command (ADR 0005):
// platform + command + template number, how a save or an approval
// addresses what every software version that points at it shares.
type TemplateRef struct {
	// Platform is the platform folder and CommandStem the command
	// folder (a multi-input parser's cleaned name).
	Platform    string
	CommandStem string
	// Number is the template's number, 1 or more.
	Number int
}

// ParseTemplateRef parses "<platform>/commands/<command_stem>/templates/<n>"
// (with or without ".ttp").
func ParseTemplateRef(s string) (TemplateRef, error) {
	parts := strings.Split(strings.TrimSuffix(s, ".ttp"), "/")
	bad := func(why string) (TemplateRef, error) {
		return TemplateRef{}, fmt.Errorf("%q is not a template: want <platform>/%s/<command_stem>/%s/<n>%s", s, CommandsDir, TemplatesDir, why)
	}
	if len(parts) != 5 || parts[1] != CommandsDir || parts[3] != TemplatesDir {
		return bad("")
	}
	for _, p := range []string{parts[0], parts[2]} {
		if p == "" || parser.CleanName(p) != p {
			return bad(fmt.Sprintf(" (%q is not a cleaned folder name)", p))
		}
	}
	n, err := strconv.Atoi(parts[4])
	if err != nil || n < 1 || strconv.Itoa(n) != parts[4] {
		return bad(fmt.Sprintf(" (%q is not a template number)", parts[4]))
	}
	return TemplateRef{Platform: parts[0], CommandStem: parts[2], Number: n}, nil
}

// IsTemplateRef reports whether s has the form of a TemplateRef rather
// than a parser id: its second part is the commands folder.
func IsTemplateRef(s string) bool {
	parts := strings.Split(s, "/")
	return len(parts) > 1 && parts[1] == CommandsDir
}

func (r TemplateRef) String() string {
	return fmt.Sprintf("%s/%s/%s/%s/%d", r.Platform, CommandsDir, r.CommandStem, TemplatesDir, r.Number)
}

// Path is the template's file, library-relative.
func (r TemplateRef) Path() string { return r.String() + ".ttp" }

// Users returns the parsers (ids, "<platform>/<software_version>/
// <command_stem>") whose version list names the template, sorted by
// software version in natural order.
func (l *Library) Users(r TemplateRef) []string {
	var out []string
	if l == nil || l.asm == nil {
		return nil
	}
	for dir, p := range l.asm.parsers {
		if p.platform == r.Platform && p.stem == r.CommandStem && p.template == r.Number {
			out = append(out, dir)
		}
	}
	sortVersions(out)
	return out
}

// RevisionUsers returns the parsers whose version list names revision n
// of the command, sorted as Users.
func (l *Library) RevisionUsers(platform, stem string, n int) []string {
	var out []string
	if l == nil || l.asm == nil || n == 0 {
		return nil
	}
	for dir, p := range l.asm.parsers {
		if p.platform == platform && p.stem == stem && p.schema == n {
			out = append(out, dir)
		}
	}
	sortVersions(out)
	return out
}

// Pointer returns the template and schema revision numbers the version
// list of the parser id names (schema 0 for none); ok is false for a
// parser no list names.
func (l *Library) Pointer(id string) (template, schema int, ok bool) {
	if l == nil || l.asm == nil {
		return 0, 0, false
	}
	p := l.asm.parsers[id]
	if p == nil {
		return 0, 0, false
	}
	return p.template, p.schema, true
}

// sortVersions sorts parser ids by their software version folder in
// natural order (9-0 before 10-0), then by id.
func sortVersions(ids []string) {
	ver := func(id string) string {
		parts := strings.Split(id, "/")
		if len(parts) < 2 {
			return id
		}
		return parts[1]
	}
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0; j-- {
			a, b := ids[j-1], ids[j]
			if naturalLess(ver(b), ver(a)) || ver(a) == ver(b) && b < a {
				ids[j-1], ids[j] = b, a
			}
		}
	}
}

// WriteTemplate returns the library's files that change template r (and,
// when schema isn't nil, the revision it fills) to the text given, read
// from the library at the root of fsys: the change is made for every
// software version whose list names it, held to the shared-change rule
// (Writeback: a *SharedChangeError when it fails for one of them). A new
// number (WritebackOptions.NewNumber) is for the software versions that
// want a change, so it is refused here: write through their parsers. It
// reads only and never writes.
func WriteTemplate(fsys fs.FS, r TemplateRef, template []byte, schema []byte, opts ...WritebackOptions) ([]File, error) {
	snap, _, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil && (lib == nil || len(lib.asm.problems) > 0) {
		return nil, err
	}
	users := lib.Users(r)
	if len(users) == 0 {
		return nil, fmt.Errorf("%s: no version list names template %d of %s", r.Path(), r.Number, r.CommandStem)
	}
	// Written through one user's parser: Writeback changes the template
	// in place for the others, and the rule holds every user to it, this
	// one too (no version is the writer's own here).
	through := func(u string) []File {
		files := []File{{Path: u + "/" + parser.TemplateFile, Data: template}}
		if schema != nil {
			files = append(files, File{Path: u + "/" + parser.SchemaFile, Data: schema})
		}
		return files
	}
	o := WritebackOptions{checkWriters: true}
	for _, x := range opts {
		if x.NewNumber {
			// A new number is for the software versions that want the
			// change, and a change addressed to the template names none.
			return nil, fmt.Errorf("%s: a change addressed to a template by number is for every software version that uses it, so it has no versions to give a new number: save it through the software versions that want it (their parsers, %s), with a new number", r.Path(), strings.Join(users, ", "))
		}
		o.CommandWide = append(o.CommandWide, x.CommandWide...)
	}
	out, err := Writeback(snap, through(users[0]), o)
	var se *SharedChangeError
	if errors.As(err, &se) {
		return nil, fmt.Errorf("%w. A change addressed to a template lands only when it holds for every software version that uses it, and takes no new number: to change it for some versions only, save it through their parsers (%s) with a new number", err, strings.Join(users, ", "))
	}
	return out, err
}

// ApproveTemplateResult is the outcome of ApproveTemplate.
type ApproveTemplateResult struct {
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	LibraryDigest string `json:"library_digest"`
	// Template is the template approved, library-relative.
	Template string `json:"template"`
	// Passed is true when every approved version's gates passed; only
	// then are there Changes and Files.
	Passed bool `json:"passed"`
	// Parsers are each software version's approval, by parser in Users'
	// order; their own changes and files are in Changes and Files.
	Parsers []*parser.ApproveResult `json:"parsers"`
	// NewOutputs are, by version, the samples whose approved output is
	// new: an output no person has seen yet, which a person must look at
	// (gottp approve asks, and never approves them unattended).
	NewOutputs []ApproveNewOutputs `json:"new_outputs"`
	// Skipped are the versions not approved, and why: a version with no
	// samples of the command has nothing to approve and isn't stamped.
	Skipped []ApproveSkipped `json:"skipped"`
	// Changes are the library's files the approval changes, with their
	// diffs.
	Changes []parser.Change `json:"changes"`
	// Refused is set by gottp approve --strict when a version's gates
	// passed with a warning and so nothing was approved; absent otherwise.
	// ApproveTemplate never sets it.
	Refused bool   `json:"refused,omitempty"`
	Files   []File `json:"-"`
}

// ApproveNewOutputs are one version's samples whose approved output is
// new.
type ApproveNewOutputs struct {
	Parser  string   `json:"parser"`
	Samples []string `json:"samples"`
}

// ApproveSkipped is a version ApproveTemplate didn't approve.
type ApproveSkipped struct {
	Parser string `json:"parser"`
	Reason string `json:"reason"`
}

// SkipNoSamples is ApproveSkipped.Reason for a version with no samples.
const SkipNoSamples = "not approved: no samples"

// ApproveTemplate is a person step (PersonSteps): never offer it over MCP.
//
// ApproveTemplate approves the software versions whose version list names
// template r, in one step: each version's approval (Approve) runs on its
// own samples, and the template's provenance is stamped in place, for all
// of them alike; when a version is skipped (no samples), the approved ones
// move to a new template with the same text instead, and template r is
// then the skipped ones' alone. It approves outputs that are new (NewOutputs, which a
// person must see) but never changes one: a version whose approved output
// would change is an error pointing to approving that parser on its own.
// A version with no samples is skipped (Skipped) and not stamped. If any
// version's gates fail, it returns their failures and no file. It reads
// only and never writes.
func ApproveTemplate(fsys fs.FS, r TemplateRef, opts ApproveOptions) (*ApproveTemplateResult, error) {
	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	lib.SupplyModules(opts.YANGDirs...)
	users := lib.Users(r)
	if len(users) == 0 {
		return nil, fmt.Errorf("%w: no version list names %s", ErrNoSuchParser, r.Path())
	}
	res := &ApproveTemplateResult{Kind: KindApproveTemplate, FormatVersion: parser.ResultFormatVersion, LibraryID: lib.Config.ID, LibraryDigest: digest, Template: r.Path(), Passed: true,
		Parsers: []*parser.ApproveResult{}, NewOutputs: []ApproveNewOutputs{}, Skipped: []ApproveSkipped{}, Changes: []parser.Change{}}
	var files []File
	var changes []parser.Change
	for _, u := range users {
		var p *parser.Parser
		for _, q := range lib.Parsers {
			if q.Dir == u {
				p = q
			}
		}
		if p == nil {
			return nil, fmt.Errorf("%w %s", ErrNoSuchParser, u)
		}
		if len(p.Samples) == 0 {
			res.Skipped = append(res.Skipped, ApproveSkipped{Parser: u, Reason: SkipNoSamples})
			continue
		}
		ar, err := p.Approve(&parser.ApproveOptions{GottpVersion: opts.GottpVersion, Accepted: opts.Accepted})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", u, err)
		}
		ar.SetLibrary(lib.Config.ID, digest)
		res.Parsers = append(res.Parsers, ar)
		if !ar.Passed {
			res.Passed = false
			continue
		}
		var fresh []string
		for _, c := range ar.Changes {
			rel, ok := strings.CutPrefix(c.Path, u+"/"+parser.ExpectedDir+"/")
			if !ok {
				continue
			}
			name := strings.TrimSuffix(rel, ".json")
			switch c.Status {
			case parser.ChangeChanged:
				return nil, fmt.Errorf("approving %s would change %s's approved output of %s: approving a template never changes an approved output. Review and approve that parser on its own (gottp approve %s)", r.Path(), u, name, u)
			case parser.ChangeNew:
				fresh = append(fresh, name)
			}
		}
		if len(fresh) > 0 {
			res.NewOutputs = append(res.NewOutputs, ApproveNewOutputs{Parser: u, Samples: fresh})
		}
		files = append(files, ar.Files...)
		changes = append(changes, ar.Changes...)
		ar.Files, ar.Changes = nil, []parser.Change{}
	}
	if !res.Passed || len(res.Parsers) == 0 {
		res.Passed = res.Passed && len(res.Parsers) > 0
		return res, nil
	}
	if len(files) > 0 {
		if res.Files, res.Changes, err = realChanges(snap, lib, files, changes, WritebackOptions{YANGDirs: opts.YANGDirs}); err != nil {
			return nil, err
		}
	}
	return res, nil
}
