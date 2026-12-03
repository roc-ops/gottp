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
	"sort"
	"strings"
	"time"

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
	YANGLibraryFile = "yang-library.json"
	BundleYANGDir   = "yang"
	BundleTemplates = "templates"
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
	// Now is the export time. Its date (UTC) is a module's revision when a
	// command was added or removed since the previous bundle, or the
	// module's namespace changed; it is the only use of a clock. Required.
	Now time.Time
	// Previous is the folder the bundles go to, or nil. A previous bundle
	// of a platform there (<platform>/bundle.yaml) is what removed commands
	// are found against.
	Previous fs.FS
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
	// file (and line): a construct the submodule transform can't carry, a
	// name collision, a template whose bindings can't be rewritten.
	Problems []parser.Problem `json:"problems"`
	// Proof holds the check of each included parser against its bundle,
	// sorted by parser: every sample re-run with the rewritten template,
	// gate 2 against the bundle module and the exact compare. Empty when
	// a problem stopped the build.
	Proof []*parser.CheckResult `json:"proof"`
	// Guard is the sample guard's result over the files, when the bundles
	// were proved.
	Guard *guard.Result `json:"guard,omitempty"`
	// Files are the files to write, relative to the output folder
	// (<platform>/...), sorted by path; nil unless Passed.
	Files []File `json:"-"`
}

// BundlePlatform is one platform's schema bundle.
type BundlePlatform struct {
	// Dir is the platform folder, and the bundle's folder.
	Dir           string `json:"dir"`
	Platform      string `json:"platform"`
	NamespaceBase string `json:"namespace_base"`
	// Modules are sorted by name.
	Modules []BundleModule `json:"modules"`
	// Included and Skipped are sorted by parser.
	Included []BundleParser  `json:"included"`
	Skipped  []BundleSkipped `json:"skipped"`
}

// BundleModule is one module of a bundle: one software version.
type BundleModule struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	// Revision is the latest of its submodules' revisions, or the export
	// date when a command was added or removed since the previous bundle's
	// module or its namespace changed, and never earlier than the previous
	// bundle's revision of the module.
	Revision string `json:"revision"`
	// Removed are the submodules the previous bundle's module had and this
	// one hasn't, sorted.
	Removed    []string          `json:"removed"`
	Submodules []BundleSubmodule `json:"submodules"`
}

// BundleSubmodule is a submodule of a bundle module: one parser.
type BundleSubmodule struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

