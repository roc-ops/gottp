package gottp

import (
	"context"
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/roc-ops/gottp/api/python"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/sandbox"
	"github.com/roc-ops/gottp/internal/smhook"
	"github.com/roc-ops/gottp/internal/tmpllayout"
	"github.com/roc-ops/gottp/internal/yang"
)

// ValidateTemplate checks a template string: it compiles it as
// CompileTemplate does and returns CompileTemplate's error, or nil when
// CompileTemplate accepts it. It is ValidateTemplateWithOptions with no
// options, without the warnings.
func ValidateTemplate(templateStr string) error {
	_, err := ValidateTemplateWithOptions(templateStr, nil)
	return err
}

// ValidateTemplateWithOptions checks a template string: it compiles it
// as CompileTemplateWithOptions does and returns the compile's warnings
// (GetWarnings) and its error. It parses nothing, so the template's
// outputs, returners and functions don't run; and the print of a Starlark
// macro block's top-level code, which runs as a template compiles, prints
// nothing. As with CompileTemplate, the compile reads the files the
// template's <extend>, <vars include=...> and <lookup include=...> name;
// for template text from an untrusted source, set options.Sandbox, which
// refuses those and the template's other side effects (ErrSandbox).
func ValidateTemplateWithOptions(templateStr string, options *CompileOptions) (warnings []string, err error) {
	if err := options.check(); err != nil {
		return nil, err
	}
	opts := compilerOptions(options)
	opts.Quiet = true
	ct, err := compiler.CompileTextWithOptions(templateStr, opts)
	if err != nil {
		return nil, err
	}
	result, err := withCompileFunctions(newCompiledTemplate(ct), options)
	if err != nil {
		return nil, err
	}
	return result.GetWarnings(), nil
}

// CompileTemplate compiles a TTP template text into a CompiledTemplate.
//
// The compiled template is immutable and stateless, allowing it to be used
// repeatedly without reset. It can be safely shared across goroutines.
//
// It is not safe for template text from an untrusted source: as in Python
// TTP, a template names files for gottp to read, with the process's
// permissions, relative paths from the working directory: the template
// an <extend template=...> names and the files <vars include=...> and
// <lookup include=...> name, read when it compiles, and the files an
// <input url=...> and a top-level group's input= name (a file, or each
// file in a directory), read each time it parses. So it can read any file
// the process can, and the file's text can show in GetWarnings, the
// results and errors; and its returner="file", returner="syslog" and
// returner="terminal" outputs write files, send packets and print when it
// is parsed. For template text from an untrusted source, compile with
// CompileOptions.Sandbox, which turns all of these off. Without a file
// system (GOOS=js, the browser editor) an <input url=...> fails the
// parse, and a group's input= reads nothing.
//
// Example:
//
//	template := `<group name="test">{{ value }}</group>`
//	compiled, err := gottp.CompileTemplate(template)
//	if err != nil {
//		// handle error
//	}
func CompileTemplate(templateText string) (*CompiledTemplate, error) {
	ct, err := compiler.CompileText(templateText)
	if err != nil {
		return nil, err
	}
	result := newCompiledTemplate(ct)
	result.source = templateText
	return result, nil
}

// CompileOptions contains options for template compilation.
// Functions registered here are baked into the compiled template and available
// for all subsequent Parse() calls without needing to pass them in ParseOptions.
//
// Precedence: built-in functions < CompileOptions functions < ParseOptions functions
type CompileOptions struct {
	// Functions provides custom functions baked into the compiled template,
	// organized by scope. These functions are available for all Parse() calls
	// and can be overridden per-parse via ParseOptions.Functions.
	Functions *Functions

	// Sandbox turns off every side effect the template could cause, for
	// template text from an untrusted source. Python TTP has no such
	// option; without it gottp does what TTP does. With it, the compile
	// (or LoadCompiledTemplateWithOptions) fails, with an error that
	// matches ErrSandbox and names the tag, on the first of:
	//   - a file read: <extend template=...>, <vars include=...>,
	//     <lookup include=...> and <input url=...> (and so no
	//     TTP_TEMPLATES_DIR lookup either);
	//   - a file write: returner="file", and format="excel" with update,
	//     which reads the workbook it updates;
	//   - network use: returner="syslog" (UDP), and the dns and rdns match
	//     functions (DNS queries);
	//   - printing: returner="terminal", the print match function and the
	//     test input function.
	// A top-level group's input= then names only an input passed to Parse,
	// never a file, as in the browser build, and a Starlark macro's print
	// prints nothing. JavaScript and Starlark macros have no other access
	// to the host. A custom function (Functions) is the caller's, so the
	// option allows it whatever its name; give one in Functions rather
	// than ParseOptions to override a refused built-in such as print.
	//
	// The option is saved with the template (SaveCompiledTemplate), and a
	// parse of a template compiled with it refuses any side effect it
	// still meets. Bytes from an untrusted source can say anything, so
	// load those with LoadCompiledTemplateWithOptions and Sandbox, which
	// checks the loaded template as the compile does.
	//
	// Sandbox also tightens the default MacroLimits: each macro call may
	// run 100,000,000 Starlark steps and 2 seconds, a whole parse 30
	// seconds, and the values its macros' size-checked built-ins make
	// ("a" * n, ''.join(l), sorted(), "a".repeat(n), new ArrayBuffer(n))
	// 1 GiB together (MacroLimits.ParseAlloc), so a template can't take
	// the host's memory with a macro that builds a huge string or list in
	// one call, or a <vars> or <lookup> that does. That budget is the
	// parse's own: parses running side by side don't count against each
	// other. A parse over it fails with an error that matches
	// ErrMemoryLimit and ErrSandbox, and a <vars> or <lookup> over it
	// fails the compile with one. What a macro builds from many small
	// values (a comprehension, a loop of appends, a JavaScript push loop
	// or Object.assign) isn't counted, and neither is a JavaScript
	// string's +, += or template literal, which can double a string in
	// each step: Starlark's step limit and the time limits bound the
	// former, only the time limits the latter (JavaScript has no step
	// limit; #957 tracks counting them). Run the process with an OS
	// memory limit to bound those too. MacroLimits.ParseMemory bounds
	// what is built a little at a time, but not a string doubled in each
	// step, which passes it by gigabytes (see ParseMemory).
	Sandbox bool

	// MacroLimits bound each macro call of the template's parses; nil
	// gives the defaults (see MacroLimits). ParseOptions.MacroLimits
	// overrides them for one parse.
	MacroLimits *MacroLimits

	// Vars are variables the template is compiled with, as Python TTP
	// builds a template with ttp(vars=...) and the variables add_vars
	// added before add_template (ParserOptions.Vars): a match variable's
	// chain() and re(), which are read when the template compiles, can
	// name them, as can a group's chain= and functions=. They are also
	// every parse's variables, under the template's <vars>, which
	// override them, and under the vars passed to Parse and
	// ParseOptions.Vars, which override both. Variables passed only at
	// parse time can't feed chain() or re(). LoadCompiledTemplateWithOptions
	// takes them as parse variables only: the saved template's chain()
	// and re() calls were read when it was compiled.
	//
	// As with ttp(vars=...), a variable whose value names a variable
	// getter (gethostname, getfilename, a Functions.Variable) is a getter:
	// it is set to the getter's result on each input, unless the
	// template's <vars> sets the name or the parse passes another value
	// for it (#399). Variables LoadCompiledTemplateWithOptions takes are
	// parse variables, and never getters.
	Vars Vars
}

