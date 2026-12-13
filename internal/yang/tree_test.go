package yang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dirLookup finds a module's text among the .yang files of dirs, by the
// name its file gives ("<name>.yang" or "<name>@<revision>.yang", the
// latest revision winning), as the gottp command's yang tree does.
func dirLookup(t *testing.T, dirs ...string) func(string) (Source, bool) {
	t.Helper()
	return func(name string) (Source, bool) {
		for _, dir := range dirs {
			ents, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			best := ""
			for _, e := range ents {
				n := e.Name()
				if n == name+".yang" && best == "" {
					best = n
				}
				if strings.HasPrefix(n, name+"@") && strings.HasSuffix(n, ".yang") && n > best {
					best = n
				}
			}
			if best != "" {
				b, err := os.ReadFile(filepath.Join(dir, best))
				if err != nil {
					t.Fatal(err)
				}
				return Source{Name: name, Content: string(b), Origin: "file '" + best + "'"}, true
			}
		}
		return Source{}, false
	}
}

// treeGoldens are the modules of the repo's test libraries and YANG tests,
// with the `pyang -f tree` output (pyang 2.7.1, `pyang -f tree -p <dir>
// <file>`) each golden holds. testdata/tree/README.md says how to remake
// them.
var treeGoldens = []struct{ file, golden string }{
	{"../../library/testdata/shared-library/example-os/commands/show-arp/schema/1.yang", "show-arp-1"},
	{"../../library/testdata/shared-library/example-os/commands/show-arp/schema/2.yang", "show-arp-2"},
	{"../../editor/testdata/example-library/example-os/commands/show-interfaces-brief/schema/1.yang", "editor-show-interfaces-brief"},
	{"../../parser/testdata/parser-folders/example-library/example-os/1-2-3-a/show-interfaces-brief/schema.yang", "parser-folders-show-interfaces-brief"},
	{"../../parser/testdata/standard/ex-interfaces@2024-02-01.yang", "ex-interfaces"},
	{"../../parser/testdata/standard/ex-interfaces-dev@2024-03-01.yang", "ex-interfaces-dev"},
	{"../../parser/testdata/standard/ex-system@2024-04-01.yang", "ex-system"},
	{"../../parser/testdata/standard/ex-system-clock@2024-04-01.yang", "ex-system-clock"},
	{"../../parser/testdata/standard/ex-types@2024-01-10.yang", "ex-types"},
	{"../../parser/testdata/inferjson/nxos-show-interface-brief.yang", "nxos-show-interface-brief"},
	{"../../parser/testdata/inferjson/srl-show-interface.yang", "srl-show-interface"},
	{"../../test/ttpsuite/testdata/pytest/yang_modules/ietf-interfaces@2018-02-20.yang", "ietf-interfaces"},
	{"../../test/ttpsuite/testdata/pytest/yang_modules/ietf-ip@2018-02-22.yang", "ietf-ip"},
	{"../../test/testdata/yang/t-ifs.yang", "t-ifs"},
	{"testdata/t-cluster.yang", "t-cluster"},
	{"testdata/tree/ex-tree@2025-02-01.yang", "ex-tree"},
	{"testdata/tree/ex-tree-sub@2025-02-01.yang", "ex-tree-sub"},
}

func buildFileTree(t *testing.T, file string) *Tree {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := BuildTree(Source{Name: filepath.Base(file), Content: string(b)}, dirLookup(t, filepath.Dir(file)))
	if err != nil {
		t.Fatalf("BuildTree(%s): %v", file, err)
	}
	return tr
}

// TestTreeMatchesPyang pins the tree of every module of the test libraries
// to pyang's.
func TestTreeMatchesPyang(t *testing.T) {
	for _, g := range treeGoldens {
		t.Run(g.golden, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", "tree", g.golden+".tree"))
			if err != nil {
				t.Fatal(err)
			}
			got := buildFileTree(t, g.file).Text()
			if got != string(want) {
				t.Errorf("tree of %s differs from pyang's\n--- got\n%s\n--- want\n%s", g.file, got, want)
			}
		})
	}
}

// TestTreePath pins --path, which keeps the nodes on the path and
// everything under its last one, as pyang's --tree-path does.
func TestTreePath(t *testing.T) {
	tr := buildFileTree(t, "testdata/tree/ex-tree@2025-02-01.yang")
	for _, tc := range []struct{ path, golden string }{
		{"/system/server", "ex-tree-path-server"},
		{"/et:system/et:transport/tcp", "ex-tree-path-case"},
		{"system/restart/input", "ex-tree-path-input"},
		{"/reset", "ex-tree-path-rpc"},
		{"/global", "ex-tree-path-augment"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", "tree", tc.golden+".tree"))
			if err != nil {
				t.Fatal(err)
			}
			sub, ok := tr.Filter(tc.path)
			if !ok {
				t.Fatalf("Filter(%q) found nothing", tc.path)
			}
			if got := sub.Text(); got != string(want) {
				t.Errorf("path %s\n--- got\n%s\n--- want\n%s", tc.path, got, want)
			}
		})
	}
	for _, p := range []string{"/nope", "/system/nope", "/system/hostname/deeper"} {
		if _, ok := tr.Filter(p); ok {
			t.Errorf("Filter(%q) found a node; want none", p)
		}
	}
}

