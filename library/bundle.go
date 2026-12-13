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
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	goyang "github.com/openconfig/goyang/pkg/yang"
	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/strictyaml"
	"github.com/roc-ops/gottp/parser"
)

// KindBundle is the kind of a BundleResult document in the result format.
const KindBundle = "bundle"

// BundleFormatVersion is the version of bundle.yaml's format.
const BundleFormatVersion = 1

// Files of a schema bundle folder.
const (
	BundleFile      = "bundle.yaml"
	BundleYANGDir   = "yang"
	BundleVersions  = "versions"
	BundleTemplates = "templates"
)

// The modules a version list's content is written in (RFC 9195's
// content-schema).
const (
	yangLibraryModule = "ietf-yang-library@2019-01-04"
	datastoresModule  = "ietf-datastores@2018-02-14"
)

// SkipNoSchema and SkipUnknownVersion are the reasons a parser is left out
// of a schema bundle (BundleSkipped.Reason).
const (
	SkipNoSchema       = "the parser has no schema.yang"
	SkipUnknownVersion = "the parser's software version is unknown"
)

// BundleOptions are ExportBundle's options.
type BundleOptions struct {
	// Platforms are the platform folders to export, one bundle each; at
	// least one.
	Platforms []string
	// NamespaceBase overrides the namespace base of every platform
	// exported. Empty uses each platform's (platform.yaml, else
	// library.yaml, else DefaultNamespaceBase).
	NamespaceBase string
	// GottpVersion is the version of the gottp exporting, written in
	// bundle.yaml. Required.
	GottpVersion string
	// Now is the export time. Its date (UTC) dates every new revision
	// (or the day after its module's latest date in the history, when
	// that is later); it is the only use of a clock. Required.
	Now time.Time
	// Previous is the folder the bundles go to, or nil. A previous bundle
	// of a platform there (<platform>/bundle.yaml) holds the history every
	// export carries forward: every module@date and digest ever exported,
	// against which dates are given and never reused, and removed modules
	// and revisions are found. A folder with no previous bundle starts a
	// new history.
	Previous fs.FS
	// ConfirmIncompatible are the revisions, each "<module>@<date>" (the
	// bundle module, <platform>-<command_stem>, and the date the export
	// gives it, as RevisionLabel has them), whose incompatible label a
	// person confirms (ADR 0006). A person step: never offered over MCP.
	// An export that labels a revision incompatible and not named here
	// writes nothing (BundleResult.Unconfirmed). A name of no revision the
	// export labels incompatible confirms nothing; a front end may warn of
	// it.
	ConfirmIncompatible []string
	// Raise raises the class of revisions an export labels, each
	// "<module>@<date>", to parser.ChangeCompatible or
	// parser.ChangeIncompatible (a person's judgement that the change is
	// more than the classifier finds). It never lowers one: a class above
	// the raise is a problem, and so is a raise of a module's first
	// revision (1.0.0, compared against nothing) or of a revision the
	// export doesn't label. A raise to incompatible confirms it, also of a
	// revision the classifier calls incompatible already (#677). A person
	// step, as ConfirmIncompatible.
	Raise map[string]string
	// YANGDir is TestOptions.YANGDir: a module folder a person supplies
	// for the parsers bound to a standard YANG model, read after the
	// library's yang/ folder. A bundle never holds a standard module's
	// file, from either: a bound software version's list names the
	// pinned modules and revisions, and the proof checks each bound
	// parser against them.
	YANGDirs []fs.FS
}

// BundleResult is the outcome of ExportBundle.
type BundleResult struct {
	// Kind is KindBundle.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	LibraryDigest string `json:"library_digest"`
	GottpVersion  string `json:"gottp_version"`
	// Passed is true when every bundle was built, proved and passed the
	// sample guard: then, and only then, Files holds the bundles.
	Passed bool `json:"passed"`
	// Platforms holds a bundle per platform, sorted by folder.
	Platforms []BundlePlatform `json:"platforms"`
	// Problems are what kept a bundle from being built, each naming its
	// file (and line): a construct the module transform can't carry, a
	// name that isn't a YANG identifier, a template whose bindings can't
	// be rewritten.
	Problems []parser.Problem `json:"problems"`
	// Warnings don't stop the export, each naming its file: a module name
	// longer than 64 characters (RFC 8407 4.3), a module whose top-level
	// description, organization, contact or reference names a software
	// version that uses it.
	Warnings []parser.Problem `json:"warnings"`
	// Proof holds the check of each included parser against its bundle,
	// sorted by parser: every sample re-run with the rewritten template,
	// gate 2 against its module in its software version's schema context
	// and the exact compare. Empty when a problem stopped the build.
	Proof []*parser.CheckResult `json:"proof"`
	// Guard is the sample guard's result over the files, when the bundles
	// were proved.
	Guard *guard.Result `json:"guard,omitempty"`
	// Files are the files to write, relative to the output folder
	// (<platform>/...), sorted by path; nil unless Passed.
	Files []File `json:"-"`
	// Publications are the publication records of the draft revisions the
	// bundles include (ADR 0005): each one's date and the SHA-256 of its
	// file, sorted by path and number. A revision schema.yaml records
	// already has none. PublicationFiles makes the schema.yaml files that
	// record them; empty unless Passed. A revision published before
	// labels were given has one too, with its label (only the label is
	// new).
	Publications []PublicationRecord `json:"publications"`
	// Labels are the revision labels this export gives (ADR 0006), sorted
	// by platform, module and date: one per draft revision it publishes,
	// and one per published revision that had none. A revision whose
	// label a record or the previous bundle holds isn't listed. While one
	// is incompatible and unconfirmed (Unconfirmed), Passed is false and
	// nothing is proved or written.
	Labels []RevisionLabel `json:"labels"`
}

// PublicationRecord is the record of a draft revision a bundle publishes:
// what PublicationFiles writes into its command's schema.yaml.
type PublicationRecord struct {
	// Path is the command's schema.yaml, library-relative:
	// "<platform>/commands/<command_stem>/schema.yaml".
	Path string `json:"path"`
	// Revision is the revision's number: the file schema/<n>.yang.
	Revision int `json:"revision"`
	// Module is the bundle module the revision is a revision of.
	Module string `json:"module"`
	// Date and SHA256 are the record (Publication).
	Date   string `json:"date"`
	SHA256 string `json:"sha256"`
	// BasedOn is the revision the draft was created from (Draft.BasedOn);
	// 0 for none.
	BasedOn int `json:"based_on,omitempty"`
	// Label and Incompatible are the revision's label (ADR 0006).
	Label        string `json:"label,omitempty"`
	Incompatible bool   `json:"incompatible,omitempty"`
}

// BundlePlatform is one platform's schema bundle.
type BundlePlatform struct {
	// Dir is the platform folder, and the bundle's folder.
	Dir           string `json:"dir"`
	Platform      string `json:"platform"`
	NamespaceBase string `json:"namespace_base"`
	// Modules are sorted by name: one per command (or multi-input
	// parser) of the platform.
	Modules []BundleModule `json:"modules"`
	// Removed are the modules the previous bundle had and this one
	// hasn't, sorted.
	Removed []string `json:"removed"`
	// Versions are the software versions' version lists, sorted by
	// folder.
	Versions []BundleVersion `json:"versions"`
	// Included and Skipped are sorted by parser.
	Included []BundleParser  `json:"included"`
	Skipped  []BundleSkipped `json:"skipped"`
}

// BundleModule is one module of a bundle: one command of the platform,
// "<platform>-<command_stem>", with no software version in its name or
// namespace (ADR 0004).
type BundleModule struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	// Revisions are sorted by date, which is unique: one per distinct
	// schema of the command across the software versions.
	Revisions []BundleRevision `json:"revisions"`
	// Removed are the revision dates the previous bundle's module had and
	// this one hasn't, sorted.
	Removed []string `json:"removed"`
}

// BundleRevision is one revision of a bundle module: the schema one or
// more software versions share. Its fields are declared in sorted order, so
// bundle.yaml has sorted keys.
type BundleRevision struct {
	Date string `json:"date" yaml:"date"`
	// Digest is "sha256:" and the hex SHA-256 of the module's normalised
	// form (its text in the transform's layout with no revision
	// statement): equal digests are the same schema.
	Digest string `json:"digest" yaml:"digest"`
	// File is the revision's module file in the bundle folder,
	// yang/<module>@<date>.yang.
	File string `json:"file" yaml:"file"`
	// Incompatible is set when the revision is an incompatible change,
	// confirmed by a person (ADR 0006).
	Incompatible bool `json:"incompatible,omitempty" yaml:"incompatible,omitempty"`
	// Label is the revision label, MAJOR.MINOR.PATCH (ADR 0006). It is in
	// bundle.yaml only, never in the module's text, so it changes no
	// digest.
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
	// SoftwareVersions are the software version folders whose version
	// list names this revision, sorted.
	SoftwareVersions []string `json:"software_versions" yaml:"software_versions"`
}

// BundleVersion is one software version's version list.
type BundleVersion struct {
	// Dir is the software version folder's name, such as "2-0".
	Dir             string `json:"dir"`
	SoftwareVersion string `json:"software_version"`
	// List is the version list's path in the bundle folder,
	// versions/<dir>.json.
	List string `json:"list"`
	// Modules are the module revisions the list names, one per module,
	// sorted by name.
	Modules []BundleVersionModule `json:"modules"`
}