// MacroLimits bound each call of a Starlark or JavaScript macro in a
// parse: a group, match, input or output macro, with every function it
// calls (MaxSteps, Timeout, MaxDepth), and a whole parse (ParseSteps,
// ParseTimeout, ParseAlloc, ParseMemory). A call or parse that runs past a step,
// time or memory limit fails the parse with an error that matches
// ErrMacroLimit; a call that recurses past MaxDepth fails it with
// Python's RecursionError, as Python TTP's parse fails. ParseOptions.Context cancels a parse too.
//
// A zero field takes the default, and a negative one turns the limit off.
// The defaults are MaxDepth 1000, Python's recursion limit, and no step,
// time or memory limit, as in Python TTP, where a macro that never
// finishes hangs the parse; with the Sandbox option they are MaxSteps
// 100,000,000 (about 0.7 s of Starlark), Timeout 2 s, ParseTimeout 30 s
// and ParseAlloc 1 GiB. Each field of ParseOptions.MacroLimits overrides
// CompileOptions.MacroLimits', which overrides the default.
//
// ParseAlloc and ParseMemory bound memory. A macro block's top-level code
// has its own step limit, which is always on: 200,000,000 Starlark steps,
// at the compile and in each parse that runs it again.
type MacroLimits struct {
	// MaxSteps is the most Starlark execution steps one call may take,
	// about 150 million a second. JavaScript has no step count.
	MaxSteps int64
	// Timeout is the longest one call may run. Starlark checks it between
	// steps, so a call inside one long built-in (sorting a huge list)
	// stops only when that returns.
	Timeout time.Duration
	// MaxDepth is the deepest one call may nest function calls. Starlark
	// checks it every few hundred steps, so a recursion can go a little
	// deeper before it fails. With the Sandbox option, MaxDepth turned
	// off or set above 3,000 is 3,000, the Sandbox's own limit, so that a
	// recursion fails before Go's stack would end the process. goja's way
	// back out of a recursion through a built-in (a toString calling
	// String on itself) takes time that grows with the square of the
	// depth: about 0.25 s at 3,000, 2.5 s at 10,000.
	MaxDepth int
	// ParseSteps is the most Starlark execution steps all the macro calls
	// of one parse may take together, so that a parse of many records
	// can't take many times MaxSteps. JavaScript has no step count.
	ParseSteps int64
	// ParseTimeout is the longest one whole parse may run, macros or not:
	// the parse checks it between records, and a running macro call
	// checks it as it checks Timeout (a JavaScript call is interrupted).
	// Matching a group's lines against the input isn't checked, so a
	// parse can run past ParseTimeout by as long as that takes. The time
	// a ParseStream callback takes doesn't count. With child templates it
	// bounds them all, and the outputs after them, together. It fails the
	// parse with an error that matches ErrMacroLimit and
	// context.DeadlineExceeded.
	ParseTimeout time.Duration
	// ParseMemory is the most bytes the process's Go heap may grow by
	// while one parse runs (#929): its records and results, a joinmatches
	// or to_list, and its macros' values, built in one call or a little
	// at a time. The default is none, with or without the Sandbox option;
	// a negative value turns it off. A parse over it fails with an error
	// that matches ErrMemoryLimit, ErrSandbox and ErrMacroLimit, which
	// says "MacroLimits.ParseMemory".
	//
	// It is a process-wide measure. Neither go.starlark.net nor goja
	// counts what a macro allocates, so gottp watches the process's Go
	// heap: every 2 ms while the parse runs it reads the heap, and once
	// that has grown more than ParseMemory since the parse began it runs
	// a garbage collection, and fails the parse if what is surely still
	// live (less what was allocated during the collection) has, and a
	// collection at least 4 ms later finds that too, so garbage made
	// fast doesn't fail it. A parse is stopped between records, or in a macro call as a
	// ParseTimeout stops it, so it can go past ParseMemory by what it
	// allocates in a few ms, and what it keeps while a collection runs.
	// So it doesn't bound a JavaScript string's +, += or template
	// literal doubled in each step: every step allocates more than the
	// last, and the parse doubles the string several times more before
	// the collections confirm it (with ParseMemory at 64 MiB, the heap
	// reached 0.9 to 1.8 GiB for s += s and s = s + s, and over 3 GiB for
	// a template literal). Only an OS memory limit bounds that.
	// The heap is collected when the parse begins, so garbage left from
	// before (an earlier parse's results) is not counted in its
	// starting point. The size-checked built-ins (see ParseAlloc)
	// also check the heap's room before they make a value. A ParseStream
	// callback's memory doesn't count, nor does what was allocated before
	// the parse began (the input). Since the heap is the process's, in a
	// process running several parses at once, or doing other work, their
	// growth counts against this parse's ParseMemory too, and can fail a
	// parse that is itself well within it: set it with room for them all,
	// or use ParseAlloc, which counts one parse alone. With child
	// templates it bounds them all together.
	//
	// The compile bounds a <vars> or <lookup> body, and what its python
	// loader builds, by the CompileOptions.MacroLimits ParseMemory and
	// ParseAlloc, with the same errors.
	ParseMemory int64
	// ParseAlloc is the most bytes the values one parse's size-checked
	// built-ins make may take together (#929): a budget of the parse's
	// own, which other parses in the process don't spend. The default is
	// none, and 1 GiB (1 << 30) with the Sandbox option; a negative value
	// turns it off (with the Sandbox, its JavaScript checks still run,
	// with no budget, so its limits on recursion still hold). A budget
	// of 1 byte to under MinParseAlloc (16 MiB) is a configuration error
	// (ErrInvalidMacroLimits from the compile, validate, load or parse
	// given it), never raised: under it, what a JavaScript join makes
	// between gottp's reads of the heap is too much for the eighth past
	// the budget a join is bounded to. A built-in that would make a value of 64 KiB or more
	// works out its size first and fails, before it makes the value, when
	// that is more than is left of the budget; the value then counts.
	// Nothing is taken off when a value is freed, but once the values
	// counted are more than the budget, gottp collects the heap and
	// counts from the process's live Go heap instead, which holds all the
	// parse still holds: a loop that makes each value from the last
	// (s = s + line) goes on, while one that keeps them fails. After a
	// collection the count may pass the budget by an eighth of it before
	// the next, so a process whose live heap is near the budget collects
	// once for each eighth, not for each value (and, once a collection
	// finds the live heap no bigger than the last, once for the room left
	// and an eighth more); a kept value still fails within an eighth past
	// the budget. The live heap is the process's:
	// other parses' values, other work's and a large input count in it
	// (though not in the count before the first collection), so a value
	// fails, however small next to the budget, when the process's live
	// heap is within its size of the budget, and every checked value
	// fails when the live heap is over it. A parse over it
	// fails with an error that matches ErrMemoryLimit, ErrSandbox and
	// ErrMacroLimit, which says "MacroLimits.ParseAlloc".
	//
	// The size-checked built-ins are, in Starlark, x * n and x *= n,
	// x + y and x += y, list.extend, list(), tuple(), set(), dict(),
	// bytes(), sorted(), reversed(), enumerate(), zip(), str(), repr(),
	// pow(), % with its widths and str.format with its widths and
	// precisions, str.join, str.replace, str.split and its kin, upper,
	// lower, title and capitalize, a slice that copies (a list's, a
	// non-ASCII string's, or one with a step), dict.items(), keys(),
	// values(), copy() and update(), a set's union, intersection,
	// difference, symmetric_difference and update, and |, &, -, ^ (and
	// |= ...) of sets or dicts, however they are reached (an alias,
	// getattr); and in JavaScript, String repeat, padStart, padEnd,
	// concat, replace, replaceAll, split, match, normalize and the case
	// conversions, and a slice, substring, substr or trim of a non-ASCII
	// string (an eighth of it or more), encodeURIComponent, encodeURI,
	// escape and their decoders, Array join, toString, concat, fill (so
	// Array(n).fill), flat, map, slice, filter, splice, toReversed,
	// toSorted, toSpliced, with, from, the spread of an iterator
	// ([...a], [...a.keys()], [...map], f.apply), Object.keys, values,
	// entries, getOwnPropertyNames, getOwnPropertyDescriptors, assign and
	// fromEntries, JSON.parse and JSON.stringify, new Map and new Set,
	// new ArrayBuffer and the typed arrays and their copies.
	// A Starlark x + y, and a string's, bytes' or tuple's x += y, count
	// the whole new value, as do JavaScript's String and Array concat and
	// slice: the macro may keep it beside x and y. A list's x += y or extend, which
	// grows the list in place, counts what it adds, and checks the whole
	// list against what is left when its size passes a power of two. What
	// a macro builds from many small values (a comprehension, a loop of
	// appends, a JavaScript push loop, an object spread {...o}) isn't
	// counted: Starlark's step limit and the time limits bound it. Nor
	// are the few built-ins that copy what can't be sized without the
	// cost of the copy: a JavaScript slice, substring or trim of a
	// non-ASCII string shorter than an eighth of it (and ASCII itself),
	// Object.groupBy and Map.groupBy, and the spread of a
	// generator or a matchAll iterator. A JavaScript string's +, += and
	// template literal aren't counted either (#957 tracks counting them),
	// and as JavaScript has no step limit only the time limits bound
	// them, though a string doubled in each step reaches gigabytes well
	// within those. An OS memory limit on the process bounds all of
	// these; ParseMemory bounds a value built a little at a time, but
	// not a string doubled in each step (see ParseMemory).
	// Iterating a JavaScript array (for...of, a spread, Array.from)
	// counts each item it steps to at what a spread keeps of it
	// (measured, #959: 20 bytes, 36 a key, 660 an entry), so a loop goes
	// on and a spread fails once it is more than is left. A spread, a
	// rest element or Array.from (which the script's instruction tells
	// from a loop), of an array, a Map, a Set or a typed array, first
	// asks that its array's peak as it grows fit beside the live heap
	// within the budget, and its steps' garbage is collected within what
	// is left beside that peak while it runs (a spread into a call that grows an
	// array, until the call returns). An array's items no check counted (a push
	// loop's) are counted when it is iterated, and what they grew by
	// since each time it is iterated again with its length changed or
	// the heap having allocated 64 KiB or a 16th of the count since its
	// last walk. The walk counts a number, a string's characters, an
	// array's slots and its own items, and a typed array's bytes; at a
	// fixed size whatever they hold, what lies a level deeper, a plain
	// object (80 bytes a property, not its values) and a Map or a Set
	// (its own properties, not its entries), which can pass at several
	// times the count. An object repeated next to itself counts once,
	// and the count stops past twice the budget. A call's spread's ask
	// is held until its callee returns, with 32 bytes more for each item
	// goja's stack holds already when the spread will grow it, and the
	// garbage measured after a runtime collection is bounded by what was
	// allocated since. Each of a call's several spreads asks what the
	// earlier ones hold beside its own, whatever the callee (a function,
	// Math.max, Array.of, push). A spread into push, unshift or splice of
	// an array asks 20 bytes for each item the array holds already and,
	// for each item it adds, 20 more and 64 more past a quarter of the
	// array's length (the copies its growth leaves), counting 4 more an
	// added item: called on the array (a.push(...b)), through
	// Function.prototype.call (p.call(a, ...b), [].unshift.call(a, ...b),
	// Array.prototype.splice.call(a, i, 0, ...b), p.call(...ab) with the
	// array first, Function.prototype.call.bind(a.push)), bound by bind
	// (a.push.bind(a): 48 bytes an item more a bound function), given its
	// list by Function.prototype.apply or Reflect.apply (through call
	// too), or on a Proxy of an array. A call's only spread that asks
	// more than is left collects the heap, then asks, of the 64, only
	// what the runtime's next collection leaves; a call's several
	// spreads ask the 64 in full. An array-like counts 80 bytes an item
	// more. Any other callee but a script's function, bind or a
	// built-in that keeps none (Math.max, Math.min, Math.hypot,
	// String.fromCharCode, String.fromCodePoint, Date.UTC) asks at least
	// 640 bytes an item with the call's own, as a spread into push on a
	// Proxy of an array or an array-like does; a Proxy with no apply
	// trap is asked as the function it wraps, and Array and Array.of with
	// Array or no constructor as its this count 16 bytes an item (with
	// another constructor, Array.of is asked as keeping every item). A spread given to bind counts 48 bytes an
	// item and, bound to a grower with an array, what that spread into
	// it asks; bound to a script's function, 48 more for each bound
	// function it is reached through and what it keeps (to one that
	// makes arguments, 48 and the larger of 244, what a later call of it
	// makes, and 144 with 48 for each bound function: 292 through one
	// or two); to a callee
	// that may keep them, at least 640 (a bound bind or call is asked
	// as the function it was bound to). A script's
	// function that makes an arguments object or a rest parameter of the
	// spread counts 144 or 32 bytes an item as kept, which what it
	// returns may hold: part of the call's ask, it stays counted once
	// the function returns, and what a bound function's call copies
	// past it, or a built-in keeps, is counted at the spread's last
	// item. A spread into a grower holds the array's old copy (20 bytes
	// an item) beside its growth until the call returns, and an eighth of
	// the copies its growth leaves is asked past any collection, which
	// marks those made while it runs as live; a bound function's call
	// keeps its own arguments where gottp reads them only when bind was
	// given none past its this; apply, Reflect.apply and
	// Reflect.construct of a list ask 32 bytes an item past what their
	// function makes of each (144 for an arguments object, 16 for a
	// rest, none for a function that makes neither or a built-in that
	// keeps none: Math.max, Math.min, Math.hypot, String.fromCharCode,
	// String.fromCodePoint, Date.UTC; 16 for Array or Array.of with
	// Array or no constructor as its this, 608 for Array.of with another
	// constructor or a this not known, 196 for a generator, an async, a
	// bound or any other function, 16 more through call; 256 into a
	// grower beside its growth), held while the function runs, and what
	// a script's function they reach keeps of it (Array.of with another
	// constructor: 96 bytes an item) stays counted, as for a spread; a
	// derived class with no constructor of its own is asked as the
	// parent it constructs with every argument, through each level, or
	// as a callee that may keep every item when that parent is a Proxy
	// with a construct trap; an item that is an accessor or isn't
	// writable counts 48 bytes past its value, a BigInt 48, neither
	// exported; and a
	// source that grows while it is spread asks 640 bytes for each item
	// past the length it was asked at. Array(n).fill(x) counts 40 bytes an item, asked before it
	// makes the array dense. A call's spread asks 84 bytes an item more, and 112
	// more when the function it reaches makes an arguments object of
	// them: one that reads arguments, called directly, bound, through
	// Function.prototype.call, or with the spread given to bind (its
	// bound function makes it when called); or a callee gottp can't
	// resolve (a Proxy, a bound call, one the spread's items name).
	// What the heap
	// allocates between checks past what they count (a push loop,
	// goja's slice, concat and fill) is measured as garbage, at each
	// check and every millisecond besides (a function's own loop makes
	// no checks; the timer acts by what the heap allocated, not how
	// often it runs, reads no heap the parse began beside, and counts
	// what the heap allocated while a collection it asked marked as the
	// parse's garbage, shared among the parses measured together; beside
	// a host holding the heap or not, a parse fails once what it keeps
	// and that garbage would pass its budget by an eighth (by none, read
	// without what the host let go of, when a collection began in its
	// hold and ended it, and no other parses with a budget ran in the
	// hold), unless other
	// parses with a budget run, and may fail beside
	// other work making garbage fast), which
	// collects near the budget (at it while a step a check let through
	// holds a reservation); the count is never raised to the live
	// heap it finds, which other parses and the host share, and lowered
	// no further than a 16th of the budget past it; but a spread whose
	// peak doesn't fit beside the count (and the garbage the process
	// allocated since the last collection) fits only if that live heap
	// leaves room for it, so parses spreading big arrays side by side
	// can fail each other. Near the budget a script making garbage runs
	// up to 2.3 times as long as without Sandbox (its collections). With
	// one CPU (GOMAXPROCS=1) a parse may pass its budget by up to about
	// twice for scripts that make garbage while keeping their arguments,
	// and beside memory the host holds by several times (up to about 7
	// times beside 256 MiB held), as none fails there for the garbage
	// made while a collection marks the host's heap; run with GOMAXPROCS
	// of 2 or more. On a loaded machine that gives
	// the timer's thread no CPU while the script runs, such a script
	// may rarely pass it by up to about 1.4 times. A few charges are more
	// than the value: an array's concat, slice and flat count about 8
	// times what they keep, toReversed and with about 4 times (a missing
	// item takes 65 bytes in their result; a nested array flat steps
	// into is no item, and concat counts only the items an array or an
	// array-like it spreads has, not a plain array's holes), and fill of
	// a part of an array whose first or last item is missing counts 128
	// bytes an item, about 4 times what it keeps. A Map's,
	// Set's or typed array's
	// iterator counts each item as it makes it, so a loop over a large
	// Map, whose items are garbage, goes on and a spread fails; an
	// array's counts each item past the length its array had when the
	// iterator was made (read then, once), so one made before its array
	// grows can't pass the budget either. An iterator from entries,
	// keys or values (a Map's, Set's or array's) also counts each
	// result its next makes, which a for-of loop, a spread and
	// Array.from don't. JSON.parse counts each value
	// it will make at about goja's size for it (within a tenth for the
	// shapes tested), and each level it opens, from a scan of its text,
	// so a text nested too deep fails before it parses (past 1,048,576
	// levels whatever the budget: goja parses a level on the Go stack);
	// normalize counts its result within about 1% under to 3% over its
	// length, but not goja's copies while it normalizes (up to 5 to 7
	// times it).
	// A built-in reads once what it builds from, for the check and
	// itself: an object argument's toString or valueOf, an array-like's
	// length (a getter or a Proxy's get), and the items, toJSONs and
	// getters join, String.raw, concat, flat, flatMap and JSON.stringify
	// build from as they read, failing once what they have read is more
	// than is left (the part made by then is held meanwhile). Once a
	// built-in has made its value, the value's real size (twice a
	// builder-made string's length) is counted when it is more than the
	// built-in counted, so a call passes the budget by no more than its
	// own value; fill, apply,
	// Reflect.apply and Reflect.construct, Object.assign (but for a
	// Proxy source), the iterators and JSON.parse (exact) have no such
	// count. The results of next called by hand on a [Symbol.iterator]
	// iterator (about 547 bytes each, 20 counted; a Map's 1,171, 640
	// counted), a generator's results, matchAll and exec matches and
	// small Object.entries and split results aren't counted.
	// With Sandbox these built-ins are functions of gottp's own:
	// Array.prototype[Symbol.iterator] is a function named values, not
	// values itself (likewise a Map's [Symbol.iterator], named entries,
	// and a Set's [Symbol.iterator] and keys, named values), and join of
	// an array inside itself fails at the call-stack limit and flat of
	// one at the budget (goja's own overflow the Go stack); an
	// array-like whose length a built-in reads once is given to it as a
	// stand-in with that length that reads the rest through (its holes
	// stay holes, and an array's is an array, so a subclass's species
	// makes the result); a map callback's third argument is the
	// array-like itself. An array, or a Proxy of one with no get trap,
	// gets no stand-in; USER_GUIDE lists how an escaped stand-in differs.
	// The default of 1 GiB is below a common container's memory and far
	// above what any macro of an ordinary template makes. With child
	// templates it bounds them all together.
	ParseAlloc int64
}

// ErrMemoryLimit is the error (errors.Is) a parse fails with when it goes
// past MacroLimits.ParseAlloc or ParseMemory, and a compile when a <vars>
// or <lookup> does. It also matches ErrSandbox.
var ErrMemoryLimit = memlimit.ErrLimit

// ErrMacroLimit is the error (errors.Is) a parse fails with when a macro
// call runs past MacroLimits.MaxSteps or MacroLimits.Timeout, the parse's
// macros run past MacroLimits.ParseSteps, the parse runs past
// MacroLimits.ParseTimeout, or ParseOptions.Context is done (that error
// also matches the context's error: context.Canceled or
// context.DeadlineExceeded).
var ErrMacroLimit = macro.ErrLimit

// ErrMacroPanic is the error (errors.Is) a parse fails with when goja,
// the JavaScript engine, panics with a Go value in a JavaScript macro
// call or in a <macro language="js"> block's top-level code, rather
// than throwing an exception the script could catch. The panic is
// recovered, so the host process goes on; its own error, if it is one,
// is wrapped too.
var ErrMacroPanic = macro.ErrEnginePanic

// ErrMacroCyclicResult is the error (errors.Is) a parse fails with when a
// Starlark or JavaScript macro's result holds itself (d["self"] = d):
// Python TTP keeps such a value, but a gottp result is plain Go data,
// which can't (#396). A dict the records share that a macro makes hold
// itself fails the parse only when a result holds it.
var ErrMacroCyclicResult = macro.ErrCyclicResult

