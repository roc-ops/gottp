package macro

import (
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
	"go.starlark.net/starlark"
)

func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// A kept copy's charge is near what it takes (#952 review r952d M2): an
// undercount lets the kept copies pass the budget by as much before a
// rebase finds them, and an overcount fails a parse that fits. Each
// charge must be within 0.75 to 1.35 times the value's measured size,
// or 0.9 to 1.1 where it counts the value's exact units (text: #952
// review r952f): a meter with a budget of the lower times it (past the
// live heap) fails the check, and one of the upper passes.
func TestMemChargeNearSize(t *testing.T) {
	method := func(name string) func(*starlark.Thread, starlark.StringDict) error {
		return func(th *starlark.Thread, g starlark.StringDict) error {
			return memMethodCheck(th, g["a"], name, nil, 0)
		}
	}
	// A non-ASCII string's slice, made by runeSlice as a macro's x[i:j:k]
	// is (plain Starlark slices bytes).
	slice := func(lo, hi, step starlark.Value) func(*starlark.Thread, starlark.StringDict) (starlark.Value, error) {
		return func(th *starlark.Thread, g starlark.StringDict) (starlark.Value, error) {
			return runeSlice(th, string(g["a"].(starlark.String)), lo, hi, step)
		}
	}
	checked := func(make func(*starlark.Thread, starlark.StringDict) (starlark.Value, error)) func(*starlark.Thread, starlark.StringDict) error {
		return func(th *starlark.Thread, g starlark.StringDict) error {
			v, err := make(th, g)
			runtime.KeepAlive(v)
			return err
		}
	}
	codepoints := func(name string, sep starlark.Value) func(*starlark.Thread, starlark.StringDict) error {
		return func(th *starlark.Thread, g starlark.StringDict) error {
			it := memResult(th, g["a"], name, g["e"])
			if sep != nil {
				return memMethodCheck(th, sep, "join", starlark.Tuple{it}, 0)
			}
			return ctorCheck(th, "list", starlark.Tuple{it}, 0)
		}
	}
	none, one, two, back := starlark.None, starlark.MakeInt(1), starlark.MakeInt(2), starlark.MakeInt(-1)
	for _, tc := range []struct {
		name, setup, expr string
		check             func(*starlark.Thread, starlark.StringDict) error
		// make makes the value, when expr can't (a slice by characters).
		make func(*starlark.Thread, starlark.StringDict) (starlark.Value, error)
	}{
		{"dict(d) 1000000", "d = {i: i for i in range(1000000)}", "dict(d)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "dict", starlark.Tuple{g["d"]}, 0)
		}, nil},
		{"dict(d) 100000", "d = {i: i for i in range(100000)}", "dict(d)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "dict", starlark.Tuple{g["d"]}, 0)
		}, nil},
		{"set(l) 1000000", "l = list(range(1000000))", "set(l)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "set", starlark.Tuple{g["l"]}, 0)
		}, nil},
		{"list(a.elems())", "a = 'x' * 1000000\ne = a.elems()", "list(e)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "list", starlark.Tuple{g["e"]}, 0)
		}, nil},
		{"list(a.codepoints())", "a = 'x' * 1000000\ne = a.codepoints()", "list(e)", func(th *starlark.Thread, g starlark.StringDict) error {
			it := memResult(th, g["a"], "codepoints", g["e"])
			return ctorCheck(th, "list", starlark.Tuple{it}, 0)
		}, nil},
		{"list(l)", "l = list(range(1000000))", "list(l)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "list", starlark.Tuple{g["l"]}, 0)
		}, nil},
		{"d.items()", "d = {i: i for i in range(1000000)}", "d.items()", func(th *starlark.Thread, g starlark.StringDict) error {
			return memMethodCheck(th, g["d"], "items", nil, 0)
		}, nil},
		{"s.union([])", "s = set(range(1000000))", "s.union([])", func(th *starlark.Thread, g starlark.StringDict) error {
			return memMethodCheck(th, g["s"], "union", starlark.Tuple{starlark.NewList(nil)}, 0)
		}, nil},
		// Non-ASCII text at its real size (#952 review r952e M4).
		{"é upper", "a = 'é' * 3000000", "a.upper()", method("upper"), nil},
		{"É lower", "a = 'É' * 3000000", "a.lower()", method("lower"), nil},
		{"éa ascii+uni upper", "a = 'a' * 6000000 + 'é'", "a.upper()", method("upper"), nil},
		{"é b title", "a = 'é b ' * 1000000", "a.title()", method("title"), nil},
		{"é capitalize", "a = 'é' * 3000000", "a.capitalize()", method("capitalize"), nil},
		{"list(cjk.codepoints())", "a = '中' * 1000000\ne = a.codepoints()", "list(e)", codepoints("codepoints", nil), nil},
		{"list(cjk.codepoint_ords())", "a = '中' * 1000000\ne = a.codepoint_ords()", "list(e)", codepoints("codepoint_ords", nil), nil},
		{"'-'.join(cjk.codepoints())", "a = '中' * 3000000\ne = a.codepoints()", "'-'.join(e)", codepoints("codepoints", starlark.String("-")), nil},
		{"é[1:]", "a = 'é' * 3000000", "", checked(slice(one, none, none)), slice(one, none, none)},
		{"é[::-1]", "a = 'é' * 3000000", "", checked(slice(none, none, back)), slice(none, none, back)},
		{"cjk[1:]", "a = '中' * 3000000", "", checked(slice(one, none, none)), slice(one, none, none)},
		{"cjk[::2]", "a = '中' * 3000000", "", checked(slice(none, none, two)), slice(none, none, two)},
		{"cjk+ascii[::-1]", "a = '中a' * 2000000", "", checked(slice(none, none, back)), slice(none, none, back)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := &starlark.Thread{}
			expr := tc.expr
			if expr == "" {
				expr = "None"
			}
			g, err := starlark.ExecFileOptions(fileOptions, th, "x.star", tc.setup+"\ndef f(): return "+expr, nil)
			if err != nil {
				t.Fatal(err)
			}
			before := liveHeap()
			var v starlark.Value
			if tc.make != nil {
				v, err = tc.make(th, g)
			} else {
				v, err = starlark.Call(th, g["f"], nil, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			size := liveHeap() - before
			runtime.KeepAlive(v)
			v = nil
			for _, f := range nearBounds(strings.ContainsAny(tc.name, "éÉ") || strings.Contains(tc.name, "cjk")) {
				base := liveHeap()
				alloc := base + int64(f*float64(size))
				m := memlimit.Start(alloc, 0, nil)
				// Fill the count to the budget, so the check rebases.
				if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
					t.Fatal(err)
				}
				setMemory(th, m, "m")
				err := tc.check(th, g)
				setMemory(th, nil, "")
				if f < 1 && err == nil {
					t.Errorf("budget %.2f of its %d bytes: passed, want an undercount to fail", f, size)
				}
				if f > 1 && err != nil {
					t.Errorf("budget %.2f of its %d bytes: %v, want an overcount to pass", f, size, err)
				}
			}
			runtime.KeepAlive(g)
		})
	}
}

