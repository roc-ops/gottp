package streaming_test

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp"
)

// A default() variable without a regex of its own is a deliberate gottp
// extension (#64): it uses .*? where Python TTP uses WORD (\S+), so a
// trailing {{ col | default("") }} makes the last column optional and may
// hold text with spaces. It doesn't capture the space before it, and a line
// made only of default() variables doesn't match blank lines (#162). Parse
// and ParseStream agree.
func TestDefaultExtension_ParseAndStream(t *testing.T) {
	cases := []struct {
		name, template, input string
		want                  []map[string]interface{}
	}{
		{
			"optional last column",
			`<group name="g*">
{{ port }} {{ state }} {{ descr | default("") }}
</group>`,
			"Gi1 up uplink\nGi2 down\nGi3 up core link\nGi4 up   \n",
			[]map[string]interface{}{
				{"port": "Gi1", "state": "up", "descr": "uplink"},
				{"port": "Gi2", "state": "down", "descr": ""},
				{"port": "Gi3", "state": "up", "descr": "core link"},
				{"port": "Gi4", "state": "up", "descr": ""},
			},
		},
		{
			"default-only line skips blank lines",
			`<group name="g*">
interface {{ name }}
{{ rest | default("none") }}
</group>`,
			"interface A\n\n   \ninterface B\n",
			[]map[string]interface{}{
				{"name": "A", "rest": "none"},
				{"name": "B", "rest": "none"},
			},
		},
		{
			// Trailing default() columns fill from the right when fewer
			// values are there, so a blank column before the last stays
			// blank (TTP drops these lines; with all columns there it
			// splits them as gottp does, #166).
			"two trailing default columns, one value present",
			`<group name="q*">
{{ sfid }} {{ dir }} {{ rate }} {{ scn | default("") }} {{ asfid | default("") }}
</group>`,
			"49155    US  0                                              0\n" +
				"49156    DS  0     gold    7\n" +
				"49157    DS  0\n" +
				"49158\tUS\t0\t\t5   \n",
			[]map[string]interface{}{
				{"sfid": "49155", "dir": "US", "rate": "0", "scn": "", "asfid": "0"},
				{"sfid": "49156", "dir": "DS", "rate": "0", "scn": "gold", "asfid": "7"},
				{"sfid": "49157", "dir": "DS", "rate": "0", "scn": "", "asfid": ""},
				{"sfid": "49158", "dir": "US", "rate": "0", "scn": "", "asfid": "5"},
			},
		},
		{
			"two trailing default columns with defaults",
			`<group name="g*">
r {{ n }} {{ a | default("x") }} {{ b | default("y") }}
</group>`,
			"r 1 0\nr 2 gold 0\nr 3\nr 4 gold\t0  \nr 5 0   \n",
			[]map[string]interface{}{
				{"n": "1", "a": "x", "b": "0"},
				{"n": "2", "a": "gold", "b": "0"},
				{"n": "3", "a": "x", "b": "y"},
				{"n": "4", "a": "gold", "b": "0"},
				{"n": "5", "a": "x", "b": "0"},
			},
		},
		{
			"three trailing default columns",
			`<group name="g*">
q {{ n }} {{ a | default("x") }} {{ b | default("y") }} {{ c | default("z") }}
</group>`,
			"q 1 7\nq 2 7 8\nq 3 7 8 9\nq 4\n",
			[]map[string]interface{}{
				{"n": "1", "a": "x", "b": "y", "c": "7"},
				{"n": "2", "a": "x", "b": "7", "c": "8"},
				{"n": "3", "a": "7", "b": "8", "c": "9"},
				{"n": "4", "a": "x", "b": "y", "c": "z"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := gottp.CompileTemplate(tc.template)
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			if ok, reasons := gottp.WhyNotStreamable(c); !ok {
				t.Fatalf("WhyNotStreamable: %v", reasons)
			}
			want, got := parseAndStream(t, c, map[string]string{"Default_Input": tc.input}, nil, nil)
			if !reflect.DeepEqual(want, tc.want) {
				t.Fatalf("Parse = %v, want %v", want, tc.want)
			}
			assertSameRecords(t, want, got)
		})
	}
}
