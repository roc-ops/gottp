package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// benchYANGModule has the constraints the validator checks per entry: a
// when on an identity, a unique, a keyed nested list.
const benchYANGModule = `module t-bench {
  yang-version 1.1;
  namespace "urn:t:bench";
  prefix b;
  identity if-type;
  identity ethernet { base if-type; }
  container interfaces {
    list interface {
      key name;
      unique "ip";
      leaf name { type string; }
      leaf type { type identityref { base if-type; } }
      leaf ip { type string; }
      leaf mtu { type uint16; }
      container ethernet {
        when "derived-from-or-self(../type, 'b:ethernet')";
        leaf speed { type string; mandatory true; }
      }
      list unit { key id; leaf id { type string; } }
    }
  }
}`

const benchYANGTemplate = `<group name="interfaces.interface*" yang="t-bench:interfaces/interface">
interface {{ name }}
 type {{ type }}
 ip {{ ip }}
 mtu {{ mtu | to_int }}
 <group name="ethernet">
 speed {{ speed }}
 </group>
 <group name="unit*">
 unit {{ id }}
 </group>
</group>`

// BenchmarkParseWithValidationLarge validates a large result: 20000
// interfaces, each with an ethernet container and three units.
func BenchmarkParseWithValidationLarge(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "interface eth%d\n type t-bench:ethernet\n ip 10.%d.%d.1\n mtu 1500\n speed 10G\n unit 0\n unit 1\n unit 2\n", i, i/256, i%256)
	}
	input := sb.String()
	ct, err := gottp.CompileTemplate(benchYANGTemplate)
	if err != nil {
		b.Fatal(err)
	}
	opts := &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-bench": benchYANGModule}}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := ct.ParseWithValidation(gottp.Inputs{"in": input}, nil, opts)
		if err != nil {
			b.Fatal(err)
		}
		if vr := res.ValidationResults["interfaces.interface*"]; vr == nil || !vr.Valid {
			b.Fatalf("not valid: %v", vr)
		}
	}
}

// BenchmarkParseWithValidationLargePlain validates 20000 interfaces
// against t-ifs.yang, which has no when, if-feature or unique.
func BenchmarkParseWithValidationLargePlain(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "interface eth%d\n mtu 1500\n vlan 10\n vlan 20\n", i)
	}
	input := sb.String()
	ct, err := gottp.CompileTemplate(`<group name="interfaces.interface*" yang="t-ifs:interfaces/interface">
interface {{ name }}
 mtu {{ mtu | to_int }}
 vlan {{ vlans | joinmatches }}
</group>`)
	if err != nil {
		b.Fatal(err)
	}
	opts := &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Files: []string{"testdata/yang/t-ifs.yang"}}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := ct.ParseWithValidation(gottp.Inputs{"in": input}, nil, opts)
		if err != nil {
			b.Fatal(err)
		}
		if vr := res.ValidationResults["interfaces.interface*"]; vr == nil || !vr.Valid {
			b.Fatalf("not valid: %v", vr)
		}
	}
}
