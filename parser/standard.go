package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing/fstest"

	goyang "github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp"
	pubyang "github.com/roc-ops/gottp/yang"
)

// Gate 2 rule ids of a parser bound to a standard YANG model
// (Manifest.Binding). Each is a failure of the parser as a whole, as
// RuleSchemaModule is: with any, gate 2 doesn't validate the samples.
const (
	// RuleStandardModuleMissing: no module folder holds a pinned module
	// at all (in any revision).
	RuleStandardModuleMissing = "standard-module-missing"
	// RuleStandardModuleRevision: a module folder holds the pinned module
	// only in another revision, a file's latest revision isn't the one
	// its name and the binding say, or an import or include names a
	// revision-date other than the pinned revision.
	RuleStandardModuleRevision = "standard-module-revision"
	// RuleStandardModuleDigest: the pinned module's file is there, but no
	// copy of it has the pinned SHA-256.
	RuleStandardModuleDigest = "standard-module-digest"
	// RuleStandardModuleUnpinned: a pinned module imports or includes a
	// module the binding doesn't pin. Nothing is found by name alone.
	RuleStandardModuleUnpinned = "standard-module-unpinned"
	// RuleStandardModule: the pinned modules don't make a schema context
	// (a module doesn't parse, or the context doesn't build).
	RuleStandardModule = "standard-module"
)

