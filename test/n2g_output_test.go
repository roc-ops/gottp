package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// format="n2g" draws a yEd diagram (#277); the N2G features gottp doesn't
// port warn when the template compiles and fail the parse.
func TestN2GOutput(t *testing.T) {
	tpl := func(attrs string) string {
		return "<group name=\"links*\">\nlink {{ source }} {{ target }}\n</group>\n<output format=\"n2g\" path=\"links\" " + attrs + "/>"
	}
	c, err := gottp.CompileTemplate(tpl(""))
	if err != nil {
		t.Fatal(err)
	}
	if w := c.GetWarnings(); len(w) > 0 {
		t.Errorf("warnings %q", w)
	}
	res, err := c.Parse(gottp.Inputs{"Default_Input": "link a b\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(res); !strings.Contains(s, `<edge id="`) || !strings.Contains(s, `source="a" target="b"`) {
		t.Errorf("got %#v, want the GraphML", res)
	}
	for attrs, want := range map[string]string{
		`module="drawio"`:   `module "drawio" (N2G's drawio_diagram) is not supported by gottp`,
		`algo="kk"`:         "algo=kk (an igraph layout) is not supported",
		`method="from_csv"`: `method "from_csv" is not supported`,
	} {
		c, err := gottp.CompileTemplate(tpl(attrs))
		if err != nil {
			t.Fatalf("%s: %v", attrs, err)
		}
		if w := strings.Join(c.GetWarnings(), "\n"); !strings.Contains(w, want) || !strings.Contains(w, "the parse fails") {
			t.Errorf("%s: warnings %q, want %q", attrs, w, want)
		}
		if _, err := c.Parse(gottp.Inputs{"Default_Input": "link a b\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: parse error %v, want %q", attrs, err, want)
		}
	}
}
