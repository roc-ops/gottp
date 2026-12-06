package parser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	iyang "github.com/roc-ops/gottp/internal/yang"
)

// JSONSample is one sample of a command's native JSON output (NX-OS
// "| json", SR Linux "| as json", EOS "| json", ...): one JSON object.
type JSONSample struct {
	// Name names the sample in errors, such as its file name. Names are
	// unique within one inference.
	Name string
	Data []byte
}

// JSONInferOptions are InferJSONSchema's options.
type JSONInferOptions struct {
	// Platform and CommandStem name the schema (ADR 0004): module
	// "<platform>-<command_stem>", container "<command_stem>", each part
	// cleaned by CleanName. Both are required.
	Platform    string
	CommandStem string
	// NamespaceBase and Revision are as InferOptions'.
	NamespaceBase string
	Revision      string
	// Existing is the command's schema as it stands, if any: when the
	// inferred schema differs from it only in its revision, Existing is
	// kept as it is, so re-inferring changes nothing.
	Existing []byte
	// MaxNodes, when more than 0, bounds the schema nodes (containers,
	// lists, leaves and leaf-lists) the samples may give: past it the
	// inferrer refuses.
	MaxNodes int
	// Limits, when not nil, bounds the run as it bounds one parse: its
	// Context cancels it, and its ParseTimeout bounds the whole inference.
	// Limits.Exceeded then reports the cut.
	Limits *Limits
}

// KeyCandidate is a list's candidate key: a leaf present in every entry of
// the list and unique within each instance of it, in every sample. The
// JSON inferrer reports candidates and never writes a key.
type KeyCandidate struct {
	// List is the list's schema node path, "/<module>:<container>/...".
	List string `json:"list"`
	// Leaves are the candidate leaves, each a key on its own, sorted.
	Leaves []string `json:"leaves"`
}

// JSONInferResult is a schema the JSON inferrer derived and proved.
type JSONInferResult struct {
	Module    string
	Namespace string
	Schema    []byte
	// KeyCandidates lists, for each list with at least one candidate,
	// sorted by path, its candidate keys.
	KeyCandidates []KeyCandidate
	// SingleObjectPaths lists, sorted, the schema node path of each
	// container: a path every sample gives as a JSON object, never as an
	// array. A table with one row in every sample (NX-OS gives one row as
	// an object) is one of them, written as a container: a sample with two
	// rows makes it a list.
	SingleObjectPaths []string
}

// ModuleName returns the module name ADR 0004 gives a command's schema:
// "<platform>-<command_stem>", each part cleaned by CleanName.
func ModuleName(platform, commandStem string) string {
	return CleanName(platform) + "-" + CleanName(commandStem)
}

// ModuleNamespace returns the namespace ADR 0004 gives a command's schema:
// "<base>:<platform>:<command_stem>", each part after the base cleaned by
// CleanName.
func ModuleNamespace(base, platform, commandStem string) string {
	return base + ":" + CleanName(platform) + ":" + CleanName(commandStem)
}

// Leaf types only the JSON inferrer writes: the 32-bit integer types,
// whose RFC 7951 JSON form is a number.
const (
	typeInt32  = "int32"
	typeUint32 = "uint32"
)

// jsonMaxDepth bounds how deeply a sample may nest.
const jsonMaxDepth = 256