// nearBounds are the budgets, in times a value's measured size, that its
// charge must fail and pass: tighter for a charge of exact units.
func nearBounds(exact bool) []float64 {
	if exact {
		return []float64{0.9, 1.1}
	}
	return []float64{0.75, 1.35}
}

// The same for the JavaScript built-ins' charges.
func TestJSMemChargeNearSize(t *testing.T) {
	if raceEnabled {
		// Its sizes don't depend on the race detector, which makes its
		// 300k-item JavaScript values take about 15 minutes (#952 r952e).
		t.Skip("unit sizes; runs without -race")
	}
	// Each expression's run makes only the values it reads (and theirs):
	// the whole setup, made three times for each, took most of the
	// macro package's time (#952 r12).
	type val struct {
		name, code string
		deps       []string
	}
	vals := []val{
		{"a", "var N = 300000; var a = []; for (var i = 0; i < N; i++) a.push(i);", nil},
		{"pairs", "var pairs = a.map(function (i) { return [i, i]; });", []string{"a"}},
		{"o", "var o = {}; for (var i = 0; i < 300000; i++) o['k' + i] = i;", nil},
		{"m", "var m = new Map(pairs);", []string{"pairs"}},
		{"st", "var st = new Set(a);", []string{"a"}},
		{"js", "var js = JSON.stringify(o);", []string{"o"}},
		{"ja", "var ja = JSON.stringify(a);", []string{"a"}},
		// JSON whose strings hold commas and colons (#952 review r952e M2).
		{"jc", "var jc = JSON.stringify('a,'.repeat(3000000));", nil},
		{"jt", "var jt = JSON.stringify(a.map(function () { return '12:34:56 up 3 days, 4:05, 2 users'; }));", []string{"a"}},
		{"jm", "var jm = JSON.stringify(a.map(function (i) { return '00:00:5e:00:' + (i >> 8 & 255).toString(16) + ':' + (i & 255).toString(16); }));", []string{"a"}},
		// Text that isn't ASCII (#952 review r952e M4).
		{"fdfa", "var fdfa = '\\ufdfa'.repeat(150000);", nil},
		{"fb2c", "var fb2c = '\\ufb2c'.repeat(1000000);", nil},
		{"hangul", "var hangul = '\\uac01'.repeat(1000000);", nil},
		{"nf", "var nf = '\\u00e9x'.repeat(1000000);", nil},
		{"lat", "var lat = '\\u00e9a'.repeat(1000000);", nil},
		{"cjk", "var cjk = '\\u4e2d'.repeat(1000000);", nil},
	}
	word := regexp.MustCompile(`[A-Za-z_]\w*`)
	setupFor := func(expr string) string {
		need := map[string]bool{}
		var add func(string)
		add = func(n string) {
			for _, v := range vals {
				if v.name == n && !need[n] {
					need[n] = true
					for _, d := range v.deps {
						add(d)
					}
				}
			}
		}
		for _, w := range word.FindAllString(expr, -1) {
			add(w)
		}
		code := "var keep;"
		for _, v := range vals {
			if need[v.name] {
				code += " " + v.code
			}
		}
		return code
	}
	// These iterate an array, which first asks that its spread (640
	// bytes an item, growth's garbage included) fits: more than half
	// again their size leaves, so only the undercount is tested (#959).
	iterated := map[string]bool{"new Map(pairs)": true, "new Set(a)": true, "Object.fromEntries(pairs)": true}
	// A Set's spread is counted a batch at a time as its iterator makes
	// it, so an undercount of it passes by the eighth of the budget a
	// rebase allows, which is more than it: only the overcount is tested.
	batched := map[string]bool{"[...st]": true}
	for _, expr := range []string{
		"new Map(pairs)", "new Set(a)", "Object.fromEntries(pairs)", "Object.assign({}, o)",
		"Object.keys(o)", "Object.entries(o)", "[...m]", "JSON.parse(js)", "JSON.parse(ja)",
		// A Map's or Set's: its new copy, not its iteration (#952 review r952e M1).
		"new Map(m)", "new Set(st)", "Object.fromEntries(m)", "Array.from(m)", "[...st]",
		"JSON.parse(jc)", "JSON.parse(jt)", "JSON.parse(jm)",
		"nf.normalize('NFD')", "nf.normalize('NFKD')", "nf.normalize()",
		"fdfa.normalize('NFKC')", "fdfa.normalize('NFKD')", "fb2c.normalize()", "fb2c.normalize('NFD')", "hangul.normalize('NFD')", "hangul.normalize('NFKD')",
		"encodeURIComponent(lat)", "encodeURI(lat)", "escape(lat)", "encodeURIComponent(cjk)", "escape(cjk)",
	} {
		setup := setupFor(expr)
		t.Run(expr, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			before := liveHeap()
			if _, err := vm.RunString("keep = " + expr); err != nil {
				t.Fatal(err)
			}
			size := liveHeap() - before
			if _, err := vm.RunString("keep = null"); err != nil {
				t.Fatal(err)
			}
			exact := false
			for _, w := range []string{"normalize", "encodeURI", "escape(", "JSON.parse"} {
				exact = exact || strings.Contains(expr, w)
			}
			for _, f := range nearBounds(exact) {
				vm := goja.New()
				if _, err := vm.RunString(setup); err != nil {
					t.Fatal(err)
				}
				alloc := liveHeap() + int64(f*float64(size))
				m := memlimit.Start(alloc, 0, nil)
				if err := jsMemoryChecks(vm, m, "m"); err != nil {
					t.Fatal(err)
				}
				if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
					t.Fatal(err)
				}
				_, err := vm.RunString("keep = " + expr)
				if f < 1 && err == nil && !batched[expr] {
					t.Errorf("budget %.2f of its %d bytes: passed, want an undercount to fail", f, size)
				}
				if f > 1 && err != nil && !iterated[expr] {
					t.Errorf("budget %.2f of its %d bytes: %v, want an overcount to pass", f, size, err)
				}
				runtime.KeepAlive(vm)
			}
			runtime.KeepAlive(vm)
		})
	}
}

