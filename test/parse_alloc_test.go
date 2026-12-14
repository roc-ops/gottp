package test

import (
	"errors"
	"fmt"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// The built-ins a macro could make a huge value with check its size
// before they make it (#929, #952 review): each fails the parse with
// ErrMemoryLimit while the heap has barely grown, under an explicit
// ParseMemory and under Sandbox's default per-parse budget
// (MacroLimits.ParseAlloc), and parses running side by side don't fail
// each other.

func pyMacro(body string) string {
	return "<macro>\ndef m(data):\n" + body + "\n    return data\n</macro>"
}

func jsMacro(body string) string {
	return "<macro language=\"js\">\nfunction m(data) { " + body + " return data; }\n</macro>"
}

func heapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// parsePeak parses tmpl's one-line input and returns the most the heap
// grew by while it ran, and the error.
func parsePeak(t *testing.T, tmpl string, opts *gottp.CompileOptions) (int64, error) {
	t.Helper()
	ct := compileT(t, tmpl+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", opts)
	runtime.GC()
	base := heapObjects()
	var peak atomic.Uint64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if h := heapObjects(); h > peak.Load() {
				peak.Store(h)
			}
			time.Sleep(200 * time.Microsecond)
		}
	}()
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	close(done)
	wg.Wait()
	return int64(peak.Load()) - int64(base), err
}

