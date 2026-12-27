package macro

import (
	"fmt"
	"math"
	"reflect"
	"runtime/metrics"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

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
const jsMemPrelude = `(function (count, fits, record, width, marks, encoded, normed, kind, quoted, scale, iters, parts, calm, quiet, ctor, put, enter, leave, locale, glue1, glue2, allocs, junk, jwin, clock, jq, tooDeep, nest) {
	"use strict";
	// The bytes goja takes for an item of an array it makes in one step
	// (elem: a value), more for one it grows an item at a time (grown,
	// spread: the growth's garbage included), or makes dense from a sparse
	// one at an eighth of the way (densified), measured on goja, and what
	// an array push, unshift or splice grows holds past its items at the
	// growth, an item it has (regrown: the old copy, garbage).
	var small = 65536, elem = 16, densified = 40, regrown = 20, grown = 128, spread = 640, big = 1e15, quick = 1 << 24, deepest = 4611686018427387904;
	// sourced is how many of an array's items an iteration of it has
	// counted (jsIters.source), or a fill made (#959 review r1016a M2).
	var sourced = new WeakMap();
	var apply = Reflect.apply, construct = Reflect.construct, defineProperty = Object.defineProperty,
		getProto = Object.getPrototypeOf, setProto = Object.setPrototypeOf, objectKeys = Object.keys, isArray = Array.isArray, create = Object.create,
		mmax = Math.max, mmin = Math.min, trunc = Math.trunc, Num = Number, Str = String, Obj = Object,
		Prox = Proxy, MapC = Map, SetC = Set, mapGet = Map.prototype.get, mapSet = Map.prototype.set,
		mapHas = Map.prototype.has, indexOf = String.prototype.indexOf,
		RE = RegExp, RP = RegExp.prototype, reExec = RP.exec, reReplace = RP[Symbol.replace],
		strReplace = String.prototype.replace, strReplaceAll = String.prototype.replaceAll,
		strSlice = String.prototype.slice, arrJoin = Array.prototype.join, arrPush = Array.prototype.push, arrUnshift = Array.prototype.unshift,
		strRepeat = String.prototype.repeat, arrForEach = Array.prototype.forEach, arrConcat = Array.prototype.concat,
		ownDesc = Object.getOwnPropertyDescriptor, ownNames = Object.getOwnPropertyNames,
		ownSymbols = Object.getOwnPropertySymbols, reflectGet = Reflect.get,
		reflectSet = Reflect.set, reflectDelete = Reflect.deleteProperty, reflectDefine = Reflect.defineProperty,
		reflectOwnKeys = Reflect.ownKeys, reflectOwnDesc = Reflect.getOwnPropertyDescriptor,
		reSource = Object.getOwnPropertyDescriptor(RegExp.prototype, "source").get,
		reFlags = Object.getOwnPropertyDescriptor(RegExp.prototype, "flags").get,
		symIterator = Symbol.iterator, symReplace = Symbol.replace, symSplit = Symbol.split, symMatch = Symbol.match,
		symSpreadable = Symbol.isConcatSpreadable,
		reSplit = RP[Symbol.split], reMatch = RP[Symbol.match], TypeErr = TypeError,
		call = Function.prototype.call, bind = Function.prototype.bind, callF = apply(bind, call, [call]),
		mapSize = ownDesc(Map.prototype, "size").get, setSize = ownDesc(Set.prototype, "size").get,
		bufBytes = ownDesc(ArrayBuffer.prototype, "byteLength").get,
		TA = getProto(Int8Array.prototype), taLength = ownDesc(TA, "length").get, taBytes = ownDesc(TA, "byteLength").get,
		isExt = Object.isExtensible, wmSet = WeakMap.prototype.set;
	// noSym throws as ToString does on a Symbol, which the String
	// function names instead: a join's items and separator test for one
	// before Str, inline, so a conversion costs no call depth of the
	// prelude's (#952 review r952p M1).
	function noSym() { throw new TypeErr("Cannot convert a Symbol value to a string"); }
	function define(obj, name, f) {
		defineProperty(obj, name, { value: f, writable: true, configurable: true, enumerable: false });
	}
	// fresh is a list of the prelude's own, with no prototype: an item
	// written to it is its own (CreateDataProperty), never an
	// Array.prototype setter the macro defined (#952 review r952l 4a).
	// One given back is given Array.prototype first (own).
	var ArrC = Array, AP = Array.prototype;
	function fresh() { var a = []; setProto(a, null); return a; }
	function own(a) { setProto(a, AP); return a; }
	function named(name, f) { defineProperty(f, "name", { value: name, configurable: true }); return f; }
	// spent is what the prelude has counted so far (check and made): a
	// built-in's share is what it grew by while the built-in ran.
	var spent = 0;
	function check(n, what) { spent += n; count(n, what); }
	// steps counts n a small at a time (the Meter takes no less, so a
	// last part under a small is left to its polls): an estimate past what is kept
	// (garbage a rebase collects) can't fail a value that fits, as one
	// check of it all could (#952 review r952k M1).
	function steps(n, what) {
		for (; n > small; n -= small) check(small, what);
		if (n > 0) check(n, what);
	}
	function made(n, what) { spent += n; record(n, what); }
	// est is a check's size before it is counted: the size itself (scale
	// 1), or less in a test that makes the checks miss on purpose, so
	// that the backstop is what has to catch it.
	function est(n) { return n * scale; }
	// The backstop (#952 review r952h B1): once a built-in has made its
	// result, the result's real size (measured, below) is counted when
	// it is more than the built-in counted while it ran. Whatever a
	// check before it got wrong (a value read twice, a conversion, a
	// case no check knows), a call goes over by no more than its own
	// result. Results under small are left to the Meter's own polls, as
	// every value under small is.
	function back(r, charged, what, measure) {
		var m = (measure || measured)(r);
		if (m >= small && m > charged) check(m - charged, what);
	}
	// measured is a string's bytes (a char's width each) or an array's
	// items; anything else 0.
	function measured(r) {
		if (typeof r === "string") { var l = r.length; return 2 * l < small ? 0 : l * width(r); }
		return isArray(r) ? len(r) * elem : 0;
	}
	// built is a string a builder made (a join, a replace), or an array
	// grown an item at a time: its buffer may be up to twice its length.
	function built(r) { return 2 * measured(r); }
	// pieces is an array of strings (a split): an item and its string.
	function pieces(r) { return isArray(r) ? len(r) * 3 * elem : 0; }
	function sizeOf(getter, unit) {
		return function (r) { try { return apply(getter, r, []) * unit; } catch (e) { return 0; } };
	}
	var mapBytes = sizeOf(mapSize, 88), setBytes = sizeOf(setSize, 88), bufferBytes = sizeOf(bufBytes, 1), typedBytes = sizeOf(taBytes, 1);
	// A value a built-in reads twice is read once (#952 review r952h
	// B2): an array a Proxy isn't (plainArr, in Go) has a length nothing
	// can change, but another object's length (a getter, a Proxy's get)
	// may give the check one size and the built-in another. Such an
	// object is given to the built-in as locked: a Proxy of it whose
	// length is the one the check read, and key, if given, the value
	// read for it; everything else is the object's own. Its target is
	// a stand-in that has those two and inherits the rest from the
	// object, with no get trap: goja takes an item a get trap gives as
	// there, so that a hole would come back as an undefined that is
	// there (slice, map and concat of {length: 3, 1: "b"} filled their
	// holes). Writes, deletes and the object's own keys go to the
	// object itself (#952 review r952i, found by its same-results test).
	// kind (in Go) is 1 for an array a Proxy isn't, 2 for a Proxy (3, 4:
	// a Number or String object).
	function plainArr(o) { return kind(o) === 1; }
	// stable is an object whose length and items are read as they are
	// (no stand-in needed): an array a Proxy isn't, or a Proxy that
	// reads through to one (under, in Go: no get trap), so that a
	// getter's this is the Proxy and its length the live one, as
	// without the Sandbox (#952 review r952k M3).
	function stable(o) { return !isObj(o) || kind(o) === 1 || kind(o) === 2 && under(o) !== null; }
	// under is the array a Proxy (of a Proxy ...) reads through to: one
	// a Proxy isn't, under handlers with no get trap, else null. A
	// handler's get is looked up on it and its prototypes as goja does,
	// without running any code: a Proxy among them, or a get there (a
	// value or a getter), is a trap.
	function under(o) {
		for (var x = o, p; kind(x) === 2; x = p[0]) {
			p = parts(x);
			if (p === null) return null;
			for (var h = p[1]; h !== null; h = getProto(h)) if (kind(h) === 2 || ownDesc(h, "get") !== undefined) return null;
		}
		return kind(x) === 1 ? x : null;
	}
	function locked(o, l, key, value) {
		// An array's stand-in (a Proxy of an Array subclass instance) is
		// an array, so that the Proxy is one too: Array.isArray, and a
		// result made by its constructor (species), as without the
		// Sandbox (#952 review r952j 1). Its length is its own, which an
		// array keeps unconfigurable.
		var arr = isArray(o) && l <= 4294967295, t;
		if (arr) {
			t = [];
			t.length = l;
			setProto(t, o);
		} else {
			t = create(o);
			defineProperty(t, "length", { value: l, writable: true, configurable: true });
		}
		if (key !== undefined) defineProperty(t, key, { value: value, writable: true, configurable: true });
		// An array's stand-in keeps its length with the object's as it
		// is written through it (a push to a stand-in that escaped as a
		// get trap's receiver: #952 review r952k M3), and reports an
		// unconfigurable value the object can't change (a frozen
		// array's length and items) as it is, made the stand-in's own
		// first: a Proxy can't report one its target doesn't have.
		function follow(k, v) {
			if (!arr || !ownDesc(t, "length").writable) return;
			if (k === "length") { if (typeof v === "number" && v === v >>> 0) t.length = v; }
			else if (isIndex(k) && +k >= t.length) t.length = +k + 1;
		}
		return new Prox(t, {
			set: function (_, k, v) {
				var ok = apply(reflectSet, null, [o, k, v]);
				if (ok) follow(k, v);
				return ok;
			},
			deleteProperty: function (_, k) { return apply(reflectDelete, null, [o, k]); },
			defineProperty: function (_, k, d) {
				var ok = apply(reflectDefine, null, [o, k, d]);
				if (ok && "value" in d) follow(k, d.value);
				return ok;
			},
			ownKeys: function () { return apply(reflectOwnKeys, null, [o]); },
			getOwnPropertyDescriptor: function (_, k) {
				var d = apply(reflectOwnDesc, null, [o, k]);
				if (d === undefined || d.configurable) return d;
				if (arr && k === "length") {
					if (!d.writable && ownDesc(t, "length").writable) { t.length = d.value; defineProperty(t, "length", { writable: false }); }
				} else if ("get" in d || !d.writable) {
					var c = ownDesc(t, k);
					if (c === undefined || c.configurable) defineProperty(t, k, d);
				} else d.configurable = true;
				return d;
			},
			getPrototypeOf: function () { return getProto(o); },
		});
	}
	function isIndex(k) { return typeof k === "string" && Str(k >>> 0) === k && k !== "4294967295"; }
	// given is a callback for a built-in given p, the stand-in locked
	// made of o: it is called with o where the built-in gives it p, so
	// that the callback's array (map's third argument) is the object
	// itself, as without the Sandbox: Object.freeze or
	// preventExtensions of it act on it (#952 review r952j 2).
	function given(f, p, o) {
		if (typeof f !== "function" || p === o) return f;
		return function () {
			var b = fresh();
			for (var i = 0; i < arguments.length; i++) b[i] = arguments[i] === p ? o : arguments[i];
			return apply(f, this, b);
		};
	}
	// snap is an array-like's items in a new array, read once each (its
	// length too), counted first; with holes, its missing items missing.
	function snap(o, what, holes) {
		var l = len(o), n = est(l * grown);
		if (n >= small) check(n, what);
		var out = fresh();
		for (var i = 0; i < l; i++) if (!holes || i in o) out[i] = o[i];
		out.length = l;
		return own(out);
	}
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
			if (out === a) { out = fresh(); for (var j = 0; j < a.length; j++) out[j] = a[j]; }
			out[i] = k === "n" ? +v : Str(v);
		}
		return out;
	}
	// wrap makes obj[name] check the size its arguments would make first;
	// with peek, only that it fits, and with keep, the size of the value
	// it makes that may be kept (an iterator's spread into an array).
	// spec (convArgs) is what it converts. With lock, an array method's
	// this is locked (stable), and with lock "cb" its callback (the first
	// argument) is given the object, not the stand-in (given); with
	// same, its result is this (not measured).
	function wrap(obj, owner, name, size, peek, keep, spec, lock, same) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var what = owner + name;
		function early(m) { if (est(m) >= small) fits(est(m), what); }
		var f = named(name, function () {
			var self = this, a = arguments, s0 = spent, o = self;
			if (spec) { self = convThis(spec, self); a = convArgs(spec, a); }
			if (lock && !stable(self)) {
				self = locked(self, len(self));
				if (lock === "cb" && a.length > 0) { var b = fresh(); for (var i = 0; i < a.length; i++) b[i] = a[i]; b[0] = given(b[0], self, o); a = b; }
			}
			var n = est(size(self, a, early));
			if (n >= small) (peek ? fits : check)(n, what);
			if (keep) { n = est(keep(self, a)); if (n >= small) check(n, what); }
			var r = apply(orig, self, a);
			if (same) return self === o ? r : o;
			back(r, spent - s0, what);
			return r;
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
		var p = { lit: repl.length, whole: 0, pre: 0, post: 0, groups: fresh() }, rl = repl.length, counts = create(null);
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
		var L = s.length, parsed = fresh(), pending = 0;
		if (est(L) >= small) check(est(L), what);
		return function () {
			var a = arguments, k = a.length - 2, m = Str(a[0]), at = a[k];
			var p = parsed[k] || (parsed[k] = subst(repl, k));
			pending += est(2 * size(p, L, at, m.length, a));
			if (pending >= small) { check(pending, what); pending = 0; }
			var out = fresh(), from = 0, rl = repl.length;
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
			pending += est(size(r));
			if (pending >= small) { check(pending, what); pending = 0; }
			return r;
		};
	}
	var S = String.prototype, A = Array.prototype;
	// A map's or filter's result is made by this's constructor's
	// [Symbol.species]: an object that isn't an array (a species that
	// makes {}) takes about 120 bytes an item written to it, which the
	// backstop doesn't measure (#952 review r952k M2). Unless this's
	// result is sure to be a plain array (arraySpecies, found without
	// running any code), the callback is counted as it is called, a
	// unit each, a small at a time (the Meter takes no less), so that a
	// count too high is corrected by the Meter's rebase.
	var noDesc = {}, symSpecies = Symbol.species, speciesGet = ownDesc(Array, symSpecies).get;
	function lookup(o, key) {
		for (var x = o; x !== null; x = getProto(x)) {
			if (kind(x) === 2) return noDesc;
			var d = ownDesc(x, key);
			if (d !== undefined) return d;
		}
		return undefined;
	}
	function arraySpecies(o) {
		var x = kind(o) === 1 ? o : kind(o) === 2 ? under(o) : null;
		if (x === null) return false;
		var d = lookup(x, "constructor");
		if (d === noDesc || d !== undefined && !("value" in d)) return false;
		var c = d === undefined ? undefined : d.value;
		if (c === undefined) return true;
		if (!isObj(c)) return false;
		d = lookup(c, symSpecies);
		if (d === noDesc) return false;
		var sp = d === undefined ? undefined : "value" in d ? d.value : d.get === speciesGet ? c : noDesc;
		return sp == null || sp === ArrC;
	}
	function written(o, a, unit, what) {
		var f = a[0];
		if (typeof f !== "function" || arraySpecies(o)) return;
		if (stable(o) && est(len(o) * unit) < small) return;
		// Its three arguments, as map and filter give them, by a bound
		// call: arguments and Reflect.apply made a subclass's map 15 times
		// as slow as without the Sandbox (#952 review r952l S1).
		// A check every small (the Meter takes no less).
		var n = est(unit), calls = 0, every = trunc((small + n - 1) / n);
		if (!(n > 0)) return;
		a[0] = function (v, i, o) {
			if (++calls >= every) { calls = 0; check(every * n, what); }
			return callF(f, this, v, i, o);
		};
	}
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
		var re = this, what = via || "RegExp.prototype[Symbol.replace]", s0 = spent;
		via = null;
		if (re === null || typeof re !== "object" && typeof re !== "function") return apply(reReplace, re, arguments);
		var s = Str(str), r;
		if (typeof repl === "function") {
			if (est(s.length) >= small) check(est(s.length), what);
			r = apply(reReplace, re, [s, accumulate(repl, what, function (r) { return Str(r).length; })]);
		} else {
			repl = Str(repl);
			if (!plain(re)) r = apply(reReplace, re, [s, substitute(s, repl, what)]);
			else {
				var flags = apply(reFlags, re, []), global = apply(indexOf, flags, ["g"]) >= 0;
				var li = re.lastIndex, start = !global && apply(indexOf, flags, ["y"]) >= 0 && li > 0 ? trunc(li) : 0;
				// twice its text's size (measured)
				var n = est(2 * replaced(s, re, repl, global, start, function (m) { if (est(2 * m) >= small) fits(est(2 * m), what); }));
				if (n >= small) check(n, what);
				r = apply(reReplace, re, [s, repl]);
			}
		}
		back(r, spent - s0, what, built);
		return r;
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
			var s = Str(this), s0 = spent;
			pat = Str(pat);
			if (typeof repl === "function") {
				if (est(s.length) >= small) check(est(s.length), what);
				repl = accumulate(repl, what, function (r) { return Str(r).length; });
			} else {
				repl = Str(repl);
				var n = est(2 * replaced(s, pat, repl, name === "replaceAll", 0, function (m) { if (est(2 * m) >= small) fits(est(2 * m), what); }));
				if (n >= small) check(n, what);
			}
			var r = apply(orig, s, [pat, repl]);
			back(r, spent - s0, what, built);
			return r;
		}));
	});
	(function () {
		// split: k pieces of s (3 values each), and a copy of s's text when
		// it isn't ASCII. A regexp's [Symbol.split] is checked here, called
		// by String.prototype.split or not (#952 review r952h B1); the
		// limit and the text are converted once.
		function splitSize(s, sep, limit, what) {
			if ((s.length + 1) * 3 * elem < small) return;
			var k = 1;
			if (!isRegExp(sep) && Str(sep) === "") k = s.length;
			else matches(s, isRegExp(sep) ? sep : Str(sep), true, function () { k++; });
			if (limit !== undefined) k = mmin(k, num(limit, 0) >>> 0);
			// A non-ASCII string's pieces are copies of its text.
			var text = 2 * s.length >= small && chars(s) === 2 ? 2 * s.length : 0;
			var n = est(k * 3 * elem + text);
			if (n >= small) check(n, what);
		}
		define(RP, symSplit, named("[Symbol.split]", function (str, limit) {
			var re = this, what = "RegExp.prototype[Symbol.split]";
			if (!isRegExp(re)) return apply(reSplit, re, arguments);
			var s = Str(str), s0 = spent;
			if (isObj(limit)) limit = +limit;
			splitSize(s, re, limit, what);
			var r = apply(reSplit, re, [s, limit]);
			back(r, spent - s0, what, pieces);
			return r;
		}));
		var orig = S.split;
		define(S, "split", named("split", function (sep, limit) {
			if (this == null) return apply(orig, this, arguments);
			// As goja reads them, each once: a separator's
			// [Symbol.split] (a regexp's is checked above; another's is
			// the macro's own code), else this, the limit and the
			// separator (#952 review r952g M2).
			var splitter = isObj(sep) ? sep[symSplit] : undefined;
			if (splitter != null) return apply(splitter, sep, [this, limit]);
			var s = Str(this), s0 = spent;
			if (isObj(limit)) limit = +limit;
			if (sep !== undefined) {
				sep = Str(sep);
				splitSize(s, sep, limit, "String.prototype.split");
			}
			var r = apply(orig, s, [sep, limit]);
			back(r, spent - s0, "String.prototype.split", pieces);
			return r;
		}));
	})();
	// fill sets the items of an array in place, but makes them first in a
	// sparse one (new Array(n)), whose first or last item is missing. Its
	// result is its this, made before the call: it has no backstop, and
	// its size is the span it fills, read once (a locked this).
	//
	// A sparse plain array that fill fills whole has its last item set
	// first: goja then makes it dense once, at an eighth of the way, with
	// a slot an item, 40 bytes an item made and 16 kept, where filling it
	// from its first item made it dense at every growth, 157 bytes an
	// item, and was counted 128 (#959 review r1016a S1: new
	// Array(1e6).fill(1.5) and a for-of failed at 1.35 times what they
	// take). It is counted the 40 it makes (densified), the rebase after
	// crediting the 24 of them that are garbage (#959 review r1016e M1:
	// counted 16, a fill alone passed at 1.58 times the budget), asked
	// before the write that makes it dense (#959 review r1016f S1: a fill
	// of an array made twice as long as its items failed only once the
	// heap was 1.53 times the budget). Its last
	// item is what fill sets there; a calm array with quiet prototypes
	// and room for items has no setter or trap to see the order. Its
	// items are then counted, all one value: an iteration of it doesn't
	// count them again (sourced). A dense array's fill makes nothing.
	wrap(A, "Array.prototype.", "fill", function (o, a) {
		var n = span(o, a, 1, 2), l = len(o), whole = l > 0 && n === l, dense = l > 0 && 0 in o && (l - 1) in o;
		if (!dense && whole && n * grown >= small && !((l - 1) in o) && calm(o) && isExt(o) && quiet()) {
			// Asked before the write, which makes the array dense.
			var m = est(n * densified);
			if (m >= small) check(m, "Array.prototype.fill");
			o[l - 1] = a[0];
			if (whole && kind(o) === 1) apply(wmSet, sourced, [o, l]);
			return 0;
		}
		if (whole && kind(o) === 1) apply(wmSet, sourced, [o, l]);
		return n * (dense ? elem : grown);
	}, false, null, "--nn", true, true);
	// join reads each item once and converts it once (#952 review r952h
	// M2, S1): a length getter, a Proxy or an item's toString can't give
	// the check one text and the join another. The items' texts are put
	// together by the built-in join, which takes about three times the
	// text's size (measured), a chunk (65536 items) at a time: a list of
	// every item's text took about 32 bytes an item more than the text,
	// uncounted (#952 review r952i 1). toString is join (it calls
	// this.join), and toLocaleString is join with each item's
	// toLocaleString.
	var origJoin = A.join;
	// rep is s n times, put together by doubling: the built-in repeat
	// gave one copy too few of a text past ASCII ("\u20ac".repeat(2) was
	// one char: #952 review r952l M3).
	function rep(s, n) {
		var r = "";
		for (; n > 0; n = trunc(n / 2)) {
			if (n % 2 === 1) r += s;
			if (n > 1) s += s;
		}
		return r;
	}
	// A join inside itself (an item's toString or getter joining the
	// array again, or an array that holds itself) is joined again, as
	// without the Sandbox: one that ends by itself gives its text. Three
	// things keep the joins running inside each other in bounds:
	//
	// held is the texts they hold so far, each a level's partial text
	// (3 bytes a char, as the result's own check) and lvl for the level
	// itself, counted as it grows (hold), a small at a time, and let go
	// (unhold) when its level ends or throws: each level counted its text
	// only at its end, so 40 levels inside each other held 4.2 times a
	// 64 MiB budget, and peaked at 7.4 times (#952 review r952n M1).
	// hchk is how much of held is counted.
	//
	// enter and leave (Go: jsMemChecks) count the joins running inside
	// each other, which fail past JSJoinNest, before Go's stack would
	// end the process, as one inside itself that never ends did with
	// MaxDepth off (#952 review r952n S1). And enter gives back the
	// call-depth frames the Sandbox's own calls take (jsFrames: the
	// wrapper, joinItems, forEach and its callback, the item's
	// conversion), and leave takes them again, so that an array inside an array costs no
	// MacroLimits.MaxDepth frames, as goja's own join (Go) costs none: a
	// nested array 199 levels deep failed with RecursionError (#952
	// review r952n M2). A macro's own toString still costs its frames,
	// as without the Sandbox.
	//
	// The functions joinItems declares are outside its try: goja
	// compiled one declared inside it wrongly (a Go panic, index out of
	// range, on the first join).
	//
	// Each item read costs a part's slot (elem, held while its level
	// is) and the garbage its read and conversion make (jgarb, counted
	// as it is made, so the Meter collects it near the budget), and
	// each level lvl held and jlgarb garbage: measured on goja, about
	// 240 to 300 bytes an item past goja's own join and 13 KB a level
	// (7.5 KB of it live); a level only charged its text, so a deep
	// join of empty items (an array of 4096 nulls inside itself) held
	// 12 times a 64 MiB budget uncounted (#952 review r952o M2). An
	// object item is charged twice: with its conversion, a call of its
	// toString or valueOf, it makes 330 to 450 bytes (measured on
	// goja), and an array of 16,384 objects whose toString gave ""
	// inside itself peaked 1.22 times a 64 MiB budget (#952 review
	// r952p M2).
	var held = 0, hchk = 0, lvl = 8192, jgarb = 320, jlgarb = 6144;
	function hold(d, what) {
		held += d;
		for (; held - hchk >= small; hchk += small) check(small, what);
	}
	function unhold(d) { held -= d; if (hchk > held) hchk = held; }
	// garb counts garbage the joins make, a small at a time (a check
	// of less than small counts nothing).
	var gacc = 0;
	function garb(d, what) {
		gacc += d;
		for (; gacc >= small; gacc -= small) check(small, what);
	}
	// An object item's conversion runs the macro's own code (a toString
	// or valueOf), whose garbage no estimate bounds: one whose toString
	// gave 'x'.repeat(10) made about 3 KB an item and peaked 1.56 times
	// a 64 MiB budget (#952 review r952q M2). So once a join converts an
	// object, the heap's allocations (allocs: Go's, the process's) are
	// read as below, and what was allocated past what the
	// prelude counted (spent + gacc) goes to the Meter's Junk, which
	// collects the heap sooner but never fails the parse: some of it may
	// be other work's (#952 review r952r M1). It isn't capped: a toString
	// that makes one big value it drops (a 1000-element literal) makes
	// KBs a call that only this measure sees (#952 review r952s M1). jd
	// is how deep joins are; mA is -1 until the outermost converts an
	// object. The heap is read after an object once jq ns (clock) have
	// passed since the last read, the time in which a join makes at most
	// a 64th of the budget at jsJunkRate, and at least every 16 objects.
	// Read every 16 objects, a toString making 1.6 MB of literals a call
	// let 25 MiB pass between reads, and reached 1.22 times a 64 MiB
	// budget beside a held heap (#952 review r952v M2); with the reads
	// spaced by the last window's garbage, one cheap read spaced them
	// out again and calls alternating none and four pushed arrays
	// reached 4.33 times a 16 MiB budget (#952 review r952x M1). The
	// next call's garbage is taken as the most any window made over the
	// last 256 reads (mR: 16 blocks of 16 reads, mB the block being
	// read), not the last window's; over the whole join, a join beside
	// other work that once saw a big window collected before every call
	// (about 1,000 forced collections, against 40 allowed, in
	// TestParseAllocJoinOtherWork). Junk is called once the garbage read
	// since its last call (mU) is a 64th of jwin, or the next call's
	// is more than twice jwin, so that it can collect ahead of it. A
	// collection with such a next is a guess (mQ) that a window of at
	// least half of it comes next; one that collects again first was
	// other work's garbage, or the join's own read while it waited to
	// run, while next is still withheld (below): that next is
	// forgotten (mR emptied). Without that, a join
	// beside three goroutines making garbage nonstop, at 16 MiB and
	// GOMAXPROCS=2, saw one 15 MiB window and collected after nearly
	// every read for the next 256 (12,000 collections; it didn't finish
	// in 5 minutes, against 7 s before). For the 16 reads after a guess
	// (mP counts them) Junk is given no next, so a window of other
	// work's garbage costs one collection, not two at once (740 to 830
	// collections in three such joins given next throughout, 490 to 790
	// with this); after them it is given next again, since a big call
	// that comes back every so many calls is just as unmet in between:
	// given no next until the guess was met, the cheap calls between
	// filled the count to the ceiling and the next big call landed on
	// top (40 literals every 50th call and two otherwise, 1.47 times a
	// 16 MiB budget; four pushed arrays every 20th call, 1.55 times;
	// #952 review r952y M1). A collection after those 16 reads is one
	// made for that next again, and sets a new guess rather than
	// forgetting it: forgetting it there left the next big call no
	// estimate, so it started near the ceiling (40 literals every 80th
	// call and two otherwise, 1.51 times; every 150th and one
	// otherwise, 1.42 times; #952 review r952z M1). Only a next of
	// more than half the budget (jwin * 32) is withheld, and then Junk
	// is given the largest window read since the last collection (mM)
	// instead of none; such a collection that saw a window of more than
	// twice jwin was made for the join's own calls, so it forgets
	// nothing. Each collection after the 16 reads set a new guess, so a
	// guess never met (a big call every 80th, medium ones between) kept
	// next withheld most of the time, and the medium calls after a big
	// one, or the next big call, came with no collection ahead: 40
	// literals every 80th call, then eight of 14 and two otherwise,
	// reached 1.22 times a 16 MiB budget, 15 of 10 1.26 times, ten every
	// other call 1.43 times (#952 review r952aa M1). A next of up to
	// half the budget fits once collected for, so given it the join
	// collects ahead once, not twice at once; other work's 15 MiB window
	// is still withheld.
	var jd = 0, mA = -1, mS = 0, mU = 0, mB = 0, mN = 0, mI = 0, mR = [], mX = 0, mT = 0, mK = 0, mQ = 0, mP = 0, mM = 0;
	function meas() {
		var tn = clock();
		if (mA >= 0 && tn - mT < jq && ++mK < 16) return;
		var a = allocs(), s = spent + gacc, u, nx;
		mK = 0; mT = tn;
		if (mA >= 0) {
			u = a - mA - (s - mS);
			if (u > 0) mU += u;
			if (u > mB) mB = u;
			if (u > mM) mM = u;
			if (u * 2 >= mQ) mQ = 0;
			if (mQ > 0) mP++;
			if (++mN === 16) {
				mR[mI] = mB; mI = (mI + 1) & 15; mB = 0; mN = 0; mX = 0;
				for (var i = 0; i < mR.length; i++) if (mR[i] > mX) mX = mR[i];
			}
			nx = mmax(mX, mB);
			if (mU * 64 >= jwin || nx > jwin * 2) {
				var mW = mQ > 0 && mP < 16 && nx > jwin * 32;
				if (junk(est(mmax(mU, 1)), mW ? est(mM) : est(nx))) {
					a = allocs(); mT = clock();
					if (!mW) { if (nx > jwin * 2) { mQ = nx; mP = 0; } }
					else if (mM <= jwin * 2) { mR = []; mB = 0; mX = 0; mN = 0; mQ = 0; }
					mM = 0;
				}
				mU = 0;
			}
		}
		mA = a; mS = s;
	}
	function joinItems(o, l, sep, conv, what) {
		var cr = -1, ch = 0, s0, chunks, parts, n, nc = 0, seen, w, w0, c = 0, cg = 0, sym = conv === Str;
		// grow counts the text read so far (held): every small's worth
		// of it, not every 65536 parts (20000 items whose texts were 30000
		// chars each grew 9.8 times a 64 MiB budget before the first
		// check: #952 review r952j S2), and before an item that may join
		// again (an object) is converted.
		function grow() {
			var f = est(lvl + n * w + elem * parts.length);
			if (f > ch) { var d = f - ch; ch = f; hold(d, what); }
			if (c > cg) { garb(est((c - cg) * jgarb), what); cg = c; }
		}
		// make: the text read so far, which the join is about to make
		// (a chunk, the result, as goja's join grows it: three times),
		// must fit beside the live heap (fits). held is counted in
		// small steps, each of which fits when the texts are one string
		// many times (100 items each the same 1 MiB string, joined, grew
		// 109 MiB on a 64 MiB budget; 800 of them were made on a 1 GiB
		// one). This level's own held text is left out while the
		// Meter's count still has it (no rebase since the level began):
		// a Float64Array's join of 1e6 items was counted twice and
		// failed a 64 MiB budget it fits in.
		function make() {
			var f = est(n * w);
			if (f >= small) fits(f, what);
		}
		// glue joins list, whose text is k chars, as goja's join would,
		// in a string sized once (Go: jsGlue). Its size is counted by one
		// check just before it is made, so that a rebase the check makes
		// counts it on top of the live heap.
		function glue(list, k) {
			var f = est(k * w);
			if (f >= small) check(f, what);
			return apply(w === 2 ? glue2 : glue1, sep, list);
		}
		// Each loop below adds an item's text t by the same lines, not a
		// call: a call an item added a fifth to a join's time (#952 r13b).
		function more() {
			if (n * w + jgarb * c - seen >= small) {
				seen = n * w + jgarb * c;
				grow();
				make();
			}
			if (parts.length >= 65536) {
				chunks[chunks.length] = glue(parts, n - nc);
				nc = n;
				parts = fresh();
			}
		}
		// r missing items in a row: r empty parts, as one part of r - 1
		// separators.
		function holes(r) {
			if (r <= 0) return;
			parts[parts.length] = r > 1 ? (w0 === 1 ? apply(strRepeat, sep, [r - 1]) : rep(sep, r - 1)) : "";
			n += r * sep.length;
			c++;
			more();
		}
		jd++;
		try {
			ch = est(lvl);
			hold(ch, what);
			garb(est(jlgarb), what);
			// A text with a char past ASCII is UTF-16, two bytes a char: the
			// result is when its separator or any item is (w, #952 review
			// r952k S1).
			s0 = spent, chunks = fresh(), parts = fresh(), n = 0, seen = 0, w = chars(sep), w0 = w;
			// Its separators alone must fit, before the walk: a long array's
			// (a.length = 9e8; a.join("abc")) failed only once its walk had
			// read the budget's worth, past the macro's Timeout on CI (#952 r12).
			var least = est(mmax(l - 1, 0) * sep.length * w);
			if (least >= small) fits(least, what);
			var i, x, t, sl = sep.length;
			for (x = getProto(o); x !== null && kind(x) !== 2; x = getProto(x));
			// forEach reads the length again: it must be the one read (a
			// separator's toString may have pushed to the array, #952 review
			// r952l M3).
			if (kind(o) === 1 && x === null && o.length === l) {
				cr = enter(3);
				// An array a Proxy isn't (nor any of its prototypes): its
				// items are those forEach visits (it has them, or a
				// prototype does), each read once, and the rest missing,
				// skipped in Go: a join of 10 million holes took ten times
				// as long as without the Sandbox (#952 review r952k S2).
				var last = -1;
				apply(arrForEach, o, [function (v, k) {
					if (k !== last + 1) holes(k - last - 1);
					last = k;
					if (typeof v === "object" ? v !== null : typeof v === "function") { c++; grow(); meas(); }
					t = v == null ? "" : sym && typeof v === "symbol" ? noSym() : conv(v);
					parts[parts.length] = t;
					n += t.length + sl;
					c++;
					if (w === 1 && typeof v !== "number" && t.length > 0 && width(t) === 2) { w = 2; seen = 0; }
					if (n * w + jgarb * c - seen >= small || parts.length >= 65536) more();
				}]);
				holes(l - last - 1);
			} else {
				cr = enter(1);
				for (i = 0; i < l; i++) {
					var v = o[i];
					if (typeof v === "object" ? v !== null : typeof v === "function") { c++; grow(); meas(); }
					t = v == null ? "" : sym && typeof v === "symbol" ? noSym() : conv(v);
					parts[parts.length] = t;
					n += t.length + sl;
					c++;
					if (w === 1 && typeof v !== "number" && t.length > 0 && width(t) === 2) { w = 2; seen = 0; }
					if (n * w + jgarb * c - seen >= small || parts.length >= 65536) more();
				}
			}
			grow();
			make();
			if (parts.length > 0 || chunks.length === 0) chunks[chunks.length] = glue(parts, n - nc);
			var r = chunks.length === 1 ? chunks[0] : glue(chunks, n);
			back(r, spent - s0, what, built);
			return r;
		} finally {
			if (--jd === 0) { mA = -1; mK = 0; mQ = 0; mP = 0; mU = 0; mB = 0; mN = 0; mI = 0; mR = []; mX = 0; }
			unhold(ch);
			if (cr >= 0) leave(cr);
		}
	}
	define(A, "join", named("join", function (sep) {
		if (this == null) return apply(origJoin, this, arguments);
		var o = Obj(this), l = len(o);
		return joinItems(o, l, sep === undefined ? "," : typeof sep === "symbol" ? noSym() : Str(sep), Str, "Array.prototype.join");
	}));
	(function () {
		var orig = A.toLocaleString;
		if (typeof orig !== "function") return;
		define(A, "toLocaleString", named("toLocaleString", function () {
			if (this == null) return apply(orig, this, arguments);
			var o = Obj(this);
			return joinItems(o, len(o), ",", locale, "Array.prototype.toLocaleString");
		}));
	})();
	// A typed array's: its length from the built-in getter (a typed
	// array's can't change); a join of items of one or two bytes by their
	// texts' most (4 or 6 chars), of more as an array's, by their texts
	// (24 chars an item took 1.25 times the peak for a Float64Array's:
	// #952 review r952i); its toLocaleString as an array's.
	(function () {
		var join = TA.join, toLocale = TA.toLocaleString;
		function taLen(o) { try { return apply(taLength, o, []); } catch (e) { return -1; } }
		if (typeof join === "function") define(TA, "join", named("join", function (sep) {
			var l = taLen(this);
			if (l < 0) return apply(join, this, arguments);
			var s0 = spent, what = "%TypedArray%.prototype.join", u = l > 0 ? apply(taBytes, this, []) / l : 1;
			sep = sep === undefined ? "," : typeof sep === "symbol" ? noSym() : Str(sep);
			if (u > 2) return joinItems(this, l, sep, Str, what);
			var n = est(3 * l * ((u === 1 ? 4 : 6) + sep.length));
			if (n >= small) check(n, what);
			var r = apply(join, this, [sep]);
			back(r, spent - s0, what, built);
			return r;
		}));
		if (typeof toLocale === "function") define(TA, "toLocaleString", named("toLocaleString", function () {
			var l = taLen(this);
			if (l < 0) return apply(toLocale, this, arguments);
			return joinItems(this, l, ",", locale, "%TypedArray%.prototype.toLocaleString");
		}));
	})();
	wrap(A, "Array.prototype.", "map", function (o, a) {
		written(o, a, grown - 2 * elem, "Array.prototype.map");
		return len(o) * 2 * elem;
	}, false, null, null, "cb");
	wrap(A, "Array.prototype.", "slice", function (o, a) { return span(o, a, 0, 1) * grown; }, false, null, "-nn", true);
	// concat reads each piece's [Symbol.isConcatSpreadable] and length
	// once: a piece whose reads may change (not a plain array, or one
	// with its own spreadable) is given to the built-in locked with them.
	(function () {
		var orig = A.concat, what = "Array.prototype.concat";
		// One that doesn't spread is an item: given in a box (an
		// array-like of it, spread), so that the built-in can't read its
		// spreadable again. A this that doesn't spread is a box after an
		// empty array (its result is an Array, as for any non-array).
		var boxed = false;
		function box(e) {
			var b = create(null);
			b[0] = e; b.length = 1; b[symSpreadable] = true;
			boxed = true;
			return b;
		}
		function piece(e, out, at, n) {
			if (!isObj(e)) return 1;
			var sp = e[symSpreadable], spreads = sp !== undefined ? !!sp : isArray(e);
			if (!spreads) { out[at] = box(e); return 1; }
			var l = len(e);
			if (sp !== undefined || !stable(e)) {
				if (kind(e) !== 2 && est(l * grown) >= small) return present(e, l, out, at, n);
				out[at] = locked(e, l, symSpreadable, true);
				return l;
			}
			// A plain array's holes aren't items either: [].concat of
			// one with a million holes made what its few items take, but
			// was counted 122 MiB (#959).
			return est(l * grown) >= small ? nat.has(e, l) : l;
		}
		// An array-like's items are only those it has: {length: 1000000,
		// 0: 1} makes one, not a million (#952 review r952i 3). They are
		// read once, into an array of them (its holes kept) given to the
		// built-in, and counted; its length must fit at an item each
		// (elem) before they are read. A Proxy's are all it has: the
		// built-in reads each.
		function present(e, l, out, at, n) {
			if (est(l * elem) >= small) fits(est(l * elem), what);
			var c = fresh(), m = 0;
			for (var i = 0; i < l; i++) {
				if (!(i in e)) continue;
				c[i] = e[i];
				if ((++m & 65535) === 0 && est((n + 2 * m) * grown) >= small) fits(est((n + 2 * m) * grown), what);
			}
			c.length = l;
			define(c, symSpreadable, true);
			out[at] = c;
			return m;
		}
		define(A, "concat", named("concat", function () {
			if (this == null) return apply(orig, this, arguments);
			var s0 = spent, self = fresh(), args = fresh();
			self[0] = Obj(this);
			// The built-in asks first whether this is an array (a
			// revoked Proxy throws there, #952 review r952k).
			isArray(self[0]);
			for (var i = 0; i < arguments.length; i++) args[i] = arguments[i];
			boxed = false;
			var n = piece(self[0], self, 0, 0), first = self[0];
			if (boxed) {
				first = fresh();
				define(first, symSpreadable, true);
				var c = fresh();
				c[0] = self[0];
				for (var b = 0; b < args.length; b++) c[b + 1] = args[b];
				args = c;
			}
			for (var j = first === self[0] ? 0 : 1; j < args.length && n < big; j++) n += piece(args[j], args, j, n);
			n = est(n * grown);
			if (n >= small) check(n, what);
			var r = apply(orig, first, args);
			back(r, spent - s0, what, items);
			return r;
		}));
		// items is what the result's items take, its holes none: [].concat
		// of an array of 2,000,000 holes made a slot for each item it has,
		// but was measured 16 bytes a hole, and failed a 16 MiB budget
		// (#959 review r1016a S2).
		function items(r) { return isArray(r) ? nat.has(r, len(r)) * elem : 0; }
	})();
	(function () {
		// flat: the items of the nested arrays, flattened here, each
		// array's length and each item read once (#952 review r952h B2).
		// While it reads, what it holds must fit: the items so far (at
		// three an item, the list and the copy its growing makes: at
		// two, an array too big failed only once 48 million items were
		// read, in a loop that ran past the macro's Timeout on CI, #952
		// r12) and its stack of the arrays it is in (four lists, an item each
		// a level), so that an array inside itself fails once the copies
		// or the levels are more than is left. The items are counted as they are
		// made, at twice an item each, so that the count sees the list
		// grow and a rebase collects what its growing left behind (a
		// check of what it holds alone never rebased until the list was
		// nearly the budget, by when its old copies had grown the heap
		// to half as much again); the rest of grown an item is counted at
		// the end. A nested array is no item of the result: it was
		// counted as one, 48 MiB for a 200000-deep nesting that made 3
		// (#952 review r952i 3).
		// A plain array's result is the flat array, made here. Any other
		// (its constructor's [Symbol.species], made first, as the
		// built-in reads it: #952 review r952l M3) is given each item as
		// it is found, as the built-in does (CreateDataProperty), each
		// counted at grown before it is written: a species that makes {}
		// keeps more an item than the backstop measures, and an object
		// that isn't an array none (#952 review r952l M1).
		// Reads are the built-in's, in its order: this's length, then the
		// depth, then the species, then each item (has, then get) and an
		// array item's length. Plain arrays copied together (batch) are
		// read later than that, so only while no read can run code:
		// they and the array they are in are calm (in Go: no
		// accessors, Array.prototype theirs) and Array.prototype and
		// Object.prototype have no items (quiet); any other read flushes
		// them first, and may have run code (ep counts such reads), so
		// what was calm is looked at again after it.
		var orig = A.flat, what = "Array.prototype.flat", piece = 1024, batchMost = 64 * small / (3 * elem), few = 32;
		// speciesOf is ArraySpeciesCreate(o, 0) as goja's, or null for a
		// plain array.
		function speciesOf(o) {
			if (!isArray(o)) return null;
			var c = o.constructor;
			if (isObj(c)) {
				c = c[symSpecies];
				if (c === null) c = undefined;
			}
			if (c === undefined) return null;
			if (!isObj(c) || !ctor(c)) throw new TypeErr("Species is not a constructor");
			return c === ArrC ? null : construct(c, [0]);
		}
		define(A, "flat", named("flat", function (depth) {
			if (this == null) return apply(orig, this, arguments);
			var o = Obj(this), l0 = len(o), d = arguments.length > 0 ? num(depth, 0) : 1, into = speciesOf(o);
			var s0 = spent, tot = 0, kept = 0, seen = 0, deep = 0, made = 0, chg = 0, pend = 0, n0 = est(grown);
			var out = fresh(), k = 0, t = 0, parts = fresh(), ci = 0, batch = fresh(), bl = 0, bn = 0, ep = 0, pe = -1, pq = false;
			// The stack: each array the walk is in, its length and next
			// index, and when it was last found calm and quiet (ep), or
			// that it isn't calm (-2); its depth is d - t.
			var arrs = fresh(), ls = fresh(), is = fresh(), qe = fresh();
			arrs[0] = o; ls[0] = l0; is[0] = 0; qe[0] = -1;
			// An array found not calm is never batched from again
			// (-2): reading it in order is always right, and looking at
			// it again an item took the prototypes' scan (quiet) an item,
			// 3.5 to 8 times flat's time (#952 review r952m M3). quiet is
			// scanned again only for a calm array, once code may have run.
			function quietAt(t) {
				var v = qe[t];
				if (v === ep) return true;
				if (v === -2) return false;
				if (!calm(arrs[t])) { qe[t] = -2; return false; }
				if (pe !== ep) { pq = quiet(); pe = ep; }
				if (pq) qe[t] = ep;
				return pq;
			}
			function item(e) {
				out[ci++] = e; k++; tot += 3 * elem; kept += grown; made += 2 * elem;
				if (made - chg >= small) { check(est(made - chg), what); chg = made; }
			}
			function flush() {
				if (bl === 0) return;
				var j;
				if (bn <= few) {
					// A few items are copied here, as the walk's: a list
					// of their own took a piece each ([[1], 1] alternating
					// failed at about half its budget: #952 review r952l
					// S4).
					for (j = 0; j < bl; j++) {
						var b = batch[j], bnl = b.length;
						for (var m = 0; m < bnl; m++) if (m in b) item(b[m]);
					}
					bl = 0; bn = 0;
					return;
				}
				var size = piece + (bl + bn * 3) * elem;
				if (est(tot + size) >= small) fits(est(tot + size), what);
				batch.length = bl;
				var p = apply(orig, batch, [1]);
				setProto(p, null);
				batch = fresh(); bl = 0; bn = 0;
				if (ci > 0) { parts[parts.length] = out; out = fresh(); ci = 0; }
				parts[parts.length] = p;
				k += p.length; tot += piece + 3 * elem * p.length; kept += grown * p.length; made += piece + 2 * elem * p.length;
				if (made - chg >= small) { check(est(made - chg), what); chg = made; }
			}
			while (t >= 0) {
				var i = is[t];
				if (i >= ls[t]) { t--; continue; }
				is[t] = i + 1;
				// Whether a is calm and quiet is looked at only where it
				// matters: a batch to keep or an item that may join one
				// (a level whose items are the result's would scan quiet
				// an item when its parent isn't calm, r952m M3).
				var a = arrs[t], dt = d - t, q = into === null && (bl > 0 || dt >= 1 ? quietAt(t) : qe[t] === ep);
				if (!q) { if (bl > 0) flush(); ep++; }
				if (!(i in a)) continue;
				var e = a[i], n, ce = q && dt >= 1 && typeof e === "object" && e !== null && calm(e);
				if (ce && dt < 2 && (n = e.length) <= batchMost) {
					// A plain array whose items are the result's: copied
					// by the built-in, its holes left out, each item
					// read once; an item at a time took longer than the
					// macro's Timeout on CI to reach a 1 GiB budget (#952
					// r12). Such arrays are copied together, up to
					// 65536 of them or 64 smalls of items at once
					// (batch): each copy and its list take a piece more,
					// kept until the end, counted (two million empty ones,
					// copied one by one, grew 1.7 times a 1 GiB budget,
					// uncounted: #952 review r952k M1). A longer one is
					// walked, so that one mostly holes doesn't fail on its
					// length; an empty one adds nothing.
					if (n === 0) continue;
					if (bn + n > batchMost || bl === 65536) flush();
					batch[bl++] = e; bn += n;
					continue;
				}
				// The items so far come first.
				if (bl > 0) flush();
				if (!q && into === null && dt < 2 && dt >= 1 && typeof e === "object" && e !== null && calm(e) && (n = e.length) <= few) {
					// A few items of a calm array in one that isn't: read
					// here, in the walk's order (has, then get), without
					// a level of their own (300000 one-item arrays took
					// twice as long as round 13's walk: #952 review r952m
					// M3).
					for (var m = 0; m < n; m++) if (m in e) item(e[m]);
				} else if (dt >= 1 && isArray(e)) {
					// A Proxy's length is its get. A calm array in a
					// quiet one is quiet.
					if (!ce && kind(e) !== 1) ep++;
					var el = len(e);
					if (el === 0) continue;
					// Past JSJoinNest, as goja's flat (#970 round 1):
					// an array holding itself never ends.
					if (t >= nest) tooDeep(0);
					t++;
					arrs[t] = e; ls[t] = el; is[t] = 0; qe[t] = ce ? ep : -1;
					if (t > deep) { deep = t; tot += 4 * elem; }
				} else if (into !== null) {
					pend += n0;
					if (pend >= small) { check(pend, what); pend = 0; }
					put(into, k++, e);
				} else item(e);
				if (tot - seen >= small) { seen = tot; if (est(tot) >= small) fits(est(tot), what); }
			}
			flush();
			if (into !== null) {
				if (kind(into) === 1) back(into, spent - s0, what);
				return into;
			}
			// The pieces made one by concat, which reads them by index
			// (the built-in flat made a string of each index, four times
			// the result in garbage: #952 r13); they are the prelude's
			// own, with no prototype, so that no [Symbol.isConcatSpreadable]
			// or item of a prototype's is read.
			if (ci > 0 || parts.length === 0) parts[parts.length] = out;
			out = parts.length === 1 ? own(parts[0]) : apply(arrConcat, fresh(), parts);
			parts = null;
			if (est(kept - chg) >= small) steps(est(kept - chg), what);
			back(out, spent - s0, what, built);
			return out;
		}));
		// flatMap: this locked, and a callback's result that isn't a
		// plain array read once (a copy of it, its holes kept).
		var origMap = A.flatMap;
		define(A, "flatMap", named("flatMap", function (f) {
			var what = "Array.prototype.flatMap", s0 = spent, self = this;
			if (self == null) return apply(origMap, self, arguments);
			var args = fresh();
			args[0] = typeof f === "function" ? accumulate(function () {
				var r = apply(f, this, arguments);
				return isArray(r) && !plainArr(r) ? snap(r, what, true) : r;
			}, what, function (r) { return (isArray(r) ? len(r) : 1) * grown; }) : f;
			for (var i = 1; i < arguments.length; i++) args[i] = arguments[i];
			if (!stable(self)) { var o = self; self = locked(self, len(self)); args[0] = given(args[0], self, o); }
			if (est(len(self) * elem) >= small) check(est(len(self) * elem), what);
			var r = apply(origMap, self, args);
			back(r, spent - s0, what);
			return r;
		}));
	})();
	// Array.from: its items' [Symbol.iterator] read once. An iterable is
	// given to the built-in as one whose [Symbol.iterator] is the one
	// read (its steps are each a call); an array-like is locked with the
	// length read and no [Symbol.iterator], and checked with it. Its
	// frame, named from, tells an array's iterator that what steps it
	// keeps the items (#959).
	(function () {
		var orig = Array.from, what = "Array.from";
		define(Array, "from", named("from", function from(items) {
			if (items == null) return apply(orig, this, arguments);
			var s0 = spent, args = fresh(), m = items[symIterator];
			for (var i = 0; i < arguments.length; i++) args[i] = arguments[i];
			// An array iterator made before the call counted what it
			// keeps then: its steps are each a call (no backstop).
			var stepped = m != null && isObj(items) && getProto(items) === AI;
			if (m != null) {
				var src = items, holder = {};
				holder[symIterator] = function () { return apply(m, src, []); };
				args[0] = holder;
			} else {
				var o = Obj(items), l = len(o), n = est(l * 2 * elem);
				if (n >= small) check(n, what);
				args[0] = locked(o, l, symIterator, undefined);
			}
			var r = apply(orig, this, args);
			if (!stepped) back(r, spent - s0, what);
			return r;
		}));
	})();
	// An iterator from entries/keys/values may have its results kept by
	// hand (out[j] = it.next()), each a {value, done} object (measured
	// 544 bytes), so next counts that too. The one [Symbol.iterator]
	// makes, and one whose own [Symbol.iterator] is called (as for-of, a
	// spread and Array.from do), counts only its items: their loops never
	// show the result (#952 review r952g). One whose this isn't a plain
	// array (a Proxy, an array-like) counts each item too: its length is
	// read at each step. Each next is its prototype's, wrapped once; an
	// iterator's unit is kept where it is made (#952 review r952h S3,
	// S4). These run for every loop and destructuring, so they are Go's
	// (jsIters): a script's function is a frame and a scope a call.
	var result = 544, nat = iters(check, fits, new WeakMap(), WeakMap.prototype.get, WeakMap.prototype.set,
		small, grown, result, sourced);
	function stepper(P, what, lost) {
		var next = P && P.next;
		if (typeof next === "function") define(P, "next", named("next", nat.stepper(next, what, lost || 0)));
	}
	var AI = getProto(apply(A[symIterator], [], []));
	// An array iterator the cache has lost counts each item (elem).
	stepper(AI, "Array Iterator", elem);
	(function () {
		var IP = getProto(AI);
		var self = IP && IP[symIterator];
		if (typeof self === "function") define(IP, symIterator, named("[Symbol.iterator]", nat.own(self)));
	})();
	// An iterator makes no array, but a spread ([...a.keys()]) or an
	// Array.from of it does, an item a step: each item next steps to is
	// counted as kept, what a spread keeps of it (measured, #959: a slot
	// and its growth's slack, 18 to 20 bytes; a key a slot and its
	// number; an entry its [index, item] array), and is a for-of loop's
	// garbage if it is one (#952 review r952d M2). It makes nothing a
	// call: an array's [Symbol.iterator] runs for every destructuring
	// ([k, v] = e; #952 review r952f), and one over too few items to
	// count is counted by nothing. Its length is read when it is made:
	// each item past it is counted too, an array grown after its
	// iterator was made (#952 review r952i 2).
	function arrayIter(key, name, kept, results) {
		var orig = A[key];
		if (typeof orig === "function") define(A, key, named(name, nat.arrayIter(orig, "Array.prototype." + name, kept, results)));
	}
	// Array.prototype[Symbol.iterator] is values (a function of its own
	// here, named as values is).
	var slot = 20;
	arrayIter(symIterator, "values", slot, false);
	arrayIter("values", "values", slot, true);
	arrayIter("keys", "keys", 36, true);
	arrayIter("entries", "entries", 660, true);
	// A typed array's iterators count each item (a number, or an [index,
	// value] pair), as a Map's do: they made no count of their own, and
	// a length the script gives the typed array is read at each step
	// (#952 review r952i 2).
	(function () {
		function tag(key, name, unit, results) {
			var orig = TA[key];
			if (typeof orig === "function") define(TA, key, named(name, nat.tag(orig, taSize, unit, results, false, "TypedArray.prototype." + name)));
		}
		function taSize(o) { return apply(taLength, o, []); }
		tag(symIterator, "values", elem, false);
		tag("values", "values", elem + result, true);
		tag("keys", "keys", elem + result, true);
		tag("entries", "entries", spread + result, true);
	})();
	// [...s]: a string of one char for each (measured: 43 to 58 bytes
	// kept, counted 56), counted as next steps to it, as an array's items
	// are (#959), its this converted once.
	(function () {
		var orig = S[symIterator];
		if (typeof orig !== "function") return;
		var what = "String.prototype[Symbol.iterator]", callOrig = apply(bind, call, [orig]);
		stepper(getProto(callOrig("")), "String Iterator");
		define(S, symIterator, named("[Symbol.iterator]", function () {
			var self = isObj(this) ? Str(this) : this, l = self == null ? 0 : Str(self).length;
			return nat.items(callOrig(self), l, 56, what);
		}));
	})();
	// A Map's or a Set's iterator: its items, or [key, value] pairs (an
	// array each: measured 640 bytes). A for-of loop keeps none of them
	// and a spread keeps all, so each is counted as next makes it, a
	// batch at a time: what a loop drops is garbage the rebase finds,
	// and what a spread keeps fails once it is more than is left (#952
	// review r952e M1). An iterator's unit is set when it is made.
	(function () {
		[Map.prototype, Set.prototype].forEach(function (P) {
			var isMap = P === Map.prototype, owner = isMap ? "Map.prototype." : "Set.prototype.", sizeGet = ownDesc(P, "size").get;
			function size(o) { return apply(sizeGet, o, []); }
			stepper(getProto(apply(P.entries, isMap ? new MapC() : new SetC(), [])), owner + "@@iterator");
			function tag(key, name, unit, results) {
				var orig = P[key];
				if (typeof orig !== "function") return;
				define(P, key, named(name, nat.tag(orig, size, unit, results, true, owner + name)));
			}
			var pairs = isMap ? spread : elem;
			// [Symbol.iterator] is entries (a Map's) or values (a Set's).
			tag(isMap ? "entries" : "values", isMap ? "entries" : "values", pairs + result, true);
			tag(symIterator, isMap ? "entries" : "values", pairs, false);
			if (isMap) { tag("keys", "keys", elem + result, true); tag("values", "values", elem + result, true); }
			else { tag("keys", "values", elem + result, true); tag("entries", "entries", spread + result, true); }
		});
	})();
	// Function.prototype.apply and Reflect make a list of an array-like's
	// items ({length: 50000000}), which the function may keep (Array.of).
	// A list that isn't a plain array is read once, into a copy (#952
	// review r952h B2). The result is the function's: it has no backstop.
	// Push, unshift or splice (the function: this of apply, the first
	// argument of Reflect.apply) grows its array (regrown, and four
	// values more an item past a quarter of its length, for the copies
	// growing it from fewer left, as many as the runtime's collection
	// leaves: headroom) beside the list's items, as a call's spread into
	// it does (about five values an item: #959 review r1016g M1,
	// a.push.apply(a, [...b]) passed at 1.37 times the budget), reached
	// through call too (#959 review r1016h M3: Reflect.apply(call,
	// a.push, [a, ...b]) passed at 1.37 times).
	// A call of a list into a function that may keep it (nat.each: -1)
	// peaks at applied bytes an item: the list goja
	// makes of it and the copy on its stack (elem each), and an arguments
	// object as a call's spread makes it (84 and 112: callPeak and
	// argsPeak), at least eight ninths of the 218 to 242 a function that
	// reads arguments was measured at (#959 review r1016j M-2: asked 256,
	// twice grown, f.apply(null, b) of 524,288 items failed at 1.35 times
	// its need, which had to come out past live + 128 MiB to pass). A
	// grower is asked that 256 at least, beside its growth.
	var applied = 2 * elem + 84 + 112;
	var arrSplice;
	function lister(obj, owner, name, at, fn) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var what = owner + name;
		define(obj, name, named(name, function () {
			var a = arguments, list = a[at];
			if (isObj(list) && !plainArr(list)) {
				var c = fresh();
				for (var i = 0; i < a.length; i++) c[i] = a[i];
				c[at] = snap(list, what);
				a = c;
			}
			var l = isObj(a[at]) ? len(a[at]) : 0, n = est(l * applied), keep = 0, during = 0, gen = 0;
			if (n >= small) {
				var f = fn < 0 ? this : fn === 0 ? a[0] : undefined, self = fn < 0 ? a[0] : a[1], k = elem, hop = 0;
				if (f === call && l > 0) {
					// call, applied: the function is its this, given the list's first item as its own
					var d = ownDesc(a[at], 0);
					f = self; self = d ? d.value : undefined; l -= 1;
					hop = elem; // call's own copy of the rest
				}
				// What its function makes of each item (nat.each), as a
				// call's spread asks it: an arguments object's applied
				// for one that may keep them all (#959 round 13: asked
				// 228 for any function, f.apply(null, b) of 524,288 items
				// failed at a runner's 119.4 MiB budget).
				var e = f !== undefined ? nat.each(f, self) : nat.each(a[0]);
				n = during = est(l * (e < 0 ? applied : 2 * elem + e + hop));
				if (f !== undefined && (f === arrPush || f === arrUnshift || f === arrSplice) && plainArr(self)) {
					var g = (len(self) + l) * regrown + l * 5 * elem;
					n = mmax(n, est(l * 2 * grown), est(g + mmin(mmax(l - len(self) / 4, 0) * 4 * elem, mmax(nat.headroom() - g, 0))));
					k += elem / 4; // the room its growth leaves
					during = n;
				}
				fits(n, what);
				if (est(l * k) >= small) check(est(l * k), what);
				// What its function keeps of the list stays counted once
				// it returns, as a call's spread keeps it (nat.kept).
				keep = est(l * (f !== undefined ? nat.kept(f, self) : nat.kept(a[0])));
				// What it makes of them is held while it runs, as a
				// call's spread holds it (callHeld): counted only after,
				// a callee's own loop beside its arguments object ran
				// with that object past the count, and its garbage took
				// the heap to 1.42 times the budget (#959 review r1016k
				// M2). What it keeps stays held once it returns.
				if (during < small) during = 0;
				else gen = nat.hold(during);
			}
			try {
				return apply(orig, this, a);
			} finally {
				if (keep > during) nat.hold(keep - during);
				else if (during > keep) nat.unhold(during - keep, gen);
			}
		}));
	}
	lister(Function.prototype, "Function.prototype.", "apply", 1, -1);
	lister(Reflect, "Reflect.", "apply", 2, 0);
	lister(Reflect, "Reflect.", "construct", 1);
	// new ArrayBuffer(n) and new Uint8Array(n) make n bytes (n items) at
	// once: the constructors become proxies that check it first, and
	// count the real size after (measure).
	function sized(name, size, measure) {
		var C = globalThis[name];
		if (typeof C !== "function") return;
		var what = "new " + name;
		var P = new Prox(C, {
			construct: function (t, args, nt) {
				var s0 = spent, n = est(size(args));
				if (n >= small) check(n, what);
				var r = construct(t, args, nt === P ? t : nt);
				back(r, spent - s0, what, measure);
				return r;
			}
		});
		globalThis[name] = P;
		define(C.prototype, "constructor", P);
	}
	sized("ArrayBuffer", function (a) { if (isObj(a[0])) a[0] = +a[0]; return mmax(num(a[0], 0), 0); }, bufferBytes);
	// new Map(pairs) and new Set(items): 88 bytes an entry (measured),
	// read from the built-in size (a Map's or Set's), else 0: an
	// iterable's steps are each a call.
	function entries(getter) {
		return function (a) {
			var x = a[0];
			if (!isObj(x)) return 0;
			if (plainArr(x)) return len(x) * 88;
			var n = 0;
			try { n = apply(getter, x, []); } catch (e) {}
			return n * 88;
		};
	}
	sized("Map", entries(mapSize), mapBytes);
	sized("Set", entries(setSize), setBytes);
	// A typed array of a length, a typed array (its length getter's) or
	// a plain array: n items; of a buffer: none (a view); of an iterable:
	// read with the [Symbol.iterator] read (a step a call); of an
	// array-like: locked with the length read.
	["Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array",
		"Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"].forEach(function (name) {
		var C = globalThis[name];
		if (typeof C !== "function") return;
		var unit = C.BYTES_PER_ELEMENT;
		sized(name, function (a) {
			var x = a[0];
			if (!isObj(x)) return mmax(num(x, 0), 0) * unit;
			try { return apply(taLength, x, []) * unit; } catch (e) {}
			try { apply(bufBytes, x, []); return 0; } catch (e) {}
			if (plainArr(x)) return len(x) * unit;
			var m = x[symIterator];
			if (m != null) {
				var holder = {};
				holder[symIterator] = function () { return apply(m, x, []); };
				a[0] = holder;
				return 0;
			}
			var l = len(x);
			a[0] = locked(x, l, symIterator, undefined);
			return l * unit;
		}, typedBytes);
	});
	// Kept copies (#952 review r952d M2): a built-in whose result is a
	// copy of its input, or sized by it, counts that result, before it is
	// made where its size is known from the input, else as soon as it is
	// made (an object's keys, an array's filter). One counted before has
	// the backstop (measure: the result's real size).
	function charge(n, what) { if (n >= small) check(n, what); }
	// spec (convArgs) is what it converts; with lock, an array's this is
	// locked (stable).
	function counted(obj, owner, name, before, after, spec, lock, measure) {
		var orig = obj[name];
		if (typeof orig !== "function") return;
		var what = owner + name;
		define(obj, name, named(name, function () {
			var self = this, a = arguments, s0 = spent;
			if (spec) { self = convThis(spec, self); a = convArgs(spec, a); }
			if (lock && !stable(self)) self = locked(self, len(self));
			if (before) charge(est(before(self, a)), what);
			var r = apply(orig, self, a);
			if (after) { var n = after(r, self, a); if (n >= small) made(n, what); }
			else back(r, spent - s0, what, measure);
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
	// An object's keys, values or [key, value] pairs: before, for a plain
	// array or a string (its length, which can't change), else after (the
	// result's: a Proxy's keys are what its ownKeys gives the built-in).
	[["keys", 40], ["values", elem], ["entries", spread], ["getOwnPropertyNames", 40]].forEach(function (kv) {
		var orig = Object[kv[0]], unit = kv[1], what = "Object." + kv[0];
		if (typeof orig !== "function") return;
		define(Object, kv[0], named(kv[0], function (x) {
			var s0 = spent, known = typeof x === "string" || isObj(x) && plainArr(x);
			if (known) charge(est(len(x) * unit), what);
			var r = apply(orig, Object, arguments), n = len(r) * unit;
			if (!known) { if (n >= small) made(n, what); }
			else if (n >= small && n > spent - s0) check(n - (spent - s0), what);
			return r;
		}));
	});
	// Each a descriptor (measured: about a pair's size) or a key: counted
	// as soon as they are made, from what the built-in gave.
	counted(Object, "Object.", "getOwnPropertyDescriptors", null, function (r) {
		return isObj(r) ? (ownNames(r).length + ownSymbols(r).length) * spread : 0;
	});
	counted(Object, "Object.", "getOwnPropertySymbols", null, function (r) { return len(r) * 40; });
	counted(Reflect, "Reflect.", "ownKeys", null, function (r) { return len(r) * 40; });
	// Object.assign adds each source's properties to its target, and
	// fromEntries makes an object of an iterable's pairs (measured: 102
	// bytes each, and 87 to 117: fromEntries is counted 96, and its
	// array's iteration 20 more, #959). assign's backstop, when a source is a Proxy
	// (whose ownKeys may give the built-in other keys), is the keys its
	// target gained: another source's keys are the ones counted, or ones
	// a getter of the macro's added, a step at a time (and a walk of a
	// big target at each call would make a loop of small assigns slow).
	// fromEntries's backstop is the keys of the object it made.
	function keysOf(x) { return isObj(x) ? ownNames(x).length + ownSymbols(x).length : 0; }
	(function () {
		var orig = Object.assign, what = "Object.assign";
		define(Object, "assign", named("assign", function (target) {
			var s0 = spent, a = arguments, n = 0, proxied = false;
			for (var i = 1; i < a.length && n < big; i++) {
				var x = a[i];
				if (x === null || x === undefined) continue;
				if (isObj(x) && kind(x) === 2) proxied = true;
				n += typeof x === "string" || isObj(x) && plainArr(x) ? len(x) : isObj(x) ? objectKeys(x).length : 0;
			}
			charge(est(n * 104), what);
			var before = proxied ? keysOf(target) : 0;
			var r = apply(orig, Object, a);
			if (proxied) {
				var grew = (keysOf(r) - before) * 104;
				if (grew >= small && grew > spent - s0) check(grew - (spent - s0), what);
			}
			return r;
		}));
	})();
	counted(Object, "Object.", "fromEntries", function (o, a) {
		var x = a[0];
		if (!isObj(x)) return 0;
		if (plainArr(x)) return len(x) * 96;
		var n = 0;
		try { n = apply(mapSize, x, []); } catch (e) {}
		return n * 96;
	}, null, null, false, function (r) { return keysOf(r) * 96; });
	// Copies of an array, whole or in part, this locked.
	counted(A, "Array.prototype.", "filter", function (o, a) { written(o, a, grown, "Array.prototype.filter"); return 0; }, function (r) { return len(r) * elem; });
	// toReversed and with put an item missing from what they copy in
	// their result as goja's own missing value, about 65 bytes, not 16:
	// an item each is counted at that (#952 review r952i, once a locked
	// this kept its holes; a sparse array's were so before).
	["toReversed", "toSorted", "with"].forEach(function (name) {
		var unit = name === "toSorted" ? elem : 4 * elem;
		counted(A, "Array.prototype.", name, function (o) { return len(o) * unit; }, null, null, true);
	});
	counted(A, "Array.prototype.", "toSpliced", function (o, a) { return (len(o) + mmax(a.length - 2, 0)) * elem; }, null, "-nn", true);
	counted(A, "Array.prototype.", "splice", function (o, a) { return (a.length < 2 ? len(o) : mmin(mmax(num(a[1], 0), 0), len(o))) * elem; }, null, "-nn", true);
	arrSplice = A.splice;
	nat.growers(arrPush, arrUnshift, arrSplice);
	// match: a global regexp's matches (a string each: 32 bytes), from
	// the regexp's [Symbol.match], called by String.prototype.match or
	// not.
	(function () {
		if (typeof reMatch !== "function") return;
		define(RP, symMatch, named("[Symbol.match]", function () {
			var r = apply(reMatch, this, arguments);
			var n = isArray(r) ? len(r) * 2 * elem : 0;
			if (n >= small) made(n, "RegExp.prototype[Symbol.match]");
			return r;
		}));
	})();
	// A typed array's copies (its own constructor, not the proxy): its
	// length from the built-in getter.
	(function () {
		["toReversed", "toSorted", "with"].forEach(function (name) {
			counted(TA, "%TypedArray%.prototype.", name, function (o) {
				try { return apply(taBytes, o, []); } catch (e) { return 0; }
			}, null, null, false, typedBytes);
		});
	})();
	// String.raw: the template's raw strings and the substitutions read
	// and converted once each, counted as they are (#952 review r952h
	// S1), then put together.
	(function () {
		var orig = String.raw, what = "String.raw";
		if (typeof orig !== "function") return;
		define(String, "raw", named("raw", function (template) {
			if (template == null) return apply(orig, String, arguments);
			var raw = Obj(template).raw;
			if (raw == null) return apply(orig, String, [raw]);
			raw = Obj(raw);
			var l = len(raw), s0 = spent, parts = fresh(), k = 0, n = 0, a = arguments;
			for (var i = 0; i < l; i++) {
				// The pieces' list is counted as it grows; the text, which
				// is made at the end, is checked whole before it is (a
				// part counted early would be gone at a rebase).
				if ((i & 127) === 127) { if (est(256 * grown) >= small) check(est(256 * grown), what); if (est(n) >= small) fits(est(n), what); }
				var seg = Str(raw[i]);
				parts[k++] = seg;
				n += seg.length;
				if (i + 1 < l && i + 1 < a.length) {
					var sub = Str(a[i + 1]);
					parts[k++] = sub;
					n += sub.length;
				}
			}
			if (est(n) >= small) check(est(n), what);
			var r = apply(arrJoin, parts, [""]);
			back(r, spent - s0, what, built);
			return r;
		}));
	})();
	// JSON.parse: what goja keeps of each array, object, string and
	// number it makes, from a scan of the text's structure in Go
	// (jsonCost: #952 review r952f M2), and its stack for a text nested
	// deep. A text under 212 chars makes less than small: nested arrays
	// ([[[]]]) are the most a char, 304 bytes (#952 review r952g S2).
	// One nested too deep for goja's stack fails. The count is exact: it
	// has no backstop.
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
	// JSON.stringify: counted as it builds the text (#952 review r952h
	// M2, S1): through a replacer (the macro's, or one that gives each
	// value as it is), which sees each value once, as the text will have
	// it (after its toJSON, a getter or a Proxy's ownKeys and get), and
	// adds up the chars it adds (twice: the text's buffer grows by
	// doubling), which must fit as it goes and are counted whole when
	// the text is made (a count made as it went would be forgiven at a
	// rebase, before the text is). A String or Number object is converted there, once, and
	// space before the call. An array replacer (the keys to keep) is
	// checked with a walk first, as before, and the backstop.
	(function () {
		var orig = JSON.stringify, what = "JSON.stringify";
		function size(v, indent, depth, memo) {
			if (typeof v === "string") return v.length + 2;
			if (v === null || typeof v !== "object") return 24;
			if (depth >= nest) tooDeep(1);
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
		// A Number or String object, converted as goja does (its
		// valueOf or toString): kind tells them from the rest.
		function unbox(v) {
			if (!isObj(v)) return v;
			var k = kind(v);
			return k === 3 ? +v : k === 4 ? Str(v) : v;
		}
		define(JSON, "stringify", named("stringify", function (v, replacer, space) {
			var s0 = spent;
			space = unbox(space);
			var gap = typeof space === "number" ? mmin(mmax(num(space, 0), 0), 10) : typeof space === "string" ? mmin(space.length, 10) : 0;
			if (isArray(replacer)) {
				var n = est(2 * size(v, gap, 0, new MapC()));
				if (n >= small) check(n, what);
				var r0 = apply(orig, JSON, [v, replacer, space]);
				back(r0, spent - s0, what, built);
				return r0;
			}
			var user = typeof replacer === "function" ? replacer : null, stack = fresh(), tot = 0, seen = 0;
			var rep = function (key, value) {
				if (user) value = apply(user, this, [key, value]);
				value = unbox(value);
				var top = stack.length;
				while (top > 0 && stack[top - 1] !== this) top--;
				stack.length = top;
				var c = isArray(this) ? 1 : Str(key).length + 4;
				if (gap > 0) c += 1 + gap * (top + 1);
				if (typeof value === "string") c += 2 * value.length < small ? value.length + 2 : quoted(value);
				else if (isObj(value) && typeof value !== "function") {
					// Nested past JSJoinNest, it fails, as goja's
					// stringify of it took time square in its depth.
					if (top >= nest) tooDeep(1);
					c += 2; stack[top] = value;
				}
				else c += 24;
				tot += 2 * c;
				if (tot - seen >= small) { seen = tot; if (est(tot) >= small) fits(est(tot), what); }
				return value;
			};
			var r = apply(orig, JSON, [v, rep, space]);
			if (est(tot) >= small) check(est(tot), what);
			back(r, spent - s0, what, built);
			return r;
		}));
	})();
})`

var (
	jsMemOnce sync.Once
	jsMemProg *goja.Program
	jsMemErr  error
)

// jsJunkRate is the most garbage, in bytes a second, a join's items'
// conversions are taken to make (see meas in jsMemPrelude): about ten
// times the fastest measured, a toString making and dropping an array
// literal, at 1.6 GiB/s on an Apple M4 Pro. The heap is still read at
// least every 16 objects, so on a machine faster than this a window
// holds at most 16 calls' garbage more, and the estimate of the next
// call is the most a window made; on a slower one it only costs reads.
// Other work's garbage read in a window makes the join collect more
// often, never count less.
const jsJunkRate = 16 << 30

// jsGarbageMin is the least garbage a check outside a join gives
// Meter.Garbage (see measure in jsMemChecks): less adds up until the
// next.
const jsGarbageMin = 64 << 10

// jsMemoryChecks wraps vm's built-ins for m (see jsMemPrelude): a
// built-in over the limit throws, and interrupts vm so that a try can't
// catch it. Its limits are the Sandbox's (jsMemChecks).
func jsMemoryChecks(vm *goja.Runtime, m *memlimit.Meter, macroName string) error {
	_, err := jsMemChecks(vm, m, macroName, true)
	return err
}

// JSJoinNest is the most joins (Array.prototype.join, toString and
// toLocaleString, a typed array's) a JavaScript macro may run inside
// each other while its built-ins' memory is checked (MacroLimits.ParseAlloc,
// on by default with the Sandbox): past it, the innermost fails with
// RecursionError, before Go's stack would end the process (#952 review
// r952n S1). Each level takes 1.6 to 3.2 KB of Go stack (goja's own
// join, without the checks, takes 0.8 to 1.6 KB a level and ends the
// process somewhere past 650,000); a join inside a join costs no
// MaxDepth frames (see jsMemPrelude), so without this an array that
// holds itself had no bound with MaxDepth off.
//
// 1,000, DefaultMaxDepth, as Python's own limit fails a str() of a list
// nested that deep. Each level runs a few hundred of goja's
// instructions: 1,000 levels fail in about 15 ms (30 ms when each level
// joins a Float64Array too), and under -race on a loaded 2-CPU machine
// in 0.12 to 0.5 s, a quarter of the Sandbox's 2 s Timeout; 2,000 took
// up to 1 s there, and 10,000, 7 to 12 s under -race on CI, past the
// Timeout (#952 round 16c). A variable for tests.
var JSJoinNest = 1_000

// jsMemChecks is jsMemoryChecks; sandbox is whether the limits are the
// Sandbox's (its errors match sandbox.ErrDisallowed). See jsStops for
// what it gives the call.
func jsMemChecks(vm *goja.Runtime, m *memlimit.Meter, macroName string, sandbox bool) (stops *jsStops, err error) {
	jsMemOnce.Do(func() { jsMemProg, jsMemErr = goja.Compile(jsMemSrc, jsMemPrelude, true) })
	if jsMemErr != nil {
		return nil, jsMemErr
	}
	v, err := vm.RunProgram(jsMemProg)
	if err != nil {
		return nil, err
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return nil, fmt.Errorf("memory prelude is not a function")
	}
	arrProto := vm.Get("Array").ToObject(vm).Get("prototype").ToObject(vm)
	objProto := vm.Get("Object").ToObject(vm).Get("prototype").ToObject(vm)
	// A limit hit inside a join (depth, the joins running) throws an
	// error a script may catch, which the call fails with all the same
	// (pending) once the outermost join has ended (leave interrupts vm)
	// or the call ends: goja's uncatchable error took minutes to get
	// back out of 10,000 joins inside each other, each a Go call (58 s;
	// 0.3 s as an error the joins' finally blocks pass on). Outside any
	// join, it interrupts vm at once, as before. A time limit or the
	// parse's context that stops the call inside a join is the same
	// (stopping, jsStops.stop).
	var depth int
	var pending error
	var stopping atomic.Pointer[error]
	var inJoin atomic.Bool
	var backup atomic.Pointer[time.Timer]
	// The backup reaches the VM through vmRef, which done clears: a
	// stopped timer's function stays reachable for a while, and the VM
	// with it (jsCallRef).
	var vmRef atomic.Pointer[goja.Runtime]
	vmRef.Store(vm)
	var stoppedAt atomic.Int64
	// stopped: a join has ended a level since the stop; the interrupt
	// waits while the joins go on getting back out of their levels, up to
	// jsStopGraceMax from the stop. A join started since the stop is new
	// work, not the way back out, and doesn't put it off: a loop that
	// caught the stop and joined again pushed it back for ever, so the
	// call ran past its time limits, or never ended with ParseTimeout
	// off (#952 review r952o M1).
	stopped := func() {
		t := backup.Load()
		if t == nil {
			return
		}
		if left := time.Duration(stoppedAt.Load() + int64(jsStopGraceMax) - time.Now().UnixNano()); left > 0 {
			t.Reset(min(jsStopGrace, left))
		}
	}
	// raise throws pending, one error object for every level it passes
	// through: a new one a level took a stack trace a level deep each,
	// quadratic in the depth (a fifth of the time 10,000 levels took).
	var thrown *goja.Object
	raise := func() {
		if thrown == nil {
			thrown = vm.NewGoError(pending)
		}
		panic(thrown)
	}
	fail := func(err error) {
		if depth > 0 {
			if pending == nil {
				pending = err
				raise()
			}
			panic(vm.NewGoError(err))
		}
		vm.Interrupt(err)
		panic(vm.NewGoError(err))
	}
	heapAllocs := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	budget := m.Budget()
	if budget <= 0 {
		budget = math.MaxInt64
	}
	// The garbage made between checks, outside joins (#959): what the
	// heap allocated since the last check, less what the checks
	// counted, is garbage (Meter.Garbage, as Meter.Junk), which collects
	// the heap once the count and it near the ceiling but never fails
	// the parse. A
	// script's own push loop before a join, or goja's own slice, concat
	// and fill (about 200 bytes an item, which take each item's index
	// as a string and grow their result by doubling; their counts cover
	// what they keep), made garbage no count saw: a push loop beside 48
	// MiB kept reached 1.17 to 1.22 times a 64 MiB budget, and 40
	// slices of 65,536 items 1.17 times. A join measures its own (meas),
	// so the measure stops while one runs and starts again after it.
	// With no budget it reads nothing.
	//
	// A script's own loop runs with no check at all (a callee's push
	// loop beside the arguments object its call made): nothing measured
	// the garbage it made, so the heap grew as far as with the Sandbox
	// off, 1.42 times a 64 MiB budget beside 0.77 of it kept (#959
	// review r1016k M2). A timer (watch) measures it every jsWatchEvery
	// as the call runs, outside joins; gMu keeps its measures and the
	// script's own in turn.
	var gAt, gCounted, gRatio float64
	var gMu sync.Mutex
	gRead := func() float64 {
		metrics.Read(heapAllocs)
		return float64(heapAllocs[0].Value.Uint64())
	}
	// measure(size): size is what the check about to run counts; what
	// the built-in will allocate is taken as size and the garbage the
	// last window made for each byte it counted (gRatio, at most 4), so
	// that Junk collects ahead of a call whose garbage the room left
	// can't take.
	var measureNext func(size, next float64)
	measure := func(size float64) { measureNext(size, size*(1+gRatio)) }
	// measureNext(size, next) is measure with what the heap will
	// allocate given (next), as a call's hold (Meter.Hold) is: the
	// callee makes it with no check between.
	measureNext = func(size, next float64) {
		if budget == math.MaxInt64 || depth > 0 {
			return
		}
		gMu.Lock()
		defer gMu.Unlock()
		a := gRead()
		u := a - gAt - gCounted
		switch {
		case gAt == 0 || u < 0 && next < float64(budget/16):
			// The first read, or the checks counted more than was made.
			gAt, gCounted, gRatio = a, 0, 0
			return
		case u < 0:
			// The checks counted more than was made, and a call's hold
			// (next) comes: it is still asked ahead. Returning here, a
			// push through Reflect.apply, its growth's check just
			// counted, held 27 MiB with count and junk at 48 of a 64
			// MiB budget, uncollected, and passed at 1.25 times it in 1
			// run of 40 (#959 round 16).
			gAt, gCounted, gRatio, u = a, 0, 0, 0
		case u < jsGarbageMin && next < float64(budget/16):
			// Too little to tell yet: it adds up until the next.
			return
		}
		if gCounted > 0 {
			gRatio = min(u/gCounted, 4)
		}
		if m.Garbage(int64(min(max(u, 1), 1<<62)), int64(min(next, 1<<62))) {
			a = gRead()
		}
		gAt, gCounted = a, 0
	}
	// checker is do as the prelude's: counts measures the garbage made
	// since the last check first and takes size off what is measured
	// next, as made; measures (a Peak's) only measures, so that what a
	// step holds at once is asked beside all the garbage made yet.
	const measures = 2
	checker := func(do func(int64, func() string) error, counts int) func(float64, string) {
		return func(n float64, name string) {
			size := int64(n)
			if !(n < 1<<62) {
				size = 1 << 62
			}
			if counts != 0 {
				measure(float64(size))
			}
			if err := do(size, func() string {
				return fmt.Sprintf("macro %s's %s would make %s", macroName, name, memlimit.Size(size))
			}); err != nil {
				fail(memError(err))
			}
			if counts == 1 && budget != math.MaxInt64 {
				gMu.Lock()
				gCounted += float64(size)
				gMu.Unlock()
			}
		}
	}
	// JSON.parse's scan stops past what any value may take.
	frames := newJSFrames(vm)
	t0, jq := time.Now(), float64(budget/64)/jsJunkRate*1e9
	_, err = fn(goja.Undefined(), vm.ToValue(checker(m.Check, 1)), vm.ToValue(checker(m.Fits, 0)), vm.ToValue(checker(m.Made, 1)),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(textWidth(call.Argument(0))) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsonCostUpTo(call.Argument(0), budget)) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(escapedLen(call.Argument(0), int(call.Argument(1).ToInteger())))
		}),
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(normalizedSize(call.Argument(0), call.Argument(1).String()))
		}),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsKind(call.Argument(0))) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(quotedLen(call.Argument(0))) }),
		vm.ToValue(jsMemScale), vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return newJSIters(vm, call, float64(budget),
				checker(m.Made, 0), func(n float64, after func() float64, name string) {
					checker(func(size int64, what func() string) error {
						return m.PeakAfter(size, func() int64 { return int64(min(after(), n)) }, what)
					}, measures)(n, name)
				}, func() float64 { return float64(m.Room()) },
				func(n float64) { m.Reserve(int64(n)) },
				func(n float64) int64 {
					// The callee makes what the call holds with no check
					// between: the garbage its spread's steps made is
					// collected first where the two would near the
					// ceiling (#959 round 11: a generator forwarding its
					// arguments twice passed at 1.14 times the budget
					// once in 40 runs, its peak as the callee made them).
					measureNext(0, n)
					return m.Hold(int64(n))
				}, func(n float64, gen int64) { m.Unhold(int64(n), gen) })
		}),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return jsParts(vm, call.Argument(0)) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsCalm(call.Argument(0), arrProto)) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsQuiet(arrProto, objProto)) }),
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			_, ok := goja.AssertConstructor(call.Argument(0))
			return vm.ToValue(ok)
		}),
		// put is CreateDataPropertyOrThrow(o, k, v), as the built-in flat
		// writes a species result's items: a Proxy's defineProperty trap is
		// given a fresh ordinary descriptor, its own each write (one shared
		// descriptor of the prelude's, with no prototype, was the trap's to
		// keep and change: #952 review r952m M2).
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			o, ok := call.Argument(0).(*goja.Object)
			if !ok {
				panic(vm.NewTypeError("put: not an object"))
			}
			if err := o.DefineDataProperty(call.Argument(1).String(), call.Argument(2), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_TRUE); err != nil {
				panic(err)
			}
			return goja.Undefined()
		}),
		// enter(n): a join starts (see jsFrames for n and what it returns).
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			if s := stopping.Load(); s != nil {
				fail(*s)
			}
			if depth >= JSJoinNest {
				fail(nestError(JSJoinNest, sandbox))
			}
			given := frames.enter(call.Argument(0).ToInteger())
			measure(0)
			gMu.Lock()
			depth++
			inJoin.Store(true)
			gMu.Unlock()
			return vm.ToValue(given)
		}),
		// leave(given): it ends.
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			depth--
			frames.leave(call.Argument(0).ToInteger())
			if s := stopping.Load(); s != nil {
				stopped()
				if pending == nil {
					pending = *s
				}
			}
			if depth == 0 {
				gMu.Lock()
				inJoin.Store(false)
				if budget != math.MaxInt64 {
					gAt, gCounted = gRead(), 0
				}
				gMu.Unlock()
				if pending != nil {
					vm.Interrupt(pending)
				}
			} else if pending != nil {
				raise()
			}
			return goja.Undefined()
		}),
		// locale is an item's toLocaleString as goja's
		// Array.prototype.toLocaleString calls it, from Go: the call costs
		// the frames it does without the Sandbox.
		vm.ToValue(func(call goja.FunctionCall) goja.Value {
			v := call.Argument(0)
			if f, ok := goja.AssertFunction(v.ToObject(vm).Get("toLocaleString")); ok {
				r, err := f(v)
				if err != nil {
					panic(err)
				}
				return vm.ToValue(r.String())
			}
			panic(vm.NewTypeError("Property 'toLocaleString' of object %s is not a function", v))
		}),
		vm.ToValue(jsGlue(false)), vm.ToValue(jsGlue(true)),
		// allocs: the bytes the process's heap has allocated (see meas).
		vm.ToValue(func(goja.FunctionCall) goja.Value {
			metrics.Read(heapAllocs)
			return vm.ToValue(float64(heapAllocs[0].Value.Uint64()))
		}),
		// junk: garbage measured (see meas), which never fails the parse.
		vm.ToValue(func(n, next float64) bool {
			return n >= 1 && n < 1<<62 && m.Junk(int64(n), int64(min(max(next, 0), 1<<62)))
		}), vm.ToValue(float64(budget/64)),
		// clock: ns since the VM's checks began; jq: the ns in which a
		// join makes at most a 64th of the budget at jsJunkRate.
		vm.ToValue(func(goja.FunctionCall) goja.Value {
			return vm.ToValue(float64(time.Since(t0)))
		}), vm.ToValue(jq),
		// tooDeep(k): flat (0) or JSON.stringify (1) nested past
		// JSJoinNest (nest) fails, as the joins do (#970 round 1).
		vm.ToValue(func(k int) {
			what := "arrays flattened"
			if k == 1 {
				what = "values stringified"
			}
			fail(nestErrorOf(what, JSJoinNest, sandbox))
		}), vm.ToValue(JSJoinNest))
	// watch measures the garbage made since the last measure, as the
	// prelude's checks do, but from a timer every jsWatchEvery, so a
	// script function's own loop, which makes no checks, is measured
	// too (#959 round 14 M2: a function that keeps arguments while it
	// churns went uncollected to 1.42x). What it does is set by what
	// the heap allocated, not by how often it runs, so a slow runner,
	// which runs it far more often for the same work, gets the same
	// collections (#959 review r1016l M1: back-to-back collections
	// from a timer firing about every 100 us of a fast runner's work
	// each set the count at the live heap they found, and a Set's
	// values() then passed at 1.5 times the budget, where base fails
	// loud). It measures only once a 16th of the budget of garbage
	// has been made since the last measure, so the count a collection
	// sets is not reset again for less (a forced collection at most
	// once an eighth of the budget allocated was tried too, and let a
	// function's own churn pass at 1.17 times it). Its next
	// is what the heap grew during the last collection it asked,
	// decaying by a quarter a collection, and never under a 16th of
	// the budget: a collection from the timer runs beside the script,
	// which keeps making garbage while it marks, so the watch asks
	// early by what one may grow. It doesn't leave the heap to the
	// runtime by what the heap holds past what the parse began with
	// (round 15's Paced): no reading of other work's heap is right in
	// both directions. Read from the live heap the last collection
	// before the parse found, a heap other work allocated after it was
	// taken as the parse's, and one it let go of during the parse
	// left the heap under it, so the watch never collected again: a
	// join passed at 1.20 times a 16 MiB budget and a function
	// churning beside its arguments at 1.30 times 64 MiB (#959 review
	// r1016m M1, M3). A collection from the watch runs beside the
	// script, so what the script makes while it marks is the parse's
	// (GarbageBeside), and a script that would hold more at once than
	// an eighth past the budget fails, not passes (r1016m M2).
	//
	// The watch stops at free: wFreed, set under gMu, keeps a watch
	// already running from measuring or setting its timer again once
	// the call has ended (#959 review r1016l S2: 5 of about 4,400
	// calls fired once more after the call).
	var watching *time.Timer
	besideWhat := func(hold int64) string {
		return fmt.Sprintf("macro %s's code would hold %s at once, what it keeps and the garbage it makes while the heap is collected beside it", macroName, memlimit.Size(hold))
	}
	var wNext float64
	var wFreed bool
	watch := func() {
		gMu.Lock()
		defer gMu.Unlock()
		if wFreed {
			return
		}
		a := gRead()
		if !inJoin.Load() && gAt != 0 {
			if a-gAt-gCounted >= float64(max(budget/16, jsGarbageMin)) {
				next := int64(min(max(wNext, float64(budget/16+1)), 1<<62))
				collected, err := m.GarbageBeside(int64(min(a-gAt-gCounted, 1<<62)), next, besideWhat)
				if collected {
					b := gRead()
					wNext = max(b-a, wNext*3/4)
					a = b
				}
				gAt, gCounted = a, 0
				if err != nil {
					// Outside a join, as fail is: the call ends at once.
					// The VM is reached through vmRef, as the backup's
					// is: the timer, stopped, may hold this function
					// past the call (TestParseAllocCallLetsGo).
					wFreed = true
					if v := vmRef.Load(); v != nil {
						v.Interrupt(memError(err))
					}
					return
				}
			}
		}
		watching.Reset(jsWatchPeriod())
	}
	return &jsStops{hit: func() error { return pending }, watch: func() {
		if budget != math.MaxInt64 {
			gMu.Lock()
			if gAt == 0 {
				gAt = gRead()
			}
			watching = time.AfterFunc(jsWatchPeriod(), watch)
			gMu.Unlock()
		}
	}, stop: func(err error) {
		if inJoin.Load() && stopping.CompareAndSwap(nil, &err) {
			// The joins stop it as they start or end a level; a macro's
			// own code running long inside one (a toString's loop) is
			// interrupted all the same, once no join has started or
			// ended for jsStopGrace.
			stoppedAt.Store(time.Now().UnixNano())
			backup.Store(time.AfterFunc(jsStopGrace, func() {
				if v := vmRef.Load(); v != nil {
					v.Interrupt(err)
				}
			}))
			return
		}
		vm.Interrupt(err)
	}, free: func() {
		if t := backup.Load(); t != nil {
			t.Stop()
		}
		gMu.Lock()
		wFreed = true
		if watching != nil {
			watching.Stop()
		}
		gMu.Unlock()
		vmRef.Store(nil)
	}}, err
}

