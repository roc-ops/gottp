package gottp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const keyOrderTemplate = `<group name="intf">
interface {{ interface }}
 description {{ d | ORPHRASE }}
 ip address {{ ip }} {{ mask }}
</group>`

const keyOrderInput = "interface Gi1\n description up\n ip address 1.1.1.1 255.0.0.0\ninterface Gi2\n ip address 2.2.2.2 255.0.0.0\n"

// ParseOptions.KeyOrder gets the key order of the results' dicts, Python
// TTP's: a later line's keys before the record's (#414).
func TestKeyOrderParseOption(t *testing.T) {
	ct, err := CompileTemplate(keyOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	ko := NewKeyOrder()
	res, err := ct.Parse(Inputs{"Default_Input": keyOrderInput}, nil, &ParseOptions{KeyOrder: ko})
	if err != nil {
		t.Fatal(err)
	}
	recs := res.([]interface{})[0].(map[string]interface{})["intf"].([]interface{})
	for i, want := range [][]string{{"ip", "mask", "d", "interface"}, {"ip", "mask", "interface"}} {
		if got := ko.Keys(recs[i].(map[string]interface{})); !reflect.DeepEqual(got, want) {
			t.Errorf("record %d: keys %v, want %v", i, got, want)
		}
	}
	// Keys is the caller's to change.
	ko.Keys(recs[0].(map[string]interface{}))[0] = "x"
	if got := ko.Keys(recs[0].(map[string]interface{}))[0]; got != "ip" {
		t.Errorf("Keys shares its slice: %q", got)
	}
	// A map the parse didn't make has its keys sorted, and so does any
	// map for a nil KeyOrder.
	m := map[string]interface{}{"b": 1, "a": 2}
	if got := ko.Keys(m); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("unknown map: %v", got)
	}
	var none *KeyOrder
	if got := none.Keys(recs[0].(map[string]interface{})); !reflect.DeepEqual(got, []string{"d", "interface", "ip", "mask"}) {
		t.Errorf("nil KeyOrder: %v", got)
	}
}

