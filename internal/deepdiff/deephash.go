package deepdiff

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"sort"
	"strings"
)

// hasher is DeepDiff's DeepHash (deephash.py, deepdiff 8.6) with the
// parameters DeepDiff passes it by default: sha256 hashes, private
// variables ("__" keys) ignored, repetition ignored and iterable order
// ignored. One hasher is shared by a whole DeepDiff call, as DeepDiff
// shares its hashes dict: a str, number or bool is cached by value, so a
// number hashed once as 1 is found again as 1.0 (Python's dict finds 1.0
// under the key 1), and hashes as "int:1".
type hasher struct {
	strs map[string]string
	nums map[string]string
}

func newHasher() *hasher {
	return &hasher{strs: map[string]string{}, nums: map[string]string{}}
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// clean is prepare_string_for_hashing for a str: "str:" + s.
func clean(s string) string { return "str:" + s }

func (h *hasher) hash(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return sha(clean("NONE"))
	case bool:
		if x {
			return sha(clean("bool:true"))
		}
		return sha(clean("bool:false"))
	case string:
		if r, ok := h.strs[x]; ok {
			return r
		}
		r := sha(clean(x))
		h.strs[x] = r
		return r
	case int, *big.Int, float64:
		key, cacheable := numberKey(x)
		if cacheable {
			if r, ok := h.nums[key]; ok {
				return r
			}
		}
		r := sha(clean(typeName(x) + ":" + pyStr(x)))
		if cacheable {
			h.nums[key] = r
		}
		return r
	case map[string]interface{}:
		var parts []string
		for _, k := range sortedKeys(x) {
			if strings.HasPrefix(k, "__") {
				continue
			}
			parts = append(parts, h.hash(k)+":"+h.hash(x[k]))
		}
		sort.Strings(parts)
		return sha(clean("dict:{" + strings.Join(parts, ";") + "}"))
	case []interface{}:
		seen := map[string]bool{}
		var parts []string
		for _, item := range x {
			s := h.hash(item)
			if !seen[s] {
				seen[s] = true
				parts = append(parts, s)
			}
		}
		sort.Strings(parts)
		return sha(clean("list:" + strings.Join(parts, ",")))
	}
	return sha(clean(pyStr(v)))
}

// roughLength is DeepHash's count for v: the number of objects that went
// into its hash (DeepDiff's __get_item_rough_length).
func roughLength(v interface{}) int {
	switch x := v.(type) {
	case map[string]interface{}:
		n := 1
		for k, item := range x {
			n++
			if strings.HasPrefix(k, "__") {
				continue
			}
			n += roughLength(item)
		}
		return n
	case []interface{}:
		n := 1
		for _, item := range x {
			n += roughLength(item)
		}
		return n
	}
	return 1
}

// itemLength is distance.py's _get_item_length for a value in a delta: the
// number of strings and numbers in it. Dict keys that start with "_", and
// the keys "deep_distance" and "new_path", don't count; None counts 0.
func itemLength(v interface{}) int {
	switch x := v.(type) {
	case map[string]interface{}:
		n := 0
		for k, item := range x {
			if strings.HasPrefix(k, "_") || k == "deep_distance" || k == "new_path" {
				continue
			}
			n += itemLength(item)
		}
		return n
	case []interface{}:
		n := 0
		for _, item := range x {
			n += itemLength(item)
		}
		return n
	case nil:
		return 0
	}
	return 1
}
