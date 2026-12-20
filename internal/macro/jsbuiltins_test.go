package macro

import (
	"regexp"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// TestJSBuiltinsPatched: the guards found goja's built-in templates
// and its native functions' layout; without them the runtime regexp,
// flat and JSON.parse guards would be missing.
func TestJSBuiltinsPatched(t *testing.T) {
	if !jsBuiltins.patched {
		t.Fatal("goja's built-ins weren't patched")
	}
	if l := jsNativeFuncLayout(); !l.found || l.ctor == nil {
		t.Fatal("goja's native constructor field wasn't found")
	}
}

// jsLog runs script, which returns a string, in a plain VM or a
// guarded one, and returns its result or error.
func jsLog(t *testing.T, script string, guarded, sandbox bool) string {
	t.Helper()
	vm := goja.New()
	if guarded {
		g := newJSGuard(vm, sandbox)
		defer g.release()
		v, err := g.run(script)
		if err != nil {
			return "error: " + err.Error()
		}
		return v.String()
	}
	v, err := vm.RunString(script)
	if err != nil {
		return "error: " + err.Error()
	}
	return v.String()
}

// jsLogPrelude logs reads and calls: L(...) appends to log, spy(name,
// value) is an object whose toString and valueOf log.
const jsLogPrelude = `
var log = [];
function L() { log.push(Array.prototype.join.call(arguments, ' ')); }
function spy(name, v) { return { toString: function () { L(name, 'toString'); return v; }, valueOf: function () { L(name, 'valueOf'); return v; } }; }
function T(f) { try { L('=', String(f())); } catch (e) { L('!', e && e.name, e && e.message); } }
`

// jsAddr is a Go address in goja's messages.
var jsAddr = regexp.MustCompile(`0x[0-9a-f]+`)

// TestJSBuiltinsExact: the guarded built-ins read, call and return
// what goja's do, for patterns and values within the limits.
func TestJSBuiltinsExact(t *testing.T) {
	cases := []string{
		// RegExp called and constructed.
		`T(function () { return new RegExp(spy('p', 'a+'), spy('f', 'g')); });`,
		`T(function () { return RegExp(spy('p', 'a+')); });`,
		`T(function () { return new RegExp('a', 'gg'); });`,
		`T(function () { return new RegExp(Symbol('s')); });`,
		`T(function () { return new RegExp('a', Symbol('s')); });`,
		`T(function () { return new RegExp(/x/g).flags + new RegExp(/x/g, 'i').flags; });`,
		`T(function () { var r = /x/; return RegExp(r) === r; });`,
		`T(function () { var r = /x/g; return RegExp(r, 'i') === r; });`,
		`T(function () { return new RegExp(undefined) + RegExp(null) + RegExp(); });`,
		`T(function () { return new RegExp(12); });`,
		`var like = { get source() { L('source'); return 'b'; }, get flags() { L('flags'); return 'y'; } };
		 Object.defineProperty(like, Symbol.match, { get: function () { L('match'); return true; } });
		 T(function () { return new RegExp(like); });
		 T(function () { return new RegExp(like, 'g'); });
		 T(function () { return RegExp(like); });
		 like.constructor = RegExp; T(function () { return RegExp(like) === like; });
		 T(function () { return RegExp(like, 'i') === like; });`,
		`var like = { source: { toString: function () { L('src'); return 'c'; } }, flags: undefined, constructor: RegExp };
		 like[Symbol.match] = 1; T(function () { return RegExp(like) === like; }); T(function () { return new RegExp(like); });`,
		`T(function () { return new RegExp({ [Symbol.match]: true }, 'g'); });`,
		`T(function () { return new RegExp({ [Symbol.match]: true, source: null, flags: null }); });`,
		`T(function () { return RegExp({ [Symbol.match]: true, source: 'a', flags: 'g' }).flags; });`,
		`var r = /q/; r[Symbol.match] = false; T(function () { return new RegExp(r); });`,
		`T(function () { return new RegExp({ [Symbol.match]: true, source: Symbol('s') }); });`,
		`function F() {} F.prototype = { x: 1 };
		 T(function () { var r = Reflect.construct(RegExp, ['a'], F); return Object.getPrototypeOf(r) === F.prototype; });
		 var P = new Proxy(F, { get: function (o, k) { L('get', String(k)); return o[k]; } });
		 T(function () { return Reflect.construct(RegExp, [spy('p', 'a')], P).source; });`,
		`class R extends RegExp { constructor(p) { super(p); this.k = 1; } }
		 T(function () { var r = new R(spy('p', 'z')); return (r instanceof R) + r.source + r.k + r.test('z'); });`,
		`T(function () { return RegExp.prototype.constructor === RegExp && /a/.constructor === RegExp; });`,
		`T(function () { return typeof RegExp + RegExp.length + RegExp.name + String(RegExp.prototype.exec === /a/.exec); });`,
		`T(function () { return RegExp.call(null, 'a').source; });`,
		`T(function () { return new (RegExp.bind(null, 'k'))().source; });`,
		// compile.
		`T(function () { var r = /x/; return r.compile(spy('p', 'b'), spy('f', 'g')) === r && r.source + r.flags; });`,
		`T(function () { var r = /x/; r.compile(/y/i); return r.source + r.flags; });`,
		`T(function () { var r = /x/; return r.compile(/y/i, 'g'); });`,
		`T(function () { return RegExp.prototype.compile.call({}, 'a'); });`,
		`T(function () { var r = /x/; return r.compile().source; });`,
		// match, search, matchAll.
		`T(function () { return 'xay'.match(spy('p', 'a')); });`,
		`T(function () { return 'xay'.search(spy('p', 'a')); });`,
		`T(function () { return 'xay'.match(); });`,
		`T(function () { return 'xay'.match(null); });`,
		`T(function () { return 'x1y'.match(1) + 'x1y'.search(1); });`,
		`T(function () { return 'xay'.match(/a/g) + 'xay'.search(/y/); });`,
		`T(function () { return 'xay'.match({ [Symbol.match]: function (s) { L('m', s); return 7; } }); });`,
		`T(function () { return 'xay'.search({ [Symbol.search]: function (s) { L('s', s); return 8; } }); });`,
		`T(function () { return 'xay'.match({ [Symbol.match]: 5 }); });`,
		`T(function () { return 'xay'.search({ [Symbol.search]: 'q' }); });`,
		`T(function () { return 'xay'.match({ [Symbol.match]: null, toString: function () { return 'y'; } }); });`,
		`T(function () { return 'xay'.match(Symbol('s')); });`,
		`T(function () { return String.prototype.match.call(null, 'a'); });`,
		`T(function () { return String.prototype.match.call(undefined, 'a'); });`,
		`T(function () { return String.prototype.match.call(Symbol('t'), 'a'); });`,
		`T(function () { return String.prototype.search.call(spy('this', 'xa'), spy('p', 'a')); });`,
		`T(function () { return String.prototype.match.call(12345, 3); });`,
		`T(function () { return [...'aXa'.matchAll(spy('p', 'a'))].length; });`,
		`T(function () { return [...'aXa'.matchAll(/a/g)].length; });`,
		`T(function () { return 'aXa'.matchAll(/a/); });`,
		`T(function () { return 'aXa'.matchAll({ [Symbol.match]: true, flags: 'i', [Symbol.matchAll]: function () { L('ma'); return 3; } }); });`,
		`T(function () { return 'aXa'.matchAll({ [Symbol.match]: true, flags: undefined }); });`,
		`T(function () { return 'aXa'.matchAll({ [Symbol.matchAll]: function (s) { L('ma', s); return 4; } }); });`,
		`T(function () { return 'aXa'.matchAll({ [Symbol.matchAll]: 4 }); });`,
		`T(function () { return 'aXa'.matchAll(); });`,
		`T(function () { return String.prototype.matchAll.call(null, 'a'); });`,
		`var d = Object.getOwnPropertyDescriptor(String.prototype, 'match'); T(function () { return d.writable + String(d.enumerable) + d.configurable + String.prototype.match.length + String.prototype.match.name; });`,
		`T(function () { return 'x.y'.replace('.', '-') + 'x.y'.split(/\./).join() + 'a-a'.replaceAll('a', 'b'); });`,
		// flat.
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat()); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(spy('d', 2))); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat('2')); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(Infinity)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(-Infinity)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(null)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(true)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(undefined)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(NaN)); });`,
		`T(function () { return JSON.stringify([1, [2, [3, [4]]]].flat(2.9)); });`,
		`T(function () { return [1].flat(Symbol('s')); });`,
		`T(function () { return [1].flat(1n); });`,
		`T(function () { return [1].flat({ valueOf: function () { return Symbol('s'); } }); });`,
		`T(function () { return [1].flat(Object.create(null)); });`,
		`T(function () { return JSON.stringify([[1], [[2]]].flat({ valueOf: function () { L('v'); return Infinity; }, toString: function () { L('ts'); return '1'; } })); });`,
		`var o = { get length() { L('length'); return 2; }, get 0() { L('0'); return [1, [2]]; }, get 1() { L('1'); return 3; } };
		 T(function () { return JSON.stringify(Array.prototype.flat.call(o, Infinity)); });
		 T(function () { return JSON.stringify(Array.prototype.flat.call(o)); });`,
		`T(function () { return Array.prototype.flat.call(null); });`,
		`T(function () { return JSON.stringify(Array.prototype.flat.call('ab', 3)); });`,
		`class A extends Array {} T(function () { var r = A.from([[1], 2]).flat(Infinity); return (r instanceof A) + JSON.stringify(r); });`,
		`var a = [[1], 2]; a.constructor = { [Symbol.species]: function (n) { L('species', n); return { length: 0 }; } };
		 T(function () { return JSON.stringify(a.flat(Infinity)); });`,
		`T(function () { return JSON.stringify([,[1,,2]].flat(Infinity)); });`,
		`var p = new Proxy([[1], [[2]]], { get: function (o, k) { L('get', String(k)); return o[k]; } });
		 T(function () { return JSON.stringify(Array.prototype.flat.call(p, Infinity)); });`,
		`var r = Proxy.revocable([], {}); var a = [r.proxy]; r.revoke(); T(function () { return a.flat(Infinity); });`,
		`T(function () { return [].flat.length + [].flat.name; });`,
		// JSON.parse.
		`T(function () { return JSON.stringify(JSON.parse(spy('t', '[1,{"a":[2]}]'))); });`,
		`T(function () { return JSON.stringify(JSON.parse('{"a":[1,"[["]}', function (k, v) { L('rev', k); return v; })); });`,
		`T(function () { return JSON.parse('[[['); });`,
		`T(function () { return JSON.parse(); });`,
		`T(function () { return JSON.parse(Symbol('s')); });`,
		`T(function () { return JSON.parse(12) + JSON.parse(null) + JSON.parse(true); });`,
		`T(function () { return JSON.parse('"\\u005b[["').length; });`,
		`T(function () { return JSON.stringify(JSON.parse('[' .repeat(2000) + ']'.repeat(2000)).length); });`,
	}
	for _, c := range cases {
		script := jsLogPrelude + c + "\nlog.join('\\n');"
		want := jsAddr.ReplaceAllString(jsLog(t, script, false, false), "0x")
		for _, sandbox := range []bool{false, true} {
			if got := jsAddr.ReplaceAllString(jsLog(t, script, true, sandbox), "0x"); got != want {
				t.Errorf("sandbox %v:\n%s\ngot:\n%s\nwant:\n%s", sandbox, c, got, want)
			}
		}
	}
}

// TestJSBuiltinsLowLimits: with low limits, each runtime compile path
// fails on JSRegexpNest, flat on JSJoinNest and JSON.parse on its
// depth, with and without the Sandbox, and a script can't catch it
// to go on.
func TestJSBuiltinsLowLimits(t *testing.T) {
	defer func(n, j int) { JSRegexpNest, JSJoinNest = n, j }(JSRegexpNest, JSJoinNest)
	JSRegexpNest, JSJoinNest = 4, 10
	const p = "var p = '((((((a))))))'; "
	for _, tc := range []struct{ body, want string }{
		{p + "new RegExp(p)", "4 nested groups, JSRegexpNest"},
		{p + "RegExp(p)", "4 nested groups, JSRegexpNest"},
		{p + "new RegExp({ toString: function () { return p; } })", "4 nested groups, JSRegexpNest"},
		{p + "new RegExp({ [Symbol.match]: true, source: p })", "4 nested groups, JSRegexpNest"},
		{p + "RegExp({ [Symbol.match]: true, source: p, constructor: Object })", "4 nested groups, JSRegexpNest"},
		{p + "Reflect.construct(RegExp, [p], Object)", "4 nested groups, JSRegexpNest"},
		{p + "class R extends RegExp {} new R(p)", "4 nested groups, JSRegexpNest"},
		{p + "/a/.constructor(p)", "4 nested groups, JSRegexpNest"},
		{p + "/a/.compile(p)", "4 nested groups, JSRegexpNest"},
		{p + "'a'.match(p)", "4 nested groups, JSRegexpNest"},
		{p + "'a'.search({ toString: function () { return p; } })", "4 nested groups, JSRegexpNest"},
		{p + "'a'.matchAll(p)", "4 nested groups, JSRegexpNest"},
		{p + "'a'.matchAll({ [Symbol.match]: true, flags: 'g', source: p })", "4 nested groups, JSRegexpNest"},
		{p + "try { new RegExp(p); } catch (e) {} 'caught'", "4 nested groups, JSRegexpNest"},
		{"var a = [1]; a.push(a); a.flat(Infinity)", "arrays flattened 10 deep"},
		{"var a = [1]; a.push(a); a.flat(50)", "arrays flattened 10 deep"},
		{"var a = [1]; a.push(a); a.flat({ valueOf: function () { return 1e9; } })", "arrays flattened 10 deep"},
		{"var a = [1]; a.push(new Proxy(a, {})); a.flat(Infinity)", "arrays flattened 10 deep"},
		{"var c = 1; for (var k = 0; k < 20; k++) c = [c]; c.flat(Infinity)", "arrays flattened 10 deep"},
		{"var a = [1]; a.push(a); try { a.flat(Infinity); } catch (e) {} 'caught'", "arrays flattened 10 deep"},
	} {
		for _, sandbox := range []bool{false, true} {
			got := jsLog(t, tc.body, true, sandbox)
			if !strings.Contains(got, tc.want) {
				t.Errorf("sandbox %v: %s: got %q, want %q", sandbox, tc.body, got, tc.want)
			}
		}
	}
	// Within the limits.
	for _, body := range []string{
		"new RegExp('((((a))))').test('a')",
		"'a'.match('(((a)))')[0]",
		"var c = 1; for (var k = 0; k < 9; k++) c = [c]; c.flat(Infinity)[0]",
		"[[[1]]].flat(20)[0]",
	} {
		for _, sandbox := range []bool{false, true} {
			if got := jsLog(t, body, true, sandbox); strings.HasPrefix(got, "error") {
				t.Errorf("sandbox %v: %s: %s", sandbox, body, got)
			}
		}
	}
}

// TestJSONNest: the depth of a JSON text past limit, outside its
// strings.
func TestJSONNest(t *testing.T) {
	vm := goja.New()
	for _, tc := range []struct {
		s     string
		limit int
		want  int
	}{
		{"[[[]]]", 3, -1},
		{"[[[[]]]]", 3, 4},
		{`["[[[[["]`, 3, -1},
		{`["\"[[[[["]`, 3, -1},
		{`{"a":{"b":{"c":{"d":1}}}}`, 3, 4},
		{"[[", 1, 2},
		{"[]", 1, -1},
	} {
		if got := jsonNest(vm.ToValue(tc.s).(goja.String), tc.limit); got != tc.want {
			t.Errorf("jsonNest(%q, %d) = %d, want %d", tc.s, tc.limit, got, tc.want)
		}
	}
}

// TestRegexpNest: the first group past JSRegexpNest, outside escapes
// and classes.
func TestRegexpNest(t *testing.T) {
	defer func(n int) { JSRegexpNest = n }(JSRegexpNest)
	JSRegexpNest = 2
	for _, tc := range []struct {
		p    string
		want int
	}{
		{"((a))", -1},
		{"(((a)))", 2},
		{`\(\(\(a`, -1},
		{`[(((]a`, -1},
		{`[\]((((]a`, -1},
		{"(a)(b)(c)(d)", -1},
		{"(?:(?=(a)))", 6},
	} {
		if got := regexpNest(tc.p); got != tc.want {
			t.Errorf("regexpNest(%q) = %d, want %d", tc.p, got, tc.want)
		}
	}
}

// TestJSMaybeRegexp: a source with a regular expression literal is
// always caught; one with only division, comments or strings isn't.
func TestJSMaybeRegexp(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{"a = 1", false},
		{"a = b / c", false},
		{"a = b[1] / 2 / x", false},
		{"// a / comment\nx = 1", false},
		{"/* /a/ */ x = 1", false},
		{"x = 'a/b' + \"/c/\"", false},
		{"x = `a/b`", false},
		{"x = 4 / 2", false},
		{"x = this / 2", false},
		{"x = /a/", true},
		{"x = (/a/)", true},
		{"if (x) /a/.test(y)", true},
		{"return /a/", true},
		{"typeof /a/", true},
		{"x = [/a/]", true},
		{"x = `${/a/}`", true},
		{"x = `${ {a: 1}.a }` + /b/", true},
		{"x = a\n/b/g.test(y)", false},
		{"{} /a/.test(y)", true},
		{"x = y\u00a0/a/", false},
		{"x = \\u0072eturn /a/", true},
		{"x = a ++ /b/", true},
		{"x = 1 + /b/", true},
		{"x = y in /b/", true},
	} {
		if got := jsMaybeRegexp(tc.src); got != tc.want {
			t.Errorf("jsMaybeRegexp(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
}

// TestMaybeRegexpCacheSmall: the literal cache keeps its keys for the
// life of the process, so it keeps no large source (a kept source of
// megabytes raised the heap's GC goal and with it later parses' peaks).
func TestMaybeRegexpCacheSmall(t *testing.T) {
	big := "var a = 1 / 2; //" + strings.Repeat("x", jsRegexpLiteralLen)
	small := "var b = /cache-small/;"
	if maybeRegexp(big, true) {
		t.Error("a division taken for a literal")
	}
	if !maybeRegexp(small, true) {
		t.Error("literal missed")
	}
	if _, ok := jsRegexpLiterals.Load(big); ok {
		t.Error("a source over jsRegexpLiteralLen was cached")
	}
	if v, ok := jsRegexpLiterals.Load(small); !ok || !v.(bool) {
		t.Error("a small source wasn't cached")
	}
}