// Iterating a Map or Set keeps nothing, so it fails no budget (#952
// review r952e M1): a for-of loop over a Map far bigger, item by item,
// than what is left passes, but a spread of it, which keeps every item,
// fails.
func TestJSMapIterationKeepsNothing(t *testing.T) {
	const setup = "var m = new Map(); var st = new Set(); for (var i = 0; i < 500000; i++) { m.set(i, i); st.add(i); } var keep;"
	for _, tc := range []struct {
		expr string
		pass bool
	}{
		{"var n = 0; for (var e of m) n++; n", true},
		{"var n = 0; for (var e of m.keys()) n++; for (var e of m.values()) n++; for (var e of m.entries()) n++; n", true},
		{"var n = 0; m.forEach(function () { n++; }); n", true},
		{"var n = 0; for (var e of st) n++; for (var e of st.entries()) n++; n", true},
		{"keep = [...m]", false},
		{"keep = Array.from(m)", false},
		{"keep = [...st.entries()]", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			alloc := liveHeap() + 16<<20
			m := memlimit.Start(alloc, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
				t.Fatal(err)
			}
			_, err := vm.RunString(tc.expr)
			if tc.pass && err != nil {
				t.Errorf("%v, want it to pass", err)
			}
			if !tc.pass && err == nil {
				t.Errorf("passed, want it to fail")
			}
			runtime.KeepAlive(vm)
		})
	}
}