// builtinCases are the r952a review's rows: each value would take from
// several hundred MiB to GiBs.
var builtinCases = []struct{ name, tmpl, mention string }{
	{"py sorted", pyMacro("    data['n'] = len(sorted(range(50000000)))"), "sorted()"},
	{"py enumerate", pyMacro("    data['n'] = len(enumerate(range(20000000)))"), "enumerate()"},
	{"py zip", pyMacro("    data['n'] = len(zip(range(40000000), range(40000000)))"), "zip()"},
	{"py reversed", pyMacro("    data['n'] = len(reversed(range(80000000)))"), "reversed()"},
	{"py aliased join", pyMacro("    s = 'x' * 1000000\n    l = [s] * 800\n    j = ''.join\n    data['n'] = len(j(l))"), "join"},
	{"py getattr join", pyMacro("    s = 'x' * 1000000\n    l = [s] * 800\n    data['n'] = len(getattr('', 'join')(l))"), "join"},
	{"py format width", pyMacro("    data['n'] = len('{:>800000000}'.format(1))"), "str.format"},
	{"py percent width", pyMacro("    data['n'] = len('%800000000d' % 1)"), "%"},
	{"py split", pyMacro("    s = ' ' * 40000000\n    data['n'] = len(s.split(' '))"), "split"},
	{"js join", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(800).fill(s); data.n = a.join('').length;"), "join"},
	{"js string concat apply", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(1500).fill(s); data.n = ''.concat.apply('', a).length;"), "concat"},
	{"js replaceAll", jsMacro("var s = 'a'.repeat(6000); data.n = s.replaceAll('a', 'b'.repeat(200000)).length;"), "replaceAll"},
	{"js replace regexp", jsMacro("var s = 'a'.repeat(6000); data.n = s.replace(/a/g, 'b'.repeat(200000)).length;"), "replace"},
	// many matches: their count and length are found without a walk.
	{"js replace regexp many matches", jsMacro("var s = 'a'.repeat(12000); data.n = s.replace(/a/g, 'b'.repeat(100000)).length;"), "replace"},
	// A replacement's $< and $n are two chars each (goja has no named
	// groups in a replacement, and a $n past the groups is text), which
	// an empty match makes many copies of; a $n's group may be far
	// longer than its match (a lookahead's); a sticky pattern starts at
	// its lastIndex; an exec of the pattern's own, or a [Symbol.replace]
	// called directly, makes the matches (#952 review r952c M4, M5).
	{"js replaceAll '' $<", jsMacro("var s = 'x'.repeat(40000); data.n = s.replaceAll('', '$<'.repeat(15000)).length;"), "replaceAll"},
	{"js replace empty match $1", jsMacro("var s = 'x'.repeat(20000); data.n = s.replace(/(?:)/g, '$1'.repeat(30000)).length;"), "replace"},
	{"js replace lookahead group", jsMacro("var s = 'x'.repeat(1000); data.n = s.replace(/(?=(x+))/g, '$1'.repeat(2500)).length;"), "replace"},
	// A $` (or $') makes each match's size depend on where it is, so the
	// check walks the matches, and fails as soon as the count is over
	// the limit, not after the last one.
	{"js replace $` walks the matches", jsMacro("var s = 'x'.repeat(4000); data.n = s.replace(/x/g, '$\x60'.repeat(150)).length;"), "replace"},
	{"js replace sticky lastIndex", jsMacro("var s = 'a' + 'x'.repeat(300000); var re = /x+/y; re.lastIndex = 1; data.n = s.replace(re, '$&'.repeat(3000)).length;"), "replace"},
	{"js replace own exec", jsMacro("var big = 'x'.repeat(300000), s = 'q'.repeat(70000), re = /zz/g, k = 0; re.exec = function (t) { if (k++ < 1) { var m = [big]; m.index = 0; m.input = t; return m; } return null; }; data.n = s.replace(re, '$&'.repeat(4000)).length;"), "replace"},
	{"js Symbol.replace called", jsMacro("data.n = /x/g[Symbol.replace]('x'.repeat(3000), 'ab'.repeat(200000)).length;"), "Symbol.replace"},
	{"js Symbol.replace of a custom pattern", jsMacro("var o = {}; o[Symbol.replace] = function (s, r) { return RegExp.prototype[Symbol.replace].call(/x/g, s, r); }; data.n = 'x'.repeat(3000).replace(o, 'ab'.repeat(200000)).length;"), "replace"},
	{"js Uint8Array", jsMacro("data.n = new Uint8Array(1500000000).length;"), "Uint8Array"},
	{"js ArrayBuffer", jsMacro("data.n = new ArrayBuffer(1500000000).byteLength;"), "ArrayBuffer"},
	{"js spread keys", jsMacro("data.n = [...Array(50000000).keys()].length;"), "keys"},
	{"js array concat apply", jsMacro("var a = new Array(60000).fill(1); var b = new Array(800).fill(a); data.n = [].concat.apply([], b).length;"), "concat"},
	{"js JSON", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(800).fill(s); data.n = JSON.stringify(a).length;"), "stringify"},
	{"js padStart", jsMacro("data.n = 'a'.padStart(1500000000).length;"), "padStart"},
	{"js Array fill", jsMacro("data.n = Array(900000000).fill(0).length;"), "fill"},
	{"js flat", jsMacro("var a = new Array(60000).fill(1); var b = new Array(800).fill(a); data.n = b.flat().length;"), "flat"},
}

func TestParseAllocBuiltins(t *testing.T) {
	for _, limits := range []struct {
		name string
		opts *gottp.CompileOptions
	}{
		// The rows want the size check's error, not a timeout's: a long
		// Timeout and ParseTimeout keep a slow (race) build to the check.
		// ParseAlloc is Sandbox's default.
		{"ParseMemory 64 MiB", &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: 64 << 20, Timeout: 30 * time.Second, ParseTimeout: time.Minute}}},
		{"default Sandbox", &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{Timeout: 30 * time.Second, ParseTimeout: time.Minute}}},
	} {
		for _, tc := range builtinCases {
			t.Run(limits.name+"/"+tc.name, func(t *testing.T) {
				grew, err := parsePeak(t, tc.tmpl, limits.opts)
				if !errors.Is(err, gottp.ErrMemoryLimit) || !errors.Is(err, gottp.ErrSandbox) {
					t.Fatalf("error %v, want one matching ErrMemoryLimit and ErrSandbox", err)
				}
				if !strings.Contains(err.Error(), tc.mention) {
					t.Errorf("error %q doesn't name %q", err, tc.mention)
				}
				// Before the value is made: the heap grows by its inputs
				// (up to 60 MiB above) and little more.
				if grew > 200<<20 {
					t.Errorf("the heap grew by %d MiB before the error", grew>>20)
				}
			})
		}
	}
}

