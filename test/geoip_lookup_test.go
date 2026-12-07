package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// geoip_lookup isn't ported (#698): the compile warns, naming the function
// and #698, and a parse that runs it fails with an error naming both,
// never a result with placeholder fields (#427).
func TestGeoipLookupFailsLoudly(t *testing.T) {
	for _, tmpl := range []string{
		"<group name=\"g\">\nip {{ ip | geoip_lookup(\"country\") }}\n</group>",
		"<group name=\"g\">\nip {{ ip | geoip_lookup(\"city\", \"geo\") }}\n</group>",
		"<group name=\"g\">\nip {{ ip | geoip_lookup(db_name=\"country\", add_field=\"geo\") }}\n</group>",
	} {
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatalf("%q: %v", tmpl, err)
		}
		warned := false
		for _, w := range ct.GetWarnings() {
			warned = warned || strings.Contains(w, `"geoip_lookup"`) && strings.Contains(w, "#698") && strings.Contains(w, "the parse fails")
		}
		if !warned {
			t.Errorf("%q: warnings %q", tmpl, ct.GetWarnings())
		}
		for _, data := range []string{"ip 192.0.2.1\n", "ip not-an-address\n"} {
			res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "geoip_lookup") || !strings.Contains(err.Error(), "#698") {
				t.Errorf("%q on %q: result %v, error %v", tmpl, data, res, err)
			}
		}
	}
	// A call TTP's geoip_lookup(data, db_name, add_field) can't bind fails
	// with TTP's TypeError, as before.
	for _, tmpl := range []string{
		"<group name=\"g\">\nip {{ ip | geoip_lookup }}\n</group>",
		"<group name=\"g\">\nip {{ ip | geoip_lookup(\"country\", database=\"/no/such.mmdb\") }}\n</group>",
	} {
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatalf("%q: %v", tmpl, err)
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "ip 192.0.2.1\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "TypeError: geoip_lookup()") {
			t.Errorf("%q: result %v, error %v", tmpl, res, err)
		}
	}
}

// A template whose geoip_lookup never runs (the line doesn't match) still
// parses.
func TestGeoipLookupNotRun(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"g\">\nip {{ ip | geoip_lookup(\"country\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "nothing here\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); got != "[{}]" {
		t.Errorf("got %s", got)
	}
}

// A custom match function named geoip_lookup replaces the built-in: no
// warning, and the parse runs it.
func TestGeoipLookupCustomFunction(t *testing.T) {
	fns := &gottp.Functions{Match: map[string]gottp.MatchFunc{
		"geoip_lookup": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) {
			return "geo:" + v.(string), nil
		},
	}}
	ct, err := gottp.CompileTemplateWithOptions("<group name=\"g\">\nip {{ ip | geoip_lookup(\"country\") }}\n</group>", &gottp.CompileOptions{Functions: fns})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "geoip_lookup") {
			t.Errorf("warning %q", w)
		}
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "ip 192.0.2.1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); got != `[{"g":{"ip":"geo:192.0.2.1"}}]` {
		t.Errorf("got %s", got)
	}
}
