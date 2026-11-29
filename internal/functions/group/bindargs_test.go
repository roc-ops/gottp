package group

import (
	"reflect"
	"testing"
)

// Keyword arguments reach group functions as "name=value" (#258).
func TestBindArgs(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want []string
		ok   bool
	}{
		{[]string{"k", "v"}, []string{"k", "v"}, true},
		{[]string{"key_name=k", "value_name=v"}, []string{"k", "v"}, true},
		{[]string{"value_name=v", "key_name=k"}, []string{"k", "v"}, true},
		{[]string{"k", "value_name=v"}, []string{"k", "v"}, true},
		{[]string{"value_name=v", "k"}, []string{"k", "v"}, true},
		{[]string{"a=b", "v"}, []string{"a=b", "v"}, true},
		{[]string{"k"}, []string{"k", ""}, false},
		{[]string{"value_name=v"}, []string{"", "v"}, false},
	} {
		got, ok := BindArgs(tt.args, "key_name", "value_name")
		if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("BindArgs(%q) = %q, %v; want %q, %v", tt.args, got, ok, tt.want, tt.ok)
		}
	}
}