// StandardModule is one module of a parser's binding to a standard YANG
// model: a module (or submodule) pinned by name, revision and the SHA-256
// of its file's bytes. Its file is "<name>@<revision>.yang" in a module
// folder (Parser.StandardModules). The fields are declared in sorted
// order, so a written binding has sorted keys.
type StandardModule struct {
	Name     string `yaml:"name" json:"name"`
	Revision string `yaml:"revision" json:"revision"`
	// SHA256 is 64 lowercase hex digits.
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// File is the module's file name in a module folder.
func (m StandardModule) File() string { return m.Name + "@" + m.Revision + ".yang" }

func (m StandardModule) String() string { return m.Name + "@" + m.Revision }

var (
	moduleNameRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	bindingRevisionRe = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])$`)
	sha256HexRe       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidateBinding checks a binding's modules, naming each problem at at:
// each has a YANG identifier for a name, a revision date and a SHA-256,
// and no module is pinned twice (a schema context holds one revision of
// each module). A nil binding is valid; an empty one written out is not.
func ValidateBinding(at string, b []StandardModule) error {
	if b != nil && len(b) == 0 {
		return fmt.Errorf("%s is empty: a binding pins at least one module (or leave it out)", at)
	}
	seen := map[string]bool{}
	for i, m := range b {
		where := fmt.Sprintf("%s[%d]", at, i)
		switch {
		case !moduleNameRe.MatchString(m.Name):
			return fmt.Errorf("%s.name %q is missing or not a YANG identifier", where, m.Name)
		case !bindingRevisionRe.MatchString(m.Revision):
			return fmt.Errorf("%s.revision %q for module %s is missing or not a revision date (YYYY-MM-DD): every module is pinned by revision", where, m.Revision, m.Name)
		case !sha256HexRe.MatchString(m.SHA256):
			return fmt.Errorf("%s.sha256 %q for module %s is missing or not 64 lowercase hex digits: every module is pinned by sha256", where, m.SHA256, m.Name)
		case seen[m.Name]:
			return fmt.Errorf("%s: module %s is pinned twice; a schema context holds exactly one revision of each module", where, m.Name)
		}
		seen[m.Name] = true
	}
	return nil
}

// SortedBinding returns b sorted by module name.
func SortedBinding(b []StandardModule) []StandardModule {
	out := append([]StandardModule(nil), b...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SameBinding reports whether two bindings pin the same modules, in any
// order.
func SameBinding(a, b []StandardModule) bool {
	if len(a) != len(b) {
		return false
	}
	sa, sb := SortedBinding(a), SortedBinding(b)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

// BindingText is a binding written one module per line, sorted by name:
// "<name>@<revision> <sha256>". Its TemplateDigest is what a sample's
// added_with and approved_with record as the schema_digest of a bound
// parser.
func BindingText(b []StandardModule) []byte {
	var sb strings.Builder
	for _, m := range SortedBinding(b) {
		sb.WriteString(m.String() + " " + m.SHA256 + "\n")
	}
	return []byte(sb.String())
}

// ModuleSHA256 is the SHA-256 of a module file's bytes, as a binding pins
// it: 64 lowercase hex digits.
func ModuleSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Bound reports whether p is bound to a standard YANG model: its manifest
// has a binding.
func (p *Parser) Bound() bool { return len(p.Manifest.Binding) > 0 }

// ErrBound is returned by InferSchema for a parser bound to a standard
// YANG model: its schema is the model, not one gottp infers.
var ErrBound = errors.New("the parser is bound to a standard YANG model, so it has no schema of its own to infer")

// moduleFile is a pinned module's file as found in a module folder.
type moduleFile struct {
	m    StandardModule
	data []byte
}

// findModule looks for pinned module m in the module folders, in order,
// and returns the first copy with the pinned SHA-256. Otherwise it returns
// the gate 2 rule and message that say why there is none.
func findModule(sources []fs.FS, m StandardModule) ([]byte, string, string) {
	if len(sources) == 0 {
		return nil, RuleStandardModuleMissing, fmt.Sprintf("module %s is pinned by the binding, but no module folder was given to read it from: put %s in the library's yang/ folder, or supply a folder that holds it (--yang-dir)", m, m.File())
	}
	var found []string
	for _, src := range sources {
		data, err := fs.ReadFile(src, m.File())
		if err != nil {
			continue
		}
		sum := ModuleSHA256(data)
		if sum == m.SHA256 {
			return data, "", ""
		}
		found = append(found, sum)
	}
	if len(found) > 0 {
		return nil, RuleStandardModuleDigest, fmt.Sprintf("%s has sha256 %s, but the binding pins %s: this is not the pinned module. Supply the pinned copy, or bind again (gottp schema bind) to pin this one", m.File(), strings.Join(found, " and "), m.SHA256)
	}
	var revs []string
	seen := map[string]bool{}
	for _, src := range sources {
		ents, err := fs.ReadDir(src, ".")
		if err != nil {
			continue
		}
		for _, e := range ents {
			rest, ok := strings.CutPrefix(e.Name(), m.Name+"@")
			if !ok || e.IsDir() {
				continue
			}
			if rev, ok := strings.CutSuffix(rest, ".yang"); ok && !seen[rev] {
				seen[rev] = true
				revs = append(revs, rev)
			}
		}
	}
	if len(revs) > 0 {
		sort.Strings(revs)
		return nil, RuleStandardModuleRevision, fmt.Sprintf("module %s is pinned at revision %s, but the module folders hold only revision %s of it: a module is never used in another revision than the pinned one. Supply %s, or bind again to pin the revision there is", m.Name, m.Revision, strings.Join(revs, ", "), m.File())
	}
	return nil, RuleStandardModuleMissing, fmt.Sprintf("module %s is pinned by the binding, but no module folder holds %s (nor any revision of %s): put it in the library's yang/ folder, or supply a folder that holds it (--yang-dir)", m, m.File(), m.Name)
}

// bindingClosure checks that the pinned modules are a closed set: each
// file holds the module it is named for, at its pinned revision, and
// every module one imports or includes (and a submodule's parent) is
// pinned too, at the revision-date the statement names if any. It
// returns the failures, by rule and message, and the names of the pinned
// modules that are modules, not submodules.
func bindingClosure(files []moduleFile) (failures [][2]string, mains []string) {
	pinned := map[string]StandardModule{}
	for _, f := range files {
		pinned[f.m.Name] = f.m
	}
	for _, f := range files {
		stmts, err := goyang.Parse(string(f.data), f.m.File())
		if err != nil {
			failures = append(failures, [2]string{RuleStandardModule, fmt.Sprintf("%s doesn't parse as YANG: %v", f.m.File(), err)})
			continue
		}
		if len(stmts) != 1 || (stmts[0].Keyword != "module" && stmts[0].Keyword != "submodule") {
			failures = append(failures, [2]string{RuleStandardModule, fmt.Sprintf("%s must hold exactly one module or submodule", f.m.File())})
			continue
		}
		top := stmts[0]
		if top.Argument != f.m.Name {
			failures = append(failures, [2]string{RuleStandardModule, fmt.Sprintf("%s holds %s %s, not %s", f.m.File(), top.Keyword, top.Argument, f.m.Name)})
			continue
		}
		latest := ""
		for _, s := range top.SubStatements() {
			if s.Keyword == "revision" && s.Argument > latest {
				latest = s.Argument
			}
		}
		if latest != f.m.Revision {
			failures = append(failures, [2]string{RuleStandardModuleRevision, fmt.Sprintf("%s's latest revision is %q, not the pinned %s: the file is another revision of %s than its name and the binding say", f.m.File(), latest, f.m.Revision, f.m.Name)})
			continue
		}
		if top.Keyword == "module" {
			mains = append(mains, f.m.Name)
		}
		for _, s := range top.SubStatements() {
			var verb string
			switch s.Keyword {
			case "import":
				verb = "imports"
			case "include":
				verb = "includes"
			case "belongs-to":
				verb = "belongs to"
			default:
				continue
			}
			p, ok := pinned[s.Argument]
			if !ok {
				failures = append(failures, [2]string{RuleStandardModuleUnpinned, fmt.Sprintf("%s %s %s %s, which the binding doesn't pin: every module of the schema context is pinned by revision and sha256, and none is found by name alone. Pin %s (gottp schema bind works the closure out from a module folder)", top.Keyword, f.m.Name, verb, s.Argument, s.Argument)})
				continue
			}
			for _, sub := range s.SubStatements() {
				if sub.Keyword == "revision-date" && sub.Argument != p.Revision {
					failures = append(failures, [2]string{RuleStandardModuleRevision, fmt.Sprintf("%s %s %s %s revision-date %s, but the binding pins revision %s", top.Keyword, f.m.Name, verb, s.Argument, sub.Argument, p.Revision)})
				}
			}
		}
	}
	sort.Strings(mains)
	return failures, mains
}

// prepareStandard sets up gate 2 against the standard model p is bound
// to (Manifest.Binding), in place of a standalone schema: the pinned
// modules are read from p.StandardModules, each checked against its pin,
// their closure checked, and the schema context built through the public
// YANG validation API (package yang) before the template's yang= groups
// are validated against it.
func (r *engineRun) prepareStandard() {
	fail := func(rule, msg string) {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: rule, Message: msg, Validation: &ValidationError{Severity: SeverityError, Message: msg}})
	}
	binding := SortedBinding(r.p.Manifest.Binding)
	var files []moduleFile
	for _, m := range binding {
		data, rule, msg := findModule(r.p.StandardModules, m)
		if rule != "" {
			fail(rule, msg)
			continue
		}
		files = append(files, moduleFile{m, data})
	}
	if len(r.schemaFailures) > 0 {
		return
	}
	failures, mains := bindingClosure(files)
	for _, f := range failures {
		fail(f[0], f[1])
	}
	if len(r.schemaFailures) > 0 {
		return
	}
	mem := fstest.MapFS{}
	mods := make(map[string]string, len(files))
	set := make([]pubyang.Module, 0, len(files))
	for _, f := range files {
		mem[f.m.File()] = &fstest.MapFile{Data: f.data}
		mods[f.m.Name] = string(f.data)
		set = append(set, pubyang.Module{Name: f.m.Name, Revision: f.m.Revision})
	}
	if _, err := pubyang.NewContext(mem, set, nil); err != nil {
		fail(RuleStandardModule, fmt.Sprintf("the pinned modules don't make a schema context: %v", err))
		return
	}
	r.mods = &gottp.YANGModules{Modules: mods}
	r.bindsModule = func(mod string) bool { return containsString(mains, mod) }
	if r.info == nil {
		return
	}
	bound := false
	for _, b := range r.bindings() {
		mod, ok := r.bindable(b.value)
		if ok {
			bound = true
			continue
		}
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: wrongModule(b, mod, fmt.Sprintf("the binding pins the modules %s, and the template can bind only to one of them", strings.Join(mains, ", ")), firstOr(mains, "<module>")), TemplateLine: b.line, TemplateText: r.templateLine(b.line)})
	}
	if !bound && len(r.schemaFailures) == 0 {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("no group binds to a module of the binding (%s): add yang=\"<module>:<path to list>\" to the group whose records it describes", strings.Join(mains, ", "))})
	}
	if bound {
		r.schemaFailures = append(r.schemaFailures, r.uncovered()...)
	}
	if r.p.Manifest.MultiInput() {
		r.schemaFailures = append(r.schemaFailures, r.sharedNames()...)
	}
}

// firstOr returns ss's first string, or def when ss is empty.
func firstOr(ss []string, def string) string {
	if len(ss) == 0 {
		return def
	}
	return ss[0]
}

// bindingList names a binding's modules, "a@r1, b@r2".
func bindingList(b []StandardModule) string {
	var out []string
	for _, m := range SortedBinding(b) {
		out = append(out, m.String())
	}
	return strings.Join(out, ", ")
}

// BindingList names a binding's modules, sorted: "a@r1, b@r2".
func BindingList(b []StandardModule) string { return bindingList(b) }

// ReadStandardModule reads pinned module m from the module folders, in
// order: the first copy with the pinned SHA-256. Its error says why there
// is none (missing, another revision, another SHA-256), as gate 2 does.
func ReadStandardModule(sources []fs.FS, m StandardModule) ([]byte, error) {
	data, rule, msg := findModule(sources, m)
	if rule != "" {
		return nil, errors.New(msg)
	}
	return data, nil
}

// BindingRecord is what a library knows of a bound parser's binding: its
// number in the command's bindings.yaml and, as Known, the digest (as a
// sample record's schema_digest has it) of every binding and schema
// revision the command has now.
type BindingRecord struct {
	Number int
	Known  map[string]bool
}

// BindingDigest is a sample record's schema_digest of a binding.
func BindingDigest(b []StandardModule) string { return TemplateDigest(BindingText(b)) }

// bindingChanged is RuleBindingChanged for sample s: its output was
// approved against a binding no longer in the command (the numbered
// binding was edited in place since), or nil.
func (p *Parser) bindingChanged(s Sample) *Failure {
	rec := p.BindingRecord
	if rec == nil || !p.Bound() || s.Meta.ApprovedWith == nil {
		return nil
	}
	was := s.Meta.ApprovedWith
	if was.SchemaDigest == "" || was.SchemaDigest == BindingDigest(p.Manifest.Binding) {
		return nil
	}
	switch {
	case was.Binding != 0 && was.Binding != rec.Number:
		// Approved against another binding: the version was repointed.
		return nil
	case was.Binding == 0 && rec.Known[was.SchemaDigest]:
		// An approval from before the number was recorded: only a
		// digest the command no longer has at all is caught.
		return nil
	}
	msg := fmt.Sprintf("binding %d (bindings.yaml) has changed since this sample's output was approved: the modules it pins now (%s) aren't the ones the approval was against. A binding number never changes once written, since every software version on it moves with it: put binding %d back as it was, and make the new modules a new binding number (gottp schema bind) for the versions that need them", rec.Number, bindingList(p.Manifest.Binding), rec.Number)
	return &Failure{Rule: RuleBindingChanged, Message: msg, Sample: s.Name}
}