// BundleVersionModule is a module revision a version list names.
type BundleVersionModule struct {
	Name     string `json:"name" yaml:"name"`
	Revision string `json:"revision" yaml:"revision"`
	// SHA256 is, for a standard module a bound parser pins (#633), the
	// sha256 its binding pins, 64 lowercase hex digits; empty for a
	// module of ours (its revision's digest is in the module's entry).
	SHA256 string `json:"sha256,omitempty" yaml:"sha256,omitempty"`
}

// BundleParser is a parser included in a bundle. Its fields are declared
// in sorted order, so bundle.yaml has sorted keys.
type BundleParser struct {
	// Inputs is a multi-input parser's inputs: each input name its
	// template routes with input= mapped to the full command whose
	// captured output a consumer feeds it. Nil for a single-command
	// parser.
	Inputs map[string]string `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	// Binding is, for a parser bound to a standard YANG model (#633),
	// the modules and revisions its binding pins, sorted by name; its
	// template is the library's, unchanged, and it has no Module or
	// Revision. Nil for any other parser.
	Binding []BundleVersionModule `json:"binding,omitempty" yaml:"binding,omitempty"`
	// Module is the module the rewritten template binds, and Revision
	// the revision of it the parser's software version's list names.
	// Both are empty for a bound parser (Binding).
	Module string `json:"module,omitempty" yaml:"module,omitempty"`
	// Name is a multi-input parser's name (its manifest's name); empty for
	// a single-command parser.
	Name     string `json:"name,omitempty" yaml:"name,omitempty"`
	Parser   string `json:"parser" yaml:"parser"`
	Revision string `json:"revision,omitempty" yaml:"revision,omitempty"`
	// Template is the rewritten template's path in the bundle folder.
	Template string `json:"template" yaml:"template"`
}

// BundleSkipped is a parser left out of a bundle, and why.
type BundleSkipped struct {
	Parser string `json:"parser"`
	Reason string `json:"reason"`
}

// bundleManifest is bundle.yaml. Its fields are declared in sorted order,
// so the file has sorted keys.
type bundleManifest struct {
	FormatVersion int                     `yaml:"format_version"`
	GottpVersion  string                  `yaml:"gottp_version"`
	History       []bundleHistoryEntry    `yaml:"history"`
	Included      []BundleParser          `yaml:"included"`
	LibraryDigest string                  `yaml:"library_digest"`
	LibraryID     string                  `yaml:"library_id"`
	Modules       []bundleManifestModule  `yaml:"modules"`
	NamespaceBase string                  `yaml:"namespace_base"`
	Platform      string                  `yaml:"platform"`
	Skipped       []BundleSkipped         `yaml:"skipped"`
	Versions      []bundleManifestVersion `yaml:"versions"`
}

type bundleManifestModule struct {
	Name      string           `yaml:"name"`
	Namespace string           `yaml:"namespace"`
	Revisions []BundleRevision `yaml:"revisions"`
}

// bundleHistoryEntry is a module revision a bundle of the platform has
// exported, at any time: bundle.yaml's history carries every one forward,
// so a published module@date never changes and a date is never reused.
type bundleHistoryEntry struct {
	Date         string `yaml:"date"`
	Digest       string `yaml:"digest"`
	Incompatible bool   `yaml:"incompatible,omitempty"`
	Label        string `yaml:"label,omitempty"`
	Module       string `yaml:"module"`
}

type bundleManifestVersion struct {
	Dir             string `yaml:"dir"`
	List            string `yaml:"list"`
	SoftwareVersion string `yaml:"software_version"`
	// Standard are the standard modules the version's bound parsers pin,
	// each with its sha256, sorted by name; absent when there are none.
	Standard []BundleVersionModule `yaml:"standard,omitempty"`
}

// ExportBundle is a person step (PersonSteps): never offer it over MCP.
//
// ExportBundle builds a schema bundle for each platform of opts.Platforms
// from the library at the root of fsys, which must load cleanly (ADR 0004).
// A bundle has one YANG module per command of the platform,
// "<platform>-<command_stem>" with namespace
// "<base>:<platform>:<command_stem>" and the module name as its prefix (a
// multi-input parser's command stem is its cleaned name); no software
// version is in any module name or namespace. Each software version folder
// with a schema for the command gives the module a revision, and folders
// whose schemas are the same after normalisation share one. Every export
// publishes and dates only move forward: a revision keeps its date while
// the previous bundle has its content as a current revision, any other gets
// a new date from the export date (never from the schema's own revision),
// after its module's latest, and a published module@date never takes other
// content (bundle.yaml's history carries every one forward; the previous
// bundle and its module files are checked against it). Each software
// version gets a version list, an RFC 8525 module-set in RFC 9195 instance
// data (JSON), naming exactly one revision of each module it uses. The
// bundle folder <platform>/ holds yang/<module>@<date>.yang (one file per
// revision), versions/<software_version>.json (the version lists),
// templates/<platform>/<software_version>/<command_stem>.ttp (each template
// with only yang= rewritten to name its module) and bundle.yaml (the gottp
// version, library id and digest, base namespace, the modules and their
// revisions, the version lists, and the parsers included, each with its
// module and revision, and skipped). A parser with no schema.yang, or whose
// software version is unknown, is skipped and listed, not failed.
//
// A module is its parser's standalone schema with the container
// <command_stem> it already has kept as it is, so a data path is the same
// in both; typedef, grouping and identity names are kept (the module
// scopes them), and references through the schema's own prefix follow the
// module's. Anything the transform can't carry and a template whose
// bindings can't be rewritten are problems naming the file.
//
// Before returning any file it proves every bundle: for each software
// version it builds one schema context from exactly the revisions its
// version list names, and re-runs each included sample with its rewritten
// template against it; gate 2 and the exact compare must pass
// (parser.CheckBundle). Then the sample guard runs over every file
// (guard.CheckFiles). On a problem or a failed proof it returns no file and
// Passed is false; on a guard block it returns no file, the result with its
// Guard, and a *guard.Blocked error. The same library and options always
// give the same bytes. It reads the library once and never writes.
//
// It returns an error when the library doesn't load cleanly (a
// *parser.LoadError), the options are wrong, or a previous bundle in
// opts.Previous can't be read or is of another library or platform.
func ExportBundle(fsys fs.FS, opts BundleOptions) (*BundleResult, error) {
	if opts.GottpVersion == "" {
		return nil, errors.New("the gottp version is required")
	}
	if opts.Now.IsZero() {
		return nil, errors.New("the export time is required")
	}
	if len(opts.Platforms) == 0 {
		return nil, errors.New("name at least one platform to export")
	}
	if opts.NamespaceBase != "" && !noSpaceRe.MatchString(opts.NamespaceBase) {
		return nil, fmt.Errorf("namespace base %q holds whitespace", opts.NamespaceBase)
	}
	exportDate := opts.Now.UTC().Format(time.DateOnly)
	for _, m := range sortedNames(opts.Raise) {
		if !revisionRefRe.MatchString(m) {
			return nil, fmt.Errorf("raise %q: name a revision as <module>@<date>", m)
		}
		if _, d := splitRevisionRef(m); !validDate(d) {
			return nil, fmt.Errorf("raise %q: %s is not a date", m, d)
		}
		if c := opts.Raise[m]; c != parser.ChangeCompatible && c != parser.ChangeIncompatible {
			return nil, fmt.Errorf("raise %s to %q: a class is raised to %s or %s", m, c, parser.ChangeCompatible, parser.ChangeIncompatible)
		}
	}
	for _, m := range opts.ConfirmIncompatible {
		if !revisionRefRe.MatchString(m) {
			return nil, fmt.Errorf("confirm %q: name a revision as <module>@<date>, as the export lists it", m)
		}
		if _, d := splitRevisionRef(m); !validDate(d) {
			return nil, fmt.Errorf("confirm %q: %s is not a date", m, d)
		}
	}

	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	lib.SupplyModules(opts.YANGDirs...)
	var plats []*Platform
	seen := map[string]bool{}
	for _, name := range opts.Platforms {
		if seen[name] {
			continue
		}
		seen[name] = true
		var plat *Platform
		for _, p := range lib.Platforms {
			if p.Dir == name {
				plat = p
			}
		}
		if plat == nil {
			return nil, fmt.Errorf("%q: no platform folder of that name in the library (want a platform folder, such as %q)", name, lib.firstPlatformDir())
		}
		plats = append(plats, plat)
	}
	sort.Slice(plats, func(i, j int) bool { return plats[i].Dir < plats[j].Dir })

	res := &BundleResult{
		Kind: KindBundle, FormatVersion: parser.ResultFormatVersion,
		LibraryID: lib.Config.ID, LibraryDigest: digest, GottpVersion: opts.GottpVersion,
		Platforms: []BundlePlatform{}, Problems: []parser.Problem{}, Warnings: []parser.Problem{}, Proof: []*parser.CheckResult{},
		Publications: []PublicationRecord{}, Labels: []RevisionLabel{},
	}
	raised := map[string]bool{}
	var jobs []includedParser
	var pubs []PublicationRecord
	var files []File
	var outgoing []guard.Outgoing
	for _, plat := range plats {
		prev, err := previousBundle(opts.Previous, plat, lib.Config.ID, exportDate)
		if err != nil {
			return nil, err
		}
		b := buildBundle(lib, plat, opts, exportDate, digest, prev, res, raised)
		if b == nil {
			continue
		}
		files = append(files, b.files...)
		outgoing = append(outgoing, b.outgoing...)
		jobs = append(jobs, b.parsers...)
		pubs = append(pubs, b.pubs...)
	}
	for _, m := range sortedNames(opts.Raise) {
		if !raised[m] && len(res.Problems) == 0 {
			res.Problems = append(res.Problems, parser.Problem{Path: m, Message: fmt.Sprintf("a raise names %s, and the export labels no revision of that name (name it <module>@<date>, as the export lists it)", m)})
		}
	}
	sort.SliceStable(res.Problems, func(i, j int) bool { return res.Problems[i].Path < res.Problems[j].Path })
	sort.SliceStable(res.Warnings, func(i, j int) bool { return res.Warnings[i].Path < res.Warnings[j].Path })
	sort.SliceStable(res.Labels, func(i, j int) bool {
		a, b := res.Labels[i], res.Labels[j]
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Date < b.Date
	})
	if len(res.Problems) > 0 {
		return res, nil
	}

	passed := true
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].p.Dir < jobs[j].p.Dir })
	for _, j := range jobs {
		var cr *parser.CheckResult
		if j.bound {
			// Bound to a standard model: checked against its pinned
			// modules, its template as it is.
			cr, err = j.p.Check()
			if cr != nil {
				lib.asm.realCheck(cr)
			}
		} else {
			cr, err = j.p.CheckBundle(j.schema)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", j.p.Dir, err)
		}
		cr.SetLibrary(lib.Config.ID, digest)
		res.Proof = append(res.Proof, cr)
		passed = passed && cr.Passed
	}
	// An incompatible revision a person hasn't confirmed stops the export
	// after the proof, so both are reported together, and nothing is
	// written (ADR 0006).
	if !passed || len(res.Unconfirmed()) > 0 {
		return res, nil
	}

	gres, err := guard.CheckFiles(lib.GuardView(), outgoing)
	if gres != nil {
		lib.RealGuard(gres)
		gres.SetLibrary(lib.Config.ID, digest)
		res.Guard = gres
	}
	if err != nil {
		return res, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	res.Files = files
	sort.Slice(pubs, func(i, j int) bool {
		if pubs[i].Path != pubs[j].Path {
			return pubs[i].Path < pubs[j].Path
		}
		return pubs[i].Revision < pubs[j].Revision
	})
	res.Publications = append(res.Publications, pubs...)
	res.Passed = true
	return res, nil
}

// rebindTemplate and tamperModule are the template rewrite and a step after
// the module transform. Tests replace them with deliberately broken ones to
// show the proof catches a broken rewrite; nothing else changes them.
var (
	rebindTemplate = parser.RebindTemplate
	tamperModule   = func(text []byte) []byte { return text }
)

// includedParser is a parser in a bundle with what its proof needs.
type includedParser struct {
	p      *parser.Parser
	schema parser.BundleSchema
	// bound is set for a parser bound to a standard YANG model: it adds
	// no module of ours, and its proof is its own check.
	bound bool
}

// builtBundle is one platform's bundle before the proof.
type builtBundle struct {
	files    []File
	outgoing []guard.Outgoing
	parsers  []includedParser
	pubs     []PublicationRecord
}

// bundleMember is an included parser with its transformed schema and
// rewritten template.
type bundleMember struct {
	p      *parser.Parser
	vdir   string // the software version folder's name
	module string // the bundle module
	mod    *cmdModule
	tmpl   []byte
}

// revisionGroup is the members of a module whose schemas are the same
// after normalisation: one revision.
type revisionGroup struct {
	digest  string
	mod     *cmdModule
	members []*bundleMember
	// date is the members' latest schema revision, then the revision
	// rules' result.
	date string
	// first is the group's first software version folder in version
	// order (naturalLess), the tie-break between two groups with the
	// same date.
	first string
	// fixed is true for a group the history has (same digest): its date
	// is kept.
	fixed bool
	text  []byte
	// revisions are the library's revision numbers the members' schemas
	// are, and recorded the date schema.yaml records for any of them
	// (ADR 0005: the library's record of its publication), or "".
	revisions map[int]bool
	recorded  string
	// recordedBy is the revision whose record gave recorded.
	recordedBy int
}

// buildBundle builds plat's bundle, recording it (and any problem) in res.
// It returns nil when a problem stopped it.
//
// raised collects the raises (BundleOptions.Raise) a module's labelling
// used.
func buildBundle(lib *Library, plat *Platform, opts BundleOptions, exportDate, digest string, prev *bundleManifest, res *BundleResult, raised map[string]bool) *builtBundle {
	base := opts.NamespaceBase
	if base == "" {
		base = plat.NamespaceBase(lib.Config)
	}
	bp := BundlePlatform{Dir: plat.Dir, Platform: plat.Config.Platform, NamespaceBase: base,
		Modules: []BundleModule{}, Removed: []string{}, Versions: []BundleVersion{},
		Included: []BundleParser{}, Skipped: []BundleSkipped{}}
	before := len(res.Problems)
	problem := func(p, format string, args ...any) {
		res.Problems = append(res.Problems, parser.Problem{Path: p, Message: fmt.Sprintf(format, args...)})
	}
	platName := parser.CleanName(plat.Config.Platform)

	// The parsers the bundle holds, by command stem, and those bound to a
	// standard YANG model, which add no module of ours.
	byStem := map[string][]*parser.Parser{}
	var bound []*parser.Parser
	for _, p := range lib.Parsers {
		if !strings.HasPrefix(p.Dir, plat.Dir+"/") {
			continue
		}
		switch {
		case p.Manifest.SoftwareVersion == "unknown":
			bp.Skipped = append(bp.Skipped, BundleSkipped{Parser: p.Dir, Reason: SkipUnknownVersion})
		case p.Bound():
			bound = append(bound, p)
		case p.Schema == nil:
			bp.Skipped = append(bp.Skipped, BundleSkipped{Parser: p.Dir, Reason: SkipNoSchema})
		default:
			byStem[p.Manifest.CommandStem] = append(byStem[p.Manifest.CommandStem], p)
		}
	}
	stems := make([]string, 0, len(byStem))
	for s := range byStem {
		stems = append(stems, s)
	}
	sort.Strings(stems)

	prevModules := map[string]bundleManifestModule{}
	if prev != nil {
		for _, m := range prev.Modules {
			prevModules[m.Name] = m
		}
	}

	type moduleBuild struct {
		mod    BundleModule
		stem   string
		groups []*revisionGroup
		labels *moduleLabels
	}
	var builds []*moduleBuild
	for _, stem := range stems {
		module := platName + "-" + stem
		namespace := base + ":" + platName + ":" + stem
		ps := byStem[stem]
		if !yangIdentRe.MatchString(module) {
			problem(path.Join(ps[0].Dir, parser.ManifestFile), "the bundle module name %q is not a YANG identifier (a YANG identifier starts with a letter or underscore)", module)
			continue
		}
		if len(module) > 64 {
			res.Warnings = append(res.Warnings, parser.Problem{Path: path.Join(ps[0].Dir, parser.ManifestFile), Message: fmt.Sprintf("the bundle module name %q is %d characters long; RFC 8407 (4.3) keeps a module name to 64 or fewer", module, len(module))})
		}
		mb := &moduleBuild{mod: BundleModule{Name: module, Namespace: namespace, Revisions: []BundleRevision{}, Removed: []string{}}, stem: stem}
		byDigest := map[string]*revisionGroup{}
		for _, p := range ps {
			schemaPath := path.Join(p.Dir, parser.SchemaFile)
			m, probs := toModule(schemaPath, p.Schema, stem, module, namespace)
			if len(probs) > 0 {
				res.Problems = append(res.Problems, probs...)
				continue
			}
			tmpl, err := rebindTemplate(p.Template, m.standalone, module)
			if err != nil {
				problem(path.Join(p.Dir, parser.TemplateFile), "%v", err)
				continue
			}
			sum := sha256.Sum256([]byte(m.normalised()))
			d := "sha256:" + hex.EncodeToString(sum[:])
			vdir := path.Base(path.Dir(p.Dir))
			g, ok := byDigest[d]
			if !ok {
				g = &revisionGroup{digest: d, mod: m, first: vdir}
				byDigest[d] = g
				mb.groups = append(mb.groups, g)
			} else if naturalLess(vdir, g.first) {
				g.first = vdir
			}
			if m.revision > g.date {
				g.date = m.revision
			}
			g.members = append(g.members, &bundleMember{p: p, vdir: path.Base(path.Dir(p.Dir)), module: module, mod: m, tmpl: tmpl})
			if ap := lib.asm.parsers[p.Dir]; ap != nil && ap.schema != 0 {
				if g.revisions == nil {
					g.revisions = map[int]bool{}
				}
				g.revisions[ap.schema] = true
			}
		}
		// The library's records of the revisions (schema.yaml): a
		// published revision keeps its date.
		if c := lib.asm.commands[plat.Dir+"/"+stem]; c != nil && c.revisions != nil {
			for _, g := range mb.groups {
				for _, n := range sortedNumbers(g.revisions) {
					r, ok := c.revisions.Revisions[n]
					switch {
					case !ok:
					case g.recorded == "":
						g.recorded, g.recordedBy = r.Date, n
					case r.Date != g.recorded:
						problem(path.Join(c.dir, RevisionsFile), "revisions %d and %d of %s are the same schema, and %s records them as published on %s and %s: one schema is one revision, with one date", g.recordedBy, n, stem, RevisionsFile, g.recorded, r.Date)
					}
				}
			}
		}
		builds = append(builds, mb)
	}
	if len(res.Problems) > before {
		return nil
	}

	out := &builtBundle{}
	// versionMods holds, per software version folder, its modules' texts
	// by name: the version's schema context.
	versionMods := map[string]map[string][]byte{}
	versionSV := map[string]string{}
	versionList := map[string][]BundleVersionModule{}
	var versionMembers []*bundleMember
	current := map[string]bool{}
	history := historyOf(prev)
	histLabels := historyLabelsOf(prev)
	confirm := map[string]map[string]bool{}
	for _, ref := range opts.ConfirmIncompatible {
		m, d := splitRevisionRef(ref)
		if confirm[m] == nil {
			confirm[m] = map[string]bool{}
		}
		confirm[m][d] = true
	}
	raise := map[string]map[string]string{}
	for ref, c := range opts.Raise {
		m, d := splitRevisionRef(ref)
		if raise[m] == nil {
			raise[m] = map[string]string{}
		}
		raise[m][d] = c
	}
	for _, mb := range builds {
		module := mb.mod.Name
		current[module] = true
		if history[module] == nil {
			history[module] = map[string]string{}
		}
		current := map[string]string{} // digest -> date, the previous bundle's current revisions
		if pm, ok := prevModules[module]; ok {
			for _, r := range pm.Revisions {
				current[r.Digest] = r.Date
			}
		}
		records := commandRecords(lib, plat, module)
		if pr := recordedProblems(plat, mb.groups, module, records, history[module], current); len(pr) > 0 {
			res.Problems = append(res.Problems, pr...)
			continue
		}
		recordedDates := map[string]bool{}
		for _, r := range records {
			recordedDates[r.Date] = true
		}
		if err := assignRevisions(mb.groups, history[module], current, recordedDates, exportDate); err != nil {
			problem(path.Join(mb.groups[0].members[0].p.Dir, parser.SchemaFile), "module %s: %v", module, err)
			continue
		}
		for _, g := range mb.groups {
			// A published module@date never changes: anything else is a
			// bug in the rules above, refused rather than written.
			if d, ok := history[module][g.date]; ok && d != g.digest {
				problem(path.Join(g.members[0].p.Dir, parser.SchemaFile), "bug: %s@%s was exported before with digest %s, and this export would write it with %s; nothing is written", module, g.date, d, g.digest)
			}
		}
		// Revision labels (ADR 0006).
		ml := &moduleLabels{plat: plat, module: module, stem: mb.stem, namespace: mb.mod.Namespace,
			cmd: lib.asm.commands[plat.Dir+"/"+mb.stem], records: records, hist: history[module],
			histLabel: histLabels[module], confirm: confirm[module], raise: raise[module], raised: map[string]bool{},
			fsys: lib.asm.fsys, prev: opts.Previous}
		defer func() {
			for d := range ml.raised {
				raised[module+"@"+d] = true
			}
		}()
		if ml.cmd != nil && ml.cmd.revisions != nil {
			ml.drafts = ml.cmd.revisions.Drafts
		}
		if pr := ml.label(mb.groups); len(pr) > 0 {
			res.Problems = append(res.Problems, pr...)
			continue
		}
		mb.labels = ml
		for _, n := range ml.nodes {
			if n.computed != nil {
				res.Labels = append(res.Labels, *n.computed)
			}
		}
	}
	if len(res.Problems) > before {
		return nil
	}
	for _, mb := range builds {
		module := mb.mod.Name
		dates := map[string]bool{}
		if histLabels[module] == nil {
			histLabels[module] = map[string]labelInfo{}
		}
		for _, n := range mb.labels.nodes {
			if _, inHistory := history[module][n.date]; (inHistory || n.group != nil) && n.label != "" {
				histLabels[module][n.date] = labelInfo{n.label, n.incompatible}
			}
		}
		out.pubs = append(out.pubs, mb.labels.publications()...)
		for _, g := range mb.groups {
			history[module][g.date] = g.digest
			bundleVersionWarnings(res, module, g)
			dates[g.date] = true
			g.text = tamperModule(g.mod.text(g.date))
			file := path.Join(BundleYANGDir, module+"@"+g.date+".yang")
			li := histLabels[module][g.date]
			rev := BundleRevision{Date: g.date, Digest: g.digest, File: file, Incompatible: li.incompatible, Label: li.label, SoftwareVersions: []string{}}
			yPath := path.Join(plat.Dir, file)
			out.files = append(out.files, File{Path: yPath, Data: g.text})
			for _, m := range g.members {
				rev.SoftwareVersions = append(rev.SoftwareVersions, m.vdir)
				// One entry per parser the revision is made from: the
				// guard searches it for each one's sample values, and a
				// finding needs each one's acceptance.
				out.outgoing = append(out.outgoing, guard.Outgoing{Path: yPath, Data: g.text, Sources: []string{path.Join(m.p.Dir, parser.SchemaFile)}})
				if versionMods[m.vdir] == nil {
					versionMods[m.vdir] = map[string][]byte{}
				}
				versionMods[m.vdir][module] = g.text
				versionSV[m.vdir] = m.p.Manifest.SoftwareVersion
				versionList[m.vdir] = append(versionList[m.vdir], BundleVersionModule{Name: module, Revision: g.date})
				versionMembers = append(versionMembers, m)

				tmplRel := path.Join(BundleTemplates, m.p.Dir+".ttp")
				tmplPath := path.Join(plat.Dir, tmplRel)
				out.files = append(out.files, File{Path: tmplPath, Data: m.tmpl})
				out.outgoing = append(out.outgoing, guard.Outgoing{Path: tmplPath, Data: m.tmpl, Sources: []string{path.Join(m.p.Dir, parser.TemplateFile)}, VersionNames: templateVersionFolder(plat, m.p.Dir, m.p.Manifest.SoftwareVersion)})
				inc := BundleParser{Module: module, Parser: m.p.Dir, Revision: g.date, Template: tmplRel}
				if m.p.Manifest.MultiInput() {
					inc.Name, inc.Inputs = m.p.Manifest.Name, maps.Clone(m.p.Manifest.Inputs)
				}
				bp.Included = append(bp.Included, inc)
			}
			sort.Strings(rev.SoftwareVersions)
			mb.mod.Revisions = append(mb.mod.Revisions, rev)
		}
		sort.Slice(mb.mod.Revisions, func(i, j int) bool { return mb.mod.Revisions[i].Date < mb.mod.Revisions[j].Date })
		if pm, ok := prevModules[module]; ok {
			for _, r := range pm.Revisions {
				if !dates[r.Date] {
					mb.mod.Removed = append(mb.mod.Removed, r.Date)
				}
			}
			sort.Strings(mb.mod.Removed)
		}
		bp.Modules = append(bp.Modules, mb.mod)
	}
	for name := range prevModules {
		if !current[name] {
			bp.Removed = append(bp.Removed, name)
		}
	}
	sort.Strings(bp.Removed)

	// The standard modules the bound parsers pin: named in their
	// software version's list, never copied into the bundle.
	std := map[string]map[string]stdModule{} // version folder -> module -> pin
	// One sha256 per name@revision across the bundle (and the library:
	// the loader refuses two), whichever version pins it.
	platformPins := map[string]stdModule{}
	for _, p := range bound {
		vdir := path.Base(path.Dir(p.Dir))
		if std[vdir] == nil {
			std[vdir] = map[string]stdModule{}
		}
		var pins []BundleVersionModule
		for _, m := range parser.SortedBinding(p.Manifest.Binding) {
			pins = append(pins, BundleVersionModule{Name: m.Name, Revision: m.Revision, SHA256: m.SHA256})
			if have, ok := platformPins[m.String()]; ok && have.pin.SHA256 != m.SHA256 {
				problem(path.Join(p.Dir, parser.ManifestFile), "%s pins %s with sha256 %s, and %s pins it with sha256 %s: one bundle holds one copy of each module revision", p.Dir, m, m.SHA256, have.by, have.pin.SHA256)
				continue
			} else if !ok {
				platformPins[m.String()] = stdModule{pin: m, by: p.Dir}
			}
			if have, ok := std[vdir][m.Name]; ok {
				if have.pin != m {
					problem(path.Join(p.Dir, parser.ManifestFile), "%s pins %s, and %s pins %s with sha256 %s: one software version's schema context holds exactly one copy of each module", p.Dir, m, have.by, have.pin, have.pin.SHA256)
				}
				continue
			}
			text, err := parser.ReadStandardModule(p.StandardModules, m)
			if err != nil {
				problem(path.Join(p.Dir, parser.ManifestFile), "the bundle's version list for %s names %s, and %v", p.Manifest.SoftwareVersion, m, err)
				continue
			}
			sm, err := moduleHeader(text, m)
			if err != nil {
				problem(path.Join(p.Dir, parser.ManifestFile), "%v", err)
				continue
			}
			sm.pin, sm.by, sm.text = m, p.Dir, text
			std[vdir][m.Name] = sm
		}
		tmplRel := path.Join(BundleTemplates, p.Dir+".ttp")
		tmplPath := path.Join(plat.Dir, tmplRel)
		out.files = append(out.files, File{Path: tmplPath, Data: p.Template})
		out.outgoing = append(out.outgoing, guard.Outgoing{Path: tmplPath, Data: p.Template, Sources: []string{path.Join(p.Dir, parser.TemplateFile)}, VersionNames: templateVersionFolder(plat, p.Dir, p.Manifest.SoftwareVersion)})
		inc := BundleParser{Binding: pins, Parser: p.Dir, Template: tmplRel}
		if p.Manifest.MultiInput() {
			inc.Name, inc.Inputs = p.Manifest.Name, maps.Clone(p.Manifest.Inputs)
		}
		bp.Included = append(bp.Included, inc)
		out.parsers = append(out.parsers, includedParser{p: p, bound: true})
		versionSV[vdir] = p.Manifest.SoftwareVersion
	}
	if len(res.Problems) > before {
		return nil
	}
	for _, vdir := range sortedNames(std) {
		if versionMods[vdir] == nil {
			versionMods[vdir] = map[string][]byte{}
		}
		for _, name := range sortedNames(std[vdir]) {
			s := std[vdir][name]
			if _, ours := versionMods[vdir][name]; ours {
				problem(s.by, "the standard module %s has the name of a module of ours", name)
				continue
			}
			versionMods[vdir][name] = s.text
			versionList[vdir] = append(versionList[vdir], BundleVersionModule{Name: name, Revision: s.pin.Revision, SHA256: s.pin.SHA256})
		}
	}
	if len(res.Problems) > before {
		return nil
	}

	// The version lists, and the proof of each software version in its
	// own schema context.
	vdirs := make([]string, 0, len(versionMods))
	for v := range versionMods {
		vdirs = append(vdirs, v)
	}
	sort.Strings(vdirs)
	contexts := map[string]map[string]string{}
	for _, v := range vdirs {
		mods := versionList[v]
		sort.Slice(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
		ctx := map[string]string{}
		for n, t := range versionMods[v] {
			ctx[n] = string(t)
		}
		contexts[v] = ctx
		listRel := path.Join(BundleVersions, v+".json")
		data, field, err := versionListJSON(plat, v, versionSV[v], mods, versionMods[v], bp.Modules, std[v])
		if err != nil {
			problem(plat.Dir, "%s: %v", listRel, err)
			return nil
		}
		listPath := path.Join(plat.Dir, listRel)
		out.files = append(out.files, File{Path: listPath, Data: data})
		out.outgoing = append(out.outgoing, guard.Outgoing{Path: listPath, Data: data, VersionNames: []guard.VersionName{{Path: listPath, Version: versionSV[v]}}, VersionFields: []guard.VersionField{field}})
		bp.Versions = append(bp.Versions, BundleVersion{Dir: v, SoftwareVersion: versionSV[v], List: listRel, Modules: mods})
	}
	for _, m := range versionMembers {
		out.parsers = append(out.parsers, includedParser{p: m.p, schema: parser.BundleSchema{
			Template: m.tmpl, Module: m.module, Files: contexts[m.vdir]}})
	}
	sort.Slice(out.parsers, func(i, j int) bool { return out.parsers[i].p.Dir < out.parsers[j].p.Dir })
	sort.Slice(bp.Included, func(i, j int) bool { return bp.Included[i].Parser < bp.Included[j].Parser })
	sort.Slice(bp.Skipped, func(i, j int) bool { return bp.Skipped[i].Parser < bp.Skipped[j].Parser })
	sort.Slice(bp.Modules, func(i, j int) bool { return bp.Modules[i].Name < bp.Modules[j].Name })

	bm := bundleManifest{
		FormatVersion: BundleFormatVersion, GottpVersion: opts.GottpVersion, History: historyEntries(history, histLabels), Included: bp.Included,
		LibraryDigest: digest, LibraryID: lib.Config.ID, Modules: []bundleManifestModule{},
		NamespaceBase: base, Platform: plat.Config.Platform, Skipped: bp.Skipped, Versions: []bundleManifestVersion{},
	}
	for _, m := range bp.Modules {
		bm.Modules = append(bm.Modules, bundleManifestModule{Name: m.Name, Namespace: m.Namespace, Revisions: m.Revisions})
	}
	var bmVersions []guard.VersionField
	for i, v := range bp.Versions {
		bmVersions = append(bmVersions, guard.VersionField{Pointer: fmt.Sprintf("/versions/%d/software_version", i), Value: v.SoftwareVersion})
		mv := bundleManifestVersion{Dir: v.Dir, List: v.List, SoftwareVersion: v.SoftwareVersion}
		for _, m := range v.Modules {
			if m.SHA256 != "" {
				mv.Standard = append(mv.Standard, m)
			}
		}
		bm.Versions = append(bm.Versions, mv)
	}
	data, err := encodeBundleManifest(&bm)
	if err != nil {
		problem(plat.Dir, "%s: %v", BundleFile, err)
		return nil
	}
	bmPath := path.Join(plat.Dir, BundleFile)
	out.files = append(out.files, File{Path: bmPath, Data: data})
	out.outgoing = append(out.outgoing, guard.Outgoing{Path: bmPath, Data: data, VersionFields: bmVersions})

	res.Platforms = append(res.Platforms, bp)
	return out
}

// assignRevisions dates a module's revisions against hist, the module's
// history (every date a bundle of the platform has exported it at, with
// the digest it had), and current, the previous bundle's current revisions
// of it (digest to date). Every export publishes (ADR 0004: drafts live
// only in the library), and dates only move forward:
//   - a revision the library's schema.yaml records keeps its recorded date
//     (ADR 0005); recordedProblems has checked it against the history;
//   - a revision whose digest is a current revision of the previous bundle
//     keeps that date;
//   - any other revision is new, even content exported once before and
//     since replaced: its date is the export date, or the day after the
//     history's latest date when that is later. The revision date written
//     in the parser's own schema plays no part.
//
// Then dates are made unique and never reused: kept dates first, then the
// new ones in software version order (naturalLess of their first folder),
// each moved a day later while it is taken or in the history. It fails
// when a date would pass 9999-12-31.
func assignRevisions(groups []*revisionGroup, hist, current map[string]string, recorded map[string]bool, exportDate string) error {
	latest := ""
	for date := range hist {
		if date > latest {
			latest = date
		}
	}
	// Every date schema.yaml records for the module, its revision used
	// now or not: a new draft is dated after all of them.
	for date := range recorded {
		if date > latest {
			latest = date
		}
	}
	floor := exportDate
	if latest != "" {
		next, err := nextDay(latest)
		if err != nil {
			return err
		}
		if next > floor {
			floor = next
		}
	}
	for _, g := range groups {
		g.fixed = false
		if g.recorded != "" {
			g.date, g.fixed = g.recorded, true
		} else if d, ok := current[g.digest]; ok {
			g.date, g.fixed = d, true
		} else {
			g.date = floor
		}
	}
	taken := map[string]bool{}
	for date := range recorded {
		taken[date] = true
	}
	var free []*revisionGroup
	for _, g := range groups {
		if g.fixed {
			taken[g.date] = true
			continue
		}
		free = append(free, g)
	}
	sort.SliceStable(free, func(i, j int) bool { return naturalLess(free[i].first, free[j].first) })
	for _, g := range free {
		for {
			_, used := hist[g.date]
			if !taken[g.date] && !used {
				break
			}
			next, err := nextDay(g.date)
			if err != nil {
				return err
			}
			g.date = next
		}
		taken[g.date] = true
	}
	return nil
}

// nextDay is the day after date, which may not be 9999-12-31: a YANG
// revision date has four digits of year.
func nextDay(date string) (string, error) {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return "", err
	}
	if t.Year() >= 9999 && t.Month() == 12 && t.Day() == 31 {
		return "", errors.New("no revision date is left after 9999-12-31")
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly), nil
}

// naturalLess orders software version folders version-aware: runs of
// digits compare as numbers, so 9-0 comes before 10-0.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digitRun(a), digitRun(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// containsToken reports whether text holds tok on token boundaries: not
// glued to a letter or digit on either side, nor to a '.', '-' or '_'
// that joins one, so "1-0" isn't found in "11-0", "21-05" or "1-0.2".
func containsToken(text, tok string) bool {
	if tok == "" {
		return false
	}
	alnum := func(c byte) bool {
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	joiner := func(c byte) bool { return c == '.' || c == '-' || c == '_' }
	for from := 0; ; {
		i := strings.Index(text[from:], tok)
		if i < 0 {
			return false
		}
		i += from
		j := i + len(tok)
		before := i == 0 || !alnum(text[i-1]) && !(joiner(text[i-1]) && i >= 2 && alnum(text[i-2]))
		after := j == len(text) || !alnum(text[j]) && !(joiner(text[j]) && j+1 < len(text) && alnum(text[j+1]))
		if before && after {
			return true
		}
		from = i + 1
	}
}

// historyOf is the previous bundle's history, by module and date: its
// history entries and its modules' revisions (a bundle.yaml from before
// history was kept has only the latter).
func historyOf(prev *bundleManifest) map[string]map[string]string {
	h := map[string]map[string]string{}
	add := func(module, date, digest string) {
		if h[module] == nil {
			h[module] = map[string]string{}
		}
		h[module][date] = digest
	}
	if prev == nil {
		return h
	}
	for _, e := range prev.History {
		add(e.Module, e.Date, e.Digest)
	}
	for _, m := range prev.Modules {
		for _, r := range m.Revisions {
			add(m.Name, r.Date, r.Digest)
		}
	}
	return h
}

// historyLabelsOf is the previous bundle's revision labels, by module
// and date: its history entries' and its modules' revisions'.
func historyLabelsOf(prev *bundleManifest) map[string]map[string]labelInfo {
	h := map[string]map[string]labelInfo{}
	add := func(module, date, label string, incompatible bool) {
		if label == "" {
			return
		}
		if h[module] == nil {
			h[module] = map[string]labelInfo{}
		}
		h[module][date] = labelInfo{label, incompatible}
	}
	if prev == nil {
		return h
	}
	for _, e := range prev.History {
		add(e.Module, e.Date, e.Label, e.Incompatible)
	}
	for _, m := range prev.Modules {
		for _, r := range m.Revisions {
			add(m.Name, r.Date, r.Label, r.Incompatible)
		}
	}
	return h
}

// historyEntries is h as bundle.yaml's history, with the labels labels
// holds, sorted by module and date.
func historyEntries(h map[string]map[string]string, labels map[string]map[string]labelInfo) []bundleHistoryEntry {
	out := []bundleHistoryEntry{}
	for m, dates := range h {
		for d, dg := range dates {
			li := labels[m][d]
			out = append(out, bundleHistoryEntry{Date: d, Digest: dg, Incompatible: li.incompatible, Label: li.label, Module: m})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Module != out[j].Module {
			return out[i].Module < out[j].Module
		}
		return out[i].Date < out[j].Date
	})
	return out
}

// bundleVersionWarnings warns when a revision's top-level description,
// organization, contact or reference names the software version of a
// folder that uses it: a module is shared by every software version whose
// schema is the same, so its text shouldn't name one.
func bundleVersionWarnings(res *BundleResult, module string, g *revisionGroup) {
	seen := map[string]bool{}
	for _, m := range g.members {
		sv := m.p.Manifest.SoftwareVersion
		for _, kw := range []string{"contact", "description", "organization", "reference"} {
			text, ok := g.mod.meta[kw]
			if !ok || !containsToken(text, sv) || seen[kw+"\x00"+sv] {
				continue
			}
			seen[kw+"\x00"+sv] = true
			res.Warnings = append(res.Warnings, parser.Problem{Path: path.Join(m.p.Dir, parser.SchemaFile),
				Message: fmt.Sprintf("the %s of module %s names software version %q; the module is shared by every software version whose schema is the same, so its text shouldn't name one", kw, module, sv)})
		}
	}
}

// versionListJSON is a software version's version list: an RFC 8525
// yang-library with one module-set, schema and operational datastore, as
// RFC 9195 instance data in JSON. Its content-id is the SHA-256 of the
// module files it names, so it changes exactly when they do.
func versionListJSON(plat *Platform, vdir, softwareVersion string, mods []BundleVersionModule, texts map[string][]byte, modules []BundleModule, std map[string]stdModule) ([]byte, guard.VersionField, error) {
	namespaces := map[string]string{}
	for _, m := range modules {
		namespaces[m.Name] = m.Namespace
	}
	for name, s := range std {
		namespaces[name] = s.namespace
	}
	type ylSubmodule struct {
		Name     string `json:"name"`
		Revision string `json:"revision"`
	}
	type ylModule struct {
		Name      string        `json:"name"`
		Revision  string        `json:"revision"`
		Namespace string        `json:"namespace"`
		Submodule []ylSubmodule `json:"submodule,omitempty"`
		Deviation []string      `json:"deviation,omitempty"`
	}
	type ylModuleSet struct {
		Name       string     `json:"name"`
		Module     []ylModule `json:"module"`
		ImportOnly []ylModule `json:"import-only-module,omitempty"`
	}
	type ylSchema struct {
		Name      string   `json:"name"`
		ModuleSet []string `json:"module-set"`
	}
	type ylDatastore struct {
		Name   string `json:"name"`
		Schema string `json:"schema"`
	}
	type yangLibrary struct {
		ModuleSet []ylModuleSet `json:"module-set"`
		Schema    []ylSchema    `json:"schema"`
		Datastore []ylDatastore `json:"datastore"`
		ContentID string        `json:"content-id"`
	}
	type contentSchema struct {
		Module []string `json:"module"`
	}
	type contentData struct {
		YANGLibrary yangLibrary `json:"ietf-yang-library:yang-library"`
	}
	type instanceDataSet struct {
		Name          string        `json:"name"`
		ContentSchema contentSchema `json:"content-schema"`
		Description   []string      `json:"description"`
		ContentData   contentData   `json:"content-data"`
	}

	// The description names the software version: the guard is told
	// where (#862).
	lead := fmt.Sprintf("The YANG modules of platform %s, software version ", plat.Config.Platform)
	description := lead + softwareVersion + ": one revision of each command's module."
	if len(std) > 0 {
		description = lead + softwareVersion + ": one revision of each command's module, and the standard modules its commands bound to a standard model pin."
	}
	field := guard.VersionField{Pointer: "/" + instanceDataSetKey + "/description/0", Offset: len(lead), Value: softwareVersion}
	h := sha256.New()
	set := ylModuleSet{Name: vdir, Module: []ylModule{}}
	// RFC 8525: a standard module's submodules are listed under it; a
	// module that defines no data, augment, RPC, notification or
	// deviation (in itself or its submodules) is an import-only module;
	// a deviation module is named in its target module's deviation list.
	subs := map[string][]ylSubmodule{}
	implemented := map[string]bool{}
	deviations := map[string][]string{}
	for _, m := range mods {
		s, ok := std[m.Name]
		if !ok {
			continue
		}
		owner := m.Name
		if s.belongsTo != "" {
			owner = s.belongsTo
			subs[owner] = append(subs[owner], ylSubmodule{Name: m.Name, Revision: m.Revision})
		}
		if s.implements {
			implemented[owner] = true
		}
		for _, target := range s.deviates {
			if !slices.Contains(deviations[target], owner) {
				deviations[target] = append(deviations[target], owner)
			}
		}
	}
	for _, m := range mods {
		s, isStd := std[m.Name]
		switch {
		case isStd && s.belongsTo != "":
		case isStd && !implemented[m.Name]:
			set.ImportOnly = append(set.ImportOnly, ylModule{Name: m.Name, Revision: m.Revision, Namespace: namespaces[m.Name], Submodule: subs[m.Name]})
		default:
			dev := deviations[m.Name]
			sort.Strings(dev)
			set.Module = append(set.Module, ylModule{Name: m.Name, Revision: m.Revision, Namespace: namespaces[m.Name], Submodule: subs[m.Name], Deviation: dev})
		}
		h.Write([]byte(m.Name + "@" + m.Revision + ".yang"))
		h.Write([]byte{0})
		h.Write(texts[m.Name])
		h.Write([]byte{0})
	}
	doc := map[string]instanceDataSet{instanceDataSetKey: {
		Name:          plat.Dir + "-" + vdir,
		ContentSchema: contentSchema{Module: []string{datastoresModule, yangLibraryModule}},
		Description:   []string{description},
		ContentData: contentData{YANGLibrary: yangLibrary{
			ModuleSet: []ylModuleSet{set},
			Schema:    []ylSchema{{Name: vdir, ModuleSet: []string{vdir}}},
			Datastore: []ylDatastore{{Name: "ietf-datastores:operational", Schema: vdir}},
			ContentID: "sha256:" + hex.EncodeToString(h.Sum(nil)),
		}},
	}}
	var jb bytes.Buffer
	enc := json.NewEncoder(&jb)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, guard.VersionField{}, err
	}
	return jb.Bytes(), field, nil
}

// instanceDataSetKey is a version list's top-level key (RFC 9195).
const instanceDataSetKey = "ietf-yang-instance-data:instance-data-set"

// templateVersionFolder is the folder of a parser's rewritten template in
// a bundle, <platform>/templates/<platform>/<version folder>: its name is
// the parser's software version folder's, its software version cleaned.
func templateVersionFolder(plat *Platform, parserDir, softwareVersion string) []guard.VersionName {
	return []guard.VersionName{{Path: path.Join(plat.Dir, BundleTemplates, path.Dir(parserDir)), Version: softwareVersion}}
}

func encodeBundleManifest(bm *bundleManifest) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(bm); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if _, err := parseBundleManifest(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("does not read back: %w", err)
	}
	return buf.Bytes(), nil
}

func parseBundleManifest(data []byte) (*bundleManifest, error) {
	var bm bundleManifest
	if err := strictyaml.Decode(data, &bm); err != nil {
		if oldBundleShape(data) {
			return nil, fmt.Errorf("%v: it is a bundle.yaml in the shape of an earlier gottp (one module per software version, with submodules), which this gottp can't carry forward. Clear the output folder (--out), or export to a new one; a new folder starts a new history", err)
		}
		return nil, err
	}
	if bm.FormatVersion != BundleFormatVersion {
		return nil, fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d)", bm.FormatVersion, BundleFormatVersion)
	}
	seen := map[string]string{}
	labels := map[string]labelInfo{}
	labelled := map[string]string{}
	label := func(where, module, date, l string, incompatible bool) error {
		if l == "" {
			if incompatible {
				return fmt.Errorf("%s: %s@%s is incompatible with no label", where, module, date)
			}
			return nil
		}
		if !labelRe.MatchString(l) {
			return fmt.Errorf("%s: %s@%s: label %q is not MAJOR.MINOR.PATCH", where, module, date, l)
		}
		k := module + "@" + date
		li := labelInfo{l, incompatible}
		if o, ok := labels[k]; ok && o != li {
			return fmt.Errorf("%s has two labels, %s and %s; a published revision's label never changes", k, describeLabel(o), describeLabel(li))
		}
		labels[k] = li
		if d, ok := labelled[module+" "+l]; ok && d != date {
			return fmt.Errorf("%s@%s and %s@%s are both labelled %s; a label names one revision", module, d, module, date, l)
		}
		labelled[module+" "+l] = date
		return nil
	}
	record := func(where, module, date, digest string) error {
		if !yangIdentRe.MatchString(module) || !bundleModuleRe.MatchString(module) {
			return fmt.Errorf("%s: module name %q is not a bundle module name", where, module)
		}
		if !validDate(date) {
			return fmt.Errorf("%s: module %s: revision %q is not a date YYYY-MM-DD", where, module, date)
		}
		if !digestRe.MatchString(digest) {
			return fmt.Errorf("%s: %s@%s: digest %q is not sha256: and 64 lowercase hex digits", where, module, date, digest)
		}
		k := module + "@" + date
		if d, ok := seen[k]; ok && d != digest {
			return fmt.Errorf("%s has two digests, %s and %s; a published revision never changes", k, d, digest)
		}
		seen[k] = digest
		return nil
	}
	for _, e := range bm.History {
		if err := record("history", e.Module, e.Date, e.Digest); err != nil {
			return nil, err
		}
		if err := label("history", e.Module, e.Date, e.Label, e.Incompatible); err != nil {
			return nil, err
		}
	}
	for _, m := range bm.Modules {
		dates := map[string]string{}
		for _, r := range m.Revisions {
			if err := record("modules", m.Name, r.Date, r.Digest); err != nil {
				return nil, err
			}
			if err := label("modules", m.Name, r.Date, r.Label, r.Incompatible); err != nil {
				return nil, err
			}
			if d, ok := dates[r.Digest]; ok {
				return nil, fmt.Errorf("module %s has digest %s at two dates, %s and %s; one schema is one revision", m.Name, r.Digest, d, r.Date)
			}
			dates[r.Digest] = r.Date
			if want := path.Join(BundleYANGDir, m.Name+"@"+r.Date+".yang"); r.File != want {
				return nil, fmt.Errorf("module %s revision %s: file %q, want %q", m.Name, r.Date, r.File, want)
			}
		}
	}
	// An included parser fills a module of ours (module and revision) or
	// is bound to a standard model (binding), never both nor neither.
	for _, inc := range bm.Included {
		ours := inc.Module != "" || inc.Revision != ""
		if ours == (len(inc.Binding) > 0) {
			return nil, fmt.Errorf("included %s: an included parser has a module and revision, or a binding to a standard model, and this one has %s", inc.Parser, map[bool]string{true: "both", false: "neither"}[ours])
		}
		if ours && (inc.Module == "" || !validDate(inc.Revision)) {
			return nil, fmt.Errorf("included %s: module %q revision %q: give both, the revision a date YYYY-MM-DD", inc.Parser, inc.Module, inc.Revision)
		}
		if err := checkPins("included "+inc.Parser, inc.Binding); err != nil {
			return nil, err
		}
	}
	for _, v := range bm.Versions {
		if err := checkPins("versions "+v.Dir, v.Standard); err != nil {
			return nil, err
		}
	}
	return &bm, nil
}

// revisionRefRe matches a revision named as <module>@<date>.
var revisionRefRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*@[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// splitRevisionRef splits <module>@<date>.
func splitRevisionRef(ref string) (string, string) {
	i := strings.LastIndex(ref, "@")
	return ref[:i], ref[i+1:]
}

var (
	digestRe       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	bundleModuleRe = regexp.MustCompile(`^[a-z0-9_.-]+$`)
)

// oldBundleShape reports whether data is a bundle.yaml of the first bundle
// shape (#458: one module per software version, with submodules).
func oldBundleShape(data []byte) bool {
	var doc struct {
		Included []map[string]any `yaml:"included"`
		Modules  []map[string]any `yaml:"modules"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return false
	}
	for _, inc := range doc.Included {
		if _, ok := inc["submodule"]; ok {
			return true
		}
	}
	for _, m := range doc.Modules {
		if _, ok := m["submodules"]; ok {
			return true
		}
	}
	return false
}

