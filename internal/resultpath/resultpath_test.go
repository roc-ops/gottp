package resultpath

import (
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	for path, want := range map[string][]Segment{
		"":                         nil,
		"interfaces[0]":            {{Key: "interfaces", Indices: []int{0}}},
		`by_ip.10\.0\.3\.77`:       {{Key: "by_ip"}, {Key: "10.0.3.77"}},
		`ports.Gi\[1]`:             {{Key: "ports"}, {Key: "Gi[1]"}},
		"ports.Gi[1]":              {{Key: "ports"}, {Key: "Gi", Indices: []int{1}}},
		"a[0][1].b":                {{Key: "a", Indices: []int{0, 1}}, {Key: "b"}},
		`x.a\\b`:                   {{Key: "x"}, {Key: `a\b`}},
		`hosts.core\.example\.net`: {{Key: "hosts"}, {Key: "core.example.net"}},
		`k\*.v*`:                   {{Key: "k*"}, {Key: "v"}},
		`macs.0200\.5e10\.2030[2]`: {{Key: "macs"}, {Key: "0200.5e10.2030", Indices: []int{2}}},
	} {
		if got := Split(path); !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %+v, want %+v", path, got, want)
		}
	}
}
