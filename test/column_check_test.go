package test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #836: the gottp-only match variable function column("HDR") (ADR 0007).
// A captured value must sit under header cell HDR of the nearest header
// line above it, within the scope its group reads, or the template line
// doesn't match that input line.

// colParse parses data with tmpl with the source map off and on, and
// streamed when the template streams, checks the three agree and returns
// the result as JSON.
func colParse(t *testing.T, tmpl, data string) string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "column") {
			t.Errorf("compile warning about column: %s", w)
		}
	}
	in := gottp.Inputs{"Default_Input": data}
	off, err := ct.Parse(in, nil, nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	b, _ := json.Marshal(off)
	res, err := ct.ParseWithValidation(in, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatalf("parse with the source map: %v", err)
	}
	if on, _ := json.Marshal(res.Data); string(on) != string(b) {
		t.Errorf("source map on and off differ:\n off %s\n on  %s", b, on)
	}
	var streamed []string
	err = ct.ParseStream(in, nil, nil, func(rec map[string]interface{}, _ [2]int, path string) error {
		r, _ := json.Marshal(rec)
		streamed = append(streamed, path+" "+string(r))
		return nil
	})
	var notStreamable *gottp.TemplateNotStreamableError
	switch {
	case errors.As(err, &notStreamable):
	case err != nil:
		t.Fatalf("stream: %v", err)
	default:
		if want := streamOf(off); strings.Join(streamed, "\n") != want {
			t.Errorf("stream differs from Parse:\n stream %s\n parse  %s", strings.Join(streamed, "\n"), want)
		}
	}
	return string(b)
}

// streamOf is a flat group's records of a Parse result as ParseStream
// gives them.
func streamOf(res interface{}) string {
	var out []string
	for _, in := range res.([]interface{}) {
		for k, v := range in.(map[string]interface{}) {
			recs, ok := v.([]interface{})
			if !ok {
				recs = []interface{}{v}
			}
			for _, r := range recs {
				b, _ := json.Marshal(r)
				out = append(out, k+" "+string(b))
			}
		}
	}
	return strings.Join(out, "\n")
}

