// Package deepdiff ports the part of Python's DeepDiff (deepdiff 8.6, the
// version Python TTP 0.10.1's "full" extra pins) that TTP's deepdiff output
// function uses: DeepDiff(t1, t2, **kwargs) on TTP results (dicts with
// string keys, lists, strings, ints, floats, bools and None), in the
// default text view.
//
// The result is the dict DeepDiff returns, with the report keys
// type_changes, dictionary_item_added, dictionary_item_removed,
// values_changed, iterable_item_added, iterable_item_removed and
// iterable_item_moved, and paths in DeepDiff's root[...] syntax. Two things
// differ in form only, because a Go result can't hold them: a Python type
// (old_type, new_type) is its str() text, "<class 'int'>", and a set of
// paths (dictionary_item_added at verbose_level 0 and 1) is a list, in
// DeepDiff's order. DeepDiff's walk visits a dict's keys in the order the
// results have them (Options.Order, #414), or sorted, and the report's
// dicts get DeepDiff's insertion order there.
//
// Arguments gottp doesn't port are errors (see Options).
package deepdiff

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Options are the DeepDiff keyword arguments gottp ports.
type Options struct {
	IgnoreOrder                bool
	VerboseLevel               int
	ThresholdToDiffDeeper      float64
	CutoffDistanceForPairs     float64
	CutoffIntersectionForPairs float64
	MaxPasses                  int
	// Order, when not nil, gives the dicts of t1 and t2 their key order,
	// which DeepDiff walks them in, and records the key order of the
	// report's dicts (#414). nil walks keys sorted.
	Order *keyorder.Table
}

// DefaultOptions are DeepDiff's defaults.
func DefaultOptions() Options {
	return Options{
		VerboseLevel:               1,
		ThresholdToDiffDeeper:      0.33,
		CutoffDistanceForPairs:     0.3,
		CutoffIntersectionForPairs: 0.7,
		MaxPasses:                  10000000,
	}
}

// Supported lists the DeepDiff keyword arguments OptionsFromKwargs takes.
var Supported = []string{
	"cutoff_distance_for_pairs", "cutoff_intersection_for_pairs", "ignore_order",
	"max_passes", "threshold_to_diff_deeper", "verbose_level", "view",
}

// deepDiffParams are the other keyword arguments DeepDiff 8.6 takes. gottp
// doesn't port them, so they are errors rather than ignored.
var deepDiffParams = map[string]bool{
	"cache_purge_level": true, "cache_size": true, "cache_tuning_sample_size": true,
	"custom_operators": true, "default_timezone": true, "encodings": true,
	"exclude_obj_callback": true, "exclude_obj_callback_strict": true, "exclude_paths": true,
	"exclude_regex_paths": true, "exclude_types": true, "get_deep_distance": true,
	"group_by": true, "group_by_sort_key": true, "hasher": true, "hashes": true,
	"ignore_encoding_errors": true, "ignore_nan_inequality": true,
	"ignore_numeric_type_changes": true, "ignore_order_func": true,
	"ignore_private_variables": true, "ignore_string_case": true,
	"ignore_string_type_changes": true, "ignore_type_in_groups": true,
	"ignore_type_subclasses": true, "ignore_uuid_types": true, "include_obj_callback": true,
	"include_obj_callback_strict": true, "include_paths": true, "iterable_compare_func": true,
	"log_frequency_in_sec": true, "log_scale_similarity_threshold": true,
	"log_stacktrace": true, "math_epsilon": true, "max_diffs": true,
	"number_format_notation": true, "number_to_string_func": true, "progress_logger": true,
	"report_repetition": true, "significant_digits": true, "truncate_datetime": true,
	"use_enum_value": true, "use_log_scale": true, "zip_ordered_iterables": true,
}

