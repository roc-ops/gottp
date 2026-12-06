package jsonschema

import "testing"

func TestCompileRejectsUnsupportedKeywords(t *testing.T) {
	if _, err := Compile([]byte(`{"type":"object","oneOf":[]}`)); err == nil {
		t.Fatal("oneOf accepted; the validator would ignore it")
	}
	if _, err := Compile([]byte(`{"$ref":"#/$defs/missing"}`)); err == nil {
		t.Fatal("dangling $ref accepted")
	}
}

func TestValidate(t *testing.T) {
	s, err := Compile([]byte(`{
	  "type": "object", "additionalProperties": false, "required": ["n"],
	  "properties": {
	    "n": {"type": "integer", "minimum": 1},
	    "s": {"type": "string", "pattern": "^a"},
	    "e": {"enum": ["x", "y"]},
	    "m": {"type": "object", "additionalProperties": {"$ref": "#/$defs/str"}},
	    "b": {"type": "boolean"}
	  },
	  "if": {"properties": {"b": {"const": true}}, "required": ["b"]},
	  "then": {"required": ["s"]},
	  "$defs": {"str": {"type": "string"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	ok := []string{"n: 1", "n: 2\ns: abc\ne: y\nm: {k: v}", "n: 1\nb: true\ns: a", "n: 1\nb: false"}
	bad := []string{"s: a", "n: 0", "n: 1.5", "n: '1'", "n: 1\ns: b", "n: 1\ne: z", "n: 1\nm: {k: 1}", "n: 1\nx: 1", "n: 1\nb: true", "[1]"}
	for _, doc := range ok {
		v, err := FromYAML([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(v); err != nil {
			t.Errorf("%q rejected: %v", doc, err)
		}
	}
	for _, doc := range bad {
		v, _ := FromYAML([]byte(doc))
		if err := s.Validate(v); err == nil {
			t.Errorf("%q accepted", doc)
		}
	}
}

func TestFromYAMLKeepsTimestampsAsStrings(t *testing.T) {
	v, err := FromYAML([]byte("t: 2026-12-01T10:00:00Z\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.(map[string]any)["t"].(string); !ok || s != "2026-12-01T10:00:00Z" {
		t.Fatalf("got %#v", v)
	}
}

func TestValidateCounts(t *testing.T) {
	s, err := Compile([]byte(`{
	  "type": "object",
	  "properties": {
	    "m": {"type": "object", "minProperties": 2},
	    "l": {"type": "array", "minItems": 1, "uniqueItems": true}
	  }
	}`))
	if err != nil {
		t.Fatal(err)
	}
	ok := []string{"m: {a: 1, b: 2}", "l: [x]", "l: [x, y]"}
	bad := []string{"m: {a: 1}", "m: {}", "l: []", "l: [x, x]"}
	for _, doc := range ok {
		v, _ := FromYAML([]byte(doc))
		if err := s.Validate(v); err != nil {
			t.Errorf("%q rejected: %v", doc, err)
		}
	}
	for _, doc := range bad {
		v, _ := FromYAML([]byte(doc))
		if err := s.Validate(v); err == nil {
			t.Errorf("%q accepted", doc)
		}
	}
}