func colCheck(t *testing.T, tmpl, data, want string) {
	t.Helper()
	if got := colParse(t, tmpl, data); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

const colIfs = `<group name="ifs">
{{ name | column("NAME") }} {{ state | column("STATE") }} {{ mtu | column("MTU") }}
</group>`

func TestColumnAligned836(t *testing.T) {
	t.Run("left-aligned", func(t *testing.T) {
		colCheck(t, colIfs, "NAME  STATE  MTU\neth0  up     1500\neth1  down   9000\n",
			`[{"ifs":[{"mtu":"1500","name":"eth0","state":"up"},{"mtu":"9000","name":"eth1","state":"down"}]}]`)
	})
	t.Run("right-aligned", func(t *testing.T) {
		const tmpl = `<group name="ifs">
{{ name | column("NAME") }} {{ rx | column("RX-PKTS") }} {{ tx | column("TX-PKTS") }}
</group>`
		colCheck(t, tmpl, "NAME    RX-PKTS   TX-PKTS\neth0         12         7\neth1    1234567     98765\n",
			`[{"ifs":[{"name":"eth0","rx":"12","tx":"7"},{"name":"eth1","rx":"1234567","tx":"98765"}]}]`)
	})
	t.Run("over-wide values", func(t *testing.T) {
		// A value wider than its header passes while it touches no other
		// header cell. One that runs under the next header's text
		// (abcdef under DESCR) fails, so its row is unmatched (ADR 0007,
		// amended 2026-12-12; before, it passed as covering ID most).
		const tmpl = `<group name="ifs">
{{ id | column("ID") }} {{ descr | column("DESCR") }} {{ mtu | column("MTU") }}
</group>`
		colCheck(t, tmpl, "ID   DESCR           MTU\nabcd   uplink-to-core  1500\n7    x               9216\nabcdef y               100\n",
			`[{"ifs":[{"descr":"uplink-to-core","id":"abcd","mtu":"1500"},{"descr":"x","id":"7","mtu":"9216"}]}]`)
	})
	t.Run("header text with a space", func(t *testing.T) {
		const tmpl = `<group name="arp">
{{ ip | column("Address") }} {{ age | column("Age (sec)") }} {{ mac | column("MAC") }}
</group>`
		colCheck(t, tmpl, "Address       Age (sec)  MAC\n192.0.2.1     12         0000.5e00.5301\n",
			`[{"arp":{"age":"12","ip":"192.0.2.1","mac":"0000.5e00.5301"}}]`)
	})
}

// The #815 shape: a sparse table whose rows fill different columns. Each
// template line names its columns, so a value under the wrong column's
// header fails its line and the sibling line that names that column reads
// it.
func TestColumnSparse836(t *testing.T) {
	const tmpl = `<group name="ifs">
{{ name | _start_ | column("NAME") }} {{ rx | column("RX-PKTS") }} {{ tx | column("TX-PKTS") }} {{ state | column("STATE") }}
{{ name | _start_ | column("NAME") }} {{ mtu | column("MTU") }} {{ state | column("STATE") }}
{{ name | _start_ | column("NAME") }} {{ rx | column("RX-PKTS") }} {{ state | column("STATE") }}
{{ name | _start_ | column("NAME") }} {{ tx | column("TX-PKTS") }} {{ state | column("STATE") }}
</group>`
	data := "NAME  RX-PKTS  MTU   TX-PKTS  STATE\n" +
		"eth0  100            200      up\n" +
		"eth1           1500           down\n" +
		"eth2  300                     up\n" +
		"eth3                 400      down\n"
	colCheck(t, tmpl, data, `[{"ifs":[`+
		`{"name":"eth0","rx":"100","state":"up","tx":"200"},`+
		`{"mtu":"1500","name":"eth1","state":"down"},`+
		`{"name":"eth2","rx":"300","state":"up"},`+
		`{"name":"eth3","state":"down","tx":"400"}]}]`)

	t.Run("a shifted value with no line for its column is left out", func(t *testing.T) {
		const one = `<group name="ifs">
{{ name | column("NAME") }} {{ mtu | column("MTU") }} {{ state | column("STATE") }}
</group>`
		colCheck(t, one, data, `[{"ifs":{"mtu":"1500","name":"eth1","state":"down"}}]`)
	})
}

func TestColumnHeaders836(t *testing.T) {
	t.Run("repeated header after a page break", func(t *testing.T) {
		// The second page's columns are wider: its rows fail against the
		// first page's header.
		data := "NAME  STATE  MTU\neth0  up     1500\n--More--\n\nNAME            STATE  MTU\neth1            down   9000\n"
		colCheck(t, colIfs, data,
			`[{"ifs":[{"mtu":"1500","name":"eth0","state":"up"},{"mtu":"9000","name":"eth1","state":"down"}]}]`)
	})
	t.Run("two tables with different headers", func(t *testing.T) {
		// The second table swaps STATE and MTU: its rows are read
		// against its own header, so neither value lands in the other
		// column.
		const tmpl = `<group name="ifs">
{{ name | _start_ | column("NAME") }} {{ mtu | column("MTU") }} {{ state | column("STATE") }}
{{ name | _start_ | column("NAME") }} {{ state | column("STATE") }} {{ mtu | column("MTU") }}
</group>`
		data := "NAME  STATE  MTU\neth0  up     1500\n\nNAME    MTU     STATE\neth1    9000    down\n"
		colCheck(t, tmpl, data,
			`[{"ifs":[{"mtu":"1500","name":"eth0","state":"up"},{"mtu":"9000","name":"eth1","state":"down"}]}]`)
	})
	t.Run("no header line", func(t *testing.T) {
		colCheck(t, colIfs, "eth0  up     1500\n", `[{}]`)
	})
	t.Run("renamed header", func(t *testing.T) {
		colCheck(t, colIfs, "NAME  STATUS  MTU\neth0  up      1500\n", `[{}]`)
	})
	t.Run("ambiguous header", func(t *testing.T) {
		colCheck(t, colIfs, "NAME  STATE  MTU  NAME\neth0  up     1500\n", `[{}]`)
	})
	t.Run("header text is case-sensitive and whole words", func(t *testing.T) {
		colCheck(t, colIfs, "Name  State  Mtu\neth0  up     1500\n", `[{}]`)
		colCheck(t, colIfs, "NAMES  STATE  MTU\neth0   up     1500\n", `[{}]`)
	})
	t.Run("the nearest header above, not below", func(t *testing.T) {
		colCheck(t, colIfs, "eth0  up     1500\nNAME  STATE  MTU\n", `[{}]`)
	})
}

func TestColumnPositions836(t *testing.T) {
	t.Run("tabs expand to 8-column stops", func(t *testing.T) {
		// STATE starts at column 8 in both lines.
		colCheck(t, colIfs, "NAME\tSTATE\tMTU\neth0    up\t1500\n",
			`[{"ifs":{"mtu":"1500","name":"eth0","state":"up"}}]`)
	})
	t.Run("characters, not bytes", func(t *testing.T) {
		// "ééé" is 3 characters and 6 bytes: x sits under A by
		// characters and under B by bytes.
		const tmpl = `<group name="t">
{{ name | _start_ | column("NAME") }} {{ b | column("B") }}
{{ name | _start_ | column("NAME") }} {{ a | column("A") }}
</group>`
		colCheck(t, tmpl, "NAME   A  B\nééé    x\n", `[{"t":{"a":"x","name":"ééé"}}]`)
	})
	t.Run("an empty capture passes", func(t *testing.T) {
		const tmpl = `<group name="ifs">
{{ name | column("NAME") }} {{ state | column("STATE") }} {{ note | default("none") | column("NOTE") }}
</group>`
		colCheck(t, tmpl, "NAME  STATE  NOTE\neth0  up     spare\neth1  down\n",
			`[{"ifs":[{"name":"eth0","note":"spare","state":"up"},{"name":"eth1","note":"none","state":"down"}]}]`)
	})
	t.Run("a header line is not its own row", func(t *testing.T) {
		colCheck(t, colIfs, "NAME  STATE  MTU\n", `[{}]`)
	})
}

// A nested group reads its header within its parent record: a record
// without its own header gets no column check against another record's.
func TestColumnNestedScope836(t *testing.T) {
	const tmpl = `<group name="slots">
Slot {{ slot }} present
<group name="ifs">
{{ name | column("NAME") }} {{ state | column("STATE") }}
</group>
</group>`
	data := "Slot 1 present\nNAME  STATE\neth0  up\nSlot 2 present\neth1  down\nSlot 3 present\nNAME  STATE\neth2  up\n"
	colCheck(t, tmpl, data, `[{"slots":[`+
		`{"ifs":{"name":"eth0","state":"up"},"slot":"1"},`+
		`{"slot":"2"},`+
		`{"ifs":{"name":"eth2","state":"up"},"slot":"3"}]}]`)
}

// A column check costs linear time: eight times the rows take about eight
// times as long. The base is measured in the same run; the best of a few
// tries is taken and the limit is loose, so a slow or busy runner doesn't
// fail it, while a backward scan per row (quadratic: x64) does.
func TestColumnScalesLinearly836(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const tmpl = `<group name="ifs">
{{ name | _start_ | column("NAME") }} {{ rx | column("RX-PKTS") }} {{ tx | column("TX-PKTS") }} {{ state | column("STATE") }}
{{ name | _start_ | column("NAME") }} {{ mtu | column("MTU") }} {{ state | column("STATE") }}
</group>`
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	input := func(rows int) string {
		var b strings.Builder
		b.WriteString("NAME  RX-PKTS  MTU   TX-PKTS  STATE\n")
		for i := 0; i < rows; i++ {
			if i%2 == 0 {
				fmt.Fprintf(&b, "e%-4d 100            200      up\n", i)
			} else {
				fmt.Fprintf(&b, "e%-4d          1500           down\n", i)
			}
		}
		return b.String()
	}
	best := func(rows int) time.Duration {
		data := gottp.Inputs{"Default_Input": input(rows)}
		var min time.Duration
		for i := 0; i < 3; i++ {
			start := time.Now()
			res, err := ct.Parse(data, nil, nil)
			d := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(res.([]interface{})[0].(map[string]interface{})["ifs"].([]interface{})); n != rows {
				t.Fatalf("%d records, want %d", n, rows)
			}
			if i == 0 || d < min {
				min = d
			}
		}
		return min
	}
	const base = 2000
	var ratio float64
	for try := 0; try < 3; try++ {
		small, large := best(base), best(8*base)
		ratio = float64(large) / float64(small)
		t.Logf("%d rows %v, %d rows %v: %.1fx", base, small, 8*base, large, ratio)
		if ratio < 24 {
			return
		}
	}
	t.Errorf("8x the rows took %.1fx as long (want about 8x, at most 24x)", ratio)
}

// A variable named column is a plain variable, as in Python TTP: only a
// column() call checks a position.
func TestColumnVariableName836(t *testing.T) {
	colCheck(t, "<group name=\"t\">\n{{ name }} {{ column }}\n</group>", "eth0 up\neth1     down\n",
		`[{"t":[{"column":"up","name":"eth0"},{"column":"down","name":"eth1"}]}]`)
}

// A group's header line is the nearest line above holding the header set
// of any of its column-using template lines; a row whose own set that line
// lacks fails (ADR 0007 amendment, fix round 1 of #836).
func TestColumnGroupHeaderLine836(t *testing.T) {
	const tmpl = `<group name="g">
{{ p }} {{ a | column("A") }}
{{ p }} {{ b | column("B") }} {{ c }}
</group>`
	data := "P  A\n" +
		"x  1\n" +
		"P  B   C\n" +
		"y  2   3\n" +
		"z  4\n"
	// Before the amendment z was read as a=4 under "P  A". Now "P  B   C"
	// is the group's header line, it lacks A, and z is an unmatched line.
	colCheck(t, tmpl, data, `[{"g":{"a":"1","b":"2","c":"3","p":"x"}}]`)

	t.Run("in a nested group", func(t *testing.T) {
		const nested = `<group name="slots">
Slot {{ slot }} is present
<group name="g">
{{ p | _start_ }} {{ a | column("A") }}
{{ p | _start_ }} {{ b | column("B") }} {{ c }}
</group>
</group>`
		colCheck(t, nested, "Slot 1 is present\n"+data,
			`[{"slots":{"g":[{"a":"1","p":"x"},{"b":"2","c":"3","p":"y"}],"slot":"1"}}]`)
	})

	t.Run("one header line naming every line's cells reads as before", func(t *testing.T) {
		const starts = `<group name="g">
{{ p | _start_ }} {{ a | column("A") }}
{{ p | _start_ }} {{ b | column("B") }} {{ c }}
</group>`
		colCheck(t, starts, "P  A  B   C\nx  1\ny     2   3\n",
			`[{"g":[{"a":"1","p":"x"},{"b":"2","c":"3","p":"y"}]}]`)
	})
}

// Known limit (documented): a later table whose header holds none of the
// group's checked names doesn't replace the earlier header; its rows are
// read against the earlier one, as without column.
func TestColumnLimitForeignTable836(t *testing.T) {
	const tmpl = `<group name="ports">
{{ p }} {{ n | column("Name") }} {{ s | column("Status") }}
</group>`
	data := "Port  Name    Status\n" +
		"Gi1   core    up\n" +
		"\n" +
		"Port  Vlan    Duplex\n" +
		"Gi2   10      full\n"
	// The second header line and its row read as rows of the first table.
	colCheck(t, tmpl, data, `[{"ports":[`+
		`{"n":"core","p":"Gi1","s":"up"},`+
		`{"n":"Vlan","p":"Port","s":"Duplex"},`+
		`{"n":"10","p":"Gi2","s":"full"}]}]`)
}

// Known limit (documented): a data row holding a checked header name as a
// whole word becomes a header line: that row fails, and rows below are
// checked against it until the next real header.
func TestColumnLimitRowAsHeader836(t *testing.T) {
	const tmpl = `<group name="ports">
{{ p }} {{ s | column("Status") }} {{ d | ORPHRASE }}
</group>`
	data := "Port   Status  Description\n" +
		"Gi1    up      Status ok\n" +
		"Gi3            down hill\n"
	// Gi1's row is a header line, so it fails; Gi3 is checked against it
	// (its Status cell happens to sit where the real one does).
	colCheck(t, tmpl, data, `[{"ports":{"d":"hill","p":"Gi3","s":"down"}}]`)
}

// Known limit (documented, accepted by the owner): a data row that holds
// every header of any column line of the group, a sibling line's set
// included, becomes the group's header line; that row and every row below
// it fail (unmatched lines) until the next real header line.
func TestColumnLimitSiblingSetInRow836(t *testing.T) {
	const tmpl = `<group name="r*">
{{ p | _start_ }} {{ st | column("Status") }} {{ d | ORPHRASE }}
{{ p | _start_ }} {{ st }} {{ sp | column("Speed") }} {{ d | ORPHRASE }}
</group>`
	data := "Port   Status  Speed  Description\n" +
		"Gi1    up      1000   uplink\n" +
		"Gi2    up             Speed mismatch\n" +
		"Gi3    down           spare\n"
	// Only Gi1 is read: "Speed" in Gi2's description makes Gi2 a header
	// line for the second line's set, so Gi2 and Gi3 fail.
	colCheck(t, tmpl, data, `[{"r":[{"d":"uplink","p":"Gi1","sp":"1000","st":"up"}]}]`)
}

// TestColumnHeaderWithPipeWarns (#844): a "|" in column()'s header splits
// the function chain, as in Python TTP, so column() is dropped and no
// column check runs. The compile warning says so plainly, without the
// <vars> workaround (column() takes only a quoted header). A re() whose
// pattern holds "|" keeps the general warning, word for word.
func TestColumnHeaderWithPipeWarns(t *testing.T) {
	tmpl := "<group name=\"r\">\n{{ name | column(\"A|B\") }} {{ v | re(\"UP|DOWN\") }}\n</group>\n"
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	warnings := ct.GetWarnings()
	var col, re []string
	for _, w := range warnings {
		switch {
		case strings.Contains(w, `match variable "name"`) && strings.Contains(w, "column() is dropped"):
			col = append(col, w)
		case strings.Contains(w, `match variable "v"`) && strings.Contains(w, "inside quotes"):
			re = append(re, w)
		}
	}
	if len(col) != 1 {
		t.Fatalf("want one warning about column(\"A|B\"), got %q (all: %q)", col, warnings)
	}
	for _, want := range []string{`column() is dropped because its header contains "|"`, `"column(\"A" and "B\")" are read as separate functions`, "no column check runs", "Python TTP"} {
		if !strings.Contains(col[0], want) {
			t.Errorf("column warning lacks %q: %s", want, col[0])
		}
	}
	if strings.Contains(col[0], "<vars>") {
		t.Errorf("column warning gives the <vars> workaround, which column() doesn't take: %s", col[0])
	}
	wantRe := `group "r", match variable "v": the "|" inside quotes in re("UP|DOWN") splits the function chain, as in Python TTP, so "re(\"UP" and "DOWN\")" are read as separate functions; to pass an argument containing "|", define it in <vars> and pass the variable's name`
	if len(re) != 1 || re[0] != wantRe {
		t.Errorf("re() warning = %q, want %q", re, wantRe)
	}
}

// TestColumnHeaderWithPipeCompileError (#844): when a piece of a split
// column() can't be read, the compile fails, and its error names the
// column() limit, since the warning it would point to isn't returned.
func TestColumnHeaderWithPipeCompileError(t *testing.T) {
	for _, line := range []string{
		`{{ n | upper | column("Rx (a|b)") }}`,
		`{{ n | column("x|y", z) }}`,
	} {
		_, err := gottp.CompileTemplate("<group name=\"r\">\n" + line + "\n</group>\n")
		if err == nil || !strings.Contains(err.Error(), `column() can't check a header that contains "|"`) {
			t.Errorf("%s: compile error = %v, want one naming the column() limit", line, err)
		}
	}
}

// TestColumnHeaderWithPipeListsPieces (#860 review): a piece of a split
// column() that is a real function runs, so the warning lists the pieces,
// as the general quoted-"|" warning does.
func TestColumnHeaderWithPipeListsPieces(t *testing.T) {
	tmpl := "<group name=\"r\">\n{{ p }} {{ x | column(\"A|upper|B\") }} {{ d }}\n</group>\n"
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	found := false
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "column() is dropped") {
			found = true
			if !strings.Contains(w, `so "column(\"A" and "upper" and "B\")" are read as separate functions`) {
				t.Errorf("warning doesn't list the pieces: %s", w)
			}
		}
	}
	if !found {
		t.Fatalf("no column() warning in %q", ct.GetWarnings())
	}
}