// ParseResult.KeyOrder is set when the parse recorded one: for a template
// with outputs or macros, or with ParseOptions.KeyOrder; a plain template
// without the option records none, which costs nothing.
func TestKeyOrderParseResult(t *testing.T) {
	in := Inputs{"Default_Input": keyOrderInput}
	plain, err := CompileTemplate(keyOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	r, err := plain.ParseWithValidation(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.KeyOrder != nil {
		t.Error("a template without outputs or macros recorded a key order")
	}
	if r, err = plain.ParseWithValidation(in, nil, &ParseOptions{KeyOrder: NewKeyOrder()}); err != nil || r.KeyOrder == nil {
		t.Fatalf("with the option: %v, %v", r.KeyOrder, err)
	}
	withOutput, err := CompileTemplate(keyOrderTemplate + "\n<output format=\"jinja2\">\n{{ _data_ }}\n</output>")
	if err != nil {
		t.Fatal(err)
	}
	if r, err = withOutput.ParseWithValidation(in, nil, &ParseOptions{Structure: StructureDictionary}); err != nil || r.KeyOrder == nil {
		t.Fatalf("with an output: %v, %v", r.KeyOrder, err)
	}
	want := "\n[{'intf': [{'ip': '1.1.1.1', 'mask': '255.0.0.0', 'd': 'up', 'interface': 'Gi1'}, {'ip': '2.2.2.2', 'mask': '255.0.0.0', 'interface': 'Gi2'}]}]"
	if got := r.Data.(map[string]interface{})[RootTemplateName]; got != want {
		t.Errorf("jinja2: %q, want %q", got, want)
	}
}

// ParseStream records each record's key order in ParseOptions.KeyOrder
// while the callback has it, and forgets it after, so the table stays
// bounded (#414).
func TestKeyOrderParseStream(t *testing.T) {
	ct, err := CompileTemplate(keyOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	ko := NewKeyOrder()
	var got []string
	err = ct.ParseStream(Inputs{"Default_Input": strings.Repeat(keyOrderInput, 50)}, nil, &ParseOptions{KeyOrder: ko}, func(rec map[string]interface{}, _ [2]int, _ string) error {
		got = append(got, strings.Join(ko.Keys(rec), ","))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 || got[0] != "ip,mask,d,interface" || got[1] != "ip,mask,interface" {
		t.Errorf("streamed orders %v", got[:2])
	}
	if n := ko.table().Len(); n != 0 {
		t.Errorf("the table holds %d maps after the stream", n)
	}
}

// PythonParser.KeyOrder gives the results' key order.
func TestKeyOrderPythonParser(t *testing.T) {
	p := NewParser()
	if err := p.AddTemplate(keyOrderTemplate); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput(keyOrderInput, "Default_Input"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	res := p.Result()
	rec := res[0].([]interface{})[0].(map[string]interface{})["intf"].([]interface{})[0].(map[string]interface{})
	if got := p.KeyOrder().Keys(rec); !reflect.DeepEqual(got, []string{"ip", "mask", "d", "interface"}) {
		t.Errorf("keys %v", got)
	}
	d := p.ResultDictionary()
	if got := p.KeyOrder().Keys(d); !reflect.DeepEqual(got, []string{RootTemplateName}) {
		t.Errorf("dictionary keys %v", got)
	}
}

// BenchmarkParseKeyOrder parses 20,000 records without and with the key
// order recorded (ParseOptions.KeyOrder, #414): the recording's cost.
func BenchmarkParseKeyOrder(b *testing.B) {
	ct, err := CompileTemplate(`<group name="intf*">
interface {{ interface }}
 description {{ d | ORPHRASE }}
 ip address {{ ip }} {{ mask }}
 vlan {{ vid | joinmatches }}
</group>`)
	if err != nil {
		b.Fatal(err)
	}
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "interface Gi%d\n description port %d\n ip address 10.0.%d.%d 255.255.255.0\n vlan %d\n vlan %d\n", i, i, i/250, i%250, i%4000, i%4000+1)
	}
	in := Inputs{"Default_Input": sb.String()}
	for _, c := range []struct {
		name string
		opts func() *ParseOptions
	}{
		{"off", func() *ParseOptions { return nil }},
		{"on", func() *ParseOptions { return &ParseOptions{KeyOrder: NewKeyOrder()} }},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := ct.Parse(in, nil, c.opts()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// ip_info | to_str writes ip_info's dict in TTP's key order whether or not
// the parse records the results' key order: the text is a value of the
// results (#382). TTP 0.10.1 gives these strings.
func TestKeyOrderIPInfoToStr(t *testing.T) {
	ct, err := CompileTemplate("<group>\nv {{ x | to_ip | ip_info | to_str }}\n</group>\n<group name=\"i\">\ni {{ y | to_ip | ip_info | to_str }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	const (
		addr = "{'ip': '10.0.0.1', 'compressed': '10.0.0.1', 'exploded': '10.0.0.1', 'is_link_local': False, 'is_loopback': False, 'is_multicast': False, 'is_private': True, 'is_reserved': False, 'is_unspecified': False, 'max_prefixlen': 32, 'version': 4}"
		intf = "{'compressed': '10.0.0.1/24', 'exploded': '10.0.0.1/24', 'hostmask': '0.0.0.255', 'ip': '10.0.0.1', 'is_link_local': False, 'is_loopback': False, 'is_multicast': False, 'is_private': True, 'is_reserved': False, 'is_unspecified': False, 'max_prefixlen': 32, 'netmask': '255.255.255.0', 'network': '10.0.0.0/24', 'version': 4, 'with_hostmask': '10.0.0.1/0.0.0.255', 'with_netmask': '10.0.0.1/255.255.255.0', 'with_prefixlen': '10.0.0.1/24', 'broadcast_address': '10.0.0.255', 'network_address': '10.0.0.0', 'num_addresses': 256, 'hosts': 254, 'prefixlen': 24}"
	)
	for _, opts := range []*ParseOptions{nil, {KeyOrder: NewKeyOrder()}} {
		res, err := ct.Parse(Inputs{"Default_Input": "v 10.0.0.1\ni 10.0.0.1/24\n"}, nil, opts)
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprint(res)
		for _, want := range []string{"x:" + addr, "y:" + intf} {
			if !strings.Contains(got, want) {
				t.Errorf("KeyOrder %v: results %s, want them to hold %s", opts != nil, got, want)
			}
		}
	}
}

// The templates of the key order leak tests: each makes maps that leave
// its records (#414).
var keyOrderLeakTemplates = []struct{ name, template string }{
	// A group macro returns a new dict: the macro's data dict leaves.
	{"macro_new_dict", `<macro>
def m1(data):
    return {"z": 1, "a": data.get("intf")}
</macro>
<group name="g" macro="m1">
interface {{ intf }}
 description {{ d }}
</group>`},
	// A macro drops most records.
	{"dropped_records", `<macro>
def keep(data):
    return data.get("d") == "keep"
</macro>
<group name="g" macro="keep">
interface {{ intf }}
 description {{ d }}
</group>`},
	// A macro drops every record but the first and the last.
	{"nearly_all_dropped", `<macro>
def ends(data):
    return data.get("intf") in ("Gi0", "Gi19999")
</macro>
<group name="g" macro="ends">
interface {{ intf }}
 description {{ d }}
</group>`},
	// A macro adds a dict value and a second one replaces it.
	{"replaced_value", `<macro>
def add(data):
    data["sub"] = {"y": 1, "x": data.get("intf")}
    return data
def replace(data):
    data["sub"] = {"w": 2, "v": 1}
    return data
</macro>
<group name="g" macro="add, replace">
interface {{ intf }}
 description {{ d }}
</group>`},
}

// keyOrderLeakInput is n records, every tenth with description keep.
func keyOrderLeakInput(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		d := "drop"
		if i%10 == 0 {
			d = "keep"
		}
		fmt.Fprintf(&sb, "interface Gi%d\n description %s\n", i, d)
	}
	return sb.String()
}

// ParseStream drops the key order of the maps that leave its records (a
// dict a macro replaced, a dropped record, a replaced value) as it goes:
// the table and the heap stay flat however many records stream (#414).
func TestKeyOrderParseStreamBounded(t *testing.T) {
	const n = 20000
	in := Inputs{"Default_Input": keyOrderLeakInput(n)}
	for _, c := range keyOrderLeakTemplates {
		t.Run(c.name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			ko := NewKeyOrder()
			maxLen, records := 0, 0
			var heapEarly, heapLate uint64
			heap := func() uint64 {
				runtime.GC()
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				return ms.HeapAlloc
			}
			err = ct.ParseStream(in, nil, &ParseOptions{KeyOrder: ko}, func(rec map[string]interface{}, _ [2]int, _ string) error {
				records++
				if l := ko.table().Len(); l > maxLen {
					maxLen = l
				}
				if records == 100 || records == 1 && c.name == "nearly_all_dropped" {
					heapEarly = heap()
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			heapLate = heap()
			if records < 100 && c.name != "nearly_all_dropped" || records < 2 {
				t.Fatalf("%d records", records)
			}
			if maxLen > 20 {
				t.Errorf("the table held up to %d maps during the stream", maxLen)
			}
			if l := ko.table().Len(); l != 0 {
				t.Errorf("the table holds %d maps after the stream", l)
			}
			if heapLate > heapEarly && heapLate-heapEarly > 4<<20 {
				t.Errorf("the heap grew %d bytes over %d records", heapLate-heapEarly, records)
			}
		})
	}
}

// countMaps counts the maps reachable from v.
func countMaps(v interface{}, seen map[uintptr]bool) int {
	switch x := v.(type) {
	case map[string]interface{}:
		p := reflect.ValueOf(x).Pointer()
		if seen[p] {
			return 0
		}
		seen[p] = true
		n := 1
		for _, item := range x {
			n += countMaps(item, seen)
		}
		return n
	case []interface{}:
		n := 0
		for _, item := range x {
			n += countMaps(item, seen)
		}
		return n
	}
	return 0
}

// Parse and the PythonParser keep the key order of their results' maps
// only, not of the maps that left them (#414).
func TestKeyOrderParseKeepsResultsOnly(t *testing.T) {
	in := keyOrderLeakInput(500)
	for _, c := range keyOrderLeakTemplates {
		t.Run(c.name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			ko := NewKeyOrder()
			res, err := ct.Parse(Inputs{"Default_Input": in}, nil, &ParseOptions{KeyOrder: ko})
			if err != nil {
				t.Fatal(err)
			}
			if l, reach := ko.table().Len(), countMaps(res, map[uintptr]bool{}); l > reach {
				t.Errorf("Parse: the table holds %d maps, the results %d", l, reach)
			}
			p := NewParser()
			if err := p.AddTemplate(c.template); err != nil {
				t.Fatal(err)
			}
			if err := p.AddInput(in, "Default_Input"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				if err := p.Parse(); err != nil {
					t.Fatal(err)
				}
			}
			reach := countMaps(p.Result(), map[uintptr]bool{})
			total := 0
			for _, tb := range p.KeyOrder().tables {
				total += tb.Len()
			}
			if total > reach+1 {
				t.Errorf("PythonParser: the tables hold %d maps, the results %d", total, reach)
			}
		})
	}
}

// One KeyOrder may serve parses that run concurrently (go test -race).
func TestKeyOrderSharedConcurrentParses(t *testing.T) {
	ct, err := CompileTemplate(keyOrderTemplate + "\n" + keyOrderLeakTemplates[0].template)
	if err != nil {
		t.Fatal(err)
	}
	ko := NewKeyOrder()
	in := Inputs{"Default_Input": strings.Repeat(keyOrderInput, 20)}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 8; g++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				res, err := ct.Parse(in, nil, &ParseOptions{KeyOrder: ko})
				if err != nil {
					errs <- err
					return
				}
				rec := res.([]interface{})[0].(map[string]interface{})["intf"].([]interface{})[0].(map[string]interface{})
				if got := strings.Join(ko.Keys(rec), ","); got != "ip,mask,d,interface" {
					errs <- fmt.Errorf("keys %s", got)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			err := ct.ParseStream(in, nil, &ParseOptions{KeyOrder: ko}, func(rec map[string]interface{}, _ [2]int, path string) error {
				if path == "intf" && rec["d"] != nil {
					if got := strings.Join(ko.Keys(rec), ","); got != "ip,mask,d,interface" {
						return fmt.Errorf("streamed keys %s", got)
					}
				}
				return nil
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// A template saved by a gottp that didn't save its <vars> dicts' and
// <lookup> tables' key order (no KeyOrderSaved) warns when it loads: the
// results' copies of them have their keys sorted (#414). One saved now
// loads without the warning.
func TestKeyOrderOldSavedTemplateWarns(t *testing.T) {
	tpl := `<vars>
d = {"zeta": 1, "alpha": 2}
one = {"k": 1}
</vars>
<lookup name="l" load="python">
r1 = {"z": 1, "a": 2}
</lookup>
<group name="g" default="d">
interface {{ intf }}
</group>`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(ct, "json")
	if err != nil {
		t.Fatal(err)
	}
	warned := func(ct *CompiledTemplate) string {
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, "#414") {
				return w
			}
		}
		return ""
	}
	now, err := LoadCompiledTemplate(data, "json")
	if err != nil {
		t.Fatal(err)
	}
	if w := warned(now); w != "" {
		t.Errorf("a template saved now warns: %s", w)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["KeyOrderSaved"] != true {
		t.Fatalf("saved template has no KeyOrderSaved")
	}
	// As an older gottp saved it: no marker, and no order for variables
	// and lookups no function read it of.
	delete(doc, "KeyOrderSaved")
	delete(doc, "VarsKeyOrderShared")
	for _, l := range doc["Lookups"].([]interface{}) {
		delete(l.(map[string]interface{}), "KeyOrderShared")
		delete(l.(map[string]interface{}), "TopKeyOrder")
	}
	oldData, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	old, err := LoadCompiledTemplate(oldData, "json")
	if err != nil {
		t.Fatal(err)
	}
	w := warned(old)
	if !strings.Contains(w, "<vars> d;") || !strings.Contains(w, `<lookup name="l">`) || !strings.Contains(w, "recompile") || strings.Contains(w, "one") {
		t.Errorf("warning = %q", w)
	}
}

// BenchmarkParseStreamKeyOrder streams 20,000 records of a template with
// a group macro that returns a new dict, which records the key order and
// drops it as it goes (#414).
func BenchmarkParseStreamKeyOrder(b *testing.B) {
	ct, err := CompileTemplate(keyOrderLeakTemplates[0].template)
	if err != nil {
		b.Fatal(err)
	}
	in := Inputs{"Default_Input": keyOrderLeakInput(20000)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := ct.ParseStream(in, nil, nil, func(map[string]interface{}, [2]int, string) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}

// Reading a PythonParser's results from several goroutines records the
// dictionary's order under a lock: no race (go test -race).
func TestKeyOrderPythonParserConcurrentReads(t *testing.T) {
	p := NewParser()
	if err := p.AddTemplate(keyOrderTemplate); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput(keyOrderInput, "Default_Input"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				d := p.ResultDictionary()
				_ = p.KeyOrder().Keys(d)
				rec := d[RootTemplateName].([]interface{})[0].(map[string]interface{})["intf"].([]interface{})[0].(map[string]interface{})
				if got := strings.Join(p.KeyOrder().Keys(rec), ","); got != "ip,mask,d,interface" {
					t.Errorf("keys %s", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// CompiledTemplate.Parse records no key order for a template without
// outputs and macros, unless its results depend on it: a match function
// that writes a lookup's dict as text (to_str, sformat), a group's sformat
// of a dict value, expand walking the record's keys. Such a template gives
// the PythonParser's results, TTP's, through both APIs (#414).
func TestKeyOrderAPIsAgree(t *testing.T) {
	const table = `<lookup name="tbl" load="json">
{"r1": {"zeta": 1, "alpha": 2, "mid": {"q": 1, "b": 2}}}
</lookup>
`
	const dict = `{'zeta': 1, 'alpha': 2, 'mid': {'q': 1, 'b': 2}}`
	for _, tc := range []struct {
		name, template, input string
		want                  []string // texts TTP's results hold
	}{
		{"match_to_str", table + `<group name="h">
y {{ y | lookup("tbl", add_field="f") }} {{ z | lookup("tbl") | to_str }}
</group>`, "y r1 r1\n", []string{"z:" + dict}},
		{"match_sformat", table + `<group name="h">
y {{ w | lookup("tbl") | sformat("X {0} X {0[mid]!r}") }}
</group>`, "y r1\n", []string{"w:X " + dict + " X {'q': 1, 'b': 2}"}},
		{"group_sformat", table + `<group name="h" sformat="'F={f} M={f[mid]!r}', 's'">
y {{ y | lookup("tbl", add_field="f") }}
</group>`, "y r1\n", []string{"s:F=" + dict + " M={'q': 1, 'b': 2}"}},
		{"group_functions_sformat", table + `<group name="h" functions="sformat('F={f}', 's')">
y {{ y | lookup("tbl", add_field="f") }}
</group>`, "y r1\n", []string{"s:F=" + dict}},
		{"expand", `<group name="h" expand="">
x {{ a.b }} {{ a }}
</group>`, "x 1 2\n", []string{"map[h:map[a:2]]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := CompileTemplate(tc.template)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(Inputs{"Default_Input": tc.input}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			p := NewParser()
			if err := p.AddTemplate(tc.template); err != nil {
				t.Fatal(err)
			}
			if err := p.AddInput(tc.input, "Default_Input"); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			got, gotPy := fmt.Sprint(res), fmt.Sprint(p.Result()[0])
			if got != gotPy {
				t.Errorf("CompiledTemplate.Parse gives %s, the PythonParser %s", got, gotPy)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("results %s, want them to hold %s", got, want)
				}
			}
		})
	}
}
