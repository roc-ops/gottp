package input

import "testing"

// extract_commands keeps what Python TTP 0.10.1's extract_commands keeps
// (ttp/input/commands.py), checked against TTP: "\n" + the prompt line and
// output up to the next prompt + "\n" for each command found, in argument
// order, on the datum's DATATEXT.
func TestExtractCommands(t *testing.T) {
	d1 := "R1#show run\ninterface Gi1\nR1#show ver\ninterface Gi2\n"
	for _, c := range []struct {
		name, data string
		args       []string
		want       string
	}{
		{"first", d1, []string{"show run"}, "\nR1#show run\ninterface Gi1\n\n"},
		// The last command's output runs to Python's $, before the final
		// newline of DATATEXT.
		{"last", d1, []string{"show ver"}, "\nR1#show ver\ninterface Gi2\n\n\n"},
		{"two", d1, []string{"show ver", "show run"}, "\nR1#show ver\ninterface Gi2\n\n\n\nR1#show run\ninterface Gi1\n\n"},
		{"not found", d1, []string{"show nothing"}, d1},
		{"no prompt", "interface X\n", []string{"show run"}, "interface X\n"},
		// The command is regex text, as in TTP.
		{"regex", d1, []string{"show r.n"}, "\nR1#show run\ninterface Gi1\n\n"},
		// The body takes at least one character, so it may start with the
		// next prompt.
		{"empty output", "R1#show run\nR1#show ver\ninterface Gi2\n", []string{"show run"}, "\nR1#show run\nR1#show ver\ninterface Gi2\n\n\n"},
		{"exec prompt", "sw1>show version\ninterface V1\nsw1>show run\ninterface V2\n", []string{"show run"}, "\nsw1>show run\ninterface V2\n\n\n"},
		// The hostname is what gethostname finds, xr-1: the match starts
		// there and ends at the next "xr-1#", as in TTP.
		{"ios xr", "RP/0/RSP0/CPU0:xr-1#show int\ninterface Lo0\nRP/0/RSP0/CPU0:xr-1#show ver\nv\n", []string{"show int"}, "\nxr-1#show int\ninterface Lo0\nRP/0/RSP0/CPU0:\n"},
	} {
		got, ok, err := extractCommands(c.data, c.args, nil)
		if err != nil || !ok || got != c.want {
			t.Errorf("%s: extractCommands = %q, %v, %v; want %q", c.name, got, ok, err, c.want)
		}
	}
}