// defaultValues are the values of unported arguments that change nothing:
// passing one of them is the same as leaving it out.
func isDefaultValue(key string, v interface{}) bool {
	switch key {
	case "cache_purge_level":
		return pyEqual(v, 1)
	case "cache_size", "cache_tuning_sample_size", "log_frequency_in_sec":
		return pyEqual(v, 0)
	case "ignore_private_variables":
		return pyEqual(v, true)
	case "ignore_encoding_errors", "ignore_nan_inequality", "ignore_numeric_type_changes",
		"ignore_string_case", "ignore_string_type_changes", "ignore_type_subclasses",
		"ignore_uuid_types", "log_stacktrace", "report_repetition", "use_enum_value",
		"use_log_scale", "zip_ordered_iterables", "get_deep_distance":
		return pyEqual(v, false)
	}
	return v == nil
}

// OptionsFromKwargs reads DeepDiff keyword arguments. An argument DeepDiff
// doesn't take is an error, as in DeepDiff (ValueError); one DeepDiff takes
// but gottp doesn't port is an error too, unless it has its default value.
func OptionsFromKwargs(kwargs map[string]interface{}) (Options, error) {
	o := DefaultOptions()
	keys := make([]string, 0, len(kwargs))
	for k := range kwargs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := kwargs[k]
		switch k {
		case "ignore_order":
			o.IgnoreOrder = truthy(v)
		case "verbose_level":
			n, ok := v.(int)
			if b, isBool := v.(bool); isBool {
				n, ok = 0, true
				if b {
					n = 1
				}
			}
			if !ok || n < 0 || n > 2 {
				return o, fmt.Errorf("deepdiff: verbose_level should be 0, 1, or 2 (ValueError), not %s", pyRepr(v))
			}
			o.VerboseLevel = n
		case "threshold_to_diff_deeper":
			f, ok := toFloat(v)
			if !ok {
				return o, fmt.Errorf("deepdiff: threshold_to_diff_deeper must be a number, not %s", pyRepr(v))
			}
			o.ThresholdToDiffDeeper = f
		case "cutoff_distance_for_pairs", "cutoff_intersection_for_pairs":
			f, ok := toFloat(v)
			if !ok {
				if s, isStr := v.(string); isStr {
					if p, ok2 := parsePyFloat(s); ok2 {
						f, ok = p.(float64), true
					}
				}
			}
			if !ok {
				return o, fmt.Errorf("deepdiff: %s must be a number, not %s", k, pyRepr(v))
			}
			if k == "cutoff_distance_for_pairs" {
				if f < 0 || f > 1 {
					return o, fmt.Errorf("deepdiff: cutoff_distance_for_pairs needs to be a positive float max 1 (ValueError)")
				}
				o.CutoffDistanceForPairs = f
			} else {
				o.CutoffIntersectionForPairs = f
			}
		case "max_passes":
			n, ok := v.(int)
			if !ok {
				return o, fmt.Errorf("deepdiff: max_passes must be an int, not %s", pyRepr(v))
			}
			o.MaxPasses = n
		case "view":
			if v != "text" {
				return o, fmt.Errorf("deepdiff: view=%s is not supported by gottp: only the default text view is", pyRepr(v))
			}
		default:
			if deepDiffParams[k] {
				if isDefaultValue(k, v) {
					continue
				}
				return o, fmt.Errorf("deepdiff: argument %s is not supported by gottp (supported: %s)", k, strings.Join(Supported, ", "))
			}
			return o, fmt.Errorf("deepdiff: the following parameter(s) are not valid: %s (ValueError)", k)
		}
	}
	return o, nil
}

func pyRepr(v interface{}) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return pyStr(v)
}

// step is one step of a level's path: the key or index on the t1 side and
// on the t2 side (DeepDiff's t1_child_rel and t2_child_rel), and whether
// each side has the child.
type step struct {
	p1, p2     interface{}
	has1, has2 bool
}

// level is DeepDiff's DiffLevel: one compared pair and the path to it.
type level struct {
	t1, t2  interface{}
	steps   []step
	diff    string
	hasDiff bool
}

func (l *level) branch(t1, t2 interface{}, p1, p2 interface{}) *level {
	steps := make([]step, len(l.steps), len(l.steps)+1)
	copy(steps, l.steps)
	steps = append(steps, step{p1: p1, p2: p2, has1: t1 != notPresent, has2: t2 != notPresent})
	return &level{t1: t1, t2: t2, steps: steps}
}

