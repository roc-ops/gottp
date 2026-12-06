package yang

import "testing"

// Refines the validator can't apply reliably leave their target, and the
// nodes under it, out of what is required (see nodeProps.skip); the
// refines yangson checks are in clusterCases.
const refineModule = `module t-refine {
  yang-version 1.1;
  namespace "urn:t:t-refine";
  prefix tr;

  grouping gd {
    container outer {
      container inner { leaf m { type string; mandatory true; } }
      leaf-list ll { type string; min-elements 1; }
    }
  }
  grouping gch {
    choice c { container s { leaf a { type string; mandatory true; } } leaf t { type string; } }
  }
  container top {
    list partial { key id; leaf id { type uint8; } uses gd { refine outer/nosuch { presence "x"; } } }
    list badvalue { key id; leaf id { type uint8; } uses gd { refine outer/ll { min-elements many; } } }
    list shorthand { key id; leaf id { type uint8; } uses gch { refine c/s/a { mandatory false; } } }
    list deviated { key id; leaf id { type uint8; } uses gd { refine outer/inner/m { mandatory false; } } }
    list plain { key id; leaf id { type uint8; } uses gd; }
    list devfalse { key id; leaf id { type uint8; } container c { leaf m { type string; mandatory true; } } }
  }
  deviation /tr:top/tr:devfalse/tr:c/tr:m { deviate replace { mandatory false; } }
  deviation /tr:top/tr:deviated/tr:outer/tr:inner/tr:m { deviate replace { mandatory true; } }
}`

func TestRefinesNotApplied(t *testing.T) {
	v := newTestValidator(t, "t-refine", refineModule)
	rec := map[string]interface{}{"id": 1.0}
	// Without refines, outer's inner/m and ll are required.
	res := v.Validate(rec, "t-refine:top/plain", "g")
	checkLines(t, "errors", describe(res.Errors), []string{
		"m: Required field 'outer/inner/m' is missing",
		"ll: Field 'll' has 0 entries, fewer than min-elements 1",
	})
	// A path that ends below a node it reaches: that node and those
	// under it are left out.
	assertValid(t, v.Validate(rec, "t-refine:top/partial", "g"))
	assertValid(t, v.Validate(map[string]interface{}{"id": 1.0, "outer": map[string]interface{}{"inner": map[string]interface{}{}}}, "t-refine:top/partial", "g"))
	// A value that isn't a number: ll is left out, inner/m is not.
	res = v.Validate(rec, "t-refine:top/badvalue", "g")
	checkLines(t, "errors", describe(res.Errors), []string{"m: Required field 'outer/inner/m' is missing"})
	// A path may leave out a shorthand case.
	assertValid(t, v.Validate(map[string]interface{}{"id": 1.0, "s": map[string]interface{}{}}, "t-refine:top/shorthand", "g"))
	// A node a deviation also changes is left out.
	res = v.Validate(map[string]interface{}{"id": 1.0, "outer": map[string]interface{}{"inner": map[string]interface{}{}, "ll": []interface{}{"a"}}}, "t-refine:top/deviated", "g")
	assertValid(t, res)
	// A deviation that makes a leaf not mandatory (MIGRATION_GUIDE's
	// advice) applies.
	assertValid(t, v.Validate(rec, "t-refine:top/devfalse", "g"))
	m, err := v.moduleSet.FindSchemaByPath("t-refine:top/deviated/outer/inner/m")
	if err != nil {
		t.Fatal(err)
	}
	if !v.props(m).skip || m.Mandatory.String() != "true" {
		t.Errorf("deviated m: skip=%v mandatory=%v, want skip, mandatory true", v.props(m).skip, m.Mandatory)
	}
}
