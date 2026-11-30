package n2g

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/keyorder"
)

func noTraverse(d interface{}, path []string) (interface{}, error) { return d, nil }

func links(items ...map[string]interface{}) []interface{} {
	l := make([]interface{}, len(items))
	for i, it := range items {
		l[i] = it
	}
	return []interface{}{l}
}

// TestFormatUnsupported: what gottp doesn't port fails, saying so (#277).
func TestFormatUnsupported(t *testing.T) {
	data := links(map[string]interface{}{"source": "a", "target": "b"})
	for name, tc := range map[string]struct {
		settings map[string]interface{}
		data     []interface{}
		want     string
	}{
		"drawio":        {map[string]interface{}{"module": "drawio"}, data, `module "drawio"`},
		"DrawIO":        {map[string]interface{}{"module": "DrawIO"}, data, `module "DrawIO"`},
		"algo":          {map[string]interface{}{"algo": "kk"}, data, "algo=kk"},
		"from_csv":      {map[string]interface{}{"method": "from_csv"}, data, `method "from_csv"`},
		"layout":        {map[string]interface{}{"method": "layout"}, data, `method "layout"`},
		"no method":     {map[string]interface{}{"method": "nope"}, data, "AttributeError: 'yed_diagram' object has no attribute 'nope'"},
		"method_kwargs": {map[string]interface{}{"method_kwargs": map[string]interface{}{"x": 1}}, data, "from_list() got an unexpected keyword argument 'x'"},
		"svg node":      {nil, links(map[string]interface{}{"source": map[string]interface{}{"id": "a", "pic": "router"}, "target": "b"}), "an SVG node"},
		"bad kwarg":     {nil, links(map[string]interface{}{"source": "a", "target": "b", "color": "x"}), "add_link() got an unexpected keyword argument 'color'"},
		"no target":     {nil, links(map[string]interface{}{"source": "a"}), "missing 1 required positional argument: 'target'"},
		"int label":     {nil, links(map[string]interface{}{"source": "a", "target": "b", "label": 1}), "AttributeError: 'int' object has no attribute 'strip'"},
		"markup id":     {nil, links(map[string]interface{}{"source": `a"b`, "target": "b"}), "unescaped"},
		"update kwarg": {map[string]interface{}{"node_duplicates": "update"}, links(
			map[string]interface{}{"source": "a", "target": "b"},
			map[string]interface{}{"source": map[string]interface{}{"id": "a", "url": "u"}, "target": "b"}), "update_node() got an unexpected keyword argument 'url'"},
		"not a list": {nil, []interface{}{"x"}, "argument after ** must be a mapping"},
		// #417 review: a key "{bad" panicked; a tag that isn't an XML name
		// made a diagram where N2G's parser fails; pairs aren't a dict.
		"unclosed qname": {nil, links(map[string]interface{}{"source": "a", "target": "b", "attributes": map[string]interface{}{
			"LineStyle": map[string]interface{}{"{bad": "v"}}}), `the attribute name "{bad"`},
		"tag not a name": {nil, links(map[string]interface{}{"source": "a", "target": "b", "attributes": map[string]interface{}{
			"1abc": map[string]interface{}{"k": "v"}}}), `the attributes tag "1abc"`},
		"tag dash": {nil, links(map[string]interface{}{"source": "a", "target": "b", "attributes": map[string]interface{}{
			"-x": map[string]interface{}{"k": "v"}}}), `the attributes tag "-x"`},
		"pairs": {nil, links(map[string]interface{}{"source": "a", "target": "b", "attributes": map[string]interface{}{
			"Fill": []interface{}{[]interface{}{"color", "#fff"}}}}), "given as list, not a dict"},
	} {
		settings := tc.settings
		if settings == nil {
			settings = map[string]interface{}{}
		}
		_, _, err := Format(tc.data, settings, nil, noTraverse)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, tc.want)
		}
	}
}

// TestFormatUnknownModule: TTP logs an unknown module and returns the data.
func TestFormatUnknownModule(t *testing.T) {
	data := links(map[string]interface{}{"source": "a", "target": "b"})
	out, keep, err := Format(data, map[string]interface{}{"module": "graphviz"}, nil, noTraverse)
	if err != nil || !keep || out == nil {
		t.Fatalf("got %v %v %v", out, keep, err)
	}
}