// InferJSONSchema is the JSON schema inferrer. It derives a standalone
// schema for one command from samples of its native JSON output, the way
// InferSchema derives one from a template's output, and proves it: every
// sample, as it is, must pass gate 2's validation against the schema.
//
// The schema (see docs/PARSER_LIBRARY.md) holds one config false
// container named after the command stem, holding each sample's object.
// An object becomes a container, an array of objects a list with no key
// (an object at a path where another sample has an array, as NX-OS gives
// a one-row table, is one entry of that list), an array of scalars a
// leaf-list and a scalar a leaf. A boolean is a boolean; a string is a
// string, or one of the inferrer's IP, IPv6, prefix and MAC typedefs when
// every value sampled at the path is one; an integer is a uint32 when no
// sampled value is negative, else an int32. A leaf is mandatory when it is
// in every record of its list or container, across every sample; a
// container missing from some record of its parent is a presence container,
// so its mandatory leaves bind only where it is. Enums, ranges, lengths and
// keys are never written; each list's candidate keys, and each container
// (a path only ever an object, perhaps a one-row table), are reported.
//
// It fails loudly (an *InferError) rather than guess: a sample that isn't
// one JSON object, a duplicate member, a member name that isn't a YANG
// identifier, a null, a non-integer number or an integer past 32 bits, an
// array holding arrays or mixed kinds, values of different JSON types at
// one path, a path that is only ever an empty array or empty object, and a
// schema that doesn't pass gate 2 on every sample.
func InferJSONSchema(samples []JSONSample, opts JSONInferOptions) (*JSONInferResult, error) {
	if opts.NamespaceBase == "" || whitespaceRe.MatchString(opts.NamespaceBase) {
		return nil, inferFail("the namespace base %q is empty or holds whitespace", opts.NamespaceBase)
	}
	if opts.Revision != "" {
		if _, err := time.Parse(time.DateOnly, opts.Revision); err != nil || !revisionRe.MatchString(opts.Revision) {
			return nil, inferFail("revision %q is not a date YYYY-MM-DD", opts.Revision)
		}
	}
	if CleanName(opts.Platform) == "" || CleanName(opts.CommandStem) == "" {
		return nil, inferFail("the JSON schema inferrer needs a platform and a command stem to name the schema (module <platform>-<command_stem>)")
	}
	module := ModuleName(opts.Platform, opts.CommandStem)
	container := CleanName(opts.CommandStem)
	if !yangIdent(module) || !yangIdent(container) {
		return nil, inferFail("module name %q or container name %q is not a YANG identifier (a YANG identifier starts with a letter or underscore)", module, container)
	}
	if len(samples) == 0 {
		return nil, inferFail("no samples: the JSON schema inferrer infers from every sample's JSON, so it needs at least one")
	}
	samples = append([]JSONSample(nil), samples...)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Name < samples[j].Name })
	for i := 1; i < len(samples); i++ {
		if samples[i].Name == samples[i-1].Name {
			return nil, inferFail("two samples are named %q", samples[i].Name)
		}
	}

	in := &jsonInferrer{top: newJSONNode(""), maxNodes: opts.MaxNodes}
	if l := opts.Limits; l != nil {
		ctx := l.Context
		if ctx == nil {
			ctx = context.Background()
		}
		if l.ParseTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, l.ParseTimeout)
			defer cancel()
		}
		in.ctx, in.limits = ctx, l
	}
	decoded := make([]map[string]any, len(samples))
	for i, s := range samples {
		v, err := decodeJSONSample(s.Data)
		if err != nil {
			return nil, inferFail("sample %s: %v", s.Name, err)
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, inferFail("sample %s: the sample is %s, not a JSON object: the JSON schema inferrer puts a sample's object in the command's container", s.Name, jsonKindOf(v))
		}
		decoded[i] = obj
		in.sample = s.Name
		if err := in.record(in.top, obj); err != nil {
			return nil, err
		}
	}
	top, err := in.tree(in.top, nil)
	if err != nil {
		return nil, err
	}
	tree := &inferTree{top: top}

	namespace := ModuleNamespace(opts.NamespaceBase, opts.Platform, opts.CommandStem)
	schema := keepRevision(opts.Existing, opts.Revision, func(rev string) []byte {
		return tree.yang(module, namespace, rev, container)
	})
	if err := in.cut(); err != nil {
		return nil, err
	}
	if err := proveJSON(module, container, schema, samples, decoded); err != nil {
		return nil, err
	}
	if err := in.cut(); err != nil {
		return nil, err
	}
	res := &JSONInferResult{Module: module, Namespace: namespace, Schema: schema, KeyCandidates: []KeyCandidate{}, SingleObjectPaths: []string{}}
	in.keys(in.top, "/"+module+":"+container, res)
	return res, nil
}