// previousBundle reads plat's previous bundle in prev, or returns nil when
// there is none. Besides its manifest it checks each current module file
// against its digest, so a tampered or corrupt file is never carried
// forward, and that no history date is later than the export date allows:
// the export date plus one day per revision the module has in the history
// (an export dates its new revisions on consecutive days from the export
// date, so a module's own dates can run that far ahead, and no further).
func previousBundle(prev fs.FS, plat *Platform, libraryID, exportDate string) (*bundleManifest, error) {
	if prev == nil {
		return nil, nil
	}
	p := path.Join(plat.Dir, BundleFile)
	data, err := fs.ReadFile(prev, p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("previous bundle %s: %w", p, err)
	}
	bm, err := parseBundleManifest(data)
	if err != nil {
		return nil, fmt.Errorf("previous bundle %s: %w", p, err)
	}
	if bm.LibraryID != libraryID {
		return nil, fmt.Errorf("previous bundle %s is of library %s, not this library (%s)", p, bm.LibraryID, libraryID)
	}
	if bm.Platform != plat.Config.Platform {
		return nil, fmt.Errorf("previous bundle %s is of platform %q, not %q", p, bm.Platform, plat.Config.Platform)
	}
	for _, m := range bm.Modules {
		for _, r := range m.Revisions {
			fp := path.Join(plat.Dir, r.File)
			text, err := fs.ReadFile(prev, fp)
			if err != nil {
				return nil, fmt.Errorf("previous bundle %s lists %s: %w", p, fp, err)
			}
			line := "\n  revision " + r.Date + ";\n"
			norm := strings.Replace(string(text), line, "", 1)
			sum := sha256.Sum256([]byte(norm))
			if strings.Count(string(text), line) != 1 || "sha256:"+hex.EncodeToString(sum[:]) != r.Digest {
				return nil, fmt.Errorf("previous bundle %s: %s doesn't match its digest %s: it was changed after it was published, so it won't be carried forward. Restore it from the published bundle", p, fp, r.Digest)
			}
		}
	}
	h := historyOf(bm)
	for module, dates := range h {
		t, _ := time.Parse(time.DateOnly, exportDate)
		limit := t.AddDate(0, 0, len(dates)).Format(time.DateOnly)
		for d := range dates {
			if d > limit {
				return nil, fmt.Errorf("previous bundle %s: %s@%s is later than this export (%s) allows (%s): check the clock, or the bundle there", p, module, d, exportDate, limit)
			}
		}
	}
	return bm, nil
}

