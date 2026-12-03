package library

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/parser"
)

// ystmt is a YANG statement as goyang's parser reads it (its argument
// unquoted, unescaped and concatenated), which the submodule transform
// rewrites and writeYANG writes back.
type ystmt struct {
	kw, arg string
	hasArg  bool
	// loc is where the statement starts in its file: "line N:C".
	loc  string
	subs []*ystmt
}

func fromGoyang(s *yang.Statement) *ystmt {
	out := &ystmt{kw: s.Keyword, arg: s.Argument, hasArg: s.HasArgument, loc: s.Location()}
	for _, c := range s.SubStatements() {
		out.subs = append(out.subs, fromGoyang(c))
	}
	return out
}

func (s *ystmt) sub(kw string) *ystmt {
	for _, c := range s.subs {
		if c.kw == kw {
			return c
		}
	}
	return nil
}

// builtinTypes are YANG 1.1's built-in types (RFC 7950 4.2.4), which the
// transform never renames.
var builtinTypes = map[string]bool{
	"binary": true, "bits": true, "boolean": true, "decimal64": true, "empty": true,
	"enumeration": true, "identityref": true, "instance-identifier": true,
	"int8": true, "int16": true, "int32": true, "int64": true, "leafref": true,
	"string": true, "union": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
}

// dataNodes are the statements that define top-level data nodes.
var dataNodes = map[string]bool{
	"container": true, "leaf": true, "leaf-list": true, "list": true,
	"choice": true, "anydata": true, "anyxml": true, "uses": true,
}

var (
	yangIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	dateRe      = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	derivedRe   = regexp.MustCompile(`derived-from`)
)

func validDate(s string) bool {
	if !dateRe.MatchString(s) {
		return false
	}
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Format(time.DateOnly) == s
}

// submodule is a parser's standalone schema transformed into a submodule
// of its bundle module.
type submodule struct {
	name     string
	revision string
	text     []byte
	// imports are the schema's import statements, carried into the
	// submodule and merged into the module.
	imports []*ystmt
	// names are the renamed typedef, grouping and identity names at any
	// depth, for the module-wide collision check.
	names []definedName
	// standalone is the standalone module's name, which the template's
	// yang= bindings name.
	standalone string
}

// transformer turns one standalone schema into a submodule.
type transformer struct {
	file      string // the schema's library-relative path, for problems
	stem      string
	module    string // the bundle module
	own       string // the standalone module's prefix
	imports   map[string]bool
	ownRe     *regexp.Regexp
	idents    map[string]bool // identity names the schema defines
	problems  []parser.Problem
	names     []definedName
	depth     int
	hasIdents bool
}

// definedName is a renamed typedef, grouping or identity of a schema.
type definedName struct {
	// name is the kind and the new name: "typedef show-arp-x".
	name string
	// loc is where it is defined: "line N:C".
	loc string
	// top is true for a definition at the top of the schema, which is
	// module-wide in the bundle; a nested one is scoped to its parent.
	top bool
}

func (t *transformer) fail(s *ystmt, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if s != nil {
		msg = s.loc + ": " + msg
	}
	t.problems = append(t.problems, parser.Problem{Path: t.file, Message: msg})
}

