package yang

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"

	goyang "github.com/openconfig/goyang/pkg/yang"

	iyang "github.com/roc-ops/gottp/internal/yang"
)

// Rule ids (Error.Rule).
const (
	// RuleYANGError: the data breaks the schema.
	RuleYANGError = "yang-error"
	// RuleYANGWarning: validation warned about the data, such as a member
	// the schema doesn't define. A warning is a failure, as in gate 2.
	RuleYANGWarning = "yang-warning"
	// RuleMemberName: a top-level member isn't named "<module>:<node>"
	// with a module of the context.
	RuleMemberName = "member-name"
)

// Module names one module (or submodule) of a module set and its
// revision. Revision is "" only for a module without a revision
// statement.
type Module struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
}

// File is the name the module's file has in the fs.FS NewContext reads:
// "<name>@<revision>.yang", or "<name>.yang" with no revision.
func (m Module) File() string {
	if m.Revision == "" {
		return m.Name + ".yang"
	}
	return m.Name + "@" + m.Revision + ".yang"
}

func (m Module) String() string {
	if m.Revision == "" {
		return m.Name
	}
	return m.Name + "@" + m.Revision
}

// Context is a schema context data is validated against. It is safe for
// concurrent use.
type Context struct {
	modules []Module
	ms      *iyang.ModuleSet
	v       *iyang.Validator
	// roots are the context's modules (not submodules) by name.
	roots map[string]*goyang.Entry
}

// NewContext builds a schema context from the module set modules, read
// from fsys (see the package doc), supporting features. It reads only the
// files the module set names, and nothing outside fsys. A feature no
// module of the set defines is an error naming it.
func NewContext(fsys fs.FS, modules []Module, features []string) (*Context, error) {
	if len(modules) == 0 {
		return nil, errors.New("the module set names no module")
	}
	set := append([]Module(nil), modules...)
	sort.Slice(set, func(i, j int) bool {
		if set[i].Name != set[j].Name {
			return set[i].Name < set[j].Name
		}
		return set[i].Revision < set[j].Revision
	})
	for i := 1; i < len(set); i++ {
		if set[i].Name != set[i-1].Name {
			continue
		}
		if set[i].Revision == set[i-1].Revision {
			return nil, fmt.Errorf("the module set names %s twice", set[i])
		}
		return nil, fmt.Errorf("the module set names two revisions of module %s (%q and %q): a schema context holds exactly one revision of each module", set[i].Name, set[i-1].Revision, set[i].Revision)
	}
	srcs := make([]iyang.Source, 0, len(set))
	var mains []string
	for _, m := range set {
		if m.Name == "" {
			return nil, errors.New("the module set has a module with no name")
		}
		if strings.ContainsAny(m.Name+m.Revision, "/\\") {
			return nil, fmt.Errorf("module %q: a module name or revision holds no path separator", m.String())
		}
		b, err := fs.ReadFile(fsys, m.File())
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("the module set names %s, but there is no %s", m, m.File())
			}
			return nil, fmt.Errorf("module %s: %w", m, err)
		}
		content := string(b)
		kind, err := checkHeader(m, content)
		if err != nil {
			return nil, err
		}
		if kind == "module" {
			mains = append(mains, m.Name)
		}
		srcs = append(srcs, iyang.Source{Name: m.Name, Content: content, Origin: fmt.Sprintf("file '%s'", m.File())})
	}
	ms, unknown, err := iyang.BuildModuleSetFeatures(srcs, features)
	if err != nil {
		return nil, err
	}
	if len(unknown) > 0 {
		q := make([]string, len(unknown))
		for i, n := range unknown {
			q[i] = fmt.Sprintf("%q", n)
		}
		return nil, fmt.Errorf("no module of the module set defines feature %s: a schema context supports only features its modules define", strings.Join(q, ", "))
	}
	c := &Context{modules: set, ms: ms, v: iyang.NewValidator(ms), roots: map[string]*goyang.Entry{}}
	// RFC 7950 7.8.2: instance data has every list key.
	c.v.StrictListKeys = true
	for _, name := range mains {
		if e, ok := ms.GetSchema(name); ok {
			c.roots[name] = e
		}
	}
	return c, nil
}

// checkHeader checks that content is m: a module or submodule called
// m.Name whose latest revision is m.Revision. It returns its keyword,
// "module" or "submodule".
func checkHeader(m Module, content string) (string, error) {
	stmts, err := goyang.Parse(content, m.File())
	if err != nil {
		return "", fmt.Errorf("%s doesn't parse as YANG: %w", m.File(), err)
	}
	if len(stmts) != 1 || (stmts[0].Keyword != "module" && stmts[0].Keyword != "submodule") {
		return "", fmt.Errorf("%s must hold exactly one module or submodule", m.File())
	}
	if stmts[0].Argument != m.Name {
		return "", fmt.Errorf("%s holds %s %s, not %s", m.File(), stmts[0].Keyword, stmts[0].Argument, m.Name)
	}
	latest := ""
	for _, s := range stmts[0].SubStatements() {
		if s.Keyword == "revision" && s.Argument > latest {
			latest = s.Argument
		}
	}
	if latest != m.Revision {
		if latest == "" {
			return "", fmt.Errorf("%s has no revision statement, but the module set names revision %s", m.File(), m.Revision)
		}
		return "", fmt.Errorf("%s's latest revision is %s, not the %q the module set names", m.File(), latest, m.Revision)
	}
	return stmts[0].Keyword, nil
}

