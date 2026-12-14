package test

import "testing"

// #910: a second table whose header shares no checked name with the
// first table's header (or shares only an unchecked word, such as Port)
// was read against the first header: silent wrong values, plus a record
// of header text. Now the first line after a blank line can end the
// scope by the layout alone, when the header line and the rows above the
// blank set where their words start and end, and that line spans the
// table, straddles no two cells, and most of its words (at least two)
// sit where no line above put one, however it is shifted. Header
// positions and spacing only, never header or cell text (ADR 0007).
// The rule is narrow on purpose: a correct row must never turn into an
// unmatched line, so most second tables are still read as before (the
// limits below).

const errs910 = `<group name="errs">
{{ port }} {{ align | column("Align-Err") }} {{ fcs | column("FCS-Err") }} {{ xmit | column("Xmit-Err") }} {{ rcv | column("Rcv-Err") }} {{ under | column("UnderSize") }}
</group>`

// The issue's example: Cisco-style "show interfaces counters errors".
const counters910 = "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
	"Gi1/0/1             0          0          0          0          0\n" +
	"Gi1/0/2             3          1          0          0          0\n" +
	"\n" +
	"Port      Single-Col  Multi-Col   Late-Col  Excess-Col  Carri-Sen\n" +
	"Gi1/0/1            7          5          0           0          0\n" +
	"Gi1/0/2            9          4          2           0          0\n"

const counters910Want = `{"align":"0","fcs":"0","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"},` +
	`{"align":"3","fcs":"1","port":"Gi1/0/2","rcv":"0","under":"0","xmit":"0"}`

func TestColumnSecondTableEndsScope910(t *testing.T) {
	t.Run("the issue's example", func(t *testing.T) {
		colCheck(t, errs910, counters910, `[{"errs":[`+counters910Want+`]}]`)
	})
	t.Run("a header sharing no word", func(t *testing.T) {
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/1             0          0          0          0          0\n" +
			"\n" +
			"Intf      Single-Col  Multi-Col   Late-Col  Excess-Col  Carri-Sen\n" +
			"Gi1/0/1            7          5          0           0          0\n"
		colCheck(t, errs910, data, `[{"errs":{"align":"0","fcs":"0","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"}}]`)
	})
	t.Run("the next full header reads again", func(t *testing.T) {
		data := counters910 +
			"\n" +
			"Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/3             8          0          0          0          0\n"
		colCheck(t, errs910, data, `[{"errs":[`+counters910Want+`,`+
			`{"align":"8","fcs":"0","port":"Gi1/0/3","rcv":"0","under":"0","xmit":"0"}]}]`)
	})
	t.Run("in a nested group", func(t *testing.T) {
		const nested = `<group name="slots">
Slot {{ slot }} is present
<group name="errs">
{{ port | _start_ }} {{ align | column("Align-Err") }} {{ fcs | column("FCS-Err") }} {{ xmit | column("Xmit-Err") }} {{ rcv | column("Rcv-Err") }} {{ under | column("UnderSize") }}
</group>
</group>`
		data := "Slot 1 is present\n" + counters910 +
			"Slot 2 is present\n" +
			"Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi2/0/1             5          0          0          0          0\n"
		colCheck(t, nested, data, `[{"slots":[`+
			`{"errs":[`+counters910Want+`],"slot":"1"},`+
			`{"errs":{"align":"5","fcs":"0","port":"Gi2/0/1","rcv":"0","under":"0","xmit":"0"},"slot":"2"}]}]`)
	})
}