// PreviousBundleFiles lists the files of the previous bundle of the
// platform folder platformDir in prev (the output folder), relative to its
// bundle folder and sorted: the files its bundle.yaml lists (each included
// parser's template, each module revision's yang/<module>@<date>.yang and
// each version list) and bundle.yaml. These, and no other file, are what
// replacing the bundle may remove. It returns nil when there is no
// bundle.yaml, and an error when bundle.yaml can't be read or lists a path
// that isn't a bundle file.
func PreviousBundleFiles(prev fs.FS, platformDir string) ([]string, error) {
	p := path.Join(platformDir, BundleFile)
	data, err := fs.ReadFile(prev, p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("previous bundle %s: %w", p, err)
	}
	bm, err := parseBundleManifest(data)
	if err != nil {
		return nil, fmt.Errorf("previous bundle %s: %w", p, err)
	}
	set := map[string]bool{BundleFile: true}
	for _, inc := range bm.Included {
		set[inc.Template] = true
	}
	for _, m := range bm.Modules {
		for _, r := range m.Revisions {
			set[r.File] = true
		}
	}
	for _, v := range bm.Versions {
		set[v.List] = true
	}
	files := make([]string, 0, len(set))
	for f := range set {
		if !IsBundleFile(f) {
			return nil, fmt.Errorf("previous bundle %s lists %q, which isn't a file of a schema bundle", p, f)
		}
		files = append(files, f)
	}
	sort.Strings(files)
	return files, nil
}