// TestColumnPipeWarningWording (#860 review): the warning states no header
// it can't read as written: a call whose argument isn't one positional
// string says "its argument", and none quotes a header text.
func TestColumnPipeWarningWording(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{`{{ x | column("A|B") }}`, `column() is dropped because its header contains "|"`},
		{`{{ x | column("A || B") }}`, `column() is dropped because its header contains "|"`},
		{`{{ x | column(header="A|B") }}`, `column() is dropped because its argument contains "|"`},
	} {
		ct, err := gottp.CompileTemplate("<group name=\"r\">\n" + c.line + "\n</group>\n")
		if err != nil {
			t.Errorf("%s: compile: %v", c.line, err)
			continue
		}
		found := false
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, "column() is dropped") {
				found = true
				if !strings.Contains(w, c.want) {
					t.Errorf("%s: warning %s, want %q", c.line, w, c.want)
				}
				if strings.Contains(w, `header "`) {
					t.Errorf("%s: warning quotes a header: %s", c.line, w)
				}
			}
		}
		if !found {
			t.Errorf("%s: no column() warning in %q", c.line, ct.GetWarnings())
		}
	}
}

// TestColumnUnquotedArgumentWarns (#863): column() takes one quoted
// header; a bare word (a <vars> name, say), a number or a keyword argument
// fails every row, so the compile warns. A custom column function drops
// the warning.
func TestColumnUnquotedArgumentWarns(t *testing.T) {
	const want = `column() needs one quoted header string`
	for _, line := range []string{
		`{{ p }} {{ s | column(H) }}`,
		`{{ p }} {{ s | column(1) }}`,
		`{{ p }} {{ s | column(header="Status") }}`,
		`{{ p }} {{ s | column() }}`,
		`{{ p }} {{ s | column("Port", "Status") }}`,
	} {
		tmpl := "<vars>\nH = \"Status\"\n</vars>\n<group name=\"r\">\n" + line + "\n</group>\n"
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Errorf("%s: compile: %v", line, err)
			continue
		}
		n := 0
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, want) && strings.Contains(w, `match variable "s"`) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: want one %q warning, got %q", line, want, ct.GetWarnings())
		}
		fns := &gottp.Functions{Match: map[string]gottp.MatchFunc{
			"column": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) { return v, nil },
		}}
		ct, err = gottp.CompileTemplateWithOptions(tmpl, &gottp.CompileOptions{Functions: fns})
		if err != nil {
			t.Fatalf("%s: compile with a custom column: %v", line, err)
		}
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, want) {
				t.Errorf("%s: custom column kept the warning %s", line, w)
			}
		}
	}
	// A quoted header gives no warning, and its output is unchanged.
	got := colParse(t, "<group name=\"r*\">\n{{ p | column(\"Port\") }} {{ s | column(\"Status\") }}\n</group>\n", "Port  Status\neth0  up\n")
	if want := `[{"r":[{"p":"eth0","s":"up"}]}]`; got != want {
		t.Errorf("quoted column: got %s, want %s", got, want)
	}
}

