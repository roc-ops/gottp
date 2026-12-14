package test

import "testing"

// #910: a second table whose header shares no checked name with the
// first table's header (or shares only an unchecked word, such as Port)
// was read against the first header: silent wrong values, plus a record
// of header text. The column layout that the header line and the rows
// read under it set (where their words start and end) now ends the scope
// at the first line after a blank line whose words don't fit that layout.
// Header positions and spacing only, never header or cell text (ADR 0007).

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
	t.Run("no blank line, two rows above", func(t *testing.T) {
		// Without a blank line, a line ends the scope only when most of
		// its words, and at least two, sit where no line above set an
		// edge.
		data := "Port        Align-Err    FCS-Err   Xmit-Err    Rcv-Err  UnderSize\n" +
			"Gi1/0/1             0          0          0          0          0\n" +
			"Gi1/0/2             3          1          0          0          0\n" +
			"Port      Single-Col  Multi-Col   Late-Col  Excess-Col   Carri-Sen\n" +
			"Gi1/0/1            7          5          0           0           0\n"
		colCheck(t, errs910, data, `[{"errs":[`+counters910Want+`]}]`)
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
}
