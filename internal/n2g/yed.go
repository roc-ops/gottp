package n2g

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/keyorder"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// Unsupported is the error for an N2G feature gottp doesn't port.
type Unsupported struct{ What string }

func (e *Unsupported) Error() string {
	return fmt.Sprintf("format=\"n2g\": %s is not supported by gottp: it ports N2G's yEd diagram built with method from_list or from_dict, without a layout (#277)", e.What)
}

func unsupported(format string, a ...interface{}) error {
	return &Unsupported{What: fmt.Sprintf(format, a...)}
}

// pyError is a Python exception N2G raises, which Python TTP doesn't
// catch, so its parse fails.
func pyError(typ, format string, a ...interface{}) error {
	return fmt.Errorf("format=\"n2g\": N2G raises %s: %s", typ, fmt.Sprintf(format, a...))
}

const (
	nsGraphML = "http://graphml.graphdrawing.org/xmlns"
	nsY       = "http://www.yworks.com/xml/graphml"
)

// Yed is N2G's yed_diagram.
type Yed struct {
	drawing   *element
	graphRoot *element
	yAttr     map[string]map[string]string
	nodeDups  string
	linkDups  string
	edgesIDs  map[string]bool
	nodesIDs  map[string]string
	// Keys gives a dict's keys in Python's order, the order TTP's
	// results have them in (#414), which an attributes dict's tags and
	// attributes are written in; nil sorts them.
	Keys keyorder.KeysFunc
}

// NewYed is yed_diagram(node_duplicates=..., link_duplicates=...).
func NewYed(nodeDuplicates, linkDuplicates string) (*Yed, error) {
	drawing, err := fromString(graphXML)
	if err != nil {
		return nil, err
	}
	y := &Yed{drawing: drawing, nodeDups: nodeDuplicates, linkDups: linkDuplicates,
		yAttr: map[string]map[string]string{}, edgesIDs: map[string]bool{}, nodesIDs: map[string]string{}}
	for _, c := range drawing.children {
		switch c.tag {
		case "{" + nsGraphML + "}graph":
			if y.graphRoot == nil {
				y.graphRoot = c
			}
		case "{" + nsGraphML + "}key":
			name, ok := c.get("attr.name")
			if !ok {
				name, _ = c.get("yfiles.type")
			}
			forv, _ := c.get("for")
			id, _ := c.get("id")
			if y.yAttr[forv] == nil {
				y.yAttr[forv] = map[string]string{}
			}
			y.yAttr[forv][name] = id
		}
	}
	return y, nil
}

// DumpXML is yed_diagram.dump_xml.
func (y *Yed) DumpXML() string {
	s := toString(y.drawing)
	s = strings.ReplaceAll(s, "_default_ns_:", "")
	return strings.ReplaceAll(s, ":_default_ns_", "")
}

// FromList is yed_diagram.from_list: add_link(**edge) for each item that
// Python takes as true.
func (y *Yed) FromList(data interface{}) error {
	items, err := iterate(data, "from_list")
	if err != nil {
		return err
	}
	for _, edge := range items {
		if !truthy(edge) {
			continue
		}
		kw, err := kwargsOf(edge, "add_link")
		if err != nil {
			return err
		}
		if err := y.addLinkKw(kw, y.keysOf(edge)); err != nil {
			return err
		}
	}
	return nil
}