// BundleParser is a parser included in a bundle. Its fields are declared
// in sorted order, so bundle.yaml has sorted keys.
type BundleParser struct {
	// Inputs is a multi-input parser's inputs: each input name its
	// template routes with input= mapped to the full command whose
	// captured output a consumer feeds it. Nil for a single-command
	// parser, whose entry is then exactly as before.
	Inputs map[string]string `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Module string            `json:"module" yaml:"module"`
	// Name is a multi-input parser's name (its manifest's name); empty for
	// a single-command parser.
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
	Parser    string `json:"parser" yaml:"parser"`
	Submodule string `json:"submodule" yaml:"submodule"`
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
	FormatVersion int                    `yaml:"format_version"`
	GottpVersion  string                 `yaml:"gottp_version"`
	Included      []BundleParser         `yaml:"included"`
	LibraryDigest string                 `yaml:"library_digest"`
	LibraryID     string                 `yaml:"library_id"`
	Modules       []bundleManifestModule `yaml:"modules"`
	NamespaceBase string                 `yaml:"namespace_base"`
	Platform      string                 `yaml:"platform"`
	Skipped       []BundleSkipped        `yaml:"skipped"`
}

type bundleManifestModule struct {
	Name       string            `yaml:"name"`
	Namespace  string            `yaml:"namespace"`
	Revision   string            `yaml:"revision"`
	Submodules []BundleSubmodule `yaml:"submodules"`
}

// ExportBundle is a person step (PersonSteps): never offer it over MCP.
//
// ExportBundle builds a schema bundle for each platform of opts.Platforms
// from the library at the root of fsys, which must load cleanly. A bundle
// has one YANG module per software version, "<platform>-<software_version>"
// with namespace "<base>:<platform>:<software_version>" and the module name
// as its prefix, holding one submodule per parser,
// "<module>-<command_stem>" (a multi-input parser is one submodule, as a
// single-command parser is). The bundle folder <platform>/ holds yang/ (the
// modules and submodules), templates/<platform>/<software_version>/
// <command_stem>.ttp (each template with only yang= rewritten to name the
// bundle module), yang-library.json (RFC 8525) and bundle.yaml (the gottp
// version, library id and digest, base namespace, and the parsers included
// and skipped). A parser with no schema.yang, or whose software version is
// unknown, is skipped and listed, not failed.
//
// Each submodule is its parser's standalone schema with the container
// <command_stem> it already has reused as it is, so a data path is the same
// in both; typedef, grouping and identity names get the prefix
// "<command_stem>-", references follow, imports are carried over and
// merged into the module. Anything the transform can't carry, a name
// collision after cleanup, and a template whose bindings can't be
// rewritten are problems naming the file.
//
// Before returning any file it proves every bundle: each included sample
// is re-run with its rewritten template against the bundle, and gate 2 and
// the exact compare must pass (parser.CheckBundle). Then the sample guard
// runs over every file (guard.CheckFiles). On a problem or a failed proof
// it returns no file and Passed is false; on a guard block it returns no
// file, the result with its Guard, and a *guard.Blocked error. The same
// library and options always give the same bytes. It reads the library once
// and never writes.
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

	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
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
		Platforms: []BundlePlatform{}, Problems: []parser.Problem{}, Proof: []*parser.CheckResult{},
	}
	type proofJob struct {
		p *parser.Parser
		b parser.BundleSchema
	}
	var jobs []proofJob
	var files []File
	var outgoing []guard.Outgoing
	for _, plat := range plats {
		prev, err := previousBundle(opts.Previous, plat, lib.Config.ID)
		if err != nil {
			return nil, err
		}
		b := buildBundle(lib, plat, opts, exportDate, digest, prev, res)
		if b == nil {
			continue
		}
		files = append(files, b.files...)
		outgoing = append(outgoing, b.outgoing...)
		for _, inc := range b.parsers {
			jobs = append(jobs, proofJob{inc.p, inc.schema})
		}
	}
	sort.SliceStable(res.Problems, func(i, j int) bool { return res.Problems[i].Path < res.Problems[j].Path })
	if len(res.Problems) > 0 {
		return res, nil
	}

	passed := true
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].p.Dir < jobs[j].p.Dir })
	for _, j := range jobs {
		cr, err := j.p.CheckBundle(j.b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", j.p.Dir, err)
		}
		cr.SetLibrary(lib.Config.ID, digest)
		res.Proof = append(res.Proof, cr)
		passed = passed && cr.Passed
	}
	if !passed {
		return res, nil
	}

	gres, err := guard.CheckFiles(snap, outgoing)
	if gres != nil {
		gres.SetLibrary(lib.Config.ID, digest)
		res.Guard = gres
	}
	if err != nil {
		return res, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	res.Files = files
	res.Passed = true
	return res, nil
}

// rebindTemplate and tamperSubmodule are the template rewrite and a step
// after the submodule transform. Tests replace them with deliberately
// broken ones to show the proof catches a broken rewrite; nothing else
// changes them.
var (
	rebindTemplate  = parser.RebindTemplate
	tamperSubmodule = func(text []byte) []byte { return text }
)

// includedParser is a parser in a bundle with what its proof needs.
type includedParser struct {
	p      *parser.Parser
	schema parser.BundleSchema
}

// builtBundle is one platform's bundle before the proof.
type builtBundle struct {
	files    []File
	outgoing []guard.Outgoing
	parsers  []includedParser
}

// buildBundle builds plat's bundle, recording it (and any problem) in res.
// It returns nil when a problem stopped it.
func buildBundle(lib *Library, plat *Platform, opts BundleOptions, exportDate, digest string, prev *bundleManifest, res *BundleResult) *builtBundle {
	base := opts.NamespaceBase
	if base == "" {
		base = plat.NamespaceBase(lib.Config)
	}
	bp := BundlePlatform{Dir: plat.Dir, Platform: plat.Config.Platform, NamespaceBase: base,
		Modules: []BundleModule{}, Included: []BundleParser{}, Skipped: []BundleSkipped{}}
	before := len(res.Problems)
	problem := func(p, format string, args ...any) {
		res.Problems = append(res.Problems, parser.Problem{Path: p, Message: fmt.Sprintf(format, args...)})
	}

	// The parsers of each software version folder that the bundle holds.
	byVersion := map[string][]*parser.Parser{}
	for _, p := range lib.Parsers {
		if !strings.HasPrefix(p.Dir, plat.Dir+"/") {
			continue
		}
		switch {
		case p.Manifest.SoftwareVersion == "unknown":
			bp.Skipped = append(bp.Skipped, BundleSkipped{Parser: p.Dir, Reason: SkipUnknownVersion})
		case p.Schema == nil:
			bp.Skipped = append(bp.Skipped, BundleSkipped{Parser: p.Dir, Reason: SkipNoSchema})
		default:
			v := path.Dir(p.Dir)
			byVersion[v] = append(byVersion[v], p)
		}
	}
	versions := make([]string, 0, len(byVersion))
	for v := range byVersion {
		versions = append(versions, v)
	}
	sort.Strings(versions)

	prevModules := map[string]bundleManifestModule{}
	if prev != nil {
		for _, m := range prev.Modules {
			prevModules[m.Name] = m
		}
	}

	out := &builtBundle{}
	names := map[string]string{} // YANG name -> the manifest that gave it
	claim := func(name, at string) bool {
		if !yangIdentRe.MatchString(name) {
			problem(at, "the bundle name %q is not a YANG identifier (a YANG identifier starts with a letter or underscore)", name)
			return false
		}
		if other, ok := names[name]; ok {
			problem(at, "collision after cleanup: the bundle name %q is also the name for %s", name, other)
			return false
		}
		names[name] = at
		return true
	}
	type moduleBuild struct {
		mod     BundleModule
		subs    []*submodule
		parsers []*parser.Parser
		tmpls   [][]byte
	}
	var builds []*moduleBuild
	for _, v := range versions {
		ps := byVersion[v]
		first := ps[0]
		module := parser.CleanName(first.Manifest.Platform) + "-" + parser.CleanName(first.Manifest.SoftwareVersion)
		namespace := base + ":" + parser.CleanName(first.Manifest.Platform) + ":" + parser.CleanName(first.Manifest.SoftwareVersion)
		mb := &moduleBuild{mod: BundleModule{Name: module, Namespace: namespace, Removed: []string{}, Submodules: []BundleSubmodule{}}}
		claim(module, v)
		type namedAt struct{ file, loc string }
		topNames := map[string]namedAt{} // module-wide names -> where
		type subNames struct {
			file  string
			names []definedName
		}
		var allNames []subNames
		for _, p := range ps {
			at := path.Join(p.Dir, parser.ManifestFile)
			name := module + "-" + p.Manifest.CommandStem
			if !claim(name, at) {
				continue
			}
			schemaPath := path.Join(p.Dir, parser.SchemaFile)
			sub, probs := toSubmodule(schemaPath, p.Schema, p.Manifest.CommandStem, module, name)
			if len(probs) > 0 {
				res.Problems = append(res.Problems, probs...)
				continue
			}
			sub.text = tamperSubmodule(sub.text)
			for _, n := range sub.names {
				if n.top {
					if _, ok := topNames[n.name]; !ok {
						topNames[n.name] = namedAt{schemaPath, n.loc}
					}
				}
			}
			allNames = append(allNames, subNames{schemaPath, sub.names})
			tmpl, err := rebindTemplate(p.Template, sub.standalone, module)
			if err != nil {
				problem(path.Join(p.Dir, parser.TemplateFile), "%v", err)
				continue
			}
			mb.subs = append(mb.subs, sub)
			mb.parsers = append(mb.parsers, p)
			mb.tmpls = append(mb.tmpls, tmpl)
		}
		// A renamed typedef, grouping or identity, at any depth, may not
		// share a name of its kind with a module-wide one of another
		// schema (RFC 7950 6.2.1: a nested definition can't shadow one at a
		// higher scope).
		for _, sn := range allNames {
			for _, n := range sn.names {
				if other, ok := topNames[n.name]; ok && other.file != sn.file {
					problem(sn.file, "%s: collision after renaming: %s is also defined by %s %s", n.loc, n.name, other.file, other.loc)
				}
			}
		}
		builds = append(builds, mb)
	}
	if len(res.Problems) > before {
		return nil
	}

	var yangFiles []File
	type libModule struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Revision  string            `json:"revision"`
		Submodule []BundleSubmodule `json:"submodule,omitempty"`
	}
	type importOnly struct {
		Name     string `json:"name"`
		Revision string `json:"revision"`
	}
	var libModules []libModule
	var importOnlyModules []importOnly
	importSeen := map[[2]string]bool{}
	var manifestModules []bundleManifestModule
	for _, mb := range builds {
		module := mb.mod.Name
		// Revisions: the latest submodule's; the export date when a
		// command was added or removed since the previous bundle's module,
		// or its namespace changed; never before the previous bundle's.
		rev := ""
		current := map[string]bool{}
		for _, s := range mb.subs {
			if s.revision > rev {
				rev = s.revision
			}
			current[s.name] = true
			mb.mod.Submodules = append(mb.mod.Submodules, BundleSubmodule{Name: s.name, Revision: s.revision})
		}
		if pm, ok := prevModules[module]; ok {
			had := map[string]bool{}
			for _, ps := range pm.Submodules {
				had[ps.Name] = true
				if !current[ps.Name] {
					mb.mod.Removed = append(mb.mod.Removed, ps.Name)
				}
			}
			sort.Strings(mb.mod.Removed)
			added := false
			for n := range current {
				added = added || !had[n]
			}
			changed := len(mb.mod.Removed) > 0 || added || pm.Namespace != mb.mod.Namespace
			if changed && exportDate > rev {
				rev = exportDate
			}
			if pm.Revision > rev {
				rev = pm.Revision
			}
		}
		mb.mod.Revision = rev
		sort.Slice(mb.mod.Submodules, func(i, j int) bool { return mb.mod.Submodules[i].Name < mb.mod.Submodules[j].Name })

		// Imports merged: one per module imported, with one prefix and
		// one revision-date.
		type imp struct{ prefix, rev, at string }
		imports := map[string]imp{}
		prefixes := map[string]string{}
		for i, s := range mb.subs {
			at := path.Join(mb.parsers[i].Dir, parser.SchemaFile)
			for _, is := range s.imports {
				want := imp{prefix: is.sub("prefix").arg, at: at}
				if rd := is.sub("revision-date"); rd != nil {
					want.rev = rd.arg
				}
				if got, ok := imports[is.arg]; ok {
					if got.rev != want.rev {
						problem(at, "%s: import %s with revision-date %q, but %s imports it with %q; the module can import it once", is.loc, is.arg, want.rev, got.at, got.rev)
					}
					continue
				}
				if other, ok := prefixes[want.prefix]; ok && other != is.arg {
					problem(at, "%s: import %s with prefix %q, which %s also uses for module %s; the module can't merge them", is.loc, is.arg, want.prefix, imports[other].at, other)
					continue
				}
				imports[is.arg] = want
				prefixes[want.prefix] = is.arg
			}
		}
		if len(res.Problems) > before {
			return nil
		}
		importNames := make([]string, 0, len(imports))
		for n := range imports {
			importNames = append(importNames, n)
		}
		sort.Strings(importNames)

		var b strings.Builder
		fmt.Fprintf(&b, "module %s {\n", module)
		b.WriteString("  yang-version 1.1;\n")
		fmt.Fprintf(&b, "  namespace %s;\n", quoteYANG(mb.mod.Namespace))
		fmt.Fprintf(&b, "  prefix %s;\n", module)
		if len(importNames) > 0 {
			b.WriteString("\n")
			for _, n := range importNames {
				im := imports[n]
				fmt.Fprintf(&b, "  import %s {\n    prefix %s;\n", n, im.prefix)
				if im.rev != "" {
					fmt.Fprintf(&b, "    revision-date %s;\n", im.rev)
				}
				b.WriteString("  }\n")
				if k := [2]string{n, im.rev}; !importSeen[k] {
					importSeen[k] = true
					importOnlyModules = append(importOnlyModules, importOnly{Name: n, Revision: im.rev})
				}
			}
		}
		b.WriteString("\n")
		for _, s := range mb.mod.Submodules {
			fmt.Fprintf(&b, "  include %s {\n    revision-date %s;\n  }\n", s.Name, s.Revision)
		}
		fmt.Fprintf(&b, "\n  revision %s;\n}\n", rev)

		bundleFiles := map[string]string{module: b.String()}
		yangFiles = append(yangFiles, File{Path: path.Join(plat.Dir, BundleYANGDir, module+".yang"), Data: []byte(b.String())})
		out.outgoing = append(out.outgoing, guard.Outgoing{Path: path.Join(plat.Dir, BundleYANGDir, module+".yang"), Data: []byte(b.String())})
		for i, s := range mb.subs {
			p := mb.parsers[i]
			bundleFiles[s.name] = string(s.text)
			subPath := path.Join(plat.Dir, BundleYANGDir, s.name+".yang")
			yangFiles = append(yangFiles, File{Path: subPath, Data: s.text})
			out.outgoing = append(out.outgoing, guard.Outgoing{Path: subPath, Data: s.text, Sources: []string{path.Join(p.Dir, parser.SchemaFile)}})
			tmplRel := path.Join(BundleTemplates, p.Dir+".ttp")
			tmplPath := path.Join(plat.Dir, tmplRel)
			out.files = append(out.files, File{Path: tmplPath, Data: mb.tmpls[i]})
			out.outgoing = append(out.outgoing, guard.Outgoing{Path: tmplPath, Data: mb.tmpls[i], Sources: []string{path.Join(p.Dir, parser.TemplateFile)}})
			inc := BundleParser{Module: module, Parser: p.Dir, Submodule: s.name, Template: tmplRel}
			if p.Manifest.MultiInput() {
				inc.Name, inc.Inputs = p.Manifest.Name, maps.Clone(p.Manifest.Inputs)
			}
			bp.Included = append(bp.Included, inc)
		}
		for i, s := range mb.subs {
			out.parsers = append(out.parsers, includedParser{p: mb.parsers[i], schema: parser.BundleSchema{Template: mb.tmpls[i], Module: module, Submodule: s.name, Files: bundleFiles}})
		}
		bp.Modules = append(bp.Modules, mb.mod)
		libModules = append(libModules, libModule{Name: module, Namespace: mb.mod.Namespace, Revision: rev, Submodule: mb.mod.Submodules})
		manifestModules = append(manifestModules, bundleManifestModule{Name: module, Namespace: mb.mod.Namespace, Revision: rev, Submodules: mb.mod.Submodules})
	}
	out.files = append(out.files, yangFiles...)
	sort.Slice(bp.Included, func(i, j int) bool { return bp.Included[i].Parser < bp.Included[j].Parser })
	sort.Slice(bp.Skipped, func(i, j int) bool { return bp.Skipped[i].Parser < bp.Skipped[j].Parser })
	sort.Slice(bp.Modules, func(i, j int) bool { return bp.Modules[i].Name < bp.Modules[j].Name })

	// yang-library.json (RFC 8525). Its content-id is the SHA-256 of the
	// YANG files, so it changes exactly when they do.
	sort.Slice(yangFiles, func(i, j int) bool { return yangFiles[i].Path < yangFiles[j].Path })
	h := sha256.New()
	for _, f := range yangFiles {
		h.Write([]byte(path.Base(f.Path)))
		h.Write([]byte{0})
		h.Write(f.Data)
		h.Write([]byte{0})
	}
	if libModules == nil {
		libModules = []libModule{}
	}
	type moduleSet struct {
		ImportOnly []importOnly `json:"import-only-module,omitempty"`
		Module     []libModule  `json:"module"`
		Name       string       `json:"name"`
	}
	type schema struct {
		ModuleSet []string `json:"module-set"`
		Name      string   `json:"name"`
	}
	type datastore struct {
		Name   string `json:"name"`
		Schema string `json:"schema"`
	}
	ylib := struct {
		Library struct {
			ContentID string      `json:"content-id"`
			Datastore []datastore `json:"datastore"`
			ModuleSet []moduleSet `json:"module-set"`
			Schema    []schema    `json:"schema"`
		} `json:"ietf-yang-library:yang-library"`
	}{}
	ylib.Library.ContentID = "sha256:" + hex.EncodeToString(h.Sum(nil))
	ylib.Library.Datastore = []datastore{{Name: "ietf-datastores:operational", Schema: plat.Dir}}
	ylib.Library.ModuleSet = []moduleSet{{ImportOnly: importOnlyModules, Module: libModules, Name: plat.Dir}}
	ylib.Library.Schema = []schema{{ModuleSet: []string{plat.Dir}, Name: plat.Dir}}
	var jb bytes.Buffer
	enc := json.NewEncoder(&jb)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(ylib); err != nil {
		problem(plat.Dir, "yang-library.json: %v", err)
		return nil
	}
	ylPath := path.Join(plat.Dir, YANGLibraryFile)
	out.files = append(out.files, File{Path: ylPath, Data: jb.Bytes()})
	out.outgoing = append(out.outgoing, guard.Outgoing{Path: ylPath, Data: jb.Bytes()})

	if manifestModules == nil {
		manifestModules = []bundleManifestModule{}
	}
	bm := bundleManifest{
		FormatVersion: BundleFormatVersion, GottpVersion: opts.GottpVersion, Included: bp.Included,
		LibraryDigest: digest, LibraryID: lib.Config.ID, Modules: manifestModules,
		NamespaceBase: base, Platform: plat.Config.Platform, Skipped: bp.Skipped,
	}
	sort.Slice(bm.Modules, func(i, j int) bool { return bm.Modules[i].Name < bm.Modules[j].Name })
	data, err := encodeBundleManifest(&bm)
	if err != nil {
		problem(plat.Dir, "%s: %v", BundleFile, err)
		return nil
	}
	bmPath := path.Join(plat.Dir, BundleFile)
	out.files = append(out.files, File{Path: bmPath, Data: data})
	out.outgoing = append(out.outgoing, guard.Outgoing{Path: bmPath, Data: data})

	res.Platforms = append(res.Platforms, bp)
	return out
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
		return nil, err
	}
	if bm.FormatVersion != BundleFormatVersion {
		return nil, fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d)", bm.FormatVersion, BundleFormatVersion)
	}
	for _, m := range bm.Modules {
		if !validDate(m.Revision) {
			return nil, fmt.Errorf("module %s: revision %q is not a date YYYY-MM-DD", m.Name, m.Revision)
		}
	}
	return &bm, nil
}

// previousBundle reads plat's previous bundle in prev, or returns nil when
// there is none.
func previousBundle(prev fs.FS, plat *Platform, libraryID string) (*bundleManifest, error) {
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
	return bm, nil
}

// PreviousBundleFiles lists the files of the previous bundle of the
// platform folder platformDir in prev (the output folder), relative to its
// bundle folder and sorted: the files its bundle.yaml lists (each included
// parser's template, yang/<module>.yang and yang/<submodule>.yang of each
// module) and bundle.yaml and yang-library.json. These, and no other file,
// are what replacing the bundle may remove. It returns nil when there is
// no bundle.yaml, and an error when bundle.yaml can't be read or lists a
// path that isn't a bundle file.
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
	set := map[string]bool{BundleFile: true, YANGLibraryFile: true}
	for _, inc := range bm.Included {
		set[inc.Template] = true
	}
	for _, m := range bm.Modules {
		set[path.Join(BundleYANGDir, m.Name+".yang")] = true
		for _, s := range m.Submodules {
			set[path.Join(BundleYANGDir, s.Name+".yang")] = true
		}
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
var bundleFileRe = regexp.MustCompile(`^(` + BundleFile + `|` + regexp.QuoteMeta(YANGLibraryFile) + `|` + BundleYANGDir + `/[a-z0-9_.-]+\.yang|` + BundleTemplates + `/[a-z0-9-]+/[a-z0-9-]+/[a-z0-9-]+\.ttp)$`)

// IsBundleFile reports whether rel, a slash-separated path relative to a
// bundle folder, is a file ExportBundle writes there: bundle.yaml,
// yang-library.json, yang/<name>.yang or
// templates/<platform>/<software_version>/<command_stem>.ttp.
func IsBundleFile(rel string) bool { return bundleFileRe.MatchString(rel) }

// firstPlatformDir names a platform folder of the library, for a hint.
func (l *Library) firstPlatformDir() string {
	if len(l.Platforms) == 0 {
		return "<platform>"
	}
	return l.Platforms[0].Dir
}