// Rows of the same table after a blank line are still read: their words
// sit where the header's or the rows' above them do.
func TestColumnSameTableAfterBlank910(t *testing.T) {
	const tmpl = `<group name="ports">
{{ p }} {{ n | column("Name") }} {{ s | column("Status") }} {{ m | column("MTU") }}
</group>`
	t.Run("rows split by blank lines", func(t *testing.T) {
		data := "Port   Name      Status  MTU\n" +
			"Gi1    core      up      1500\n" +
			"\n" +
			"Gi2    edge      down    9000\n" +
			"\n" +
			"Gi3    wan       up      1500\n"
		colCheck(t, tmpl, data, `[{"ports":[`+
			`{"m":"1500","n":"core","p":"Gi1","s":"up"},`+
			`{"m":"9000","n":"edge","p":"Gi2","s":"down"},`+
			`{"m":"1500","n":"wan","p":"Gi3","s":"up"}]}]`)
	})
	t.Run("an over-wide value pushes the next ones", func(t *testing.T) {
		// One space after an over-wide value: the words after it are
		// pushed right, which says nothing about the layout.
		data := "Port   Name      Status  MTU\n" +
			"Gi1    core      up      1500\n" +
			"\n" +
			"Gi2    core-sw1 up      1500\n"
		colCheck(t, tmpl, data, `[{"ports":[`+
			`{"m":"1500","n":"core","p":"Gi1","s":"up"},`+
			`{"m":"1500","n":"core-sw1","p":"Gi2","s":"up"}]}]`)
	})
	t.Run("rows shifted left of their header", func(t *testing.T) {
		// Some devices print every row a column or two left of the header
		// (each value still overlaps its header cell): the rows above the
		// blank line taught where they sit.
		data := "Port   Name      Status  MTU\n" +
			"Gi1   core      up      1500\n" +
			"\n" +
			"Gi2   edge      down    9000\n"
		colCheck(t, tmpl, data, `[{"ports":[`+
			`{"m":"1500","n":"core","p":"Gi1","s":"up"},`+
			`{"m":"9000","n":"edge","p":"Gi2","s":"down"}]}]`)
	})
	t.Run("a row shifted right after a blank line", func(t *testing.T) {
		data := "Port   Name      Status  MTU\n" +
			"Gi1    core      up      1500\n" +
			"\n" +
			"Gi2     edge      down    9000\n"
		colCheck(t, tmpl, data, `[{"ports":[`+
			`{"m":"1500","n":"core","p":"Gi1","s":"up"},`+
			`{"m":"9000","n":"edge","p":"Gi2","s":"down"}]}]`)
	})
	t.Run("labels and footers after a blank line", func(t *testing.T) {
		for _, label := range []string{
			"                Module 2\n",
			"  Slot  2  (linecard)\n",
			"                          Total  1\n\n",
		} {
			data := "Port    Name      Status    MTU\n" +
				"Gi1     a         up        1500\n" +
				"\n" + label +
				"Gi2     b         up        1500\n"
			colCheck(t, tmpl, data, `[{"ports":[`+
				`{"m":"1500","n":"a","p":"Gi1","s":"up"},`+
				`{"m":"1500","n":"b","p":"Gi2","s":"up"}]}]`)
		}
	})
	t.Run("tabs and CRLF", func(t *testing.T) {
		colCheck(t, tmpl, "Port\tName\tStatus\tMTU\nGi1\tcore\tup\t1500\n\nGi2/0/1\tedge\tdown\t9000\n",
			`[{"ports":[{"m":"1500","n":"core","p":"Gi1","s":"up"},{"m":"9000","n":"edge","p":"Gi2/0/1","s":"down"}]}]`)
		colCheck(t, tmpl, "Port    Name    Status  MTU\nGi1     core    up      1500\n\nGi2\tedge\tdown\t9000\n",
			`[{"ports":[{"m":"1500","n":"core","p":"Gi1","s":"up"},{"m":"9000","n":"edge","p":"Gi2","s":"down"}]}]`)
		colCheck(t, tmpl, "Port   Name      Status  MTU\r\nGi1    core      up      1500\r\n\r\nGi2    edge      down    9000\r\n",
			`[{"ports":[{"m":"1500","n":"core","p":"Gi1","s":"up"},{"m":"9000","n":"edge","p":"Gi2","s":"down"}]}]`)
	})
}

// An over-wide value followed by two or more spaces pushes the words
// after it off their edges (review of #927): the rows after it must
// still be read, with or without a blank line before it.
func TestColumnPushedRowKeepsScope910(t *testing.T) {
	const tmpl = `<group name="r*">
{{ p }} {{ n | column("Nm") }} {{ s | column("St") }} {{ v | column("Vl") }} {{ m | column("MTU") }}
</group>`
	row := func(p string) string {
		return `{"m":"1500","n":"core-a","p":"` + p + `","s":"down","v":"1000"}`
	}
	t.Run("no blank line", func(t *testing.T) {
		data := "Port     Nm      St    Vl    MTU\n" +
			"Gi1/0/1  core-a  down  1000  1500\n" +
			"Gi1/0/2  core-a  down  1000  1500\n" +
			"Gi1/0/10  core-a  down  1000  1500\n" +
			"Gi1/0/3  core-a  down  1000  1500\n"
		colCheck(t, tmpl, data, `[{"r":[`+row("Gi1/0/1")+`,`+row("Gi1/0/2")+`,`+row("Gi1/0/10")+`,`+row("Gi1/0/3")+`]}]`)
	})
	t.Run("after a blank line", func(t *testing.T) {
		data := "Port     Nm      St    Vl    MTU\n" +
			"Gi1/0/1  core-a  down  1000  1500\n" +
			"\n" +
			"Gi1/0/10  core-a  down  1000  1500\n" +
			"Gi1/0/3  core-a  down  1000  1500\n"
		colCheck(t, tmpl, data, `[{"r":[`+row("Gi1/0/1")+`,`+row("Gi1/0/10")+`,`+row("Gi1/0/3")+`]}]`)
	})
	t.Run("overflow in a right-aligned column", func(t *testing.T) {
		// Gi3's InPkts runs under the header before it, so Gi3 is an
		// unmatched line (ADR 0007); Gi4 is still read.
		const tmpl = `<group name="r*">
{{ p }} {{ i | column("InPkts") }} {{ o | column("OutPkts") }} {{ e | column("InErr") }} {{ d | column("OutErr") }}
</group>`
		data := "Port       InPkts  OutPkts  InErr  OutErr\n" +
			"Gi1          1234     5678      0       0\n" +
			"Gi2          2234     5678      0       0\n" +
			"Gi3       123456789     5678     10       0\n" +
			"Gi4             1        2      0       0\n"
		colCheck(t, tmpl, data, `[{"r":[`+
			`{"d":"0","e":"0","i":"1234","o":"5678","p":"Gi1"},`+
			`{"d":"0","e":"0","i":"2234","o":"5678","p":"Gi2"},`+
			`{"d":"0","e":"0","i":"1","o":"2","p":"Gi4"}]}]`)
		data = "Port       InPkts  OutPkts  InErr  OutErr\n" +
			"Gi1          1234     5678      0       0\n" +
			"\n" +
			"Gi3       12345678     5678     10       0\n" +
			"Gi4             1        2      0       0\n"
		colCheck(t, tmpl, data, `[{"r":[`+
			`{"d":"0","e":"0","i":"1234","o":"5678","p":"Gi1"},`+
			`{"d":"0","e":"0","i":"1","o":"2","p":"Gi4"}]}]`)
	})
}