// jsStops is what a call needs of its memory checks (jsMemChecks): hit
// is the limit a join hit, which fails the call even if the script
// caught it, and stop stops the call (a time limit, the parse's
// context) as vm.Interrupt does, but by an error the joins running
// pass on, when there are any (#952 review r952n S1): goja's
// uncatchable one took 25 s to get back out of 9,000 joins inside each
// other.
//
// A nil jsStops (a call with no memory checks) has no hit and stops the
// call by vm.Interrupt, with nothing allocated for it.
type jsStops struct {
	hit   func() error
	stop  func(error)
	free  func()
	watch func()
}

// jsWatchEvery is how often a call's garbage is measured as it runs
// (watch in jsMemChecks): a loop of goja's own making about 1 GB/s
// makes a MiB in it, a 64th of a 64 MiB budget. What a watch does is
// set by what the heap allocated, so tests run it at other periods
// (a slow runner's) to check that it stays so: they set it with
// setJSWatchEvery, which a call reads as its timer is set, so a test
// that sets it races with no call running (#959 review r1016m N1); a
// call already running keeps the period it read, so tests that set
// it don't run in parallel with others that count its collections.
var jsWatchEvery atomic.Int64

func init() { jsWatchEvery.Store(int64(time.Millisecond)) }

// jsWatchPeriod is jsWatchEvery as a time.Duration.
func jsWatchPeriod() time.Duration { return time.Duration(jsWatchEvery.Load()) }