// A non-ASCII string's lower() when it is all lower case is the string
// itself (Go's strings.Map), so it makes nothing to check (#952 review
// r952e M4); caseSize sizes the rest by their characters.
func TestCaseSize(t *testing.T) {
	for _, tc := range []struct {
		s, name string
		size    int64
		changed bool
	}{
		{"é" + "abc", "lower", 5 + 4, false},
		{"é" + "abc", "upper", 5 + 4, true},
		{"É", "lower", 2 + 4, true},
		{"中", "upper", 3 + 4, false},
		{"\xff", "lower", 1 + 4, true}, // a bad byte: U+FFFD's 3 bytes, in len+4
		{"ǆ", "title", 2, true},
		{"ⱥ", "upper", 3 + 4, true},      // U+2C65 (3 bytes) is U+023A (2) in upper case
		{"ȿȿȿȿȿ", "upper", 2 * 15, true}, // U+023F (2 bytes) is U+2C7E (3): past len+4
	} {
		size, changed := caseSize(tc.s, tc.name)
		if size != tc.size || changed != tc.changed {
			t.Errorf("caseSize(%q, %s) = %d, %v, want %d, %v", tc.s, tc.name, size, changed, tc.size, tc.changed)
		}
	}
	th := &starlark.Thread{}
	m := memlimit.Start(liveHeap()+1<<20, 0, nil)
	setMemory(th, m, "m")
	defer setMemory(th, nil, "")
	if err := memMethodCheck(th, starlark.String(strings.Repeat("é", 3000000)), "lower", nil, 0); err != nil {
		t.Errorf("lower() of a lower-case string: %v, want nothing checked", err)
	}
	if err := ctorCheck(th, "bytes", starlark.Tuple{starlark.String(strings.Repeat("é", 3000000))}, 0); err != nil {
		t.Errorf("bytes() of a str: %v, want nothing checked (it is the str's text)", err)
	}
}

