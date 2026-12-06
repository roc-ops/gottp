package library

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/parser"
)

// ystmt is a YANG statement as goyang's parser reads it (its argument
// unquoted, unescaped and concatenated), which the module transform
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

// dataNodes are the statements that define top-level data nodes.
var dataNodes = map[string]bool{
	"container": true, "leaf": true, "leaf-list": true, "list": true,
	"choice": true, "anydata": true, "anyxml": true, "uses": true,
}

var (
	yangIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	dateRe      = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

func validDate(s string) bool {
	if !dateRe.MatchString(s) {
		return false
	}
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Format(time.DateOnly) == s
}

// cmdModule is a parser's standalone schema transformed into its command's
// bundle module: the same schema under the module's name, namespace and
// prefix, without its revision statements.
type cmdModule struct {
	// revision is the schema's latest revision.
	revision string
	// head is the module text up to its revision statement and tail the
	// rest: text(date) puts one revision statement between them, and
	// head+tail is the normalised form two schemas are compared in.
	head, tail string
	// meta are the schema's top-level description, organization,
	// contact and reference, by keyword: their text.
	meta map[string]string
	// standalone is the standalone module's name, which the template's
	// yang= bindings name.
	standalone string
}

// text is the module file of the revision date.
func (m *cmdModule) text(date string) []byte {
	return []byte(m.head + "\n  revision " + date + ";\n" + m.tail)
}

// normalised is the module with no revision statement, in the transform's
// one layout: what two software versions' schemas are compared in.
func (m *cmdModule) normalised() string { return m.head + m.tail }

// transformer turns one standalone schema into its bundle module.
type transformer struct {
	file     string // the schema's library-relative path, for problems
	stem     string
	module   string // the bundle module, also its prefix
	own      string // the standalone module's prefix
	imports  map[string]bool
	ownRe    *regexp.Regexp
	problems []parser.Problem
}

func (t *transformer) fail(s *ystmt, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if s != nil {
		msg = s.loc + ": " + msg
	}
	t.problems = append(t.problems, parser.Problem{Path: t.file, Message: msg})
}

// toModule transforms a parser's standalone schema (file is its
// library-relative path) into the bundle module module (also its prefix)
// with namespace namespace. The schema's container <stem> is kept as it is,
// so a data path is the same in the standalone schema and in the bundle,
// and so are typedef, grouping and identity names: the module scopes them.
// References through the schema's own prefix are rewritten to the module's.
// A schema that imports a module is refused: a bundle module stands alone,
// as gate 2 needs the schema to. The schema's revision statements are dropped: the bundle gives each
// distinct schema its revision. Anything else the transform can't carry
// over is a problem naming the file and line.
func toModule(file string, schema []byte, stem, module, namespace string) (*cmdModule, []parser.Problem) {
	t := &transformer{file: file, stem: stem, module: module, imports: map[string]bool{}}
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
	mod := &cmdModule{standalone: root.arg, meta: map[string]string{}}

	// First pass: the prefixes references resolve against.
	if p := root.sub("prefix"); p != nil {
		t.own = p.arg
	} else {
		t.fail(root, "module %s has no prefix statement", root.arg)
	}
	for _, s := range root.subs {
		if s.kw != "import" {
			continue
		}
		p := s.sub("prefix")
		if p == nil {
			t.fail(s, "import %s has no prefix", s.arg)
			continue
		}
		t.fail(s, "import %s: a schema bundle module imports no module (it stands alone, as gate 2 needs %s to, and a version list could list no imported module without its namespace); remove the import", s.arg, parser.SchemaFile)
		t.imports[p.arg] = true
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
				t.fail(s, "yang-version %s: a schema bundle is YANG 1.1; write yang-version 1.1", s.arg)
			}
		case "namespace", "prefix":
			// The bundle module's namespace and prefix replace them.
		case "import":
			// Refused below, in the first pass's loop.
		case "revision":
			if !validDate(s.arg) {
				t.fail(s, "revision %q is not a date YYYY-MM-DD", s.arg)
			}
			revisions = append(revisions, s)
		case "organization", "contact", "description", "reference":
			meta = append(meta, s)
			mod.meta[s.kw] = s.arg
		case "typedef", "grouping", "identity":
			t.body(s)
			body = append(body, s)
		case "container":
			if s.arg != stem {
				t.fail(s, "top-level container %q: the bundle keeps the schema's one top-level container %q (named after the command stem), and a schema may have no other top-level data node", s.arg, stem)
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
				t.fail(s, "top-level %s %q: the bundle keeps the schema's one top-level container %q, and a schema may have no other top-level data node; move it inside the container", s.kw, s.arg, stem)
			case strings.Contains(s.kw, ":"):
				t.body(s)
				body = append(body, s)
			default:
				t.fail(s, "top-level %s: the module transform can't carry it (it carries typedef, grouping, identity, import, revision, the meta statements and the container %q)", s.kw, stem)
			}
		}
	}
	if yangVersion == nil {
		t.fail(root, "module %s has no yang-version statement: a schema bundle is YANG 1.1; write yang-version 1.1", root.arg)
	}
	if containers == 0 {
		t.fail(root, "module %s has no top-level container %q: the schema inferrer writes the parser's data in a container named after the command stem, and the bundle keeps it", root.arg, stem)
	}
	if len(revisions) == 0 {
		t.fail(root, "module %s has no revision statement: a bundle revision's date comes from its schema's latest revision; add revision YYYY-MM-DD", root.arg)
	}
	if len(t.problems) > 0 {
		return nil, t.problems
	}
	for _, r := range revisions {
		if r.arg > mod.revision {
			mod.revision = r.arg
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "module %s {\n", module)
	b.WriteString("  yang-version 1.1;\n")
	fmt.Fprintf(&b, "  namespace %s;\n", quoteYANG(namespace))
	fmt.Fprintf(&b, "  prefix %s;\n", module)
	if len(meta) > 0 {
		b.WriteString("\n")
		for _, s := range meta {
			writeYANG(&b, s, "  ")
		}
	}
	mod.head = b.String()
	b.Reset()
	for _, s := range body {
		b.WriteString("\n")
		writeYANG(&b, s, "  ")
	}
	b.WriteString("}\n")
	mod.tail = b.String()
	return mod, nil
}