// setJSWatchEvery sets jsWatchEvery to d and returns what it was.
func setJSWatchEvery(d time.Duration) time.Duration {
	return time.Duration(jsWatchEvery.Swap(int64(d)))
}

// start starts measuring the call's garbage as it runs, until done;
// nothing for a nil s.
func (s *jsStops) start() {
	if s != nil {
		s.watch()
	}
}

// done stops the backup interrupt stop may have set, and lets go of the
// VM, as the call ends; nothing for a nil s.
func (s *jsStops) done() {
	if s != nil {
		s.free()
	}
}

// jsCallRef is how a call's timers and context reach its VM: through
// one the call clears as it ends.
type jsCallRef struct {
	vm    *goja.Runtime
	stops *jsStops
}

// jsInterrupt stops the call ref is of, if it hasn't ended.
func jsInterrupt(ref *atomic.Pointer[jsCallRef], err error) {
	if r := ref.Load(); r != nil {
		r.stops.interrupt(r.vm, err)
	}
}

// err is the limit a join hit (hit); nil for a nil s.
func (s *jsStops) err() error {
	if s == nil {
		return nil
	}
	return s.hit()
}

// interrupt stops the call by err (stop); by vm.Interrupt for a nil s.
func (s *jsStops) interrupt(vm *goja.Runtime, err error) {
	if s == nil {
		vm.Interrupt(err)
		return
	}
	s.stop(err)
}

