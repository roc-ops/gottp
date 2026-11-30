package yang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #360: with YANGModules.Features set, the if-features of enums, bits and
// identities are evaluated, and a feature whose own if-feature is false is
// not supported.
const featModule = `module t-feat {
  yang-version 1.1;
  namespace "urn:t:t-feat";
  prefix tf;
  feature fa;
  feature fb;
  feature fc { if-feature fb; }
  identity base1;
  identity i2 { base base1; }
  identity i3 { if-feature fb; base base1; }
  identity i4 { base i3; }
  identity i5 { if-feature fa; base base1; }
  typedef te {
    type enumeration {
      enum a;
      enum b { if-feature fb; }
      enum c;
      enum d { if-feature fa; value 10; }
    }
  }
  container top {
    leaf t1 { type te; }
    leaf t2 { type te { enum a; enum b; enum d; } }
    leaf e1 { type enumeration { enum x; enum y { if-feature "fa and fb"; } } }
    leaf b1 { type bits { bit x; bit y { if-feature fb; } bit z; } }
    leaf ir { type identityref { base base1; } }
    leaf u { type union { type te; type int8; } }
  }
}`

var featCases = []struct {
	data  map[string]interface{}
	valid bool
}{
	{map[string]interface{}{"t1": "a"}, true},
	{map[string]interface{}{"t1": "b"}, false},
	{map[string]interface{}{"t1": "d"}, true},
	{map[string]interface{}{"t2": "b"}, false},
	{map[string]interface{}{"t2": "c"}, false},
	{map[string]interface{}{"t2": "d"}, true},
	{map[string]interface{}{"e1": "y"}, false},
	{map[string]interface{}{"e1": "x"}, true},
	{map[string]interface{}{"b1": "x z"}, true},
	{map[string]interface{}{"b1": "x y"}, false},
	{map[string]interface{}{"b1": "w"}, false},
	{map[string]interface{}{"ir": "i2"}, true},
	{map[string]interface{}{"ir": "i3"}, false},
	{map[string]interface{}{"ir": "i4"}, false},
	{map[string]interface{}{"ir": "i5"}, true},
	{map[string]interface{}{"u": "b"}, false},
	{map[string]interface{}{"u": "c"}, true},
}

func TestFeatureValues(t *testing.T) {
	v := newTestValidator(t, "t-feat", featModule)
	// fc depends on fb, which isn't supported: fc is left out, with a
	// warning.
	v.moduleSet.SetFeatures([]string{"fa", "fc"})
	for _, c := range featCases {
		res := v.Validate(c.data, "t-feat:top", "g")
		if res.Valid != c.valid {
			t.Errorf("%v: Valid = %v, want %v: %q", c.data, res.Valid, c.valid, describe(res.Errors))
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0].Message, "names t-feat:fc, whose if-feature") {
			t.Errorf("%v: warnings %q", c.data, describe(res.Warnings))
		}
	}
	// Without the features set, an enum, bit or identity under an
	// if-feature is accepted, as before.
	v2 := newTestValidator(t, "t-feat", featModule)
	for _, c := range featCases {
		res := v2.Validate(c.data, "t-feat:top", "g")
		_, isBits := c.data["b1"]
		wantValid := c.valid || !isBits && c.data["t2"] != "c" || isBits && c.data["b1"] != "w"
		if res.Valid != wantValid {
			t.Errorf("no features, %v: Valid = %v, want %v", c.data, res.Valid, wantValid)
		}
	}
}

// TestFeatureValuesOracle checks featCases' verdicts against yangson with
// the module implementing feature fa.
func TestFeatureValuesOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-feat.yang"), []byte(featModule), 0o644); err != nil {
		t.Fatal(err)
	}
	var docs []interface{}
	for _, c := range featCases {
		docs = append(docs, map[string]interface{}{"t-feat:top": c.data})
	}
	lines := runYangsonFeatures(t, py, dir, "t-feat", "fa", docs)
	for i, c := range featCases {
		if (lines[i] == "valid") != c.valid {
			t.Errorf("%v: yangson says %s, the case %v", c.data, lines[i], c.valid)
		}
	}
	// yangson rejects a library with a feature whose if-feature is false.
	lines = runYangsonFeatures(t, py, dir, "t-feat", "fa,fc", docs[:1])
	if !strings.Contains(lines[0], "FeaturePrerequisiteError") {
		t.Errorf("fc without fb: yangson says %s", lines[0])
	}
}