// proveJSON validates every sample, as it is, against schema with gate 2's
// validator: the one a parse's output is validated with, in the same mode.
func proveJSON(module, container string, schema []byte, samples []JSONSample, decoded []map[string]any) error {
	if err := CheckYANGModule(module, string(schema), nil); err != nil {
		return &InferError{Message: "the inferred schema doesn't load: " + err.Error()}
	}
	ms, err := iyang.BuildModuleSet([]iyang.Source{{Name: module, Content: string(schema)}}, nil)
	if err != nil {
		return &InferError{Message: "the inferred schema doesn't load: " + err.Error()}
	}
	v := iyang.NewValidator(ms)
	var fails []Failure
	for i, s := range samples {
		data := map[string]any{container: cookJSON(decoded[i])}
		vr := v.ValidateRecordsWith(data, module+":", "", iyang.RecordOptions{Instance: map[string]map[string]any{module: data}})
		add := func(errs []*iyang.ValidationError, severity, rule string) {
			for _, e := range errs {
				ve := &ValidationError{Severity: severity, Message: e.Message, Module: module, Path: e.Path, Field: e.Field}
				fails = append(fails, Failure{Rule: rule, Message: ve.Error(), Sample: s.Name, Validation: ve})
			}
		}
		add(vr.Errors, SeverityError, RuleYANGError)
		add(vr.Warnings, SeverityWarning, RuleYANGWarning)
	}
	if len(fails) > 0 {
		return &InferError{Message: "the inferred schema doesn't pass gate 2 on every sample", Failures: fails}
	}
	return nil
}

// jsonNode is what the samples show at one object path: a container, or
// a list when any sample has an array there.
type jsonNode struct {
	path string // "/a/b" from the command's container; "" for it
	// records counts the objects seen here; present counts the parent's
	// records holding this member.
	records, present int
	array            bool
	members          map[string]*jsonMember
	// dup marks the leaves whose values repeat within one instance of the
	// list (or that aren't scalars): they can't be keys.
	dup map[string]bool
}

// jsonMember is one member name of a jsonNode's objects.
type jsonMember struct {
	// kind is "node", "leaf" or "leaf-list"; "" while only empty arrays
	// were seen. sample is the sample that first gave it.
	kind, sample string
	node         *jsonNode
	leaf         *jsonLeaf
	// empty is the first sample that had an empty array here.
	empty string
}

// jsonLeaf is what the samples show of one leaf's (or leaf-list's) values.
type jsonLeaf struct {
	// scalar is the values' JSON type: "string", "number" or "boolean".
	scalar, scalarSample string
	seen                 int // records holding the leaf
	values               int // values sampled (a leaf-list's elements)
	min, max             *big.Int
	minSample, maxSample string
	// typedefs are the typedefs every string sampled is (nil before the
	// first string).
	typedefs map[string]bool
}

func newJSONNode(path string) *jsonNode {
	return &jsonNode{path: path, members: map[string]*jsonMember{}, dup: map[string]bool{}}
}

type jsonInferrer struct {
	top    *jsonNode
	sample string // the sample being read
	// nodes counts the schema nodes so far, and maxNodes bounds them (0:
	// no bound).
	nodes, maxNodes int
	// ctx, when set, cancels the run; limits is noted when it does.
	ctx    context.Context
	limits *Limits
}

// cut returns an error once in's context is done, noting it in its limits.
func (in *jsonInferrer) cut() error {
	if in.ctx == nil {
		return nil
	}
	if err := in.ctx.Err(); err != nil {
		in.limits.note(err)
		return fmt.Errorf("the JSON schema inferrer was stopped: %w", err)
	}
	return nil
}