// jsStopGrace is how long jsStops.stop leaves the joins running to stop
// the call before it interrupts it.
const jsStopGrace = 250 * time.Millisecond

// jsStopGraceMax is the longest the joins are left to stop the call,
// from the stop, however many levels they go on ending.
const jsStopGraceMax = 4 * jsStopGrace

// jsStackLayout is where goja keeps a Runtime's call stack and its
// limit (vm.callStack, vm.maxCallStackSize), its value stack
// (vm.stack), a frame's pc and the program it was in (context.pc,
// context.prg) and a program's source (Program.src), found once by
// reflection: goja has no API to read them. found is false when this
// goja's layout isn't the one known, and then a join's frames aren't
// given back (jsFrames); values is -1 when the value stack isn't found,
// and then it isn't grown.
var jsStackLayout = sync.OnceValue(func() (l struct {
	vm, max, stack, pc, prg, src, values int
	prelude                              uintptr
	found                                bool
}) {
	l.values = -1
	defer func() {
		if recover() != nil {
			l.found = false
		}
	}()
	rt, ok := reflect.TypeOf(goja.Runtime{}).FieldByName("vm")
	if !ok || rt.Type.Kind() != reflect.Pointer || rt.Type.Elem().Kind() != reflect.Struct {
		return
	}
	v := rt.Type.Elem()
	mx, ok1 := v.FieldByName("maxCallStackSize")
	cs, ok2 := v.FieldByName("callStack")
	if !ok1 || !ok2 || mx.Type.Kind() != reflect.Int || cs.Type.Kind() != reflect.Slice || cs.Type.Elem().Kind() != reflect.Struct {
		return
	}
	pc, ok1 := cs.Type.Elem().FieldByName("pc")
	prg, ok2 := cs.Type.Elem().FieldByName("prg")
	if !ok1 || !ok2 || pc.Type.Kind() != reflect.Int || prg.Type != reflect.TypeOf((*goja.Program)(nil)) {
		return
	}
	src, ok := reflect.TypeOf(goja.Program{}).FieldByName("src")
	if !ok || src.Type.Kind() != reflect.Pointer || len(rt.Index) != 1 || len(mx.Index) != 1 || len(cs.Index) != 1 ||
		len(pc.Index) != 1 || len(prg.Index) != 1 || len(src.Index) != 1 {
		return
	}
	l.vm, l.max, l.stack, l.pc, l.prg, l.src = rt.Index[0], mx.Index[0], cs.Index[0], pc.Index[0], prg.Index[0], src.Index[0]
	if vs, ok := v.FieldByName("stack"); ok && len(vs.Index) == 1 && vs.Type.Kind() == reflect.Slice &&
		vs.Type.Elem() == reflect.TypeOf((*goja.Value)(nil)).Elem() {
		l.values = vs.Index[0]
	}
	if jsMemProg == nil {
		return
	}
	l.prelude = reflect.ValueOf(jsMemProg).Elem().Field(l.src).Pointer()
	l.found = l.prelude != 0
	return
})