// bundleFileRe matches the paths a bundle folder holds, relative to it.
var bundleFileRe = regexp.MustCompile(`^(` + BundleFile + `|` + BundleYANGDir + `/[a-z0-9_.-]+@[0-9]{4}-[0-9]{2}-[0-9]{2}\.yang|` + BundleVersions + `/[a-z0-9-]+\.json|` + BundleTemplates + `/[a-z0-9-]+/[a-z0-9-]+/[a-z0-9-]+\.ttp)$`)

// IsBundleFile reports whether rel, a slash-separated path relative to a
// bundle folder, is a file ExportBundle writes there: bundle.yaml,
// yang/<module>@<date>.yang, versions/<software_version>.json or
// templates/<platform>/<software_version>/<command_stem>.ttp.
func IsBundleFile(rel string) bool { return bundleFileRe.MatchString(rel) }

// firstPlatformDir names a platform folder of the library, for a hint.
func (l *Library) firstPlatformDir() string {
	if len(l.Platforms) == 0 {
		return "<platform>"
	}
	return l.Platforms[0].Dir
}

// recordedProblems checks the dates schema.yaml records for a module's
// revisions against each other and against the previous bundle (hist, its
// history of the module, and current, its current revisions by digest):
// the library's records are the module's dates, and the previous bundle
// stays a check. Two revisions recorded on one day, or a record the
// previous bundle disagrees with, is a problem naming both.
func recordedProblems(plat *Platform, groups []*revisionGroup, module string, records map[int]Publication, hist, current map[string]string) []parser.Problem {
	var out []parser.Problem
	stem := strings.TrimPrefix(module, parser.CleanName(plat.Config.Platform)+"-")
	file := path.Join(plat.Dir, CommandsDir, stem, RevisionsFile)
	// Same-day clashes across every record of the command, its revision
	// used now or not; two numbers with one schema (one bundle revision)
	// are one publication.
	groupOf := map[int]*revisionGroup{}
	for _, g := range groups {
		for n := range g.revisions {
			groupOf[n] = g
		}
	}
	byDate := map[string]int{}
	for _, n := range sortedNumbers(records) {
		d := records[n].Date
		o, seen := byDate[d]
		if !seen {
			byDate[d] = n
			continue
		}
		if groupOf[o] != nil && groupOf[o] == groupOf[n] {
			continue
		}
		out = append(out, parser.Problem{Path: file, Message: fmt.Sprintf("revisions %d and %d of %s are both recorded as published on %s: two revisions of one module are never published on the same day. Point the version lists at one of them, or correct the record", o, n, module, d)})
	}
	for _, g := range groups {
		if g.recorded == "" {
			continue
		}
		if d, ok := current[g.digest]; ok && d != g.recorded {
			out = append(out, parser.Problem{Path: file, Message: fmt.Sprintf("%s records revision %d of %s as published on %s, but the previous bundle (bundle.yaml) published that schema on %s: the library's record and the previous bundle disagree. Export to the bundle the record came from, or correct the record", RevisionsFile, g.recordedBy, module, g.recorded, d)})
			continue
		}
		if d, ok := hist[g.recorded]; ok && d != g.digest {
			out = append(out, parser.Problem{Path: file, Message: fmt.Sprintf("%s records revision %d of %s as published on %s, but the previous bundle (bundle.yaml) published another schema of %s on that day (%s): the library's record and the previous bundle disagree. Export to the bundle the record came from, or correct the record", RevisionsFile, g.recordedBy, module, g.recorded, module, d)})
		}
	}
	return out
}