// A value made and dropped between two of the ParseMemory watcher's
// ticks is checked by its built-in all the same (#952 review M4).
func TestParseAllocOneOff(t *testing.T) {
	opts := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: 64 << 20}}
	for name, tmpl := range map[string]string{
		"ArrayBuffer": jsMacro("new ArrayBuffer(800000000); data.n = 1;"),
		"replaceAll":  jsMacro("var s = 'a'.repeat(60000); s.replaceAll('a', 'b'.repeat(10000)); data.n = 1;"),
		"py repeat":   pyMacro("    s = 'a' * 800000000\n    s = ''\n    data['n'] = 1"),
	} {
		t.Run(name, func(t *testing.T) {
			grew, err := parsePeak(t, tmpl, opts)
			if !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if grew > 200<<20 {
				t.Errorf("the heap grew by %d MiB before the error", grew>>20)
			}
		})
	}
}

// The same built-ins making ordinary values give the same results with
// and without Sandbox.
func TestParseAllocKeepsValues(t *testing.T) {
	py := pyMacro(`    l = sorted([3, 1, 2]) + list(reversed([1, 2])) + [i for i, _ in enumerate("ab")]
    z = [a + b for a, b in zip("ab", "cd")]
    j = "-".join
    s = getattr(",", "join")(["x", "y"]) + j(["p", "q"])
    f = "{:>5}|{:.2f}|%4d" % (7,) if False else "{:>5}|{:.2f}".format("a", 1.5) + ("%4d" % 7)
    d = {"k": 1}
    data["py"] = [l, z, s, f, "a b c".split(" "), "a\nb".splitlines(), list(d.items()), list(d.keys()), list(d.values())]`)
	js := jsMacro(`var a = [1, 2, 3];
data.js = [a.join("-"), "ab".concat("cd", 1), "aXbX".replaceAll("X", "$&$&"), "aXbX".replace(/X/g, function (m) { return m + "!"; }),
  [...a.keys()], [].concat.apply([], [[1], [2, 3]]), JSON.stringify({x: [1, "y"]}, null, 1), "5".padStart(3, "0"), "ab".repeat(2),
  Array(3).fill(0), [[1], [2, [3]]].flat(), Array.from("ab"), new Uint8Array(4).length, new ArrayBuffer(8).byteLength, "a,b".split(","),
  [3, 1].map(function (x) { return x * 2; }), [1, 2, 3].slice(1), Math.max.apply(null, a), [...("hé")], Array.from(a.entries())];`)
	var want string
	for _, tmpl := range []string{py, js} {
		tmpl += "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
		var first string
		for _, sandbox := range []bool{false, true} {
			ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatalf("sandbox %v: %v", sandbox, err)
			}
			got := toJSONString(t, res)
			if !sandbox {
				first = got
			} else if got != first {
				t.Errorf("Sandbox changed the results:\n%s\nwant\n%s", got, first)
			}
		}
		want += first
	}
	for _, part := range []string{`"1-2-3"`, `"abcd1"`, `"aXXbXX"`, `"aX!bX!"`, `"x,yp-q"`, `"    a|1.50   7"`, `[[0,1],[1,2],[2,3]]`} {
		if !strings.Contains(want, part) {
			t.Errorf("results %s don't hold %s", want, part)
		}
	}
}