// toSubmodule transforms a parser's standalone schema (file is its
// library-relative path) into submodule name of the bundle module module.
// The schema's container <stem> is reused as it is, so a data path is the
// same in the standalone schema and in the bundle. Every typedef, grouping
// and identity name gets the prefix "<stem>-", and references to them are
// rewritten to match; references through the schema's own prefix are
// rewritten too. Anything else the transform can't carry over is a problem
// naming the file and line.
func toSubmodule(file string, schema []byte, stem, module, name string) (*submodule, []parser.Problem) {
	t := &transformer{file: file, stem: stem, module: module, imports: map[string]bool{}, idents: map[string]bool{}}
	stmts, err := yang.Parse(string(schema), "")
	if err != nil {
		t.fail(nil, "doesn't parse as YANG: %v", err)
		return nil, t.problems
	}
	if len(stmts) != 1 || stmts[0].Keyword != "module" {
		t.fail(nil, "must hold exactly one module statement")
		return nil, t.problems
	}
	root := fromGoyang(stmts[0])
	sub := &submodule{name: name, standalone: root.arg}

	// First pass: the prefixes and identities references resolve against.
	if p := root.sub("prefix"); p != nil {
		t.own = p.arg
	} else {
		t.fail(root, "module %s has no prefix statement", root.arg)
	}
	for _, s := range root.subs {
		switch s.kw {
		case "import":
			p := s.sub("prefix")
			if p == nil {
				t.fail(s, "import %s has no prefix", s.arg)
				continue
			}
			if p.arg == module || p.arg == t.own {
				t.fail(s, "import %s uses prefix %q, which the bundle module uses", s.arg, p.arg)
				continue
			}
			t.imports[p.arg] = true
		case "identity":
			t.idents[s.arg] = true
			t.hasIdents = true
		}
	}
	if t.own != "" {
		t.ownRe = regexp.MustCompile(`(^|[^A-Za-z0-9_.\-])` + regexp.QuoteMeta(t.own) + `:`)
	}

	var yangVersion *ystmt
	var meta, revisions, body []*ystmt
	containers := 0
	for _, s := range root.subs {
		switch s.kw {
		case "yang-version":
			yangVersion = s
			if s.arg != "1.1" {
				t.fail(s, "yang-version %s: a schema bundle is YANG 1.1, and its submodules must be too; write yang-version 1.1", s.arg)
			}
		case "namespace", "prefix":
			// The bundle module's namespace and prefix replace them.
		case "import":
			sub.imports = append(sub.imports, s)
		case "revision":
			if !validDate(s.arg) {
				t.fail(s, "revision %q is not a date YYYY-MM-DD", s.arg)
			}
			revisions = append(revisions, s)
		case "organization", "contact", "description", "reference":
			meta = append(meta, s)
		case "typedef", "grouping", "identity":
			t.body(s)
			body = append(body, s)
		case "container":
			if s.arg != stem {
				t.fail(s, "top-level container %q: the bundle reuses the schema's one top-level container %q (named after the command stem), and a schema may have no other top-level data node", s.arg, stem)
				continue
			}
			containers++
			t.body(s)
			body = append(body, s)
		case "include":
			t.fail(s, "include %s: a standalone schema includes no submodule, so the transform can't carry it", s.arg)
		default:
			switch {
			case dataNodes[s.kw]:
				t.fail(s, "top-level %s %q: the bundle reuses the schema's one top-level container %q, and a schema may have no other top-level data node; move it inside the container", s.kw, s.arg, stem)
			case strings.Contains(s.kw, ":"):
				t.body(s)
				body = append(body, s)
			default:
				t.fail(s, "top-level %s: the submodule transform can't carry it (it carries typedef, grouping, identity, import, revision, the meta statements and the container %q)", s.kw, stem)
			}
		}
	}
	if yangVersion == nil {
		t.fail(root, "module %s has no yang-version statement: a schema bundle is YANG 1.1; write yang-version 1.1", root.arg)
	}
	if containers == 0 {
		t.fail(root, "module %s has no top-level container %q: the schema inferrer writes the parser's data in a container named after the command stem, and the bundle reuses it", root.arg, stem)
	}
	if len(revisions) == 0 {
		t.fail(root, "module %s has no revision statement: a submodule keeps its schema's revision, and its module's revision comes from it; add revision YYYY-MM-DD", root.arg)
	}
	if len(t.problems) > 0 {
		return nil, t.problems
	}

	// The most recent revision first, as RFC 7950 7.1.9 has it.
	sort.SliceStable(revisions, func(i, j int) bool { return revisions[i].arg > revisions[j].arg })
	sub.revision = revisions[0].arg
	sub.names = t.names

	var b strings.Builder
	fmt.Fprintf(&b, "submodule %s {\n", name)
	b.WriteString("  yang-version 1.1;\n")
	fmt.Fprintf(&b, "  belongs-to %s {\n    prefix %s;\n  }\n", module, module)
	for _, group := range [][]*ystmt{sub.imports, meta, revisions} {
		if len(group) == 0 {
			continue
		}
		b.WriteString("\n")
		for _, s := range group {
			writeYANG(&b, s, "  ")
		}
	}
	for _, s := range body {
		b.WriteString("\n")
		writeYANG(&b, s, "  ")
	}
	b.WriteString("}\n")
	sub.text = []byte(b.String())
	return sub, nil
}

// extension checks a statement with a prefixed keyword: an extension of an
// imported module.
func (t *transformer) extension(s *ystmt) {
	p, _, _ := strings.Cut(s.kw, ":")
	if !t.imports[p] {
		t.fail(s, "statement %s: its prefix %q names no imported module, so the transform can't carry it", s.kw, p)
	}
}

// ref rewrites a reference to a typedef, grouping or identity: one of the
// schema's own (unprefixed, or through its own prefix) gets the "<stem>-"
// prefix; one through an imported module's prefix is kept.
func (t *transformer) ref(s *ystmt, builtinOK bool) {
	pfx, local, has := strings.Cut(s.arg, ":")
	switch {
	case !has && builtinOK && builtinTypes[s.arg]:
	case !has:
		s.arg = t.stem + "-" + s.arg
	case pfx == t.own:
		s.arg = t.stem + "-" + local
	case t.imports[pfx]:
	default:
		t.fail(s, "%s %s: prefix %q names no imported module", s.kw, s.arg, pfx)
	}
}