func (in *jsonInferrer) fail(path, format string, args ...any) error {
	return inferFail("sample %s: %s: %s", in.sample, pathOrRoot(path), fmt.Sprintf(format, args...))
}

func pathOrRoot(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

// record reads one object at n.
func (in *jsonInferrer) record(n *jsonNode, obj map[string]any) error {
	if err := in.cut(); err != nil {
		return err
	}
	n.records++
	for _, k := range sortedKeys(obj) {
		at := n.path + "/" + k
		if !yangIdent(k) {
			return in.fail(at, "the member name %q is not a YANG identifier (it must start with a letter or underscore and hold only letters, digits, _, - and .), so no schema node can have it", k)
		}
		if err := in.member(n, k, at, obj[k]); err != nil {
			return err
		}
	}
	return nil
}

// member reads the value v of member k of one of n's objects.
func (in *jsonInferrer) member(n *jsonNode, k, at string, v any) error {
	m := n.members[k]
	if m == nil {
		in.nodes++
		if in.maxNodes > 0 && in.nodes > in.maxNodes {
			return in.fail(at, "the samples give more than %d schema nodes, the most this inference takes", in.maxNodes)
		}
		m = &jsonMember{}
		n.members[k] = m
	}
	setKind := func(kind string) error {
		if m.kind == "" {
			m.kind, m.sample = kind, in.sample
			return nil
		}
		if m.kind != kind {
			msg := fmt.Sprintf("the value is %s here but %s in sample %s: the JSON schema inferrer can't give one path two kinds of schema node", kindPhrase(kind), kindPhrase(m.kind), m.sample)
			if (kind == "leaf") != (m.kind == "leaf") && kind != "node" && m.kind != "node" {
				msg += oneRowHint
			}
			return in.fail(at, "%s", msg)
		}
		return nil
	}
	switch val := v.(type) {
	case nil:
		return in.fail(at, "the value is null, which no YANG leaf can hold and which says nothing of the node's type")
	case map[string]any:
		if err := setKind("node"); err != nil {
			return err
		}
		if m.empty != "" && m.node == nil {
			// only empty arrays so far: a list
			m.node = newJSONNode(at)
			m.node.array = true
		}
		if m.node == nil {
			m.node = newJSONNode(at)
		}
		m.node.present++
		// An object where another sample has an array is a one-entry
		// instance of the list (NX-OS's one-row table).
		if err := in.record(m.node, val); err != nil {
			return err
		}
		return nil
	case []any:
		if len(val) == 0 {
			if m.empty == "" {
				m.empty = in.sample
			}
			switch m.kind {
			case "leaf":
				return in.fail(at, "the value is an empty array here but a single value in sample %s"+oneRowHint, m.sample)
			case "node":
				m.node.array = true
				m.node.present++
			case "leaf-list":
				m.leaf.seen++
			}
			return nil
		}
		objs, scalars := 0, 0
		for i, e := range val {
			switch e.(type) {
			case map[string]any:
				objs++
			case []any:
				return in.fail(at, "element %d of the array is an array, which no YANG node can hold", i)
			case nil:
				return in.fail(at, "element %d of the array is null, which no YANG leaf-list can hold", i)
			default:
				scalars++
			}
		}
		if objs > 0 && scalars > 0 {
			return in.fail(at, "the array holds both objects and single values, which no one YANG node can hold")
		}
		if objs > 0 {
			if err := setKind("node"); err != nil {
				return err
			}
			if m.node == nil {
				m.node = newJSONNode(at)
			}
			m.node.array = true
			m.node.present++
			seen := map[string]map[string]bool{}
			for _, e := range val {
				o := e.(map[string]any)
				if err := in.record(m.node, o); err != nil {
					return err
				}
				for _, lk := range sortedKeys(o) {
					key, ok := scalarKey(o[lk])
					if !ok {
						m.node.dup[lk] = true
						continue
					}
					if seen[lk] == nil {
						seen[lk] = map[string]bool{}
					}
					if seen[lk][key] {
						m.node.dup[lk] = true
					}
					seen[lk][key] = true
				}
			}
			return nil
		}
		if err := setKind("leaf-list"); err != nil {
			return err
		}
		if m.leaf == nil {
			m.leaf = &jsonLeaf{}
		}
		m.leaf.seen++
		for _, e := range val {
			if err := in.value(m.leaf, at, e); err != nil {
				return err
			}
		}
		return nil
	default:
		if m.empty != "" && m.kind == "" {
			return in.fail(at, "the value is a single value here but an empty array in sample %s"+oneRowHint, m.empty)
		}
		if err := setKind("leaf"); err != nil {
			return err
		}
		if m.leaf == nil {
			m.leaf = &jsonLeaf{}
		}
		m.leaf.seen++
		return in.value(m.leaf, at, val)
	}
}

// oneRowHint ends a refusal of a path that is a single value in one
// sample and an array in another.
const oneRowHint = " (NX-OS gives a one-element list as a single value and a longer one as an array: if this is such a leaf-list, the JSON schema inferrer can't tell it from a value whose type changed, and refuses rather than guess)"

func kindPhrase(kind string) string {
	switch kind {
	case "node":
		return "an object (or an array of objects)"
	case "leaf-list":
		return "an array of single values"
	}
	return "a single value"
}

// scalarKey is a scalar's identity for the key check: its JSON type and
// its value.
func scalarKey(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return "s:" + x, true
	case json.Number:
		return "n:" + x.String(), true
	case bool:
		return fmt.Sprintf("b:%v", x), true
	}
	return "", false
}

