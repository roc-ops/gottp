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
// loaded module folder); of several revisions, the latest is used.
func YANGTree(content string, modules map[string]string) *Response {
	name, err := iyang.ExtractModuleName(content)
	if err != nil {
		return &Response{Error: err.Error()}
	}
	lookup := func(want string) (iyang.Source, bool) {
		if text, ok := modules[want]; ok {
			return iyang.Source{Name: want, Content: text, Origin: "module " + want}, true
		}
		var cands []string
		for k := range modules {
			stem := strings.TrimSuffix(k, ".yang")
			if stem == k {
				continue
			}
			if stem == want || strings.HasPrefix(stem, want+"@") {
				cands = append(cands, k)
			}
		}
		if len(cands) == 0 {
			return iyang.Source{}, false
		}
		// The latest <module>@<revision>.yang; a bare <module>.yang only
		// when there is none.
		sort.Slice(cands, func(i, j int) bool {
			ai, aj := strings.Contains(cands[i], "@"), strings.Contains(cands[j], "@")
			if ai != aj {
				return !ai
			}
			return cands[i] < cands[j]
		})
		pick := cands[len(cands)-1]
		return iyang.Source{Name: want, Content: modules[pick], Origin: "file '" + pick + "'"}, true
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
