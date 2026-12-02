package gottp_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/roc-ops/gottp"
)

// Two source maps of one input from separately compiled copies of a
// template are equal, and a source map survives a JSON round trip: the
// public MatchMapping holds no state of the compiled template.
func TestSourceMapEqualAcrossCompiles(t *testing.T) {
	const tmpl = `<group name="intf">
interface {{ name }}
 ip address {{ ip | IP }} {{ mask | IP }}
</group>
<group void="">
Interface list {{ _start_ }}
</group>`
	const input = "Interface list\ninterface Gi0/0\n ip address 192.0.2.1 255.255.255.0\n ip address 192.0.2.9 255.255.255.0\n"
	parse := func() *gottp.SourceMap {
		t.Helper()
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": input}, nil, &gottp.ParseOptions{EnableSourceMap: true})
		if err != nil {
			t.Fatal(err)
		}
		return res.SourceMap
	}
	a, b := parse(), parse()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("source maps of the same input from two compiles differ")
	}
	j, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var back gottp.SourceMap
	if err := json.Unmarshal(j, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, &back) {
		t.Fatal("source map differs after a JSON round trip")
	}
}