// commandRecords are every publication record of a module's command
// (schema.yaml), by revision number, whether a version list names the
// revision now or not.
func commandRecords(lib *Library, plat *Platform, module string) map[int]Publication {
	stem := strings.TrimPrefix(module, parser.CleanName(plat.Config.Platform)+"-")
	c := lib.asm.commands[plat.Dir+"/"+stem]
	if c == nil || c.revisions == nil {
		return nil
	}
	return c.revisions.Revisions
}

// publications are the publication records of a module's revisions this
// export gives something new: each draft revision it publishes (its date,
// sha256, based_on and label), and each published revision that had no
// label (its record as it is, with the label).
func (m *moduleLabels) publications() []PublicationRecord {
	if m.cmd == nil {
		return nil
	}
	var out []PublicationRecord
	for _, n := range m.nodes {
		for _, r := range sortedNumbers(n.numbers) {
			rec, recorded := m.records[r]
			switch {
			case recorded && rec.Label == "" && n.label != "":
				out = append(out, PublicationRecord{Path: path.Join(m.cmd.dir, RevisionsFile), Revision: r, Module: m.module,
					Date: rec.Date, SHA256: rec.SHA256, BasedOn: rec.BasedOn, Label: n.label, Incompatible: n.incompatible})
			case !recorded && n.group != nil:
				data, err := fs.ReadFile(m.fsys, fmt.Sprintf("%s/%s/%d.yang", m.cmd.dir, SchemaDir, r))
				if err != nil {
					continue
				}
				sum := sha256.Sum256(data)
				out = append(out, PublicationRecord{Path: path.Join(m.cmd.dir, RevisionsFile), Revision: r, Module: m.module,
					Date: n.date, SHA256: hex.EncodeToString(sum[:]), BasedOn: m.drafts[r].BasedOn, Label: n.label, Incompatible: n.incompatible})
			}
		}
	}
	return out
}