// path is DiffLevel.path(force="fake"), or with useT2 path(use_t2=True).
func (l *level) path(useT2 bool) string {
	var b strings.Builder
	b.WriteString("root")
	for _, s := range l.steps {
		p := s.p1
		if useT2 {
			if s.has2 {
				p = s.p2
			}
		} else if !s.has1 {
			p = s.p2
		}
		b.WriteString(paramRepr(p))
	}
	return b.String()
}

// paramRepr is a dict key's or list index's part of a path.
func paramRepr(p interface{}) string {
	switch x := p.(type) {
	case string:
		// stringify_element(param, quote_str="'{}'").
		switch {
		case strings.Contains(x, "'"):
			return `["` + x + `"]`
		default:
			return "['" + x + "']"
		}
	case int:
		return "[" + strconv.Itoa(x) + "]"
	}
	return "[" + pyStr(p) + "]"
}

// Report types, in the order DeepDiff's text view builds them.
const (
	typeChanges           = "type_changes"
	dictionaryItemAdded   = "dictionary_item_added"
	dictionaryItemRemoved = "dictionary_item_removed"
	valuesChanged         = "values_changed"
	iterableItemAdded     = "iterable_item_added"
	iterableItemRemoved   = "iterable_item_removed"
	iterableItemMoved     = "iterable_item_moved"
)

var reportTypes = []string{typeChanges, dictionaryItemAdded, dictionaryItemRemoved, valuesChanged, iterableItemAdded, iterableItemRemoved, iterableItemMoved}

// tree is DeepDiff's TreeResult: the levels reported under each type, in
// the order they were reported.
type tree map[string][]*level

func (t tree) add(reportType string, l *level) { t[reportType] = append(t[reportType], l) }

func (t tree) len() int {
	n := 0
	for _, ls := range t {
		n += len(ls)
	}
	return n
}

// differ is one DeepDiff call: its options and the state its nested
// passes share (the hashes and the pass count).
type differ struct {
	o      Options
	hashes *hasher
	passes int
	err    error
}

// Diff runs DeepDiff(t1, t2, **options) and returns its text-view result.
func Diff(t1, t2 interface{}, o Options) (map[string]interface{}, error) {
	n1, err := normalize(t1)
	if err != nil {
		return nil, err
	}
	n2, err := normalize(t2)
	if err != nil {
		return nil, err
	}
	// A dict normalize copied keeps the order of the one it came from.
	o.Order.CarryDeep(n1, t1)
	o.Order.CarryDeep(n2, t2)
	d := &differ{o: o, hashes: newHasher()}
	t := tree{}
	d.diff(&level{t1: n1, t2: n2}, t)
	if d.err != nil {
		return nil, d.err
	}
	mutualAddRemovesToValueChanges(t)
	return textView(t, o.VerboseLevel, o.Order), nil
}

func (d *differ) diff(l *level, t tree) {
	if d.err != nil {
		return
	}
	if typeName(l.t1) != typeName(l.t2) {
		t.add(typeChanges, l)
		return
	}
	switch x := l.t1.(type) {
	case bool:
		if x != l.t2.(bool) {
			t.add(valuesChanged, l)
		}
	case string:
		d.diffStr(l, t)
	case int, float64:
		if !pyEqual(l.t1, l.t2) {
			t.add(valuesChanged, l)
		}
	case map[string]interface{}:
		d.diffDict(l, t)
	case []interface{}:
		if d.o.IgnoreOrder {
			d.diffIterableWithDeephash(l, t)
		} else {
			d.diffIterableInOrder(l, t)
		}
	case nil:
		// None is None.
	default:
		if isNumber(l.t1) {
			if !pyEqual(l.t1, l.t2) {
				t.add(valuesChanged, l)
			}
			return
		}
		d.err = fmt.Errorf("deepdiff: gottp can't compare a value of Go type %T", l.t1)
	}
}

func (d *differ) diffStr(l *level, t tree) {
	s1, s2 := l.t1.(string), l.t2.(string)
	if s1 == s2 {
		return
	}
	if strings.Contains(s1, "\n") || strings.Contains(s2, "\n") {
		if diff := unifiedDiff(splitLines(s1), splitLines(s2)); len(diff) > 0 {
			l.diff, l.hasDiff = strings.Join(diff, "\n"), true
		}
	}
	t.add(valuesChanged, l)
}