// value reads one scalar value of l.
func (in *jsonInferrer) value(l *jsonLeaf, at string, v any) error {
	kind := jsonKindOf(v)
	scalar := map[string]string{"a string": "string", "a number": "number", "a boolean": "boolean"}[kind]
	if l.scalar == "" {
		l.scalar, l.scalarSample = scalar, in.sample
	} else if l.scalar != scalar {
		return in.fail(at, "the value is %s here but a %s in sample %s: the JSON schema inferrer types a leaf from its JSON type, and won't pick one", kind, l.scalar, l.scalarSample)
	}
	l.values++
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		n, ok := new(big.Int).SetString(s, 10)
		if !ok || strings.ContainsAny(s, ".eE") {
			return in.fail(at, "the value %s is not an integer: only integers are typed (as int32 or uint32), so the JSON schema inferrer refuses rather than guess a type", s)
		}
		if l.min == nil || n.Cmp(l.min) < 0 {
			l.min, l.minSample = n, in.sample
		}
		if l.max == nil || n.Cmp(l.max) > 0 {
			l.max, l.maxSample = n, in.sample
		}
		if _, err := intType(l); err != nil {
			return in.fail(at, "%v", err)
		}
	case string:
		if l.typedefs == nil {
			l.typedefs = map[string]bool{}
			for _, td := range jsonTypedefs {
				l.typedefs[td.name] = true
			}
		}
		for name := range l.typedefs {
			if !jsonTypedefMatch(name, x) {
				delete(l.typedefs, name)
			}
		}
	}
	return nil
}

var (
	minInt32  = big.NewInt(-1 << 31)
	maxInt32  = big.NewInt(1<<31 - 1)
	maxUint32 = big.NewInt(1<<32 - 1)
)

