// PROTOTYPE gottp#37 schema layout: throwaway, never merge.
package gottp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const protoBriefOut = `Interface              IP-Address      OK? Method Status                Protocol
GigabitEthernet0/0     10.0.0.1        YES NVRAM  up                    up
GigabitEthernet0/1     unassigned      YES unset  down                  down
`
const protoBriefBad = `Interface              IP-Address      OK? Method Status                Protocol
GigabitEthernet0/0     10.0.0.1        MAYBE NVRAM  up                    up
`

func protoTmpl(path string) string {
	return fmt.Sprintf(`<group name="_hdr_" void="">
Interface IP-Address OK? Method Status Protocol {{ _start_ }}
</group>
<group name="interfaces*" yang="%s">
{{ interface | exclude("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>`, path)
}

type protoOption struct {
	name, path, badPath string
	files                map[string]string
}

func protoRun(t *testing.T, files map[string]string, path, input string) string {
	ct, err := CompileTemplate(protoTmpl(path))
	if err != nil {
		return "compile error: " + err.Error()
	}
	res, err := ct.ParseWithValidation(Inputs{"_root_template_": input}, nil,
		&ParseOptions{YANGModules: &YANGModules{Modules: files}})
	if err != nil {
		return "LOAD/PARSE ERROR: " + err.Error()
	}
	var b strings.Builder
	keys := []string{}
	for k := range res.ValidationResults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vr := res.ValidationResults[k]
		fmt.Fprintf(&b, "group %s: valid=%v", k, vr.Valid)
		for _, e := range vr.Errors {
			fmt.Fprintf(&b, "\n  ERROR   %s", e.Message)
		}
		for _, w := range vr.Warnings {
			fmt.Fprintf(&b, "\n  WARNING %s", w.Message)
		}
		b.WriteString("\n")
	}
	if len(keys) == 0 {
		b.WriteString("(no validation results)\n")
	}
	return b.String()
}

const briefLeaves = `
      leaf interface { type string; }
      leaf ip { type string; }
      leaf ok { type enumeration { enum YES; enum NO; } }
      leaf method { type string; }
      leaf status { type string; }
      leaf protocol { type string; }`

func protoOptions() []protoOption {
	// Option 1: today's #43 rule, one self-contained module per command.
	o1 := map[string]string{
		"cisco-ios-15.2-show-ip-interface-brief": `module cisco-ios-15.2-show-ip-interface-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:cisco-ios:15.2:show-ip-interface-brief";
  prefix sipib;
  list interfaces {
    key interface;` + briefLeaves + `
  }
}`,
		"cisco-ios-15.2-show-version": `module cisco-ios-15.2-show-version {
  yang-version 1.1;
  namespace "urn:gottp:parser:cisco-ios:15.2:show-version";
  prefix sver;
  container version { leaf hostname { type string; } leaf uptime { type string; } }
}`,
	}
	// Option 2: user's idea. Platform module, version containers, one
	// submodule per command holding a grouping the versions reuse.
	o2 := map[string]string{
		"cisco-ios": `module cisco-ios {
  yang-version 1.1;
  namespace "urn:gottp:parser:cisco-ios";
  prefix ios;
  include cisco-ios-show-ip-interface-brief;
  include cisco-ios-show-version;
  container v15.2 {
    container show-ip-interface-brief { uses show-ip-interface-brief-v1; }
    container show-version { uses show-version-v1; }
  }
  container v17.3 {
    container show-ip-interface-brief { uses show-ip-interface-brief-v2; }
    container show-version { uses show-version-v1; }
  }
}`,
		"cisco-ios-show-ip-interface-brief": `submodule cisco-ios-show-ip-interface-brief {
  yang-version 1.1;
  belongs-to cisco-ios { prefix ios; }
  grouping show-ip-interface-brief-v1 {
    list interfaces {
      key interface;` + briefLeaves + `
    }
  }
  grouping show-ip-interface-brief-v2 {
    description "17.3 added a vrf column";
    list interfaces {
      key interface;` + briefLeaves + `
      leaf vrf { type string; }
    }
  }
}`,
		"cisco-ios-show-version": `submodule cisco-ios-show-version {
  yang-version 1.1;
  belongs-to cisco-ios { prefix ios; }
  grouping show-version-v1 {
    container version { leaf hostname { type string; } leaf uptime { type string; } }
  }
}`,
	}
	// Option 3: module per platform+version, one submodule per command.
	o3 := map[string]string{
		"cisco-ios-15.2": `module cisco-ios-15.2 {
  yang-version 1.1;
  namespace "urn:gottp:parser:cisco-ios:15.2";
  prefix ios152;
  include cisco-ios-15.2-show-ip-interface-brief;
  include cisco-ios-15.2-show-version;
}`,
		"cisco-ios-15.2-show-ip-interface-brief": `submodule cisco-ios-15.2-show-ip-interface-brief {
  yang-version 1.1;
  belongs-to cisco-ios-15.2 { prefix ios152; }
  container show-ip-interface-brief {
    list interfaces {
      key interface;` + briefLeaves + `
    }
  }
}`,
		"cisco-ios-15.2-show-version": `submodule cisco-ios-15.2-show-version {
  yang-version 1.1;
  belongs-to cisco-ios-15.2 { prefix ios152; }
  container show-version {
    container version { leaf hostname { type string; } leaf uptime { type string; } }
  }
}`,
	}
	o2b := map[string]string{}
	for k, v := range o2 {
		v = strings.ReplaceAll(v, "v15.2", "v15-2")
		o2b[k] = strings.ReplaceAll(v, "v17.3", "v17-3")
	}
	return []protoOption{
		{"1-module-per-command", "cisco-ios-15.2-show-ip-interface-brief:interfaces", "", o1},
		{"2-platform-module-version-containers", "cisco-ios:v15.2/show-ip-interface-brief/interfaces", "cisco-ios:v15.2/show-ip-interface-brief", o2},
		{"2b-version-containers-no-dots", "cisco-ios:v15-2/show-ip-interface-brief/interfaces", "cisco-ios:v15-2/show-ip-interface-brief", o2b},
		{"3-module-per-platform-version", "cisco-ios-15.2:show-ip-interface-brief/interfaces", "cisco-ios-15.2:show-ip-interface-brief", o3},
	}
}