func (d *differ) diffDict(l *level, t tree) {
	m1, m2 := l.t1.(map[string]interface{}), l.t2.(map[string]interface{})
	keys := func(m map[string]interface{}) []string {
		var out []string
		for _, k := range d.o.Order.Keys(m) {
			if !strings.HasPrefix(k, "__") {
				out = append(out, k)
			}
		}
		return out
	}
	k1, k2 := keys(m1), keys(m2)
	in1 := make(map[string]bool, len(k1))
	for _, k := range k1 {
		in1[k] = true
	}
	in2 := make(map[string]bool, len(k2))
	for _, k := range k2 {
		in2[k] = true
	}
	var intersect, added, removed []string
	for _, k := range k2 {
		if in1[k] {
			intersect = append(intersect, k)
		} else {
			added = append(added, k)
		}
	}
	for _, k := range k1 {
		if !in2[k] {
			removed = append(removed, k)
		}
	}
	if d.o.ThresholdToDiffDeeper != 0 {
		union := len(intersect) + len(added) + len(removed)
		if union > 1 && float64(len(intersect))/float64(union) < d.o.ThresholdToDiffDeeper {
			t.add(valuesChanged, l)
			return
		}
	}
	for _, k := range added {
		t.add(dictionaryItemAdded, l.branch(notPresent, m2[k], k, k))
	}
	for _, k := range removed {
		t.add(dictionaryItemRemoved, l.branch(m1[k], notPresent, k, k))
	}
	for _, k := range intersect {
		d.diff(l.branch(m1[k], m2[k], k, k), t)
		if d.err != nil {
			return
		}
	}
}

func allBasic(list []interface{}) bool {
	for _, v := range list {
		if !isBasic(v) {
			return false
		}
	}
	return true
}

func (d *differ) diffIterableInOrder(l *level, t tree) {
	l1, l2 := l.t1.([]interface{}), l.t2.([]interface{})
	if allBasic(l1) && allBasic(l2) {
		pass := tree{}
		d.diffByDifflib(l, l1, l2, pass)
		if pass.len() > 1 {
			pass2 := tree{}
			d.diffOneByOne(l, l1, l2, 0, len(l1), 0, len(l2), pass2)
			if pass.len() >= pass2.len() {
				pass = pass2
			}
		}
		for _, rt := range reportTypes {
			for _, lv := range pass[rt] {
				t.add(rt, lv)
			}
		}
		return
	}
	d.diffOneByOne(l, l1, l2, 0, len(l1), 0, len(l2), t)
}

// diffOneByOne is _diff_by_forming_pairs_and_comparing_one_by_one: it
// pairs t1[from1:to1] and t2[from2:to2] item by item, as zip_longest does.
func (d *differ) diffOneByOne(l *level, l1, l2 []interface{}, from1, to1, from2, to2 int, t tree) {
	c1, c2 := l1[from1:to1], l2[from2:to2]
	n := max(len(c1), len(c2))
	for k := 0; k < n; k++ {
		i, j := k+from1, k+from2
		switch {
		case k >= len(c2):
			t.add(iterableItemRemoved, l.branch(c1[k], notPresent, i, j))
		case k >= len(c1):
			t.add(iterableItemAdded, l.branch(notPresent, c2[k], i, j))
		default:
			x, y := c1[k], c2[k]
			if i != j && pyEqual(x, y) {
				t.add(iterableItemMoved, l.branch(x, y, i, j))
				continue
			}
			d.diff(l.branch(x, y, i, j), t)
			if d.err != nil {
				return
			}
		}
	}
}

