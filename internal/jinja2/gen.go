package jinja2

// gen is a Python iterator that isn't a sequence: the generator that the
// map, select, reject, selectattr, rejectattr, unique and items filters
// return, or the reverse iterator of reverse. As in Python it is lazy and
// single-use: its body runs as it is consumed, so its errors come then
// (an unconsumed {{ (1)|map('upper') }} is no error), and an item it gave
// is gone ({{ g|first }}{{ g|list }} lists the rest).
type gen struct {
	// kind is Python's type name: "generator", "list_reverseiterator"...
	kind string
	// body is the generator's code up to its loop, run at the first
	// next(): it returns the function that gives the items in turn.
	body func() (genNext, error)
	next genNext
	done bool
	// srcs are the generators it consumes.
	srcs []*gen
	// held is above 0 while a for loop iterates the generator (renderFor
	// reads its items first, where Jinja2 reads them as it goes).
	held int
	// markup is whether an item may be a Markup string (hasMarkup).
	markup bool
}

// genNext gives an iterator's next item; false when there are no more.
type genNext func() (interface{}, bool, error)

func newGen(kind string, src interface{}, body func() (genNext, error)) *gen {
	g := &gen{kind: kind, body: body, markup: hasMarkup(src)}
	if s, ok := src.(*gen); ok {
		g.srcs = []*gen{s}
	}
	return g
}

// listGen is an iterator over items (a reverse iterator).
func listGen(kind string, items []interface{}) *gen {
	g := newGen(kind, nil, func() (genNext, error) { return sliceNext(items), nil })
	g.markup = hasMarkup(items)
	return g
}

func sliceNext(items []interface{}) genNext {
	i := 0
	return func() (interface{}, bool, error) {
		if i >= len(items) {
			return nil, false, nil
		}
		i++
		return items[i-1], true, nil
	}
}

// Next is next(g).
func (g *gen) Next(line int) (interface{}, bool, error) {
	if g.held > 0 {
		return nil, false, errorf("unsupported", line, "consuming a generator inside a for loop over it")
	}
	if g.done {
		return nil, false, nil
	}
	if g.next == nil {
		n, err := g.body()
		g.body = nil
		if err != nil {
			g.done = true
			return nil, false, err
		}
		g.next = n
	}
	v, ok, err := g.next()
	if err != nil || !ok {
		g.done, g.next = true, nil
		return nil, false, err
	}
	return v, true, nil
}

// drain is list(g).
func (g *gen) drain(line int) ([]interface{}, error) {
	out := []interface{}{}
	for {
		v, ok, err := g.Next(line)
		if err != nil {
			return nil, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, v)
	}
}

// hold adds d to the held count of g and of the generators it consumes.
func (g *gen) hold(d int) {
	g.held += d
	for _, s := range g.srcs {
		s.hold(d)
	}
}

// iterNext is iter(v): a generator gives its own items; other values are
// read as iterate reads them, when iterNext is called.
func iterNext(v interface{}, line int) (genNext, error) {
	if g, ok := v.(*gen); ok {
		return func() (interface{}, bool, error) { return g.Next(line) }, nil
	}
	items, err := iterate(v, line)
	if err != nil {
		return nil, err
	}
	return sliceNext(items), nil
}

func emptyNext() (interface{}, bool, error) { return nil, false, nil }

// reverseKind is the type name of reversed(v).
func reverseKind(v interface{}) string {
	switch x := v.(type) {
	case []interface{}:
		return "list_reverseiterator"
	case *dict:
		return "dict_reversekeyiterator"
	case *view:
		switch x.kind {
		case "values":
			return "dict_reversevalueiterator"
		case "items":
			return "dict_reverseitemiterator"
		}
		return "dict_reversekeyiterator"
	case rangeV:
		return "range_iterator"
	}
	return "reversed"
}