// intType is the type of integers sampled from l.min to l.max: uint32 when
// none is negative, else int32; past 32 bits, an error.
func intType(l *jsonLeaf) (string, error) {
	if l.min.Sign() >= 0 {
		if l.max.Cmp(maxUint32) > 0 {
			return "", fmt.Errorf("the value %s (sample %s) is past 32 bits (uint32 holds 0 to 4294967295): a wider integer's RFC 7951 JSON form is a string, so native JSON would never pass gate 2 against one, and the JSON schema inferrer refuses rather than guess a type", l.max, l.maxSample)
		}
		return typeUint32, nil
	}
	if l.min.Cmp(minInt32) < 0 || l.max.Cmp(maxInt32) > 0 {
		return "", fmt.Errorf("the values sampled run from %s (sample %s) to %s (sample %s), past int32 (-2147483648 to 2147483647): a wider integer's RFC 7951 JSON form is a string, so native JSON would never pass gate 2 against one, and the JSON schema inferrer refuses rather than guess a type", l.min, l.minSample, l.max, l.maxSample)
	}
	return typeInt32, nil
}

// jsonTypedefs are the text inferrer's typedefs the JSON inferrer can give
// a string leaf, each with its YANG pattern (anchored, as YANG anchors
// one) and a stricter check of the value itself, so "12:30" is no IPv6
// address.
var jsonTypedefs = func() []struct {
	name string
	re   *regexp.Regexp
	ok   func(string) bool
} {
	checks := map[string]func(string) bool{
		"ipv4-address": func(s string) bool { a, err := netip.ParseAddr(s); return err == nil && a.Is4() },
		"ipv4-prefix":  func(s string) bool { p, err := netip.ParsePrefix(s); return err == nil && p.Addr().Is4() },
		"ipv6-address": func(s string) bool { a, err := netip.ParseAddr(s); return err == nil && a.Is6() && a.Zone() == "" },
		"ipv6-prefix":  func(s string) bool { p, err := netip.ParsePrefix(s); return err == nil && p.Addr().Is6() },
		"mac-address":  func(s string) bool { m, err := net.ParseMAC(s); return err == nil && len(m) == 6 },
	}
	var out []struct {
		name string
		re   *regexp.Regexp
		ok   func(string) bool
	}
	for _, k := range sortedKeys(patternTypedefs) {
		td := patternTypedefs[k]
		out = append(out, struct {
			name string
			re   *regexp.Regexp
			ok   func(string) bool
		}{td.name, regexp.MustCompile(`^(?:` + td.pattern + `)$`), checks[td.name]})
	}
	return out
}()

func jsonTypedefMatch(name, s string) bool {
	for _, td := range jsonTypedefs {
		if td.name == name {
			return td.re.MatchString(s) && td.ok(s)
		}
	}
	return false
}

// tree turns what the samples showed at n into the schema's node. parent
// is n's parent (nil for the command's container).
func (in *jsonInferrer) tree(n *jsonNode, parent *inferNode) (*inferNode, error) {
	name := n.path[strings.LastIndex(n.path, "/")+1:]
	out := newInferNode(name)
	out.records = n.records
	if parent != nil && !n.array {
		out.container = true
		// A container missing from some record of its parent is a presence
		// container: its mandatory leaves are required only where it is.
		out.presence = n.present < parent.records
	}
	if len(n.members) == 0 {
		what := "object"
		if n.array {
			what = "list"
		}
		return nil, inferFail("%s: every %s sampled here is empty, so there is nothing to type: the JSON schema inferrer refuses rather than guess its shape; add a sample where it has members", pathOrRoot(n.path), what)
	}
	for _, k := range sortedKeys(n.members) {
		m := n.members[k]
		at := n.path + "/" + k
		switch m.kind {
		case "":
			return nil, inferFail("%s: the value is an empty array in every sample (first in sample %s), so there is nothing to type: the JSON schema inferrer refuses rather than guess whether it is a list or a leaf-list, and of what; add a sample where it has values", at, m.empty)
		case "node":
			c, err := in.tree(m.node, out)
			if err != nil {
				return nil, err
			}
			out.children[k] = c
		default:
			t, err := m.leaf.leafType(at)
			if err != nil {
				return nil, err
			}
			t.list = m.kind == "leaf-list"
			out.leaves[k] = &inferLeaf{name: k, typ: t, seen: m.leaf.seen}
		}
	}
	return out, nil
}

