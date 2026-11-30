package yang

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/keyorder"
)

// The raw data's member order (#414): yangson's XPath child axis gives an
// object's members in the order the raw dict has them, and to_xml writes
// them in it, raising at the first anydata value it can't encode. Where
// the order is known (a dict the parse recorded, CookOrdered's known),
// gottp decides those as yangson does; where it isn't, it can't decide.

const koModule = `module t-ko {
  yang-version 1.1;
  namespace "urn:t:t-ko";
  prefix ko;
  container top {
    leaf b { type string; }
    leaf a { type string; }
    leaf w {
      type empty;
      when "string(../*) = 'B'";
    }
  }
  container ad {
    anydata y;
    anydata z;
  }
}
`

const koLibrary = `{"ietf-yang-library:modules-state": {"module-set-id": "t", "module": [{"name": "t-ko", "revision": "", "namespace": "urn:t:t-ko", "conformance-type": "implement"}]}}`

var koCases = []struct {
	name, data string
	xml        bool
	want       string // gottp's verdict with the order known
}{
	{"first child b", `{"t-ko:top": {"b": "B", "a": "A", "w": [null]}}`, false, "valid"},
	{"first child a", `{"t-ko:top": {"a": "A", "b": "B", "w": [null]}}`, false,
		"yangson.exceptions.SchemaError: {/t-ko:top} member-not-allowed: w"},
	{"anydata array first", `{"t-ko:ad": {"z": [1], "y": {"q": 1}}}`, true, "NotImplementedError"},
	{"anydata object first", `{"t-ko:ad": {"y": {"q": 1}, "z": [1]}}`, true,
		"AttributeError: 'AnydataNode' object has no attribute 'get_data_child'"},
}

// koJSON decodes JSON as Python's json.loads does (koCases have no
// floats), recording each object's key order in tb.
func koJSON(t *testing.T, text string, tb *keyorder.Table) interface{} {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var read func() interface{}
	read = func() interface{} {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		switch x := tok.(type) {
		case json.Delim:
			if x == '[' {
				l := []interface{}{}
				for dec.More() {
					l = append(l, read())
				}
				dec.Token()
				return l
			}
			m := map[string]interface{}{}
			var keys []string
			for dec.More() {
				k, _ := dec.Token()
				keys = append(keys, k.(string))
				m[k.(string)] = read()
			}
			dec.Token()
			tb.Set(m, keys)
			return m
		case json.Number:
			n, err := x.Int64()
			if err != nil {
				t.Fatal(err)
			}
			return int(n)
		}
		return tok
	}
	return read()
}

func koModel(t *testing.T) *YangsonModel {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-ko.yang"), []byte(koModule), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadYangsonModel(osFS{}, koLibrary, dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// koRun is validate_yangson on data, with each dict's order known when
// ordered is set.
func koRun(t *testing.T, m *YangsonModel, data string, xml, ordered bool) string {
	t.Helper()
	tb := keyorder.New()
	raw := koJSON(t, data, tb)
	var inst *YangsonInstance
	var err error
	if ordered {
		inst, err = m.CookOrdered(raw, tb.Func(), tb.Knows)
	} else {
		inst, err = m.Cook(raw)
	}
	if err == nil {
		err = inst.Validate(ScopeAll, ctAll)
	}
	if err == nil && xml {
		_, err = inst.XML()
	}
	if err != nil {
		return err.Error()
	}
	return "valid"
}

func TestYangsonKeyOrder(t *testing.T) {
	m := koModel(t)
	for _, c := range koCases {
		if got := koRun(t, m, c.data, c.xml, true); got != c.want {
			t.Errorf("%s, order known: got %s, want %s", c.name, got, c.want)
		}
		if got := koRun(t, m, c.data, c.xml, false); !strings.Contains(got, "gottp can't decide") {
			t.Errorf("%s, order unknown: got %s, want gottp can't decide", c.name, got)
		}
	}
}

// TestYangsonKeyOrderOracle checks koCases' verdicts against yangson's
// on the data as written. It needs GOTTP_YANGSON_PYTHON.
func TestYangsonKeyOrderOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-ko.yang"), []byte(koModule), 0o644); err != nil {
		t.Fatal(err)
	}
	var list []map[string]interface{}
	for _, c := range koCases {
		list = append(list, map[string]interface{}{"data": json.RawMessage(c.data), "scope": "all", "ctype": "all", "xml": c.xml})
	}
	in, _ := json.Marshal(map[string]interface{}{"dir": dir, "library": koLibrary, "cases": list})
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_instance_oracle.py"))
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("oracle: %v\n%s", err, ee.Stderr)
		}
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(koCases) {
		t.Fatalf("yangson gave %d results for %d cases:\n%s", len(lines), len(koCases), out)
	}
	for i, c := range koCases {
		var r struct {
			Valid bool
			Error string
		}
		if err := json.Unmarshal([]byte(lines[i]), &r); err != nil {
			t.Fatalf("%s: %v: %s", c.name, err, lines[i])
		}
		want := r.Error
		if r.Valid {
			want = "valid"
		}
		if want != c.want {
			t.Errorf("%s:\n yangson %s\n case    %s", c.name, want, c.want)
		}
	}
}
