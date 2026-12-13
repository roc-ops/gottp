package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/smhook"
	"github.com/roc-ops/gottp/internal/tmpllayout"
)

// File is one file an engine operation returns for its caller to write.
type File struct {
	// Path is slash-separated and relative to the root of the fs.FS the
	// parser was loaded from (library-relative in a library).
	Path string
	Data []byte
}

// InferOptions are InferSchema's options.
type InferOptions struct {
	// NamespaceBase is the base of the schema's namespace, such as
	// "urn:gottp:parser": the platform.yaml override, else library.yaml's,
	// else the library default. Required; it must hold no whitespace.
	NamespaceBase string
	// Revision is the schema's revision date, "YYYY-MM-DD". Empty writes
	// no revision statement. When the parser has a schema that differs
	// from the inferred one only in its revision, the existing revision
	// (or its lack of one) is kept, so re-inferring changes nothing.
	Revision string
}

// InferResult is a schema the schema inferrer derived and proved.
type InferResult struct {
	// Module is the schema's module name and Namespace its namespace.
	Module    string
	Namespace string
	// Files are schema.yang and the template with its yang= bindings
	// written, sorted by path. InferSchema writes neither.
	Files []File
	// Schema and Template are the two files' contents.
	Schema   []byte
	Template []byte
}

// InferError is returned when the schema inferrer can't infer a schema for
// a parser, or the schema it inferred doesn't pass gate 2 on every sample.
type InferError struct {
	// Message says what is wrong.
	Message string
	// Failures are the gate 2 failures of the inferred schema, when the
	// proof failed.
	Failures []Failure
}

func (e *InferError) Error() string {
	if len(e.Failures) == 0 {
		return e.Message
	}
	var b strings.Builder
	b.WriteString(e.Message)
	for _, f := range e.Failures {
		b.WriteString("\n  " + f.Rule)
		if f.Sample != "" {
			b.WriteString(" (" + f.Sample + ")")
		}
		b.WriteString(": " + f.Message)
	}
	return b.String()
}

func inferFail(format string, args ...any) error {
	return &InferError{Message: fmt.Sprintf(format, args...)}
}

// SchemaModuleName returns the module name of a parser's schema, as ADR
// 0004 names a command's module: "<platform>-<command_stem>", each part
// cleaned by CleanName (ModuleName). The software version is no part of
// it, so every software version's schema of a command is one module. A
// multi-input parser's command_stem is its name's filename form, so its
// name takes the command stem's place.
func SchemaModuleName(m Manifest) string {
	return ModuleName(m.Platform, m.CommandStem)
}

// SchemaNamespace returns the namespace of a parser's schema, as ADR 0004
// names it: "<base>:<platform>:<command_stem>", each part after the base
// cleaned by CleanName (ModuleNamespace).
func SchemaNamespace(base string, m Manifest) string {
	return ModuleNamespace(base, m.Platform, m.CommandStem)
}