// textWidth reads a goja string as the regexp it replaces did (#952 CI:
// a regexp walk of a long string was most of a Sandbox call's time): 1
// for all ASCII, else 2. jsonCost reads a JSON text's structure outside
// its strings only (#952 review r952e M2): a string's commas, colons,
// brackets and escaped quotes make nothing (#952 review r952f M2).
func TestJSTextScan(t *testing.T) {
	vm := goja.New()
	for _, tc := range []struct {
		src         string
		width, cost int64
	}{
		{`""`, 1, 0},
		{`"a,b,,c"`, 1, 0},
		{`"é,a"`, 2, 0},
		{`"é".slice(1) + ",,"`, 1, 0},
		{`"aĀ".slice(0, 1)`, 1, 0},
		{`"x".repeat(100000) + "\uffff"`, 2, 0},
		{`'12345'`, 1, 16},
		{`'-256'`, 1, 0},
		{`'255'`, 1, 0},
		{`'256'`, 1, 16},
		{`'-0'`, 1, 0},
		{`'1e2'`, 1, 0},
		{`'2.5'`, 1, 16},
		{`'[true, false, null]'`, 1, 592 + 64},
		{`'"x"'`, 1, 16},
		// An object: its own 208, its key slice and map group.
		{`'{"a": 1, "b": [2, 3]}'`, 1, 208 + 32 + 288 + 592 + 32},
		{`'["a,b", "c:d", "e\\"f,", "g\\\\", 1]'`, 1, 592 + 128 + 4*32},
		{`'{"é,": "x:y", "k": "\\u00e9,"}'`, 2, 208 + 32 + 288 + 16 + 32 + 40},
		{`'["[{]}", "\\"]["]'`, 1, 592 + 32 + 32 + 32},
		{`JSON.stringify("a,".repeat(1000))`, 1, 16 + 2048},
	} {
		v, err := vm.RunString(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if w := textWidth(v); w != tc.width {
			t.Errorf("width of %s = %d, want %d", tc.src, w, tc.width)
		}
		if got := jsonCost(v); got != tc.cost {
			t.Errorf("jsonCost of %s (%s) = %d, want %d", tc.src, v, got, tc.cost)
		}
	}
}

// runeSlice walks s for x[i:j:k] by characters, as []rune(s) sliced did
// before it (#952 review r952e M4), bad bytes and all.
func TestRuneSliceMatchesRunes(t *testing.T) {
	idx := []starlark.Value{starlark.None, starlark.MakeInt(0), starlark.MakeInt(1), starlark.MakeInt(-1),
		starlark.MakeInt(-3), starlark.MakeInt(2), starlark.MakeInt(5), starlark.MakeInt(100)}
	steps := []starlark.Value{starlark.None, starlark.MakeInt(1), starlark.MakeInt(2), starlark.MakeInt(-1), starlark.MakeInt(-2), starlark.MakeInt(3)}
	for _, s := range []string{"é", "aé中b", "中\xe4\xb8a\xffé", "\xe4中\xe4", "ab\xc3", "日本語のテキスト"} {
		r := []rune(s)
		for _, lo := range idx {
			for _, hi := range idx {
				for _, step := range steps {
					got, err := runeSlice(nil, s, lo, hi, step)
					if err != nil {
						t.Fatal(err)
					}
					start, end, st, err := sliceIndices(lo, hi, step, len(r))
					if err != nil {
						t.Fatal(err)
					}
					var want []rune
					if st > 0 {
						for i := start; i < end; i += st {
							want = append(want, r[i])
						}
					} else {
						for i := start; i > end; i += st {
							want = append(want, r[i])
						}
					}
					if string(got.(starlark.String)) != string(want) {
						t.Errorf("%q[%v:%v:%v] = %q, want %q", s, lo, hi, step, got, string(want))
					}
				}
			}
		}
	}
}