// MinParseAlloc is the smallest MacroLimits.ParseAlloc budget: 16 MiB.
// A smaller one is a configuration error (ErrInvalidMacroLimits), never
// raised to it. The bound a parse keeps to (its budget plus an eighth)
// has room for what a macro's join makes between two of gottp's
// measures of the heap, and for a collection to finish, only at 16 MiB
// or more: under it, a join beside a heap other work holds passed the
// bound by a fixed 10 MiB or so, several eighths of a small budget
// (#952 review r952v M1).
const MinParseAlloc = memlimit.MinBudget

// ErrInvalidMacroLimits is the error (errors.Is) a compile, load or
// parse fails with, before any macro runs, when its MacroLimits are not
// ones gottp can keep to: a ParseAlloc above zero but under
// MinParseAlloc.
var ErrInvalidMacroLimits = errors.New("invalid MacroLimits")

// check is l's ErrInvalidMacroLimits, nil for valid limits (or nil l).
func (l *MacroLimits) check() error {
	if l != nil && l.ParseAlloc > 0 && l.ParseAlloc < MinParseAlloc {
		return fmt.Errorf("%w: MacroLimits.ParseAlloc is %d bytes, under the minimum of 16 MiB (MinParseAlloc): under it the budget plus an eighth leaves no room for what a macro's join makes between gottp's measures of the heap; set 16 MiB or more, or a negative value for no budget", ErrInvalidMacroLimits, l.ParseAlloc)
	}
	return nil
}

// internalLimits is l for the runtime; the zero Limits for nil.
func (l *MacroLimits) internalLimits() macro.Limits {
	if l == nil {
		return macro.Limits{}
	}
	return macro.Limits{MaxSteps: l.MaxSteps, Timeout: l.Timeout, MaxDepth: macro.DepthLimit(l.MaxDepth), ParseSteps: l.ParseSteps, ParseTimeout: l.ParseTimeout, ParseMemory: l.ParseMemory, ParseAlloc: l.ParseAlloc}
}

// ErrSandbox is the error (errors.Is) a template fails to compile, load or
// parse with when the Sandbox option refuses one of its side effects.
var ErrSandbox = sandbox.ErrDisallowed

// ErrPythonMacro is the error (errors.Is) a parse fails with when it calls
// a macro a <macro language="python"> block defines, which gottp doesn't
// run (#104), whichever block comes first and whatever language the
// template's other blocks are. While the template has such a block, a call
// of a macro no block gottp runs defines fails with it too, as the Python
// block might define it in a way gottp doesn't see (f = lambda ...); a
// template without one skips that call, as Python TTP does. A Go macro of
// the name (CompileOptions.Functions.Macro) runs instead.
var ErrPythonMacro = macro.ErrPythonMacro

// ErrInputNotBound is the error (errors.Is) PythonParser.AddInput and
// AddInputWithOptions return when the input goes to no template: none is
// added yet, or none has the name the input is for. Python TTP logs this
// and goes on, so a caller that wants TTP's behaviour can ignore it.
var ErrInputNotBound = python.ErrInputNotBound

// check is options' ErrInvalidMacroLimits (MacroLimits.check); nil for
// nil options.
func (options *CompileOptions) check() error {
	if options == nil {
		return nil
	}
	return options.MacroLimits.check()
}

// compilerOptions returns the internal compile options of options.
func compilerOptions(options *CompileOptions) compiler.Options {
	if options == nil {
		return compiler.Options{}
	}
	// <vars> and <lookup> bodies load at compile time: the ParseAlloc and
	// ParseMemory bounds cover them too (#929).
	l := macro.ResolveLimits(options.Sandbox, options.MacroLimits.internalLimits())
	return compiler.Options{
		Alloc:   l.ParseAlloc,
		Memory:  l.ParseMemory,
		Sandbox: options.Sandbox,
		Custom:  customFunctions(options.Functions),
		Vars:    maps.Clone(map[string]interface{}(options.Vars)),
	}
}

// customFunctions reports whether fns has a function of the name in scope;
// nil when fns is.
func customFunctions(fns *Functions) func(scope compiler.Scope, name string) bool {
	if fns == nil {
		return nil
	}
	return func(scope compiler.Scope, name string) bool {
		var ok bool
		switch scope {
		case compiler.ScopeMatch:
			_, ok = fns.Match[name]
		case compiler.ScopeGroup:
			_, ok = fns.Group[name]
		case compiler.ScopeInput:
			_, ok = fns.Input[name]
		case compiler.ScopeOutput:
			_, ok = fns.Output[name]
		case compiler.ScopeFormatter:
			_, ok = fns.Formatter[name]
			if !ok {
				_, ok = fns.Output[name]
			}
		case compiler.ScopeReturner:
			_, ok = fns.Returner[name]
		case compiler.ScopeVariable:
			_, ok = fns.Variable[name]
		case compiler.ScopeMacro:
			_, ok = fns.Macro[name]
		}
		return ok
	}
}

// CompileTemplateWithOptions compiles a TTP template text with compile-time options.
//
// Functions provided in CompileOptions are baked into the compiled template
// and available for all subsequent Parse() calls. They can be overridden
// per-parse via ParseOptions.Functions.
//
// Precedence for function resolution:
//   - built-in functions (lowest)
//   - CompileOptions.Functions (middle)
//   - ParseOptions.Functions (highest, per-parse)
//
// Example:
//
//	compiled, err := gottp.CompileTemplateWithOptions(template, &gottp.CompileOptions{
//		Functions: &gottp.Functions{
//			Match: map[string]gottp.MatchFunc{
//				"custom_transform": myTransformFunc,
//			},
//		},
//	})
func CompileTemplateWithOptions(templateText string, options *CompileOptions) (*CompiledTemplate, error) {
	if err := options.check(); err != nil {
		return nil, err
	}
	ct, err := compiler.CompileTextWithOptions(templateText, compilerOptions(options))
	if err != nil {
		return nil, err
	}
	result := newCompiledTemplate(ct)
	result.source = templateText
	return withCompileFunctions(result, options)
}

// withCompileFunctions bakes options.Functions into result, checking the
// template's calls of them.
func withCompileFunctions(result *CompiledTemplate, options *CompileOptions) (*CompiledTemplate, error) {
	ct := result.compiled
	if options != nil {
		result.macroLimits = options.MacroLimits.internalLimits()
		if len(options.Vars) > 0 {
			// The compile put them in result.vars already. A load
			// (LoadCompiledTemplateWithOptions) adds them over the saved
			// ones, as parse defaults only: chain() and re() were read
			// when the template was compiled.
			if result.vars == nil {
				result.vars = make(map[string]interface{}, len(options.Vars))
			}
			maps.Copy(result.vars, options.Vars)
		}
	}
	// Convert and store compile-time functions
	if options != nil && options.Functions != nil {
		result.compileFunctions = convertFunctions(options.Functions)
		if err := compiler.CheckCustomAttrCalls(ct, func(name string) bool {
			_, ok := result.compileFunctions.Group[name]
			return ok
		}); err != nil {
			return nil, fmt.Errorf("failed to compile template: %w", err)
		}
		if err := compiler.CheckCustomOutputAttrCalls(ct, func(name string) bool {
			_, ok := result.compileFunctions.Output[name]
			return ok
		}); err != nil {
			return nil, fmt.Errorf("failed to compile template: %w", err)
		}
		dropProvidedUnknownWarnings(ct, result.compileFunctions)
	}

	return result, nil
}