// TestColumnArgumentAsParsed (#860 review): the argument check agrees
// with what the call reads: column(("Status")) is the header "Status", so
// it gives no warning and reads its row; column((H)) is the name H.
func TestColumnArgumentAsParsed(t *testing.T) {
	got := colParse(t, "<group name=\"r*\">\n{{ p | column(\"Port\") }} {{ s | column((\"Status\")) }}\n</group>\n", "Port  Status\neth0  up\n")
	if want := `[{"r":[{"p":"eth0","s":"up"}]}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	ct, err := gottp.CompileTemplate("<group name=\"r\">\n{{ p }} {{ s | column((H)) }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(ct.GetWarnings(), "\n"), "column() needs one quoted header string") {
		t.Errorf("column((H)): no warning in %q", ct.GetWarnings())
	}
}

// TestColumnInvalidHeaderWarns (#860 review): a quoted header that can't
// name a header cell fails every row, so the compile warns, saying why.
func TestColumnInvalidHeaderWarns(t *testing.T) {
	for line, why := range map[string]string{
		`{{ s | column("") }}`:           "it is empty",
		`{{ s | column(" Status") }}`:    "a space at its start or end",
		`{{ s | column("Status ") }}`:    "a space at its start or end",
		`{{ s | column("Age  (sec)") }}`: "two spaces in a row",
		`{{ s | column("Age\t(sec)") }}`: "a tab or a line break",
		`{{ s | column("Age\n(sec)") }}`: "a tab or a line break",
	} {
		ct, err := gottp.CompileTemplate("<group name=\"r\">\n{{ p }} " + line + "\n</group>\n")
		if err != nil {
			t.Errorf("%s: compile: %v", line, err)
			continue
		}
		n := 0
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, `match variable "s"`) && strings.Contains(w, "can't name a header cell") {
				n++
				if !strings.Contains(w, why) {
					t.Errorf("%s: warning %s, want %q", line, w, why)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: want one warning, got %q", line, ct.GetWarnings())
		}
	}
}