// jsFrames gives back, to a join (the prelude's enter and leave), the
// call-depth frames the Sandbox's own code takes, so that an array
// inside an array costs no MaxDepth frames, as goja's join (Go, calling
// Go) costs none (#952 review r952n M2: a nested array 199 levels deep
// failed with RecursionError), while a macro's own toString, getter or
// toLocaleString that a join calls costs the frames it does without the
// Sandbox: 2 a call, as goja's Go calls it.
//
// A frame is the Sandbox's when the code that pushed it was the
// prelude's (its program's source is the prelude's), or when it is the
// mark goja pushes (pc -2) as Go calls a function of the prelude's (a
// wrapper, joinItems' forEach callback). enter counts them, on the call
// stack since the join around it started (the first, those just below
// it), and gives back that count, less what the join around it gave for
// the frames to come (its n), plus n: the frames this one's walk will
// take before an item's conversion calls a macro's function (forEach,
// its callback and the conversion, 3, or the conversion alone, 1). With
// no call-depth limit (MaxDepth off, past math.MaxInt32/2) it gives
// nothing.
type jsFrames struct {
	vm     *goja.Runtime
	levels []jsFrameLevel
}

type jsFrameLevel struct {
	pos      int   // the call stack's length at enter
	n, given int64 // enter's n, and what it gave
}

