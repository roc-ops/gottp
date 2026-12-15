package macro

import (
	"fmt"
	"math"
	"reflect"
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
// which a spread makes into an array but a for-of loop does not), and
// made, which counts a value already made (Meter.Made). The
// prelude keeps its own copies of the built-ins it uses, so that a macro
// can't change them under it.
const jsMemPrelude = `(function (check, fits, made, width, marks, encoded, normed) {
	"use strict";
	// The bytes goja takes for an item of an array it makes in one step
	// (elem: a value), more for one it grows an item at a time (grown,
	// spread: the growth's garbage included), measured on goja.
	var small = 65536, elem = 16, grown = 128, spread = 640, big = 1e15, quick = 1 << 24, deepest = 4611686018427387904;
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
		symIterator = Symbol.iterator, symReplace = Symbol.replace, symSplit = Symbol.split, symMatch = Symbol.match,
		reSplit = RP[Symbol.split], TypeErr = TypeError,
		call = Function.prototype.call, bind = Function.prototype.bind;
	function define(obj, name, f) {
		defineProperty(obj, name, { value: f, writable: true, configurable: true, enumerable: false });
	}
	function named(name, f) { defineProperty(f, "name", { value: name, configurable: true }); return f; }
	// The values a built-in converts, converted once (#952 review r952g
	// M2): an object's toString or valueOf runs here, and both the check
	// and the built-in get what it gave, so that an object small for the
	// check can't be big for the built-in. A primitive converts the same
	// each time, so it is left as it is. A spec is a letter for this,
	// then one for each argument: s a string, n a number, - as it is; a
	// last * repeats the letter before it.
	function isObj(v) { return v !== null && (typeof v === "object" || typeof v === "function"); }
	function convThis(spec, s) { return spec[0] === "s" && isObj(s) ? Str(s) : s; }
	function convArgs(spec, a) {
		var out = a, end = spec.length, rest = "-";
		if (spec[end - 1] === "*") { end--; rest = spec[end - 1]; }
		for (var i = 0; i < a.length; i++) {
			var v = a[i];
			if (!isObj(v)) continue;
			var k = i + 1 < end ? spec[i + 1] : rest;
			if (k === "-") continue;
			if (out === a) { out = []; for (var j = 0; j < a.length; j++) out[j] = a[j]; }
			out[i] = k === "n" ? +v : Str(v);
		}
		return out;
	}
	// wrap makes obj[name] check the size its arguments would make first;
	// with peek, only that it fits, and with keep, the size of the value
	// it makes that may be kept (an iterator's spread into an array).
	// spec (convArgs) is what it converts.
	function wrap(obj, owner, name, size, peek, keep, spec) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		// Made once, not a call: an array's iterator runs for every
		// destructuring ([k, v] = e), and a closure and a string a call
		// made it 2x slower (#952 review r952f).
		var what = owner + (typeof name === "string" ? name : "[Symbol.iterator]");
		function early(m) { if (m >= small) fits(m, what); }
		var f = named(typeof name === "string" ? name : "[Symbol.iterator]", function () {
			var self = this, a = arguments;
			if (spec) { self = convThis(spec, self); a = convArgs(spec, a); }
			var n = size(self, a, early);
			if (n >= small) (peek ? fits : check)(n, what);
			if (keep) { n = keep(self, a); if (n >= small) check(n, what); }
			return apply(orig, self, a);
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
	var digitRef = /\$[0-9]/;
	function chars(s) { return width(Str(s)); }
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
	// specRegExp is goja's isRegexp: a [Symbol.match] that is truthy, or
	// with none, a regexp.
	function specRegExp(v) {
		var m = v[symMatch];
		return m !== undefined && m !== null ? !!m : isRegExp(v);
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
	// of them or the first one only. An empty pattern matches at each
	// place, the end too, and no further: indexOf from past the end gives
	// the end again.
	function matches(s, pat, all, each) {
		if (typeof pat === "string") {
			var i = apply(indexOf, s, [pat, 0]);
			while (i >= 0) {
				each(i, pat.length);
				if (!all || pat.length === 0 && i >= s.length) return;
				i = apply(indexOf, s, [pat, i + mmax(pat.length, 1)]);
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
	wrap(S, "String.prototype.", "repeat", function (s, a) { return Str(s).length * chars(s) * mmax(num(a[0], 0), 0); }, false, null, "sn");
	wrap(S, "String.prototype.", "padStart", function (s, a) { return num(a[0], 0) * chars(a[1] === undefined ? " " : a[1]); }, false, null, "sns");
	wrap(S, "String.prototype.", "padEnd", function (s, a) { return num(a[0], 0) * chars(a[1] === undefined ? " " : a[1]); }, false, null, "sns");
	wrap(S, "String.prototype.", "concat", function (s, a) {
		var n = Str(s).length;
		for (var i = 0; i < a.length && n < big; i++) n += textSize(a[i]);
		return n;
	}, false, null, "ss*");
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
			if (this == null) return apply(orig, this, arguments);
			// As goja reads them, each once: a pattern's [Symbol.replace]
			// (a regexp's for replaceAll must be global), else this and
			// the pattern as strings (#952 review r952g M2).
			if (isObj(pat)) {
				if (name === "replaceAll" && specRegExp(pat)) {
					var fl = pat.flags;
					if (fl == null) throw new TypeErr("Cannot convert undefined or null to object");
					if (apply(indexOf, Str(fl), ["g"]) < 0) throw new TypeErr("String.prototype.replaceAll called with a non-global RegExp argument");
				}
				var replacer = pat[symReplace];
				if (replacer != null) {
					via = what;
					try { return apply(replacer, pat, [this, repl]); } finally { via = null; }
				}
			}
			var s = Str(this);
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
			if (this == null) return apply(orig, this, arguments);
			// As goja reads them, each once: a separator's
			// [Symbol.split] (another than a regexp's is the macro's own
			// code), else this, the limit and the separator (#952 review
			// r952g M2).
			var splitter = isObj(sep) ? sep[symSplit] : undefined;
			var re = splitter != null && splitter === reSplit && isRegExp(sep);
			if (splitter != null && !re) return apply(splitter, sep, [this, limit]);
			var s = Str(this);
			if (isObj(limit)) limit = +limit;
			if (!re && sep !== undefined) sep = Str(sep);
			if (sep !== undefined && (s.length + 1) * 3 * elem >= small) {
				var k = 1;
				if (!isRegExp(sep) && Str(sep) === "") k = s.length;
				else matches(s, isRegExp(sep) ? sep : Str(sep), true, function () { k++; });
				if (limit !== undefined) k = mmin(k, num(limit, 0) >>> 0);
				// A non-ASCII string's pieces are copies of its text.
				var text = 2 * s.length >= small && chars(s) === 2 ? 2 * s.length : 0;
				if (k * 3 * elem + text >= small) check(k * 3 * elem + text, "String.prototype.split");
			}
			return re ? apply(splitter, sep, [s, limit]) : apply(orig, s, [sep, limit]);
		}));
	})();
	// fill sets the items of an array in place, but makes them first in a
	// sparse one (new Array(n)), whose first or last item is missing.
	wrap(A, "Array.prototype.", "fill", function (o, a) {
		var n = span(o, a, 1, 2), l = len(o);
		return n * (l > 0 && 0 in o && (l - 1) in o ? elem : grown);
	}, false, null, "--nn");
	// goja's join takes about three times its text's size (measured).
	wrap(A, "Array.prototype.", "join", function (o, a, early) { return joinSize(o, a[0] === undefined ? 1 : Str(a[0]).length, 3, early); }, false, null, "-s");
	wrap(A, "Array.prototype.", "toString", function (o, a, early) { return joinSize(o, 1, 3, early); });
	wrap(A, "Array.prototype.", "map", function (o) { return len(o) * 2 * elem; });
	wrap(A, "Array.prototype.", "slice", function (o, a) { return span(o, a, 0, 1) * grown; }, false, null, "-nn");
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
		}, false, null, "-n");
		var orig = A.flatMap;
		define(A, "flatMap", named("flatMap", function (f) {
			var args = [typeof f === "function" ? accumulate(f, "Array.prototype.flatMap", function (r) { return (isArray(r) ? len(r) : 1) * grown; }) : f];
			for (var i = 1; i < arguments.length; i++) args[i] = arguments[i];
			if (len(this) * elem >= small) check(len(this) * elem, "Array.prototype.flatMap");
			return apply(orig, this, args);
		}));
	})();
	wrap(Array, "Array.", "from", function (o, a) { return len(a[0]) * 2 * elem; });
	// An iterator from entries/keys/values (and an array's) may have
	// its results kept by hand (out[j] = it.next()), each a {value,
	// done} object (measured 531 bytes), so next counts that too. The
	// one [Symbol.iterator] makes, and one whose own [Symbol.iterator]
	// is called (as for-of, a spread and Array.from do), counts only
	// its items: their loops never show the result (#952 review r952g).
	var result = 544, units = new WeakMap(), wmGet = WeakMap.prototype.get, wmSet = WeakMap.prototype.set,
		wmDelete = WeakMap.prototype.delete, owned = new WeakMap(), pending = 0, last, lastUnit;
	function add(n, what) {
		pending += n;
		if (pending >= small) { var c = pending; pending = 0; check(c, what); }
	}
	(function () {
		var IP = getProto(getProto(apply(A[symIterator], [], [])));
		var self = IP && IP[symIterator];
		if (typeof self !== "function") return;
		define(IP, symIterator, named("[Symbol.iterator]", function () {
			if (isObj(this)) {
				var o = apply(wmGet, owned, [this]);
				if (o !== undefined) {
					apply(wmDelete, owned, [this]);
					if (o === 1) { apply(wmSet, units, [this, apply(wmGet, units, [this]) - result]); last = undefined; }
					else delete this.next;
				}
			}
			return apply(self, this, arguments);
		}));
	})();
	// An iterator makes no array, but a spread ([...a.keys()]) or an
	// Array.from of it makes one in a single step: the array must fit.
	// The array it makes is counted too, as a for-of loop's garbage if
	// it is one (#952 review r952d M2).
	// It is wrap, with no arguments: it runs for every destructuring of
	// an array ([k, v] = e), so it makes nothing a call (#952 review
	// r952f: 2x slower with a closure and an arguments object). unit
	// is the array's size an item, and kept (no more) the part kept.
	// A string's iterator (str) converts this once (convThis). One with
	// full counts each result its next makes (an own next).
	function iter(obj, owner, name, count, unit, kept, str, full) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var what = owner + (typeof name === "string" ? name : "[Symbol.iterator]");
		var callOrig = apply(bind, call, [orig]);
		var f = named(typeof name === "string" ? name : "[Symbol.iterator]", function () {
			var self = str && isObj(this) ? Str(this) : this;
			var l = count(self);
			if (l * unit >= small) {
				fits(l * unit, what);
				if (l * kept >= small) check(l * kept, what);
			}
			if (!full) return callOrig(self);
			var it = callOrig(self);
			define(it, "next", named("next", function () {
				var r = callNext(this);
				if (!r.done) add(full, what);
				return r;
			}));
			apply(wmSet, owned, [it, 2]);
			return it;
		});
		define(obj, name, f);
	}
	var callNext = apply(bind, call, [getProto(apply(A[symIterator], [], [])).next]);
	iter(A, "Array.prototype.", symIterator, len, spread, elem);
	iter(A, "Array.prototype.", "values", len, spread, elem, false, result);
	iter(A, "Array.prototype.", "keys", len, spread, elem, false, result);
	iter(A, "Array.prototype.", "entries", len, 2 * spread, spread, false, result);
	// [...s]: a string of one char for each (measured: 43 bytes).
	iter(S, "String.prototype.", symIterator, function (s) { return Str(s).length; }, spread, 3 * elem, true);
	// A Map's or a Set's iterator: its items, or [key, value] pairs (an
	// array each: measured 640 bytes). A for-of loop keeps none of them
	// and a spread keeps all, so each is counted as next makes it, a
	// batch at a time: what a loop drops is garbage the rebase finds,
	// and what a spread keeps fails once it is more than is left (#952
	// review r952e M1). An iterator's unit is set when it is made.
	(function () {
		[Map.prototype, Set.prototype].forEach(function (P) {
			var owner = P === Map.prototype ? "Map.prototype." : "Set.prototype.";
			var I = getProto(apply(P.entries, P === Map.prototype ? new MapC() : new Set(), []));
			var next = I.next;
			if (typeof next !== "function") return;
			// No arguments object or array a call: this runs for every item.
			var callNext = apply(bind, call, [next]), what = owner + "@@iterator";
			define(I, "next", named("next", function () {
				var r = callNext(this);
				if (this !== last) { last = this; lastUnit = apply(wmGet, units, [this]); }
				var u = lastUnit;
				if (u !== undefined && !r.done) {
					pending += u;
					if (pending >= small) { var n = pending; pending = 0; check(n, what); }
				}
				return r;
			}));
			function tag(name, unit) {
				var orig = P[name];
				if (typeof orig !== "function") return;
				var f = named(typeof name === "string" ? name : "[Symbol.iterator]", function () {
					var it = apply(orig, this, arguments);
					apply(wmSet, units, [it, unit]);
					if (unit !== pairs) apply(wmSet, owned, [it, 1]);
					return it;
				});
				define(P, name, f);
			}
			var pairs = P === Map.prototype ? spread : elem;
			tag(P === Map.prototype ? "entries" : "values", pairs + result);
			tag(symIterator, pairs);
			if (P === Map.prototype) { tag("keys", elem + result); tag("values", elem + result); }
			else { tag("keys", elem + result); tag("entries", spread + result); }
		});
	})();
	// Function.prototype.apply and Reflect make a list of an array-like's
	// items ({length: 50000000}), which the function may keep (Array.of).
	wrap(Function.prototype, "Function.prototype.", "apply", function (f, a) { return len(a[1]) * 2 * grown; }, true, function (f, a) { return len(a[1]) * elem; });
	wrap(Reflect, "Reflect.", "apply", function (r, a) { return len(a[2]) * 2 * grown; }, true, function (r, a) { return len(a[2]) * elem; });
	wrap(Reflect, "Reflect.", "construct", function (r, a) { return len(a[1]) * 2 * grown; }, true, function (r, a) { return len(a[1]) * elem; });
	// new ArrayBuffer(n) and new Uint8Array(n) make n bytes (n items) at
	// once: the constructors become proxies that check it first.
	function sized(name, size, spec) {
		var C = globalThis[name];
		if (typeof C !== "function") return;
		var P = new Prox(C, {
			construct: function (t, args, nt) {
				if (spec) args = convArgs(spec, args);
				var n = size(args);
				if (n >= small) check(n, "new " + name);
				return construct(t, args, nt === P ? t : nt);
			}
		});
		globalThis[name] = P;
		define(C.prototype, "constructor", P);
	}
	sized("ArrayBuffer", function (a) { return mmax(num(a[0], 0), 0); }, "-n");
	// new Map(pairs) and new Set(items): 88 bytes an entry (measured).
	function entries(a) {
		var x = a[0];
		if (x === null || typeof x !== "object") return 0;
		return (isArray(x) ? len(x) : mmax(num(x.size, 0), 0)) * 88;
	}
	sized("Map", entries);
	sized("Set", entries);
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
	// Kept copies (#952 review r952d M2): a built-in whose result is a
	// copy of its input, or sized by it, counts that result, before it is
	// made where its size is known from the input, else as soon as it is
	// made (an object's keys, an array's filter).
	function charge(n, what) { if (n >= small) check(n, what); }
	// spec (convArgs) is what it converts.
	function counted(obj, owner, name, before, after, spec) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var what = owner + name;
		define(obj, name, named(name, function () {
			var self = this, a = arguments;
			if (spec) { self = convThis(spec, self); a = convArgs(spec, a); }
			if (before) charge(before(self, a), what);
			var r = apply(orig, self, a);
			if (after) { var n = after(r, self, a); if (n >= small) made(n, what); }
			return r;
		}));
	}
	// text is the bytes of s's copy: k is the bytes a char that isn't
	// ASCII takes in it (a string of those is UTF-16: 2).
	function text(s, k) { s = Str(s); return 2 * s.length < small ? 0 : s.length * (chars(s) === 2 ? k : 1); }
	["toUpperCase", "toLowerCase", "toLocaleUpperCase", "toLocaleLowerCase"].forEach(function (name) {
		counted(S, "String.prototype.", name, function (s) { return text(s, 2); }, null, "s");
	});
	// normalize: the result's exact size, from a walk in Go before it is
	// made (normalizedSize: #952 review r952f M1, M3), whatever the form
	// (NFKD makes up to 18 chars of one, NFKC up to 18 of a few). Only
	// what it keeps: goja makes its UTF-8 copy of s and the result's
	// UTF-8 on the way, which it frees (up to 5 to 7 times the result,
	// while the call runs).
	counted(S, "String.prototype.", "normalize", function (s, a) {
		s = Str(s);
		return 36 * s.length < small ? 0 : normed(s, a[0] === undefined ? "NFC" : Str(a[0]));
	}, null, "ss");
	// A part of a string that isn't ASCII is a copy (an ASCII string's
	// shares its text): counted when it is at least an eighth of s, so
	// that finding out (a walk of s) costs no more than the copy.
	["slice", "substring", "substr", "trim", "trimStart", "trimEnd"].forEach(function (name) {
		counted(S, "String.prototype.", name, null, function (r, s) {
			var l = Str(r).length;
			if (2 * l < small) return 0;
			if (chars(r) === 2) return 2 * l;
			s = Str(s);
			return 8 * l >= s.length && chars(s) === 2 ? l : 0;
		}, "snn");
	});
	// The %-escapes: the result's exact length (ASCII, a byte a char),
	// from a walk in Go (#952 review r952e M4): a kept char is 1, an
	// encoded one 3 for each of its UTF-8 bytes (escape's: 3 up to
	// U+00FF, else 6).
	function escaped(kind, wide) {
		return function (o, a) {
			var s = Str(a[0]);
			return s.length * wide < small ? 0 : encoded(s, kind);
		};
	}
	counted(globalThis, "", "encodeURIComponent", escaped(0, 9), null, "-s");
	counted(globalThis, "", "encodeURI", escaped(1, 9), null, "-s");
	counted(globalThis, "", "escape", escaped(2, 6), null, "-s");
	// A decoded string's size isn't known until it is made (an escape is
	// one char or none of a UTF-8 run): counted as soon as it is.
	["decodeURIComponent", "decodeURI", "unescape"].forEach(function (name) {
		counted(globalThis, "", name, null, function (r) {
			var l = Str(r).length;
			return 2 * l < small ? 0 : l * chars(r);
		});
	});
	// An object's keys, values or [key, value] pairs: before, for an
	// array or a string (its length), else after (the result's).
	function keyed(unit) {
		return [function (o, a) {
			var x = a[0];
			return isArray(x) || typeof x === "string" ? len(x) * unit : 0;
		}, function (r, o, a) {
			var x = a[0];
			return isArray(x) || typeof x === "string" ? 0 : len(r) * unit;
		}];
	}
	[["keys", 40], ["values", elem], ["entries", spread], ["getOwnPropertyNames", 40]].forEach(function (kv) {
		var f = keyed(kv[1]);
		counted(Object, "Object.", kv[0], f[0], f[1]);
	});
	counted(Object, "Object.", "getOwnPropertyDescriptors", function (o, a) {
		var x = a[0];
		return x === null || x === undefined ? 0 : ownNames(Object(x)).length * spread;
	});
	// Object.assign adds each source's properties to its target, and
	// fromEntries makes an object of an iterable's pairs (measured: 102
	// and 118 bytes each).
	counted(Object, "Object.", "assign", function (o, a) {
		var n = 0;
		for (var i = 1; i < a.length && n < big; i++) {
			var x = a[i];
			if (x === null || x === undefined) continue;
			n += isArray(x) || typeof x === "string" ? len(x) : objectKeys(x).length;
		}
		return n * 104;
	});
	counted(Object, "Object.", "fromEntries", function (o, a) {
		var x = a[0];
		if (x === null || typeof x !== "object") return 0;
		return (isArray(x) ? len(x) : mmax(num(x.size, 0), 0)) * 104;
	});
	// Copies of an array, whole or in part.
	counted(A, "Array.prototype.", "filter", null, function (r) { return len(r) * elem; });
	["toReversed", "toSorted", "with"].forEach(function (name) {
		counted(A, "Array.prototype.", name, function (o) { return len(o) * elem; });
	});
	counted(A, "Array.prototype.", "toSpliced", function (o, a) { return (len(o) + mmax(a.length - 2, 0)) * elem; }, null, "-nn");
	counted(A, "Array.prototype.", "splice", function (o, a) { return (a.length < 2 ? len(o) : mmin(mmax(num(a[1], 0), 0), len(o))) * elem; }, null, "-nn");
	// match: a global regexp's matches (a string each: 32 bytes).
	counted(S, "String.prototype.", "match", null, function (r) { return r === null ? 0 : len(r) * 2 * elem; });
	// A typed array's copies (its own constructor, not the proxy).
	(function () {
		var T = getProto(Int8Array.prototype);
		["toReversed", "toSorted", "with"].forEach(function (name) {
			counted(T, "%TypedArray%.prototype.", name, function (o) {
				var u = 1;
				try { u = num(o.BYTES_PER_ELEMENT, 1); } catch (e) {}
				return len(o) * u;
			});
		});
	})();
	// JSON.parse: what goja keeps of each array, object, string and
	// number it makes, from a scan of the text's structure in Go
	// (jsonCost: #952 review r952f M2), and its stack for a text nested
	// deep. A text under 212 chars makes less than small: nested arrays
	// ([[[]]]) are the most a char, 304 bytes (#952 review r952g S2).
	// One nested too deep for goja's stack fails.
	(function () {
		var orig = JSON.parse;
		define(JSON, "parse", named("parse", function (t, reviver) {
			// Its text converted once, the parse's too (#952 review r952g
			// M2); a symbol's conversion throws in the parse.
			if (typeof t === "symbol") return apply(orig, JSON, arguments);
			var s = Str(t);
			if (s.length * 310 >= small) {
				var n = marks(s);
				charge(n, n >= deepest ? "JSON.parse of a text nested deeper than its stack can go" : "JSON.parse");
			}
			return apply(orig, JSON, [s, reviver]);
		}));
	})();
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
	// JSON.parse's scan stops past what any value may take.
	budget := m.Budget()
	if budget <= 0 {
		budget = math.MaxInt64
	}
	_, err = fn(goja.Undefined(), vm.ToValue(checker(m.Check)), vm.ToValue(checker(m.Fits)), vm.ToValue(checker(m.Made)),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(textWidth(call.Argument(0))) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsonCostUpTo(call.Argument(0), budget)) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(escapedLen(call.Argument(0), int(call.Argument(1).ToInteger())))
		}),
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(normalizedSize(call.Argument(0), call.Argument(1).String()))
		}))
	return err
}

// jsText is v as a goja string. Its kind tells goja's two forms apart:
// an all-ASCII string is a Go string, any other UTF-16 (which a slice of
// one can make, ASCII or not).
func jsText(v goja.Value) (goja.String, string, bool) {
	s, ok := v.(goja.String)
	if !ok {
		s, _ = v.ToString().(goja.String)
	}
	if s == nil {
		return nil, "", true
	}
	if reflect.ValueOf(s).Kind() == reflect.String {
		return s, s.String(), true
	}
	return s, "", false
}

// textWidth is the bytes a char of v takes in a copy goja makes: 1 when
// all its chars are ASCII, else 2. A walk in Go: a regexp's, in the
// macro's VM, was most of a Sandbox call's time on a long string.
func textWidth(v goja.Value) int64 {
	s, _, ascii := jsText(v)
	if ascii {
		return 1
	}
	for i, n := 0, s.Length(); i < n; i++ {
		if s.CharAt(i) > 0x7f {
			return 2
		}
	}
	return 1
}

// escapeKeeps are the ASCII chars encodeURIComponent (0), encodeURI (1)
// and escape (2) leave as they are.
var escapeKeeps = [3]string{
	"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()",
	"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'();/?:@&=+$,#",
	"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789@*_+-./",
}

// escapedLen is the length of kind's (see escapeKeeps) result for v: a
// kept char is 1; an encoded one is %XX for each of its UTF-8 bytes (a
// surrogate pair's 4), or escape's %XX up to U+00FF and %uXXXX above.
func escapedLen(v goja.Value, kind int) int64 {
	if kind < 0 || kind >= len(escapeKeeps) {
		return 0
	}
	var keep [128]bool
	for i := 0; i < len(escapeKeeps[kind]); i++ {
		keep[escapeKeeps[kind][i]] = true
	}
	s, text, ascii := jsText(v)
	var n int64
	if ascii {
		for i := 0; i < len(text); i++ {
			if c := text[i]; c < 0x80 && keep[c] {
				n++
			} else {
				n += 3
			}
		}
		return n
	}
	l := s.Length()
	for i := 0; i < l; i++ {
		c := s.CharAt(i)
		switch {
		case c < 0x80 && keep[c]:
			n++
		case c < 0x80:
			n += 3
		case kind == 2 && c < 0x100:
			n += 3
		case kind == 2:
			n += 6
		case c < 0x800:
			n += 6
		case c >= 0xd800 && c < 0xdc00 && i+1 < l && s.CharAt(i+1) >= 0xdc00 && s.CharAt(i+1) < 0xe000:
			n += 12
			i++
		default:
			n += 9
		}
	}
	return n
}
