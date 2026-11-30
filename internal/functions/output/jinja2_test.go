package output

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/keyorder"
)

// A panic while rendering fails the output with an error.
func TestFormatJinja2RecoversPanic(t *testing.T) {
	saved := renderJinja2
	defer func() { renderJinja2 = saved }()
	renderJinja2 = func(string, interface{}, *keyorder.Table) (interface{}, error) {
		panic("boom")
	}
	out, err := formatJinja2(nil, nil, map[string]interface{}{"_template_content": "{{ _data_ }}"})
	if err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Fatalf("want an internal error, got %v, %v", out, err)
	}
}

// The panics a review found render as Jinja2 renders them.
func TestFormatJinja2FormerPanics(t *testing.T) {
	for tpl, want := range map[string]string{
		"{{ 's'|indent(-5) }}":    "s",
		"{{ 'x'|int(base=1) }}":   "0",
		"{{ '10'|int(base=37) }}": "10",
	} {
		out, err := formatJinja2(nil, nil, map[string]interface{}{"_template_content": tpl})
		if err != nil || out != want {
			t.Errorf("%s: want %q, got %v, %v", tpl, want, out, err)
		}
	}
}
