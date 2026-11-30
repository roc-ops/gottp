package jinja2

import (
	"github.com/roc-ops/gottp/internal/keyorder"
	"strings"
)

// Template is a compiled template.
type Template struct {
	body []node
	sets map[string]bool
}

func collectSets(body []node, m map[string]bool) {
	var tg func(t target)
	tg = func(t target) {
		if t.tuple {
			for _, i := range t.items {
				tg(i)
			}
		} else if t.attr == "" {
			m[t.name] = true
		}
	}
	for _, n := range body {
		switch x := n.(type) {
		case *ifNode:
			for _, b := range x.bodies {
				collectSets(b, m)
			}
			collectSets(x.orElse, m)
		case *forNode:
			collectSets(x.body, m)
			collectSets(x.orElse, m)
		case *setNode:
			tg(x.target)
			collectSets(x.body, m)
		case *filterBlockNode:
			collectSets(x.body, m)
		}
	}
}

// Compile parses src. Syntax errors and the tags, filters and tests gottp
// doesn't support are errors here.
func Compile(src string) (*Template, error) {
	body, err := parse(src)
	if err != nil {
		return nil, err
	}
	if err := foldNodes(body); err != nil {
		return nil, err
	}
	m := map[string]bool{}
	collectSets(body, m)
	return &Template{body: body, sets: m}, nil
}

// Render renders the template with vars, as Jinja2's
// template.render(**vars) does. A dict of vars walks its keys sorted.
func (t *Template) Render(vars map[string]interface{}) (string, error) {
	return t.RenderOrdered(vars, nil)
}

// RenderOrdered is Render with each dict of vars walking its keys in
// keys's order (sorted when keys is nil): the order Python TTP's results
// have them in (#414).
func (t *Template) RenderOrdered(vars map[string]interface{}, keys keyorder.KeysFunc) (string, error) {
	top := &scope{vars: map[string]interface{}{}}
	for k, v := range vars {
		if t.sets[k] {
			return "", errorf("unsupported", 0, "assigning %s, a variable the template is rendered with", k)
		}
		n, err := normalizeValueKeys(v, keys)
		if err != nil {
			return "", err
		}
		top.vars[k] = n
	}
	var b strings.Builder
	if err := top.render(t.body, &b); err != nil {
		return "", err
	}
	return b.String(), nil
}

func (s *scope) render(body []node, b *strings.Builder) error {
	for _, n := range body {
		if err := s.renderNode(n, b); err != nil {
			return err
		}
	}
	return nil
}

func (s *scope) renderNode(n node, b *strings.Builder) error {
	switch x := n.(type) {
	case *textNode:
		b.WriteString(x.text)
	case *outputNode:
		v, err := s.eval(x.expr)
		if err != nil {
			return err
		}
		str, err := toStr(v, 0)
		if err != nil {
			return err
		}
		b.WriteString(str)
	case *ifNode:
		for i, c := range x.conds {
			v, err := s.eval(c)
			if err != nil {
				return err
			}
			if truthy(v) {
				return s.render(x.bodies[i], b)
			}
		}
		return s.render(x.orElse, b)
	case *forNode:
		return s.renderFor(x, b)
	case *setNode:
		return s.renderSet(x)
	case *filterBlockNode:
		// The block is a scope of its own, and Jinja2 runs the filter
		// in it, then writes what the filter returns to the output,
		// which "".join() of the output rejects where it isn't a str.
		f := s.child()
		var inner strings.Builder
		if err := f.render(x.body, &inner); err != nil {
			return err
		}
		v, err := f.applyFilters(x.filters, inner.String())
		if err != nil {
			return err
		}
		switch r := v.(type) {
		case string:
			b.WriteString(r)
		case *markup:
			b.WriteString(r.s)
		default:
			return errorf("TypeError", x.line, "sequence item: expected str instance, %s found", typeName(v))
		}
	}

	return nil
}

