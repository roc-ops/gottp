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
}

// YANGTree builds the RFC 8340 tree of the module (or submodule) in
// content. modules holds the texts its imports and includes are read from,
// keyed by module name (the YANG modules list) or by file name,
// <module>.yang or <module>@<revision>.yang (a library's yang/ folder, a
// loaded module folder); of several texts, the one of an import's
// revision-date, else the latest revision, is used.
func YANGTree(content string, modules map[string]string) *Response {
	name, err := iyang.ExtractModuleName(content)
	if err != nil {
		return &Response{Error: err.Error()}
	}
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
	b, err := Marshal(YANGTreeResult{Text: tree.Text(), Tree: tree})
	if err != nil {
		return &Response{Error: fmt.Sprintf("tree: %v", err)}
	}
	return &Response{Result: b}
}
