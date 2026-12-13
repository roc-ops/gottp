package parser

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/smhook"
	"github.com/roc-ops/gottp/internal/tmpllayout"
	"github.com/roc-ops/gottp/internal/yang"
)

// BundleSchema is a parser's place in a schema bundle: the template with
// its yang= bindings rewritten to name its command's bundle module, and the
// schema context of its software version, every module revision that
// software version's version list names. CheckBundle checks a parser
// against it in place of its standalone schema.
type BundleSchema struct {
	// Template is the parser's template with only yang= rewritten
	// (RebindTemplate).
	Template []byte
	// Module is the parser's bundle module, which the bindings name; a
	// failure report carries its text as the schema.
	Module string
	// Files are the modules of the schema context, by name: exactly one
	// revision of each module the software version's list names, Module
	// among them.
	Files map[string]string
}

// RebindTemplate returns template with the module of every yang= binding
// rewritten from from to to: yang="<from>:<path>" becomes
// yang="<to>:<path>". Only those attribute values change; every other byte
// of the template is kept. It fails when the template doesn't compile, a
// binding names another module, a <group> tag can't be read, or the
// rewritten template doesn't compile with exactly the wanted bindings.
func RebindTemplate(template []byte, from, to string) ([]byte, error) {
	text := string(template)
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, fmt.Errorf("the template doesn't compile: %v", err)
	}
	cc := smhook.Compiled(ct)
	if cc == nil {
		return nil, fmt.Errorf("gottp can't read the compiled template")
	}
	info := analyzeTemplate(text, cc)

	starts := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	type edit struct {
		start, end int
		repl       string
	}
	var edits []edit
	want := map[*tmplGroup]string{}
	var walk func(gs []*tmplGroup) error
	walk = func(gs []*tmplGroup) error {
		for _, g := range gs {
			if v, ok := g.cg.Attributes["yang"]; ok {
				mod, rest, found := strings.Cut(v, ":")
				if !found || mod != from {
					return fmt.Errorf("template line %d: group %s binds yang=%q, which doesn't name module %q", g.tagLine, groupLabel(g.cg), v, from)
				}
				want[g] = to + ":" + rest
				if g.tagLine < 1 || g.tagLine > len(starts) {
					return fmt.Errorf("can't find the <group> tag of group %s in the template", groupLabel(g.cg))
				}
				lineEnd := len(text)
				if g.tagLine < len(starts) {
					lineEnd = starts[g.tagLine]
				}
				locs := tmpllayout.GroupTagRe.FindAllStringIndex(text[starts[g.tagLine-1]:lineEnd], -1)
				if len(locs) != 1 {
					return fmt.Errorf("template line %d holds %d <group> tags; yang= is rewritten only where a line holds one", g.tagLine, len(locs))
				}
				tag, err := readGroupTag(text, starts[g.tagLine-1]+locs[0][0])
				if err != nil {
					return fmt.Errorf("template line %d: %v", g.tagLine, err)
				}
				if tag.yang == nil || html.UnescapeString(tag.attr("name")) != g.cg.Attributes["name"] {
					return fmt.Errorf("template line %d: the <group> tag there is not the tag of group %s", g.tagLine, groupLabel(g.cg))
				}
				if tag.yang.value != v {
					return fmt.Errorf("template line %d: yang= of group %s is written with escapes; write it plainly", g.tagLine, groupLabel(g.cg))
				}
				edits = append(edits, edit{tag.yang.valStart, tag.yang.valEnd, want[g]})
			}
			if err := walk(g.children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(info.groups); err != nil {
		return nil, err
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	for _, e := range edits {
		text = text[:e.start] + e.repl + text[e.end:]
	}

	ct, err = gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, fmt.Errorf("the template with yang= rewritten doesn't compile: %v", err)
	}
	if cc = smhook.Compiled(ct); cc == nil {
		return nil, fmt.Errorf("gottp can't read the compiled template")
	}
	got := analyzeTemplate(text, cc)
	var check func(old, new []*tmplGroup) error
	check = func(old, new []*tmplGroup) error {
		if len(old) != len(new) {
			return fmt.Errorf("rewriting yang= changed the template's groups")
		}
		for i := range old {
			v, has := new[i].cg.Attributes["yang"]
			w, wanted := want[old[i]]
			if has != wanted || v != w {
				return fmt.Errorf("rewriting yang= on group %s gave yang=%q, not %q", groupLabel(old[i].cg), v, w)
			}
			if err := check(old[i].children, new[i].children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(info.groups, got.groups); err != nil {
		return nil, err
	}
	return []byte(text), nil
}

// CheckBundle runs Check with p's template and schema replaced by its place
// in a schema bundle: b.Template is checked in place of the template, and
// gate 2 validates against the bundle module b.Module, loaded with every
// module of b.Files (its software version's schema context), in place of
// the standalone schema. The template must bind to b.Module. A failure
// report carries b.Template and b.Module's text. It is the proof a schema
// bundle export runs on every included parser before it returns any file.
// It never writes.
func (p *Parser) CheckBundle(b BundleSchema) (*CheckResult, error) {
	if b.Module == "" || b.Files[b.Module] == "" {
		return nil, fmt.Errorf("the bundle has no module %q", b.Module)
	}
	q := *p
	q.Template = b.Template
	q.Schema = []byte(b.Files[b.Module])
	files := make(map[string]string, len(b.Files))
	for k, v := range b.Files {
		files[k] = v
	}
	q.bundle = &BundleSchema{Template: b.Template, Module: b.Module, Files: files}
	return q.Check()
}

// prepareBundle sets up gate 2 against a bundle module (p.bundle), loaded
// in its software version's schema context, in place of the standalone
// schema.
func (r *engineRun) prepareBundle(b *BundleSchema) {
	name := b.Module
	r.module = name
	fail := func(msg string) {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaModule, Message: msg, Validation: &ValidationError{Severity: SeverityError, Module: name, Message: msg}})
	}
	names := make([]string, 0, len(b.Files))
	for n := range b.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	ms := yang.NewModuleSet()
	for _, n := range names {
		if err := ms.AddModule(n, b.Files[n]); err != nil {
			fail(fmt.Sprintf("the schema context of bundle module %s doesn't load: module %s: %v", name, n, err))
			return
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		fail(fmt.Sprintf("the schema context of bundle module %s doesn't load: %v", name, err))
		return
	}
	r.mods = &gottp.YANGModules{Modules: b.Files}
	r.bindsModule = func(mod string) bool { return mod == name }
	if r.info == nil {
		return
	}
	bound := false
	for _, bd := range r.bindings() {
		mod, ok := r.bindable(bd.value)
		if ok {
			bound = true
			continue
		}
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: wrongModule(bd, mod, fmt.Sprintf("the bundle template can bind only to the bundle module %q", name), name), TemplateLine: bd.line, TemplateText: r.templateLine(bd.line)})
	}
	if !bound && len(r.schemaFailures) == 0 {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("no group binds to the bundle module %q", name)})
	}
	if bound {
		r.schemaFailures = append(r.schemaFailures, r.uncovered()...)
	}
}