func (s *scope) renderFor(x *forNode, b *strings.Builder) error {
	seq, err := s.eval(x.iter)
	if err != nil {
		return err
	}
	items, err := iterate(seq, x.line)
	if err != nil {
		return err
	}
	if g, ok := seq.(*gen); ok {
		// The items are read first, where Jinja2 reads a generator as
		// the loop goes: consuming it (or what it consumes) in the loop
		// is unsupported.
		g.hold(1)
		defer g.hold(-1)
	}
	if x.filter != nil {
		var kept []interface{}
		for _, it := range items {
			f := s.child()
			if err := f.assign(x.target, it); err != nil {
				return err
			}
			v, err := f.eval(x.filter)
			if err != nil {
				return err
			}
			if truthy(v) {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	if len(items) == 0 {
		return s.child().render(x.orElse, b)
	}
	loop := &loopV{items: items}
	for i, it := range items {
		loop.i = i
		f := s.child()
		f.vars["loop"] = &loopV{items: items, i: i}
		if err := f.assign(x.target, it); err != nil {
			return err
		}
		if err := f.render(x.body, b); err != nil {
			return err
		}
	}
	return nil
}

// assign binds a target to a value, unpacking tuples.
func (s *scope) assign(t target, v interface{}) error {
	if !t.tuple {
		if t.attr != "" {
			ns, ok := s.lookupNamespace(t.name)
			if !ok {
				return errorf("TemplateRuntimeError", t.line, "cannot assign attribute on non-namespace object")
			}
			ns.attrs[t.attr] = v
			return nil
		}
		s.vars[t.name] = v
		return nil
	}
	items, err := iterate(v, t.line)
	if _, isGen := v.(*gen); isGen && err != nil {
		return err
	}
	if err != nil {
		return errorf("TypeError", t.line, "cannot unpack non-iterable %s object", typeName(v))
	}
	if len(items) != len(t.items) {
		if len(items) > len(t.items) {
			return errorf("ValueError", t.line, "too many values to unpack (expected %d)", len(t.items))
		}
		return errorf("ValueError", t.line, "not enough values to unpack (expected %d, got %d)", len(t.items), len(items))
	}
	for i, sub := range t.items {
		if err := s.assign(sub, items[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *scope) lookupNamespace(name string) (*namespace, bool) {
	v, ok := s.lookup(name)
	if !ok {
		return nil, false
	}
	ns, ok := v.(*namespace)
	return ns, ok
}

func (s *scope) renderSet(x *setNode) error {
	if x.isBlock {
		// Jinja2 runs the filters in the block's scope too.
		f := s.child()
		var inner strings.Builder
		if err := f.render(x.body, &inner); err != nil {
			return err
		}
		v, err := f.applyFilters(x.filters, inner.String())

		if err != nil {
			return err
		}
		return s.assign(x.target, v)
	}
	v, err := s.eval(x.value)
	if err != nil {
		return err
	}
	return s.assign(x.target, v)
}

func (s *scope) applyFilters(fs []*filterExpr, v interface{}) (interface{}, error) {
	var err error
	for _, f := range fs {
		if v, err = s.applyFilter(f, v); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (s *scope) applyFilter(f *filterExpr, v interface{}) (interface{}, error) {
	args, kwargs, err := s.evalArgs(f.args, f.kwargs)
	if err != nil {
		return nil, err
	}
	if !markupFilters[f.name] {
		if err := checkMarkup(f.line, v); err != nil {
			return nil, err
		}
		if err := checkArgsMarkup(f.line, args, kwargs); err != nil {
			return nil, err
		}
	}
	return filters[f.name](s, v, args, kwargs, f.line)
}

// markupFilters are the filters that pass a Markup string through
// unchanged, as Jinja2's do: default returns its value or its default.
var markupFilters = setOf("default d")

func checkArgsMarkup(line int, args []interface{}, kwargs []kwargValue) error {
	for _, a := range args {
		if hasMarkup(a) {
			return errMarkup(line)
		}
	}
	for _, k := range kwargs {
		if hasMarkup(k.value) {
			return errMarkup(line)
		}
	}
	return nil
}