// Modules returns the context's module set, sorted by name.
func (c *Context) Modules() []Module {
	return append([]Module(nil), c.modules...)
}

// Error is one failure of a document.
type Error struct {
	// Path is the instance path of the node at fault (see the package
	// doc); "/" for the document itself.
	Path string `json:"path"`
	// Rule is RuleYANGError, RuleYANGWarning or RuleMemberName.
	Rule string `json:"rule"`
	// Message says what is wrong. It can quote values of the document:
	// guard it as the data.
	Message string `json:"message"`
}

func (e Error) Error() string { return e.Path + ": " + e.Message + " (" + e.Rule + ")" }

// Result is the outcome of Validate.
type Result struct {
	// Valid is true when there is no error.
	Valid bool `json:"valid"`
	// Errors are in the order of the modules' names, then of validation.
	Errors []Error `json:"errors"`
}

// Content says which data a document is (RFC 8342), and so which nodes it
// may hold and must hold.
type Content int

const (
	// Operational data (the default): configuration and state, every node
	// of the schema. A mandatory node under config false must be present.
	Operational Content = iota
	// Config is configuration only: a node under config false is an
	// error, and the mandatory nodes, mandatory choices and min-elements
	// under config false don't apply.
	Config
)

// Options are the options of ValidateWith.
type Options struct {
	// Content is which data the document is: Operational (the zero
	// value) or Config.
	Content Content
}

// Validate validates doc, an RFC 7951 JSON document of operational data,
// against c. It is ValidateWith with the zero Options.
func (c *Context) Validate(doc []byte) (*Result, error) {
	return c.ValidateWith(doc, Options{})
}

// ValidateWith validates doc, an RFC 7951 JSON document, against c. The
// error is for a doc that isn't one JSON object, or an unknown Content; a
// document that breaks the schema gives a Result with Valid false.
func (c *Context) ValidateWith(doc []byte, o Options) (*Result, error) {
	if o.Content != Operational && o.Content != Config {
		return nil, fmt.Errorf("unknown content %d: use Operational or Config", o.Content)
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		return nil, fmt.Errorf("the document isn't a JSON object: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the document isn't one JSON object: there is more after it")
	}
	if top == nil {
		return nil, errors.New("the document isn't a JSON object: it is null")
	}

	res := &Result{Errors: []Error{}}
	byModule := map[string]map[string]any{}
	names := make([]string, 0, len(top))
	for k := range top {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		mod, node, ok := strings.Cut(k, ":")
		if !ok || mod == "" || node == "" {
			res.Errors = append(res.Errors, Error{Path: "/" + k, Rule: RuleMemberName, Message: fmt.Sprintf("top-level member %q isn't named <module>:<node>, as RFC 7951 names a top-level node", k)})
			continue
		}
		if c.roots[mod] == nil {
			res.Errors = append(res.Errors, Error{Path: "/" + k, Rule: RuleMemberName, Message: fmt.Sprintf("top-level member %q names module %q, which isn't a module of the schema context", k, mod)})
			continue
		}
		if byModule[mod] == nil {
			byModule[mod] = map[string]any{}
		}
		byModule[mod][node] = top[k]
	}

	mods := make([]string, 0, len(byModule))
	for m := range byModule {
		mods = append(mods, m)
	}
	sort.Strings(mods)
	seen := map[Error]bool{}
	add := func(mod string, errs []*iyang.ValidationError, rule string) {
		for _, e := range errs {
			out := Error{Path: instancePath(mod, e.Path, e.Field), Rule: rule, Message: e.Message}
			if !seen[out] {
				seen[out] = true
				res.Errors = append(res.Errors, out)
			}
		}
	}
	instance := make(map[string]map[string]any, len(byModule))
	for mod, data := range byModule {
		instance[mod] = cook(data).(map[string]any)
	}
	for _, mod := range mods {
		// The whole document is the instance: a leafref's path is
		// resolved against it, whichever module it reaches.
		vr := c.v.ValidateRecordsWith(instance[mod], mod+":", "", iyang.RecordOptions{Config: o.Content == Config, Instance: instance, RFC7951: true})
		add(mod, vr.Errors, RuleYANGError)
		add(mod, vr.Warnings, RuleYANGWarning)
	}
	res.Valid = len(res.Errors) == 0
	return res, nil
}

// instancePath is the instance path of a validation error about field
// of the node at path, a validator path "<module>:" or "<module>:/a/b".
func instancePath(mod, path, field string) string {
	_, rest, _ := strings.Cut(path, ":")
	var segs []string
	for _, s := range strings.Split(rest, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if field != "" {
		segs = append(segs, field)
	}
	if len(segs) == 0 {
		return "/"
	}
	return "/" + mod + ":" + strings.Join(segs, "/")
}