// A replace gives the same result with and without Sandbox whatever
// makes its matches: a string, a regexp goja matches itself, or one it
// matches through the regexp's own exec, flags or properties, which the
// Sandbox replaces by a function of its own (#952 review r952c M4, M5).
func TestParseAllocReplaceKeepsValues(t *testing.T) {
	exprs := []string{
		`s.replace('b', '[$1|$<|$0|$&|$$|$]')`, `s.replaceAll('b', "$\x60|$'|$2")`, `s.replaceAll('', '.')`,
		`s.replace(/a(b)/g, '[$1|$&|$2|$10|$01|$<n>|$0|$$|$]')`, `s.replace(/a(?<n>b)/g, '[$<n>|$1]')`,
		`s.replace(/(?=(b+))/g, '[$1]')`, `s.replace(/(?:)/gu, '|')`, `s.replace(/b/g, "$\x60$'")`,
		`(function () { var r = /ab/y; r.lastIndex = 3; return s.replace(r, 'Z') + r.lastIndex; })()`,
		`(function () { var r = /ab/gy; r.lastIndex = 3; return s.replace(r, 'Z') + r.lastIndex; })()`,
		`(function () { var r = /a(b)/g; r.foo = 1; return s.replace(r, '[$1|$&|$2|$10|$0|$$|$]'); })()`,
		`(function () { var r = /a(b)/g; r.exec = function (t) { return RegExp.prototype.exec.call(this, t); }; return s.replace(r, '<$1$&>'); })()`,
		`(function () { var r = /a/g, k = 0; r.exec = function (t) { if (k++ < 2) { var m = ['ab', 'b']; m.index = 0; m.input = t; return m; } return null; }; return s.replace(r, '$1$&'); })()`,
		`(function () { var r = /b/g; Object.defineProperty(r, 'flags', {value: ''}); return s.replace(r, '$&$&'); })()`,
		`(function () { var r = /b/g; Object.defineProperty(r, 'global', {value: false}); return s.replace(r, "$\x60"); })()`,
		`(function () { var r = /(b)/g; r.foo = 1; return s.replace(r, function (m, g, i) { return g + i; }); })()`,
		`/b/g[Symbol.replace](s, '$&$&')`,
		`(function () { var o = {}; o[Symbol.replace] = function (t, r) { return typeof r + String(r); }; return s.replace(o, '$&'); })()`,
	}
	var b strings.Builder
	b.WriteString("var s = 'ab\\ncab\\uD83D\\uDE00cbb'.repeat(4); data.out = [];\n")
	for _, e := range exprs {
		fmt.Fprintf(&b, "try { data.out.push(String(%s)); } catch (e) { data.out.push('ERR ' + e); }\n", e)
	}
	tmpl := jsMacro(b.String()) + "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	var first []any
	for _, sandbox := range []bool{false, true} {
		ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("sandbox %v: %v", sandbox, err)
		}
		got := res.([]any)[0].(map[string]any)["i"].(map[string]any)["out"].([]any)
		if !sandbox {
			first = got
			continue
		}
		for i := range got {
			if fmt.Sprint(got[i]) != fmt.Sprint(first[i]) {
				t.Errorf("%s: Sandbox gives\n%v\nwant\n%v", exprs[i], got[i], first[i])
			}
		}
	}
	for i, v := range first {
		if strings.HasPrefix(fmt.Sprint(v), "ERR") {
			t.Errorf("%s: %v", exprs[i], v)
		}
	}
}

// Parses running side by side under the default Sandbox don't fail each
// other: each parse has its own budget (#952 review M2).
func TestParseAllocParallel(t *testing.T) {
	tmpl := pyMacro("    l = []\n    for i in range(30):\n        l.append('x' * 5000000)\n    data['n'] = len(l)") +
		"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: true})
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("parse failed: %v", err)
		}
	}
}

// The Python-style API's Sandbox bounds a <vars> or <lookup> body, and an
// AddLookup table, as CompileTemplateWithOptions' Sandbox does (#952
// review).
func TestParseAllocPythonAPIBodies(t *testing.T) {
	doubling := "a = \"x\"\n" + strings.Repeat("a = a + a\n", 60)
	for name, tmpl := range map[string]string{
		"vars":   "<vars>\n" + doubling + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>",
		"lookup": "<lookup name=\"l\" load=\"python\">\n" + doubling + "</lookup>\n<group name=\"i\">\ninterface {{ intf }}\n</group>",
	} {
		p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
		err := p.AddTemplate(tmpl)
		if !errors.Is(err, gottp.ErrMemoryLimit) || !strings.Contains(err.Error(), "MacroLimits.ParseAlloc") {
			t.Errorf("%s: AddTemplate = %v, want ErrMemoryLimit naming MacroLimits.ParseAlloc", name, err)
		}
	}
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	if err := p.AddTemplate("<group name=\"i\">\ninterface {{ intf }}\n</group>"); err != nil {
		t.Fatal(err)
	}
	err := p.AddLookup("l", &gottp.LookupOptions{TextData: doubling})
	if !errors.Is(err, gottp.ErrMemoryLimit) {
		t.Errorf("AddLookup = %v, want ErrMemoryLimit", err)
	}
	// Without Sandbox nothing is bounded, as in Python TTP; an ordinary
	// body loads either way.
	for _, sandbox := range []bool{false, true} {
		p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: sandbox})
		if err := p.AddTemplate("<vars>\na = 'x' * 3\n</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>"); err != nil {
			t.Errorf("sandbox %v: %v", sandbox, err)
		}
	}
}