// Known limits (documented): what the layout can't tell from a row.
func TestColumnSecondTableLimits910(t *testing.T) {
	t.Run("no row above the blank line", func(t *testing.T) {
		// Only the header line set the layout: the line after the blank
		// isn't judged, and the second table is read as before.
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"\n" +
			"Port      Single-Col  Multi-Col   Late-Col  Excess-Col  Carri-Sen\n" +
			"Gi1/0/1            7          5          0           0          0\n"
		colCheck(t, errs910, data, `[{"errs":[`+
			`{"align":"Single-Col","fcs":"Multi-Col","port":"Port","rcv":"Excess-Col","under":"Carri-Sen","xmit":"Late-Col"},`+
			`{"align":"7","fcs":"5","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"}]}]`)
	})
	t.Run("no blank line and one row above", func(t *testing.T) {
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/1             0          0          0          0          0\n" +
			"Port      Single-Col  Multi-Col   Late-Col  Excess-Col  Carri-Sen\n" +
			"Gi1/0/1            7          5          0           0          0\n"
		colCheck(t, errs910, data, `[{"errs":[`+
			`{"align":"0","fcs":"0","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"},`+
			`{"align":"Single-Col","fcs":"Multi-Col","port":"Port","rcv":"Excess-Col","under":"Carri-Sen","xmit":"Late-Col"},`+
			`{"align":"7","fcs":"5","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"}]}]`)
	})
	t.Run("no blank line, two rows above", func(t *testing.T) {
		// A line with no blank line before it never ends the scope by
		// the layout: a pushed or shifted row looks the same.
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/1             0          0          0          0          0\n" +
			"Gi1/0/2             3          1          0          0          0\n" +
			"Port      Single-Col  Multi-Col   Late-Col  Excess-Col  Carri-Sen\n" +
			"Gi1/0/1            7          5          0           0          0\n"
		colCheck(t, errs910, data, `[{"errs":[`+counters910Want+`,`+
			`{"align":"Single-Col","fcs":"Multi-Col","port":"Port","rcv":"Excess-Col","under":"Carri-Sen","xmit":"Late-Col"},`+
			`{"align":"7","fcs":"5","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"}]}]`)
	})
	t.Run("two rows above and one misfit", func(t *testing.T) {
		// After a blank line a line ends the scope only when at least two
		// of its words sit where no line above put one: a single misfit
		// could be one overflowing value. This second header ends each
		// word where the rows above end theirs, except Carri-Sen, so it
		// is read as a record (a silent wrong value, as before #910).
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/1             0          0          0          0          0\n" +
			"Gi1/0/2             3          1          0          0          0\n" +
			"\n" +
			"Port       Single-Col  Multi-Col   Late-Col     Excess    Carri-Sen\n" +
			"Gi1/0/1             7          5          0          0          0\n"
		colCheck(t, errs910, data, `[{"errs":[`+counters910Want+`,`+
			`{"align":"Single-Col","fcs":"Multi-Col","port":"Port","rcv":"Excess","under":"Carri-Sen","xmit":"Late-Col"},`+
			`{"align":"7","fcs":"5","port":"Gi1/0/1","rcv":"0","under":"0","xmit":"0"}]}]`)
	})
}
