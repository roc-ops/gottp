package gottp

import (
	"fmt"
	"reflect"
	"strings"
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