var (
	yangIdentRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	groupNameRe  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)(\*?)$`)
	leafNameRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	revisionRe   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	whitespaceRe = regexp.MustCompile(`\s`)
	// schemaRevisionRe finds the revision statement inferrerYANG writes.
	schemaRevisionRe = regexp.MustCompile(`(?m)^  revision ([0-9]{4}-[0-9]{2}-[0-9]{2});$`)
)

// yangIdent reports whether s can be a YANG 1.1 identifier. (YANG 1.0
// kept names starting with "xml" back; YANG 1.1 doesn't.)
func yangIdent(s string) bool {
	return yangIdentRe.MatchString(s)
}

// InferSchema is the schema inferrer. It derives a standalone schema for p
// from the template and the output of every sample, writes the template's
// yang= bindings, and proves the result: the new template and schema must
// pass gate 2 on every sample. It returns the files and writes nothing.
//
// The schema (see docs/PARSER_LIBRARY.md) holds one config false
// container named after the command stem. Each data group becomes a list
// with no key named after the group, nested groups nested lists. Each
// captured variable becomes a leaf typed from the template alone: to_int
// int64, to_float decimal64, to_list (or joinmatches of numbers) a
// leaf-list, set() of a literal the literal's type (boolean, int64,
// decimal64 or string), IP, IPV6, PREFIX, PREFIXV6 and MAC a local string
// typedef with a pattern when it is the variable's only regex, anything
// else string. A leaf is mandatory when it is in every
// record of its group across every sample. Each outermost data group is
// bound with yang=, and every other yang= is removed. The template is
// otherwise kept byte for byte.
//
// A multi-input parser's schema is inferred the same way, from every
// sample set parsed as a set of captures (each capture under its input's
// name): its one container holds every input's top-level groups. Top-level
// groups of different inputs are never merged: the inferrer refuses a
// template whose top-level groups aren't each routed to exactly one
// declared input with input= (gate 1's input-routing rule), or whose data
// groups of different inputs share a name (gate 2's input-group-name rule).
//
// It fails loudly (an *InferError) on anything it can't describe: a
// template that doesn't compile, no samples, a sample whose parse fails, a
// group with no name or a name that isn't a plain identifier (a path, a
// dynamic name, "**"), a data group inside a void group, a data group
// with nothing to record, a group to_int, a set() whose value it can't
// type, output it can't trace to a group or variable, and a schema that
// doesn't pass gate 2.
func (p *Parser) InferSchema(opts InferOptions) (*InferResult, error) {
	if p.Bound() {
		return nil, &InferError{Message: fmt.Sprintf("%v (%s): its manifest binds it to %s. A parser has its own inferred schema or a binding, never both; remove the binding first to infer one", ErrBound, p.Dir, bindingList(p.Manifest.Binding))}
	}
	if opts.NamespaceBase == "" || whitespaceRe.MatchString(opts.NamespaceBase) {
		return nil, inferFail("the namespace base %q is empty or holds whitespace", opts.NamespaceBase)
	}
	if opts.Revision != "" {
		if _, err := time.Parse(time.DateOnly, opts.Revision); err != nil || !revisionRe.MatchString(opts.Revision) {
			return nil, inferFail("revision %q is not a date YYYY-MM-DD", opts.Revision)
		}
	}
	module := SchemaModuleName(p.Manifest)
	container := CleanName(p.Manifest.CommandStem)
	if !yangIdent(module) || !yangIdent(container) {
		return nil, inferFail("module name %q or container name %q is not a YANG identifier (a YANG identifier starts with a letter or underscore)", module, container)
	}
	if len(p.Samples) == 0 {
		return nil, inferFail("the parser has no samples: the schema inferrer infers from the output of every sample, so it needs at least one")
	}

	// Parse every sample with the template as it is, unvalidated.
	plain := *p
	plain.Schema = nil
	r := plain.prepare()
	if r.compileFailure != nil {
		return nil, inferFail("the template doesn't compile: %s", r.compileFailure.Message)
	}
	if p.Manifest.MultiInput() {
		if err := r.inferRouting(); err != nil {
			return nil, err
		}
	}
	tree, err := buildInferTree(r.info)
	if err != nil {
		return nil, err
	}
	for _, s := range p.Samples {
		out := r.run(s)
		if out.parseFailure != nil {
			return nil, inferFail("sample %s: %s", s.Name, out.parseFailure.Message)
		}
		var data any
		if err := json.Unmarshal(out.output, &data); err != nil {
			return nil, inferFail("sample %s: the output isn't JSON: %v", s.Name, err)
		}
		if err := tree.count(data, "sample "+s.Name); err != nil {
			return nil, err
		}
	}

	tmpl, err := writeBindings(string(p.Template), r.info, module, container)
	if err != nil {
		return nil, err
	}
	namespace := SchemaNamespace(opts.NamespaceBase, p.Manifest)
	schema := keepRevision(p.Schema, opts.Revision, func(rev string) []byte {
		return tree.yang(module, namespace, rev, container)
	})

	// The proof: the new template and schema pass gate 2 on every sample.
	proved := *p
	proved.Template = []byte(tmpl)
	proved.Schema = schema
	g2, err := proved.Gate2()
	if err != nil {
		return nil, err
	}
	if !g2.Passed {
		return nil, &InferError{Message: "the inferred schema doesn't pass gate 2 on every sample", Failures: g2.Failures}
	}

	res := &InferResult{Module: module, Namespace: namespace, Schema: schema, Template: []byte(tmpl)}
	res.Files = []File{
		{Path: p.filePath(SchemaFile), Data: res.Schema},
		{Path: p.filePath(TemplateFile), Data: res.Template},
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })
	return res, nil
}

// inferRouting is the schema inferrer's check of a multi-input parser's
// routing, before it builds any list: every top-level group reads exactly
// one declared input, the template has no <input> tag, and top-level data
// groups of different inputs don't share a name. Otherwise two inputs'
// records could land in one list.
func (r *engineRun) inferRouting() error {
	m := r.p.Manifest
	if len(r.info.compiled.Inputs) > 0 {
		return inferFail("the template has an <input> tag, which adds or reorders a multi-input parser's inputs, so the schema inferrer can't tell which input a group's records come from: remove it (gate 1's %s rule)", RuleInputRouting)
	}
	type first struct {
		input string
		g     *tmplGroup
	}
	seen := map[string]first{}
	for _, g := range r.info.groups {
		v, ok := inputAttr(g.cg)
		if !ok || strings.Contains(v, ",") || m.Inputs[v] == "" {
			return inferFail("top-level group %s (template line %d) isn't routed to exactly one declared input with input= (declared: %s), so the schema inferrer can't tell which input its records come from (gate 1's %s rule)", groupLabel(g.cg), g.tagLine, quoteAll(m.InputNames()), RuleInputRouting)
		}
		if g.void {
			continue
		}
		name := topName(g.cg)
		f, ok := seen[name]
		if !ok {
			seen[name] = first{v, g}
			continue
		}
		if f.input != v {
			return inferFail("top-level groups %s (input=%q, template line %d) and %s (input=%q, template line %d) share the name %q, so the schema inferrer would merge two inputs' records into one list: rename one (gate 2's %s rule)", groupLabel(f.g.cg), f.input, f.g.tagLine, groupLabel(g.cg), v, g.tagLine, name, RuleInputGroupName)
		}
	}
	return nil
}

// filePath returns the path of the parser file name relative to the root
// of the fs.FS p was loaded from.
func (p *Parser) filePath(name string) string {
	if p.Dir == "." || p.Dir == "" {
		return name
	}
	return p.Dir + "/" + name
}

// keepRevision returns render(revision), unless existing is the same
// schema with another revision (or none): then it returns existing, so
// re-inferring a schema that changes only in its revision changes nothing.
func keepRevision(existing []byte, revision string, render func(rev string) []byte) []byte {
	schema := render(revision)
	if existing == nil || bytes.Equal(schema, existing) {
		return schema
	}
	old := ""
	if m := schemaRevisionRe.FindSubmatch(existing); m != nil {
		old = string(m[1])
	}
	if same := render(old); bytes.Equal(same, existing) {
		return same
	}
	return schema
}

// Leaf types the inferrer writes.
const (
	typeString    = "string"
	typeInt64     = "int64"
	typeDecimal64 = "decimal64"
	typeBoolean   = "boolean"
)

// patternTypedefs maps a gottp pattern name to the local string typedef the
// inferrer writes for a value captured with it. Each pattern matches every
// value the gottp pattern of that name can capture.
var patternTypedefs = map[string]struct{ name, pattern string }{
	"IP":       {"ipv4-address", `([0-9]{1,3}\.){3}[0-9]{1,3}`},
	"PREFIX":   {"ipv4-prefix", `([0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}`},
	"IPV6":     {"ipv6-address", `([a-fA-F0-9]{1,4}:|:){1,7}([a-fA-F0-9]{1,4}|:?)`},
	"PREFIXV6": {"ipv6-prefix", `([a-fA-F0-9]{1,4}:|:){1,7}([a-fA-F0-9]{1,4}|:?)/[0-9]{1,3}`},
	"MAC":      {"mac-address", `([0-9a-fA-F]{2}(:|\.|-)){5}[0-9a-fA-F]{2}|([0-9a-fA-F]{4}(:|\.|-)){2}[0-9a-fA-F]{4}`},
}

// regexFunctions are the functions that give a variable a regex to match:
// re() and the named patterns.
var regexFunctions = map[string]bool{
	"re": true, "DIGIT": true, "WORD": true, "PHRASE": true, "ORPHRASE": true, "ROW": true,
	"IP": true, "PREFIX": true, "IPV6": true, "PREFIXV6": true, "MAC": true,
}

// keepsValue lists the functions that never change a captured value's
// text: with only these, a value captured with a pattern still matches it.
var keepsValue = map[string]bool{
	"exclude": true, "notequal": true, "to_list": true, "column": true,
	"_start_": true, "_end_": true, "_exact_": true, "_exact_space_": true,
}

// setKeeps lists the functions a set() variable may also have: they don't
// change the value set() sets.
var setKeeps = map[string]bool{
	"set": true, "_start_": true, "_end_": true, "_exact_": true, "_exact_space_": true,
}

// leafType is what the template says about a variable's values.
type leafType struct {
	// base is typeString, typeInt64, typeDecimal64, typeBoolean, or a
	// typedef name.
	base string
	list bool
}

func (t leafType) String() string {
	if t.list {
		return "leaf-list of " + t.base
	}
	return t.base
}

// varType derives a variable's type from its functions alone. vars are the
// template's variables, which a set() argument can name.
func varType(v *tmplVar, vars map[string]any) (leafType, error) {
	var numeric string
	var regexes []string // the pattern of each regex function
	var list, join, keeps = false, false, true
	for _, c := range v.calls {
		switch c.Name {
		case "set":
			return setType(v, c, vars)
		case "to_int", "to_float":
			t := typeInt64
			if c.Name == "to_float" {
				t = typeDecimal64
			}
			if numeric != "" && numeric != t {
				return leafType{}, fmt.Errorf("variable %q has both to_int and to_float", v.name)
			}
			numeric = t
			continue
		case "to_list":
			list = true
		case "joinmatches":
			join = true
		}
		if regexFunctions[c.Name] {
			name := c.Name
			if name == "re" {
				name = ""
				if len(c.Args) == 1 {
					name, _ = c.Args[0].(string)
				}
			}
			regexes = append(regexes, name)
			continue
		}
		if !keepsValue[c.Name] {
			keeps = false
		}
	}
	switch {
	case numeric != "":
		// joinmatches of numbers gives one number, or a list of them
		// when there is more than one match.
		return leafType{base: numeric, list: list || join}, nil
	case join && !list:
		// joinmatches of text joins the matches into one string.
		return leafType{base: typeString}, nil
	}
	// A pattern's typedef only when it is the variable's only regex: with
	// any other, the variable can capture values the pattern doesn't
	// match.
	if td, ok := patternTypedefs[firstOf(regexes)]; ok && len(regexes) == 1 && keeps {
		return leafType{base: td.name, list: list}, nil
	}
	return leafType{base: typeString, list: list}, nil
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// setType is the type of a set() variable: the value set() sets, as
// Python reads its literal.
func setType(v *tmplVar, set *call.Call, vars map[string]any) (leafType, error) {
	for _, c := range v.calls {
		if !setKeeps[c.Name] {
			return leafType{}, fmt.Errorf("variable %q has set() and %s(), so the schema inferrer can't tell the type of its value", v.name, c.Name)
		}
	}
	var value any
	switch {
	case len(set.Args) > 0:
		value = set.Args[0]
	default:
		kw, ok := set.Kwarg("value")
		if !ok {
			return leafType{}, fmt.Errorf("variable %q has set() with no value", v.name)
		}
		value = kw
	}
	switch val := value.(type) {
	case bool:
		return leafType{base: typeBoolean}, nil
	case int, int64, *big.Int:
		return leafType{base: typeInt64}, nil
	case float64:
		return leafType{base: typeDecimal64}, nil
	case string:
		if _, ok := vars[val]; ok {
			return leafType{}, fmt.Errorf("variable %q sets the value of template variable %q, whose type the schema inferrer doesn't read: set a literal instead", v.name, val)
		}
		return leafType{base: typeString}, nil
	case nil:
		return leafType{}, fmt.Errorf("variable %q has set(None), which outputs null, and a YANG leaf can't hold null", v.name)
	}
	return leafType{}, fmt.Errorf("variable %q sets a %T, which no YANG leaf type the schema inferrer writes holds", v.name, value)
}

// inferNode is one list of the schema: the records of one or more groups
// with the same name at the same place.
type inferNode struct {
	name     string
	leaves   map[string]*inferLeaf
	children map[string]*inferNode
	// container makes the node a YANG container, not a list (the JSON
	// inferrer's objects); presence makes it a presence container (one not
	// in every record of its parent), so a mandatory leaf under it is
	// required only where it is present (RFC 7950 7.5.1).
	container bool
	presence  bool
	// groups are the template groups whose records the list holds.
	groups  []*tmplGroup
	records int
}

type inferLeaf struct {
	name string
	typ  leafType
	// seen counts the records holding the leaf.
	seen int
}

// inferTree is the schema's lists, read from the template's groups.
type inferTree struct {
	top *inferNode // the container: no leaves, its children the lists
}

func newInferNode(name string) *inferNode {
	return &inferNode{name: name, leaves: map[string]*inferLeaf{}, children: map[string]*inferNode{}}
}

// buildInferTree builds the lists and leaves the template's data groups show.
func buildInferTree(info *templateInfo) (*inferTree, error) {
	top := newInferNode("")
	var add func(parent *inferNode, gs []*tmplGroup) error
	add = func(parent *inferNode, gs []*tmplGroup) error {
		for _, g := range gs {
			if g.cg.Template != 0 {
				return inferFail("group %s (template line %d) is inside a nested <template>, whose results the schema inferrer can't place", groupLabel(g.cg), g.tagLine)
			}
			if g.void {
				if err := noDataGroups(g.children, g); err != nil {
					return err
				}
				continue
			}
			raw, ok := g.cg.Attributes["name"]
			m := groupNameRe.FindStringSubmatch(raw)
			if !ok || m == nil || !yangIdent(m[1]) {
				return inferFail("group %s (template line %d): the schema inferrer needs every data group named with a plain identifier, optionally ending in * (no path, no dynamic name, no **), so its records have a list to go in", groupLabel(g.cg), g.tagLine)
			}
			name := m[1]
			if fn := groupConverter(g.cg, info.compiled.Vars); fn != "" {
				return inferFail("group %s (template line %d) converts its values with the group function %s, and the schema inferrer types each leaf from its match variable alone: use {{ var | %s }} on its variables instead", groupLabel(g.cg), g.tagLine, fn, fn)
			}
			n := parent.children[name]
			if n == nil {
				if _, clash := parent.leaves[name]; clash {
					return inferFail("group %s (template line %d) has the name of a variable of its parent group", groupLabel(g.cg), g.tagLine)
				}
				n = newInferNode(name)
				parent.children[name] = n
			}
			n.groups = append(n.groups, g)
			for _, l := range g.lines {
				for _, v := range l.vars {
					if !v.captures() {
						continue
					}
					if !leafNameRe.MatchString(v.name) {
						return inferFail("variable %q (template line %d) is not a name a YANG leaf can have", v.name, l.number)
					}
					t, err := varType(v, info.compiled.Vars)
					if err != nil {
						return inferFail("%v (template line %d)", err, l.number)
					}
					if _, clash := n.children[v.name]; clash {
						return inferFail("variable %q (template line %d) has the name of a child group", v.name, l.number)
					}
					if old, ok := n.leaves[v.name]; ok {
						if old.typ != t {
							return inferFail("variable %q of group %q is a %s on one template line and a %s on another (template line %d)", v.name, name, old.typ, t, l.number)
						}
						continue
					}
					n.leaves[v.name] = &inferLeaf{name: v.name, typ: t}
				}
			}
			if err := add(n, g.children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := add(top, info.groups); err != nil {
		return nil, err
	}
	if len(top.children) == 0 {
		return nil, inferFail("the template has no data group, so there is nothing for a schema to describe")
	}
	if err := top.noEmptyLists(); err != nil {
		return nil, err
	}
	return &inferTree{top: top}, nil
}

// noEmptyLists fails on a list with no leaf and no child list, which YANG
// doesn't allow: its groups record nothing.
func (n *inferNode) noEmptyLists() error {
	for _, k := range sortedKeys(n.children) {
		c := n.children[k]
		if len(c.leaves) == 0 && len(c.children) == 0 {
			return inferFail("group %q (template line %d) captures no variable and has no child group, so its list would be empty, which YANG doesn't allow: if it only marks where records start or end, make it void (<group void=\"\">)", c.name, c.groups[0].tagLine)
		}
		if err := c.noEmptyLists(); err != nil {
			return err
		}
	}
	return nil
}

// groupConverter returns the name of a group function of cg that changes
// its values' types (to_int, as an attribute or in functions= or chain=),
// or "".
func groupConverter(cg *compiler.CompiledGroup, vars map[string]any) string {
	if _, ok := cg.Attributes["to_int"]; ok {
		return "to_int"
	}
	for _, item := range compiler.ResolveGroupChain(cg, vars) {
		for _, part := range call.Split(item) {
			if c, err := call.Parse(part); err == nil && c.Name == "to_int" {
				return "to_int"
			}
		}
	}
	return ""
}

// noDataGroups fails on a data group anywhere inside the void group v.
func noDataGroups(gs []*tmplGroup, v *tmplGroup) error {
	for _, g := range gs {
		if !g.void {
			return inferFail("group %s (template line %d) is a data group inside void group %s; the schema inferrer can't bind it", groupLabel(g.cg), g.tagLine, groupLabel(v.cg))
		}
		if err := noDataGroups(g.children, v); err != nil {
			return err
		}
	}
	return nil
}

// count walks one sample's output, counting records and the leaves each
// holds.
func (t *inferTree) count(data any, at string) error {
	switch d := data.(type) {
	case []any:
		for _, e := range d {
			if err := t.count(e, at); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		for _, k := range sortedKeys(d) {
			n := t.top.children[k]
			if n == nil {
				return inferFail("%s: the output key %q is not the name of a data group, so the schema inferrer can't place it", at, k)
			}
			if err := n.countRecords(d[k], at+": "+k); err != nil {
				return err
			}
		}
		return nil
	}
	return inferFail("%s: the output is not a list of results", at)
}

// countRecords counts v, a group's output: one record or a list of them.
func (n *inferNode) countRecords(v any, at string) error {
	switch d := v.(type) {
	case map[string]any:
		return n.countRecord(d, at)
	case []any:
		for _, e := range d {
			r, ok := e.(map[string]any)
			if !ok {
				return inferFail("%s: a group's output holds a value that is not a record", at)
			}
			if err := n.countRecord(r, at); err != nil {
				return err
			}
		}
		return nil
	}
	return inferFail("%s: a group's output is not a record or a list of records", at)
}

func (n *inferNode) countRecord(r map[string]any, at string) error {
	n.records++
	for _, k := range sortedKeys(r) {
		if l := n.leaves[k]; l != nil {
			l.seen++
			continue
		}
		if c := n.children[k]; c != nil {
			if err := c.countRecords(r[k], at+"/"+k); err != nil {
				return err
			}
			continue
		}
		return inferFail("%s: the output key %q is neither a variable nor a child group of group %q, so the schema inferrer can't type it", at, k, n.name)
	}
	return nil
}

// yang writes the schema module.
func (t *inferTree) yang(module, namespace, revision, container string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "module %s {\n", module)
	b.WriteString("  yang-version 1.1;\n")
	fmt.Fprintf(&b, "  namespace %s;\n", yangString(namespace))
	fmt.Fprintf(&b, "  prefix %s;\n", module)
	if revision != "" {
		fmt.Fprintf(&b, "\n  revision %s;\n", revision)
	}
	used := map[string]bool{}
	t.top.typedefs(used)
	names := make([]string, 0, len(patternTypedefs))
	for k := range patternTypedefs {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return patternTypedefs[names[i]].name < patternTypedefs[names[j]].name })
	for _, k := range names {
		td := patternTypedefs[k]
		if !used[td.name] {
			continue
		}
		fmt.Fprintf(&b, "\n  typedef %s {\n    type string {\n      pattern '%s';\n    }\n  }\n", td.name, td.pattern)
	}
	fmt.Fprintf(&b, "\n  container %s {\n    config false;\n", container)
	t.top.writeBody(&b, "    ")
	b.WriteString("  }\n}\n")
	return b.Bytes()
}

func (n *inferNode) typedefs(used map[string]bool) {
	for _, l := range n.leaves {
		used[l.typ.base] = true
	}
	for _, c := range n.children {
		c.typedefs(used)
	}
}

// write writes the list (or container) n and everything in it.
func (n *inferNode) write(b *bytes.Buffer, indent string) {
	kw := "list"
	if n.container {
		kw = "container"
	}
	fmt.Fprintf(b, "%s%s %s {\n", indent, kw, n.name)
	if n.presence {
		fmt.Fprintf(b, "%s  presence \"not in every record of its parent in the samples\";\n", indent)
	}
	n.writeBody(b, indent+"  ")
	fmt.Fprintf(b, "%s}\n", indent)
}

// writeBody writes what is in n, leaves first, each sorted by name.
func (n *inferNode) writeBody(b *bytes.Buffer, in string) {
	for _, k := range sortedKeys(n.leaves) {
		l := n.leaves[k]
		kw := "leaf"
		if l.typ.list {
			kw = "leaf-list"
		}
		fmt.Fprintf(b, "%s%s %s {\n", in, kw, l.name)
		if l.typ.base == typeDecimal64 {
			fmt.Fprintf(b, "%s  type decimal64 {\n%s    fraction-digits %d;\n%s  }\n", in, in, decimal64FractionDigits, in)
		} else {
			fmt.Fprintf(b, "%s  type %s;\n", in, l.typ.base)
		}
		if !l.typ.list && n.records > 0 && l.seen == n.records {
			fmt.Fprintf(b, "%s  mandatory true;\n", in)
		}
		fmt.Fprintf(b, "%s}\n", in)
	}
	for _, k := range sortedKeys(n.children) {
		n.children[k].write(b, in)
	}
}

// decimal64FractionDigits is the fraction-digits of every decimal64 leaf
// the inferrer writes. gottp doesn't enforce fraction-digits.
const decimal64FractionDigits = 6

// yangString quotes s as a YANG double-quoted string.
func yangString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// writeBindings returns the template with yang="<module>:<container>/<list>"
// on each outermost data group and no yang= anywhere else. Only the yang=
// attributes change; every other byte is kept.
func writeBindings(text string, info *templateInfo, module, container string) (string, error) {
	type edit struct {
		start, end int
		repl       string
	}
	want := map[*tmplGroup]string{} // group -> yang= value; "" removes
	var order []*tmplGroup          // the groups in template order
	var walk func(gs []*tmplGroup, outermost bool)
	walk = func(gs []*tmplGroup, outermost bool) {
		for _, g := range gs {
			order = append(order, g)
			if outermost && !g.void {
				name := groupNameRe.FindStringSubmatch(g.cg.Attributes["name"])[1]
				want[g] = module + ":" + container + "/" + name
				walk(g.children, false)
				continue
			}
			want[g] = ""
			walk(g.children, outermost)
		}
	}
	walk(info.groups, true)

	starts := []int{0} // byte offset of each line
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	var edits []edit
	for _, g := range order {
		value := want[g]
		_, has := g.cg.Attributes["yang"]
		if value == "" && !has {
			continue
		}
		if g.tagLine < 1 || g.tagLine > len(starts) {
			return "", inferFail("can't find the <group> tag of group %s in the template", groupLabel(g.cg))
		}
		lineEnd := len(text)
		if g.tagLine < len(starts) {
			lineEnd = starts[g.tagLine]
		}
		line := text[starts[g.tagLine-1]:lineEnd]
		locs := tmpllayout.GroupTagRe.FindAllStringIndex(line, -1)
		if len(locs) != 1 {
			return "", inferFail("template line %d holds %d <group> tags; the schema inferrer writes yang= only where a line holds one", g.tagLine, len(locs))
		}
		tag, err := readGroupTag(text, starts[g.tagLine-1]+locs[0][0])
		if err != nil {
			return "", inferFail("template line %d: %v", g.tagLine, err)
		}
		if html.UnescapeString(tag.attr("name")) != g.cg.Attributes["name"] || (tag.yang != nil) != has {
			return "", inferFail("template line %d: the <group> tag there is not the tag of group %s", g.tagLine, groupLabel(g.cg))
		}
		switch {
		case value == "":
			edits = append(edits, edit{tag.yang.wsStart, tag.yang.end, ""})
		case tag.yang != nil:
			edits = append(edits, edit{tag.yang.valStart, tag.yang.valEnd, value})
		default:
			edits = append(edits, edit{tag.lastAttrEnd, tag.lastAttrEnd, ` yang="` + value + `"`})
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	for _, e := range edits {
		text = text[:e.start] + e.repl + text[e.end:]
	}

	// Check the edit: the template must compile with exactly the wanted
	// bindings.
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return "", inferFail("the template with yang= written doesn't compile: %v", err)
	}
	cc := smhook.Compiled(ct)
	if cc == nil {
		return "", inferFail("gottp can't read the compiled template")
	}
	got := analyzeTemplate(text, cc)
	var check func(old, new []*tmplGroup) error
	check = func(old, new []*tmplGroup) error {
		if len(old) != len(new) {
			return inferFail("writing yang= changed the template's groups")
		}
		for i := range old {
			v, has := new[i].cg.Attributes["yang"]
			if w := want[old[i]]; v != w || has != (w != "") {
				return inferFail("writing yang= on group %s gave yang=%q, not %q", groupLabel(old[i].cg), v, w)
			}
			if err := check(old[i].children, new[i].children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(info.groups, got.groups); err != nil {
		return "", err
	}
	return text, nil
}

// groupTag is a <group ...> tag read from the template text.
type groupTag struct {
	attrs []tagAttr
	yang  *tagAttr
	// lastAttrEnd is the offset just after the last attribute (or after
	// "<group" when there is none).
	lastAttrEnd int
}

type tagAttr struct {
	name string
	// wsStart is where the whitespace before the attribute starts; end is
	// just after its closing quote; valStart and valEnd bound its value.
	wsStart, end, valStart, valEnd int
	value                          string
}

func (t *groupTag) attr(name string) string {
	for _, a := range t.attrs {
		if a.name == name {
			return a.value
		}
	}
	return ""
}

// readGroupTag reads the <group> tag starting at offset at of text.
func readGroupTag(text string, at int) (*groupTag, error) {
	i := at + len("<group")
	t := &groupTag{lastAttrEnd: i}
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	for {
		ws := i
		for i < len(text) && isSpace(text[i]) {
			i++
		}
		if i >= len(text) {
			return nil, fmt.Errorf("the <group> tag doesn't end")
		}
		if text[i] == '>' || strings.HasPrefix(text[i:], "/>") {
			return t, nil
		}
		if i == ws {
			return nil, fmt.Errorf("can't read the <group> tag's attributes")
		}
		ns := i
		for i < len(text) && !isSpace(text[i]) && text[i] != '=' && text[i] != '>' && text[i] != '/' {
			i++
		}
		a := tagAttr{name: text[ns:i], wsStart: ws}
		for i < len(text) && isSpace(text[i]) {
			i++
		}
		if i >= len(text) || text[i] != '=' {
			return nil, fmt.Errorf("attribute %q of the <group> tag has no quoted value", a.name)
		}
		i++
		for i < len(text) && isSpace(text[i]) {
			i++
		}
		if i >= len(text) || (text[i] != '"' && text[i] != '\'') {
			return nil, fmt.Errorf("attribute %q of the <group> tag has no quoted value", a.name)
		}
		q := text[i]
		a.valStart = i + 1
		j := strings.IndexByte(text[a.valStart:], q)
		if j < 0 {
			return nil, fmt.Errorf("attribute %q of the <group> tag has no closing quote", a.name)
		}
		a.valEnd = a.valStart + j
		a.value = text[a.valStart:a.valEnd]
		a.end = a.valEnd + 1
		i = a.end
		t.attrs = append(t.attrs, a)
		t.lastAttrEnd = a.end
		if a.name == "yang" {
			if t.yang != nil {
				return nil, fmt.Errorf("the <group> tag has two yang= attributes")
			}
			yang := a
			t.yang = &yang
		}
	}
}