func (d *differ) diffByDifflib(l *level, l1, l2 []interface{}, t tree) {
	a := make([]string, len(l1))
	for i, v := range l1 {
		a[i] = elementKey(v, i)
	}
	b := make([]string, len(l2))
	for j, v := range l2 {
		b[j] = elementKey(v, -1-j)
	}
	for _, op := range newSequenceMatcher(a, b, false).getOpcodes() {
		switch op.tag {
		case "replace":
			d.diffOneByOne(l, l1, l2, op.i1, op.i2, op.j1, op.j2, t)
		case "delete":
			for i := op.i1; i < op.i2; i++ {
				t.add(iterableItemRemoved, l.branch(l1[i], notPresent, i, i))
			}
		case "insert":
			for j := op.j1; j < op.j2; j++ {
				t.add(iterableItemAdded, l.branch(notPresent, l2[j], j, j))
			}
		}
	}
}

// indexedHash is DeepDiff's IndexedHash: an item and the indexes it is at.
type indexedHash struct {
	indexes []int
	item    interface{}
}

// orderedHashes is a hash table in insertion order.
type orderedHashes struct {
	keys []string
	m    map[string]*indexedHash
}

func (d *differ) hashtable(list []interface{}) *orderedHashes {
	ht := &orderedHashes{m: map[string]*indexedHash{}}
	for i, item := range list {
		h := d.hashes.hash(item)
		if e, ok := ht.m[h]; ok {
			e.indexes = append(e.indexes, i)
			continue
		}
		ht.keys = append(ht.keys, h)
		ht.m[h] = &indexedHash{indexes: []int{i}, item: item}
	}
	return ht
}

func (d *differ) diffIterableWithDeephash(l *level, t tree) {
	l1, l2 := l.t1.([]interface{}), l.t2.([]interface{})
	full1 := d.hashtable(l1)
	full2 := d.hashtable(l2)
	var added, removed []string
	for _, h := range full2.keys {
		if _, ok := full1.m[h]; !ok {
			added = append(added, h)
		}
	}
	for _, h := range full1.keys {
		if _, ok := full2.m[h]; !ok {
			removed = append(removed, h)
		}
	}
	getPairs := !(float64(len(added)+len(removed))/float64(len(full1.keys)+len(full2.keys)+1) > d.o.CutoffIntersectionForPairs)
	pairs := map[string]string{}
	if d.passes < d.o.MaxPasses && getPairs {
		d.passes++
		pairs = d.mostInCommonPairs(added, removed, full2, full1)
		if d.err != nil {
			return
		}
	}
	removedLeft := append([]string(nil), removed...)
	dropRemoved := func(h string) {
		for i, r := range removedLeft {
			if r == h {
				removedLeft = append(removedLeft[:i], removedLeft[i+1:]...)
				return
			}
		}
	}
	for _, h := range added {
		after := full2.m[h]
		other, paired := pairs[h]
		if paired {
			delete(pairs, h)
			delete(pairs, other)
			dropRemoved(other)
			before := full1.m[other]
			d.diff(l.branch(before.item, after.item, before.indexes[0], after.indexes[0]), t)
			if d.err != nil {
				return
			}
			continue
		}
		idx := after.indexes[0]
		t.add(iterableItemAdded, l.branch(notPresent, after.item, idx, idx))
	}
	for _, h := range removedLeft {
		before := full1.m[h]
		idx := before.indexes[0]
		t.add(iterableItemRemoved, l.branch(before.item, notPresent, idx, idx))
	}
}