// FromDict is yed_diagram.from_dict: its nodes, then links, then edges.
func (y *Yed) FromDict(data interface{}) error {
	m, ok := data.(map[string]interface{})
	if !ok {
		return pyError("AttributeError", "'%s' object has no attribute 'get'", typeName(data))
	}
	if nodes, ok := m["nodes"]; ok {
		items, err := iterate(nodes, "from_dict")
		if err != nil {
			return err
		}
		for _, n := range items {
			kw, err := kwargsOf(n, "add_node")
			if err != nil {
				return err
			}
			id, ok := kw["id"]
			if !ok {
				return pyError("TypeError", "yed_diagram.add_node() missing 1 required positional argument: 'id'")
			}
			delete(kw, "id")
			if err := y.addNode(id, kw); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{"links", "edges"} {
		v, ok := m[key]
		if !ok {
			continue
		}
		items, err := iterate(v, "from_dict")
		if err != nil {
			return err
		}
		for _, l := range items {
			kw, err := kwargsOf(l, "add_link")
			if err != nil {
				return err
			}
			if err := y.addLinkKw(kw, y.keysOf(l)); err != nil {
				return err
			}
		}
	}
	return nil
}

func iterate(v interface{}, fn string) ([]interface{}, error) {
	switch x := v.(type) {
	case []interface{}:
		return x, nil
	case map[string]interface{}:
		if len(x) == 0 {
			return nil, nil
		}
		// Iterating a dict gives its keys, which ** can't unpack.
		return nil, pyError("TypeError", "yed_diagram.%s argument after ** must be a mapping, not str", fn)
	case string:
		if x == "" {
			return nil, nil
		}
		return nil, pyError("TypeError", "argument after ** must be a mapping, not str")
	case nil:
		return nil, pyError("TypeError", "'NoneType' object is not iterable")
	}
	return nil, pyError("TypeError", "'%s' object is not iterable", typeName(v))
}

// keysOf is the keys of v, a dict, in the order Python's dict has them
// (y.Keys), the order of the keyword arguments **v passes; nil for any
// other value.
func (y *Yed) keysOf(v interface{}) []string {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil
	}
	return keyorder.Of(y.Keys, m)
}

// firstUnexpected is the first key of kw, in order (the keyword arguments'
// order), that known doesn't hold: the one Python's TypeError names. Keys
// of kw that order lacks come after, sorted. "" when there is none.
func firstUnexpected(kw map[string]interface{}, order []string, known func(string) bool) string {
	for _, k := range order {
		if _, ok := kw[k]; ok && !known(k) {
			return k
		}
	}
	var rest []string
	for k := range kw {
		if !known(k) && !slices.Contains(order, k) {
			rest = append(rest, k)
		}
	}
	if len(rest) == 0 {
		return ""
	}
	sort.Strings(rest)
	return rest[0]
}

func kwargsOf(v interface{}, fn string) (map[string]interface{}, error) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, pyError("TypeError", "yed_diagram.%s() argument after ** must be a mapping, not %s", fn, typeName(v))
	}
	out := make(map[string]interface{}, len(m))
	for k, val := range m {
		out[k] = val
	}
	return out, nil
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []interface{}:
		return len(x) > 0
	case map[string]interface{}:
		return len(x) > 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

func typeName(v interface{}) string {
	return pymethod.TypeName(v)
}

// pyStr is str(v) for a value put into an XML template or a link id.
func pyStr(v interface{}) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case bool, int, int64, *big.Int, float64, nil:
		return pymethod.Str(x), nil
	}
	return "", unsupported("a %s value where N2G formats a str", typeName(v))
}

// strArg is a value N2G calls a str method on: a str, or Python's
// AttributeError.
func strArg(v interface{}, method string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", pyError("AttributeError", "'%s' object has no attribute '%s'", typeName(v), method)
	}
	return s, nil
}

func pyStrip(s string) string {
	return strings.TrimFunc(s, pymethod.IsSpace)
}

// xmlValue checks a value N2G formats into an XML template's attribute,
// which ElementTree then parses: markup characters would change what it
// parses (or make it fail), which gottp doesn't reproduce.
func xmlValue(v interface{}) (string, error) {
	s, err := pyStr(v)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(s, "&<\"\t\n\r") {
		return "", unsupported("the value %q, with a character that N2G formats into its XML unescaped", s)
	}
	return s, nil
}