func newJSFrames(vm *goja.Runtime) *jsFrames { return &jsFrames{vm: vm} }

func (f *jsFrames) enter(n int64) int64 {
	l := jsStackLayout()
	if !l.found {
		return 0
	}
	v := reflect.ValueOf(f.vm).Elem().Field(l.vm).Elem()
	if l.values >= 0 {
		growValues(v.Field(l.values))
	}
	cs := v.Field(l.stack)
	top := cs.Len()
	limit := v.Field(l.max).Int()
	lv := jsFrameLevel{pos: top, n: n}
	if limit >= math.MaxInt32/2 {
		f.levels = append(f.levels, lv)
		return 0
	}
	ours := func(i int) bool {
		c := cs.Index(i)
		if p := c.Field(l.prg); !p.IsNil() {
			return reflect.NewAt(p.Type().Elem(), p.UnsafePointer()).Elem().Field(l.src).Pointer() == l.prelude
		}
		if c.Field(l.pc).Int() != -2 {
			return false
		}
		if i+1 == top {
			return true
		}
		p := cs.Index(i + 1).Field(l.prg)
		return !p.IsNil() && reflect.NewAt(p.Type().Elem(), p.UnsafePointer()).Elem().Field(l.src).Pointer() == l.prelude
	}
	var count, before int64
	if k := len(f.levels); k > 0 {
		before = f.levels[k-1].n
		for i := f.levels[k-1].pos; i < top; i++ {
			if ours(i) {
				count++
			}
		}
	} else {
		for i := top - 1; i >= 0 && ours(i); i-- {
			count++
		}
	}
	lv.given = count - before + n
	f.levels = append(f.levels, lv)
	f.vm.SetMaxCallStackSize(int(limit + lv.given))
	return lv.given
}

