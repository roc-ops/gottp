package jinja2

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
)

func pyTypes(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			f, _ := x.Float64()
			return f
		}
		b, _ := new(big.Int).SetString(s, 10)
		return bigOrInt(b)
	case []interface{}:
		for i := range x {
			x[i] = pyTypes(x[i])
		}
	case map[string]interface{}:
		for k := range x {
			x[k] = pyTypes(x[k])
		}
	}
	return v
}

type corpus struct {
	Contexts map[string]map[string]interface{} `json:"contexts"`
	Tuples   []string                          `json:"tuples"`
	Cases    []struct {
		Template    string `json:"template"`
		Ctx         string `json:"ctx"`
		Expected    *string
		Error       string `json:"error"`
		Message     string `json:"message"`
		Unsupported bool   `json:"unsupported"`
	} `json:"cases"`
}

// TestAgainstJinja2 renders the templates of testdata/cases.json
// (gen_cases.py) and compares each with Jinja2 3.1.6's result: the same
// text, or an error where Jinja2 raises one. A case marked unsupported
// renders in Jinja2 but is outside gottp's subset: gottp must fail it.
func TestAgainstJinja2(t *testing.T) {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var c corpus
	if err := dec.Decode(&c); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range c.Contexts {
		for k, v := range ctx {
			ctx[k] = pyTypes(v)
		}
		for _, k := range c.Tuples {
			if l, ok := ctx[k].([]interface{}); ok {
				ctx[k] = tuple(l)
			}
		}
	}
	fails := 0
	for i, tc := range c.Cases {
		got, err := render(tc.Template, c.Contexts[tc.Ctx])
		var je *Error
		isUnsupported := errors.As(err, &je) && je.Kind == "unsupported"
		switch {
		case tc.Unsupported:
			// Jinja2 renders it (or raises); gottp must fail it.
			if err == nil {
				t.Errorf("case %d %q: unsupported, want a gottp error; got %q, %v", i, tc.Template, got, err)
				fails++
			}
		case tc.Error != "":
			if err == nil {
				t.Errorf("case %d %q: Jinja2 raises %s (%s); gottp rendered %q", i, tc.Template, tc.Error, tc.Message, got)
				fails++
			} else if isUnsupported || je == nil || je.Kind != tc.Error {
				t.Errorf("case %d %q: Jinja2 raises %s (%s); gottp: %v", i, tc.Template, tc.Error, tc.Message, err)
				fails++
			}
		case err != nil:
			t.Errorf("case %d %q: want %q, got error %v", i, tc.Template, *tc.Expected, err)
			fails++
		case got != *tc.Expected:
			t.Errorf("case %d %q:\nwant %q\n got %q", i, tc.Template, *tc.Expected, got)
			fails++
		}
	}
	if fails > 0 {
		t.Errorf("%d of %d cases differ", fails, len(c.Cases))
	}
}

// TestMatrixAgainstJinja2 renders testdata/matrix.json (gen_cases.py):
// every filter and test of the subset, with a few argument sets, on each of
// a list of values, and the operators on each pair of a list of operands.
// Where Jinja2 raises, gottp must fail; where it renders, gottp must render
// the same text or fail as unsupported (printing a generator or a dict
// view, a set operation on a dict view).
func TestMatrixAgainstJinja2(t *testing.T) {
	ctx := loadContext(t)
	data, err := os.ReadFile("testdata/matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][3]*string
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	fails, unsupported := 0, 0
	for _, row := range rows {
		tpl, want, jerr := *row[0], row[1], *row[2]
		got, err := render(tpl, ctx)
		var je *Error
		switch {
		case jerr != "" && err == nil:
			t.Errorf("%q: Jinja2 raises %s; gottp rendered %q", tpl, jerr, got)
			fails++
		case jerr != "":
		case errors.As(err, &je) && je.Kind == "unsupported":
			unsupported++
		case err != nil:
			t.Errorf("%q: want %q, got error %v", tpl, *want, err)
			fails++
		case got != *want:
			t.Errorf("%q:\nwant %q\n got %q", tpl, *want, got)
			fails++
		}
	}
	t.Logf("matrix: %d cases, %d unsupported in gottp", len(rows), unsupported)
	if fails > 0 {
		t.Errorf("%d of %d matrix cases differ", fails, len(rows))
	}
}

// loadContext reads the context of testdata/cases.json.
func loadContext(t *testing.T) map[string]interface{} {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var c corpus
	if err := dec.Decode(&c); err != nil {
		t.Fatal(err)
	}
	ctx := c.Contexts["main"]
	for k, v := range ctx {
		ctx[k] = pyTypes(v)
	}
	for _, k := range c.Tuples {
		if l, ok := ctx[k].([]interface{}); ok {
			ctx[k] = tuple(l)
		}
	}
	return ctx
}

func render(src string, ctx map[string]interface{}) (string, error) {
	tpl, err := Compile(src)
	if err != nil {
		return "", err
	}
	return tpl.Render(ctx)
}
