package returners

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/sandbox"
)

func TestStrftime(t *testing.T) {
	loc := time.FixedZone("CST", -6*3600)
	tm := time.Date(2025, 11, 30, 3, 41, 1, 0, loc)
	// What Python's time.strftime writes for this time on macOS.
	got := Strftime("%a|%A|%b|%B|%c|%d|%e|%H|%I|%j|%m|%M|%p|%S|%U|%w|%W|%x|%X|%y|%Y|%Z|%z|%%|%D|%T|%F|%R|%h|%C|%G|%g|%V|%u|%k|%l|%Q|%", tm)
	want := "Sun|Sunday|Nov|November|Sun Nov 30 03:41:01 2025|30|30|03|03|334|11|41|AM|01|48|0|47|11/30/25|03:41:01|25|2025|CST|-0600|%|11/30/25|03:41:01|2025-11-30|03:41|Nov|20|2025|25|48|7| 3| 3|Q|%"
	if got != want {
		t.Errorf("Strftime\n got %q\nwant %q", got, want)
	}
	// Flags, modifiers and the BSD extensions, also as macOS writes them,
	// so CI (Linux) covers them too.
	got = Strftime("%-d|%_H|%0e|%Ey|%-z|%r|%v|%+|%Od|x%-", tm)
	want = "30| 3|30|25|-600|03:41:01 AM|30-Nov-2025|Sun Nov 30 03:41:01 CST 2025|30|x-"
	if got != want {
		t.Errorf("Strftime flags\n got %q\nwant %q", got, want)
	}
}