// growValues grows goja's value stack s (vm.stack) to twice its size
// when less than half of it is left: goja grows it 1,024 values at a
// time, copying all of it each time, so a join level (a dozen values or
// more) that runs it deeper copied it again every few dozen levels, a
// cost that grew with the square of the depth (10,000 joins inside each
// other copied 675 MB, most of their time, and took 7 to 12 s under
// -race on CI: #952 round 16c). goja replaces the stack with a longer
// copy in the same way, keeping its length, so code running holds it by
// index only.
func growValues(s reflect.Value) {
	n, c := s.Len(), s.Cap()
	if c < 1024 || c-n >= c/2 {
		return
	}
	s = reflect.NewAt(s.Type(), unsafe.Pointer(s.UnsafeAddr())).Elem()
	grown := reflect.MakeSlice(s.Type(), n, 2*c)
	reflect.Copy(grown, s)
	s.Set(grown)
}

func (f *jsFrames) leave(given int64) {
	if k := len(f.levels); k > 0 {
		f.levels = f.levels[:k-1]
	}
	l := jsStackLayout()
	if !l.found || given == 0 {
		return
	}
	v := reflect.ValueOf(f.vm).Elem().Field(l.vm).Elem()
	f.vm.SetMaxCallStackSize(int(v.Field(l.max).Int() - given))
}