// PublicationFiles returns the schema.yaml files that record pubs (a
// passed export's BundleResult.Publications) in the library at the root of
// fsys, for the caller to write: each command's schema.yaml with the new
// records added. It never overwrites a record: one schema.yaml has
// already, with another date or sha256, is an error, and so is a revision
// whose file has changed since the export (its sha256 no longer matches).
// A record it has already, alike, is left as it is; a schema.yaml with
// nothing new isn't returned. After the write, changing a recorded
// revision's file is a load error.
func PublicationFiles(fsys fs.FS, pubs []PublicationRecord) ([]File, error) {
	byPath := map[string][]PublicationRecord{}
	for _, p := range pubs {
		byPath[p.Path] = append(byPath[p.Path], p)
	}
	var out []File
	for _, file := range sortedNames(byPath) {
		if path.Base(file) != RevisionsFile || path.Base(path.Dir(path.Dir(file))) != CommandsDir {
			return nil, fmt.Errorf("%s: not a command's %s", file, RevisionsFile)
		}
		rc := &RevisionsConfig{}
		data, err := fs.ReadFile(fsys, file)
		switch {
		case err == nil:
			if rc, err = ParseRevisionsConfig(data); err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
		if rc.Revisions == nil {
			rc.Revisions = map[int]Publication{}
		}
		changed := false
		for _, p := range byPath[file] {
			rev := fmt.Sprintf("%s/%s/%d.yang", path.Dir(file), SchemaDir, p.Revision)
			cur, err := fs.ReadFile(fsys, rev)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", rev, err)
			}
			if sum := sha256.Sum256(cur); hex.EncodeToString(sum[:]) != p.SHA256 {
				return nil, fmt.Errorf("%s has changed since the export, so its publication isn't recorded: export again", rev)
			}
			basedOn := p.BasedOn
			if d, ok := rc.Drafts[p.Revision]; ok && basedOn == 0 {
				basedOn = d.BasedOn
			}
			rec := Publication{BasedOn: basedOn, Date: p.Date, Incompatible: p.Incompatible, Label: p.Label, SHA256: p.SHA256}
			if have, ok := rc.Revisions[p.Revision]; ok {
				switch {
				case have.Date != rec.Date || have.SHA256 != rec.SHA256:
					return nil, fmt.Errorf("%s: revisions.%d is recorded already (%s, sha256 %s), and a record is never overwritten", file, p.Revision, have.Date, have.SHA256)
				case have.Label == "" && rec.Label != "":
					// A revision published before labels: its label is
					// added, and nothing else changes.
					have.Label, have.Incompatible = rec.Label, rec.Incompatible
					rc.Revisions[p.Revision] = have
					changed = true
				case have.Label != rec.Label || have.Incompatible != rec.Incompatible:
					return nil, fmt.Errorf("%s: revisions.%d is recorded already as %s, and a record is never overwritten", file, p.Revision, describeLabel(labelInfo{have.Label, have.Incompatible}))
				}
				continue
			}
			rc.Revisions[p.Revision] = rec
			delete(rc.Drafts, p.Revision)
			if len(rc.Drafts) == 0 {
				rc.Drafts = nil
			}
			changed = true
		}
		if !changed {
			continue
		}
		enc, err := encodeYAML(rc)
		if err != nil {
			return nil, err
		}
		if _, err := ParseRevisionsConfig(enc); err != nil {
			return nil, fmt.Errorf("internal error: %s doesn't read back: %w", file, err)
		}
		out = append(out, File{Path: file, Data: enc})
	}
	return out, nil
}

