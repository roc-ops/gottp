package compiled

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/call"
)

// items2dict and sformat bind their arguments by name, as Python does
// (#258); a positional string that contains "=" stays positional.
func TestBindCallArgs(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string
	}{
		{`items2dict("k", "v")`, []string{"k", "v"}},
		{`items2dict(key_name="k", value_name="v")`, []string{"k", "v"}},
		{`items2dict(value_name="v", key_name="k")`, []string{"k", "v"}},
		{`items2dict("k", value_name="v")`, []string{"k", "v"}},
		{`items2dict("key_name=k", "v")`, []string{"key_name=k", "v"}},
		{`items2dict("k")`, []string{"k"}},
		{`items2dict(value_name="v")`, nil},
		{`sformat(add_field="f", string="{a}")`, []string{"{a}", "f"}},
	} {
		c, err := call.Parse(tt.src)
		if err != nil {
			t.Fatalf("%s: %v", tt.src, err)
		}
		if got := groupArgs(c); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("groupArgs(%s) = %q, want %q", tt.src, got, tt.want)
		}
	}
}