// A value grown a little at a time doesn't run out of the budget: these
// valid parses pass under the Sandbox, with the results they have
// without it, while a value that doubles still fails (#952 reviews
// r952b M2, r952c M1). An in-place list += or extend costs its growth;
// a str + costs its whole size, and the budget, once spent, is re-based
// on the live heap. The Sandbox runs with a 16 MiB budget, which the
// str rows' + spend five times over (out grows past 64 KiB to 100 KiB,
// by 33 bytes a step); 3000 lines keep their copying (some 150 MB,
// quadratic in the lines) quick under -race.
func TestParseAllocGrowsInSteps(t *testing.T) {
	section := func(lines int) string {
		var b strings.Builder
		b.WriteString("section A\n")
		for i := 0; i < lines; i++ {
			fmt.Fprintf(&b, " set item-%06d value 192.0.2.%d\n", i, i%250)
		}
		return b.String()
	}
	grp := "\n<group name=\"sec\" macro=\"m\">\nsection {{ name }}\n {{ cfg | _line_ | joinmatches }}\n</group>"
	loop := func(init, step string) string {
		return pyMacro("    out = "+init+"\n    for l in data.pop('cfg').splitlines():\n        "+step+"\n    data['n'] = len(out)") + grp
	}
	for _, tc := range []struct {
		name, tmpl string
		lines      int
		want       int
	}{
		{"list += [l.strip()]", loop("[]", "out += [l.strip()]"), 10000, 10000},
		{"list += [x]", loop("[]", "out += [l]"), 50000, 50000},
		{"str += line", loop("''", "out += l.strip() + '\\n'"), 3000, 100680},
		{"list.extend", loop("[]", "out.extend([l, l])"), 50000, 100000},
		{"str = str + line", loop("''", "out = out + l + '\\n'"), 3000, 100680},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := gottp.Inputs{"Default_Input": section(tc.lines)}
			var first string
			for _, sandbox := range []bool{false, true} {
				opts := &gottp.CompileOptions{Sandbox: sandbox}
				if sandbox {
					opts.MacroLimits = &gottp.MacroLimits{ParseAlloc: 16 << 20}
				}
				ct := compileT(t, tc.tmpl, opts)
				res, err := ct.Parse(in, nil, nil)
				if err != nil {
					t.Fatalf("sandbox %v: %v", sandbox, err)
				}
				got := toJSONString(t, res)
				if !sandbox {
					first = got
				} else if got != first {
					t.Errorf("Sandbox changed the results:\n%s\nwant\n%s", got, first)
				}
			}
			if !strings.Contains(first, fmt.Sprintf(`"n":%d`, tc.want)) {
				t.Errorf("results %s, want n %d", first, tc.want)
			}
		})
	}
	for name, body := range map[string]string{
		"s += s":      "    s = 'x'\n    for i in range(40):\n        s += s\n    data['n'] = len(s)",
		"s = s + s":   "    s = 'x'\n    for i in range(40):\n        s = s + s\n    data['n'] = len(s)",
		"l += l":      "    l = [1]\n    for i in range(40):\n        l += l\n    data['n'] = len(l)",
		"l.extend(l)": "    l = [1]\n    for i in range(40):\n        l.extend(l)\n    data['n'] = len(l)",
	} {
		t.Run("doubling "+name, func(t *testing.T) {
			grew, err := parsePeak(t, pyMacro(body), &gottp.CompileOptions{Sandbox: true})
			if !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if grew > 1536<<20 {
				t.Errorf("the heap grew by %d MiB before the error", grew>>20)
			}
		})
	}
}

// The same in a <vars> body under the Python-style API's Sandbox.
func TestParseAllocVarsGrowInSteps(t *testing.T) {
	var body strings.Builder
	body.WriteString("a = ''\n")
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&body, "a += 'set item-%06d value 192.0.2.%d and some more text here\\n'\n", i, i%250)
	}
	grp := "\n<group name=\"i\">\ninterface {{ intf }}\n</group>"
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	if err := p.AddTemplate("<vars>\n" + body.String() + "</vars>" + grp); err != nil {
		t.Errorf("a <vars> body grown a line at a time: %v", err)
	}
	p = gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	err := p.AddTemplate("<vars>\na = 'x'\n" + strings.Repeat("a += a\n", 60) + "</vars>" + grp)
	if !errors.Is(err, gottp.ErrMemoryLimit) {
		t.Errorf("a <vars> body doubling a += a: %v, want ErrMemoryLimit", err)
	}
}