// stdModule is a standard module a bound parser of a bundle pins: its pin,
// the parser that pinned it first, its text (read, never exported), its
// namespace, for a submodule the module it belongs to, whether it
// implements anything (RFC 8525: else it is import-only), and the modules
// its deviations target.
type stdModule struct {
	pin        parser.StandardModule
	by         string
	text       []byte
	namespace  string
	belongsTo  string
	implements bool
	deviates   []string
}

// implementing are the top-level statements that make a module
// implemented rather than import-only (RFC 8525 5.6).
var implementing = map[string]bool{"container": true, "list": true, "leaf": true, "leaf-list": true, "choice": true,
	"anydata": true, "anyxml": true, "uses": true, "augment": true, "rpc": true, "notification": true, "deviation": true}

// moduleHeader reads a standard module's header: its namespace, or a
// submodule's belongs-to, whether it implements anything, and the modules
// its deviations target (by their prefixes).
func moduleHeader(text []byte, m parser.StandardModule) (stdModule, error) {
	var out stdModule
	stmts, err := goyang.Parse(string(text), m.File())
	if err != nil || len(stmts) != 1 {
		return out, fmt.Errorf("%s doesn't parse as one YANG module: %v", m.File(), err)
	}
	prefixes := map[string]string{} // prefix -> module
	var devPaths []string
	for _, s := range stmts[0].SubStatements() {
		switch s.Keyword {
		case "namespace":
			out.namespace = s.Argument
		case "prefix":
			prefixes[s.Argument] = m.Name
		case "belongs-to":
			out.belongsTo = s.Argument
			for _, p := range s.SubStatements() {
				if p.Keyword == "prefix" {
					prefixes[p.Argument] = s.Argument
				}
			}
		case "import":
			for _, p := range s.SubStatements() {
				if p.Keyword == "prefix" {
					prefixes[p.Argument] = s.Argument
				}
			}
		case "deviation":
			devPaths = append(devPaths, s.Argument)
		}
		if implementing[s.Keyword] {
			out.implements = true
		}
	}
	for _, dp := range devPaths {
		first, _, _ := strings.Cut(strings.TrimPrefix(dp, "/"), "/")
		prefix, _, ok := strings.Cut(first, ":")
		if target := prefixes[prefix]; ok && target != "" && !slices.Contains(out.deviates, target) {
			out.deviates = append(out.deviates, target)
		}
	}
	if stmts[0].Keyword == "module" && out.namespace == "" {
		return out, fmt.Errorf("%s has no namespace", m.File())
	}
	return out, nil
}

// checkPins checks the standard modules a bundle.yaml entry names: each a
// module name, a revision date and a sha256.
func checkPins(where string, pins []BundleVersionModule) error {
	for _, p := range pins {
		if !yangIdentRe.MatchString(p.Name) || !validDate(p.Revision) || !sha256Re.MatchString(p.SHA256) {
			return fmt.Errorf("%s: standard module %q revision %q sha256 %q: give a module name, a revision date YYYY-MM-DD and 64 lowercase hex digits", where, p.Name, p.Revision, p.SHA256)
		}
	}
	return nil
}
