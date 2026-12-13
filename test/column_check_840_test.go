package test

import "testing"

// #840: the header-scope limits of column() (ADR 0007) that a rule of
// header placement alone can fix, never reading cell text.

// A line that holds a checked header name exactly where the group's
// header line has it (same display columns), but no column line's full
// header set, is the header of another table that shares that column: it
// ends the earlier header's scope. That line and the rows below it fail
// (unmatched lines, loud) until the next header line that holds a full
// set. Before, they were read against the earlier header: "Port Name
// Vlan" gave n=Name, s=Vlan.
func TestColumnPartialHeaderEndsScope840(t *testing.T) {
	const tmpl = `<group name="ports">
{{ p }} {{ n | column("Name") }} {{ s | column("Status") }}
</group>`
	t.Run("shared column at its place", func(t *testing.T) {
		data := "Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"\n" +
			"Port  Name    Vlan\n" +
			"Gi2   edge    10\n"
		colCheck(t, tmpl, data, `[{"ports":{"n":"core","p":"Gi1","s":"up"}}]`)
	})
	t.Run("the next full header reads again", func(t *testing.T) {
		data := "Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"Port  Name    Vlan\n" +
			"Gi2   edge    10\n" +
			"Port  Name    Status\n" +
			"Gi3   wan     down\n"
		colCheck(t, tmpl, data, `[{"ports":[{"n":"core","p":"Gi1","s":"up"},{"n":"wan","p":"Gi3","s":"down"}]}]`)
	})
	t.Run("a shortened header repeat", func(t *testing.T) {
		// A repeat of the header line that keeps only some of its words
		// ends the scope too (the cost of the rule): Gi2 is an unmatched
		// line, reported, not a silent drop. Before #840 it was read.
		data := "Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"Port  Name\n" +
			"Gi2   edge    down\n"
		colCheck(t, tmpl, data, `[{"ports":{"n":"core","p":"Gi1","s":"up"}}]`)
	})
	t.Run("in a nested group", func(t *testing.T) {
		const nested = `<group name="slots">
Slot {{ slot }} is present
<group name="ports">
{{ p | _start_ }} {{ n | column("Name") }} {{ s | column("Status") }}
</group>
</group>`
		data := "Slot 1 is present\n" +
			"Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"Port  Name    Vlan\n" +
			"Gi2   edge    10\n" +
			"Slot 2 is present\n" +
			"Port  Name    Status\n" +
			"Gi3   wan     down\n"
		colCheck(t, nested, data, `[{"slots":[`+
			`{"ports":{"n":"core","p":"Gi1","s":"up"},"slot":"1"},`+
			`{"ports":{"n":"wan","p":"Gi3","s":"down"},"slot":"2"}]}]`)
	})
}

// What the partial-header rule leaves as it was: it looks only at header
// names in the places the header line has them.
func TestColumnPartialHeaderUnchanged840(t *testing.T) {
	const tmpl = `<group name="ports">
{{ p }} {{ n | column("Name") }} {{ s | column("Status") }}
</group>`
	t.Run("a name somewhere else on a row", func(t *testing.T) {
		// "Name" in a value, not under the Name header: still a row.
		const wide = `<group name="ports">
{{ p }} {{ n | column("Name") }} {{ s | column("Status") }} {{ d | ORPHRASE }}
</group>`
		data := "Port  Name    Status  Description\n" +
			"Gi1   core    up      Name pending\n" +
			"Gi2   edge    down    spare\n"
		colCheck(t, wide, data, `[{"ports":[`+
			`{"d":"Name pending","n":"core","p":"Gi1","s":"up"},`+
			`{"d":"spare","n":"edge","p":"Gi2","s":"down"}]}]`)
	})
	t.Run("a shared name at another place", func(t *testing.T) {
		// The known limit stays: "Name" two columns off is not read as a
		// header, so the line is read as a row of the first header, as
		// without column.
		data := "Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"Port    Name  Vlan\n"
		colCheck(t, tmpl, data, `[{"ports":[{"n":"core","p":"Gi1","s":"up"},{"n":"Name","p":"Port","s":"Vlan"}]}]`)
	})
	t.Run("a checked name at its place, no second header word", func(t *testing.T) {
		// Known limit (silent, as before #840): "Name" is at its place
		// but no other word of the header line is, so the line is read
		// as a row of the first header. One header word at its place
		// looks the same as a row whose value equals its header, so the
		// rule can't end the scope on it without failing such rows.
		data := "Port  Name    Status\n" +
			"Gi1   core    up\n" +
			"\n" +
			"Intf  Name    Speed\n" +
			"Gi2   edge    1000\n"
		colCheck(t, tmpl, data, `[{"ports":[{"n":"core","p":"Gi1","s":"up"},{"n":"Name","p":"Intf","s":"Speed"},{"n":"edge","p":"Gi2","s":"1000"}]}]`)
	})
	t.Run("a one-name set", func(t *testing.T) {
		// A line holding the whole of a one-name set is a header line, as
		// before.
		const one = `<group name="ports">
{{ p }} {{ s | column("Status") }}
</group>`
		data := "Port  Status\nGi1   up\nPort  Status\nGi2   down\n"
		colCheck(t, one, data, `[{"ports":[{"p":"Gi1","s":"up"},{"p":"Gi2","s":"down"}]}]`)
	})
}

// When several start lines match the first record's line and the last
// one's column check fails, the record is read by the last one whose check
// passes, as it is for every later record. Before, the failed one won
// (TTP's "last wins") and the record was dropped.
func TestColumnFirstRecordStart840(t *testing.T) {
	const tmpl = `<group name="r*">
{{ p | _start_ }} {{ a | column("A") }}
{{ p | _start_ }} {{ b | column("B") }}
</group>`
	t.Run("first record", func(t *testing.T) {
		colCheck(t, tmpl, "P  A  B\nx  1\ny     2\nz  3\n",
			`[{"r":[{"a":"1","p":"x"},{"b":"2","p":"y"},{"a":"3","p":"z"}]}]`)
	})
	t.Run("a later record as before", func(t *testing.T) {
		colCheck(t, tmpl, "P  A  B\ny     2\nx  1\n",
			`[{"r":[{"b":"2","p":"y"},{"a":"1","p":"x"}]}]`)
	})
	t.Run("every check fails", func(t *testing.T) {
		// Under no header: no line reads it, as before.
		colCheck(t, tmpl, "P  A  B\nx        1\ny     2\n",
			`[{"r":[{"b":"2","p":"y"}]}]`)
	})
	t.Run("a nested group's first record", func(t *testing.T) {
		const nested = `<group name="slots">
Slot {{ slot }} is present
<group name="r*">
{{ p | _start_ }} {{ a | column("A") }}
{{ p | _start_ }} {{ b | column("B") }}
</group>
</group>`
		colCheck(t, nested, "Slot 1 is present\nP  A  B\nx  1\ny     2\n",
			`[{"slots":{"r":[{"a":"1","p":"x"},{"b":"2","p":"y"}],"slot":"1"}}]`)
	})
}

// A start line rejected by anything but a column check keeps TTP's rule
// on the first record: the last start line wins, and when a condition
// rejects it the record is dropped.
func TestColumnFirstRecordOtherConditionsAsTTP840(t *testing.T) {
	const tmpl = `<group name="r*">
{{ p | _start_ }} {{ a }}
{{ p | _start_ }} {{ b | contains("z") }}
</group>`
	colCheck(t, tmpl, "x 1\ny z2\n", `[{"r":[{"b":"z2","p":"y"}]}]`)
}
