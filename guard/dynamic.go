package guard

import (
	"regexp"
	"strings"
)

// A TTP group with a dynamic path (name="devices.{{ hostname }}") puts
// captured values into the output's object keys. dynamicKeys tells such keys
// from the template's own names, and recovers the variable a key came from.

var (
	groupNameRe = regexp.MustCompile(`<group\b[^>]*?\bname\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	varNameRe   = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_]*)`)
	dynSegRe    = regexp.MustCompile(`^\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}$`)
)

type dynamicKeys struct {
	// literals are the names the template writes: variable names and the
	// literal parts of group paths. A key that is one isn't a value.
	literals map[string]bool
	// paths are the group paths with a dynamic part, split at ".": a
	// dynamic part is the variable's name, marked by dyn.
	paths [][]pathSeg
}

type pathSeg struct {
	name string
	dyn  bool
}

// dynamicKeysOf reads a template's group paths. It returns nil when no group
// path is dynamic: every key is then one of the template's names.
func dynamicKeysOf(template string) *dynamicKeys {
	d := &dynamicKeys{literals: map[string]bool{}}
	for _, m := range varNameRe.FindAllStringSubmatch(template, -1) {
		d.literals[m[1]] = true
	}
	any := false
	for _, m := range groupNameRe.FindAllStringSubmatch(template, -1) {
		name := m[1] + m[2]
		var segs []pathSeg
		dynamic := false
		for _, part := range strings.Split(name, ".") {
			part = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(part), "*"))
			if v := dynSegRe.FindStringSubmatch(part); v != nil {
				segs = append(segs, pathSeg{name: v[1], dyn: true})
				dynamic = true
				continue
			}
			d.literals[part] = true
			segs = append(segs, pathSeg{name: part})
		}
		if dynamic {
			d.paths = append(d.paths, segs)
			any = true
		}
	}
	if !any {
		return nil
	}
	return d
}

// variable returns, for a key (keys[len(keys)-1], below keys[:len(keys)-1]),
// whether it is a captured value, and the dynamic variable it came from: ""
// when more than one could have made it, or none.
func (d *dynamicKeys) variable(keys []string) (dynamic bool, variable string) {
	if d == nil || len(keys) == 0 {
		return false, ""
	}
	key := keys[len(keys)-1]
	if d.literals[key] {
		return false, ""
	}
	parent := ""
	if len(keys) > 1 {
		parent = keys[len(keys)-2]
	}
	cands := map[string]bool{}
	for _, segs := range d.paths {
		for j, s := range segs {
			if !s.dyn {
				continue
			}
			// The first part of a path follows its parent group's path,
			// whatever that is; a later one follows its own path's
			// previous part.
			if j == 0 || segs[j-1].dyn || segs[j-1].name == parent {
				cands[s.name] = true
			}
		}
	}
	if len(cands) != 1 {
		return true, ""
	}
	for v := range cands {
		variable = v
	}
	return true, variable
}

// path returns the variable path of keys with each captured key replaced by
// "{{ variable }}" ("{{ ? }}" when the variable can't be told), so a path
// never holds a value.
func (d *dynamicKeys) path(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k
		if dyn, v := d.variable(keys[:i+1]); dyn {
			if v == "" {
				v = "?"
			}
			out[i] = "{{ " + v + " }}"
		}
	}
	return out
}