// mostInCommonPairs is _get_most_in_common_pairs_in_iterables: it pairs
// added and removed items by their rough distance. The pairs map goes both
// ways.
func (d *differ) mostInCommonPairs(added, removed []string, t2 *orderedHashes, t1 *orderedHashes) map[string]string {
	type distSet struct {
		dists []float64
		sets  map[float64][]string
	}
	most := map[string]*distSet{}
	var mostOrder []string
	for _, ah := range added {
		for _, rh := range removed {
			dist, err := d.roughDistance(t1.m[rh].item, t2.m[ah].item)
			if err != nil {
				d.err = err
				return nil
			}
			if dist >= d.o.CutoffDistanceForPairs {
				continue
			}
			ds, ok := most[ah]
			if !ok {
				ds = &distSet{sets: map[float64][]string{}}
				most[ah] = ds
				mostOrder = append(mostOrder, ah)
			}
			if _, ok := ds.sets[dist]; !ok {
				ds.dists = append(ds.dists, dist)
			}
			if !contains(ds.sets[dist], rh) {
				ds.sets[dist] = append(ds.sets[dist], rh)
			}
		}
	}
	distToFrom := map[float64][]string{}
	var allDists []float64
	for _, from := range mostOrder {
		for _, dist := range most[from].dists {
			if _, ok := distToFrom[dist]; !ok {
				allDists = append(allDists, dist)
			}
			if !contains(distToFrom[dist], from) {
				distToFrom[dist] = append(distToFrom[dist], from)
			}
		}
	}
	sort.Float64s(allDists)
	used := map[string]bool{}
	pairs := map[string]string{}
	var pairOrder []string
	for _, dist := range allDists {
		froms := distToFrom[dist]
		for len(froms) > 0 {
			from := froms[len(froms)-1]
			froms = froms[:len(froms)-1]
			if used[from] {
				continue
			}
			tos := most[from].sets[dist]
			for len(tos) > 0 {
				to := tos[len(tos)-1]
				tos = tos[:len(tos)-1]
				if !used[to] {
					used[from] = true
					used[to] = true
					if _, ok := pairs[from]; !ok {
						pairOrder = append(pairOrder, from)
					}
					pairs[from] = to
				}
			}
			most[from].sets[dist] = tos
		}
		distToFrom[dist] = froms
	}
	both := make(map[string]string, 2*len(pairs))
	for _, from := range pairOrder {
		both[from] = pairs[from]
	}
	for _, from := range pairOrder {
		both[pairs[from]] = from
	}
	return both
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// roughDistance is _get_rough_distance_of_hashed_objs: the distance of two
// numbers, or the length of the delta of DeepDiff(removed, added) over the
// rough lengths of the two.
func (d *differ) roughDistance(removed, added interface{}) (float64, error) {
	maxDist := d.o.CutoffDistanceForPairs
	if isNumber(removed) && isNumber(added) {
		if pyEqual(removed, added) {
			return 0, nil
		}
		n1, ok1 := toFloat(removed)
		n2, ok2 := toFloat(added)
		if !ok1 || !ok2 {
			return 0, fmt.Errorf("deepdiff: int too large to convert to float (OverflowError)")
		}
		divisor := (n1 + n2) / maxDist
		if divisor == 0 {
			return maxDist, nil
		}
		// min(max_, abs(...)): the distance unless it isn't below max_.
		v := math.Abs((n1 - n2) / divisor)
		if v < maxDist {
			return v, nil
		}
		return maxDist, nil
	}
	t := tree{}
	d.diff(&level{t1: removed, t2: added}, t)
	if d.err != nil {
		return 0, d.err
	}
	mutualAddRemovesToValueChanges(t)
	length := deltaLength(t)
	if length == 0 {
		return 0, nil
	}
	return float64(length) / float64(roughLength(removed)+roughLength(added)), nil
}

// deltaLength is _get_item_length of the directed delta view of t, for a
// diff with ignore_order (the only kind distances are taken of).
func deltaLength(t tree) int {
	n := 0
	for _, l := range t[typeChanges] {
		n += 2 // old_type and new_type
		includeValues := true
		if conv, ok := convertTo(typeName(l.t2), l.t1); ok {
			includeValues = !pyEqual(conv, l.t2)
		}
		if includeValues {
			n += itemLength(l.t2)
		}
	}
	for _, l := range t[dictionaryItemAdded] {
		n += itemLength(l.t2)
	}
	for _, l := range t[dictionaryItemRemoved] {
		n += itemLength(l.t1)
	}
	for _, l := range t[valuesChanged] {
		n += itemLength(l.t2)
	}
	for _, l := range t[iterableItemAdded] {
		n += itemLength(l.t2)
	}
	for _, l := range t[iterableItemRemoved] {
		n += itemLength(l.t1)
	}
	return n
}

// mutualAddRemovesToValueChanges is TreeResult's
// mutual_add_removes_to_become_value_changes: an item removed and an item
// added at the same path are a changed value.
func mutualAddRemovesToValueChanges(t tree) {
	added, removed := t[iterableItemAdded], t[iterableItemRemoved]
	if len(added) == 0 || len(removed) == 0 {
		return
	}
	addedPaths := map[string]*level{}
	for _, l := range added {
		addedPaths[l.path(false)] = l
	}
	removedPaths := map[string]*level{}
	for _, l := range removed {
		removedPaths[l.path(false)] = l
	}
	mutual := map[*level]*level{}
	for p, before := range removedPaths {
		if after, ok := addedPaths[p]; ok {
			mutual[before] = after
		}
	}
	if len(mutual) == 0 {
		return
	}
	afters := map[*level]bool{}
	var keptRemoved []*level
	for _, l := range removed {
		after, ok := mutual[l]
		if !ok {
			keptRemoved = append(keptRemoved, l)
			continue
		}
		afters[after] = true
		l.t2 = after.t2
		t.add(valuesChanged, l)
	}
	var keptAdded []*level
	for _, l := range added {
		if !afters[l] {
			keptAdded = append(keptAdded, l)
		}
	}
	t[iterableItemRemoved], t[iterableItemAdded] = keptRemoved, keptAdded
}

// textView is DeepDiff's TextResult for t.
func textView(t tree, verbose int, ko *keyorder.Table) map[string]interface{} {
	// put is m[k] = v, recording the key's place in m, as Python's dict
	// keeps it.
	put := func(m map[string]interface{}, k string, v interface{}) {
		ko.Add(m, k)
		m[k] = v
	}
	out := map[string]interface{}{}
	if ls := t[typeChanges]; len(ls) > 0 {
		m := map[string]interface{}{}
		for _, l := range ls {
			entry := map[string]interface{}{"old_type": TypeRepr(l.t1), "new_type": TypeRepr(l.t2)}
			ko.Set(entry, []string{"old_type", "new_type"})
			path := l.path(false)
			if verbose > 1 {
				if np := l.path(true); np != path {
					put(entry, "new_path", np)
				}
			}
			if verbose > 0 {
				put(entry, "old_value", l.t1)
				put(entry, "new_value", l.t2)
			}
			put(m, path, entry)
		}
		put(out, typeChanges, m)
	}
	for _, rt := range []string{dictionaryItemAdded, dictionaryItemRemoved} {
		ls := t[rt]
		if len(ls) == 0 {
			continue
		}
		if verbose >= 2 {
			m := map[string]interface{}{}
			for _, l := range ls {
				put(m, l.path(false), reported(l))
			}
			put(out, rt, m)
			continue
		}
		var paths []interface{}
		seen := map[string]bool{}
		for _, l := range ls {
			p := l.path(false)
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
		put(out, rt, paths)
	}
	if ls := t[valuesChanged]; len(ls) > 0 && verbose > 0 {
		m := map[string]interface{}{}
		for _, l := range ls {
			path := l.path(false)
			entry := map[string]interface{}{"new_value": l.t2, "old_value": l.t1}
			ko.Set(entry, []string{"new_value", "old_value"})
			if verbose > 1 {
				if np := l.path(true); np != path {
					put(entry, "new_path", np)
				}
			}
			if l.hasDiff {
				put(entry, "diff", l.diff)
			}
			put(m, path, entry)
		}
		put(out, valuesChanged, m)
	}
	for _, rt := range []string{iterableItemAdded, iterableItemRemoved} {
		ls := t[rt]
		if len(ls) == 0 {
			continue
		}
		m := map[string]interface{}{}
		for _, l := range ls {
			put(m, l.path(false), reported(l))
		}
		put(out, rt, m)
	}
	if ls := t[iterableItemMoved]; len(ls) > 0 && verbose > 1 {
		m := map[string]interface{}{}
		for _, l := range ls {
			moved := map[string]interface{}{"new_path": l.path(true), "value": l.t2}
			ko.Set(moved, []string{"new_path", "value"})
			put(m, l.path(false), moved)
		}
		put(out, iterableItemMoved, m)
	}
	return out
}

// reported is the value DeepDiff reports for an added or removed item: t2,
// or t1 when there is no t2.
func reported(l *level) interface{} {
	if l.t2 != notPresent {
		return l.t2
	}
	return l.t1
}