// dropProvidedUnknownWarnings removes the compile warnings about unknown
// function names that fns provides.
func dropProvidedUnknownWarnings(ct *compiler.CompiledTemplate, fns *compiled.RuntimeFunctions) {
	provided := func(u compiler.UnknownCall) bool {
		var ok bool
		switch u.Scope {
		case compiler.ScopeMatch:
			_, ok = fns.Match[u.Name]
		case compiler.ScopeGroup:
			_, ok = fns.Group[u.Name]
		case compiler.ScopeInput:
			_, ok = fns.Input[u.Name]
		case compiler.ScopeOutput:
			_, ok = fns.Output[u.Name]
		case compiler.ScopeFormatter:
			_, ok = fns.Formatter[u.Name]
			if !ok {
				_, ok = fns.Output[u.Name]
			}
		}
		return ok
	}
	drop := make(map[string]bool)
	for _, u := range ct.UnknownCalls() {
		if provided(u) {
			drop[u.Warning] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	kept := ct.Warnings[:0]
	for _, w := range ct.Warnings {
		if !drop[w] {
			kept = append(kept, w)
		}
	}
	ct.Warnings = kept
}

// CompiledTemplate is a stateless, immutable compiled template.
//
// Once compiled, a template can be used to parse multiple inputs without
// any state resets. The Parse() method is safe for concurrent use from
// multiple goroutines, though each goroutine should create its own Runtime
// instance (which happens automatically in Parse()).
//
// Compiled templates can be saved with SaveCompiledTemplate and loaded
// again with LoadCompiledTemplate.
type CompiledTemplate struct {
	compiled         *compiler.CompiledTemplate
	compileFunctions *compiled.RuntimeFunctions // compile-time custom function overrides from CompileOptions
	// pipelines holds the group pipelines every parse of this template
	// shares (built on first use); nil (a CompiledTemplate built by hand)
	// gives every parse its own.
	pipelines *compiled.PipelineCache
	// children are the child templates a template with child <template>s
	// parses, each as a template of its own (compiled.ChildTemplates); nil
	// for a template without.
	children []*compiled.ChildTemplate
	// macroLimits are CompileOptions.MacroLimits.
	macroLimits macro.Limits
	// vars are CompileOptions.Vars.
	vars map[string]interface{}
	// source is the template text CompileTemplate or
	// CompileTemplateWithOptions compiled, whose lines
	// MatchMapping.TemplateLine counts; "" for a template loaded from a
	// save, which doesn't keep it. layout is where the template's groups
	// and patterns stand in it (templateLayout), made on first use.
	source     string
	layoutOnce sync.Once
	layout     *tmpllayout.Layout
}

// templateLayout returns where ct's groups and patterns stand in its
// source text, or nil when ct has none (it was loaded from a save).
func (ct *CompiledTemplate) templateLayout() *tmpllayout.Layout {
	if ct == nil || ct.source == "" {
		return nil
	}
	ct.layoutOnce.Do(func() { ct.layout = tmpllayout.Analyze(ct.source, ct.compiled) })
	return ct.layout
}

func newCompiledTemplate(ct *compiler.CompiledTemplate) *CompiledTemplate {
	// CompileOptions.Vars come with the compiled template, so a template
	// loaded from a save has them too (#372).
	return &CompiledTemplate{compiled: ct, pipelines: compiled.NewPipelineCache(), children: compiled.ChildTemplates(ct), vars: maps.Clone(ct.CompileVars)}
}

// childTemplates returns ct's child templates (compiled.ChildTemplates),
// making them when ct was built by hand.
func (ct *CompiledTemplate) childTemplates() []*compiled.ChildTemplate {
	if ct.children == nil && ct.compiled != nil && len(ct.compiled.Templates) > 0 {
		return compiled.ChildTemplates(ct.compiled)
	}
	return ct.children
}

// HasChildTemplates reports whether the template has child <template>s.
// Python TTP parses each child as a template of its own, so Parse returns
// one result per child (see Parse) rather than the results of one
// template; both are an interface{}, so code that handles either shape
// checks this, or sets ParseOptions.Structure.
func (ct *CompiledTemplate) HasChildTemplates() bool {
	return ct.compiled != nil && len(ct.compiled.Templates) > 0
}

// TemplateNames returns the names of the templates a parse gives results
// for, in order: the template's name attribute ("_root_template_" when it
// has none) for a template without child templates, else each child's
// name attribute, or its index ("0", "1", ...) when it has none, and then,
// for a top template with groups of its own, the top template's name
// (its own results, which Python TTP doesn't have, come last). They are
// the keys of ParseOptions{Structure: "dictionary"}'s results, where the
// top template's own results never replace a child's of the same name.
func (ct *CompiledTemplate) TemplateNames() []string {
	if ct.compiled == nil {
		return nil
	}
	children := ct.childTemplates()
	if children == nil {
		return []string{ct.compiled.Name}
	}
	names := make([]string, len(children))
	for i, c := range children {
		names[i] = c.Name
	}
	return names
}

// parseTarget is one template a parse runs: the template itself, or one of
// its child templates.
type parseTarget struct {
	name   string
	rt     *compiled.Runtime
	groups []*compiler.CompiledGroup
	// own is set for the root template's own tags, parsed after the child
	// templates (compiled.ChildTemplate.Own).
	own bool
	// defaults are the CompileOptions.Vars the template's <vars> don't
	// set, which a parse's vars override.
	defaults map[string]interface{}
	// tmpl is the template the target is (or is a child template of),
	// whose layout gives MatchMapping.TemplateLine; nil gives none.
	tmpl *CompiledTemplate
}

// defaultVars returns the variables of vars that the template ct doesn't
// set in its <vars>; nil when there are none.
func defaultVars(vars map[string]interface{}, ct *compiler.CompiledTemplate) map[string]interface{} {
	var out map[string]interface{}
	for k, v := range vars {
		if _, ok := ct.Vars[k]; ok {
			continue
		}
		if out == nil {
			out = make(map[string]interface{}, len(vars))
		}
		out[k] = v
	}
	return out
}

// withDefaults returns vars over defaults: vars itself when there are no
// defaults.
func withDefaults(defaults, vars map[string]interface{}) map[string]interface{} {
	if len(defaults) == 0 {
		return vars
	}
	out := maps.Clone(defaults)
	maps.Copy(out, vars)
	return out
}

// targets returns the templates a parse of ct runs, with a new Runtime
// each, and whether they are ct's child templates.
func (ct *CompiledTemplate) targets() ([]parseTarget, bool) {
	children := ct.childTemplates()
	if children == nil {
		rt := compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines)
		rt.SetMacroLimits(ct.macroLimits)
		return []parseTarget{{
			name:     ct.compiled.Name,
			rt:       rt,
			groups:   ct.compiled.Groups,
			defaults: defaultVars(ct.vars, ct.compiled),
			tmpl:     ct,
		}}, false
	}
	targets := make([]parseTarget, len(children))
	for i, c := range children {
		rt := compiled.NewChildRuntime(c.Compiled, ct.compileFunctions, c.Pipelines, ct.compiled.Sandbox)
		rt.SetMacroLimits(ct.macroLimits)
		targets[i] = parseTarget{
			name:     c.Name,
			rt:       rt,
			groups:   c.Compiled.Groups,
			own:      c.Own,
			defaults: defaultVars(ct.vars, c.Compiled),
			tmpl:     ct,
		}
	}
	return targets, true
}

// GetWarnings returns the compile warnings: problems that don't stop the
// template from compiling, such as an unknown function name (skipped), a
// Python TTP function gottp doesn't support (skipped), a "|" inside quotes
// that splits a function chain, or a macro block that failed to compile as
// Starlark (skipped).
func (ct *CompiledTemplate) GetWarnings() []string {
	if ct.compiled == nil {
		return []string{}
	}
	return ct.compiled.Warnings
}

// ParseResult contains the parsed results and validation results
type ParseResult struct {
	Data              interface{}                       // Parsed data
	ValidationResults map[string]*yang.ValidationResult // YANG validation results by group name
	SourceMap         *SourceMap                        // Source map tracking input positions to results (optional)
	KeyFields         map[string][]string               // group name -> key field names (from keys= attribute on <group>)
	// KeyOrder gives the keys of the dicts in Data in the order Python
	// TTP's results have them (see KeyOrder). It is nil when the parse
	// recorded none: one without ParseOptions.KeyOrder, of a template
	// whose results' order shows nowhere (see KeyOrder).
	KeyOrder *KeyOrder
}

// KeyOrder gives the keys of the dicts of a parse's results in the order
// Python TTP's dicts have them: the order its results added them (#414).
// gottp's results are Go maps, which keep no order, so the parse records
// each map's key order beside the results, by the map's identity.
//
// TTP's order is the order _results_class builds each record in, which is
// not the template's line order: a later line's new keys come before the
// record's (TTP's result.update(record)), a joinmatches line's after
// them, a match function's fields right after their variable; then the
// group's defaults, in template order, then the keys each group function
// adds, in the order of the functions (sorted among one function's); a
// path's keys and child groups' keys go into a dict in the order they are
// first saved there. A dict a macro returns has its order.
//
// Keys of a map the parse didn't record (one the caller made, or one an
// output function built), and keys added to a recorded map afterwards,
// come after the recorded ones, sorted. Maps copied from the results are
// other maps: their keys are sorted.
//
// The outputs that keep a dict's order (the jinja2 formatter, csv,
// tabulate and table cells and key= rows, dict_to_list, Python's str() of
// the results with returner="terminal" or "file" and no format, the syslog
// returner's JSON, deepdiff, validate_yangson) and the parse's macros use
// it; json, yaml and pprint sort keys, as TTP's do. A parse records it
// when its template has outputs or macros, or functions whose results
// depend on it (a match function's to_str or sformat of a lookup's or a
// variable's dict, a group's sformat, validate or expand), or when
// ParseOptions.KeyOrder asks for it; recording costs memory for every
// record, so a parse of any other template records none. Either way its
// results are the PythonParser's.
//
// A KeyOrder holds alive the maps of the results it records, as long as
// it is reachable: a parse keeps only its results' maps in it, and a
// ParseStream only the record its callback has. It is safe for concurrent
// use, and one KeyOrder may serve parses that run concurrently.
type KeyOrder struct {
	tables []*keyorder.Table
}

// newKeyOrder is the KeyOrder of t, nil for none.
func newKeyOrder(t *keyorder.Table) *KeyOrder {
	if t == nil {
		return nil
	}
	return &KeyOrder{tables: []*keyorder.Table{t}}
}

// NewKeyOrder returns an empty KeyOrder, for ParseOptions.KeyOrder.
func NewKeyOrder() *KeyOrder {
	return &KeyOrder{tables: []*keyorder.Table{keyorder.New()}}
}

// Keys returns m's keys in Python TTP's order (see KeyOrder); a new slice.
// A nil KeyOrder gives them sorted.
func (o *KeyOrder) Keys(m map[string]interface{}) []string {
	return slices.Clone(o.keys(m))
}

func (o *KeyOrder) keys(m map[string]interface{}) []string {
	if o != nil {
		for _, t := range o.tables {
			if t.Has(m) {
				return t.Keys(m)
			}
		}
	}
	return keyorder.Sorted(m)
}

// table is the table a parse records into.
func (o *KeyOrder) table() *keyorder.Table {
	if o == nil || len(o.tables) == 0 {
		return nil
	}
	return o.tables[0]
}

// SourceMap tracks which parts of input text matched which template patterns
type SourceMap struct {
	// Inputs maps an input's name to its source map. When an input has
	// several datums (<input load="text"> tags that share a name or have
	// none, or the files an <input>'s url or a group's input= names),
	// each is an input of its own: the first is keyed by the name, the
	// i-th after it by the name, a NUL and i ("Default_Input\x001"). An
	// input's files come in name order.
	Inputs map[string]*InputSourceMap
}

// InputSourceMap contains source mapping for a single input
type InputSourceMap struct {
	Lines []*LineMapping // one entry per input line
	// File is the path of the file the input's lines came from (an
	// <input>'s url, a group's input= or a PythonParser input that names a
	// file or directory), as getfilename gives it; "" (and left out of
	// JSON) for text data.
	File string `json:",omitempty"`
}

// LineMapping represents the mapping for a single line of input
type LineMapping struct {
	LineNumber int             // 0-indexed line number
	Matched    bool            // whether this line matched
	Matches    []*MatchMapping // matches on this line
}

// MatchMapping represents a single match on a line
type MatchMapping struct {
	StartCol     int                  // start column (0-indexed)
	EndCol       int                  // end column (exclusive)
	GroupName    string               // group name that matched
	PatternIndex int                  // pattern index within group
	Variables    map[string]*VarRange // variable name -> character range
	// ResultPath is the path in the result structure (e.g., "interfaces[0]");
	// a ".", "*", "[" or "\" inside a key is escaped with "\", so "Gi\[1]"
	// is the key "Gi[1]" and "Gi[1]" item 1 of "Gi". A top group with
	// output= saves its records (and its child groups') in an item of its
	// own in the input's result, so their paths are relative to that item.
	// The path's first key, the top group's name, tells the items apart;
	// two top groups with the same name, only one with output=, both get
	// paths starting with that name.
	ResultPath string
	// Template is the name of the child template whose group matched
	// (CompiledTemplate.TemplateNames), or the top template's name for a
	// match of the top template's own groups, for a template with child
	// <template>s; ResultPath is then a path in that template's results for
	// the input. It is "" (and left out of JSON) for a template without
	// child templates.
	Template string `json:",omitempty"`
	// TemplateIndex is the position of Template's child among the
	// children (CompiledTemplate.TemplateNames), which is the index of its
	// item in the results with ParseOptions.Structure "list". It tells
	// apart two children with one name. It is 0 (and left out of JSON) for
	// the first child and for a template without child templates.
	TemplateIndex int `json:",omitempty"`
	// TemplateLine is the 1-based line, in the template text compiled
	// (CompileTemplate, CompileTemplateWithOptions), of the template line
	// whose pattern matched: the line PatternIndex counts in GroupName's
	// group, found as gottp's parser package (gate 1) finds it. A
	// {{ _headers_ }} line's match of a table's header row has it too. It
	// is 0 (and left out of JSON) when the line can't be found, and for a
	// template loaded from a save (LoadCompiledTemplate), which keeps no
	// template text.
	TemplateLine int `json:",omitempty"`
}

func init() {
	smhook.Compiled = func(ct any) *compiler.CompiledTemplate {
		if c, ok := ct.(*CompiledTemplate); ok && c != nil {
			return c.compiled
		}
		return nil
	}
	smhook.Parse = func(ct any, inputs map[string]string, opts any) (*compiled.SourceMap, error) {
		c, ok := ct.(*CompiledTemplate)
		if !ok || c == nil {
			return nil, fmt.Errorf("smhook.Parse: %T is not a *gottp.CompiledTemplate", ct)
		}
		po, _ := opts.(*ParseOptions)
		targets, children := c.targets()
		var sm *compiled.SourceMap
		if _, err := parseTargetsDetail(targets, children, Inputs(inputs), nil, po, true, &sm); err != nil {
			return nil, err
		}
		if sm == nil {
			sm = &compiled.SourceMap{Inputs: map[string]*compiled.InputSourceMap{}}
		}
		return sm, nil
	}
}

// VarRange represents the character range for a variable within a match
type VarRange struct {
	StartCol int // start column (0-indexed)
	EndCol   int // end column (exclusive)
}

// Parse executes the compiled template with given inputs and variables.
//
// This method is stateless and can be called repeatedly without reset.
// It does not modify the CompiledTemplate instance, making it safe for
// concurrent use from several goroutines.
//
// Parse does not validate: options.YANGModules is ignored (the modules are
// not even loaded). Use ParseWithValidation for YANG validation results.
//
// Parameters:
//   - inputs: Map of input names to input data strings
//   - vars: Map of variable names to variable values (can be nil)
//   - options: Parse options (can be nil for defaults)
//
// Returns:
//   - Parsed results, shaped as Python TTP shapes one template's results:
//     a []interface{} with one item per input (TTP's per_input results),
//     or for a template with results="per_template" the merged map, or a
//     []interface{} when the results are a list (an anonymous group, or a
//     group with output=: the other groups' results first, then one item
//     per such group). With a global <output format=...> whose returner
//     list includes self (the default), the formatter's value replaces them: a string (json, yaml, csv, pprint, tabulate,
//     ...) or, for format="table", a []interface{} of rows, headers
//     first.
//   - For a template with child <template>s, a []interface{} with one
//     item per child template, in template order, each that child's
//     results shaped as above: Python TTP's result(), which parses each
//     child as a template of its own, with its own inputs, vars, lookups,
//     macros and outputs. The data passed in inputs goes to every child.
//     The top template's own tags don't reach the children. Without
//     groups of its own they are ignored, as in TTP; with groups of its
//     own, Python TTP ignores them too, and gottp parses them as a
//     template of their own (its <input> tags' data included), the last
//     item, after the children's, which stay TTP's. A compile warning
//     says which applies. HasChildTemplates tells the two shapes apart,
//     and ParseOptions.Structure picks another shape.
//   - error if parsing fails
//
// Example:
//
//	result, err := compiled.Parse(
//		gottp.Inputs{"Default_Input": "interface Loopback0\n ip address 1.1.1.1/24"},
//		gottp.Vars{"site": "datacenter1"},
//		nil,
//	)
func (ct *CompiledTemplate) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error) {
	targets, children := ct.targets()
	result, err := parseTargets(targets, children, inputs, vars, options, false)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// ParseStream invokes fn for each record produced by the streamable
// groups in this template, dropping intermediate state between records
// to bound peak heap usage.
//
// Returns *TemplateNotStreamableError (matches ErrTemplateNotStreamable via
// errors.Is) if any top-level group fails the streamability check; in
// that case fn is never invoked.
//
// Calling order: groups in template definition order; within a group,
// matches in input scan order. No cross-group ordering guarantee.
//
// ParseStream does not validate. When options.YANGModules is set and the
// template has a group with a yang= attribute, the template is not
// streamable (*TemplateNotStreamableError, naming each such group): use
// ParseWithValidation, or omit YANGModules to stream without validation.
//
// If fn returns non-nil, parsing aborts immediately: that error is
// returned; no further fn invocations occur.
func (ct *CompiledTemplate) ParseStream(
	inputs Inputs,
	vars map[string]interface{},
	options *ParseOptions,
	fn func(record map[string]interface{}, srcRange [2]int, groupPath string) error,
) error {
	if fn == nil {
		return fmt.Errorf("ParseStream: callback is nil")
	}

	inputMap := inputData(inputs)

	// Convert vars to map[string]interface{}
	varMap := make(map[string]interface{})
	for k, v := range vars {
		varMap[k] = v
	}

	// ParseStream does not validate: YANG validation needs a group's whole
	// result. A template whose yang= groups would be validated is not
	// streamable, as one whose custom group functions would be applied.
	if options != nil && options.YANGModules != nil {
		if reasons := yangStreamReasons(ct.compiled.Groups); len(reasons) > 0 {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
	}
	if _, err := structureOf(options); err != nil {
		return err
	}
	opts, err := internalParseOptions(options, false)
	if err != nil {
		return err
	}
	defer opts.Shared.Release()

	targets, children := ct.targets()
	if children {
		// Every child template must stream before any streams, so fn is
		// never called for a template that can't stream.
		var reasons []string
		for _, t := range targets {
			err := t.rt.CheckStream(withDefaults(t.defaults, varMap), opts)
			if r := compiled.StreamGateReasons(err); r != nil {
				reasons = append(reasons, r...)
			} else if err != nil {
				return err
			}
		}
		if len(reasons) > 0 {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
	}
	if children {
		// The children share one global_vars, as TTP's templates do (#339).
		o := &compiled.ParseOptions{}
		if opts != nil {
			*o = *opts
		}
		o.GlobalVars = make(map[string]interface{})
		opts = o
	}
	for _, t := range targets {
		err := t.rt.ParseStream(inputMap, withDefaults(t.defaults, varMap), opts, fn)
		// Translate the internal stream-gate error into the public one.
		if reasons := compiled.StreamGateReasons(err); reasons != nil {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ParseWithValidation parses like Parse and, when options.YANGModules is
// set, validates the result of each group with a yang= attribute against
// those modules. Validation is the only difference from Parse: Parse
// neither loads the modules nor validates.
//
// ValidationResults has an entry for every yang= group, keyed by group
// name (a nested group's by name and parent record index, "name[0]"; a
// nested group without a name= by its parent's name and "(unnamed)", or
// "(unnamed N)" when the parent has several, as in
// "system.limits (unnamed)[0]"). A group that produced no records still gets one, so a yang= path that
// names no schema node is reported. With several inputs a group's results
// from each input are merged into its one entry. A nested group's index
// counts parent records per input, so with several inputs "name[0]" merges
// the first parent record of every input: it does not name one record.
// Without YANG modules ValidationResults is empty; an empty
// &YANGModules{} counts as modules set, so every yang= group gets an entry
// (a path error, with no modules to find the path in).
//
// With child templates each key starts with the child's name and "/"
// ("t1/interfaces"). A child whose name an earlier child has (or the root's
// own results, parsed last, when a child has the root's name) uses its
// name, "#" and its index among the children instead ("t1#2/interfaces"),
// so no child's entries replace another's.
func (ct *CompiledTemplate) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error) {
	targets, children := ct.targets()
	return parseTargets(targets, children, inputs, vars, options, true)
}

// parseTargets runs one parse of each of targets, in order: the template,
// or, with children set, each of its child templates. With validate set
// and YANG modules supplied it loads them once, validates the yang= groups
// and gives each yang= group an entry in ValidationResults; without, the
// modules are not loaded.
//
// For child templates the results are one item per child (or, with
// ParseOptions.Structure "dictionary", keyed by child name), each child's
// ValidationResults keys are prefixed with its name and "/" (with its
// name, "#" and its index among the children, the root's own results
// counted last, when an earlier child has its name), its KeyFields
// are merged into one map, and its source map is merged into one, each
// match naming its child (MatchMapping.Template). Every template is
// parsed before any template's outputs run, as in Python TTP, so a
// deepdiff template_before can name any child (DeferredTemplates).
func parseTargets(targets []parseTarget, children bool, inputs Inputs, vars Vars, options *ParseOptions, validate bool) (res *ParseResult, err error) {
	return parseTargetsDetail(targets, children, inputs, vars, options, validate, nil)
}

// parseTargetsDetail is parseTargets. With detail set it also turns source
// maps on with ParseOptions.SourceMapDetail and stores the internal source
// map in *detail, for gottp's parser package (internal/smhook).
func parseTargetsDetail(targets []parseTarget, children bool, inputs Inputs, vars Vars, options *ParseOptions, validate bool, detail **compiled.SourceMap) (res *ParseResult, err error) {
	inputMap := inputData(inputs)
	varMap := make(map[string]interface{}, len(vars))
	for k, v := range vars {
		varMap[k] = v
	}

	structure, err := structureOf(options)
	if err != nil {
		return nil, err
	}
	opts, err := internalParseOptions(options, validate)
	if err != nil {
		return nil, err
	}
	defer opts.Shared.Release()
	if detail != nil {
		opts.EnableSourceMap = true
		opts.SourceMapDetail = true
	}
	if opts.KeyOrder == nil {
		// Recorded where the template shows it: its outputs and macros,
		// and functions whose results depend on it (NeedsKeyOrder).
		for _, t := range targets {
			if t.rt.NeedsKeyOrder() {
				opts.KeyOrder = keyorder.New()
				break
			}
		}
	}
	keyOrder := newKeyOrder(opts.KeyOrder)
	if opts.KeyOrder != nil {
		// The parse records through its own session, and drops, when it
		// returns, the order of every map it recorded that its results
		// don't hold (a dict a macro replaced, a dropped record, a copy
		// for lookup(template=...)), so the KeyOrder holds the results'
		// maps only (#414).
		sess := opts.KeyOrder.Session()
		opts.KeyOrder = sess
		defer func() {
			if res != nil {
				sess.Sweep(nil, res.Data)
			} else {
				sess.Sweep(nil)
			}
		}()
	}

	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.name
	}
	// Every template is parsed before any template's outputs run, as in
	// Python TTP (#303).
	deferred := compiled.NewDeferredTemplates(names, func(int) interface{} { return []interface{}{} })
	defer deferred.Discard()

	if !children {
		t := targets[0]
		o := &compiled.ParseOptions{}
		if opts != nil {
			*o = *opts
		}
		// TTP's _templates holds this template only.
		o.LookupTemplates = func(name string) (interface{}, bool, bool) {
			return nil, name == t.name, name == t.name
		}
		deferred.SetParseOptions(0, o)
		data, sm, validationResults, keyFields, err := runParse(t, inputMap, varMap, o)
		if err != nil {
			return nil, err
		}
		deferred.Parsed(0, data)
		datas, _, err := deferred.RunOutputs()
		if err != nil {
			return nil, err
		}
		if detail != nil {
			*detail = sm
		}
		return &ParseResult{
			Data:              shapeResults(structure, false, targets, datas, opts.KeyOrder),
			KeyOrder:          keyOrder,
			ValidationResults: validationResults,
			SourceMap:         convertSourceMap(sm, targets[0].tmpl),
			KeyFields:         keyFields,
		}, nil
	}

	result := &ParseResult{
		ValidationResults: make(map[string]*yang.ValidationResult),
		KeyFields:         make(map[string][]string),
		KeyOrder:          keyOrder,
	}
	var merged *compiled.SourceMap
	prefixes := validationPrefixes(targets)
	// The children share one global_vars, as TTP's templates do (#339).
	globalVars := make(map[string]interface{})
	// Each child's results before its outputs ran, for a later child's
	// lookup(template=...) (#306), kept only when a lookup reads them.
	reads := false
	for _, t := range targets {
		reads = reads || t.rt.ReadsTemplateResults()
	}
	formed := make([]interface{}, len(targets))
	for i, t := range targets {
		o := &compiled.ParseOptions{}
		if opts != nil {
			*o = *opts
		}
		o.GlobalVars = globalVars
		rt := t.rt
		o.FormedResults = func(res interface{}) {
			formed[i] = res
			if reads {
				formed[i] = rt.KeepFormed(res, o.KeyOrder)
			}
		}
		o.LookupTemplates = func(name string) (interface{}, bool, bool) {
			// TTP's _templates: the child templates, in order (not the
			// root's own groups, which TTP drops).
			for j, other := range targets {
				if other.own || other.name != name {
					continue
				}
				switch {
				case j < i:
					return formed[j], false, true
				case j == i:
					return nil, true, true
				}
				return nil, false, true
			}
			return nil, false, false
		}
		deferred.SetParseOptions(i, o)
		data, sm, validationResults, keyFields, err := runParse(t, inputMap, varMap, o)
		if err != nil {
			return nil, fmt.Errorf("template %q: %w", t.name, err)
		}
		deferred.Parsed(i, data)
		for key, v := range validationResults {
			result.ValidationResults[prefixes[i]+"/"+key] = v
		}
		for group, keys := range keyFields {
			for _, k := range keys {
				if !slices.Contains(result.KeyFields[group], k) {
					result.KeyFields[group] = append(result.KeyFields[group], k)
				}
			}
		}
		if sm != nil {
			if merged == nil {
				merged = &compiled.SourceMap{}
			}
			compiled.MergeSourceMap(merged, sm, t.name, i)
		}
	}
	datas, failed, err := deferred.RunOutputs()
	if err != nil {
		return nil, fmt.Errorf("template %q: %w", targets[failed].name, err)
	}
	result.Data = shapeResults(structure, true, targets, datas, opts.KeyOrder)
	result.SourceMap = convertSourceMap(merged, targets[0].tmpl)
	if detail != nil {
		*detail = merged
	}
	return result, nil
}

// validationPrefixes returns the prefix of each target's ValidationResults
// keys: its name, or, for a target whose name an earlier target has (two
// child templates of one name, or a child named like the root's own
// results), its name, "#" and its index among targets, so that no
// target's entries replace another's (#310).
func validationPrefixes(targets []parseTarget) []string {
	prefixes := make([]string, len(targets))
	taken := make(map[string]bool, len(targets))
	for i, t := range targets {
		p := t.name
		for n := i; taken[p]; n++ {
			p = t.name + "#" + strconv.Itoa(n)
		}
		taken[p] = true
		prefixes[i] = p
	}
	return prefixes
}

// runParse runs one parse of t's template and returns its data, source map
// (nil with source maps off), YANG validation results and key fields.
func runParse(t parseTarget, inputMap map[string]string, varMap map[string]interface{}, opts *compiled.ParseOptions) (interface{}, *compiled.SourceMap, map[string]*yang.ValidationResult, map[string][]string, error) {
	data, sourceMap, err := t.rt.ParseWithSourceMap(inputMap, withDefaults(t.defaults, varMap), opts)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	validationResults, validated := t.rt.GetYANGResults()
	if opts != nil && opts.YANGModuleSet != nil {
		addMissingYANGEntries(t.groups, validated, yang.NewValidator(opts.YANGModuleSet), validationResults)
	}

	keyFields := t.rt.GetKeyFields()
	if keyFields == nil {
		keyFields = make(map[string][]string)
	}
	return data, sourceMap, validationResults, keyFields, nil
}

// Structures ParseOptions.Structure accepts.
const (
	// StructureList gives a []interface{} with one item per template:
	// the template's results, or, for a template with child templates,
	// each child's (Python TTP's result(structure="list")), then the top
	// template's own for one with groups of its own.
	StructureList = "list"
	// StructureDictionary gives a map[string]interface{} from each
	// template's name to its results (TemplateNames; Python TTP's
	// result(structure="dictionary")): the template's name attribute
	// ("_root_template_" when it has none), or for a template with child
	// templates each child's name, or its index when it has none. Of two
	// children with one name the later one's results are kept, as in TTP.
	// A top template with groups of its own adds its own results under its
	// name, unless a child has that name: they never replace a child's.
	StructureDictionary = "dictionary"
	// StructureFlatList gives StructureList's list flattened into one
	// []interface{} (Python TTP's result(structure="flat_list")): a
	// template's results that are a list add their items, and an item
	// that is a list (one input's results, with results="per_input") adds
	// its items in turn; any other result is added as it is.
	StructureFlatList = "flat_list"
)

// structureOf returns options' Structure, checked.
func structureOf(options *ParseOptions) (string, error) {
	if options == nil {
		return "", nil
	}
	switch options.Structure {
	case "", StructureList, StructureDictionary, StructureFlatList:
		return options.Structure, nil
	}
	return "", fmt.Errorf("unsupported ParseOptions.Structure %q (supported: %q, %q, %q)", options.Structure, StructureList, StructureDictionary, StructureFlatList)
}

// shapeResults shapes the results of the templates a parse ran (targets
// and datas, one each) for structure (ParseOptions.Structure). With the
// default structure ("") one template without child templates gives its
// results as they are, and child templates give a list.
func shapeResults(structure string, children bool, targets []parseTarget, datas []interface{}, ko *keyorder.Table) interface{} {
	switch structure {
	case StructureDictionary:
		m := make(map[string]interface{}, len(targets))
		for i, t := range targets {
			// TTP's result() skips a template whose name is empty. The
			// root's own results, which TTP doesn't have, never replace a
			// child's.
			if _, taken := m[t.name]; t.name != "" && !(t.own && taken) {
				ko.Add(m, t.name)
				m[t.name] = datas[i]
			}
		}
		return m
	case StructureList:
		return datas
	case StructureFlatList:
		return compiled.FlatList(datas)
	}
	if !children {
		return datas[0]
	}
	return datas
}

// internalParseOptions converts options for the runtime, loading the YANG
// modules only when validate is set.
//
// The options are never nil: they hold the context and step budget the
// call's parses share (compiled.ParseShared, #363), which the caller
// releases (opts.Shared.Release).
func internalParseOptions(options *ParseOptions, validate bool) (*compiled.ParseOptions, error) {
	if options == nil {
		return &compiled.ParseOptions{Shared: compiled.NewParseShared()}, nil
	}
	if err := options.MacroLimits.check(); err != nil {
		return nil, err
	}
	opts := &compiled.ParseOptions{
		KeyOrder:        options.KeyOrder.table(),
		EnableSourceMap: options.EnableSourceMap,
		Lookups:         options.Lookups,
		Vars:            options.Vars,
		Functions:       convertFunctions(options.Functions),
		MacroLimits:     options.MacroLimits.internalLimits(),
		Context:         options.Context,
		Shared:          compiled.NewParseShared(),
	}
	if options.DynamicPathKeyToInt {
		opts.IntKeys = compiled.NewIntKeys()
	}
	if validate && options.YANGModules != nil {
		moduleSet, err := loadYANGModules(options.YANGModules)
		if err != nil {
			return nil, fmt.Errorf("failed to load YANG modules: %w", err)
		}
		opts.YANGModuleSet = moduleSet
		opts.YANGStrictListKeys = options.YANGStrictListKeys
	}
	return opts, nil
}

// walkYANGGroups calls fn for each group in groups and their descendants
// that has a yang= attribute, in template order.
func walkYANGGroups(groups []*compiler.CompiledGroup, fn func(g *compiler.CompiledGroup, path string)) {
	seen := map[*compiler.CompiledGroup]bool{}
	var walk func(gs []*compiler.CompiledGroup)
	walk = func(gs []*compiler.CompiledGroup) {
		for _, g := range gs {
			if g == nil || seen[g] {
				continue
			}
			seen[g] = true
			if path := g.Attributes["yang"]; path != "" {
				fn(g, path)
			}
			walk(g.Groups)
		}
	}
	walk(groups)
}

// addMissingYANGEntries gives each yang= group the parse did not validate
// (it produced no records) an entry under its name: its path validated with
// no data, which is valid when the path names a schema node. Groups are
// told apart by identity, not by name, so a group without records gets its
// entry even when a same-named group has one ("inner" beside "inner[0]");
// when the name's entry already exists the two merge.
func addMissingYANGEntries(groups []*compiler.CompiledGroup, validated map[*compiler.CompiledGroup]bool, v *yang.Validator, results map[string]*yang.ValidationResult) {
	walkYANGGroups(groups, func(g *compiler.CompiledGroup, path string) {
		if validated[g] {
			return
		}
		results[g.Name] = yang.MergeResults(results[g.Name], v.Validate([]map[string]interface{}{}, path, g.Name))
	})
}

// yangStreamReasons returns why a template is not streamable when YANG
// modules are supplied: each yang= group, which ParseStream would not
// validate, and the reasons the template fails the streamability check
// anyway. It returns nil when the template has no yang= group.
func yangStreamReasons(groups []*compiler.CompiledGroup) []string {
	var reasons []string
	walkYANGGroups(groups, func(g *compiler.CompiledGroup, _ string) {
		reasons = append(reasons, fmt.Sprintf("group %q has yang=, and YANG validation needs the whole parse result; use ParseWithValidation, or pass no YANGModules to stream without validation", g.Name))
	})
	if len(reasons) == 0 {
		return nil
	}
	for _, g := range groups {
		if !g.IsNested && !g.Streamable {
			reasons = append(reasons, g.NonStreamableReasons...)
		}
	}
	return reasons
}

// Inputs represents input data for parsing: input name to data. The data
// of "Default_Input" is what Python TTP's ttp(data=...) parses, and another
// name's is TTP's add_input(data, input_name=name).
//
// An empty (0-byte) "Default_Input" is no input at all, as ttp(data="")
// adds none: it parses to [] for a template with no other input (#470).
// "\n", or an empty input under another name, is an input with no lines,
// and gives {} as in TTP.
type Inputs map[string]string

// defaultInputName is the input a group without input= reads.
const defaultInputName = "Default_Input"

// inputData copies inputs for a parse, leaving out an empty Default_Input,
// which Python TTP never adds (#470).
func inputData(inputs Inputs) map[string]string {
	m := make(map[string]string, len(inputs))
	for k, v := range inputs {
		if k == defaultInputName && v == "" {
			continue
		}
		m[k] = v
	}
	return m
}

// Vars represents template variables
type Vars map[string]interface{}

// loadYANGModules loads YANG modules from YANGModules structure, through
// yang.BuildModuleSet (which the public yang package uses too). All modules
// are parsed first, then processed together to resolve dependencies.
func loadYANGModules(yangMods *YANGModules) (*yang.ModuleSet, error) {
	var srcs []yang.Source

	// Load modules from strings
	for name, content := range yangMods.Modules {
		srcs = append(srcs, yang.Source{Name: name, Content: content})
	}

	// Load modules from files
	for _, filePath := range yangMods.Files {
		content, err := yang.LoadModuleFromFile(filePath)
		if err != nil {
			srcs = append(srcs, yang.Source{Err: fmt.Errorf("failed to load module from file '%s': %w", filePath, err)})
			continue
		}
		// Extract module name from content
		moduleName, err := yang.ExtractModuleName(content)
		if err != nil {
			srcs = append(srcs, yang.Source{Err: fmt.Errorf("failed to extract module name from file '%s': %w", filePath, err)})
			continue
		}
		srcs = append(srcs, yang.Source{Name: moduleName, Content: content, Origin: fmt.Sprintf("file '%s'", filePath)})
	}

	// Load modules from URLs
	for _, url := range yangMods.URLs {
		content, err := yang.LoadModuleFromURL(url)
		if err != nil {
			srcs = append(srcs, yang.Source{Err: fmt.Errorf("failed to load module from URL '%s': %w", url, err)})
			continue
		}
		// Extract module name from content
		moduleName, err := yang.ExtractModuleName(content)
		if err != nil {
			srcs = append(srcs, yang.Source{Err: fmt.Errorf("failed to extract module name from URL '%s': %w", url, err)})
			continue
		}
		srcs = append(srcs, yang.Source{Name: moduleName, Content: content, Origin: fmt.Sprintf("URL '%s'", url)})
	}

	return yang.BuildModuleSet(srcs, yangMods.Features)
}

// YANGModules represents YANG modules for validation. Each source may hold
// modules or submodules. A submodule is registered under the module named
// by its belongs-to statement, so that module's include statements resolve
// and yang= paths into the submodule's content validate under the module's
// name or prefix ("parent:container/..."). Load the parent module together
// with all the submodules it includes.
//
// As in YANG 1.1, a submodule may use the top-level typedefs and groupings
// of its module and of the module's other submodules without including
// them. goyang, which gottp uses, does not support this, and gottp links
// them in before processing. Identities, features and extensions are not
// linked: a submodule that uses one from its module or a sibling it does
// not include fails to load. A prefix that several loaded modules claim
// (as their own prefix, or as their submodules' belongs-to prefix) resolves
// to none of them: a yang= path using it is an error.
type YANGModules struct {
	Modules map[string]string // name -> content of a module or submodule
	Files   []string          // file paths
	URLs    []string          // URLs to fetch

	// Features are the YANG features the modules support (RFC 7950
	// 7.20.1), each "module:feature", or a feature name alone for that
	// feature of every module defining it. A name no loaded module defines
	// is ignored, with a warning in each yang= group's ValidationResults,
	// so one list can serve several module sets.
	//
	// nil and an empty list differ. nil (the default) does not evaluate
	// if-feature: nothing is required of the nodes under one, and their
	// data is checked as if they existed. Any non-nil list, even
	// []string{}, evaluates every if-feature: a node under a feature the
	// list doesn't name does not exist, so its data is a validation error,
	// and the mandatory nodes and min-elements of a node under listed
	// features apply. []string{} thus says the modules support no feature.
	Features []string
}

// MatchFunc is the signature for custom match functions.
// Matches internal/functions/match.Function.
type MatchFunc func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// GroupFunc is the signature for custom group functions.
// Matches internal/functions/group.Function.
type GroupFunc func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// OutputFunc is the signature for custom output functions.
// Matches internal/functions/output.Function.
type OutputFunc func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// InputFunc is the signature for custom input functions.
// Matches internal/functions/input.Function.
type InputFunc func(data string, args []string, kwargs map[string]interface{}) (string, bool, error)

// MacroFunc is the signature for custom Go macro functions.
// Matches internal/macro.GoMacroFunc.
type MacroFunc func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// FormatterFunc is the signature for custom output formatters: Python
// TTP's add_function scope "formatters". It gets the output's data and
// its settings (the <output> tag's attributes and body, as Python values),
// as TTP calls formatter(data, **attributes), and returns the formatted
// value, which replaces the data as a built-in formatter's does.
type FormatterFunc func(data interface{}, kwargs map[string]interface{}) (interface{}, error)

// ReturnerFunc is the signature for custom output returners: Python TTP's
// add_function scope "returners". It gets the output's value (formatted)
// and its settings, as TTP calls returner(data, **attributes). An error
// fails the parse.
type ReturnerFunc func(data interface{}, kwargs map[string]interface{}) error

// VariableFunc is the signature for custom template variable getters:
// Python TTP's add_function scope "variable". A <vars> variable whose
// value is the getter's name gets, for each input datum, the value the
// getter returns for the datum's text (TTP's DATATEXT: the text with a
// line break before it and two after it) and name (the path of the file
// it was read from, or "text_data"), as TTP calls getter(DATATEXT,
// DATANAME). A falsy value (nil, "", 0, false, an empty map or slice)
// leaves the variable undefined, as in TTP. An error fails the parse;
// Python TTP logs a failing getter and leaves the variable undefined.
type VariableFunc func(data, dataName string) (interface{}, error)

// Functions contains custom functions organized by scope.
type Functions struct {
	Match  map[string]MatchFunc
	Group  map[string]GroupFunc
	Output map[string]OutputFunc
	Input  map[string]InputFunc
	Macro  map[string]MacroFunc
	// Formatter are custom output formatters, run for an output whose
	// format= names one; they replace a built-in formatter of the name.
	// (An Output function of the name is used as the formatter too, when
	// no Formatter has it, as before.)
	Formatter map[string]FormatterFunc
	// Returner are custom output returners, run for an output whose
	// returner= list names one; they replace a built-in returner of the
	// name, which the Sandbox option then allows.
	Returner map[string]ReturnerFunc
	// Variable are custom template variable getters; they replace a
	// built-in getter (gethostname, getfilename, ...) of the name. A
	// template variable naming one, in <vars> or CompileOptions.Vars, is a
	// getter whether the function comes with CompileOptions or
	// ParseOptions (PythonParser.AddFunction follows TTP's order instead).
	Variable map[string]VariableFunc
}

// ParseOptions represents options for parsing
type ParseOptions struct {
	// YANGModules are the YANG modules (and submodules) that
	// ParseWithValidation validates yang= groups against. Parse ignores
	// them; ParseStream refuses a template with yang= groups when they are
	// set.
	YANGModules *YANGModules
	// YANGStrictListKeys makes a yang= record or list entry without one of
	// its list's key leaves a validation error, one per entry ("List key
	// 'name' is missing in item 3"), so the group is not Valid, as RFC 7950
	// requires of instance data. By default it is a warning that leaves
	// Valid as it is, one per list and key, with a count: a later step
	// often assigns the key (a sequence number, say) to parsed records.
	// It also makes a repeated key or unique value in a list inside a
	// record an error, one per repeating entry, rather than a warning. A
	// repeat among a group's records, which may not be one list instance,
	// stays a warning.
	YANGStrictListKeys bool
	EnableSourceMap    bool // Enable source map collection (zero overhead when false)

	// Lookups provides runtime lookup tables merged with compiled lookups at parse time.
	// Runtime lookups override compiled lookups with the same name.
	Lookups map[string]map[string]interface{}

	// Vars provides runtime variables merged with compiled template vars and Parse() vars.
	// Precedence: CompileOptions.Vars < compiled <vars> < Parse() vars <
	// ParseOptions.Vars.
	Vars map[string]interface{}

	// Functions provides custom functions injected at parse time, organized by scope.
	// Custom functions override built-in functions with the same name.
	Functions *Functions

	// DynamicPathKeyToInt is Python TTP's
	// ttp(dynamic_path_key_to_int=True): a result path key that is all
	// digits (<group name="vlans.{{ vid }}">, vid 10) is an int in TTP's
	// results. gottp's results keep it a string, the int's decimal text
	// ("10"; "007" is "7" and "١٠" is "10"), which is what TTP's json
	// output writes for it, so "01" and "1" are one key, as in TTP;
	// format="yaml" and format="pprint" write it as an int (10:,
	// {10: ...}), in numeric order, as TTP does. A lookup with group=
	// finds it by an int value only, as TTP's does. An output that would
	// show the key otherwise than TTP fails the parse: any other format,
	// an output function other than traverse, a returner that prints or
	// writes the results without a text format, or a custom formatter or
	// returner. So do a key of digits int() can't read ("²", TTP's
	// ValueError), a str key with the text of an int key in the same dict
	// (a record's {{ 5 }} beside the path key 5, which TTP keeps apart), a
	// second record at a path with an int key (TTP's value_to_list drops
	// the records there), and a lookup(template=...) that finds a key of
	// digits in another template's results, which gottp can't tell is an
	// int. An int key after a "_" path segment is TTP's KeyError.
	// ParseStream ignores it: it emits records, not paths.
	DynamicPathKeyToInt bool

	// Structure shapes the results as Python TTP's result(structure=...)
	// does. "" (the default) gives the template's results as they are, or,
	// for a template with child <template>s, a []interface{} with one item
	// per child. StructureList ("list") gives that list for a template
	// without child templates too: one item. StructureDictionary
	// ("dictionary") gives a map[string]interface{} from each template's
	// name (TemplateNames) to its results. StructureFlatList
	// ("flat_list") gives the list's results flattened into one list.
	// Any other value fails the parse.
	// ParseStream checks it and ignores it.
	Structure string

	// MacroLimits bound each macro call of this parse, field by field
	// over CompileOptions.MacroLimits (see MacroLimits); nil keeps those.
	MacroLimits *MacroLimits

	// KeyOrder, when not nil, is where the parse records the key order of
	// the dicts of its results (NewKeyOrder; see KeyOrder), for a caller
	// of Parse or ParseStream; ParseWithValidation also returns it in
	// ParseResult.KeyOrder. One KeyOrder may serve several parses, also
	// concurrent ones; it keeps their results' maps alive while it is
	// reachable (ParseStream drops each record's once fn returns).
	KeyOrder *KeyOrder

	// Context, when not nil, cancels the parse (#363): once it is done,
	// the parse stops at its next record, or in the macro call running
	// then (Starlark checks it every few hundred steps; a JavaScript call
	// is interrupted), and fails with an error that matches ErrMacroLimit
	// and the context's error (context.Canceled or
	// context.DeadlineExceeded). A call stuck in one long built-in stops
	// when that returns.
	Context context.Context
}

// Runtime provides access to the underlying runtime for advanced operations
// such as registering native Go macros before parsing
type Runtime struct {
	runtime *compiled.Runtime
	groups  []*compiler.CompiledGroup // the template's groups, for YANG entries
	name    string
	// defaults are CompileOptions.Vars the template's <vars> don't set.
	defaults map[string]interface{}
	// children are the runtimes of the template's child templates, which
	// a parse runs instead of runtime (CompiledTemplate.Parse); nil for a
	// template without.
	children []parseTarget
	// tmpl is the template r runs, for MatchMapping.TemplateLine.
	tmpl *CompiledTemplate
}

// targets returns the templates a parse on r runs, and whether they are
// child templates.
func (r *Runtime) targets() ([]parseTarget, bool) {
	if r.children != nil {
		return r.children, true
	}
	return []parseTarget{{name: r.name, rt: r.runtime, groups: r.groups, defaults: r.defaults, tmpl: r.tmpl}}, false
}

// MacroRegistry provides access to register native Go macros
type MacroRegistry struct {
	registry *macro.MacroRegistry
	// children are the macro registries of the template's child templates,
	// which get each macro too.
	children []*macro.MacroRegistry
}

// RegisterGoMacro registers a native Go macro function.
// This allows high-performance macro execution without conversion overhead.
// The function signature matches group functions:
//
//	func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
//
// Deprecated: Use CompileTemplateWithOptions with CompileOptions.Functions.Macro instead,
// which provides a cleaner API and proper precedence handling. RegisterGoMacro continues
// to work for backward compatibility.
func (mr *MacroRegistry) RegisterGoMacro(name string, fn func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)) {
	mr.registry.RegisterGoMacro(name, macro.GoMacroFunc(fn))
	for _, reg := range mr.children {
		reg.RegisterGoMacro(name, macro.GoMacroFunc(fn))
	}
}

// GetMacroRegistry returns the macro registry for registering Go macros
// This allows you to register native Go macros for high-performance execution
func (r *Runtime) GetMacroRegistry() *MacroRegistry {
	mr := &MacroRegistry{
		registry: r.runtime.GetMacroRegistry(),
	}
	for _, c := range r.children {
		mr.children = append(mr.children, c.rt.GetMacroRegistry())
	}
	return mr
}

// Parse executes the runtime with given inputs and variables. Like
// CompiledTemplate.Parse it does not validate.
func (r *Runtime) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error) {
	targets, children := r.targets()
	result, err := parseTargets(targets, children, inputs, vars, options, false)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// ParseWithValidation parses and returns both data and validation results,
// as CompiledTemplate.ParseWithValidation does.
func (r *Runtime) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error) {
	targets, children := r.targets()
	return parseTargets(targets, children, inputs, vars, options, true)
}

// NewRuntime creates a reusable Runtime instance for a compiled template.
// This allows you to register Go macros and reuse the runtime for multiple parses.
//
// Deprecated: For registering custom macros, use CompileTemplateWithOptions with
// CompileOptions.Functions.Macro instead, which provides a cleaner API and proper
// precedence handling. The RegisterGoMacro API continues to work for backward
// compatibility.
func (ct *CompiledTemplate) NewRuntime() *Runtime {
	r := &Runtime{
		runtime:  compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines),
		groups:   ct.compiled.Groups,
		name:     ct.compiled.Name,
		defaults: defaultVars(ct.vars, ct.compiled),
		tmpl:     ct,
	}
	r.runtime.SetMacroLimits(ct.macroLimits)
	if targets, children := ct.targets(); children {
		r.children = targets
	}
	return r
}

// NewParser creates a new Python-compatible parser (stateful API): Python
// TTP's ttp(). See PythonParser.
func NewParser() *PythonParser {
	return &PythonParser{
		parser: python.NewParser(),
	}
}

// ParserOptions are the options of NewParserWithOptions: the arguments of
// Python TTP's ttp() that gottp has. ttp(template=T, data=D) is
// NewParserWithOptions, then AddTemplate(T) and
// AddInputWithOptions(D, &InputOptions{TemplateName: AllTemplates}).
type ParserOptions struct {
	// Sandbox turns off every side effect the parser's templates could
	// cause, for templates from an untrusted source, as
	// CompileOptions.Sandbox does: AddTemplate reads its argument only as
	// template text, never as a file or directory path, and fails, with an
	// error that matches ErrSandbox, for a template that would read or
	// write files, send packets or print. It also fails, with
	// ErrSandbox, for an argument that looks like a path to a template:
	// one line with no tag or match variable that has a "/" or "\", ends
	// in .ttp or .txt, or starts with "ttp://". It decides from the text
	// alone and never looks at the file system. AddInput then takes its
	// data only as text, never as a path; AddLookup fails, with
	// ErrSandbox, for an Include; and ResultWithOptions fails, with
	// ErrSandbox, for a returner other than "self" or one AddFunction
	// added. A function AddFunction adds is the caller's, so the option
	// allows it whatever its name.
	Sandbox bool
	// Vars are variables for every template: Python TTP's ttp(vars=...),
	// the same as AddVars before the first AddTemplate.
	Vars Vars
	// BasePath is the base_path of every template added that has no
	// base_path attribute: Python TTP's ttp(base_path=...). It goes before
	// each <input> url and group input= path, joined as text, as TTP
	// joins them (base_path + url, so give it a trailing "/"); a
	// template's child <template>s get it from their parent. The Sandbox
	// option refuses those reads whatever the base path.
	BasePath string
	// DynamicPathKeyToInt is Python TTP's ttp(dynamic_path_key_to_int=True),
	// as ParseOptions.DynamicPathKeyToInt describes: Result's keys stay
	// strings, and ResultWithOptions with Format "yaml" or "pprint", and
	// the templates' yaml and pprint outputs, write the keys TTP makes
	// ints as ints. ResultWithOptions without a Format (Structure
	// "flat_list" or "dictionary" alone) returns the Go results, whose
	// keys are strings, where TTP's hold ints.
	DynamicPathKeyToInt bool
}

// NewParserWithOptions creates a new Python-compatible parser with
// options; nil options are NewParser's.
func NewParserWithOptions(options *ParserOptions) *PythonParser {
	var opts *python.Options
	if options != nil {
		opts = &python.Options{Sandbox: options.Sandbox, Vars: options.Vars, BasePath: options.BasePath, DynamicPathKeyToInt: options.DynamicPathKeyToInt}
	}
	return &PythonParser{
		parser: python.NewParserWithOptions(opts),
	}
}

// Names Python TTP's ttp class gives by default.
const (
	// DefaultInputName is the name of an input added without one.
	DefaultInputName = python.DefaultInputName
	// RootTemplateName is the name of a template added without one and
	// without a name attribute, and the template AddInput adds an input
	// to by default.
	RootTemplateName = python.RootTemplateName
	// AllTemplates, as InputOptions.TemplateName or a name given to
	// ClearInput, names every template.
	AllTemplates = python.AllTemplates
)

// TemplateOptions are the options of PythonParser.AddTemplateWithOptions:
// the template_name and filters of Python TTP's add_template.
type TemplateOptions = python.TemplateOptions

// InputOptions are the options of PythonParser.AddInputWithOptions and
// SetInput: the input_name, template_name and groups of Python TTP's
// add_input.
type InputOptions = python.InputOptions

// LookupOptions are the options of PythonParser.AddLookup: the text_data,
// include, load and key of Python TTP's add_lookup.
type LookupOptions = python.LookupOptions

// ResultOptions are the options of PythonParser.ResultWithOptions: the
// templates, structure and output keyword arguments (format, returner,
// functions, ...) of Python TTP's result.
type ResultOptions = python.ResultOptions

// PythonParser is a stateful parser that works as Python TTP's ttp class
// does. Its methods are ttp's, by the same names:
//
//	ttp(vars=.., base_path=..)    NewParserWithOptions(&ParserOptions{Vars: .., BasePath: ..})
//	add_template(t)               AddTemplate(t)
//	add_template(t, template_name, filters)
//	                              AddTemplateWithOptions(t, &TemplateOptions{..})
//	add_input(data, input_name)   AddInput(data, inputName)
//	add_input(data, input_name, template_name, groups)
//	                              AddInputWithOptions(data, &InputOptions{..})
//	set_input(..)                 SetInput(data, &InputOptions{..})
//	clear_input(template_name)    ClearInput(templateNames...)
//	add_vars(vars)                AddVars(vars)
//	add_lookup(name, ..)          AddLookup(name, &LookupOptions{..})
//	add_function(fun, scope, name) AddFunction(fn, scope, name)
//	get_template()                GetTemplate()
//	get_input_load()              GetInputLoad()
//	parse()                       Parse()
//	result()                      Result()
//	result(structure="dictionary") ResultDictionary()
//	result(templates, structure, format, returner, functions, ..)
//	                              ResultWithOptions(&ResultOptions{..})
//	clear_result(templates)       ClearResult(templateNames...)
//
// As in TTP, each template keeps its own inputs, variables, lookups and
// results:
//   - an input goes to the templates already added whose name is
//     InputOptions.TemplateName, RootTemplateName by default (AddInput
//     always), or every template for AllTemplates; so an input added
//     before any template, or one AddInput adds to a template with a name
//     attribute or to child <template>s, is parsed by none, and
//     GetWarnings says so;
//   - variables added before a template are its defaults, which its
//     <vars> override; those added after override its <vars>;
//   - a lookup goes to the templates already added;
//   - each Parse adds its results to those of the parses before it, until
//     ClearResult (results="per_template" keeps the last parse's).
//
// TTP's parse(one, multi) choose single or multiple processes: gottp
// parses in the calling goroutine, so they have no counterpart.
//
// A PythonParser is not safe for concurrent use: use one per goroutine.
// A CompiledTemplate is.
type PythonParser struct {
	parser *python.Parser
}

// AddTemplate adds a template named RootTemplateName (unless it has a name
// attribute): AddTemplateWithOptions with no options.
func (p *PythonParser) AddTemplate(template string) error {
	return p.parser.AddTemplate(template)
}

// AddTemplateWithOptions adds a template, as Python TTP's add_template
// does. As in Python TTP, template is the path of a template file when
// there is a file at it, absolute or relative to the working directory,
// or else inside the directory the TTP_TEMPLATES_DIR environment variable
// names; the path of a directory of templates when there is a directory at
// it, absolute or relative to the working directory, which adds each file
// in it as a template of its own, in name order (Python TTP takes the file
// system's order); otherwise it is the template text. CompileTemplate
// takes template text only, never a path. A template with child
// <template>s adds each child as a template of its own.
//
// options.Name names the template when it has no name attribute, and
// options.Filters picks the templates to load (see TemplateOptions). The
// template starts with the variables added so far as defaults, which its
// <vars> override; inputs and lookups added before it are not its own.
//
// Neither is safe for template text from an untrusted source: a template's
// <extend template=...>, <vars include=...>, <lookup include=...>,
// <input url=...> and group input= read any file the process can, and the
// file's text can show in GetWarnings, the results and errors, as in
// Python TTP (see CompileTemplate). For such text, make the parser with
// NewParserWithOptions and ParserOptions.Sandbox (CompileTemplate:
// CompileOptions.Sandbox), which turns those reads, and the template's
// other side effects, off; AddTemplate then takes template text only.
func (p *PythonParser) AddTemplateWithOptions(template string, options *TemplateOptions) error {
	return p.parser.AddTemplateWithOptions(template, options)
}

// AddInput adds data as the input inputName (DefaultInputName when empty)
// of the templates named RootTemplateName, as Python TTP's
// add_input(data, input_name) does: AddInputWithOptions with only
// InputName set. Note the order: the data comes first.
func (p *PythonParser) AddInput(data, inputName string) error {
	return p.parser.AddInput(data, inputName)
}

// AddInputWithOptions adds data as an input of the templates already added
// whose name is options.TemplateName (RootTemplateName when empty, every
// template for AllTemplates), parsed by the groups options.Groups names
// (every group when empty), as Python TTP's add_input does. Data added
// again under the same input name is parsed after the earlier data of
// that name, unless it is the same text or file, which is parsed once.
//
// As in Python TTP, data that is the path of a file (absolute or relative
// to the working directory, or else inside TTP_TEMPLATES_DIR) adds the
// file's text, and the path of a directory adds the text of each file in
// it (not its subdirectories), sorted by name, each parsed on its own;
// getfilename gives the file's path. Other data is text. So data from an
// untrusted source can read any file the process can; a parser made with
// ParserOptions.Sandbox takes data only as text. CompiledTemplate.Parse
// takes text only.
func (p *PythonParser) AddInputWithOptions(data string, options *InputOptions) error {
	return p.parser.AddInputWithOptions(data, options)
}

// SetInput replaces the inputs of the templates options.TemplateName names
// with data: ClearInput, then AddInputWithOptions, as Python TTP's
// set_input does.
func (p *PythonParser) SetInput(data string, options *InputOptions) error {
	return p.parser.SetInput(data, options)
}

// AddVars adds variables, as Python TTP's add_vars does: to each template
// already added, where they override its <vars>, and to the defaults of
// each template added later, whose <vars> override them.
//
// As in TTP, a template picks its variable getters when it is added: a
// variable added before it (or with ParserOptions.Vars) whose value names
// a getter (gethostname, a custom "variable" function already added) is a
// getter of the template unless its <vars> sets the name. A variable added
// after the template doesn't stop the template's getter of the same name,
// which still runs on each input: the added value is the variable's only
// when the getter finds nothing. A value naming a getter added after the
// template is plain text.
func (p *PythonParser) AddVars(vars Vars) {
	p.parser.AddVars(map[string]interface{}(vars))
}

// AddLookup adds the lookup table name to each template already added, as
// Python TTP's add_lookup does; it replaces a template's <lookup> of the
// name. The table is loaded as a <lookup> tag's text is, with
// options.Load (python by default), from options.TextData and the file
// options.Include names. A parser made with ParserOptions.Sandbox refuses
// Include, with an error that matches ErrSandbox.
func (p *PythonParser) AddLookup(name string, options *LookupOptions) error {
	return p.parser.AddLookup(name, options)
}

// AddFunction adds a custom function that templates call by name, as
// Python TTP's add_function(fun, scope, name) does. scope and fn's type
// go together:
//
//	"match"       MatchFunc
//	"group"       GroupFunc
//	"input"       InputFunc
//	"output"      OutputFunc
//	"macro"       MacroFunc
//	"formatters"  FormatterFunc
//	"returners"   ReturnerFunc
//	"variable"    VariableFunc
//
// fn may also be a func literal of that type's signature. A Go func has
// no name for TTP's default, so name is required. TTP's add_ttp has no
// counterpart.
// A function of a name already added in its scope replaces it. As TTP
// advises, add a function before the templates that call it: it is known
// when they compile, so it can replace a built-in that ParserOptions.Sandbox
// refuses, and a group function is checked where a group attribute calls
// it. Every later Parse can call it either way, except a "variable"
// getter: as in TTP, a template's variables are getters only for the
// getters known when the template was added, so a <vars> value naming a
// getter added after the template stays plain text for that template.
// (With CompileTemplate, Functions.Variable from CompileOptions and
// ParseOptions alike are getters: the native API has no order.)
func (p *PythonParser) AddFunction(fn interface{}, scope, name string) error {
	if name == "" {
		return fmt.Errorf("AddFunction: a name is required")
	}
	fns := &Functions{}
	ok := false
	switch scope {
	case "match":
		var f MatchFunc
		if f, ok = fn.(MatchFunc); !ok {
			var lit func(interface{}, []string, map[string]interface{}) (interface{}, error)
			if lit, ok = fn.(func(interface{}, []string, map[string]interface{}) (interface{}, error)); ok {
				f = lit
			}
		}
		fns.Match = map[string]MatchFunc{name: f}
	case "group":
		var f GroupFunc
		if f, ok = fn.(GroupFunc); !ok {
			var lit func(map[string]interface{}, []string, map[string]interface{}) (map[string]interface{}, bool, error)
			if lit, ok = fn.(func(map[string]interface{}, []string, map[string]interface{}) (map[string]interface{}, bool, error)); ok {
				f = lit
			}
		}
		fns.Group = map[string]GroupFunc{name: f}
	case "input":
		var f InputFunc
		if f, ok = fn.(InputFunc); !ok {
			var lit func(string, []string, map[string]interface{}) (string, bool, error)
			if lit, ok = fn.(func(string, []string, map[string]interface{}) (string, bool, error)); ok {
				f = lit
			}
		}
		fns.Input = map[string]InputFunc{name: f}
	case "output":
		var f OutputFunc
		if f, ok = fn.(OutputFunc); !ok {
			var lit func(interface{}, []string, map[string]interface{}) (interface{}, error)
			if lit, ok = fn.(func(interface{}, []string, map[string]interface{}) (interface{}, error)); ok {
				f = lit
			}
		}
		fns.Output = map[string]OutputFunc{name: f}
	case "macro":
		var f MacroFunc
		if f, ok = fn.(MacroFunc); !ok {
			var lit func(map[string]interface{}, []string, map[string]interface{}) (map[string]interface{}, bool, error)
			if lit, ok = fn.(func(map[string]interface{}, []string, map[string]interface{}) (map[string]interface{}, bool, error)); ok {
				f = lit
			}
		}
		fns.Macro = map[string]MacroFunc{name: f}
	case "formatters":
		var f FormatterFunc
		if f, ok = fn.(FormatterFunc); !ok {
			var lit func(interface{}, map[string]interface{}) (interface{}, error)
			if lit, ok = fn.(func(interface{}, map[string]interface{}) (interface{}, error)); ok {
				f = lit
			}
		}
		fns.Formatter = map[string]FormatterFunc{name: f}
	case "returners":
		var f ReturnerFunc
		if f, ok = fn.(ReturnerFunc); !ok {
			var lit func(interface{}, map[string]interface{}) error
			if lit, ok = fn.(func(interface{}, map[string]interface{}) error); ok {
				f = lit
			}
		}
		fns.Returner = map[string]ReturnerFunc{name: f}
	case "variable":
		var f VariableFunc
		if f, ok = fn.(VariableFunc); !ok {
			var lit func(string, string) (interface{}, error)
			if lit, ok = fn.(func(string, string) (interface{}, error)); ok {
				f = lit
			}
		}
		fns.Variable = map[string]VariableFunc{name: f}
	default:
		return fmt.Errorf("AddFunction: scope %q is not one gottp supports (match, group, input, output, macro, formatters, returners or variable)", scope)
	}
	if !ok {
		return fmt.Errorf("AddFunction: a %s function is a %s, not a %T", scope, functionTypeNames[scope], fn)
	}
	if v := reflect.ValueOf(fn); v.Kind() == reflect.Func && v.IsNil() {
		return fmt.Errorf("AddFunction: the %s function %q is nil", scope, name)
	}
	p.parser.AddFunctions(convertFunctions(fns))
	return nil
}

// functionTypeNames are the function types of AddFunction's scopes.
var functionTypeNames = map[string]string{
	"match": "MatchFunc", "group": "GroupFunc", "input": "InputFunc", "output": "OutputFunc", "macro": "MacroFunc",
	"formatters": "FormatterFunc", "returners": "ReturnerFunc", "variable": "VariableFunc",
}

// Parse parses each template's inputs with it, as Python TTP's parse
// does, and adds the results to that template's results from earlier
// parses (until ClearResult). A template's outputs run on all of its
// results.
func (p *PythonParser) Parse() error {
	return p.parser.Parse()
}

// Result returns the results in Python TTP's shape: one item per template,
// each holding that template's per-input results. A template with child
// <template>s gives one item per child template, as in TTP.
func (p *PythonParser) Result() []interface{} {
	return p.parser.Result()
}

// ResultDictionary returns the results keyed by template name, as Python
// TTP's result(structure="dictionary"): a template's name attribute (or
// the name it was added with, RootTemplateName by default), or for a
// child template without one its index among its parent's child templates
// ("0", "1", ...). A top template's own results (a template with child
// templates and groups of its own) never replace another template's under
// one name.
func (p *PythonParser) ResultDictionary() map[string]interface{} {
	return p.parser.ResultDictionary()
}

// ResultWithOptions returns the results as Python TTP's result(templates,
// structure, **kwargs) does: of the templates options.Templates names
// (every one when empty), in options.Structure ("list", the default, and
// "flat_list" give a []interface{}; "dictionary" a map[string]interface{}),
// and run through an output when options set Format, Returner, Functions
// or Attributes, as an <output> tag with those attributes runs, with the
// template's macros and functions. Returner is "self" unless set. A parser
// made with ParserOptions.Sandbox refuses another returner, with an error
// that matches ErrSandbox.
func (p *PythonParser) ResultWithOptions(options *ResultOptions) (interface{}, error) {
	return p.parser.ResultWithOptions(options)
}

// ClearInput clears the inputs of the templates named templateNames (every
// template when there are none, or for AllTemplates), as Python TTP's
// clear_input does. The data of their <input> tags and group input= files
// is cleared too: a later Parse reads only inputs added after.
func (p *PythonParser) ClearInput(templateNames ...string) {
	p.parser.ClearInput(templateNames...)
}

// ClearResult clears the results of the templates named templateNames
// (every template when there are none), as Python TTP's clear_result does.
func (p *PythonParser) ClearResult(templateNames ...string) {
	p.parser.ClearResult(templateNames...)
}

// TemplateNames returns the name of each template, in Result's order.
func (p *PythonParser) TemplateNames() []string {
	return p.parser.TemplateNames()
}

// GetTemplate returns the text of every template added, after its
// <extend> tags are expanded, joined with "\n", as Python TTP's
// get_template does, for troubleshooting <extend> tags. Each template is
// written as Python's ElementTree writes it, as in TTP: attribute values in
// double quotes, an empty tag as "<tag />", comments left out, and a
// template without tags as an _anonymous_ group. A template with child
// <template>s gives each child's text. The blank text after an <extend>
// tag is left out, as TTP drops it; the template lines after one, which
// gottp keeps and TTP drops, are written. The text is the template as
// gottp read it, so it can differ from TTP's for a template TTP can't read
// as XML.
func (p *PythonParser) GetTemplate() string {
	return p.parser.GetTemplate()
}

// GetInputLoad returns, for each template by name, each of its inputs by
// name with the parameters its <input> tag's body loaded as, as Python
// TTP's get_input_load does: {"_root_template_": {"I": {"k": 1}}} for
// <input name="I" load="yaml">k: 1</input>. An input whose tag has no body
// that loads as parameters (load="text", or an input AddInput added) has
// an empty map, and so has a path a top-level group's input= names, which
// TTP adds as an input. Of two templates or inputs of one name, the later
// one's are kept, as in TTP. The maps are copies the caller may change.
func (p *PythonParser) GetInputLoad() map[string]map[string]interface{} {
	return p.parser.GetInputLoad()
}

// KeyOrder gives the key order of the dicts of the parser's results, as
// Python TTP's have them (see KeyOrder): those of Result,
// ResultDictionary and ResultWithOptions without an output.
// A PythonParser records it for every parse of every template, whether
// or not the template shows it (unlike Parse), since ResultWithOptions may
// run an output on the results later; it keeps the order of the results'
// maps only.
func (p *PythonParser) KeyOrder() *KeyOrder {
	return &KeyOrder{tables: p.parser.KeyOrder()}
}

// GetWarnings returns the warnings of the templates added, as
// CompiledTemplate.GetWarnings gives them (leaving out those about a
// function AddFunction added), then the parser's own, such as an input
// added to no template (which Python TTP logs).
func (p *PythonParser) GetWarnings() []string {
	return p.parser.GetWarnings()
}

// SaveCompiledTemplate saves a compiled template to bytes in the specified format
// Supported formats: "gob", "json", "yaml"
func SaveCompiledTemplate(ct *CompiledTemplate, format string) ([]byte, error) {
	var f compiler.SerializationFormat
	switch format {
	case "gob":
		f = compiler.FormatGob
	case "json":
		f = compiler.FormatJSON
	case "yaml":
		f = compiler.FormatYAML
	default:
		return nil, fmt.Errorf("unsupported format: %s (supported: gob, json, yaml)", format)
	}
	return compiler.SaveCompiledTemplateToBytes(ct.compiled, f)
}

// LoadCompiledTemplate loads a compiled template from bytes in the specified
// format. The bytes say whether the template was compiled with the Sandbox
// option, so load bytes from an untrusted source with
// LoadCompiledTemplateWithOptions.
func LoadCompiledTemplate(data []byte, format string) (*CompiledTemplate, error) {
	var f compiler.SerializationFormat
	switch format {
	case "gob":
		f = compiler.FormatGob
	case "json":
		f = compiler.FormatJSON
	case "yaml":
		f = compiler.FormatYAML
	default:
		return nil, fmt.Errorf("unsupported format: %s (supported: gob, json, yaml)", format)
	}
	compiled, err := compiler.LoadCompiledTemplateFromBytes(data, f)
	if err != nil {
		return nil, err
	}
	return newCompiledTemplate(compiled), nil
}

// SerializationFormat represents the format for serialization
type SerializationFormat = compiler.SerializationFormat

const (
	FormatGob  SerializationFormat = compiler.FormatGob
	FormatJSON SerializationFormat = compiler.FormatJSON
	FormatYAML SerializationFormat = compiler.FormatYAML
)

// SaveCompiledTemplateToBytes saves a compiled template to bytes
func SaveCompiledTemplateToBytes(ct *CompiledTemplate, format SerializationFormat) ([]byte, error) {
	return compiler.SaveCompiledTemplateToBytes(ct.compiled, format)
}

// LoadCompiledTemplateFromBytes loads a compiled template from bytes
func LoadCompiledTemplateFromBytes(data []byte, format SerializationFormat) (*CompiledTemplate, error) {
	compiled, err := compiler.LoadCompiledTemplateFromBytes(data, format)
	if err != nil {
		return nil, err
	}
	return newCompiledTemplate(compiled), nil
}

// LoadCompiledTemplateWithOptions loads a compiled template from bytes, as
// LoadCompiledTemplateFromBytes does, with compile-time options, as
// CompileTemplateWithOptions takes them. With options.Sandbox the loaded
// template is checked as the compile checks one (CompileOptions.Sandbox):
// a template with a side effect fails to load, with an error that matches
// ErrSandbox, and the template's parses refuse side effects, whatever
// the bytes say. Its <extend> and include= files, which the compile read,
// are in the bytes already. The CompileOptions.Vars the template was
// compiled with are in the bytes too; options.Vars are added over them as
// defaults for every parse, but chain() and re() don't see them, since
// they were read when the template was compiled.
func LoadCompiledTemplateWithOptions(data []byte, format SerializationFormat, options *CompileOptions) (*CompiledTemplate, error) {
	if err := options.check(); err != nil {
		return nil, err
	}
	ct, err := compiler.LoadCompiledTemplateFromBytes(data, format)
	if err != nil {
		return nil, err
	}
	if opts := compilerOptions(options); opts.Sandbox {
		if err := compiler.CheckSandbox(ct, opts.Custom); err != nil {
			return nil, fmt.Errorf("failed to load template: %w", err)
		}
		ct.SetSandbox()
	}
	return withCompileFunctions(newCompiledTemplate(ct), options)
}

// convertFunctions converts public Functions to internal RuntimeFunctions.
func convertFunctions(fns *Functions) *compiled.RuntimeFunctions {
	if fns == nil {
		return nil
	}
	rf := &compiled.RuntimeFunctions{}
	if fns.Match != nil {
		rf.Match = make(map[string]match.Function, len(fns.Match))
		for name, fn := range fns.Match {
			rf.Match[name] = match.Function(fn)
		}
	}
	if fns.Group != nil {
		rf.Group = make(map[string]group.Function, len(fns.Group))
		for name, fn := range fns.Group {
			rf.Group[name] = group.Function(fn)
		}
	}
	if fns.Output != nil {
		rf.Output = make(map[string]output.Function, len(fns.Output))
		for name, fn := range fns.Output {
			rf.Output[name] = output.Function(fn)
		}
	}
	if fns.Input != nil {
		rf.Input = make(map[string]input.Function, len(fns.Input))
		for name, fn := range fns.Input {
			rf.Input[name] = input.Function(fn)
		}
	}
	if fns.Macro != nil {
		rf.Macro = make(map[string]macro.GoMacroFunc, len(fns.Macro))
		for name, fn := range fns.Macro {
			rf.Macro[name] = macro.GoMacroFunc(fn)
		}
	}
	if fns.Formatter != nil {
		rf.Formatter = make(map[string]compiled.FormatterFunc, len(fns.Formatter))
		for name, fn := range fns.Formatter {
			rf.Formatter[name] = compiled.FormatterFunc(fn)
		}
	}
	if fns.Returner != nil {
		rf.Returner = make(map[string]compiled.ReturnerFunc, len(fns.Returner))
		for name, fn := range fns.Returner {
			rf.Returner[name] = compiled.ReturnerFunc(fn)
		}
	}
	if fns.Variable != nil {
		rf.Variable = make(map[string]compiled.VariableFunc, len(fns.Variable))
		for name, fn := range fns.Variable {
			rf.Variable[name] = compiled.VariableFunc(fn)
		}
	}
	return rf
}

// convertSourceMap converts internal source map to public source map. tmpl
// is the template parsed, whose layout gives each match's TemplateLine (nil
// gives none).
func convertSourceMap(internal *compiled.SourceMap, tmpl *CompiledTemplate) *SourceMap {
	if internal == nil {
		return nil
	}
	layout := tmpl.templateLayout()

	public := &SourceMap{
		Inputs: make(map[string]*InputSourceMap),
	}

	for inputName, internalInput := range internal.Inputs {
		publicInput := &InputSourceMap{
			Lines: make([]*LineMapping, len(internalInput.Lines)),
			File:  internalInput.File,
		}

		for i, internalLine := range internalInput.Lines {
			publicLine := &LineMapping{
				LineNumber: internalLine.LineNumber,
				Matched:    internalLine.Matched,
				Matches:    make([]*MatchMapping, len(internalLine.Matches)),
			}

			for j, internalMatch := range internalLine.Matches {
				publicMatch := &MatchMapping{
					StartCol:      internalMatch.StartCol,
					EndCol:        internalMatch.EndCol,
					GroupName:     internalMatch.GroupName,
					PatternIndex:  internalMatch.PatternIndex,
					ResultPath:    internalMatch.ResultPath,
					Template:      internalMatch.Template,
					TemplateIndex: internalMatch.TemplateIndex,
					TemplateLine:  layout.LineOf(internalMatch.Group, internalMatch.PatternIndex),
					Variables:     make(map[string]*VarRange),
				}

				for varName, internalVarRange := range internalMatch.Variables {
					publicMatch.Variables[varName] = &VarRange{
						StartCol: internalVarRange.StartCol,
						EndCol:   internalVarRange.EndCol,
					}
				}

				publicLine.Matches[j] = publicMatch
			}

			publicInput.Lines[i] = publicLine
		}

		public.Inputs[inputName] = publicInput
	}

	return public
}