// extension checks a statement with a prefixed keyword: an extension of an
// imported module.
func (t *transformer) extension(s *ystmt) {
	p, _, _ := strings.Cut(s.kw, ":")
	if !t.imports[p] {
		t.fail(s, "statement %s: its prefix %q names no imported module, so the transform can't carry it", s.kw, p)
	}
}

// ref rewrites a reference to a typedef, grouping or identity: one through
// the schema's own prefix gets the module's prefix; an unprefixed one, or
// one through an imported module's prefix, is kept.
func (t *transformer) ref(s *ystmt) {
	pfx, local, has := strings.Cut(s.arg, ":")
	switch {
	case !has:
	case pfx == t.own:
		s.arg = t.module + ":" + local
	case t.imports[pfx]:
	default:
		t.fail(s, "%s %s: prefix %q names no imported module", s.kw, s.arg, pfx)
	}
}

// path rewrites the schema's own prefix in s's schema node path or XPath
// expression to the bundle module's. String literals ('...' or "...") are
// kept as they are; one holding the own prefix is a problem, since whether
// it names a node or is plain text can't be told.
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
	case "type", "uses", "base":
		t.ref(s)
	case "must", "when", "path", "augment", "refine", "unique", "key":
		s.arg = t.path(s)
	case "leaf", "leaf-list", "typedef":
		// An identityref's default names an identity, maybe through the
		// schema's own prefix; any other default is a value, kept as it
		// is.
		if ty := s.sub("type"); ty != nil && ty.arg == "identityref" {
			for _, c := range s.subs {
				if c.kw != "default" {
					continue
				}
				if pfx, local, ok := strings.Cut(c.arg, ":"); ok && pfx == t.own {
					c.arg = t.module + ":" + local
				}
			}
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
	for _, c := range s.subs {
		t.body(c)
	}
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