func formatTemplate(tpl string, values map[string]string) string {
	pairs := make([]string, 0, 2*len(values))
	for k, v := range values {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

// findChild finds a direct child by tag.
func findChild(e *element, tag string) *element {
	for _, c := range e.children {
		if c.tag == tag {
			return c
		}
	}
	return nil
}

func (y *Yed) dataElement(key, text string) *element {
	return &element{tag: "data", attrs: []attr{{"key", key}}, text: strPtr(pyStrip(text))}
}

func labelElement(tpl string, label *string, path string, k, v string) (*element, error) {
	el, err := fromString(tpl)
	if err != nil {
		return nil, err
	}
	if label != nil {
		el.text = strPtr(*label)
	}
	target := el
	if path != "" {
		target = findChild(el, path)
	}
	target.set(k, v)
	return el, nil
}

// nodeExists is yed_diagram._node_exists; update runs update_node with
// kwargs, whose keys order gives in their order.
func (y *Yed) nodeExists(id string, kwargs map[string]interface{}, order []string) (bool, error) {
	if _, ok := y.nodesIDs[id]; !ok {
		return false, nil
	}
	if y.nodeDups == "update" {
		return true, y.updateNode(id, kwargs, order)
	}
	return true, nil
}

// addNode is yed_diagram.add_node.
func (y *Yed) addNode(id interface{}, kwargs map[string]interface{}) error {
	if g, ok := kwargs["group"]; ok {
		if _, err := strArg(g, "strip"); err != nil {
			return err
		}
	}
	if p, ok := kwargs["pic"]; ok {
		s, err := strArg(p, "strip")
		if err != nil {
			return err
		}
		if pyStrip(s) != "" {
			return unsupported("an SVG node (pic=%q)", s)
		}
	}
	return y.addShapeNode(id, kwargs)
}

// addShapeNode is yed_diagram.add_shape_node.
func (y *Yed) addShapeNode(idv interface{}, kwargs map[string]interface{}) error {
	arg := func(k string, def interface{}) interface{} {
		if v, ok := kwargs[k]; ok {
			return v
		}
		return def
	}
	label, top, bottom := arg("label", ""), arg("top_label", ""), arg("bottom_label", "")
	attributes := arg("attributes", nil)
	if !truthy(attributes) {
		attributes = map[string]interface{}{}
	}
	description := arg("description", "")
	id, ok := idv.(string)
	if !ok {
		return unsupported("a %s node id", typeName(idv))
	}
	exists, err := y.nodeExists(id, map[string]interface{}{"label": label, "top_label": top, "bottom_label": bottom, "attributes": attributes, "description": description}, nil)
	if err != nil || exists {
		return err
	}
	y.nodesIDs[id] = id
	vals := map[string]string{"attrib_id": y.yAttr["node"]["nodegraphics"]}
	for k, def := range map[string]interface{}{"id": id, "shape_type": "roundrectangle", "width": 120, "height": 60, "x_pos": 200, "y_pos": 150} {
		s, err := xmlValue(arg(k, def))
		if err != nil {
			return err
		}
		switch k {
		case "x_pos":
			k = "x"
		case "y_pos":
			k = "y"
		}
		vals[k] = s
	}
	node, err := fromString(formatTemplate(shapeNodeXML, vals))
	if err != nil {
		return err
	}
	if s, ok := label.(string); ok && s == "" {
		label = id
	}
	shape := findChild(findChild(node, "{"+nsGraphML+"}data"), "{"+nsY+"}ShapeNode")
	for _, l := range []struct {
		pos  string
		text interface{}
	}{{"c", label}, {"t", top}, {"b", bottom}} {
		s, err := strArg(l.text, "strip")
		if err != nil {
			return err
		}
		if pyStrip(s) != "" {
			el, err := labelElement(nodeLabelXML, &s, "", "modelPosition", l.pos)
			if err != nil {
				return err
			}
			shape.appendChild(el)
		}
	}
	if description != "" {
		s, err := strArg(description, "strip")
		if err != nil {
			return err
		}
		node.appendChild(y.dataElement(y.yAttr["node"]["description"], s))
	}
	if url := arg("url", ""); url != "" {
		s, err := strArg(url, "strip")
		if err != nil {
			return err
		}
		node.appendChild(y.dataElement(y.yAttr["node"]["url"], s))
	}
	meta, err := jsonObject([2]string{"id", id})
	if err != nil {
		return err
	}
	node.appendChild(y.dataElement(y.yAttr["node"]["nmetadata"], meta))
	if err := setAttributes(shape, attributes, y.Keys); err != nil {
		return err
	}
	y.graphRoot.appendChild(node)
	return nil
}

// jsonObject is json.dumps of a dict of str values, in the given order.
func jsonObject(pairs ...[2]string) (string, error) {
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		k, err := pyjson.Dumps(p[0])
		if err != nil {
			return "", err
		}
		v, err := pyjson.Dumps(p[1])
		if err != nil {
			return "", err
		}
		parts[i] = k + ": " + v
	}
	return "{" + strings.Join(parts, ", ") + "}", nil
}

// setAttributes is yed_diagram.set_attributes: each tag's attributes go
// to every existing child whose tag contains the name, or to a new
// y:<tag> child. The tags, and each tag's attributes, go in keys's order,
// the dicts' order in TTP's results (#414); sorted when keys is nil.
func setAttributes(el *element, attributes interface{}, keys keyorder.KeysFunc) error {
	m, ok := attributes.(map[string]interface{})
	if !ok {
		return pyError("AttributeError", "'%s' object has no attribute 'items'", typeName(attributes))
	}
	children := append([]*element(nil), el.children...)
	for _, tag := range keyorder.Of(keys, m) {
		attribsV := m[tag]
		attribs, ok := attribsV.(map[string]interface{})
		if !ok {
			return unsupported("attributes for tag %s given as %s, not a dict", tag, typeName(attribsV))
		}
		for k := range attribs {
			if strings.HasPrefix(k, "{") && !strings.Contains(k, "}") {
				return unsupported("the attribute name %q (Python's ElementTree raises ValueError)", k)
			}
		}
		attribKeys := keyorder.Of(keys, attribs)
		update := func(e *element) error {
			for _, k := range attribKeys {
				v := attribs[k]
				s, ok := v.(string)
				if !ok {
					return pyError("TypeError", "cannot serialize %s (type %s)", pymethod.Str(v), typeName(v))
				}
				e.set(k, s)
			}
			return nil
		}
		exists := false
		for _, c := range children {
			if strings.Contains(c.tag, tag) {
				if err := update(c); err != nil {
					return err
				}
				exists = true
			}
		}
		if !exists {
			if !xmlNCName.MatchString(tag) {
				return unsupported("the attributes tag %q", tag)
			}
			n, err := fromString(`<y:` + tag + ` xmlns:y="` + nsY + `"/>`)
			if err != nil {
				return err
			}
			if err := update(n); err != nil {
				return err
			}
			el.appendChild(n)
		}
	}
	return nil
}

var updateNodeParams = map[string]bool{"label": true, "top_label": true, "bottom_label": true, "attributes": true, "description": true, "width": true, "height": true}

// updateNode is yed_diagram.update_node; order is kwargs' keys in the
// order they are passed.
func (y *Yed) updateNode(id string, kwargs map[string]interface{}, order []string) error {
	if k := firstUnexpected(kwargs, order, func(k string) bool { return updateNodeParams[k] }); k != "" {
		return pyError("TypeError", "yed_diagram.update_node() got an unexpected keyword argument '%s'", k)
	}
	nid := id
	if v, ok := y.nodesIDs[id]; ok {
		nid = v
	}
	if strings.Contains(nid, "'") {
		return unsupported("the node id %q, with a ' that N2G's ElementTree path can't hold", nid)
	}
	var node *element
	for _, c := range y.graphRoot.children {
		if v, ok := c.get("id"); ok && c.tag == "{"+nsGraphML+"}node" && v == nid {
			node = c
			break
		}
	}
	if node == nil {
		return nil // N2G logs "cannot find node" and returns
	}
	opt := func(k string) (*string, error) {
		v, ok := kwargs[k]
		if !ok || v == nil {
			return nil, nil
		}
		s, ok := v.(string)
		if !ok {
			return nil, pyError("TypeError", "cannot serialize %s (type %s)", pymethod.Str(v), typeName(v))
		}
		return &s, nil
	}
	label, err := opt("label")
	if err != nil {
		return err
	}
	top, err := opt("top_label")
	if err != nil {
		return err
	}
	bottom, err := opt("bottom_label")
	if err != nil {
		return err
	}
	shape := findChild(findChild(node, "{"+nsGraphML+"}data"), "{"+nsY+"}ShapeNode")
	if shape == nil {
		return nil // N2G logs "Failed to find ShapeNode" and returns
	}
	attributes := kwargs["attributes"]
	if !truthy(attributes) {
		attributes = map[string]interface{}{}
	}
	if err := setAttributes(shape, attributes, y.Keys); err != nil {
		return err
	}
	if d := kwargs["description"]; truthy(d) {
		s, err := strArg(d, "strip")
		if err != nil {
			return err
		}
		// N2G looks for a y:data element, which it never makes, so it
		// always appends one, to the ShapeNode.
		shape.appendChild(y.dataElement(y.yAttr["node"]["description"], s))
	}
	type lab struct {
		pos  string
		text *string
	}
	labels := []lab{{"c", label}, {"n", label}, {"t", top}, {"b", bottom}}
	for _, c := range shape.children {
		if c.tag != "{"+nsY+"}NodeLabel" {
			continue
		}
		pos, _ := c.get("modelPosition")
		for i, l := range labels {
			if l.pos == pos && l.text != nil {
				c.text = strPtr(*l.text)
				labels = append(labels[:i], labels[i+1:]...)
				break
			}
		}
	}
	for _, l := range labels {
		if l.text == nil {
			continue
		}
		el, err := labelElement(nodeLabelXML, l.text, "", "modelPosition", l.pos)
		if err != nil {
			return err
		}
		shape.appendChild(el)
	}
	geometry := findChild(shape, "{"+nsY+"}Geometry")
	for _, k := range []string{"width", "height"} {
		if v := kwargs[k]; truthy(v) && geometry != nil {
			s, err := pyStr(v)
			if err != nil {
				return err
			}
			geometry.set(k, s)
		}
	}
	return nil
}

var addLinkParams = []string{"source", "target", "label", "src_label", "trgt_label", "description", "attributes", "url", "link_id"}

// addLinkKw is add_link(**kw); order is kw's keys in the dict's order.
func (y *Yed) addLinkKw(kw map[string]interface{}, order []string) error {
	if k := firstUnexpected(kw, order, func(k string) bool { return slices.Contains(addLinkParams, k) }); k != "" {
		return pyError("TypeError", "yed_diagram.add_link() got an unexpected keyword argument '%s'", k)
	}
	for _, p := range []string{"source", "target"} {
		if _, ok := kw[p]; !ok {
			return pyError("TypeError", "yed_diagram.add_link() missing 1 required positional argument: '%s'", p)
		}
	}
	return y.addLink(kw)
}

// linkEnd is a link's source or target: its node id, and the node's other
// keys, which order gives in the dict's order.
func (y *Yed) linkEnd(v interface{}) (id string, node map[string]interface{}, order []string, err error) {
	if m, ok := v.(map[string]interface{}); ok {
		order = y.keysOf(m)
		node = make(map[string]interface{}, len(m))
		for k, val := range m {
			node[k] = val
		}
	} else {
		node = map[string]interface{}{"id": v}
	}
	idv, ok := node["id"]
	if !ok {
		return "", nil, nil, pyError("KeyError", "'id'")
	}
	delete(node, "id")
	id, ok = idv.(string)
	if !ok {
		return "", nil, nil, unsupported("a %s node id", typeName(idv))
	}
	return id, node, order, nil
}

// addLink is yed_diagram.add_link.
func (y *Yed) addLink(kw map[string]interface{}) error {
	arg := func(k string, def interface{}) interface{} {
		if v, ok := kw[k]; ok {
			return v
		}
		return def
	}
	attributes := arg("attributes", nil)
	if !truthy(attributes) {
		attributes = map[string]interface{}{}
	}
	source, sourceNode, sourceOrder, err := y.linkEnd(kw["source"])
	if err != nil {
		return err
	}
	target, targetNode, targetOrder, err := y.linkEnd(kw["target"])
	if err != nil {
		return err
	}
	for _, end := range []struct {
		id    string
		node  map[string]interface{}
		order []string
	}{{source, sourceNode, sourceOrder}, {target, targetNode, targetOrder}} {
		exists, err := y.nodeExists(end.id, end.node, end.order)
		if err != nil {
			return err
		}
		if !exists {
			if err := y.addNode(end.id, end.node); err != nil {
				return err
			}
		}
	}
	sourceID, targetID := y.nodesIDs[source], y.nodesIDs[target]
	labels := make([]string, 3)
	for i, k := range []string{"label", "src_label", "trgt_label"} {
		s, err := strArg(arg(k, ""), "strip")
		if err != nil {
			return err
		}
		labels[i] = s
	}
	var linkID string
	if lid := arg("link_id", nil); truthy(lid) {
		s, err := pyStr(lid)
		if err != nil {
			return err
		}
		linkID = "link_id:" + s
	} else {
		tup := []string{labels[0], labels[1], labels[2], source, target}
		sort.Strings(tup)
		sum := md5.Sum([]byte(strings.Join(tup, ",")))
		linkID = hex.EncodeToString(sum[:])
	}
	if y.edgesIDs[linkID] {
		return nil
	}
	y.edgesIDs[linkID] = true
	vals := map[string]string{"attrib_id": y.yAttr["edge"]["edgegraphics"]}
	for k, v := range map[string]string{"id": linkID, "source": sourceID, "target": targetID} {
		s, err := xmlValue(v)
		if err != nil {
			return err
		}
		vals[k] = s
	}
	edge, err := fromString(formatTemplate(edgeXML, vals))
	if err != nil {
		return err
	}
	poly := findChild(findChild(edge, "{"+nsGraphML+"}data"), "{"+nsY+"}PolyLineEdge")
	for i, pos := range []string{"center", "source", "target"} {
		if pyStrip(labels[i]) == "" {
			continue
		}
		el, err := labelElement(edgeLabelXML, &labels[i], "{"+nsY+"}PreferredPlacementDescriptor", "placement", pos)
		if err != nil {
			return err
		}
		poly.appendChild(el)
	}
	if d := arg("description", ""); d != "" {
		s, err := strArg(d, "strip")
		if err != nil {
			return err
		}
		edge.appendChild(y.dataElement(y.yAttr["edge"]["description"], s))
	}
	if u := arg("url", ""); u != "" {
		s, err := strArg(u, "strip")
		if err != nil {
			return err
		}
		edge.appendChild(y.dataElement(y.yAttr["edge"]["url"], s))
	}
	meta, err := jsonObject([2]string{"sid", source}, [2]string{"tid", target}, [2]string{"id", linkID})
	if err != nil {
		return err
	}
	edge.appendChild(y.dataElement(y.yAttr["edge"]["emetadata"], meta))
	if err := setAttributes(poly, attributes, y.Keys); err != nil {
		return err
	}
	y.graphRoot.appendChild(edge)
	return nil
}

// Format is Python TTP's n2g formatter (n2g_formatter.py) for its
// settings: module, method, path (a list of keys), node_duplicates,
// link_duplicates, method_kwargs and algo. traverse is TTP's traverse.
// keep is true when TTP logs an unknown module and returns data
// unchanged.
//
// keys gives a dict's keys in the order TTP's results have them (#414),
// which an attributes dict is written in; nil sorts them.
func Format(data interface{}, settings map[string]interface{}, keys keyorder.KeysFunc, traverse func(data interface{}, path []string) (interface{}, error)) (out interface{}, keep bool, err error) {
	if err := Check(settings); err != nil {
		return nil, false, err
	}
	str := func(k, def string) string {
		if v, ok := settings[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
		return def
	}
	if strings.ToLower(str("module", "yed")) != "yed" {
		return data, true, nil
	}
	path, err := Path(settings)
	if err != nil {
		return nil, false, err
	}
	y, err := NewYed(str("node_duplicates", "skip"), str("link_duplicates", "skip"))
	if err != nil {
		return nil, false, err
	}
	y.Keys = keys
	var results []interface{}
	switch x := data.(type) {
	case map[string]interface{}:
		results = []interface{}{x}
	case []interface{}:
		results = x
	default:
		return nil, false, pyError("TypeError", "'%s' object is not iterable", typeName(data))
	}
	method := str("method", "from_list")
	for _, r := range results {
		datum, err := traverse(r, path)
		if err != nil {
			return nil, false, err
		}
		if method == "from_dict" {
			err = y.FromDict(datum)
		} else {
			err = y.FromList(datum)
		}
		if err != nil {
			return nil, false, err
		}
	}
	return y.DumpXML(), false, nil
}

// Path is the formatter's path setting as TTP's extract_path splits it.
func Path(settings map[string]interface{}) ([]string, error) {
	v, ok := settings["path"]
	if !ok {
		return nil, nil
	}
	switch x := v.(type) {
	case string:
		parts := strings.Split(x, ".")
		for i, p := range parts {
			parts[i] = pyStrip(p)
		}
		return parts, nil
	case []interface{}:
		parts := make([]string, len(x))
		for i, p := range x {
			s, ok := p.(string)
			if !ok {
				return nil, unsupported("a path item of type %s", typeName(p))
			}
			parts[i] = s
		}
		return parts, nil
	}
	return nil, pyError("AttributeError", "'%s' object has no attribute 'split'", typeName(v))
}

// Check returns the error for settings of format="n2g" that gottp doesn't
// port, or that make N2G raise before it draws anything; nil otherwise.
// An unknown module isn't an error: TTP logs it and returns the data.
func Check(settings map[string]interface{}) error {
	get := func(k string) (interface{}, bool) { v, ok := settings[k]; return v, ok }
	if v, ok := get("module"); ok {
		s, isStr := v.(string)
		if !isStr {
			return pyError("AttributeError", "'%s' object has no attribute 'lower'", typeName(v))
		}
		switch strings.ToLower(s) {
		case "drawio":
			return unsupported("module %q (N2G's drawio_diagram)", s)
		case "yed":
		default:
			return nil
		}
	}
	if v, ok := get("method"); ok {
		s, isStr := v.(string)
		switch {
		case !isStr:
			return pyError("TypeError", "attribute name must be string, not '%s'", typeName(v))
		case s == "from_list" || s == "from_dict":
		case yedMethods[s]:
			return unsupported("method %q", s)
		default:
			return pyError("AttributeError", "'yed_diagram' object has no attribute '%s'", s)
		}
	}
	if v, ok := get("algo"); ok && truthy(v) {
		return unsupported("algo=%s (an igraph layout)", pymethod.Str(v))
	}
	if v, ok := get("method_kwargs"); ok {
		m, isMap := v.(map[string]interface{})
		switch {
		case !isMap:
			return pyError("TypeError", "argument after ** must be a mapping, not %s", typeName(v))
		case len(m) > 0:
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			method := "from_list"
			if s, ok := settings["method"].(string); ok {
				method = s
			}
			return pyError("TypeError", "yed_diagram.%s() got an unexpected keyword argument '%s'", method, keys[0])
		}
	}
	return nil
}

// yedMethods are yed_diagram's other attributes, which getattr finds.
var yedMethods = map[string]bool{
	"add_shape_node": true, "add_svg_node": true, "add_node": true, "add_link": true,
	"from_file": true, "from_xml": true, "from_csv": true, "dump_xml": true, "dump_file": true,
	"set_attributes": true, "update_node": true, "update_link": true, "compare": true,
	"layout": true, "delete_node": true, "delete_link": true,
	"_load_yattrs": true, "_create_label_element": true, "_create_data_element": true,
	"_node_exists": true, "_add_group_node": true, "_link_exists": true, "_find_node": true, "_find_link": true,
}

// xmlNCName is an ASCII XML name without a colon: a new attributes tag
// that isn't one makes N2G's XML parser fail (expat), so gottp fails too.
var xmlNCName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]*$`)