func TestProtoYANGLayouts(t *testing.T) {
	out := map[string]map[string]string{}
	for _, o := range protoOptions() {
		r := map[string]string{}
		r["good data"] = protoRun(t, o.files, o.path, protoBriefOut)
		r["bad data (ok=MAYBE)"] = protoRun(t, o.files, o.path, protoBriefBad)
		if o.badPath != "" {
			r["path one level too high"] = protoRun(t, o.files, o.badPath, protoBriefOut)
		}
		if o.name[0] == '2' {
			v17 := strings.Replace(strings.Replace(o.path, "15.2", "17.3", 1), "15-2", "17-3", 1)
			r["v17.3 path (vrf added)"] = protoRun(t, o.files, v17, protoBriefOut)
			only := map[string]string{"cisco-ios-show-ip-interface-brief": o.files["cisco-ios-show-ip-interface-brief"]}
			r["submodule loaded without its module"] = protoRun(t, only, o.path, protoBriefOut)
			r["yang= names the submodule"] = protoRun(t, o.files, strings.Replace(o.path, "cisco-ios:", "cisco-ios-show-ip-interface-brief:", 1), protoBriefOut)
			noInc := map[string]string{}
			for k, v := range o.files {
				noInc[k] = v
			}
			noInc["cisco-ios"] = strings.Replace(o.files["cisco-ios"], "  include cisco-ios-show-version;\n", "", 1)
			r["module forgot an include"] = protoRun(t, noInc, o.path, protoBriefOut)
		}
		out[o.name] = r
		dir := filepath.Join("prototype", "yang-layout", o.name)
		os.MkdirAll(dir, 0o755)
		for n, c := range o.files {
			os.WriteFile(filepath.Join(dir, n+".yang"), []byte(c+"\n"), 0o644)
		}
	}
	j, _ := json.MarshalIndent(out, "", "  ")
	os.WriteFile("prototype/yang-layout/results.json", j, 0o644)
	for _, o := range protoOptions() {
		t.Logf("==== %s  (yang=\"%s\")", o.name, o.path)
		ks := []string{}
		for k := range out[o.name] {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			t.Logf("-- %s\n%s", k, out[o.name][k])
		}
	}
}