func findNode(nodes []*TreeNode, names ...string) *TreeNode {
	for _, n := range nodes {
		if n.Name != names[0] {
			continue
		}
		if len(names) == 1 {
			return n
		}
		return findNode(n.Children, names[1:]...)
	}
	return nil
}

// TestTreeNodeDetails pins what the editor's node details show: kind,
// type, keys, mandatory, config, limits, description, the source line and
// the binding a template's yang= names.
func TestTreeNodeDetails(t *testing.T) {
	tr := buildFileTree(t, "testdata/tree/ex-tree@2025-02-01.yang")
	if tr.Module != "ex-tree" || tr.Keyword != "module" {
		t.Fatalf("module = %q %q", tr.Keyword, tr.Module)
	}
	get := func(names ...string) *TreeNode {
		t.Helper()
		n := findNode(tr.Data, names...)
		if n == nil {
			t.Fatalf("no node %v", names)
		}
		return n
	}
	js := func(v any) string {
		var sb strings.Builder
		enc := json.NewEncoder(&sb)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
		return strings.TrimSuffix(sb.String(), "\n")
	}

	host := get("system", "hostname")
	if !host.Mandatory || host.Config != "rw" || host.Type != "string" || host.Description != "The host name." {
		t.Errorf("hostname = %s", js(host))
	}
	if host.Line == 0 || host.Line != lineOf(t, "testdata/tree/ex-tree@2025-02-01.yang", "    leaf hostname {") {
		t.Errorf("hostname line = %d", host.Line)
	}
	if host.Binding != "ex-tree:system/hostname" {
		t.Errorf("hostname binding = %q", host.Binding)
	}

	srv := get("system", "server")
	if srv.Kind != "list" || js(srv.Keys) != `["name","proto"]` || srv.MinElements != 1 || js(srv.Unique) != `["addr"]` {
		t.Errorf("server = %s", js(srv))
	}
	addr := get("system", "server", "addr")
	if js(addr.Length) != `"1..64"` || js(addr.Patterns) != `["[a-z.]+"]` {
		t.Errorf("addr = %s", js(addr))
	}
	w := get("system", "server", "weight")
	if w.Range != "0..100" || w.Default != "1" || w.Units != "percent" {
		t.Errorf("weight = %s", js(w))
	}
	if load := get("system", "load"); load.Range != "0..100" {
		t.Errorf("load (a typedef's range) = %s", js(load))
	}
	// A refine in the grouping's uses makes port mandatory.
	if port := get("system", "server", "port"); !port.Mandatory {
		t.Errorf("port = %s", js(port))
	}
	if old := get("system", "server", "old"); old.Status != "deprecated" {
		t.Errorf("old = %s", js(old))
	}
	if f := get("system", "server", "fancy"); js(f.IfFeatures) != `["fancy"]` {
		t.Errorf("fancy = %s", js(f))
	}
	dns := get("system", "dns")
	if dns.Kind != "leaf-list" || dns.MaxElements != "3" || dns.OrderedBy != "user" {
		t.Errorf("dns = %s", js(dns))
	}
	if tls := get("system", "tls"); tls.Presence != "TLS is on." {
		t.Errorf("tls = %s", js(tls))
	}
	c := get("system", "checked")
	if js(c.When) != `["../hostname != 'x'"]` || js(c.Must) != `["string-length(.) > 2"]` {
		t.Errorf("checked = %s", js(c))
	}
	tr2 := get("system", "transport")
	if tr2.Kind != "choice" || !tr2.Mandatory {
		t.Errorf("transport = %s", js(tr2))
	}
	// A case's and a choice's nodes bind by their data path: no choice or
	// case in it.
	if kp := get("system", "transport", "tcp", "keepalive"); kp.Binding != "ex-tree:system/keepalive" {
		t.Errorf("keepalive binding = %q", kp.Binding)
	}
	if st := get("state", "uptime"); st.Config != "ro" {
		t.Errorf("uptime = %s", js(st))
	}
	if sub := get("sub-data", "v"); sub.File != "ex-tree-sub" || sub.Line == 0 {
		t.Errorf("a submodule's node is in its file: %s", js(sub))
	}
	if len(tr.Augments) != 1 || tr.Augments[0].Target != "/tt:global" {
		t.Fatalf("augments = %s", js(tr.Augments))
	}
	if len(tr.RPCs) != 3 || len(tr.Notifications) != 1 {
		t.Errorf("rpcs %d, notifications %d", len(tr.RPCs), len(tr.Notifications))
	}
}

func lineOf(t *testing.T, file, prefix string) int {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, prefix) {
			return i + 1
		}
	}
	t.Fatalf("no line %q in %s", prefix, file)
	return 0
}

// TestTreeErrors: a module that doesn't parse, or whose import isn't
// found, is an error naming the cause, not an empty or partial tree.
func TestTreeErrors(t *testing.T) {
	none := func(string) (Source, bool) { return Source{}, false }
	if _, err := BuildTree(Source{Name: "x", Content: "module x {"}, none); err == nil {
		t.Error("a module that doesn't parse built a tree")
	}
	src := `module a { yang-version 1.1; namespace "urn:a"; prefix a; import b { prefix b; } leaf x { type b:t; } }`
	_, err := BuildTree(Source{Name: "a", Content: src}, none)
	if err == nil || !strings.Contains(err.Error(), "b") {
		t.Errorf("missing import: err = %v", err)
	}
	if _, err := BuildTree(Source{Name: "x", Content: "container c;"}, none); err == nil {
		t.Error("text that is no module built a tree")
	}
}