// TestToString: ElementTree's serialization: used namespaces declared on
// the root sorted by prefix, attributes in order, escaping, empty elements.
func TestToString(t *testing.T) {
	el, err := fromString(`<?xml version="1.0"?>
<a xmlns="http://graphml.graphdrawing.org/xmlns" xmlns:y="http://www.yworks.com/xml/graphml" xmlns:q="urn:q" z="1" b="&amp;&#10;"><!--c-->
  <y:b q:k="v">t &lt; u</y:b><c/>tail</a>`)
	if err != nil {
		t.Fatal(err)
	}
	got := toString(el)
	want := `<_default_ns_:a xmlns:_default_ns_="http://graphml.graphdrawing.org/xmlns" xmlns:ns2="urn:q" xmlns:y="http://www.yworks.com/xml/graphml" z="1" b="&amp;&#10;">` + "\n  " + `<y:b ns2:k="v">t &lt; u</y:b><_default_ns_:c />tail</_default_ns_:a>`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestAttributesKeyOrder: attributes' new tags and attributes go in the
// order Keys gives, the results' (#414), as N2G writes a dict's items.
func TestAttributesKeyOrder(t *testing.T) {
	ztag := map[string]interface{}{"zb": "1", "za": "2"}
	atag := map[string]interface{}{"y": "3", "x": "4"}
	attrs := map[string]interface{}{"ZTag": ztag, "ATag": atag}
	keys := func(m map[string]interface{}) []string {
		switch len(m) {
		case 2:
			if _, ok := m["ZTag"]; ok {
				return []string{"ZTag", "ATag"}
			}
			if _, ok := m["zb"]; ok {
				return []string{"zb", "za"}
			}
			if _, ok := m["y"]; ok {
				return []string{"y", "x"}
			}
		}
		return keyorder.Sorted(m)
	}
	data := links(map[string]interface{}{"source": "a", "target": "b", "attributes": attrs})
	out, _, err := Format(data, map[string]interface{}{}, keys, noTraverse)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<y:ZTag zb="1" za="2" /><y:ATag y="3" x="4" />`; !strings.Contains(out.(string), want) {
		t.Errorf("got %s, want it to hold %s", out, want)
	}
	out, _, err = Format(data, map[string]interface{}{}, nil, noTraverse)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<y:ATag x="4" y="3" /><y:ZTag za="2" zb="1" />`; !strings.Contains(out.(string), want) {
		t.Errorf("sorted: got %s, want it to hold %s", out, want)
	}
}

// TestUnexpectedKwargKeyOrder: with several unexpected keyword arguments,
// Python's TypeError names the first one **dict passes, in the dict's
// order: Keys's, the results' (#414).
func TestUnexpectedKwargKeyOrder(t *testing.T) {
	keys := func(m map[string]interface{}) []string {
		if _, ok := m["zcolor"]; ok {
			return []string{"zcolor", "source", "acolor", "target"}
		}
		if _, ok := m["zurl"]; ok {
			return []string{"id", "zurl", "aurl"}
		}
		return keyorder.Sorted(m)
	}
	link := links(map[string]interface{}{"source": "a", "target": "b", "zcolor": "x", "acolor": "y"})
	for _, tc := range []struct {
		name     string
		settings map[string]interface{}
		data     []interface{}
		keys     keyorder.KeysFunc
		want     string
	}{
		{"add_link", nil, link, keys, "add_link() got an unexpected keyword argument 'zcolor'"},
		{"add_link sorted", nil, link, nil, "add_link() got an unexpected keyword argument 'acolor'"},
		{"update_node", map[string]interface{}{"node_duplicates": "update"}, links(
			map[string]interface{}{"source": "a", "target": "b"},
			map[string]interface{}{"source": map[string]interface{}{"id": "a", "zurl": "u", "aurl": "v"}, "target": "b"}),
			keys, "update_node() got an unexpected keyword argument 'zurl'"},
	} {
		settings := tc.settings
		if settings == nil {
			settings = map[string]interface{}{}
		}
		_, _, err := Format(tc.data, settings, tc.keys, noTraverse)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one with %q", tc.name, err, tc.want)
		}
	}
}