// jsGlue is the Sandbox join's last step (glue1, glue2): the call's
// arguments, each a string, joined by its this, the separator, as
// goja's join joins them, but in a string sized once, which the prelude
// counted just before. goja's join grows its buffer as it goes, and
// made about five times the result's bytes, garbage the count missed:
// a join inside a join went past its budget by a quarter (#952 review
// r952o M2). unicode is the prelude's word that a text is past ASCII,
// so the string is made as UTF-16 from the start.
func jsGlue(unicode bool) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		sep := jsString(call.This)
		var b goja.StringBuilder
		if len(call.Arguments) == 0 {
			return b.String()
		}
		n := sep.Length() * (len(call.Arguments) - 1)
		for _, p := range call.Arguments {
			n += jsString(p).Length()
		}
		if unicode {
			b.LikelyUnicode(n)
		} else {
			b.Grow(n)
		}
		for i, p := range call.Arguments {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(jsString(p))
		}
		return b.String()
	}
}

// jsString is v as a goja String (each of a join's parts is one).
func jsString(v goja.Value) goja.String {
	if s, ok := v.(goja.String); ok {
		return s
	}
	s, _ := v.ToString().(goja.String)
	return s
}

// jsArrayLayout is where goja keeps an array's count of items that are
// accessors or have other than the default attributes (propValueCount),
// found once by reflection: goja has no API for it. found is false when
// this goja's layout isn't the one known, and then no array is calm.
var jsArrayLayout = sync.OnceValue(func() (l struct {
	self           int
	dense, sparse  reflect.Type
	dCount, sCount []int
	found          bool
}) {
	defer func() {
		if recover() != nil {
			l.found = false
		}
	}()
	vm := goja.New()
	f, ok := reflect.TypeOf(goja.Object{}).FieldByName("self")
	if !ok {
		return
	}
	l.self = f.Index[0]
	impl := func(v goja.Value) reflect.Value {
		return reflect.ValueOf(v.(*goja.Object)).Elem().Field(l.self).Elem()
	}
	sparse, err := vm.RunString("var a = []; a[100000] = 1; a")
	if err != nil {
		return
	}
	d, s := impl(vm.NewArray(1)), impl(sparse)
	if d.Kind() != reflect.Pointer || s.Kind() != reflect.Pointer || d.Type() == s.Type() {
		return
	}
	dc, ok1 := d.Type().Elem().FieldByName("propValueCount")
	sc, ok2 := s.Type().Elem().FieldByName("propValueCount")
	if !ok1 || !ok2 || dc.Type.Kind() != reflect.Int || sc.Type.Kind() != reflect.Int {
		return
	}
	l.dense, l.sparse, l.dCount, l.sCount, l.found = d.Type(), s.Type(), dc.Index, sc.Index, true
	return
})

// jsCalm is whether v is an array a read of whose items and length runs
// no code: an Array (dense or sparse goja array, not a Proxy) whose
// prototype is proto (Array.prototype) and whose items are all plain
// values (no accessors). With jsQuiet, its holes read nothing either.
func jsCalm(v goja.Value, proto *goja.Object) bool {
	o, ok := v.(*goja.Object)
	if !ok || o.Prototype() != proto {
		return false
	}
	l := jsArrayLayout()
	if !l.found {
		return false
	}
	self := reflect.ValueOf(o).Elem().Field(l.self).Elem()
	if !self.IsValid() {
		return false
	}
	switch self.Type() {
	case l.dense:
		return self.Elem().FieldByIndex(l.dCount).Int() == 0
	case l.sparse:
		return self.Elem().FieldByIndex(l.sCount).Int() == 0
	}
	return false
}

// jsQuiet is whether Array.prototype and Object.prototype, as a calm
// array's prototypes, have no items (array indices) a hole would read,
// and are each other's.
func jsQuiet(arrProto, objProto *goja.Object) bool {
	jsQuietScans.Add(1)
	if arrProto.Prototype() != objProto || objProto.Prototype() != nil {
		return false
	}
	for _, o := range [2]*goja.Object{arrProto, objProto} {
		for _, k := range o.GetOwnPropertyNames() {
			if n, err := strconv.ParseUint(k, 10, 32); err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == k {
				return false
			}
		}
	}
	return true
}

// jsQuietScans counts jsQuiet's scans, for a test that they are few.
var jsQuietScans atomic.Int64

// jsMemScale is what the prelude's checks count of the sizes they
// find (est): 1, or less in a test that makes them miss on purpose, so
// that the backstop is what has to catch it.
var jsMemScale = 1.0

// jsArrayType is the type goja exports an array as (dense or sparse);
// a Proxy's is another.
var jsArrayType = reflect.TypeOf([]interface{}{})

// jsKind is 1 for an array a Proxy isn't (its length can't be a getter
// or a trap), 2 for a Proxy, 3 a Number object and 4 a String object
// (which JSON.stringify converts), else 0.
func jsKind(v goja.Value) int {
	o, ok := v.(*goja.Object)
	if !ok || o == nil { // a nil *goja.Object: a this not known, as Function.prototype.bind.bind(f)'s
		return 0
	}
	switch o.ExportType() {
	case jsArrayType:
		// A Set exports as an array too.
		if o.ClassName() == "Array" {
			return 1
		}
	case jsProxyType:
		return 2
	}
	switch o.ClassName() {
	case "Number":
		return 3
	case "String":
		return 4
	}
	return 0
}

// jsParts is a Proxy's target and handler, or null for a revoked one
// or anything else (#952 review r952k M3).
func jsParts(vm *goja.Runtime, v goja.Value) goja.Value {
	if o, ok := v.(*goja.Object); ok {
		if p, ok := o.Export().(goja.Proxy); ok {
			if h := p.Handler(); h != nil {
				return vm.NewArray(p.Target(), h)
			}
		}
	}
	return goja.Null()
}

// jsProxyType is the type goja exports a Proxy as.
var jsProxyType = reflect.TypeOf(goja.Proxy{})

// quotedLen is the chars of JSON.stringify's quoted text of v (goja's
// quote): \" and \\ and \b \t \n \f \r are 2, another control char 6 (\u00XX),
// a lone surrogate 6, any other 1, and the quotes 2.
func quotedLen(v goja.Value) int64 {
	s, text, ascii := jsText(v)
	n := int64(2)
	esc := func(c uint16) int64 {
		switch {
		case c == '"' || c == '\\' || c == '\b' || c == '\t' || c == '\n' || c == '\f' || c == '\r':
			return 2
		case c < 0x20:
			return 6
		}
		return 1
	}
	if ascii {
		for i := 0; i < len(text); i++ {
			n += esc(uint16(text[i]))
		}
		return n
	}
	l := s.Length()
	for i := 0; i < l; i++ {
		c := s.CharAt(i)
		switch {
		case c >= 0xd800 && c < 0xdc00 && i+1 < l && s.CharAt(i+1) >= 0xdc00 && s.CharAt(i+1) < 0xe000:
			n += 2
			i++
		case c >= 0xd800 && c < 0xe000:
			n += 6
		default:
			n += esc(c)
		}
	}
	return n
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
