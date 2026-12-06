package guard

import (
	"io/fs"
	"path"
	"sort"
)

// FinalValue reports whether a value counts in the final check before an
// anonymized copy is served (FinalCheck): a host name, domain, email,
// secret, serial or AS number, or a value of any kind shaped like a host name
// (GlueChecked). A description or username value that is an interface
// name (InterfaceShaped) doesn't count, and neither do its ordinary words
// ("Management"); the interface-name exemption never applies to a value
// of another kind (a hostname field's "mgmt01" counts). An AS number
// counts when it has four digits or more (asnCounted), as a number of its
// own (HoldsCopy).
func FinalValue(v FoundValue) bool {
	if v.Kind == KindASN {
		return asnCounted(v.Value)
	}
	if !GlueChecked(v.Kind, v.Value) && v.Kind != KindSerial {
		return false
	}
	return !(InterfaceShaped(v.Value) && (v.Kind == KindDescription || v.Kind == KindUsername))
}

// FinalValues returns the values of values that count in the final check
// (FinalValue), in order.
func FinalValues(values []FoundValue) []FoundValue {
	var out []FoundValue
	for _, v := range values {
		if FinalValue(v) {
			out = append(out, v)
		}
	}
	return out
}

// FinalHit is a file the final check finds a value in. It never holds the
// value: Preview masks it.
type FinalHit struct {
	// File is the file's path.
	File string `json:"file"`
	// InName is true when the value is in the file's path, not its
	// content.
	InName bool `json:"in_name,omitempty"`
	// Kind is the value's kind.
	Kind string `json:"kind"`
	// Preview is the value masked (PreviewKind).
	Preview string `json:"preview"`
}

// FinalCheck is the last check before an anonymized copy of a library is
// served (gottp mcp --anonymize) or shown as such (gottp anonymize
// --dry-run): no file of files, by its content or its path, and no path of
// names (files left out whose names are still shown), may hold a copy
// (HoldsAnyCopy) of a value of values that counts (FinalValue). A value is
// exempt in a file when a guard.yaml of fsys accepts it with a scope
// covering that file (the library, the file's parser, or the file
// itself), and a guard.yaml file may hold the values it accepts itself.
//
// It returns the hits sorted by file, one per file, place (content or
// name) and value.
func FinalCheck(fsys fs.FS, values []FoundValue, files, names []string) ([]FinalHit, error) {
	final := FinalValues(values)
	if len(final) == 0 {
		return nil, nil
	}
	idx, err := acceptanceIndex(fsys)
	if err != nil {
		return nil, err
	}
	var hits []FinalHit
	check := func(file, text string, inName bool, own map[string]bool) {
		for _, v := range final {
			if own[v.Value] || idx.valueAccepted(v.Value, file) {
				continue
			}
			if HoldsAnyCopy(text, []FoundValue{v}) {
				hits = append(hits, FinalHit{File: file, InName: inName, Kind: v.Kind, Preview: PreviewKind(v.Kind, v.Value)})
			}
		}
	}
	for _, f := range files {
		check(f, f, true, nil)
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, err
		}
		var own map[string]bool
		if path.Base(f) == FileName {
			own = map[string]bool{}
			if gf, err := ParseFile(data); err == nil {
				for _, a := range gf.Accepted {
					own[a.Value] = true
				}
			}
		}
		check(f, string(data), false, own)
	}
	for _, n := range names {
		check(n, n, true, nil)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].File < hits[j].File })
	return hits, nil
}