func (l *jsonLeaf) leafType(at string) (leafType, error) {
	switch l.scalar {
	case "boolean":
		return leafType{base: typeBoolean}, nil
	case "number":
		t, err := intType(l)
		if err != nil {
			return leafType{}, inferFail("%s: %v", at, err)
		}
		return leafType{base: t}, nil
	case "string":
		var names []string
		for name := range l.typedefs {
			names = append(names, name)
		}
		sort.Strings(names)
		switch len(names) {
		case 0:
			return leafType{base: typeString}, nil
		case 1:
			return leafType{base: names[0]}, nil
		}
		return leafType{}, inferFail("%s: every value sampled is a %s, and the JSON schema inferrer won't pick one", at, strings.Join(names, " and a "))
	}
	return leafType{}, inferFail("%s: no value sampled here, so there is nothing to type", at)
}

// keys adds the candidate keys of every list at or under n, and the path of
// every container under it, to res.
func (in *jsonInferrer) keys(n *jsonNode, path string, res *JSONInferResult) {
	if n != in.top && !n.array {
		res.SingleObjectPaths = append(res.SingleObjectPaths, path)
	}
	if n.array && n.records > 0 {
		var leaves []string
		for _, k := range sortedKeys(n.members) {
			m := n.members[k]
			if m.kind == "leaf" && m.leaf.seen == n.records && !n.dup[k] {
				leaves = append(leaves, k)
			}
		}
		if len(leaves) > 0 {
			res.KeyCandidates = append(res.KeyCandidates, KeyCandidate{List: path, Leaves: leaves})
		}
	}
	for _, k := range sortedKeys(n.members) {
		if m := n.members[k]; m.node != nil {
			in.keys(m.node, path+"/"+k, res)
		}
	}
}

// decodeJSONSample decodes one JSON value, numbers as json.Number, and
// refuses a duplicate member, trailing data or nesting past jsonMaxDepth.
func decodeJSONSample(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeJSONValue(dec, "", 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the sample isn't one JSON value: there is more after it")
	}
	return v, nil
}

func decodeJSONValue(dec *json.Decoder, at string, depth int) (any, error) {
	if depth > jsonMaxDepth {
		return nil, fmt.Errorf("%s: the sample nests deeper than %d", pathOrRoot(at), jsonMaxDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the sample isn't JSON: it ends early")
		}
		return nil, fmt.Errorf("the sample isn't JSON: %v", err)
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch d {
	case '{':
		m := map[string]any{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("the sample isn't JSON: %v", err)
			}
			k := kt.(string)
			if _, dup := m[k]; dup {
				return nil, fmt.Errorf("%s/%s: the member %q appears twice in one object, and a JSON reader keeps only one of them", at, k, k)
			}
			v, err := decodeJSONValue(dec, at+"/"+k, depth+1)
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("the sample isn't JSON: %v", err)
		}
		return m, nil
	case '[':
		a := []any{}
		for dec.More() {
			v, err := decodeJSONValue(dec, at, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("the sample isn't JSON: %v", err)
		}
		return a, nil
	}
	return nil, fmt.Errorf("the sample isn't JSON: unexpected %v", d)
}

func jsonKindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	case string:
		return "a string"
	case json.Number:
		return "a number"
	case bool:
		return "a boolean"
	}
	return fmt.Sprintf("a %T", v)
}

// cookJSON returns a copy of v with its numbers as a parse's output holds
// them, which is what gate 2's validator checks: an int64, a *big.Int
// beyond it, or a float64.
func cookJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, ok := new(big.Int).SetString(s, 10); ok {
				if n.IsInt64() {
					return n.Int64()
				}
				return n
			}
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cookJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cookJSON(e)
		}
		return out
	}
	return v
}