// path rewrites the schema's own prefix in s's schema node path or XPath
// expression to the bundle module's: the data nodes keep their names and
// now live in the bundle module. String literals ('...' or "...") are kept
// as they are; one holding the own prefix is a problem, since whether it
// names a node or is plain text can't be told.
func (t *transformer) path(s *ystmt) string {
	if t.ownRe == nil {
		return s.arg
	}
	rewrite := func(x string) string { return t.ownRe.ReplaceAllString(x, "${1}"+t.module+":") }
	var b strings.Builder
	arg := s.arg
	for arg != "" {
		i := strings.IndexAny(arg, `'"`)
		if i < 0 {
			b.WriteString(rewrite(arg))
			break
		}
		b.WriteString(rewrite(arg[:i]))
		j := strings.IndexByte(arg[i+1:], arg[i])
		if j < 0 {
			t.fail(s, "%s %q: a string literal is not closed, so the transform can't rewrite the expression", s.kw, s.arg)
			return s.arg
		}
		lit := arg[i : i+j+2]
		if t.ownRe.MatchString(lit) {
			t.fail(s, "%s %q: the schema's own prefix %q inside a string literal (%s); the transform rewrites the prefix to the bundle module's outside literals only, so it can't carry this. Write the literal without the prefix", s.kw, s.arg, t.own, lit)
			return s.arg
		}
		b.WriteString(lit)
		arg = arg[i+j+2:]
	}
	return b.String()
}

// body rewrites s and everything below it.
func (t *transformer) body(s *ystmt) {
	switch s.kw {
	case "typedef", "grouping", "identity":
		if strings.Contains(s.arg, ":") || !yangIdentRe.MatchString(s.arg) {
			t.fail(s, "%s %q is not a YANG identifier", s.kw, s.arg)
		} else {
			s.arg = t.stem + "-" + s.arg
			t.names = append(t.names, definedName{name: s.kw + " " + s.arg, loc: s.loc, top: t.depth == 0})
		}
	case "type":
		if s.arg == "identityref" {
			for _, c := range s.subs {
				if c.kw != "base" {
					continue
				}
				if pfx, _, has := strings.Cut(c.arg, ":"); !has || pfx == t.own {
					t.fail(s, "type identityref with base %s: an identityref of the schema's own identity can't be carried, because the bundle renames the identity (to %s-...) and the identity names in the parser's data would no longer match it. Use an identity of an imported module, or a string or enumeration", c.arg, t.stem)
				}
			}
		}
		t.ref(s, true)
	case "uses", "base":
		t.ref(s, false)
	case "must", "when":
		if t.hasIdents && derivedRe.MatchString(s.arg) {
			t.fail(s, "%s %q names an identity in an XPath expression, which the transform can't rewrite to the identity's new name", s.kw, s.arg)
		}
		s.arg = t.path(s)
	case "path", "augment", "refine", "unique", "key":
		s.arg = t.path(s)
	case "default":
		v := s.arg
		if pfx, local, ok := strings.Cut(v, ":"); ok && pfx == t.own {
			v = local
		}
		if t.idents[v] {
			t.fail(s, "default %q names an identity, which the transform can't rewrite to the identity's new name", s.arg)
		}
	case "if-feature":
		pfx, _, ok := strings.Cut(s.arg, ":")
		if !ok || !t.imports[pfx] {
			t.fail(s, "if-feature %q: the transform carries no feature of the schema's own", s.arg)
		}
	case "module", "submodule", "belongs-to", "include", "import", "namespace", "prefix",
		"yang-version", "revision", "feature", "extension", "deviation", "rpc":
		t.fail(s, "%s is not allowed here, so the transform can't carry it", s.kw)
	default:
		if strings.Contains(s.kw, ":") {
			t.extension(s)
		}
	}
	t.depth++
	for _, c := range s.subs {
		t.body(c)
	}
	t.depth--
}

// unquotedRe is an argument written without quotes.
var unquotedRe = regexp.MustCompile(`^[A-Za-z0-9_.:/\-]+$`)

// quoteYANG writes a statement argument: plain when it is a simple token,
// single-quoted when it holds no single quote (a single-quoted string has no
// escapes, so its text is kept exactly), else double-quoted with \\, \", \n
// and \t escapes.
func quoteYANG(s string) string {
	switch {
	case unquotedRe.MatchString(s) && !strings.Contains(s, "//") && !strings.Contains(s, "/*"):
		return s
	case !strings.Contains(s, "'"):
		return "'" + s + "'"
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

// writeYANG writes s and its substatements, two spaces per level.
func writeYANG(b *strings.Builder, s *ystmt, indent string) {
	b.WriteString(indent + s.kw)
	if s.hasArg {
		b.WriteString(" " + quoteYANG(s.arg))
	}
	if len(s.subs) == 0 {
		b.WriteString(";\n")
		return
	}
	b.WriteString(" {\n")
	for _, c := range s.subs {
		writeYANG(b, c, indent+"  ")
	}
	b.WriteString(indent + "}\n")
}
