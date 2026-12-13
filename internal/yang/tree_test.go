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
func dirLookup(t *testing.T, dirs ...string) func(string, string) (Source, bool) {
	t.Helper()
	return func(name, rev string) (Source, bool) {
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
				if strings.HasPrefix(n, name+"@") && strings.HasSuffix(n, ".yang") && (rev == "" && n > best || n == name+"@"+rev+".yang") {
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
	// The shapes of the #883 review: implicit cases in input, output and
	// notifications, a uses' augment, refines, if-feature pruning, a
	// nested notification, augments' config and order, submodule trees.
	{"testdata/tree/ex-tree-shapes@2025-03-01.yang", "ex-tree-shapes"},
	{"testdata/tree/ex-tree-shapes-a@2025-03-01.yang", "ex-tree-shapes-a"},
	{"testdata/tree/ex-tree-shapes-b@2025-03-01.yang", "ex-tree-shapes-b"},
	{"testdata/tree/ex-tree-shapes-c@2025-03-01.yang", "ex-tree-shapes-c"},
	// The shapes of the #883 re-check: an empty rpc and action, augments
	// of an rpc's absent input and output, a node an augment adds to
	// another module's choice (no implicit case drawn), an empty key list.
	{"testdata/tree/ex-tree-ops@2025-04-01.yang", "ex-tree-ops"},
	{"testdata/tree/ex-tree-ops-aug@2025-04-01.yang", "ex-tree-ops-aug"},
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
	// A choice's column is as wide as all its cases' nodes, shown or not,
	// as pyang sizes it (#883).
	wt := buildFileTree(t, "testdata/tree/ex-tree-width@2025-05-01.yang")
	want, err := os.ReadFile(filepath.Join("testdata", "tree", "ex-tree-width-path-case.tree"))
	if err != nil {
		t.Fatal(err)
	}
	if sub, ok := wt.Filter("/top/ch/x/x1"); !ok || sub.Text() != string(want) {
		t.Errorf("path through a choice: got\n%s\nwant\n%s", sub.Text(), want)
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
	if w.Range != "0..100" || js(w.Default) != `["1"]` || w.Units != "percent" {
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

// TestTreeShapeDetails pins the details (the JSON) of the shapes the
// #883 review found: refines applied (config, default, must, presence,
// description), invert-match patterns, a leaf-list's defaults, bits, an
// implicit decimal64 range, inherited when conditions, a nested
// notification's nodes, and pruned if-features.
func TestTreeShapeDetails(t *testing.T) {
	tr := buildFileTree(t, "testdata/tree/ex-tree-shapes@2025-03-01.yang")
	get := func(nodes []*TreeNode, names ...string) *TreeNode {
		t.Helper()
		n := findNode(nodes, names...)
		if n == nil {
			t.Fatalf("no node %v", names)
		}
		return n
	}
	js := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	when := `["../sh:flag = 'on'"]`
	if a := get(tr.Data, "top", "a"); js(a.Must) != `["../m = 'ok'"]` || a.Description != "Refined a." || js(a.InheritedWhen) != when {
		t.Errorf("a (refined must, description; the uses' when) = %s", js(a))
	}
	if d := get(tr.Data, "top", "d"); js(d.Default) != `["refined"]` {
		t.Errorf("d (refined default) = %s", js(d))
	}
	if dl := get(tr.Data, "top", "dl"); js(dl.Default) != `["y"]` {
		t.Errorf("dl (refined default) = %s", js(dl))
	}
	if c := get(tr.Data, "top", "c"); c.Presence != "Refined presence." {
		t.Errorf("c (refined presence) = %s", js(c))
	}
	if ch := get(tr.Data, "top", "ch"); js(ch.Default) != `["c2"]` {
		t.Errorf("ch (refined default) = %s", js(ch))
	}
	if st := get(tr.Data, "top", "st"); st.Config != "ro" {
		t.Errorf("st (refine config false) = %s", js(st))
	}
	if added := get(tr.Data, "top", "inner", "added"); added.Config != "rw" || js(added.InheritedWhen) != when {
		t.Errorf("added (a uses' augment) = %s", js(added))
	}
	if ll := get(tr.Data, "top", "ll"); js(ll.Default) != `["5","7"]` {
		t.Errorf("ll (two defaults) = %s", js(ll))
	}
	if s2 := get(tr.Data, "top", "s2"); js(s2.Patterns) != `["[a-z]+"]` || js(s2.InvertMatchPatterns) != `["x.*"]` {
		t.Errorf("s2 (invert-match) = %s", js(s2))
	}
	if f := get(tr.Data, "top", "flags"); js(f.Bits) != `["up","down"]` {
		t.Errorf("flags (bits) = %s", js(f))
	}
	if r := get(tr.Data, "top", "ratio"); r.Range != "" {
		t.Errorf("ratio (decimal64, no range stated) = %s", js(r))
	}
	if r := get(tr.Data, "top", "ratio2"); r.Range != "0.00..1.00" {
		t.Errorf("ratio2 = %s", js(r))
	}
	if why := get(tr.Data, "top", "l", "changed", "why"); why.Config != "" {
		t.Errorf("why (a nested notification's node) = %s", js(why))
	}
	if n := findNode(tr.Data, "top", "gone"); n != nil {
		t.Errorf(`gone (if-feature "not fa") is shown: %s`, js(n))
	}
	if onb := get(tr.Data, "top", "pick", "on-b"); onb.Kind != "case" || len(onb.Children) != 0 {
		t.Errorf(`on-b (if-feature "fa and not fb") = %s`, js(onb))
	}
	var sys *TreeAugment
	for _, a := range tr.Augments {
		if a.Target == "/tb:sys" {
			sys = a
		}
	}
	if sys == nil {
		t.Fatalf("no augment /tb:sys: %s", js(tr.Augments))
	}
	if x := get(sys.Nodes, "extra"); js(x.InheritedWhen) != `["tb:name = 'x'"]` || js(x.IfFeatures) != `["fa"]` {
		t.Errorf("extra (the augment's when and if-feature) = %s", js(x))
	}
}

// TestTreeImportRevision: an import's revision-date reaches the lookup.
func TestTreeImportRevision(t *testing.T) {
	file := "testdata/tree/ex-tree-shapes@2025-03-01.yang"
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	inner := dirLookup(t, filepath.Dir(file))
	asked := map[string]string{}
	if _, err := BuildTree(Source{Name: "ex-tree-shapes", Content: string(b)}, func(name, rev string) (Source, bool) {
		asked[name] = rev
		return inner(name, rev)
	}); err != nil {
		t.Fatal(err)
	}
	if asked["ex-tree-base"] != "2025-01-01" {
		t.Errorf("ex-tree-base asked for revision %q, want 2025-01-01", asked["ex-tree-base"])
	}
}

// TestPickRevision: an asked-for revision wins when there is one, else the
// latest; of equal revisions, the first.
func TestPickRevision(t *testing.T) {
	c := []ModuleCandidate{{"a", "2024-01-01"}, {"b", "2025-01-01"}, {"c", "2025-01-01"}, {"d", ""}}
	for _, tc := range []struct {
		rev  string
		want int
	}{{"", 1}, {"2024-01-01", 0}, {"2023-01-01", 1}} {
		if got := PickRevision(c, tc.rev); got != tc.want {
			t.Errorf("PickRevision(%q) = %d, want %d", tc.rev, got, tc.want)
		}
	}
	if PickRevision(nil, "") != -1 {
		t.Error("no candidates picked one")
	}
	for text, want := range map[string]string{
		"module m {\n revision 2024-01-01;\n revision \"2025-02-03\" { }\n}": "2025-02-03",
		// One line (#883).
		"module m { namespace \"u\"; prefix m; revision 2024-05-06; revision 2023-01-01; }": "2024-05-06",
		// A description line that starts with "revision" is no revision.
		"module m {\n description\n  \"text\n   revision 2099-01-01 is not\";\n revision 2024-01-01;\n}": "2024-01-01",
		"module m {\n // revision 2099-01-01\n revision 2024-01-01;\n}":                                  "2024-01-01",
		// A submodule's own revisions; none at all.
		"submodule s { belongs-to m { prefix m; } revision 2022-02-02; }": "2022-02-02",
		"module m { prefix m; }": "",
		// A revision inside a statement that isn't the module's is not its.
		"module m { import x { prefix x; revision-date 2099-01-01; } revision 2020-01-01; }": "2020-01-01",
	} {
		if got := ModuleRevision(text); got != want {
			t.Errorf("ModuleRevision(%q) = %q, want %q", text, got, want)
		}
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
	none := func(string, string) (Source, bool) { return Source{}, false }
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

// TestTreeOpsDetails pins the JSON of the #883 re-check's shapes: an
// empty action is an action with no binding; a node an augment adds to
// another module's choice binds through the choice; a typedef's default
// and units are shown, marked as the type's.
func TestTreeOpsDetails(t *testing.T) {
	tr := buildFileTree(t, "testdata/tree/ex-tree-ops@2025-04-01.yang")
	js := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	if r := findNode(tr.Data, "sys", "restart"); r == nil || r.Kind != "action" || r.Config != "-x" || r.Binding != "" {
		t.Errorf("restart (an empty action) = %s", js(r))
	}
	if l := findNode(tr.Data, "sys", "label"); l == nil || js(l.Default) != `["abc"]` || !l.DefaultFromType || l.Units != "" {
		t.Errorf("label (the typedef's default) = %s", js(l))
	}
	if l := findNode(tr.Data, "sys", "load"); l == nil || l.Units != "percent" || !l.UnitsFromType || l.Default != nil {
		t.Errorf("load (the typedef's units) = %s", js(l))
	}
	if l := findNode(tr.Data, "sys", "load2"); l == nil || l.Units != "per-cent" || l.UnitsFromType || js(l.Default) != `["5"]` || l.DefaultFromType {
		t.Errorf("load2 (its own units and default) = %s", js(l))
	}
	ta := buildFileTree(t, "testdata/tree/ex-tree-ops-aug@2025-04-01.yang")
	var sec *TreeAugment
	for _, a := range ta.Augments {
		if a.Target == "/op:sys/op:mode" {
			sec = a
		}
	}
	if sec == nil || len(sec.Nodes) != 2 || sec.Nodes[0].Kind != "leaf" || sec.Nodes[0].Binding != "ex-tree-ops:sys/manual" || sec.Nodes[1].Kind != "case" {
		t.Fatalf("augment /op:sys/op:mode = %s", js(sec))
	}
	for _, a := range ta.Augments {
		if a.Target == "/op:reset/op:output" && (len(a.Nodes) != 1 || a.Nodes[0].Config != "ro" || a.Nodes[0].Binding != "") {
			t.Errorf("augment of the empty output = %s", js(a))
		}
	}
}
