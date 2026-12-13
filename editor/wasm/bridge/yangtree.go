package bridge

import (
	"fmt"
	"sort"
	"strings"

	iyang "github.com/roc-ops/gottp/internal/yang"
)

// YANGTreeResult is the editor's view of a module (#870): its tree, with
// each node's details, and the tree as `gottp yang tree` prints it.
type YANGTreeResult struct {
	Text string      `json:"text"`
	Tree *iyang.Tree `json:"tree"`
	// Sources are the texts the tree was built from, by module or
	// submodule name (the revision used, not always the latest): the
	// texts its nodes' "Show in source" opens.
	Sources map[string]string `json:"sources"`
}

// YANGTree builds the RFC 8340 tree of the module (or submodule) in
// content. modules holds the texts its imports and includes are read from,
// keyed by module name (the YANG modules list) or by file name,
// <module>.yang or <module>@<revision>.yang (a library's yang/ folder, a
// loaded module folder); of several texts, the one of an import's
// revision-date, else the latest revision, is used.
func YANGTree(content string, modules map[string]string) (resp *Response) {
	defer recoverTo(&resp, "tree")
	name, err := iyang.ExtractModuleName(content)
	if err != nil {
		return &Response{Error: err.Error()}
	}
	used := map[string]string{name: content}
	lookup := func(want, rev string) (iyang.Source, bool) {
		var keys []string
		for k := range modules {
			stem := strings.TrimSuffix(k, ".yang")
			if k == want || stem != k && (stem == want || strings.HasPrefix(stem, want+"@")) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		cands := make([]iyang.ModuleCandidate, len(keys))
		for i, k := range keys {
			r := ""
			if _, after, ok := strings.Cut(strings.TrimSuffix(k, ".yang"), "@"); ok && k != want {
				r = after
			} else {
				r = iyang.ModuleRevision(modules[k])
			}
			cands[i] = iyang.ModuleCandidate{Key: k, Revision: r}
		}
		i := iyang.PickRevision(cands, rev)
		if i < 0 {
			return iyang.Source{}, false
		}
		k := keys[i]
		if _, ok := used[want]; !ok {
			used[want] = modules[k]
		}
		origin := "file '" + k + "'"
		if k == want {
			origin = "module " + want
		}
		return iyang.Source{Name: want, Content: modules[k], Origin: origin}, true
	}
	tree, err := iyang.BuildTree(iyang.Source{Name: name, Content: content}, lookup)
	if err != nil {
		return &Response{Error: err.Error()}
	}
	b, err := Marshal(YANGTreeResult{Text: tree.Text(), Tree: tree, Sources: used})
	if err != nil {
		return &Response{Error: fmt.Sprintf("tree: %v", err)}
	}
	return &Response{Result: b}
}

// YANGBindingsResult maps each yang= path the viewer asked about to the
// schema node it binds (iyang.TreeNode.Binding), or to why it binds none.
type YANGBindingsResult struct {
	Bindings map[string]string `json:"bindings"`
	Errors   map[string]string `json:"errors"`
}

// YANGBindings resolves the yang= paths of a template checked with the
// editor's YANG modules list (modules, name to text), as that check
// resolves them (#883): the viewer links a group only to the node this
// returns.
func YANGBindings(paths []string, modules map[string]string) (resp *Response) {
	defer recoverTo(&resp, "bindings")
	return yangBindings(paths, modules, nil)
}

// ParserYANGBindings resolves the yang= paths of the parser folder dir
// over the modules its gate 2 checks them against (its schema, bundle
// or bound standard modules). A path whose module gate 2 refuses (its
// schema-binding rule: the schema's module by name, not its prefix nor
// no module) binds nothing, as it doesn't in the check (#883). A parser
// with no modules binds no path.
func ParserYANGBindings(files Files, dir string, paths []string, modules ...Files) (resp *Response) {
	defer recoverTo(&resp, "bindings")
	p, r := loadParser(files, dir, modules...)
	if r != nil {
		return r
	}
	m, binds := p.SchemaModules()
	return yangBindings(paths, m, binds)
}

// yangBindings resolves paths over modules (name to text). A path binds
// refuses gets that refusal as its error and isn't resolved; nil binds
// refuses none.
func yangBindings(paths []string, modules map[string]string, binds func(string) bool) *Response {
	res := YANGBindingsResult{Bindings: map[string]string{}, Errors: map[string]string{}}
	var resolve []string
	for _, p := range paths {
		switch {
		case len(modules) == 0:
			res.Errors[p] = "no YANG modules to bind to"
		case binds != nil && !binds(p):
			res.Errors[p] = "the check refuses a binding of this module (schema-binding): name the module itself, not its prefix or no module"
		default:
			resolve = append(resolve, p)
		}
	}
	if len(resolve) > 0 {
		srcs := make([]iyang.Source, 0, len(modules))
		names := make([]string, 0, len(modules))
		for n := range modules {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			srcs = append(srcs, iyang.Source{Name: n, Content: modules[n]})
		}
		b, e, err := iyang.ResolveBindings(srcs, resolve)
		if err != nil {
			return &Response{Error: err.Error()}
		}
		for k, v := range b {
			res.Bindings[k] = v
		}
		for k, v := range e {
			res.Errors[k] = v
		}
	}
	b, err := Marshal(res)
	if err != nil {
		return &Response{Error: fmt.Sprintf("bindings: %v", err)}
	}
	return &Response{Result: b}
}

// recoverTo turns a panic in a YANG call into an error response: a module
// goyang can't handle must not take the editor's wasm down (#883).
func recoverTo(resp **Response, what string) {
	if v := recover(); v != nil {
		*resp = &Response{Error: fmt.Sprintf("%s: internal error: %v", what, v)}
	}
}