func TestPathJoin(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"out/", "r.txt", "out/r.txt"},
		{"out", "r.txt", "out/r.txt"},
		{"", "r.txt", "r.txt"},
		{"out/", "/abs/r.txt", "/abs/r.txt"},
	} {
		if got := PathJoin(c.a, c.b); got != c.want {
			t.Errorf("PathJoin(%q, %q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

func TestFile(t *testing.T) {
	t.Chdir(t.TempDir())
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	data := []interface{}{map[string]interface{}{"n": "it's", "v": 1}}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Text as it is, a non-string as Python's str(), {vars} filled.
	if err := File(sandbox.Policy{}, "text\n", map[string]interface{}{"url": "o/", "filename": "{h}.txt"}, FileOutput{Vars: map[string]interface{}{"h": "R1"}}); err != nil {
		t.Fatal(err)
	}
	if got := read("o/R1.txt"); got != "text\n" {
		t.Errorf("o/R1.txt = %q", got)
	}
	if err := File(sandbox.Policy{}, data, map[string]interface{}{"url": "o", "filename": "{nosuch}.txt"}, FileOutput{}); err != nil {
		t.Fatal(err)
	}
	if got, want := read("o/{nosuch}.txt"), `[{'n': "it's", 'v': 1}]`; got != want {
		t.Errorf("str() = %q, want %q", got, want)
	}

	// The default url and filename, prefixed by the output's name.
	if err := File(sandbox.Policy{}, "x", map[string]interface{}{}, FileOutput{Name: "out1", Now: now}); err != nil {
		t.Fatal(err)
	}
	if got := read(filepath.Join("Output", "out1_output_2026-01-02_03-04-05.txt")); got != "x" {
		t.Errorf("default file = %q", got)
	}
	// filename="" is prefixed too: "<name>_".
	if err := File(sandbox.Policy{}, "y", map[string]interface{}{"url": "o/", "filename": ""}, FileOutput{Name: "e"}); err != nil {
		t.Fatal(err)
	}
	if got := read("o/e_"); got != "y" {
		t.Errorf("o/e_ = %q", got)
	}

	// TTP's errors.
	if err := File(sandbox.Policy{}, "x", map[string]interface{}{}, FileOutput{Now: now}); err == nil || !strings.Contains(err.Error(), "TypeError") {
		t.Errorf("no name and no filename: err = %v, want TypeError", err)
	}
	if err := File(sandbox.Policy{}, "x", map[string]interface{}{"url": "a/b/", "filename": "r"}, FileOutput{}); err == nil {
		t.Error("url with a missing parent: want an error (os.mkdir)")
	}
}

func TestSyslog(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	port := conn.LocalAddr().(*net.UDPAddr).Port
	recv := func() []string {
		var msgs []string
		buf := make([]byte, 65536)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				return msgs
			}
			msgs = append(msgs, string(buf[:n]))
		}
	}
	data := []interface{}{map[string]interface{}{"g": []interface{}{
		map[string]interface{}{"d": "fo\u00e9 \"q\"", "mtu": 1500},
		map[string]interface{}{"mtu": 9000},
	}}}
	// The messages Python TTP sends for the same settings.
	cases := []struct {
		name string
		kw   map[string]interface{}
		want []string
	}{
		{"defaults", map[string]interface{}{"servers": "127.0.0.1", "port": port},
			[]string{`<622>{"g": [{"d": "fo\u00e9 \"q\"", "mtu": 1500}, {"mtu": 9000}]}`}},
		{"path", map[string]interface{}{"servers": "127.0.0.1", "port": port, "path": "g"},
			[]string{`<622>{"d": "fo\u00e9 \"q\"", "mtu": 1500}`, `<622>{"mtu": 9000}`}},
		{"iterate_false_facility_int", map[string]interface{}{"servers": []interface{}{"127.0.0.1"}, "port": port, "path": "g", "iterate": false, "facility": 23, "interval": 0},
			[]string{`<190>[{"d": "fo\u00e9 \"q\"", "mtu": 1500}, {"mtu": 9000}]`}},
		{"facility_name_port_text", map[string]interface{}{"servers": "127.0.0.1", "port": " " + strconv.Itoa(port), "facility": "local0", "path": "g"},
			[]string{`<134>{"d": "fo\u00e9 \"q\"", "mtu": 1500}`, `<134>{"mtu": 9000}`}},
		{"path_not_in_data", map[string]interface{}{"servers": "127.0.0.1", "port": port, "path": "g.mtu"},
			nil},
		{"facility_unknown_text", map[string]interface{}{"servers": "127.0.0.1", "port": port, "facility": "23"},
			nil},
		{"no_servers", map[string]interface{}{"port": port}, nil},
	}
	for _, c := range cases {
		if err := Syslog(sandbox.Policy{}, data, c.kw); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := recv(); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	for _, kw := range []map[string]interface{}{
		{"servers": "127.0.0.1", "port": "abc"},
		{"servers": "127.0.0.1", "port": port, "interval": "5"},
		{"servers": "127.0.0.1,127.0.0.1", "port": port},
	} {
		if err := Syslog(sandbox.Policy{}, data, kw); err == nil {
			t.Errorf("%v: want an error, as TTP raises", kw)
		}
	}
}

func TestPyInt(t *testing.T) {
	for s, want := range map[string]int{"514": 514, "5_14": 514, " +514\n": 514, "-5": -5, "0514": 514, "0_0": 0} {
		if got, err := pyInt(s); err != nil || got != want {
			t.Errorf("pyInt(%q) = %d, %v; want %d", s, got, err, want)
		}
	}
	// What Python's int() rejects.
	for _, s := range []string{"_514", "514_", "5__14", "", "1e3", "5.0", "0x10", "+_5", "- 5"} {
		if _, err := pyInt(s); err == nil {
			t.Errorf("pyInt(%q): want an error, as Python's int() raises ValueError", s)
		}
	}
}

// TestReturnersSandbox: an enabled policy refuses the file and syslog
// returners before they do anything.
func TestReturnersSandbox(t *testing.T) {
	t.Chdir(t.TempDir())
	on := sandbox.Policy{Enabled: true}
	if err := File(on, "x", map[string]interface{}{"url": "o/", "filename": "f.txt"}, FileOutput{}); !errors.Is(err, sandbox.ErrDisallowed) || !strings.Contains(err.Error(), `returner="file"`) {
		t.Errorf("File = %v", err)
	}
	if _, err := os.Stat("o"); err == nil {
		t.Error("File made the directory")
	}
	if err := Syslog(on, "x", map[string]interface{}{"servers": "127.0.0.1"}); !errors.Is(err, sandbox.ErrDisallowed) || !strings.Contains(err.Error(), `returner="syslog"`) {
		t.Errorf("Syslog = %v", err)
	}
}
