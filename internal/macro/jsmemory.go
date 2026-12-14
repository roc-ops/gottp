package macro

import (
	"fmt"
	"sync"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// The parse's memory limit (#929) in a JavaScript macro: a goja call is
// stopped between instructions when its parse's Meter cancels it (a
// loop that grows a value), but not in one built-in that makes a huge
// value ("a".repeat(900000000)). With a Meter, a call's VM wraps those
// built-ins first, so that each asks the Meter with the size it would
// make before it runs.

// jsMemPrelude wraps the built-ins; it is called with the check function
// (n bytes, what), which throws when n would go over the limit and counts
// n in the parse's budget, and fits, which throws the same way but does
// not count n: it is for a value that may never be made (an iterator,
// which a spread makes into an array but a for-of loop does not). The
// prelude keeps its own copies of the built-ins it uses, so that a macro
// can't change them under it.
const jsMemPrelude = `(function (check, fits) {
	"use strict";
	// The bytes goja takes for an item of an array it makes in one step
	// (elem: a value), more for one it grows an item at a time (grown,
	// spread: the growth's garbage included), measured on goja.
	var small = 65536, elem = 16, grown = 128, spread = 640, big = 1e15, quick = 1 << 24;
	var apply = Reflect.apply, construct = Reflect.construct, defineProperty = Object.defineProperty,
		getProto = Object.getPrototypeOf, objectKeys = Object.keys, isArray = Array.isArray,
		mmax = Math.max, mmin = Math.min, trunc = Math.trunc, Num = Number, Str = String,
		Prox = Proxy, MapC = Map, mapGet = Map.prototype.get, mapSet = Map.prototype.set,
		mapHas = Map.prototype.has, indexOf = String.prototype.indexOf,
		RE = RegExp, RP = RegExp.prototype, reExec = RP.exec, reReplace = RP[Symbol.replace],
		strReplace = String.prototype.replace, strReplaceAll = String.prototype.replaceAll,
		strSlice = String.prototype.slice, arrJoin = Array.prototype.join, arrPush = Array.prototype.push,
		ownDesc = Object.getOwnPropertyDescriptor, ownNames = Object.getOwnPropertyNames,
		ownSymbols = Object.getOwnPropertySymbols,
		reSource = Object.getOwnPropertyDescriptor(RegExp.prototype, "source").get,
		reFlags = Object.getOwnPropertyDescriptor(RegExp.prototype, "flags").get,
		symIterator = Symbol.iterator, symReplace = Symbol.replace, symSplit = Symbol.split;
	function define(obj, name, f) {
		defineProperty(obj, name, { value: f, writable: true, configurable: true, enumerable: false });
	}
	function named(name, f) { defineProperty(f, "name", { value: name, configurable: true }); return f; }
	// wrap makes obj[name] check the size its arguments would make first.
	function wrap(obj, owner, name, size, peek) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var f = named(typeof name === "string" ? name : "[Symbol.iterator]", function () {
			var what = owner + (typeof name === "string" ? name : "[Symbol.iterator]");
			var n = size(this, arguments, function (m) { if (m >= small) fits(m, what); });
			if (n >= small) (peek ? fits : check)(n, what);
			return apply(orig, this, arguments);
		});
		define(obj, name, f);
		return f;
	}
	function num(v, d) { v = Num(v); return v === v ? trunc(v) : d; }
	function len(o) { return o == null ? 0 : mmax(num(o.length, 0), 0); }
	function span(o, args, a, b) {
		var l = len(o), s = num(args[a], 0), e = args[b] === undefined ? l : num(args[b], l);
		if (s < 0) s = mmax(l + s, 0);
		if (e < 0) e = mmax(l + e, 0);
		return mmax(mmin(e, l) - mmin(s, l), 0);
	}
	// size of a value's text in a join or a concat.
	var ascii = /^[\x00-\x7f]*$/, digitRef = /\$[0-9]/;
	function chars(s) { return apply(reExec, ascii, [Str(s)]) !== null ? 1 : 2; }
	function textSize(v) { return typeof v === "string" ? v.length : v == null ? 0 : 24; }
	// joinSize is k times the size of o's items joined with sep chars
	// between them. It checks with early as it walks a long array, so
	// that one already over the limit fails before the walk times out.
	function joinSize(o, sep, k, early) {
		var l = len(o), n = mmax(l - 1, 0) * sep;
		for (var i = 0; i < l && n < big; i++) {
			if ((i & 65535) === 0) early(k * n);
			n += textSize(o[i]);
		}
		return k * n;
	}
	function isRegExp(v) {
		if (v === null || typeof v !== "object") return false;
		try { apply(reSource, v, []); return true; } catch (e) { return false; }
	}
	function clone(re, global) {
		var flags = apply(reFlags, re, []);
		if (global && apply(indexOf, flags, ["g"]) < 0) flags += "g";
		return new RE(apply(reSource, re, []), flags);
	}
	// matches calls each(index, length) for the matches of pat in s, all
	// of them or the first one only.
	function matches(s, pat, all, each) {
		if (typeof pat === "string") {
			var i = apply(indexOf, s, [pat, 0]);
			while (i >= 0) {
				each(i, pat.length);
				if (!all) return;
				i = apply(indexOf, s, [pat, i + mmax(pat.length, 1)]);
				if (pat.length === 0 && i > s.length) return;
			}
			return;
		}
		var re = clone(pat, all), m;
		while ((m = apply(reExec, re, [s])) !== null) {
			var ml = Str(m[0]).length;
			each(m.index, ml);
			if (!all) return;
			if (ml === 0) re.lastIndex = m.index + 1;
		}
	}
	// groupsOf is a regexp's groups and its match: the k of subst.
	function groupsOf(re) {
		var f = apply(reFlags, re, []), keep = "";
		for (var i = 0; i < 4; i++) if (apply(indexOf, f, ["imsu"[i]]) >= 0) keep += "imsu"[i];
		return apply(reExec, new RE("(?:" + apply(reSource, re, []) + ")|", keep), [""]).length;
	}
	// subst reads a replacement as goja does (writeSubstitution, which
	// has no $<name>): $$, $&, $-backtick and $' and, with k the match
	// and its groups, a $n or $nn (as many digits as name one) for group
	// n; any other "$" is text. It gives the chars of text, the count of
	// each kind, and of each group ([n, count] pairs). indexOf finds the
	// "$"s, so a long repl isn't walked a char at a time.
	function subst(repl, k) {
		var p = { lit: repl.length, whole: 0, pre: 0, post: 0, groups: [] }, rl = repl.length, counts = {};
		for (var i = apply(indexOf, repl, ["$", 0]); i >= 0 && i + 1 < rl; ) {
			var c = repl[i + 1], next = i + 2;
			if (c === "$") p.lit--;
			else if (c === "&") { p.whole++; p.lit -= 2; }
			else if (c === "\x60") { p.pre++; p.lit -= 2; }
			else if (c === "'") { p.post++; p.lit -= 2; }
			else if (c >= "0" && c <= "9") {
				var n = group(repl, i + 1, k);
				if (n[0] > 0) {
					if (counts[n[0]] === undefined) { counts[n[0]] = 0; apply(arrPush, p.groups, [n[0]]); }
					counts[n[0]]++;
					p.lit -= n[1] - i;
					next = n[1];
				}
			}
			i = apply(indexOf, repl, ["$", next]);
		}
		for (var j = 0; j < p.groups.length; j++) p.groups[j] = [p.groups[j], counts[p.groups[j]]];
		return p;
	}
	// group reads the digits of a $n at j as goja does: [n, the end].
	function group(repl, j, k) {
		var n = 0;
		while (j < repl.length) {
			var d = repl.charCodeAt(j) - 48;
			if (d < 0 || d > 9 || n * 10 + d >= k) break;
			n = n * 10 + d;
			j++;
		}
		return [n, j];
	}
	// size is the chars a match (m, at at, with groups g, in a string of
	// L) gives with repl read as p.
	function size(p, L, at, ml, g) {
		var n = p.lit + p.whole * ml + p.pre * at + p.post * mmax(L - at - ml, 0);
		for (var i = 0; i < p.groups.length; i++) {
			var v = g[p.groups[i][0]];
			if (v !== undefined) n += p.groups[i][1] * Str(v).length;
		}
		return n;
	}
	// replaced is the size of s.replace(pat, repl) (all: replaceAll or a
	// global pattern; start: a sticky pattern's lastIndex) for a string
	// pat or a regexp goja matches itself, counting the matches.
	// It asks early with the size so far each time that doubles, so a
	// replace already over the limit fails before the walk is done.
	function replaced(s, pat, repl, all, start, early) {
		var re = typeof pat !== "string";
		var p = subst(repl, re && apply(reExec, digitRef, [repl]) !== null ? groupsOf(pat) : 1);
		var L = s.length, refs = p.whole + p.pre + p.post;
		for (var i = 0; i < p.groups.length; i++) refs += p.groups[i][1];
		if (L + (L + 1) * (p.lit + refs * L) < small) return 0;
		if (all && p.pre + p.post === 0 && L <= quick) {
			// Without $-backtick or $', a match's size doesn't depend on
			// where it is: the built-in replace with "" and with one char
			// gives the matches' count and length (k and m) at once, in a
			// string no more than twice s's length, far faster than a walk;
			// with "$n", group n's length in all (each at most L, so it is
			// made only when k of them would be small).
			var c = re ? clone(pat, true) : pat;
			function rep(r) { return (re ? apply(reReplace, c, [s, r]) : apply(strReplaceAll, s, [c, r])).length; }
			var rest = rep(""), k = rep("#") - rest, m = L - rest;
			if (p.groups.length === 0 || k * L <= quick) {
				var n = L + k * p.lit + (p.whole - 1) * m;
				for (var j = 0; j < p.groups.length; j++) n += p.groups[j][1] * (rep("$" + p.groups[j][0]) - rest);
				return n;
			}
		}
		var total = L, next = small;
		function tally(at, ml, g) {
			if (total < big) total += size(p, L, at, ml, g) - ml;
			if (total >= next) { early(total); next = 2 * total; }
		}
		if (!re) {
			matches(s, pat, all, function (at, ml) { tally(at, ml, []); });
			return total;
		}
		// The built-in replace, with a function that tallies each match
		// and gives "", walks them in one pass: an exec a match would
		// take as long as the rest of a string that isn't ASCII each.
		var c = clone(pat, all);
		c.lastIndex = start;
		apply(reReplace, c, [s, function () {
			var a = arguments, k = a.length - 2;
			tally(a[k], Str(a[0]).length, a);
			return "";
		}]);
		return total;
	}
	// substitute is a replace function that gives what goja makes of
	// repl for each match (writeSubstitution), its size checked first:
	// for a regexp whose matches the macro's code may make (its own exec,
	// flags or properties), which only the replace itself finds.
	function substitute(s, repl, what) {
		var L = s.length, parsed = [], pending = 0;
		if (L >= small) check(L, what);
		return function () {
			var a = arguments, k = a.length - 2, m = Str(a[0]), at = a[k];
			var p = parsed[k] || (parsed[k] = subst(repl, k));
			pending += 2 * size(p, L, at, m.length, a);
			if (pending >= small) { check(pending, what); pending = 0; }
			var out = [], from = 0, rl = repl.length;
			for (var i = apply(indexOf, repl, ["$", 0]); i >= 0 && i + 1 < rl; ) {
				var c = repl[i + 1], next = i + 2, piece = null;
				if (c === "$") piece = "$";
				else if (c === "&") piece = m;
				else if (c === "\x60") piece = apply(strSlice, s, [0, at]);
				else if (c === "'") piece = at + m.length < L ? apply(strSlice, s, [at + m.length]) : "";
				else if (c >= "0" && c <= "9") {
					var n = group(repl, i + 1, k);
					if (n[0] > 0) { piece = a[n[0]] === undefined ? "" : Str(a[n[0]]); next = n[1]; }
				}
				if (piece !== null) {
					apply(arrPush, out, [apply(strSlice, repl, [from, i]), piece]);
					from = next;
				}
				i = apply(indexOf, repl, ["$", next]);
			}
			apply(arrPush, out, [apply(strSlice, repl, [from])]);
			return apply(arrJoin, out, [""]);
		};
	}
	// plain is a regexp goja matches itself, as its own exec, flags and
	// properties are RegExp.prototype's (only its lastIndex is its own).
	var protoNames = ["exec", "flags", "global", "ignoreCase", "multiline", "dotAll", "unicode", "sticky", "source"], protoDescs = [];
	for (var pi = 0; pi < protoNames.length; pi++) protoDescs[pi] = ownDesc(RP, protoNames[pi]);
	function plain(re) {
		if (!isRegExp(re) || getProto(re) !== RP) return false;
		var own = ownNames(re);
		if (own.length !== 1 || own[0] !== "lastIndex" || ownSymbols(re).length > 0 || typeof re.lastIndex !== "number") return false;
		for (var i = 0; i < protoNames.length; i++) {
			var d = ownDesc(RP, protoNames[i]), e = protoDescs[i];
			if (d === e) continue;
			if (d === undefined || e === undefined || d.value !== e.value || d.get !== e.get) return false;
		}
		return true;
	}
	// accumulate wraps a callback whose results a built-in puts together:
	// each result's size, from size, counts once the sizes add up.
	function accumulate(f, what, size) {
		var pending = 0;
		return function () {
			var r = apply(f, this, arguments);
			pending += size(r);
			if (pending >= small) { check(pending, what); pending = 0; }
			return r;
		};
	}
	var S = String.prototype, A = Array.prototype;
	wrap(S, "String.prototype.", "repeat", function (s, a) { return Str(s).length * chars(s) * mmax(num(a[0], 0), 0); });
	wrap(S, "String.prototype.", "padStart", function (s, a) { return num(a[0], 0) * chars(a[1] === undefined ? " " : a[1]); });
	wrap(S, "String.prototype.", "padEnd", function (s, a) { return num(a[0], 0) * chars(a[1] === undefined ? " " : a[1]); });
	wrap(S, "String.prototype.", "concat", function (s, a) {
		var n = Str(s).length;
		for (var i = 0; i < a.length && n < big; i++) n += textSize(a[i]);
		return n;
	});
	// A replace with a regexp (or any pattern with a [Symbol.replace]) is
	// the pattern's [Symbol.replace]: a regexp's is checked here, called
	// by String.prototype.replace or not, and another's is the macro's own
	// code. via names the String.prototype method that called it.
	var via = null;
	define(RP, symReplace, named("[Symbol.replace]", function (str, repl) {
		var re = this, what = via || "RegExp.prototype[Symbol.replace]";
		via = null;
		if (re === null || typeof re !== "object" && typeof re !== "function") return apply(reReplace, re, arguments);
		var s = Str(str);
		if (typeof repl === "function") {
			if (s.length >= small) check(s.length, what);
			return apply(reReplace, re, [s, accumulate(repl, what, function (r) { return Str(r).length; })]);
		}
		repl = Str(repl);
		if (!plain(re)) return apply(reReplace, re, [s, substitute(s, repl, what)]);
		var flags = apply(reFlags, re, []), global = apply(indexOf, flags, ["g"]) >= 0;
		var li = re.lastIndex, start = !global && apply(indexOf, flags, ["y"]) >= 0 && li > 0 ? trunc(li) : 0;
		// twice its text's size (measured)
		var n = 2 * replaced(s, re, repl, global, start, function (m) { if (2 * m >= small) fits(2 * m, what); });
		if (n >= small) check(n, what);
		return apply(reReplace, re, [s, repl]);
	}));
	["replace", "replaceAll"].forEach(function (name) {
		var orig = S[name], what = "String.prototype." + name;
		define(S, name, named(name, function (pat, repl) {
			var s = Str(this);
			if (pat != null && (typeof pat === "object" || typeof pat === "function") && pat[symReplace] != null) {
				via = what;
				try { return apply(orig, s, arguments); } finally { via = null; }
			}
			pat = Str(pat);
			if (typeof repl === "function") {
				if (s.length >= small) check(s.length, what);
				repl = accumulate(repl, what, function (r) { return Str(r).length; });
			} else {
				repl = Str(repl);
				var n = 2 * replaced(s, pat, repl, name === "replaceAll", 0, function (m) { if (2 * m >= small) fits(2 * m, what); });
				if (n >= small) check(n, what);
			}
			return apply(orig, s, [pat, repl]);
		}));
	});
	(function () {
		var orig = S.split;
		define(S, "split", named("split", function (sep, limit) {
			var s = Str(this);
			if (sep != null && typeof sep === "object" && !isRegExp(sep) && sep[symSplit] != null) return apply(orig, s, arguments);
			if (sep !== undefined && (s.length + 1) * 3 * elem >= small) {
				var k = 1;
				if (!isRegExp(sep) && Str(sep) === "") k = s.length;
				else matches(s, isRegExp(sep) ? sep : Str(sep), true, function () { k++; });
				if (limit !== undefined) k = mmin(k, num(limit, 0) >>> 0);
				if (k * 3 * elem >= small) check(k * 3 * elem, "String.prototype.split");
			}
			return apply(orig, s, arguments);
		}));
	})();
	// fill sets the items of an array in place, but makes them first in a
	// sparse one (new Array(n)), whose first or last item is missing.
	wrap(A, "Array.prototype.", "fill", function (o, a) {
		var n = span(o, a, 1, 2), l = len(o);
		return n * (l > 0 && 0 in o && (l - 1) in o ? elem : grown);
	});
	// goja's join takes about three times its text's size (measured).
	wrap(A, "Array.prototype.", "join", function (o, a, early) { return joinSize(o, a[0] === undefined ? 1 : Str(a[0]).length, 3, early); });
	wrap(A, "Array.prototype.", "toString", function (o, a, early) { return joinSize(o, 1, 3, early); });
	wrap(A, "Array.prototype.", "map", function (o) { return len(o) * 2 * elem; });
	wrap(A, "Array.prototype.", "slice", function (o, a) { return span(o, a, 0, 1) * grown; });
	wrap(A, "Array.prototype.", "concat", function (o, a) {
		var n = isArray(o) ? len(o) : 1;
		for (var i = 0; i < a.length && n < big; i++) n += isArray(a[i]) ? len(a[i]) : 1;
		return n * grown;
	});
	(function () {
		// flat: the items of the nested arrays, each array counted once
		// for each place it is in.
		function count(a, depth, memo) {
			var l = len(a), n = 0;
			for (var i = 0; i < l && n < big; i++) {
				var e = a[i];
				if (depth >= 1 && isArray(e)) {
					var m = apply(mapGet, memo, [e]);
					if (m === undefined) {
						apply(mapSet, memo, [e, 0]); // an array inside itself: no more
						m = count(e, depth - 1, memo);
						apply(mapSet, memo, [e, m]);
					}
					n += m;
				} else n++;
			}
			return n;
		}
		wrap(A, "Array.prototype.", "flat", function (o, a) {
			var d = a[0] === undefined ? 1 : num(a[0], 0);
			return count(o, mmin(d, 1000), new MapC()) * grown;
		});
		var orig = A.flatMap;
		define(A, "flatMap", named("flatMap", function (f) {
			var args = [typeof f === "function" ? accumulate(f, "Array.prototype.flatMap", function (r) { return (isArray(r) ? len(r) : 1) * grown; }) : f];
			for (var i = 1; i < arguments.length; i++) args[i] = arguments[i];
			if (len(this) * elem >= small) check(len(this) * elem, "Array.prototype.flatMap");
			return apply(orig, this, args);
		}));
	})();
	wrap(Array, "Array.", "from", function (o, a) { return len(a[0]) * 2 * elem; });
	// An iterator makes no array, but a spread ([...a.keys()]) or an
	// Array.from of it makes one in a single step: the array must fit.
	var values = wrap(A, "Array.prototype.", "values", function (o) { return len(o) * spread; }, true);
	if (values) define(A, symIterator, values);
	wrap(A, "Array.prototype.", "keys", function (o) { return len(o) * spread; }, true);
	wrap(A, "Array.prototype.", "entries", function (o) { return len(o) * 2 * spread; }, true);
	wrap(S, "String.prototype.", symIterator, function (s) { return Str(s).length * spread; }, true);
	// Function.prototype.apply and Reflect make a list of an array-like's
	// items ({length: 50000000}).
	wrap(Function.prototype, "Function.prototype.", "apply", function (f, a) { return len(a[1]) * 2 * grown; }, true);
	wrap(Reflect, "Reflect.", "apply", function (r, a) { return len(a[2]) * 2 * grown; }, true);
	wrap(Reflect, "Reflect.", "construct", function (r, a) { return len(a[1]) * 2 * grown; }, true);
	// new ArrayBuffer(n) and new Uint8Array(n) make n bytes (n items) at
	// once: the constructors become proxies that check it first.
	function sized(name, size) {
		var C = globalThis[name];
		if (typeof C !== "function") return;
		var P = new Prox(C, {
			construct: function (t, args, nt) {
				var n = size(args);
				if (n >= small) check(n, "new " + name);
				return construct(t, args, nt === P ? t : nt);
			}
		});
		globalThis[name] = P;
		define(C.prototype, "constructor", P);
	}
	sized("ArrayBuffer", function (a) { return mmax(num(a[0], 0), 0); });
	["Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array",
		"Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"].forEach(function (name) {
		var C = globalThis[name];
		if (typeof C !== "function") return;
		var unit = C.BYTES_PER_ELEMENT;
		sized(name, function (a) {
			var x = a[0];
			if (x === null || typeof x !== "object") return mmax(num(x, 0), 0) * unit;
			return isArray(x) || !(symIterator in x) || typeof x.length === "number" ? len(x) * unit : 0;
		});
	});
	// JSON.stringify: the text of each value, each time it is in the
	// value (one array 800 times in another is 800 copies of its text).
	(function () {
		var orig = JSON.stringify;
		function size(v, indent, depth, memo) {
			if (typeof v === "string") return v.length + 2;
			if (v === null || typeof v !== "object") return 24;
			var m = apply(mapGet, memo, [v]);
			if (m !== undefined) return m;
			apply(mapSet, memo, [v, 0]); // a cycle: stringify throws
			var n = 2, line = indent > 0 ? 1 + indent * (depth + 1) : 0;
			if (isArray(v)) {
				var l = len(v);
				for (var i = 0; i < l && n < big; i++) n += 1 + line + size(v[i], indent, depth + 1, memo);
			} else {
				var ks = objectKeys(v);
				for (var j = 0; j < ks.length && n < big; j++) n += 4 + line + ks[j].length + size(v[ks[j]], indent, depth + 1, memo);
			}
			apply(mapSet, memo, [v, n]);
			return n;
		}
		define(JSON, "stringify", named("stringify", function (v, replacer, space) {
			var indent = typeof space === "number" ? mmin(mmax(trunc(space), 0), 10) : typeof space === "string" ? mmin(space.length, 10) : 0;
			// The text is built in a buffer that grows by doubling.
			var n = 2 * size(v, indent, 0, new MapC());
			if (n >= small) check(n, "JSON.stringify");
			var args = [v, replacer, space];
			if (typeof replacer === "function") {
				args[1] = accumulate(replacer, "JSON.stringify", function (r) { return size(r, indent, 0, new MapC()); });
			}
			return apply(orig, JSON, args);
		}));
	})();
})`

var (
	jsMemOnce sync.Once
	jsMemProg *goja.Program
	jsMemErr  error
)

// jsMemoryChecks wraps vm's built-ins for m (see jsMemPrelude): a
// built-in over the limit throws, and interrupts vm so that a try can't
// catch it.
func jsMemoryChecks(vm *goja.Runtime, m *memlimit.Meter, macroName string) error {
	jsMemOnce.Do(func() { jsMemProg, jsMemErr = goja.Compile("gottp-memory", jsMemPrelude, true) })
	if jsMemErr != nil {
		return jsMemErr
	}
	v, err := vm.RunProgram(jsMemProg)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return fmt.Errorf("memory prelude is not a function")
	}
	checker := func(do func(int64, func() string) error) func(float64, string) {
		return func(n float64, name string) {
			size := int64(n)
			if !(n < 1<<62) {
				size = 1 << 62
			}
			if err := do(size, func() string {
				return fmt.Sprintf("macro %s's %s would make %s", macroName, name, memlimit.Size(size))
			}); err != nil {
				err = memError(err)
				vm.Interrupt(err)
				panic(vm.NewGoError(err))
			}
		}
	}
	_, err = fn(goja.Undefined(), vm.ToValue(checker(m.Check)), vm.ToValue(checker(m.Fits)))
	return err
}
